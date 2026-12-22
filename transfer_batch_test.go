package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newBatchFixture(t *testing.T) (*App, func(string, int) *transferBatch) {
	t.Helper()
	a := NewApp()
	a.profiles = []Profile{{ID: "one"}, {ID: "two"}}
	a.initDesktopBatches()
	return a, func(owner string, n int) *transferBatch {
		t.Helper()
		identity, _ := a.connectionIdentity(owner)
		token, err := a.startBatch(batchRequest{Direction: "download", ProfileID: owner, Bucket: "bucket", ConnectionIdentity: identity, Count: n})
		if err != nil {
			t.Fatal(err)
		}
		return a.batches.live[token]
	}
}

func TestBatchProgressAcrossConnections(t *testing.T) {
	a, start := newBatchFixture(t)
	now := time.Now()
	first := start("one", 2)
	first.jobs["a"] = &Transfer{Status: "completed", Total: 100, Done: 100}
	for i := range 4 {
		p, events := a.batchProgress(now.Add(time.Duration(i) * time.Second))
		if p.mode != progressUnknown || len(events) != 0 {
			t.Fatalf("success during gap: %v %v", p, events)
		}
	}
	first.jobs["b"] = &Transfer{Status: "running", Total: 300, Done: 100}
	if err := a.finishBatch(batchRequest{ID: first.id}); err != nil {
		t.Fatal(err)
	}
	if p, _ := a.batchProgress(now); p != (desktopProgress{progressNormal, 500}) {
		t.Fatalf("completed sibling omitted: %v", p)
	}
	other := start("two", 1)
	other.jobs["c"] = &Transfer{Status: "queued"}
	if err := a.finishBatch(batchRequest{ID: other.id}); err != nil {
		t.Fatal(err)
	}
	if p, _ := a.batchProgress(now); p.mode != progressUnknown {
		t.Fatalf("unknown size %v", p)
	}
	other.jobs["c"] = &Transfer{Status: "running", Total: 600, Done: 500}
	if p, _ := a.batchProgress(now); p != (desktopProgress{progressNormal, 700}) {
		t.Fatalf("mixed accounts: %v", p)
	}
	first.jobs["b"].Done = 300
	other.jobs["c"].Done = 600
	if p, e := a.batchProgress(now); p.permille >= 1000 || len(e) != 0 {
		t.Fatalf("published before confirmation: %v %v", p, e)
	}
	other.jobs["c"].Status = "completed"
	if p, e := a.batchProgress(now); p.mode != progressNormal || len(e) != 1 || e[0].ID != other.id || e[0].Completed != 1 {
		t.Fatalf("other complete: %v %v", p, e)
	}
	first.jobs["b"].Status = "stopped"
	if p, e := a.batchProgress(now); p.mode != progressPaused || len(e) != 1 || e[0].Stopped != 1 || e[0].Completed != 1 {
		t.Fatalf("paused: %v %v", p, e)
	}
	if _, e := a.batchProgress(now); len(e) > 0 {
		t.Fatal("duplicate stopped event")
	}
	first.jobs["b"].Status = "cancelled"
	if p, e := a.batchProgress(now); p.mode != progressClear || len(e) > 0 || len(a.batches.live) > 0 {
		t.Fatalf("cancel did not clear: %v %v", p, e)
	}
}

