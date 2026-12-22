package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// Do not pass a URL, command, local pathname or arbitrary executable supplied
// by an object key to the OS. Files outside these data formats can be saved
// explicitly with Download.
func openCopyName(key string) (string, error) {
	name := path.Base(key)
	if !strings.HasSuffix(key, "/") && safeLocalName(name) && strings.IndexFunc(name, func(r rune) bool { return unicode.Is(unicode.Cf, r) }) < 0 {
		switch strings.ToLower(filepath.Ext(name)) {
		case ".txt", ".log", ".md", ".markdown", ".csv", ".tsv", ".json", ".jsonl", ".ndjson", ".yaml", ".yml", ".xml", ".rtf", ".pdf",
			".parquet", ".orc", ".avro", ".toml", ".ini", ".properties", ".geojson",
			".doc", ".docx", ".xlsx", ".xls", ".ppt", ".pptx", ".odt", ".ods", ".odp", ".pages", ".numbers", ".key",
			".png", ".jpg", ".jpeg", ".bmp", ".webp", ".gif", ".heic", ".tif", ".tiff", ".avif",
			".wav", ".mp3", ".m4a", ".flac", ".ogg", ".mp4", ".mov", ".mkv", ".avi", ".webm",
			".zip", ".7z", ".gz", ".tar", ".bz2", ".rar", ".epub":
			return name, nil
		}
	}
	return "", errors.New("This file type or name cannot be opened automatically. Use Download to save it for review")
}

// The launch is scoped to this request, never the journal or a restored job.
// The regular download pipeline supplies progress, cancellation, conditional
// GET, checkpointing and atomic publication before the OS sees the file.
func (a *App) openObjectCopy(ctx context.Context, profile, bucket, key, etag, identity string) (SaveResult, error) {
	if bucket == "" || identity == "" || key == "" {
		return SaveResult{}, errors.New("Select a file on the current connection")
	}
	name, err := openCopyName(key)
	if err != nil {
		return SaveResult{}, err
	}
	if err = ctx.Err(); err != nil {
		return SaveResult{}, err
	}
	// QueueDownload resolves the credentials and validates the connection
	// again when it admits the transfer.
	a.profileMu.RLock()
	_, err = a.connectionLocked(profile, identity)
	a.profileMu.RUnlock()
	if err != nil {
		return SaveResult{}, err
	}
	dir, err := os.MkdirTemp("", "harbor-open-")
	if err != nil {
		return SaveResult{}, err
	}
	filename := filepath.Join(dir, name)
	job, err := a.QueueDownload(profile, bucket, key, downloadTarget{Path: filename, Root: dir, ConnectionIdentity: identity, OpenCopy: true, ETag: etag})
	if err != nil {
		_ = os.Remove(dir)
		return SaveResult{}, err
	}
	tick := time.NewTicker(80 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			a.CancelTransfer(job)
			return SaveResult{}, ctx.Err()
		case <-tick.C:
		}
		a.mu.Lock()
		jobState := a.transfers[job]
		if jobState == nil || jobState.attempt != 1 || jobState.userCancelled || a.closing {
			a.mu.Unlock()
			return SaveResult{}, errors.New("Open cancelled")
		}
		t := *jobState
		a.mu.Unlock()
		switch t.Status {
		case "queued", "running":
			continue
		case "stopping", "stopped":
			return SaveResult{}, errors.New("The download was stopped. Starting it again will save the copy for manual opening")
		case "failed":
			return SaveResult{}, fmt.Errorf("Could not download a copy: %s", t.Error)
		case "completed":
			if t.SavedPath != filename || !t.OpenCopy {
				return SaveResult{}, errors.New("Unexpected download destination")
			}
		default:
			return SaveResult{}, errors.New("Open cancelled")
		}
		fi, e := os.Lstat(filename)
		if e != nil || !fi.Mode().IsRegular() || localLink(fi) || fi.Size() != t.Done {
			return SaveResult{}, errors.New("The downloaded copy is missing or changed")
		}
		a.profileMu.RLock()
		_, err = a.connectionLocked(profile, identity)
		a.profileMu.RUnlock()
		if err != nil {
			return SaveResult{}, err
		}
		if err = ctx.Err(); err != nil {
			return SaveResult{}, err
		}
		open := a.openLocalFile
		if open == nil {
			open = openAssociatedFile
		}
		if err = open(filename); err != nil {
			return SaveResult{}, fmt.Errorf("Could not open %s in the default application. Use Download to save a copy. %w", name, err)
		}
		return SaveResult{ID: job, Path: filename}, nil
	}
}
