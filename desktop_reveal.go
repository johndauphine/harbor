package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// Take the ID from the worker's own handle, never from a later lookup of
// SavedPath. Failure to obtain proof disables Reveal without failing a save.
func (t Transfer) identifyDownload(f *os.File) {
	if t.saved == nil {
		return
	}
	*t.saved = saveSnapshot{}
	if file, err := saveFileIdentity(f); err == nil {
		t.saved.File = file
	}
}

// After closing the writer, its final size and write time are available.
// For a tree download the immediate parent can differ from the chosen root.
func (t Transfer) identifyDestination(root *os.Root, staged, name string) {
	if t.saved == nil || t.saved.File.Index == 0 {
		return
	}
	info, err := root.Lstat(staged)
	if err != nil || !info.Mode().IsRegular() || localLink(info) {
		return
	}
	parent, err := root.Open(filepath.Dir(name))
	if err != nil {
		return
	}
	defer parent.Close()
	dir, err := saveFileIdentity(parent)
	if err == nil && dir.Index != 0 {
		t.saved.Root, t.saved.Size, t.saved.Modified = dir, info.Size(), info.ModTime().UnixNano()
		t.saved.Exists = true
	}
}

func (t Transfer) canReveal() bool {
	return t.Direction == "download" && t.Status == "completed" && !t.OpenCopy &&
		t.destination != nil && !t.destination.OpenCopy && t.SaveError == "" &&
		t.SavedPath != "" && t.SavedPath == t.destination.Path && !t.SavedAt.IsZero() &&
		t.saved != nil && t.saved.Exists && t.saved.File.Index != 0 && t.saved.Root.Index != 0 &&
		t.saved.Size == t.Done && t.Done == t.Total
}

var errRevealChanged = errors.New("Unable to show the saved file. It or its folder may have moved, changed or become unavailable.")

func (p *desktopDialogs) serveReveal(w http.ResponseWriter, r *http.Request, app *App) {
	var in struct{ ID string }
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&in) != nil || decoder.Decode(&struct{}{}) != io.EOF || !validTransferID(in.ID) {
		http.Error(w, "Choose a completed download from Transfer history.", http.StatusBadRequest)
		return
	}
	app.mu.Lock()
	var task Transfer
	if t := app.transfers[in.ID]; t != nil {
		task = *t
	}
	app.mu.Unlock()
	if !task.canReveal() || task.ID != in.ID {
		http.Error(w, errRevealChanged.Error(), http.StatusConflict)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	if p.reveal == nil {
		http.Error(w, "Unable to open Windows Explorer.", http.StatusServiceUnavailable)
		return
	}
	if err := p.reveal(task); err != nil {
		if errors.Is(err, errRevealChanged) {
			http.Error(w, errRevealChanged.Error(), http.StatusConflict)
		} else {
			http.Error(w, "Unable to open Windows Explorer. Check the saved location.", http.StatusServiceUnavailable)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(true)
}
