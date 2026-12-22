package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func savedHistoryFixture(t *testing.T) (*App, Transfer) {
	t.Helper()
	storage := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/bucket/source.txt" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte("synthetic file"))
	}))
	defer storage.Close()
	dir := t.TempDir()
	db := filepath.Join(dir, "profiles.db")
	vault := &journalVault{values: map[string]string{}}
	app := journalFixture(t, db, vault)
	desktopHandler(app, &desktopDialogs{reveal: func(Transfer) error { return nil }})
	p := journalProfile(t, app, storage)
	name := "Résumé, 東京 (1) & #2.txt"
	target := filepath.Join(dir, "Saved")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	result, err := app.QueueDownloadTo(p.ID, "bucket", "source.txt", target, name, false, p.Identity)
	if err != nil {
		t.Fatal(err)
	}
	waitForTreeDownload(t, app, result.ID)
	if err := app.shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	reopened := journalFixture(t, db, vault)
	task := reopened.Transfers()[0]
	if task.SavedPath != filepath.Join(target, name) || !task.canReveal() {
		t.Fatalf("saved destination lost on restart: %v, %+v", task.SavedPath, task.saved)
	}
	return reopened, task
}

func TestDesktopRevealByID(t *testing.T) {
	app, task := savedHistoryFixture(t)
	app.openLocalFile = func(string) error { t.Fatal("Reveal attempted Open"); return nil }
	var calls int
	var failure error
	desktop := desktopHandler(app, &desktopDialogs{reveal: func(got Transfer) error {
		calls++
		if got.ID != task.ID || got.SavedPath != task.SavedPath {
			t.Error("wrong selection")
		}
		// No transfer lock is held while dispatching to the shell.
		app.Transfers()
		return failure
	}})
	browser := webHandler(app, "wails.localhost", "test")
	request := func(handler http.Handler, route, body, origin string, status int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "http://wails.localhost/api/"+route, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Authorization", "Bearer test")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s returned %d, expected %d: %s", route, w.Code, status, w.Body)
		}
		return w.Body.String()
	}
	body := "{\"ID\":\"" + task.ID + "\"}"
	request(browser, "desktop-reveal", body, "", 404)
	request(desktop, "desktop-reveal", body, "https://wrong.invalid", 403)
	for _, bad := range []string{"{}", "null", body + "{}", body[:len(body)-1] + ",\"Path\":\"untrusted\"}", "{\"ID\":\"../file\"}"} {
		request(desktop, "desktop-reveal", bad, "", 400)
	}
	request(desktop, "desktop-reveal", strings.Replace(body, task.ID, id(), 1), "", 409)
	for i, handler := range []http.Handler{desktop, browser} {
		response := request(handler, "transfers", "{}", "", 200)
		var list []Transfer
		if json.Unmarshal([]byte(response), &list) != nil || len(list) != 1 || list[0].CanReveal != (i == 0) {
			t.Fatal("unexpected desktop or browser availability")
		}
		if strings.Contains(response, "SavedIdentity") || strings.Contains(response, "Volume") {
			t.Fatal("private file identifiers exposed")
		}
	}
	for _, change := range []func(*Transfer){
		func(t *Transfer) { t.OpenCopy = true },
		func(t *Transfer) { t.destination = &downloadTarget{Path: t.SavedPath, OpenCopy: true} },
		func(t *Transfer) { t.Status = "stopped" },
		func(t *Transfer) { t.Direction = "upload" },
		func(t *Transfer) { t.SavedPath += ".other" },
		func(t *Transfer) { t.Done-- },
		func(t *Transfer) { t.saved = nil },
		func(t *Transfer) { t.SaveError = "failed" },
	} {
		copy := task
		change(&copy)
		app.mu.Lock()
		app.transfers[task.ID] = &copy
		app.mu.Unlock()
		request(desktop, "desktop-reveal", body, "", 409)
	}
	app.mu.Lock()
	app.transfers[task.ID] = &task
	app.mu.Unlock()
	if calls != 0 {
		t.Fatal("ineligible request reached Windows")
	}
	request(desktop, "desktop-reveal", body, "", 200)
	failure = errRevealChanged
	request(desktop, "desktop-reveal", body, "", 409)
	failure = errors.New("private shell detail")
	if strings.Contains(request(desktop, "desktop-reveal", body, "", 503), failure.Error()) || calls != 3 {
		t.Fatal("unsafe shell error or unexpected call count")
	}
}
