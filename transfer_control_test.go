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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func requireTransferControl(t *testing.T, a *App, mode string, ids []string, count int) {
	t.Helper()
	result, err := a.controlTransfers(mode, ids)
	if err != nil || result.Affected != count || len(result.Errors) != 0 {
		t.Fatalf("%s affected %d, want %d, errors %v, %v", mode, result.Affected, count, result.Errors, err)
	}
}

func TestTransferControlStopsQueuedAndRunning(t *testing.T) {
	for _, shell := range []string{"web", "desktop"} {
		t.Run(shell, func(t *testing.T) {
			var hold atomic.Bool
			hold.Store(true)
			entered := make(chan struct{})
			var once sync.Once
			const payload = "transfer controls fixture"
			app, profile := openFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if hold.Load() {
					if r.URL.Path != "/bucket/active.txt" {
						t.Error("a queued task started without a slot")
					}
					once.Do(func() { close(entered) })
					select {
					case <-r.Context().Done():
					case <-time.After(8 * time.Second):
						t.Error("Stop did not interrupt the request")
					}
					return
				}
				fmt.Fprint(w, payload)
			})
			// Leave one worker slot available so the second download really waits.
			var leases []func()
			for i := 1; i < cap(app.tuning().activeTransfers); i++ {
				release, err := app.acquireActiveTransfer(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				leases = append(leases, release)
			}
			defer func() {
				for _, release := range leases {
					release()
				}
			}()
			dir := t.TempDir()
			queue := func(key string) string {
				t.Helper()
				result, err := app.QueueDownloadTo(profile.ID, "bucket", key, dir, key, false, profile.Identity)
				if err != nil {
					t.Fatal(err)
				}
				return result.ID
			}
			failed := journalEntry(t, app, profile, "download", "failed.txt")
			failed.Status = "failed"
			checkpoint(t, app, failed)
			active := queue("active.txt")
			awaitRetrySignal(t, entered)
			queued := queue("queued.txt")
			waitLargeTransfer(t, app, queued, "queued")

			host := "127.0.0.1:8080"
			handler := webHandler(app, host, "fixture-session")
			if shell == "desktop" {
				host = "wails.localhost"
				handler = desktopHandler(app, nil)
			}
			post := func(body, origin string, authenticated bool) *httptest.ResponseRecorder {
				t.Helper()
				rec := httptest.NewRecorder()
				req := httptest.NewRequest("POST", "http://"+host+"/api/transfer-control", strings.NewReader(body))
				req.Header.Set("Origin", origin)
				if authenticated {
					req.Header.Set("Authorization", "Bearer fixture-session")
				}
				handler.ServeHTTP(rec, req)
				return rec
			}
			if got := post("{\"Mode\":\"stop\"}", "http://unrelated.invalid", true); got.Code != 403 {
				t.Fatalf("foreign origin received %d", got.Code)
			}
			if shell == "web" && post("{\"Mode\":\"stop\"}", "http://"+host, false).Code != 401 {
				t.Fatal("unauthenticated bulk action accepted")
			}
			control := func(mode string, count int) {
				t.Helper()
				rec := post(fmt.Sprintf("{\"Mode\":%q}", mode), "http://"+host, true)
				var result transferControlResult
				err := json.Unmarshal(rec.Body.Bytes(), &result)
				if rec.Code != 200 || err != nil || result.Affected != count || len(result.Errors) != 0 {
					t.Fatalf("%s returned %d: %s", mode, rec.Code, rec.Body.String())
				}
			}
			control("stop", 2)
			for _, id := range []string{active, queued} {
				waitLargeTransfer(t, app, id, "stopped")
			}
			hold.Store(false)
			control("start", 2)
			control("start", 0)
			for _, id := range []string{active, queued} {
				done := waitLargeTransfer(t, app, id, "completed")
				if data, err := os.ReadFile(done.SavedPath); err != nil || string(data) != payload {
					t.Fatalf("resumed file bytes differ: %v", err)
				}
			}
			control("cancel", 0)
			waitLargeTransfer(t, app, failed.ID, "failed")
		})
	}
}

