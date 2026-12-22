package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

// A batch belongs to one desktop process. The durable transfer journal retains
// ownership of file recovery. A new window must not replay old completions.
// All mutable state below is protected by App.mu.
type batchTracker struct {
	live       map[string]*transferBatch
	errorUntil time.Time
}

type transferBatch struct {
	id, direction, profile, bucket, identity       string
	expected                                       int
	jobs                                           map[string]*Transfer
	adding, submitted, quiet                       bool
	inFlight                                       int
	last                                           time.Time
	preparationFailures, skipped, markers, folders int
	rejected                                       int
	interrupted                                    bool
	retiredFailures, retiredCancels                int
}

type batchSummary struct {
	ID                                                               string
	Completed, Failed, Cancelled, Stopped, Skipped, Folders, Markers int
	Interrupted                                                      bool
}

type batchRequest struct {
	ID, Direction, ProfileID, Bucket, ConnectionIdentity string
	Count, Skipped, Failed, Folders                      int
	Stopped                                              bool
}

type batchContextKey struct{}

func requestBatch(ctx context.Context) *transferBatch {
	b, _ := ctx.Value(batchContextKey{}).(*transferBatch)
	return b
}

func (a *App) initDesktopBatches() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.batches != nil {
		return
	}
	a.batches = &batchTracker{live: make(map[string]*transferBatch)}
	for _, t := range a.transfers {
		if t.Status == "stopped" || transferInProgress(t.Status) {
			a.trackTransferLocked(nil, t)
		}
	}
}

func (a *App) startBatch(in batchRequest) (string, error) {
	if in.Count < 1 || in.Bucket == "" || in.ConnectionIdentity == "" ||
		in.Direction != "upload" && in.Direction != "download" || in.Direction == "upload" && in.Count > 1000 {
		return "", errors.New("Invalid transfer selection")
	}
	a.profileMu.RLock()
	defer a.profileMu.RUnlock()
	if _, err := a.connectionLocked(in.ProfileID, in.ConnectionIdentity); err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing {
		return "", errShuttingDown
	}
	// Limit abandoned reviews, without restricting the number of running batches.
	open := 0
	for _, b := range a.batches.live {
		if b.adding {
			open++
		}
	}
	if open >= 16 {
		return "", errors.New("Too many unfinished transfer reviews")
	}
	b := &transferBatch{id: id(), adding: true, direction: in.Direction, profile: in.ProfileID, bucket: in.Bucket, identity: in.ConnectionIdentity, expected: in.Count, last: time.Now(), jobs: make(map[string]*Transfer)}
	a.batches.live[b.id] = b
	a.batches.errorUntil = time.Time{}
	return b.id, nil
}

func (a *App) finishBatch(in batchRequest) error {
	if !validTransferID(in.ID) {
		return errors.New("Invalid transfer review")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	b := a.batches.live[in.ID]
	if b == nil || !b.adding {
		// The response may have been lost even after the monitor retired
		// this batch. A repeated close cannot change or resurrect it.
		return nil
	}
	if in.Skipped < 0 || in.Skipped > b.expected || in.Failed < 0 || in.Failed > b.expected || in.Folders < 0 || in.Folders > b.expected {
		return errors.New("Invalid transfer summary")
	}
	b.adding = false
	b.skipped, b.preparationFailures, b.folders, b.interrupted = in.Skipped, in.Failed, in.Folders, in.Stopped
	return nil
}

// Reload discards the old page's open reviews, not its admitted jobs. A
// lost producer must never leave the taskbar spinning or report a success.
func (a *App) abandonOpenBatches() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, b := range a.batches.live {
		if b.adding {
			b.adding, b.interrupted, b.quiet = false, true, true
		}
	}
}

func (a *App) serveBatch(w http.ResponseWriter, r *http.Request) {
	var in batchRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(&struct{}{}) != io.EOF {
		http.Error(w, "Invalid transfer review", http.StatusBadRequest)
		return
	}
	var token string
	var err error
	if in.ID == "" {
		token, err = a.startBatch(in)
	} else {
		err = a.finishBatch(in)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if json.NewEncoder(w).Encode(token) != nil && token != "" {
		a.mu.Lock()
		if b := a.batches.live[token]; b != nil && !b.submitted {
			delete(a.batches.live, token)
		}
		a.mu.Unlock()
	}
}

// Record failures even if the page disappears or loses the response. The
// final page count can also include errors before a request reached Go.
type batchReply struct {
	http.ResponseWriter
	failed bool
}

func (w *batchReply) WriteHeader(status int) {
	w.failed = status >= 400
	w.ResponseWriter.WriteHeader(status)
}

// A batch tag is accounting only. It cannot supply a path, a grant or an
// overwrite decision. A late entry cannot attach to a different destination.
func (a *App) batchItem(r *http.Request, token string) (*http.Request, func(bool), error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	b := a.batches.live[token]
	if b == nil || !b.adding {
		return nil, nil, errors.New("This transfer review has ended")
	}
	b.submitted = true
	b.inFlight++
	return r.WithContext(context.WithValue(r.Context(), batchContextKey{}, b)), func(failed bool) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if failed {
			b.rejected++
		}
		b.inFlight--
		b.last = time.Now()
	}, nil
}

func (b *transferBatch) check(direction, profile, bucket, identity string) error {
	if b != nil && (b.direction != direction || b.profile != profile || b.bucket != bucket || b.identity != identity) {
		return errors.New("This entry does not match the transfer review")
	}
	return nil
}

