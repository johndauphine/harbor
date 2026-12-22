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
	"sync/atomic"
	"testing"
)

func TestDesktopCertificateBrowse(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte("<ListAllMyBucketsResult><Buckets></Buckets></ListAllMyBucketsResult>"))
	}))
	defer server.Close()
	a := journalFixture(t, filepath.Join(t.TempDir(), "profiles.db"), &journalVault{values: map[string]string{}})
	profile := journalProfile(t, a, server)
	dir := t.TempDir()
	invalid := filepath.Join(dir, "invalid ü.pem")
	if err := os.WriteFile(invalid, []byte("file contents must not be returned"), 0600); err != nil {
		t.Fatal(err)
	}
	var opens int
	selected := invalid
	p := &desktopDialogs{certificate: func() (string, error) { opens++; return selected, nil }}
	desktop := desktopHandler(a, p)
	call := func(body string, want int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "http://wails.localhost/api/desktop-ca-pick", strings.NewReader(body))
		w := httptest.NewRecorder()
		desktop.ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), "file contents") {
			t.Fatalf("unexpected picker response %d %s", w.Code, w.Body)
		}
		if want != 200 {
			return ""
		}
		var result map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || len(result) != 1 {
			t.Fatal("expected only a path")
		}
		return result["Path"]
	}
	for _, body := range []string{"null", "{}{}", "{\"Path\":\"x\"}", "{\"ProfileID\":\"one\"}", "[]"} {
		call(body, 400)
	}
	web := webHandler(a, "localhost", "test")
	r := httptest.NewRequest("POST", "http://localhost/api/desktop-ca-pick", strings.NewReader("{}"))
	r.Header.Set("Authorization", "Bearer test")
	w := httptest.NewRecorder()
	web.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatalf("browser exposed picker (%d)", w.Code)
	}
	r = httptest.NewRequest("POST", "http://wails.localhost/api/desktop-ca-pick", strings.NewReader("{}"))
	r.Header.Set("Origin", "https://other.invalid")
	w = httptest.NewRecorder()
	desktop.ServeHTTP(w, r)
	if w.Code != 403 || opens != 0 {
		t.Fatal("untrusted request opened the picker")
	}
	if got := call("{}", 200); got != invalid || a.Profiles()[0].CAFile != profile.CAFile || calls.Load() != 0 {
		t.Fatal("Browse read, saved, or contacted storage")
	}
	selected = ""
	if got := call("{}", 200); got != "" {
		t.Fatal("cancel did not return an empty path")
	}
	for _, bad := range []string{"relative.pem", dir, filepath.Join(dir, "missing.pem"), dir + string(filepath.Separator) + ".." + string(filepath.Separator) + "bad.pem"} {
		selected = bad
		call("{}", 400)
	}
	link := filepath.Join(dir, "link.pem")
	if os.Symlink(invalid, link) == nil {
		selected = link
		call("{}", 400)
	}
	p.certificate = func() (string, error) { return "", errors.New("picker failed") }
	call("{}", 503)
	p.certificate = func() (string, error) { call("{}", 409); return profile.CAFile, nil }
	selected = call("{}", 200)
	if selected != profile.CAFile || calls.Load() != 0 {
		t.Fatal("invalid selection or premature network request")
	}
	edited := profile
	edited.CAFile = invalid
	if _, err := a.SaveProfile(edited, Secret{}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.TestConnection(profile.ID); err == nil || !strings.Contains(err.Error(), "contains no certificates") || calls.Load() != 0 {
		t.Fatalf("bad certificate bypassed existing checks: %v", err)
	}
	// A file chosen while small may be replaced or enlarged later.
	if err := os.Truncate(invalid, maxCAFileSize+1); err != nil {
		t.Fatal(err)
	}
	if _, err := a.TestConnection(profile.ID); !errors.Is(err, errCAFileSize) || calls.Load() != 0 {
		t.Fatalf("oversize saved file: %v", err)
	}
	p.certificate = func() (string, error) { return invalid, nil }
	call("{}", 400)
	edited.CAFile = selected
	if _, err := a.SaveProfile(edited, Secret{}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.TestConnection(profile.ID); err != nil || calls.Load() != 1 {
		t.Fatalf("failed local TLS connection: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.certificate = func() (string, error) { cancel(); return selected, nil }
	w = httptest.NewRecorder()
	p.serveCertificate(w, httptest.NewRequestWithContext(ctx, "POST", "/api/desktop-ca-pick", strings.NewReader("{}")))
	if w.Body.Len() != 0 {
		t.Fatal("late picker response outlived request")
	}
}

func TestCABundleReadBudget(t *testing.T) {
	data := make([]byte, maxCAFileSize+32)
	if got, err := readCABundle(bytes.NewReader(data[:maxCAFileSize])); err != nil || len(got) != maxCAFileSize {
		t.Fatalf("exact limit: %v", err)
	}
	source := bytes.NewReader(data)
	if got, err := readCABundle(source); !errors.Is(err, errCAFileSize) || got != nil || source.Len() != 31 {
		t.Fatalf("unbounded or truncated CA read: %v, %d left", err, source.Len())
	}
	if _, err := readCAFile(t.TempDir()); err == nil {
		t.Fatal("accepted a directory")
	}
}