func TestStoppedDownloadKeepsVerifiedRangesAcrossRestart(t *testing.T) {
	t.Setenv("AWS_MAX_ATTEMPTS", "1")
	payload := bytes.Repeat([]byte("stop-and-resume-"), int(parallelDownloadThreshold)/16+1)
	var hold atomic.Bool
	hold.Store(true)
	var firstRangeRequests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", "\"fixture\"")
		var first int64
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &first); err == nil {
			if first == 0 {
				firstRangeRequests.Add(1)
			} else if hold.Load() {
				select {
				case <-r.Context().Done():
				case <-time.After(8 * time.Second):
					t.Error("Stopped range did not unwind")
				}
				return
			}
		}
		http.ServeContent(w, r, "ranges.bin", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	db := filepath.Join(t.TempDir(), "temporary.db")
	vault := &journalVault{values: map[string]string{}}
	app := journalFixture(t, db, vault)
	p := journalProfile(t, app, server)
	result, err := app.QueueDownloadTo(p.ID, "bucket", "ranges.bin", t.TempDir(), "ranges.bin", false, p.Identity)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		app.mu.Lock()
		verified := checkpointBytes(app.transfers[result.ID].checkpoint)
		app.mu.Unlock()
		if verified == downloadChunkSize {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the first range did not become durable")
		}
		time.Sleep(5 * time.Millisecond)
	}
	requireTransferControl(t, app, "stop", nil, 1)
	stopped := waitLargeTransfer(t, app, result.ID, "stopped")
	if !stopped.Resumable || stopped.Done != downloadChunkSize {
		t.Fatalf("Stop lost verified progress: %d bytes", stopped.Done)
	}
	if err := app.shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	reopened := journalFixture(t, db, vault)
	if restored := reopened.Transfers()[0]; restored.Status != "stopped" || restored.Done != downloadChunkSize {
		t.Fatalf("stopped journal entry restored as %s with %d bytes", restored.Status, restored.Done)
	}
	hold.Store(false)
	requireTransferControl(t, reopened, "start", nil, 1)
	done := waitLargeTransfer(t, reopened, result.ID, "completed")
	data, err := os.ReadFile(done.SavedPath)
	if err != nil || !bytes.Equal(data, payload) || firstRangeRequests.Load() != 1 || done.ResumedBytes != downloadChunkSize {
		t.Fatalf("resume did not reuse the verified range, requests=%d bytes=%d err=%v", firstRangeRequests.Load(), done.ResumedBytes, err)
	}
}

