package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDesktopNotificationPreferences(t *testing.T) {
	dir := t.TempDir()
	one := journalFixture(t, filepath.Join(dir, "one.db"), &journalVault{values: map[string]string{}})
	two := journalFixture(t, filepath.Join(dir, "two.db"), &journalVault{values: map[string]string{}})
	n := one.desktopNotificationSettings()
	h := desktopHandler(one, &desktopDialogs{notifications: n})
	post := func(handler http.Handler, host, origin, body string, code int) notificationStatus {
		t.Helper()
		r := httptest.NewRequest("POST", "http://"+host+"/api/desktop-notifications", strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Authorization", "Bearer test-token")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("expected %d got %d: %s", code, w.Code, w.Body)
		}
		var s notificationStatus
		if code == 200 && (json.Unmarshal(w.Body.Bytes(), &s) != nil || s.Message == "") {
			t.Fatal("missing notification state")
		}
		return s
	}
	const desktop = "wails.localhost"
	const origin = "http://" + desktop
	const on = "{\"Enabled\":true}"
	const off = "{\"Enabled\":false}"
	post(webHandler(two, "localhost", "test-token"), "localhost", "http://localhost", on, 404)
	post(h, "wrong.localhost", origin, on, 403)
	post(h, desktop, "http://elsewhere", on, 403)
	for _, body := range []string{"null", "[]", "{} {}", "{\"Enabled\":\"yes\"}", "{\"Enabled\":true,\"Path\":\"unsafe\"}"} {
		post(h, desktop, origin, body, 400)
	}
	if post(h, desktop, origin, "{}", 200).Enabled {
		t.Fatal("enabled without a choice")
	}
	if !post(h, desktop, origin, on, 200).Enabled || !one.desktopNotificationSettings().current.Load().enabled || two.desktopNotificationSettings().current.Load().enabled {
		t.Fatal("wrong notification store")
	}
	prior := n.current.Load()
	if !post(h, desktop, origin, "{}", 200).Enabled || n.current.Load() != prior {
		t.Fatal("reading settings caused a new registration")
	}
	if post(h, desktop, origin, off, 200).Enabled || one.desktopNotificationSettings().current.Load().enabled {
		t.Fatal("opt-out lost on restart")
	}
	save := n.save
	n.save = func(bool) error { return errors.New("private store path") }
	post(h, desktop, origin, on, 503)
	if n.current.Load().enabled {
		t.Fatal("failed opt-in took effect")
	}
	n.save = save
	post(h, desktop, origin, on, 200)
	n.save = func(bool) error { return errors.New("private store path") }
	state := post(h, desktop, origin, off, 200)
	if state.Enabled || !state.Unsaved || !strings.Contains(state.Message, "session") || strings.Contains(state.Message, "private") {
		t.Fatalf("failed opt-out %+v", state)
	}
	if !one.desktopNotificationSettings().current.Load().enabled || !post(h, desktop, origin, "{}", 200).Unsaved {
		t.Fatal("lost distinction between current and saved preference")
	}
	n.save = save
	state = post(h, desktop, origin, off, 200)
	if state.Enabled || state.Unsaved || one.desktopNotificationSettings().current.Load().enabled {
		t.Fatal("could not retry saving off")
	}
	n.closed.Store(true)
	post(h, desktop, origin, on, 503)
}

func TestNotificationTextIsPrivate(t *testing.T) {
	for _, tc := range []struct {
		r           batchSummary
		title, body string
	}{
		{batchSummary{Completed: 2}, "completed", "2 completed"},
		{batchSummary{Markers: 1, Folders: 1}, "completed", "1 folder"},
		{batchSummary{Failed: 1, Completed: 4, Stopped: 1, Cancelled: 1, Skipped: 2}, "failure", "4 completed · 1 failed · 1 cancelled · 1 stopped · 2 skipped"},
		{batchSummary{Interrupted: true, Completed: 1}, "stopped", "Stopped adding items"},
		{batchSummary{Stopped: 1}, "stopped", "1 stopped"},
		{batchSummary{Cancelled: 1}, "cancelled", "1 cancelled"},
		{batchSummary{Skipped: 2}, "skipped", "2 skipped"},
		{batchSummary{}, "Check Tasks", "No transfer results"},
	} {
		tc.r.ID = "private-secret-account/path/key"
		title, body := notificationText(tc.r)
		if !strings.Contains(title, tc.title) || !strings.Contains(body, tc.body) || strings.Contains(title+body, "private") || len([]rune(title)) >= 64 || len([]rune(body)) >= 256 {
			t.Fatalf("unexpected notice %q %q", title, body)
		}
	}
}

func TestDesktopMonitorPublishesEachBatchOnce(t *testing.T) {
	a := journalFixture(t, filepath.Join(t.TempDir(), "store.db"), &journalVault{values: map[string]string{}})
	a.initDesktopBatches()
	a.mu.Lock()
	a.batches.live["private"] = &transferBatch{expected: 1, markers: 1, folders: 1}
	a.mu.Unlock()
	done := make(chan struct{}, 1)
	var received []batchSummary
	a.monitorDesktop(func(_ desktopProgress, results []batchSummary) {
		received = append(received, results...)
		if len(results) > 0 {
			select {
			case done <- struct{}{}:
			default:
			}
		}
	})
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("no notification summary")
	}
	a.abandonOpenBatches()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if len(received) != 1 || received[0].Folders != 1 {
		t.Fatalf("unexpected summaries %v", received)
	}
}
