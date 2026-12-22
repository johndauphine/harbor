package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSharedUploadReview(t *testing.T) {
	for _, desktop := range []bool{false, true} {
		t.Run(fmt.Sprintf("desktop=%t", desktop), func(t *testing.T) {
			var writes atomic.Int32
			storage := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "PUT" || r.URL.Path != "/bucket/review/Bundle/inside/file.txt" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(400)
					return
				}
				data, err := io.ReadAll(r.Body)
				if err != nil || !bytes.Contains(data, []byte("fixture")) {
					t.Error("unexpected upload bytes")
				}
				writes.Add(1)
				w.Header().Set("ETag", "fixture")
			}))
			defer storage.Close()
			app := journalFixture(t, filepath.Join(t.TempDir(), "profiles.db"), &journalVault{values: map[string]string{}})
			p := journalProfile(t, app, storage)
			host := "localhost"
			handler := webHandler(app, host, "test-session")
			var selections []string
			picker := &desktopDialogs{open: func(bool) ([]string, error) { return selections, nil }}
			if desktop {
				host = "wails.localhost"
				handler = desktopHandler(app, picker)
			}
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"Bundle/inside", "Bundle/empty", "Second"} {
				if err = os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write := func(path, value string) {
				t.Helper()
				if err = os.WriteFile(filepath.Join(dir, path), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write("Bundle/inside/file.txt", "fixture")
			write("a", "before")
			write("b", "second")
			scope := map[string]any{"ProfileID": p.ID, "ConnectionIdentity": p.Identity, "Bucket": "bucket", "Prefix": "review/"}
			call := func(route string, fields map[string]any, status int, out any) {
				t.Helper()
				body := map[string]any{}
				for k, v := range scope {
					body[k] = v
				}
				for k, v := range fields {
					body[k] = v
				}
				raw, _ := json.Marshal(body)
				req := httptest.NewRequest("POST", "http://"+host+"/api/"+route, bytes.NewReader(raw))
				if !desktop {
					req.Header.Set("Authorization", "Bearer test-session")
				}
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, req)
				if response.Code != status {
					t.Fatalf("%s status=%d expected=%d body=%s", route, response.Code, status, response.Body)
				}
				encodedDir, _ := json.Marshal(dir)
				if strings.HasPrefix(route, "desktop-upload-") && bytes.Contains(response.Body.Bytes(), encodedDir[1:len(encodedDir)-1]) {
					t.Fatal("picker disclosed its local parent directory")
				}
				if out != nil {
					if err := json.Unmarshal(response.Body.Bytes(), out); err != nil {
						t.Fatal(err)
					}
				}
			}
			var loc SaveLocations
			call("upload-locations", map[string]any{"Path": dir, "ConnectionIdentity": "stale"}, 400, nil)
			call("upload-locations", map[string]any{"Path": dir}, 200, &loc)
			if loc.LocationID == "" || len(loc.Files) != 2 || len(loc.Folders) != 2 {
				t.Fatalf("unexpected local listing %+v", loc)
			}
			for _, names := range [][]string{{"../file"}, {"a", "a"}, {"Bundle/inside/file.txt"}, {"missing"}, {"a:b"}, {"."}, {".."}, {"Bundle"}} {
				call("upload-selection", map[string]any{"LocationID": loc.LocationID, "Names": names}, 400, nil)
			}
			call("upload-selection", map[string]any{"LocationID": loc.LocationID, "Names": []string{"a"}, "Bucket": "changed"}, 400, nil)
			call("upload-local", map[string]any{"Path": filepath.Join(dir, "a"), "Key": "review/a"}, 400, nil)
			var entries []uploadEntry
			call("upload-selection", map[string]any{"LocationID": loc.LocationID, "Names": []string{"a", "b"}}, 200, &entries)
			if len(entries) != 2 || entries[0].Ticket == "" || entries[1].Ticket == "" {
				t.Fatalf("missing file references")
			}
			write("a", "changed after review")
			call("upload-local", map[string]any{"Ticket": entries[0].Ticket, "Key": "review/a"}, 400, nil)
			call("upload-selection", map[string]any{"LocationID": loc.LocationID, "Names": []string{"a"}}, 400, nil)
			call("upload-release", map[string]any{"Tickets": []string{entries[1].Ticket}}, 200, nil)
			call("upload-local", map[string]any{"Ticket": entries[1].Ticket, "Key": "review/b"}, 400, nil)
			var picked struct{ Entries []uploadEntry }
			if desktop {
				call("desktop-upload-pick", nil, 200, &picked)
				if len(picked.Entries) != 0 {
					t.Fatal("cancelled picker returned a selection")
				}
				selections = []string{filepath.Join(dir, "a"), filepath.Join(dir, "b")}
				call("desktop-upload-pick", nil, 200, &picked)
				if len(picked.Entries) != 2 || picked.Entries[0].Ticket == "" || picked.Entries[1].Ticket == "" {
					t.Fatal("missing native multi-select references")
				}
				write("a", "changed after native selection too")
				call("upload-local", map[string]any{"Ticket": picked.Entries[0].Ticket, "Key": "review/a"}, 400, nil)
				call("upload-release", map[string]any{"Tickets": []string{picked.Entries[1].Ticket}}, 200, nil)
				call("upload-local", map[string]any{"Ticket": picked.Entries[1].Ticket, "Key": "review/b"}, 400, nil)
			} else {
				call("desktop-upload-pick", nil, 404, nil)
				call("desktop-upload-drop", nil, 404, nil)
			}
			call("upload-selection", map[string]any{"LocationID": loc.LocationID, "Names": []string{"Bundle", "Second"}, "Folder": true}, 200, &entries)
			if len(entries) != 3 || !entries[0].Folder || entries[0].Path != "Bundle/empty" || entries[1].Path != "Bundle/inside/file.txt" || !entries[2].Folder {
				t.Fatalf("incorrect folder tree: %+v", entries)
			}
			entry := entries[1]
			if desktop {
				selections = []string{filepath.Join(dir, "Bundle")}
				call("desktop-upload-pick", map[string]any{"Folder": true}, 200, &picked)
				if len(picked.Entries) != 2 || !picked.Entries[0].Folder || picked.Entries[1].Path != entry.Path {
					t.Fatalf("incorrect native folder tree: %+v", picked.Entries)
				}
				entry = picked.Entries[1]
				const drop = "desktop-upload-drop"
				var d struct{ DropID string }
				call(drop, nil, 200, &d)
				if d.DropID != "" {
					t.Fatal("disabled adapter authorized a drop")
				}
				picker.drops.enable()
				defer picker.drops.stop()
				call(drop, map[string]any{"Path": filepath.Join(dir, "a")}, 400, nil)
				call(drop, map[string]any{"ConnectionIdentity": "stale"}, 400, nil)
				call(drop, map[string]any{"DropID": "forged"}, 400, nil)
				call(drop, nil, 200, &d)
				if d.DropID == "" {
					t.Fatal("missing drop ID")
				}
				claim := map[string]any{"DropID": d.DropID}
				call("desktop-upload-pick", claim, 400, nil)
				picker.drops.receive(d.DropID, []string{filepath.Join(dir, "b"), filepath.Join(dir, "Bundle")})
				picker.drops.receive(d.DropID, []string{filepath.Join(dir, "a")})
				call(drop, map[string]any{"DropID": d.DropID, "Bucket": "other"}, 400, nil)
				call(drop, map[string]any{"DropID": d.DropID, "Prefix": "another/"}, 400, nil)
				call(drop, claim, 200, &picked)
				call(drop, claim, 400, nil)
				got := picked.Entries
				if len(got) != 3 || got[0].Path != "b" || got[0].Ticket == "" || !got[1].Folder || got[1].Path != "Bundle/empty" ||
					got[2].Path != entry.Path || got[2].Ticket == "" {
					t.Fatalf("wrong mixed drop: %+v", got)
				}
				write("b", "changed after drop")
				call("upload-local", map[string]any{"Ticket": got[0].Ticket, "Key": "review/b"}, 400, nil)
				entry = got[2]
			}
			request := map[string]any{"Ticket": entry.Ticket, "Key": "review/" + entry.Path}
			for _, bad := range []map[string]any{{"Bucket": "elsewhere"}, {"Prefix": "wrong/"}, {"Key": "review/elsewhere.txt"}, {"Path": filepath.Join(dir, "b")}, {"ConnectionIdentity": "changed"}, {"Ticket": "forged"}} {
				for k, v := range request {
					if _, ok := bad[k]; !ok {
						bad[k] = v
					}
				}
				call("upload-local", bad, 400, nil)
			}
			if len(app.Transfers()) != 0 || writes.Load() != 0 {
				t.Fatal("review or failed request transferred data")
			}
			var job string
			call("upload-local", request, 200, &job)
			waitForTreeDownload(t, app, job)
			call("upload-local", request, 400, nil)
			if writes.Load() != 1 {
				t.Fatal("expected exactly one reviewed upload")
			}
		})
	}
}