func TestCancelAllCleansOnlyReviewedStoppedWork(t *testing.T) {
	var aborts atomic.Int32
	app, p := openFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/bucket/upload" || r.URL.Query().Get("uploadId") != "owned-upload" {
			t.Errorf("unexpected cancellation request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
			return
		}
		aborts.Add(1)
		w.WriteHeader(204)
	})
	upload := journalEntry(t, app, p, "upload", "upload")
	upload.Status = "stopped"
	upload.multipartID, upload.multipartScope = "owned-upload", multipartScope(p.Endpoint, p.Region, p.PathStyle)
	upload.checkpoint = &transferCheckpoint{Kind: "upload", ChunkSize: resumableUploadPartSize, Blocks: map[int]string{0: "fixture"}, Size: parallelDownloadThreshold}
	if err := os.WriteFile(upload.Path, []byte("staged source"), 0600); err != nil {
		t.Fatal(err)
	}
	checkpoint(t, app, upload)
	download := journalEntry(t, app, p, "download", "download")
	download.Status = "stopped"
	destination := filepath.Join(t.TempDir(), "existing.txt")
	download.destination = &downloadTarget{Path: destination, Overwrite: true}
	download.partialPath = app.partialDownloadPath(*download)
	for file, body := range map[string]string{destination: "keep the original", download.partialPath: "Harbor partial"} {
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	partial := download.partialPath
	checkpoint(t, app, download)
	// Neither an already completed download nor a neighboring file belongs to
	// this cancellation, even if the caller included a stale completed ID.
	complete := journalEntry(t, app, p, "download", "already-saved")
	complete.Status = "completed"
	complete.SavedPath = filepath.Join(filepath.Dir(destination), "already-saved")
	complete.destination = &downloadTarget{Path: complete.SavedPath}
	unrelated := filepath.Join(filepath.Dir(destination), ".harbor-download-unrelated")
	for _, file := range []string{complete.SavedPath, unrelated} {
		if err := os.WriteFile(file, []byte("preserve"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	checkpoint(t, app, complete)
	later := journalEntry(t, app, p, "download", "queued-after-review")
	later.Status = "queued"
	checkpoint(t, app, later)

	requireTransferControl(t, app, "cancel", []string{upload.ID, download.ID, complete.ID}, 2)
	canceledUpload := waitLargeTransfer(t, app, upload.ID, "cancelled")
	waitLargeTransfer(t, app, download.ID, "cancelled")
	waitLargeTransfer(t, app, later.ID, "queued")
	waitLargeTransfer(t, app, complete.ID, "completed")
	for _, file := range []string{complete.SavedPath, unrelated} {
		if data, err := os.ReadFile(file); err != nil || string(data) != "preserve" {
			t.Fatalf("Cancel All changed %s: %v", filepath.Base(file), err)
		}
	}
	if canceledUpload.checkpoint != nil || canceledUpload.Resumable || aborts.Load() != 1 {
		t.Fatal("Cancel did not retire the recorded multipart upload")
	}
	if data, err := os.ReadFile(upload.Path); err != nil || string(data) != "staged source" {
		t.Fatal("Cancel changed the staged source needed for manual retry")
	}
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Fatal("Cancel left the owned partial download")
	}
	f, err := os.Open(destination)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil || string(data) != "keep the original" {
		t.Fatal("Cancel changed an existing destination")
	}
}

func TestCancelAllBoundsMultipartCleanup(t *testing.T) {
	entered := make(chan string, 3)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	app, p := openFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("unexpected request: %s", r.Method)
			w.WriteHeader(400)
			return
		}
		entered <- r.URL.Query().Get("uploadId")
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusNoContent)
	})
	defer unblock()
	var ids []string
	for _, key := range []string{"one", "two", "three"} {
		tr := journalEntry(t, app, p, "upload", key)
		tr.Status = "stopped"
		tr.multipartID, tr.multipartScope = key, multipartScope(p.Endpoint, p.Region, p.PathStyle)
		checkpoint(t, app, tr)
		ids = append(ids, tr.ID)
	}
	requireTransferControl(t, app, "cancel", nil, len(ids))
	for range 2 {
		select {
		case <-entered:
		case <-time.After(4 * time.Second):
			t.Fatal("two cancellation requests did not start")
		}
	}
	if n := app.TransferTuningStatus().Scheduler.ActiveControl; n != 2 {
		t.Fatalf("%d control slots in use, expected 2", n)
	}
	select {
	case <-entered:
		t.Fatal("third abort bypassed the control limit")
	default:
	}
	unblock()
	for _, job := range ids {
		waitLargeTransfer(t, app, job, "cancelled")
	}
	if len(entered) != 1 {
		t.Fatal("remaining abort was not issued")
	}
}

func TestStoppedDownloadWithoutPartialRestartsSafely(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "fresh")
	}))
	defer server.Close()
	db := filepath.Join(t.TempDir(), "fixture.db")
	vault := &journalVault{values: map[string]string{}}
	app := journalFixture(t, db, vault)
	p := journalProfile(t, app, server)
	tr := journalEntry(t, app, p, "download", "missing-partial.txt")
	tr.Status = "stopped"
	tr.checkpoint = &transferCheckpoint{Kind: "download", Version: 1, FileAttempt: 1,
		Scope: multipartScope(p.Endpoint, p.Region, p.PathStyle), ETag: "previous",
		Size: parallelDownloadThreshold, ChunkSize: downloadChunkSize, Blocks: map[int]string{0: strings.Repeat("0", 64)}}
	checkpoint(t, app, tr)
	if err := app.shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	reopened := journalFixture(t, db, vault)
	if stopped := reopened.Transfers()[0]; stopped.Resumable || stopped.Done != 0 {
		t.Fatal("restore offered progress for an absent partial")
	}
	requireTransferControl(t, reopened, "start", nil, 1)
	done := waitLargeTransfer(t, reopened, tr.ID, "completed")
	if data, err := os.ReadFile(tr.Path); err != nil || string(data) != "fresh" || done.ResumedBytes != 0 {
		t.Fatalf("fresh download failed: %v", err)
	}
}