func (a *App) noteFolder(ctx context.Context) {
	if b := requestBatch(ctx); b != nil {
		a.mu.Lock()
		b.markers++
		a.mu.Unlock()
	}
}

func (a *App) trackTransferLocked(b *transferBatch, t *Transfer) {
	if a.batches == nil {
		return
	}
	if b == nil {
		// Open copies, recovered stops and ungrouped jobs still affect the taskbar.
		b = &transferBatch{id: id(), profile: t.ProfileID, expected: 1, quiet: true, jobs: make(map[string]*Transfer)}
		a.batches.live[b.id] = b
	}
	b.jobs[t.ID] = t
}

// A failed attempt may be retried before the next sample. Freeze its outcome
// in its original batch and follow the new attempt independently. A resumed
// stop remains part of the original batch.
func (a *App) retryBatchLocked(t *Transfer, previous Transfer) {
	if a.batches == nil {
		return
	}
	a.batches.errorUntil = time.Time{}
	for _, b := range a.batches.live {
		if b.jobs[t.ID] != t {
			continue
		}
		if previous.Status == "stopped" {
			return
		}
		delete(b.jobs, t.ID)
		if previous.Status == "cancelled" {
			b.retiredCancels++
		} else {
			b.retiredFailures++
		}
		break
	}
	b := &transferBatch{id: id(), profile: t.ProfileID, expected: 1, quiet: t.OpenCopy, jobs: make(map[string]*Transfer)}
	a.batches.live[b.id] = b
	a.trackTransferLocked(b, t)
}

type progressMode int

const (
	progressClear progressMode = iota
	progressUnknown
	progressNormal
	progressPaused
	progressError
)

type desktopProgress struct {
	mode     progressMode
	permille int
}

func (a *App) monitorDesktop(update func(desktopProgress, []batchSummary)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing {
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-a.ctx.Done():
				update(desktopProgress{}, nil)
				return
			case now := <-tick.C:
				update(a.batchProgress(now))
			}
		}
	}()
}

// Include completed bytes while siblings are running. Unknown sizes and an
// open submission are indeterminate. A fully read stream is not yet a saved file.
func (a *App) batchProgress(now time.Time) (desktopProgress, []batchSummary) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing || a.batches == nil {
		return desktopProgress{}, nil
	}
	var reports []batchSummary
	var active, unknown, paused, failed bool
	var done, total float64
	for token, b := range a.batches.live {
		// A lost start response leaves the page without a token to close.
		// Before the first item there is no progress or user decision to
		// wait for. Retire unused reservations silently and promptly.
		if b.adding && !b.submitted && len(b.jobs) == 0 {
			if now.Sub(b.last) >= 30*time.Second {
				delete(a.batches.live, token)
			}
			continue
		}
		if b.adding && b.inFlight == 0 && now.Sub(b.last) >= 2*time.Hour {
			b.adding = false
			b.preparationFailures++
		}
		preparing := b.adding || b.inFlight > 0
		prepFailures := max(b.preparationFailures, b.rejected)
		report := batchSummary{ID: token, Skipped: b.skipped, Folders: b.folders, Markers: b.markers, Interrupted: b.interrupted, Failed: prepFailures + b.retiredFailures, Cancelled: b.retiredCancels}
		if !preparing {
			// Count only reviewed folder entries. Implicit parent markers are extra.
			accounted := len(b.jobs) + b.retiredFailures + b.retiredCancels + b.folders + b.skipped + prepFailures
			report.Interrupted = b.interrupted && accounted < b.expected
			if b.markers < b.folders || accounted > b.expected || accounted < b.expected && !b.interrupted {
				report.Failed = max(report.Failed, b.retiredFailures+1)
			}
		}
		running, unmeasured := false, false
		var bytes, size float64
		for _, t := range b.jobs {
			switch t.Status {
			case "completed":
				if t.SaveError != "" || t.CleanupError != "" {
					report.Failed++
				} else {
					report.Completed++
				}
			case "failed":
				report.Failed++
				continue
			case "cancelled":
				report.Cancelled++
				continue
			case "stopped":
				report.Stopped++
			default:
				running = true
				unmeasured = unmeasured || t.Total <= 0
			}
			if t.Total > 0 {
				size += float64(t.Total)
				bytes += float64(min(max(t.Done, 0), t.Total))
			}
		}
		// Keep the original failure in its batch's one-time report, but
		// only the new attempt contributes to current taskbar state.
		unresolved := report.Failed > b.retiredFailures
		if !preparing && !running {
			if !b.quiet {
				reports = append(reports, report)
				b.quiet = true
			}
			if report.Stopped == 0 {
				delete(a.batches.live, token)
				if unresolved {
					a.batches.errorUntil = now.Add(4 * time.Second)
				}
				continue
			}
		}
		active = active || preparing || running
		unknown = unknown || preparing || unmeasured
		paused = paused || report.Stopped > 0
		failed = failed || unresolved
		done += bytes
		total += size
	}
	var p desktopProgress
	if total > 0 {
		p.permille = min(999, int(1000*done/total))
	}
	switch {
	case failed || now.Before(a.batches.errorUntil):
		p.mode = progressError
	case !active && paused:
		p.mode = progressPaused
	case active && (unknown || total == 0):
		p.mode = progressUnknown
	case active:
		p.mode = progressNormal
	}
	return p, reports
}