func TestUploadGrantKeyLimitIncludesMarkerSlash(t *testing.T) {
	var chooser uploadChooser
	scope := uploadScope{Prefix: strings.Repeat("p", 1022) + "/"}
	// The first file fits exactly, but the second entry needs a trailing slash.
	entries := []uploadEntry{{Path: "f"}, {Path: "x", Folder: true}}
	if _, err := chooser.grant(context.Background(), scope, entries); err == nil || len(chooser.grants) != 0 || entries[0].Ticket != "" {
		t.Fatal("a 1,025-byte marker must reject the entire selection before issuing references")
	}
	if _, err := chooser.grant(context.Background(), scope, entries[:1]); err != nil || entries[0].Ticket == "" {
		t.Fatalf("1,024-byte file key rejected: %v", err)
	}
	scope.Prefix = strings.Repeat("p", 1021) + "/"
	if _, err := chooser.grant(context.Background(), scope, entries[1:]); err != nil || entries[1].Ticket != "" {
		t.Fatalf("1,024-byte marker rejected or granted a file reference: %v", err)
	}
}

func TestLocalChooserContainment(t *testing.T) {
	if runtime.GOOS == "windows" {
		for _, name := range []string{"NUL", "CON", "PRN.txt", "a:b", "trailing.", "trailing ", "D:stream", "COM1", "lpt².data", "aux .csv", "bad*file"} {
			if safeLocalName(name) || validSaveName(name) {
				t.Errorf("accepted Windows device or special name %q", name)
			}
			if _, err := treePath("folder/" + name); err == nil {
				t.Errorf("accepted a device in a download path %q", name)
			}
		}
	}
	ctx := context.Background()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"relative", dir + string(os.PathSeparator) + "..", dir + string(os.PathSeparator) + "file:stream", `\\host\share\`, `\\?\C:\`, `\\.\NUL`, "/dev", "/proc/self", "/sys"} {
		if root, err := checkedDirectory(path); err == nil {
			root.Close()
			t.Fatalf("accepted unsafe path %q", path)
		}
	}
	folder := filepath.Join(dir, "chosen")
	if err = os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(folder, "note")
	if err = os.WriteFile(file, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	var picker uploadChooser
	scope := uploadScope{ProfileID: "test", Bucket: "test", ConnectionIdentity: "first"}
	loc, err := picker.list(ctx, dir, scope)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := picker.choose(ctx, scope, loc.LocationID, []string{"chosen"}, true, false)
	if err != nil || len(entries) != 1 {
		t.Fatalf("could not review folder: %v", err)
	}
	raw, _ := json.Marshal(entries)
	if strings.Contains(string(raw), "localPath") || strings.Contains(string(raw), "first") {
		t.Fatal("selection exposed local path or file contents")
	}
	grant := picker.grants[entries[0].Ticket]
	if grant == nil {
		t.Fatal("missing grant")
	}
	original := grant.entry.snapshot
	if err = os.Rename(file, file+".old"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(file, original.ModTime(), original.ModTime()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(file)
	if err != nil || sameEntry(original, info) {
		t.Fatal("replacement with identical length and time accepted")
	}
	grant.created = time.Now().Add(-3 * time.Hour)
	picker.prune()
	if len(picker.grants) > 0 {
		t.Fatal("expired grants retained")
	}
	outside := t.TempDir()
	if err = os.Symlink(outside, filepath.Join(dir, "escape")); err == nil {
		if root, err := checkedDirectory(filepath.Join(dir, "escape")); err == nil {
			root.Close()
			t.Fatal("followed parent link")
		}
		loc, err = picker.list(ctx, dir, scope)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = picker.choose(ctx, scope, loc.LocationID, []string{"escape"}, true, false); err == nil {
			t.Fatal("accepted linked folder")
		}
	}
}
