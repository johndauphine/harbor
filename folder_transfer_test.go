package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFolderPathsAndPublishing(t *testing.T) {
	for _, path := range []string{"", "/", "../file", "d/../file", "d//file", "d/./file", "C:/file", "d\\file", "x:stream", "a./b", "a /b", "/file", "d//", "d/\x00"} {
		if _, err := treePath(path); err == nil {
			t.Errorf("accepted unsafe path %q", path)
		}
	}
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	nested := filepath.Join("unit", "2026")
	if err := treeDirectories(root, nested, true); err != nil {
		t.Fatal(err)
	}
	dest := downloadTarget{Root: dir, Path: filepath.Join(dir, nested, "file.txt")}
	temp := filepath.Join(dir, "partial")
	publish := func() error {
		transfer := Transfer{destination: &dest}
		name, err := filepath.Rel(dir, dest.Path)
		if err != nil {
			return err
		}
		return transfer.publishDownload(root, filepath.Base(temp), name)
	}
	if err = os.WriteFile(temp, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(dest.Path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = publish(); err == nil {
		t.Fatal("published over an existing file")
	}
	if b, _ := os.ReadFile(dest.Path); string(b) != "original" {
		t.Fatal("original was replaced")
	}
	dest.Overwrite = true
	if err = publish(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest.Path); string(b) != "new" {
		t.Fatal("confirmed update not published")
	}
	outside := t.TempDir()
	if err = os.Symlink(outside, filepath.Join(dir, "link")); err == nil {
		if err = treeDirectories(root, filepath.Join("link", "escape"), true); err == nil {
			t.Fatal("followed directory symlink")
		}
		dest.Path = filepath.Join(dir, "link", "escape.txt")
		if err = os.WriteFile(temp, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
		if err = publish(); err == nil {
			t.Fatal("published outside selected root")
		}
		if _, err = os.Stat(filepath.Join(outside, "escape.txt")); !os.IsNotExist(err) {
			t.Fatal("escaped root")
		}
	}
}

func TestStoppedFolderCannotFollowReplacedDownloadRoot(t *testing.T) {
	app, p := openFixture(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "new content")
	})
	parent := chooserTempDir(t)
	chosen, outside := filepath.Join(parent, "chosen"), filepath.Join(parent, "outside")
	for _, dir := range []string{chosen, outside} {
		if err := os.MkdirAll(filepath.Join(dir, "nested"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	tr := journalEntry(t, app, p, "download", "nested/file.txt")
	tr.Status = "stopped"
	tr.destination = &downloadTarget{Root: chosen, Path: filepath.Join(chosen, "nested", "file.txt"), Overwrite: true}
	checkpoint(t, app, tr)
	const original = "do not change"
	name := filepath.Join(outside, "nested", "file.txt")
	partial := filepath.Join(outside, filepath.Base(app.partialDownloadPath(*tr)))
	for _, path := range []string{name, partial} {
		if err := os.WriteFile(path, []byte(original), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(chosen, filepath.Join(parent, "previous")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, chosen); err != nil {
		t.Skipf("directory symlink unavailable: %v", err)
	}
	spec := *tr
	spec.partialPath = app.partialDownloadPath(spec)
	if err := app.removePartial(&spec); err == nil {
		t.Fatal("cleanup followed a replaced root")
	}
	requireTransferControl(t, app, "start", nil, 1)
	waitLargeTransfer(t, app, tr.ID, "failed")
	if err := app.RetryTransfer(tr.ID); err != nil {
		t.Fatal(err)
	}
	waitLargeTransfer(t, app, tr.ID, "failed")
	for _, path := range []string{name, partial} {
		if data, err := os.ReadFile(path); err != nil || string(data) != original {
			t.Fatalf("changed file outside selected directory: %v", err)
		}
	}
}

func TestEmptyUploadDirectories(t *testing.T) {
	parent := filepath.Join(chooserTempDir(t), "Bundle")
	if err := os.MkdirAll(filepath.Join(parent, "week", "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	entries, err := collectLocalUploads(context.Background(), []string{parent}, true)
	if err != nil || len(entries) != 1 || entries[0].Path != "Bundle/week/empty" || !entries[0].Folder || entries[0].localPath != "" {
		t.Fatalf("empty folder: %v %v", entries, err)
	}
}

func TestSharedFolderTransfer(t *testing.T) {
	for _, desktop := range []bool{false, true} {
		t.Run(fmt.Sprintf("desktop=%t", desktop), func(t *testing.T) {
			storage := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == "PUT" && r.URL.Path == "/bucket/Bundle/":
					if r.Header.Get("If-None-Match") != "*" {
						t.Error("missing conditional write")
					}
					w.WriteHeader(412)
				case r.Method == "GET" && r.URL.Query().Get("list-type") == "2":
					q := r.URL.Query()
					if q.Get("prefix") == "" && !q.Has("delimiter") {
						fmt.Fprint(w, "<ListBucketResult><Contents><Key>root.txt</Key><Size>7</Size></Contents></ListBucketResult>")
						return
					}
					if q.Get("prefix") != "Bundle/" || q.Has("delimiter") {
						t.Error("not a recursive, scoped listing")
					}
					if q.Get("continuation-token") == "" {
						fmt.Fprint(w, "<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>page2</NextContinuationToken><Contents><Key>Bundle/Empty/</Key><Size>0</Size></Contents></ListBucketResult>")
					} else {
						if q.Get("continuation-token") != "page2" {
							t.Error("wrong continuation token")
						}
						fmt.Fprint(w, "<ListBucketResult><Contents><Key>Bundle/nested/file.txt</Key><Size>7</Size></Contents></ListBucketResult>")
					}
				case r.URL.Path == "/bucket/Bundle/nested/file.txt":
					http.ServeContent(w, r, "file.txt", time.Time{}, strings.NewReader("fixture"))
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(400)
				}
			}))
			defer storage.Close()
			a := journalFixture(t, filepath.Join(t.TempDir(), "profiles.db"), &journalVault{values: map[string]string{}})
			p := journalProfile(t, a, storage)
			host := "localhost"
			handler := webHandler(a, host, "test-session")
			if desktop {
				host = "wails.localhost"
				handler = desktopHandler(a, nil)
			}
			dir := t.TempDir()
			body := map[string]any{"ProfileID": p.ID, "Bucket": "bucket", "Prefix": "Bundle/", "Key": "Bundle/", "Path": dir}
			call := func(route string, status int, result any) {
				t.Helper()
				b, _ := json.Marshal(body)
				req := httptest.NewRequest("POST", "http://"+host+"/api/"+route, bytes.NewReader(b))
				if !desktop {
					req.Header.Set("Authorization", "Bearer test-session")
				}
				res := httptest.NewRecorder()
				handler.ServeHTTP(res, req)
				if res.Code != status {
					t.Fatalf("%s: status %d %s", route, res.Code, res.Body)
				}
				if result != nil {
					if err := json.Unmarshal(res.Body.Bytes(), result); err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, identity := range []string{"", "stale"} {
				body["ConnectionIdentity"] = identity
				call("download-list", 400, nil)
				call("upload-folder", 400, nil)
				body["Relative"] = "Bundle/"
				call("download", 400, nil)
				if _, err := os.Stat(filepath.Join(dir, "Bundle")); !os.IsNotExist(err) {
					t.Fatal("unbound request created local data")
				}
			}
			body["ConnectionIdentity"] = p.Identity
			call("upload-folder", 200, nil)
			var page Page
			body["Prefix"] = ""
			call("download-list", 400, nil)
			body["WholeBucket"] = true
			call("download-list", 200, &page)
			if len(page.Objects) != 1 || page.Objects[0].Key != "root.txt" {
				t.Fatalf("whole bucket page: %+v", page)
			}
			body["Prefix"] = "Bundle/"
			call("download-list", 400, nil)
			delete(body, "WholeBucket")
			call("download-list", 200, &page)
			if page.ConnectionIdentity != p.Identity || page.Next != "page2" || len(page.Objects) != 1 || !page.Objects[0].Folder {
				t.Fatalf("bad page: %+v", page)
			}
			body["Key"] = page.Objects[0].Key
			body["Relative"] = page.Objects[0].Key
			call("download", 200, nil)
			if info, err := os.Stat(filepath.Join(dir, "Bundle", "Empty")); err != nil || !info.IsDir() {
				t.Fatal("empty folder missing")
			}
			body["Token"] = page.Next
			call("download-list", 200, &page)
			if page.Next != "" || len(page.Objects) != 1 || page.Objects[0].Folder {
				t.Fatalf("second page: %+v", page)
			}
			body["Key"] = page.Objects[0].Key
			body["Relative"] = "../wrong"
			call("download", 400, nil)
			body["Relative"] = page.Objects[0].Key
			var save SaveResult
			call("download", 200, &save)
			waitForTreeDownload(t, a, save.ID)
			data, err := os.ReadFile(filepath.Join(dir, "Bundle", "nested", "file.txt"))
			if err != nil || string(data) != "fixture" {
				t.Fatalf("download: %q %v", data, err)
			}
			call("download", 200, &save)
			if !save.NeedsOverwrite || save.ID != "" || len(a.Transfers()) != 1 {
				t.Fatal("second transfer bypassed review")
			}
		})
	}
}

func waitForTreeDownload(t *testing.T, a *App, id string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		for _, task := range a.Transfers() {
			if task.ID != id {
				continue
			}
			switch task.Status {
			case "completed":
				return
			case "failed", "cancelled":
				t.Fatal(task.Error)
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("transfer timed out")
}
