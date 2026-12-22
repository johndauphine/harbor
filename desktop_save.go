package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// One active Save review per desktop session. Only the OS supplies a path.
// The page selects an item by position and can never change its destination.
type desktopSaveDraft struct {
	id, directory string
	created       time.Time
	request       desktopSaveRequest
}

type desktopSaveRequest struct {
	ProfileID, ConnectionIdentity, Bucket string
	Items                                 []desktopSaveItem
}

type desktopSaveItem struct {
	Key, Relative      string
	name, confirmation string
	snapshot           saveSnapshot
	queued             bool
}

type desktopSaveResult struct {
	ID, Path, Name         string
	Cancelled, Unavailable bool
}

func (p *desktopDialogs) serveSave(w http.ResponseWriter, r *http.Request, app *App) {
	if !p.mu.TryLock() {
		http.Error(w, "Another desktop selection is in progress", http.StatusConflict)
		return
	}
	defer p.mu.Unlock()
	if p.draft != nil && time.Since(p.draft.created) > 2*time.Hour {
		p.draft = nil
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var result any
	var err error
	if r.URL.Path == "/api/desktop-save-pick" {
		var in desktopSaveRequest
		if decoder.Decode(&in) != nil || decoder.Decode(&struct{}{}) != io.EOF || len(in.Items) == 0 {
			http.Error(w, "Invalid download selection", http.StatusBadRequest)
			return
		}
		result, err = p.chooseSave(r.Context(), app, in)
	} else {
		var in struct {
			ID, Confirmation string
			Index            *int
		}
		if decoder.Decode(&in) != nil || decoder.Decode(&struct{}{}) != io.EOF || p.draft == nil || p.draft.id != in.ID {
			http.Error(w, "Choose the download destination again", http.StatusBadRequest)
			return
		}
		if r.URL.Path == "/api/desktop-save-release" {
			p.draft = nil
		} else if in.Index == nil || *in.Index < 0 || *in.Index >= len(p.draft.request.Items) {
			err = errors.New("Invalid download selection")
		} else {
			result, err = p.draft.submit(r.Context(), app, *in.Index, in.Confirmation)
		}
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func (in desktopSaveRequest) validate(ctx context.Context, app *App) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	identity, err := app.connectionIdentity(in.ProfileID)
	if err != nil || in.Bucket == "" || identity != in.ConnectionIdentity {
		return errConnectionChanged
	}
	return nil
}

func (p *desktopDialogs) chooseSave(ctx context.Context, app *App, in desktopSaveRequest) (desktopSaveResult, error) {
	var result desktopSaveResult
	if err := in.validate(ctx, app); err != nil {
		return result, err
	}
	single := len(in.Items) == 1 && in.Items[0].Relative == ""
	suggested := ""
	seen := make(map[string]bool)
	for i := range in.Items {
		item := &in.Items[i]
		if item.Key == "" || len(item.Key) > 1024 {
			return result, errors.New("Choose a valid storage object")
		}
		rel := item.Relative
		if rel == "" {
			rel = item.Key[strings.LastIndexByte(item.Key, '/')+1:]
			if single {
				suggested = rel
				if !safeLocalName(suggested) {
					suggested = "download"
				}
				continue
			}
		} else if item.Key != rel && !strings.HasSuffix(item.Key, "/"+rel) {
			return result, errors.New("Folder entry is outside the selected key")
		}
		name, err := treePath(rel)
		if err != nil {
			return result, err
		}
		slot := strings.ToLower(name)
		if seen[slot] {
			return result, errors.New("Multiple objects would use the same local name")
		}
		seen[slot], item.name = true, name
	}
	if p.save == nil {
		return desktopSaveResult{Unavailable: true}, nil
	}
	selected, err := p.save(suggested)
	if err != nil {
		return desktopSaveResult{Unavailable: true}, nil
	}
	if selected == "" {
		return desktopSaveResult{Cancelled: true}, nil
	}
	if !filepath.IsAbs(selected) || filepath.Clean(selected) != selected {
		return result, errors.New("Choose a regular local destination")
	}
	result.Path = selected
	if single {
		result.Path, result.Name = filepath.Dir(selected), filepath.Base(selected)
		if !safeLocalName(result.Name) {
			return desktopSaveResult{}, errors.New("Choose a valid local filename")
		}
		in.Items[0].name = result.Name
	}
	root, err := checkedDownloadDirectory(result.Path)
	if err != nil {
		return desktopSaveResult{}, err
	}
	defer root.Close()
	rootID, err := saveRootID(root)
	if err != nil {
		return desktopSaveResult{}, err
	}
	for i := range in.Items {
		if err := ctx.Err(); err != nil {
			return desktopSaveResult{}, err
		}
		item := &in.Items[i]
		if strings.HasSuffix(item.Relative, "/") {
			item.snapshot.Root = rootID
			continue
		}
		item.snapshot, err = inspectSaveTarget(root, rootID, item.name)
		if err != nil {
			return desktopSaveResult{}, err
		}
	}
	if err := in.validate(ctx, app); err != nil {
		return desktopSaveResult{}, err
	}
	result.ID = id()
	p.draft = &desktopSaveDraft{id: result.ID, directory: result.Path, created: time.Now(), request: in}
	return result, nil
}

func (d *desktopSaveDraft) submit(ctx context.Context, app *App, index int, confirmation string) (SaveResult, error) {
	in := &d.request
	if err := requestBatch(ctx).check("download", in.ProfileID, in.Bucket, in.ConnectionIdentity); err != nil {
		return SaveResult{}, err
	}
	item := &in.Items[index]
	if item.queued || confirmation != "" && confirmation != item.confirmation {
		return SaveResult{}, errors.New("Review this download again")
	}
	if err := in.validate(ctx, app); err != nil {
		return SaveResult{}, err
	}
	root, err := checkedDownloadDirectory(d.directory)
	if err != nil {
		return SaveResult{}, err
	}
	defer root.Close()
	if err := item.snapshot.checkRoot(root); err != nil {
		return SaveResult{}, err
	}
	dest := filepath.Join(d.directory, item.name)
	if strings.HasSuffix(item.Relative, "/") {
		if _, _, err := app.clientSnapshot(ctx, in.ProfileID, in.ConnectionIdentity); err != nil {
			return SaveResult{}, err
		}
		if err := treeDirectories(root, item.name, true); err != nil {
			return SaveResult{}, err
		}
		item.queued = true
		app.noteFolder(ctx)
		return SaveResult{Path: dest}, nil
	}
	if err := item.snapshot.check(root, item.name); err != nil {
		return SaveResult{}, err
	}
	if item.snapshot.Exists && confirmation == "" {
		item.confirmation = id()
		return SaveResult{Path: dest, NeedsOverwrite: true, Confirmation: item.confirmation}, nil
	}
	item.confirmation = ""
	if err := treeDirectories(root, filepath.Dir(item.name), true); err != nil {
		return SaveResult{}, err
	}
	guard := item.snapshot
	job, err := app.queueBatchDownload(requestBatch(ctx), in.ProfileID, in.Bucket, item.Key, downloadTarget{
		Path: dest, Root: d.directory, Overwrite: guard.Exists, Review: &guard, ConnectionIdentity: in.ConnectionIdentity,
	})
	item.queued = err == nil
	return SaveResult{ID: job, Path: dest}, err
}