func TestBatchEndAndLateResults(t *testing.T) {
	a, start := newBatchFixture(t)
	now := time.Now()
	b := start("one", 3)
	r := httptest.NewRequest("POST", "/api/download", nil)
	req, done, err := a.batchItem(r, b.id)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.finishBatch(batchRequest{ID: b.id, Folders: 1, Skipped: 1, Failed: 1}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = a.batchItem(r, b.id); err == nil {
		t.Fatal("accepted entry after seal")
	}
	if _, events := a.batchProgress(now); len(events) != 0 {
		t.Fatal("reported before outstanding request returned")
	}
	a.noteFolder(req.Context())
	done(false)
	p, e := a.batchProgress(now)
	if p.mode != progressError || len(e) != 1 || e[0].Skipped != 1 || e[0].Markers != 1 || e[0].Folders != 1 || e[0].Failed != 1 {
		t.Fatalf("missing preparation results %v %v", p, e)
	}
	if p, e = a.batchProgress(now.Add(5 * time.Second)); p.mode != progressClear || len(e) != 0 {
		t.Fatal("stale error or replay")
	}
	for _, in := range []batchRequest{{}, {Folders: 1}, {Stopped: true}} {
		b = start("one", 1)
		in.ID = b.id
		if err = a.finishBatch(in); err != nil {
			t.Fatal(err)
		}
		_, events := a.batchProgress(now)
		if len(events) != 1 || events[0].Interrupted != in.Stopped || (events[0].Failed == 0) != in.Stopped {
			t.Fatalf("misleading summary: %+v", events)
		}
	}
	b = start("two", 2)
	b.jobs["a"] = &Transfer{Status: "running", Total: 5}
	a.abandonOpenBatches()
	if p, e := a.batchProgress(now); p.mode != progressNormal || len(e) != 0 {
		t.Fatal("refresh interrupted admitted work")
	}
	b.jobs["a"].Status = "completed"
	if p, e := a.batchProgress(now); p.mode != progressClear || len(e) != 0 {
		t.Fatal("replayed on reload")
	}
	unclaimed := start("one", 1)
	if p, e := a.batchProgress(now.Add(time.Minute)); p.mode != progressClear || len(e) != 0 || a.batches.live[unclaimed.id] != nil {
		t.Fatalf("lost start reply left stale progress: %+v %+v", p, e)
	}
	b = start("one", 1)
	_, finish, err := a.batchItem(r, b.id)
	if err != nil {
		t.Fatal(err)
	}
	finish(false)
	if p, e := a.batchProgress(now.Add(time.Minute)); p.mode != progressUnknown || len(e) != 0 {
		t.Fatalf("expired pending overwrite review: %+v %+v", p, e)
	}
	if p, e := a.batchProgress(now.Add(3 * time.Hour)); p.mode != progressError || len(e) != 1 || e[0].Failed == 0 {
		t.Fatal("abandoned review")
	}
}

func TestBatchPreservesAttemptResults(t *testing.T) {
	a, start := newBatchFixture(t)
	b := start("one", 2)
	previous := Transfer{ID: "a", ProfileID: "one", Status: "failed"}
	task := previous
	b.jobs["a"] = &task
	b.jobs["b"] = &Transfer{ID: "b", Status: "completed", Total: 8, Done: 8}
	if err := a.finishBatch(batchRequest{ID: b.id}); err != nil {
		t.Fatal(err)
	}
	task.Status = "queued"
	a.retryBatchLocked(&task, previous)
	task.Status = "completed"
	p, events := a.batchProgress(time.Now())
	if len(events) != 2 || p.mode != progressClear {
		t.Fatalf("attempts: %v %+v", p, events)
	}
	for _, e := range events {
		if e.Completed != 1 || (e.ID == b.id) != (e.Failed == 1) {
			t.Fatalf("incorrect attempt result %+v", e)
		}
	}
	if len(a.batches.live) != 0 {
		t.Fatal("retained terminal batches")
	}
}

func TestBatchProgressOmitsCancelledAndRetriedAttempts(t *testing.T) {
	a, start := newBatchFixture(t)
	now := time.Now()
	b := start("one", 3)
	b.jobs["cancel"] = &Transfer{Status: "cancelled", Total: 1000, Done: 100}
	b.jobs["fail"] = &Transfer{ID: "fail", ProfileID: "one", Status: "failed", Total: 1000}
	active := &Transfer{ID: "live", Status: "running", Total: 10, Done: 5}
	b.jobs["live"] = active
	if err := a.finishBatch(batchRequest{ID: b.id}); err != nil {
		t.Fatal(err)
	}
	if p, e := a.batchProgress(now); p != (desktopProgress{progressError, 500}) || len(e) != 0 {
		t.Fatalf("inactive files skewed byte progress: %v %+v", p, e)
	}
	active.Status = "stopped"
	if p, e := a.batchProgress(now); p.mode != progressError || len(e) != 1 || e[0].Failed != 1 || e[0].Stopped != 1 || e[0].Cancelled != 1 {
		t.Fatalf("original outcomes: %v %+v", p, e)
	}
	task := b.jobs["fail"]
	previous := *task
	task.Status = "queued"
	a.retryBatchLocked(task, previous)
	task.Status = "completed"
	if p, e := a.batchProgress(now); p != (desktopProgress{progressPaused, 500}) || len(e) != 1 || e[0].Completed != 1 {
		t.Fatalf("retry did not restore paused state: %v %+v", p, e)
	}
	active.Status = "running"
	if p, e := a.batchProgress(now); p != (desktopProgress{progressNormal, 500}) || len(e) != 0 {
		t.Fatalf("resume retained stale attempts: %v %+v", p, e)
	}
	active.Status = "completed"
	if p, e := a.batchProgress(now); p.mode != progressClear || len(e) != 0 {
		t.Fatalf("stale failure after completion: %v %+v", p, e)
	}
}

type disconnectedBatchWriter struct{ *httptest.ResponseRecorder }

func (disconnectedBatchWriter) Write([]byte) (int, error) { return 0, context.Canceled }

func TestBatchLostStart(t *testing.T) {
	a, _ := newBatchFixture(t)
	identity, _ := a.connectionIdentity("one")
	body, err := json.Marshal(batchRequest{Direction: "upload", Bucket: "bucket", ProfileID: "one", ConnectionIdentity: identity, Count: 1})
	if err != nil {
		t.Fatal(err)
	}
	w := disconnectedBatchWriter{httptest.NewRecorder()}
	a.serveBatch(w, httptest.NewRequest("POST", "/api/desktop-batch", bytes.NewReader(body)))
	if w.Code != 200 || len(a.batches.live) != 0 {
		t.Fatalf("lost start leaked a reservation: %d, %d", w.Code, len(a.batches.live))
	}
}

func TestBatchDesktopTransport(t *testing.T) {
	var writes atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "PUT":
			writes.Add(1)
			w.Header().Set("ETag", "fixture")
		case "GET":
			http.ServeContent(w, r, "a.txt", time.Time{}, strings.NewReader("batch fixture"))
		default:
			t.Errorf("unexpected %s", r.Method)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	a := journalFixture(t, filepath.Join(dir, "app.db"), &journalVault{values: map[string]string{}})
	profile := journalProfile(t, a, server)
	h := desktopHandler(a, &desktopDialogs{})
	post := func(route, token string, in any, want int, dest any) {
		t.Helper()
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "http://wails.localhost/api/"+route, bytes.NewReader(raw))
		if token != "" {
			r.Header.Set("X-Harbor-Batch", token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s status %d: %s", route, w.Code, w.Body)
		}
		if dest != nil {
			if err = json.Unmarshal(w.Body.Bytes(), dest); err != nil {
				t.Fatal(err)
			}
		}
	}
	input := batchRequest{Direction: "upload", ProfileID: profile.ID, ConnectionIdentity: profile.Identity, Bucket: "bucket", Count: 1}
	var token string
	post("desktop-batch", "", input, 200, &token)
	if !validTransferID(token) {
		t.Fatal("bad batch ID")
	}
	entry := map[string]string{"ProfileID": profile.ID, "ConnectionIdentity": profile.Identity, "Key": "empty/", "Bucket": "other"}
	post("upload-folder", token, entry, 400, nil)
	if writes.Load() != 0 {
		t.Fatal("mismatched marker mutated storage")
	}
	post("desktop-batch", "", batchRequest{ID: token, Skipped: 1}, 200, nil)
	if p, e := a.batchProgress(time.Now()); p.mode != progressError || len(e) != 1 || e[0].Failed != 1 {
		t.Fatal("lost server-side failure")
	}
	post("desktop-batch", "", input, 200, &token)
	entry["Bucket"] = "bucket"
	post("upload-folder", token, entry, 200, nil)
	if p, e := a.batchProgress(time.Now()); p.mode != progressUnknown || len(e) != 0 {
		t.Fatal("reported before seal")
	}
	post("desktop-batch", "", batchRequest{ID: token, Folders: 1}, 200, nil)
	// Lost close acknowledgement. Even a changed duplicate cannot rewrite
	// the accepted summary, or resurrect it after retirement.
	post("desktop-batch", "", batchRequest{ID: token, Failed: 1}, 200, nil)
	post("upload-folder", token, entry, 400, nil)
	p, e := a.batchProgress(time.Now())
	if p.mode != progressClear || len(e) != 1 || e[0].Failed != 0 || e[0].Markers != 1 || e[0].Folders != 1 || writes.Load() != 1 {
		t.Fatalf("marker-only %v %v", p, e)
	}
	post("desktop-batch", "", batchRequest{ID: token, Folders: 1}, 200, nil)
	if p, e := a.batchProgress(time.Now()); p.mode != progressClear || len(e) != 0 || writes.Load() != 1 {
		t.Fatalf("duplicate result after close retry %v %v", p, e)
	}
	input.Direction = "download"
	input.Count = 2
	post("desktop-batch", "", input, 200, &token)
	entry["Key"] = "a.txt"
	entry["Name"] = "a.txt"
	entry["Path"] = dir
	var save SaveResult
	post("download", token, entry, 200, &save)
	if finished := awaitJournalTransfer(t, a, save.ID); finished.Status != "completed" {
		t.Fatal(finished.Error)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(data) != "batch fixture" {
		t.Fatal("wrong downloaded data")
	}
	if _, events := a.batchProgress(time.Now()); len(events) != 0 {
		t.Fatal("premature success between real files")
	}
	post("download", token, entry, 200, &save)
	if !save.NeedsOverwrite {
		t.Fatal("batch tag bypassed overwrite")
	}
	post("desktop-batch", "", batchRequest{ID: token, Skipped: 1}, 200, nil)
	if p, e := a.batchProgress(time.Now()); p.mode != progressClear || len(e) != 1 || e[0].Completed != 1 || e[0].Skipped != 1 || e[0].Failed != 0 {
		t.Fatalf("skipped download %v %v", p, e)
	}
	// Wrong batch scope must fail before disclosing overwrite state,
	// touching a local grant, or reading an upload body.
	post("desktop-batch", "", input, 200, &token)
	entry["Bucket"] = "other"
	for _, route := range []string{"download", "upload-local"} {
		var response map[string]string
		post(route, token, entry, 400, &response)
		if !strings.Contains(response["error"], "match the transfer review") {
			t.Fatalf("%s checked the wrong scope too late: %v", route, response)
		}
	}
	body := strings.NewReader("do not stage")
	raw := httptest.NewRequest("POST", "http://wails.localhost/api/upload?key=upload&profile="+profile.ID+"&bucket=bucket&identity="+profile.Identity, body)
	raw.Header.Set("X-Harbor-Batch", token)
	response := httptest.NewRecorder()
	h.ServeHTTP(response, raw)
	if response.Code != 400 || !strings.Contains(response.Body.String(), "match the transfer review") || body.Len() != len("do not stage") {
		t.Fatal("mismatched batch reached upload staging")
	}
	post("desktop-batch", "", batchRequest{ID: token}, 200, nil)
	browser := webHandler(a, "localhost", "session")
	r := httptest.NewRequest("POST", "http://localhost/api/desktop-batch", strings.NewReader("{}"))
	r.Header.Set("Authorization", "Bearer session")
	w := httptest.NewRecorder()
	browser.ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatal("private batch API reachable in browser")
	}
}

func TestBatchOverlappingDownloadAndRetry(t *testing.T) {
	t.Setenv("AWS_MAX_ATTEMPTS", "1")
	var fail atomic.Bool
	fail.Store(true)
	blocked, release := make(chan struct{}, 1), make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bucket/slow":
			select {
			case blocked <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		case "/bucket/retry":
			if fail.Load() {
				http.Error(w, "fixture denied", http.StatusForbidden)
				return
			}
		}
		http.ServeContent(w, r, "fixture", time.Time{}, strings.NewReader("confirmed"))
	}))
	defer server.Close()
	unblock := func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}
	defer unblock()
	dir := t.TempDir()
	a := journalFixture(t, filepath.Join(dir, "app.db"), &journalVault{values: map[string]string{}})
	one, two := journalProfile(t, a, server), journalProfile(t, a, server)
	a.initDesktopBatches()
	submit := func(owner Profile, keys ...string) (string, []string) {
		t.Helper()
		token, err := a.startBatch(batchRequest{ProfileID: owner.ID, ConnectionIdentity: owner.Identity, Bucket: "bucket", Direction: "download", Count: len(keys)})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, key := range keys {
			req, finish, err := a.batchItem(httptest.NewRequest("POST", "/api/download", nil), token)
			if err != nil {
				t.Fatal(err)
			}
			save, err := a.queueDownloadTo(requestBatch(req.Context()), owner.ID, "bucket", key, dir, key, false, owner.Identity)
			finish(err != nil)
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, save.ID)
		}
		if err := a.finishBatch(batchRequest{ID: token}); err != nil {
			t.Fatal(err)
		}
		return token, ids
	}
	slow, jobs := submit(one, "slow")
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("first connection did not start")
	}
	mixed, pair := submit(two, "ok", "retry")
	if awaitJournalTransfer(t, a, pair[0]).Status != "completed" || awaitJournalTransfer(t, a, pair[1]).Status != "failed" {
		t.Fatal("expected partial failure")
	}
	if p, e := a.batchProgress(time.Now()); p.mode != progressError || len(e) != 1 || e[0].ID != mixed || e[0].Failed != 1 || e[0].Completed != 1 {
		t.Fatalf("partial failure %v %+v", p, e)
	}
	fail.Store(false)
	if err := a.RetryTransfer(pair[1]); err != nil {
		t.Fatal(err)
	}
	if awaitJournalTransfer(t, a, pair[1]).Status != "completed" {
		t.Fatal("retry failed")
	}
	if p, e := a.batchProgress(time.Now()); p.mode != progressUnknown || len(e) != 1 || e[0].ID == mixed || e[0].Completed != 1 {
		t.Fatalf("retry %v %+v", p, e)
	}
	unblock()
	if awaitJournalTransfer(t, a, jobs[0]).Status != "completed" {
		t.Fatal("first transfer failed")
	}
	if p, e := a.batchProgress(time.Now()); p.mode != progressClear || len(e) != 1 || e[0].ID != slow || e[0].Completed != 1 {
		t.Fatalf("last transfer %v %+v", p, e)
	}
	if _, e := a.batchProgress(time.Now()); len(e) != 0 {
		t.Fatal("duplicate event")
	}
}

func TestBatchRestoredStopAndShutdown(t *testing.T) {
	a := NewApp()
	a.ctx, a.appCancel = context.WithCancel(context.Background())
	a.transfers["old"] = &Transfer{ID: "old", Status: "failed"}
	a.transfers["paused"] = &Transfer{ID: "paused", Status: "stopped"}
	a.initDesktopBatches()
	if p, e := a.batchProgress(time.Now()); p.mode != progressPaused || len(e) != 0 {
		t.Fatal("replayed history on restart")
	}
	a.transfers["paused"].Status = "cancelled"
	if p, e := a.batchProgress(time.Now()); p.mode != progressClear || len(e) != 0 {
		t.Fatal("stale paused indicator")
	}
	last := desktopProgress{mode: progressNormal}
	a.monitorDesktop(func(p desktopProgress, _ []batchSummary) { last = p })
	if err := a.shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if last.mode != progressClear {
		t.Fatal("shutdown did not request clear")
	}
}
