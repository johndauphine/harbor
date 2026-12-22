package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDesktopDownloadReview(t *testing.T) {
	storage := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bucket/source/object.txt" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("ETag", "\"fixture\"")
		http.ServeContent(w, r, "object.txt", time.Time{}, strings.NewReader("object content"))
	}))
	defer storage.Close()
	app := journalFixture(t, filepath.Join(t.TempDir(), "profiles.db"), &journalVault{values: map[string]string{}})
	p := journalProfile(t, app, storage)
	dir := t.TempDir()
	dest := filepath.Join(dir, "résumé (1).txt")
	var selected, suggestion string
	dialogs := &desktopDialogs{save: func(name string) (string, error) { suggestion = name; return selected, nil }}
	handler := desktopHandler(app, dialogs)
	call := func(route string, body any, status int, out any) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "http://wails.localhost/api/desktop-save-"+route, bytes.NewReader(raw))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: status %d, wanted %d: %s", route, w.Code, status, w.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	request := desktopSaveRequest{ProfileID: p.ID, ConnectionIdentity: p.Identity, Bucket: "bucket", Items: []desktopSaveItem{{Key: "source/object.txt"}}}
	var result desktopSaveResult
	call("pick", request, 200, &result)
	if !result.Cancelled || result.ID != "" || suggestion != "object.txt" {
		t.Fatal("expected a cancelled Save As with a suggested filename")
	}
	selected = dest
	call("pick", request, 200, &result)
	if result.Name != filepath.Base(dest) || result.ID == "" || result.Path != dir || result.Cancelled {
		t.Fatalf("wrong destination %+v", result)
	}
	call("item", map[string]any{"ID": result.ID, "Index": 0, "Path": dest}, 400, nil)
	call("item", map[string]any{"ID": result.ID, "Index": 0, "Confirmation": "made up"}, 400, nil)
	call("item", map[string]any{"ID": result.ID, "Index": 1}, 400, nil)
	call("item", map[string]any{"ID": result.ID}, 400, nil)
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 || len(app.Transfers()) != 0 {
		t.Fatal("review created a file or queued a download")
	}
	item := map[string]any{"ID": result.ID, "Index": 0}
	var got SaveResult
	call("item", item, 200, &got)
	waitForTreeDownload(t, app, got.ID)
	call("item", item, 400, nil)
	if data, err := os.ReadFile(dest); err != nil || string(data) != "object content" {
		t.Fatalf("renamed download: %v %q", err, data)
	}

	call("pick", request, 200, &result)
	item["ID"] = result.ID
	call("item", item, 200, &got)
	if !got.NeedsOverwrite || got.Confirmation == "" || got.ID != "" || got.Path != dest {
		t.Fatal("missing overwrite challenge")
	}
	first := got.Confirmation
	call("item", item, 200, &got)
	item["Confirmation"] = first
	call("item", item, 400, nil)
	item["Confirmation"] = got.Confirmation
	if err := os.WriteFile(dest, []byte("changed before submission"), 0600); err != nil {
		t.Fatal(err)
	}
	call("item", item, 400, nil)
	if len(app.Transfers()) != 1 {
		t.Fatal("a changed destination was queued")
	}
	call("pick", request, 200, &result)
	call("item", item, 400, nil)
	item = map[string]any{"ID": result.ID, "Index": 0}
	call("item", item, 200, &got)
	item["Confirmation"] = got.Confirmation
	call("item", item, 200, &got)
	waitForTreeDownload(t, app, got.ID)
	if data, err := os.ReadFile(dest); err != nil || string(data) != "object content" {
		t.Fatal("confirmed replacement failed")
	}

	selected = dir
	request.Items = []desktopSaveItem{{Key: "tree/empty/", Relative: "tree/empty/"}, {Key: "source/object.txt", Relative: "source/object.txt"}}
	call("pick", request, 200, &result)
	if suggestion != "" || result.Name != "" {
		t.Fatal("expected a folder picker")
	}
	if _, err := os.Stat(filepath.Join(dir, "tree")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created a folder before review")
	}
	call("item", map[string]any{"ID": result.ID, "Index": 0}, 200, &got)
	if info, err := os.Stat(filepath.Join(dir, "tree", "empty")); err != nil || !info.IsDir() {
		t.Fatal("missing empty directory")
	}
	call("release", map[string]string{"ID": result.ID}, 200, nil)
	call("item", map[string]any{"ID": result.ID, "Index": 1}, 400, nil)
	if len(app.Transfers()) != 2 {
		t.Fatal("released entry was queued")
	}
	request.Items[0] = desktopSaveItem{Key: "source/../file", Relative: "../file"}
	call("pick", request, 400, nil)
	request.Items = request.Items[1:]
	selected = "relative"
	call("pick", request, 400, nil)
	dialogs.save = func(string) (string, error) { return "", errors.New("unavailable") }
	call("pick", request, 200, &result)
	if !result.Unavailable || result.ID != "" {
		t.Fatal("expected web fallback")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dialogs.save = func(string) (string, error) { cancel(); return dir, nil }
	if _, err := dialogs.chooseSave(ctx, app, request); !errors.Is(err, context.Canceled) || dialogs.draft != nil {
		t.Fatal("late selection after closure was retained")
	}
	dialogs.save = func(string) (string, error) {
		p.Region = "us-west-2"
		if _, err := app.SaveProfile(p, Secret{}); err != nil {
			t.Fatal(err)
		}
		return dir, nil
	}
	call("pick", request, 400, nil)
	if dialogs.draft != nil {
		t.Fatal("selection survived a connection change")
	}
}

