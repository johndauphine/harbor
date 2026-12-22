package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDesktopDropRetry(t *testing.T) {
	app := NewApp()
	p := Profile{ID: "local", Endpoint: "https://fixture.invalid"}
	app.profiles = []Profile{p}
	picker := &desktopDialogs{open: func(bool) ([]string, error) { return nil, nil }}
	picker.drops.enable()
	defer picker.drops.stop()
	handler := desktopHandler(app, picker)
	scope := uploadScope{ProfileID: p.ID, ConnectionIdentity: connectionIdentity(p), Bucket: "bucket"}
	run := func(route, token string) int {
		body := fmt.Sprintf(`{"ProfileID":"local","Bucket":"bucket","ConnectionIdentity":"%s","DropID":"%s"}`, scope.ConnectionIdentity, token)
		req := httptest.NewRequest("POST", "http://wails.localhost/api/"+route, strings.NewReader(body))
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		return resp.Code
	}
	for _, retry := range []bool{false, true} {
		token := picker.drops.begin(scope)
		first := make(chan int, 1)
		go func() { first <- run("desktop-upload-drop", token) }()
		deadline := time.Now().Add(2 * time.Second)
		for {
			picker.drops.mu.Lock()
			claimed := picker.drops.pending != nil && picker.drops.pending.cancel != nil
			picker.drops.mu.Unlock()
			if claimed {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("no pending claim")
			}
			time.Sleep(time.Millisecond)
		}
		if run("desktop-upload-pick", "") != 200 {
			t.Fatal("pending drop blocked a picker")
		}
		if retry {
			if run("desktop-upload-drop", "") != 200 {
				t.Fatal("pending drop blocked a new selection")
			}
		} else if run("upload-release", token) != 200 {
			t.Fatal("could not cancel pending drop")
		}
		select {
		case status := <-first:
			if status != 400 {
				t.Fatalf("cancelled response %d", status)
			}
		case <-time.After(time.Second):
			t.Fatal("pending drop did not stop")
		}
	}
}

func TestDesktopPickerGuards(t *testing.T) {
	app := NewApp()
	p := Profile{ID: "fixture", Endpoint: "https://storage.invalid"}
	app.profiles = []Profile{p}
	body := fmt.Sprintf(`{"ProfileID":"fixture","Bucket":"bucket","ConnectionIdentity":"%s"}`, connectionIdentity(p))
	var opens int
	var handler http.Handler
	call := func(method, host, origin, data string, want int) {
		t.Helper()
		req := httptest.NewRequest(method, "http://"+host+"/api/desktop-upload-pick", strings.NewReader(data))
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("picker returned %d, want %d: %s", rec.Code, want, rec.Body)
		}
	}
	const host = "wails.localhost"
	handler = desktopHandler(app, &desktopDialogs{open: func(bool) ([]string, error) {
		opens++
		if opens == 1 {
			call("POST", host, "", body, 409)
			app.profileMu.Lock()
			app.profiles[0].Region = "different"
			app.profileMu.Unlock()
		}
		return nil, nil
	}})
	call("GET", host, "", body, 405)
	call("POST", "other.invalid", "", body, 403)
	call("POST", host, "https://other.invalid", body, 403)
	call("POST", host, "", body[:len(body)-1]+`,"Path":"untrusted"}`, 400)
	call("POST", host, "", body+"{}", 400)
	call("POST", host, "", "{}", 400)
	if opens != 0 {
		t.Fatal("invalid request opened an OS dialog")
	}
	call("POST", host, "http://"+host, body, 409)
	call("POST", host, "", body, 400)
	app.beginShutdown()
	call("POST", host, "", body, 503)
	if opens != 1 {
		t.Fatalf("unexpected dialog count: %d", opens)
	}
}

func TestDesktopTransport(t *testing.T) {
	app := NewApp()
	handler := desktopHandler(app, nil)
	for _, test := range []struct {
		name, method, url, origin string
		status                    int
	}{
		{"profiles", "POST", "http://wails.localhost/api/profiles", "http://wails.localhost", 200},
		{"foreign origin", "POST", "http://wails.localhost/api/profiles", "https://example.com", 403},
		{"null origin", "POST", "http://wails.localhost/api/profiles", "null", 403},
		{"foreign host", "POST", "http://example.com/api/profiles", "", 403},
		{"wrong scheme", "POST", "https://wails.localhost/api/profiles", "", 403},
		{"get forbidden", "GET", "http://wails.localhost/api/profiles", "", 405},
		{"assets", "GET", "http://wails.localhost/", "", 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.url, strings.NewReader("{}"))
			request.Header.Set("Origin", test.origin)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.status, response.Body.String())
			}
			if request.Header.Get("Authorization") != "" {
				t.Fatal("handler changed caller's headers")
			}
		})
	}
	app.beginShutdown()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("POST", "http://wails.localhost/api/profiles", strings.NewReader("{}")))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("shutdown must reject new work: %d", response.Code)
	}
}

func TestDesktopChooserTransport(t *testing.T) {
	app := NewApp()
	handler := desktopHandler(app, nil)
	for _, tc := range []struct {
		method, host, origin, body string
		want                       int
	}{
		{"POST", "wails.localhost", "http://wails.localhost", `{"Folder":true}`, 400},
		{"GET", "wails.localhost", "", "{}", 405},
		{"POST", "wails.localhost", "https://example.com", "{}", 403},
		{"POST", "example.com", "", "{}", 403},
		{"POST", "wails.localhost", "", "invalid", 400},
	} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(tc.method, "http://"+tc.host+"/api/upload-selection", strings.NewReader(tc.body))
		request.Header.Set("Origin", tc.origin)
		handler.ServeHTTP(response, request)
		if response.Code != tc.want {
			t.Fatalf("%+v: %d", tc, response.Code)
		}
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("POST", "http://wails.localhost/api/desktop-upload-pick", strings.NewReader("{}")))
	if response.Code != http.StatusNotFound {
		t.Fatal("native picker route enabled without an adapter")
	}
	app.beginShutdown()
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("POST", "http://wails.localhost/api/upload-selection", strings.NewReader("{}")))
	if response.Code != 503 {
		t.Fatal("picker admitted after shutdown")
	}
}
