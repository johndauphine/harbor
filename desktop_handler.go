package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

// desktopHandler is only mounted in Wails' private asset server. No TCP
// listener or browser session token is exposed by the desktop application.
// Reuse the browser API's admission, cancellation, validation and size limits.
func desktopHandler(app *App, picker *desktopDialogs) http.Handler {
	if picker != nil {
		app.mu.Lock()
		app.desktopHistory = picker.reveal != nil
		app.mu.Unlock()
		app.initDesktopBatches()
	}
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
		if picker != nil && r.Method == http.MethodGet && r.URL.Path == "/" {
			app.abandonOpenBatches()
		}
		request.Header.Set("Authorization", "Bearer "+token)

		api.ServeHTTP(w, request)
	})
}

// Only native selections can provide paths. Their results stay in Go and enter
// the same chooser as the web fallback. Never hold a profile or chooser lock
// while waiting for the user to close the dialog.
type desktopDialogs struct {
	reveal        func(Transfer) error
	notifications *desktopNotifications
	mu            sync.Mutex
	drops         desktopDrops
	open          func(folder bool) ([]string, error)
	save          func(suggested string) (string, error)
	certificate   func() (string, error)
	draft         *desktopSaveDraft
}

// Browse only proposes an editable CA path. The page supplies no filesystem
// input, and selecting a file never reads its contents or changes trust.
func (p *desktopDialogs) serveCertificate(w http.ResponseWriter, r *http.Request) {
	var in *struct{}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&in) != nil || in == nil || decoder.Decode(&struct{}{}) != io.EOF {
		http.Error(w, "Invalid certificate picker request", http.StatusBadRequest)
		return
	}
	if !p.mu.TryLock() {
		http.Error(w, "Another desktop selection is in progress", http.StatusConflict)
		return
	}
	defer p.mu.Unlock()
	if r.Context().Err() != nil {
		return
	}
	if p.certificate == nil {
		http.Error(w, "Windows picker unavailable. Enter the CA file path manually.", http.StatusServiceUnavailable)
		return
	}
	path, err := p.certificate()
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		http.Error(w, "Windows picker unavailable. Enter the CA file path manually.", http.StatusServiceUnavailable)
		return
	}
	if path != "" {
		if err := localCertificateFile(path); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct{ Path string }{path})
}

func localCertificateFile(path string) error {
	invalid := errors.New("Choose a regular local certificate file without links.")
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !safeLocalName(filepath.Base(path)) {
		return invalid
	}
	root, err := checkedDownloadDirectory(filepath.Dir(path))
	if err != nil {
		return invalid
	}
	defer root.Close()
	info, err := root.Lstat(filepath.Base(path))
	if err != nil || localLink(info) {
		return invalid
	}
	return checkCAFile(info)
}

func (p *desktopDialogs) serveUpload(w http.ResponseWriter, r *http.Request, app *App, chooser *uploadChooser) {
	var in struct {
		uploadScope
		Folder bool
		DropID string
	}
	drop := r.URL.Path == "/api/desktop-upload-drop"
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&in) != nil || decoder.Decode(&struct{}{}) != io.EOF || in.Bucket == "" || in.ConnectionIdentity == "" ||
		(drop && in.Folder) || (!drop && in.DropID != "") {
		http.Error(w, "Choose a destination before selecting files", http.StatusBadRequest)
		return
	}
	if !p.mu.TryLock() {
		http.Error(w, "A file selection is already in progress", http.StatusConflict)
		return
	}
	if drop {
		// Drops never open an OS dialog. Their own single-use claim handles
		// overlap. A cancelled draft must not hold the picker lock while
		// waiting for a Windows message or walking a directory tree.
		p.mu.Unlock()
	} else {
		defer p.mu.Unlock()
	}
	valid := func() bool {
		identity, err := app.connectionIdentity(in.ProfileID)
		return r.Context().Err() == nil && err == nil && identity == in.ConnectionIdentity
	}
	if !valid() || (!drop && p.open == nil) {
		http.Error(w, "Refresh and review the upload destination", http.StatusBadRequest)
		return
	}
	var paths []string
	var err error
	kind := &in.Folder
	if drop {
		if in.DropID == "" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"DropID": p.drops.begin(in.uploadScope)})
			return
		}
		scan, selected := p.drops.take(r.Context(), in.uploadScope, in.DropID)
		if len(selected) == 0 {
			http.Error(w, "Windows could not verify this drop. Please use Add files or Add folder.", http.StatusBadRequest)
			return
		}
		defer p.drops.release(in.DropID)
		r = r.WithContext(scan)
		paths = selected
		kind = nil
	} else {
		paths, err = p.open(in.Folder)
	}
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
	files, err := collectUploads(r.Context(), paths, kind)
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