func TestCancelAllCanSupersedeStop(t *testing.T) {
	app, _, release, id := shutdownFixture(t)
	requireTransferControl(t, app, "stop", nil, 1)
	waitLargeTransfer(t, app, id, "stopping")
	requireTransferControl(t, app, "start", nil, 0)
	requireTransferControl(t, app, "cancel", nil, 1)
	waitLargeTransfer(t, app, id, "cancelling")
	release()
	waitLargeTransfer(t, app, id, "cancelled")
}

func TestStopAllRetainsAcknowledgedUploadParts(t *testing.T) {
	var hold atomic.Bool
	hold.Store(true)
	var requests [5]atomic.Int32
	var initiated, listed, completed, aborted atomic.Int32
	app, p := openFixture(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.Method == "POST" && q.Has("uploads"):
			initiated.Add(1)
			fmt.Fprint(w, "<InitiateMultipartUploadResult><UploadId>same-upload</UploadId></InitiateMultipartUploadResult>")
		case r.Method == "HEAD":
			w.WriteHeader(404)
		case q.Get("uploadId") != "same-upload":
			t.Error("a transfer request lost its recorded multipart upload")
			w.WriteHeader(400)
		case r.Method == "PUT":
			n, _ := strconv.Atoi(q.Get("partNumber"))
			if n < 1 || n >= len(requests) {
				t.Error("unexpected part number")
				w.WriteHeader(400)
				return
			}
			requests[n].Add(1)
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				return
			}
			if n != 1 && hold.Load() {
				select {
				case <-r.Context().Done():
				case <-time.After(8 * time.Second):
					t.Error("Stop did not interrupt a pending upload part")
				}
				return
			}
			w.Header().Set("ETag", fmt.Sprintf("\"part-%d\"", n))
		case r.Method == "GET":
			listed.Add(1)
			fmt.Fprintf(w, "<ListPartsResult><Part><PartNumber>1</PartNumber><ETag>\"part-1\"</ETag><Size>%d</Size></Part></ListPartsResult>", resumableUploadPartSize)
		case r.Method == "POST":
			completed.Add(1)
			fmt.Fprint(w, "<CompleteMultipartUploadResult><ETag>completed</ETag></CompleteMultipartUploadResult>")
		case r.Method == "DELETE":
			aborted.Add(1)
			w.WriteHeader(204)
		default:
			w.WriteHeader(400)
		}
	})
	source := filepath.Join(t.TempDir(), "upload.bin")
	file, err := os.Create(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(parallelDownloadThreshold); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	id, err := app.QueueLocalUpload(context.Background(), p.ID, "bucket", "upload.bin", source)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		app.mu.Lock()
		verified := checkpointBytes(app.transfers[id].checkpoint)
		app.mu.Unlock()
		if verified == resumableUploadPartSize {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("part one was never acknowledged")
		}
		time.Sleep(5 * time.Millisecond)
	}
	requireTransferControl(t, app, "stop", nil, 1)
	stopped := waitLargeTransfer(t, app, id, "stopped")
	if !stopped.Resumable || stopped.Done != resumableUploadPartSize || aborted.Load() != 0 {
		t.Fatal("Stop did not preserve the existing upload")
	}
	hold.Store(false)
	requireTransferControl(t, app, "start", nil, 1)
	done := waitLargeTransfer(t, app, id, "completed")
	if done.ResumedBytes != resumableUploadPartSize || initiated.Load() != 1 || listed.Load() != 1 ||
		requests[1].Load() != 1 || completed.Load() != 1 || aborted.Load() != 0 {
		t.Fatalf("Start did not reuse part one of the original upload: %d resumed bytes", done.ResumedBytes)
	}
}
