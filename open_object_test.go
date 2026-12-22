package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func openFixture(t *testing.T, handler http.HandlerFunc) (*App, Profile) {
	t.Helper()
	temp := t.TempDir()
	t.Setenv("TEMP", temp)
	t.Setenv("TMPDIR", temp)
	t.Setenv("AWS_MAX_ATTEMPTS", "1")
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	app := journalFixture(t, filepath.Join(temp, "profiles.db"), &journalVault{values: map[string]string{}})
	return app, journalProfile(t, app, server)
}

func TestOpenWithoutContentLength(t *testing.T) {
	const payload = "streamed without a length"
	app, p := openFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"listed"`)
		w.(http.Flusher).Flush()
		fmt.Fprint(w, payload)
	})
	var launches int
	app.openLocalFile = func(name string) error {
		launches++
		data, err := os.ReadFile(name)
		if err != nil || string(data) != payload {
			t.Fatalf("wrong streamed file: %v", err)
		}
		return nil
	}
	result, err := app.openObjectCopy(context.Background(), p.ID, "bucket", "data.txt", `"listed"`, p.Identity)
	if err != nil || launches != 1 {
		t.Fatalf("streamed Open: %d launches: %v", launches, err)
	}
	if done := waitLargeTransfer(t, app, result.ID, "completed"); done.Total != int64(len(payload)) || done.Done != done.Total {
		t.Fatalf("incorrect final byte count: %d of %d", done.Done, done.Total)
	}
}

func TestOpenRoutes(t *testing.T) {
	for _, shell := range []string{"web", "desktop"} {
		t.Run(shell, func(t *testing.T) {
			const body = "the selected data"
			var reads, launches atomic.Int32
			app, p := openFixture(t, func(w http.ResponseWriter, r *http.Request) {
				reads.Add(1)
				if r.Method != "GET" || r.URL.Path != "/bucket/notes/report.txt" || r.Header.Get("If-Match") != "\"listed\"" {
					t.Errorf("unexpected storage request %s %s If-Match %q", r.Method, r.URL.Path, r.Header.Get("If-Match"))
					w.WriteHeader(412)
					return
				}
				w.Header().Set("ETag", "\"listed\"")
				fmt.Fprint(w, body)
			})
			app.openLocalFile = func(file string) error {
				data, err := os.ReadFile(file)
				if err != nil || string(data) != body || filepath.Base(file) != "report.txt" || !strings.HasPrefix(filepath.Base(filepath.Dir(file)), "harbor-open-") {
					t.Fatalf("wrong default application input %s, %v", file, err)
				}
				launches.Add(1)
				return nil
			}
			host := "127.0.0.1:3333"
			h := webHandler(app, host, "session")
			if shell == "desktop" {
				host = "wails.localhost"
				h = desktopHandler(app, nil)
			}
			post := func(route string, fields map[string]string, origin string, auth bool) *httptest.ResponseRecorder {
				input := map[string]string{"ProfileID": p.ID, "Bucket": "bucket", "Key": "notes/report.txt", "ConnectionIdentity": connectionIdentity(p), "ETag": "\"listed\""}
				for k, v := range fields {
					input[k] = v
				}
				data, _ := json.Marshal(input)
				r := httptest.NewRequest("POST", "http://"+host+"/api/"+route, bytes.NewReader(data))
				if auth {
					r.Header.Set("Authorization", "Bearer session")
				}
				r.Header.Set("Origin", origin)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				return w
			}
			origin := "http://" + host
			for _, route := range []string{"open", "object-info"} {
				if got := post(route, nil, "http://unrelated.invalid", true); got.Code != 403 {
					t.Fatal("unexpected origin accepted")
				}
				if shell == "web" && post(route, nil, origin, false).Code != 401 {
					t.Fatal("missing session accepted")
				}
				for _, identity := range []string{"", "stale"} {
					if got := post(route, map[string]string{"ConnectionIdentity": identity, "Kind": "preview"}, origin, true); got.Code != 400 {
						t.Fatalf("%s accepted invalid identity", route)
					}
				}
			}
			for _, field := range []string{"Path", "Name", "Relative"} {
				if got := post("open", map[string]string{field: "client.txt"}, origin, true); got.Code != 400 {
					t.Fatalf("accepted %s", field)
				}
			}
			for _, key := range []string{"folder/", "file.txt.exe", "test.cmd", "file.url", "link.lnk", "app.desktop", "a.txt:stream.txt", "a\u202etxt.txt", "a\\b.txt", "bad\nname.txt", ""} {
				if got := post("open", map[string]string{"Key": key}, origin, true); got.Code != 400 {
					t.Fatalf("accepted key %q", key)
				}
			}
			if reads.Load() != 0 || launches.Load() != 0 {
				t.Fatal("invalid requests reached storage or launcher")
			}
			got := post("open", nil, origin, true)
			if got.Code != 200 || launches.Load() != 1 || reads.Load() != 1 {
				t.Fatalf("Open returned %d: %s", got.Code, got.Body.String())
			}
			var result SaveResult
			if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			jobs := app.Transfers()
			if len(jobs) != 1 || !jobs[0].OpenCopy || jobs[0].ID != result.ID || jobs[0].Status != "completed" || jobs[0].SavedPath != result.Path {
				t.Fatal("Open must leave a completed temporary download in transfer history")
			}
		})
	}
}

func TestOpenFailureCancellationAndRetry(t *testing.T) {
	var launches atomic.Int32
	waiting := make(chan struct{})
	var gotRetry atomic.Bool
	app, p := openFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bucket/stale.txt":
			w.WriteHeader(http.StatusPreconditionFailed)
		case "/bucket/changed.txt":
			w.Header().Set("ETag", "\"new\"")
			fmt.Fprint(w, "other content")
		case "/bucket/cancel.txt":
			if !gotRetry.Swap(true) {
				close(waiting)
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
				}
				return
			}
			fmt.Fprint(w, "retried")
		default:
			fmt.Fprint(w, "no handler")
		}
	})
	app.openLocalFile = func(string) error { launches.Add(1); return errors.New("missing application") }
	open := func(ctx context.Context, key string) error {
		_, err := app.openObjectCopy(ctx, p.ID, "bucket", key, "\"listed\"", connectionIdentity(p))
		return err
	}
	if err := open(context.Background(), "stale.txt"); err == nil || launches.Load() != 0 {
		t.Fatal("a failed transfer was opened")
	}
	if err := open(context.Background(), "changed.txt"); err == nil || launches.Load() != 0 {
		t.Fatal("opened a replacement object from a provider ignoring If-Match")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- open(ctx, "cancel.txt") }()
	select {
	case <-waiting:
	case <-time.After(5 * time.Second):
		t.Fatal("GET did not start")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected cancellation result: %v", err)
	}
	jobs := app.Transfers()
	id := jobs[len(jobs)-1].ID
	deadline := time.Now().Add(5 * time.Second)
	for app.Transfers()[len(jobs)-1].Status != "cancelled" {
		if time.Now().After(deadline) {
			t.Fatal("cancelled Open still running")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := app.RetryTransfer(id); err != nil {
		t.Fatal(err)
	}
	if tr := awaitJournalTransfer(t, app, id); tr.Status != "completed" || launches.Load() != 0 {
		t.Fatalf("retry should only save the copy: %s %s", tr.Status, tr.Error)
	}
	if err := open(context.Background(), "unassociated.txt"); err == nil || !strings.Contains(err.Error(), "missing application") || launches.Load() != 1 {
		t.Fatalf("missing default association was not reported: %v", err)
	}
}

func TestObjectPanels(t *testing.T) {
	app, p := openFixture(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.Method == "HEAD":
			if r.Header.Get("If-Match") != "\"listed\"" {
				t.Error("missing HEAD precondition")
			}
			w.Header().Set("Content-Length", "13")
			w.Header().Set("x-amz-meta-purpose", "fixture")
		case r.Method != "GET":
			t.Errorf("unexpected mutation %s", r.Method)
			w.WriteHeader(400)
		case q.Has("acl"):
			fmt.Fprint(w, "<AccessControlPolicy><AccessControlList><Grant><Grantee><ID>tester</ID></Grantee><Permission>READ</Permission></Grant></AccessControlList></AccessControlPolicy>")
		case q.Has("tagging"):
			fmt.Fprint(w, "<Tagging><TagSet><Tag><Key>team</Key><Value>storage</Value></Tag></TagSet></Tagging>")
		case q.Has("versions"):
			if q.Get("prefix") != "one.txt" || q.Get("max-keys") != "100" {
				t.Error("version listing must be scoped and bounded")
			}
			fmt.Fprint(w, "<ListVersionsResult><Version><Key>one.txt</Key><VersionId>v1</VersionId><IsLatest>true</IsLatest><Size>13</Size></Version><Version><Key>one.txt.bak</Key><VersionId>sibling</VersionId></Version></ListVersionsResult>")
		default:
			if r.Header.Get("If-Match") != "\"listed\"" || r.Header.Get("Range") == "" {
				t.Error("preview must be bounded and conditional")
			}
			switch r.URL.Path {
			case "/bucket/data.bin":
				w.Write([]byte{0, 1, 2})
			case "/bucket/pixel.png":
				w.Write([]byte("\x89PNG\r\n\x1a\n"))
			case "/bucket/long.txt":
				fmt.Fprint(w, strings.Repeat("a", 65535)+"€more")
			default:
				fmt.Fprint(w, "<b>data</b>")
			}
		}
	})
	get := func(kind, key string) objectPanel {
		t.Helper()
		out, err := app.objectInfo(context.Background(), p.ID, "bucket", key, "\"listed\"", connectionIdentity(p), kind)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for kind, expected := range map[string]string{"headers": "x-amz-meta-purpose fixture", "permissions": "READ", "tags": "team storage", "versions": "v1 Current"} {
		v := get(kind, "one.txt")
		if rows := fmt.Sprint(v.Rows); !strings.Contains(rows, expected) || strings.Contains(rows, "sibling") {
			t.Errorf("%s: %s", kind, rows)
		}
	}
	if v := get("preview", "one.txt"); v.Text != "<b>data</b>" || v.Image != "" {
		t.Fatal("unexpected text preview")
	}
	if v := get("preview", "data.bin"); v.Text != "" || v.Image != "" || v.Notice == "" {
		t.Fatal("binary rendered as text")
	}
	if v := get("preview", "pixel.png"); !strings.HasPrefix(v.Image, "data:image/png;base64,") {
		t.Fatal("no PNG preview")
	}
	if v := get("preview", "long.txt"); len(v.Text) != 65535 || v.Notice == "" {
		t.Fatal("truncated preview damaged UTF-8")
	}
	if _, err := app.objectInfo(context.Background(), p.ID, "bucket", "one.txt", "", connectionIdentity(p), "edit"); err == nil {
		t.Error("unknown panel accepted")
	}
}
