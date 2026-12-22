package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"sync"
)

// desktopHandler is only mounted in Wails' private asset server. No TCP
// listener or browser session token is exposed by the desktop application.
// Reuse the browser API's admission, cancellation, validation and size limits.
func desktopHandler(app *App, picker *desktopDialogs) http.Handler {
	const host = "wails.localhost"
	const token = "private-desktop-transport"
	api := workspaceHandler(app, host, token, picker)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || (r.URL.Scheme != "" && r.URL.Scheme != "http") {
			http.Error(w, "Invalid desktop host", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+host {
			http.Error(w, "Invalid desktop origin", http.StatusForbidden)
			return
		}
		request := r.Clone(r.Context())
		request.Header.Set("Authorization", "Bearer "+token)

		api.ServeHTTP(w, request)
	})
}

// Only the native dialog can provide paths. Its results stay in Go and enter
// the same chooser as the web fallback. Never hold a profile or chooser lock
// while waiting for the user to close the dialog.
type desktopDialogs struct {
	mu    sync.Mutex
	open  func(folder bool) ([]string, error)
	save  func(suggested string) (string, error)
	draft *desktopSaveDraft
}

func (p *desktopDialogs) serveUpload(w http.ResponseWriter, r *http.Request, app *App, chooser *uploadChooser) {
	var in struct {
		uploadScope
		Folder bool
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&in) != nil || decoder.Decode(&struct{}{}) != io.EOF || in.Bucket == "" || in.ConnectionIdentity == "" {
		http.Error(w, "Choose a destination before selecting files", http.StatusBadRequest)
		return
	}
	if !p.mu.TryLock() {
		http.Error(w, "A file selection is already in progress", http.StatusConflict)
		return
	}
	defer p.mu.Unlock()
	valid := func() bool {
		identity, err := app.connectionIdentity(in.ProfileID)
		return r.Context().Err() == nil && err == nil && identity == in.ConnectionIdentity
	}
	if !valid() || p.open == nil {
		http.Error(w, "Refresh and review the upload destination", http.StatusBadRequest)
		return
	}
	paths, err := p.open(in.Folder)
	if !valid() {
		http.Error(w, "The upload destination changed. Review it again", http.StatusConflict)
		return
	}
	// An empty successful response means Cancel. Only a failed native dialog
	// should offer the browser chooser. Validation failures stay in review.
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]bool{"unavailable": true})
		return
	}
	files, err := collectLocalUploads(r.Context(), paths, in.Folder)
	if err == nil && !valid() {
		err = errConnectionChanged
	}
	if err == nil {
		files, err = chooser.grant(r.Context(), in.uploadScope, files)
	}
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			err = errors.New("Could not read the selected files. Check their location and permissions")
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if json.NewEncoder(w).Encode(map[string]any{"entries": files}) != nil {
		for _, file := range files {
			chooser.release([]string{file.Ticket})
		}
	}
}