func TestReviewedRangeDownloadChangedDuringTransfer(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(dest, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, 96<<20)
	var edit sync.Once
	storage := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			edit.Do(func() {
				if err := os.WriteFile(dest, []byte("edited while downloading"), 0600); err != nil {
					t.Error(err)
				}
			})
		}
		w.Header().Set("ETag", "\"range-fixture\"")
		http.ServeContent(w, r, "source.bin", time.Time{}, bytes.NewReader(payload))
	}))
	defer storage.Close()
	app := journalFixture(t, filepath.Join(t.TempDir(), "profiles.db"), &journalVault{values: map[string]string{}})
	p := journalProfile(t, app, storage)
	dialogs := desktopDialogs{save: func(string) (string, error) { return dest, nil }}
	ctx := context.Background()
	request := desktopSaveRequest{ProfileID: p.ID, ConnectionIdentity: p.Identity, Bucket: "bucket", Items: []desktopSaveItem{{Key: "source.bin"}}}
	if _, err := dialogs.chooseSave(ctx, app, request); err != nil {
		t.Fatal(err)
	}
	review, err := dialogs.draft.submit(ctx, app, 0, "")
	if err != nil || !review.NeedsOverwrite {
		t.Fatal("missing review", err)
	}
	job, err := dialogs.draft.submit(ctx, app, 0, review.Confirmation)
	if err != nil {
		t.Fatal(err)
	}
	result := awaitJournalTransfer(t, app, job.ID)
	if result.Status != "failed" || !strings.Contains(result.Error, errSaveChanged.Error()) || result.Resumable || result.ResumedBytes != 0 {
		t.Fatalf("invalid review retained a resumable download: %+v", result)
	}
	app.mu.Lock()
	spec := *app.transfers[job.ID]
	app.mu.Unlock()
	if spec.checkpoint != nil || spec.partialPath != "" {
		t.Fatal("stale checkpoint or partial path")
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "edited while downloading" {
		t.Fatal("destination edit was lost")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("orphaned partial file: %v, %v", entries, err)
	}
	storage.Close()
	if err := app.execute(ctx, spec); !errors.Is(err, errSaveChanged) {
		t.Fatalf("retry read storage before checking destination: %v", err)
	}
}

func TestDesktopSavePublication(t *testing.T) {
	for _, test := range []string{"appeared", "changed", "swapped", "moved directory"} {
		t.Run(test, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "review")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			root, err := checkedDownloadDirectory(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			rootID, err := saveRootID(root)
			if err != nil {
				t.Fatal(err)
			}
			write := func(name, data string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if test != "appeared" {
				write("target", "old")
			}
			snapshot, err := inspectSaveTarget(root, rootID, "target")
			if err != nil {
				t.Fatal(err)
			}
			target := downloadTarget{Path: filepath.Join(dir, "target"), Root: dir, Overwrite: snapshot.Exists, Review: &snapshot}
			raw, err := json.Marshal(transferRecord{Destination: &target})
			if err != nil {
				t.Fatal(err)
			}
			var recovered transferRecord
			if err = json.Unmarshal(raw, &recovered); err != nil || recovered.Destination.Review == nil || *recovered.Destination.Review != snapshot {
				t.Fatal("journal lost review state")
			}
			transfer := Transfer{destination: recovered.Destination}
			if test == "moved directory" {
				root.Close()
				if err := os.Rename(dir, dir+"-old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if other, _, err := transfer.downloadRoot(); !errors.Is(err, errSaveChanged) {
					if other != nil {
						other.Close()
					}
					t.Fatal("restart accepted a different folder")
				}
				return
			}
			write("partial", "download")
			if test == "swapped" {
				if err := os.Rename(target.Path, target.Path+".bak"); err != nil {
					t.Fatal(err)
				}
				write("target", "new")
				mtime := time.Unix(0, snapshot.Modified)
				if err := os.Chtimes(target.Path, mtime, mtime); err != nil {
					t.Fatal(err)
				}
			} else {
				write("target", "user's new data")
			}
			if err := transfer.publishDownload(root, "partial", "target"); !errors.Is(err, errSaveChanged) {
				t.Fatalf("publication guard: %v", err)
			}
			if data, err := os.ReadFile(target.Path); err != nil || !strings.HasPrefix(string(data), "new") && string(data) != "user's new data" {
				t.Fatal("unexpected replacement")
			}
		})
	}
}
