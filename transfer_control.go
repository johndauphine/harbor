package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type transferControlResult struct {
	Affected int
	Errors   []string
}

func transferInProgress(status string) bool {
	switch status {
	case "queued", "running", "stopping", "cancelling":
		return true
	default:
		return false
	}
}

func (a *App) launchTransferLocked(t *Transfer) {
	id, attempt := t.ID, t.attempt
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		a.run(id, attempt)
	}()
}

// Stop retains durable progress. A running worker remains unavailable for
// restart until it has left the transfer engine.
func markStopped(t *Transfer) {
	t.Status = "stopped"
	t.Error = ""
	t.Done = checkpointBytes(t.checkpoint)
	t.Resumable = t.Done > 0
	t.ResumedBytes = 0
}

func (a *App) stopTransferLocked(t *Transfer) (bool, error) {
	previous := *t
	switch t.Status {
	case "queued":
		markStopped(t)
		t.cancel = nil
	case "running":
		if t.userCancelled {
			return false, nil
		}
		t.Status = "stopping"
	default:
		return false, nil
	}
	if err := a.persistTransferLocked(t); err != nil {
		*t = previous
		return false, err
	}
	if previous.cancel != nil {
		previous.cancel()
	}
	return true, nil
}

func hasCancelledWork(t *Transfer) bool {
	return t.checkpoint != nil || t.partialPath != "" || t.multipartID != ""
}

func (a *App) CancelTransfer(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing {
		return errShuttingDown
	}
	if t := a.transfers[id]; t != nil {
		_, err := a.cancelTransferLocked(t)
		return err
	}
	return nil
}

func (a *App) cancelTransferLocked(t *Transfer) (bool, error) {
	if t.userCancelled && t.Status != "stopped" {
		return false, nil
	}
	previous := *t
	cleanup := false
	switch t.Status {
	case "running":
		// The running worker owns its cleanup.
	case "stopping":
		t.Status = "cancelling"
	case "queued", "stopped":
		t.Status = "cancelled"
		t.cancel = nil
		cleanup = hasCancelledWork(t)
		if cleanup {
			t.Status = "cancelling"
		}
	default:
		return false, nil
	}
	t.userCancelled = true
	t.Resumable = false
	if err := a.persistTransferLocked(t); err != nil {
		*t = previous
		return false, err
	}
	if previous.cancel != nil {
		previous.cancel()
	}
	if cleanup {
		spec := *t
		// Keep a large Cancel All from dispatching one vault lookup and
		// one timed abort for every stopped multipart upload at once.
		if a.cleanupSlots == nil {
			a.cleanupSlots = make(chan struct{}, 2)
		}
		slots := a.cleanupSlots
		a.workers.Add(1)
		go func() {
			defer a.workers.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			a.finishCancelledTransfer(spec)
		}()
	}
	return true, nil
}

func (a *App) finishCancelledTransfer(t Transfer) {
	a.profileMu.RLock()
	// Abort only Harbor's recorded upload at its original endpoint and remove
	// only recorded partial downloads. Keep the staged source for manual retry.
	err := a.cleanupRetiredTransferLocked(t)
	a.profileMu.RUnlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	current := a.transfers[t.ID]
	if current == nil || current.attempt != t.attempt || current.Status != "cancelling" {
		return
	}
	current.Status = "cancelled"
	current.Error = ""
	if err != nil {
		current.Status = "failed"
		current.Error = err.Error()
	}
	if err := a.persistTransferLocked(current); err != nil {
		current.Status = "failed"
		current.Error = err.Error()
	}
}

// All refers to the queue across connections. An explicit list limits a
// reviewed cancellation or context-menu command to its original targets.
func (a *App) controlTransfers(action string, ids []string) (transferControlResult, error) {
	var result transferControlResult
	if action != "start" && action != "stop" && action != "cancel" {
		return result, errors.New("Unknown transfer action")
	}
	selected := make(map[string]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	type stoppedTask struct {
		id, key string
		attempt uint64
	}
	var stopped []stoppedTask
	a.mu.Lock()
	if a.closing {
		a.mu.Unlock()
		return result, errShuttingDown
	}
	for _, id := range a.transferOrder {
		t := a.transfers[id]
		if t == nil || ids != nil && !selected[id] {
			continue
		}
		var changed bool
		var err error
		switch action {
		case "start":
			if t.Status == "stopped" {
				stopped = append(stopped, stoppedTask{id, t.Key, t.attempt})
			}
		case "stop":
			changed, err = a.stopTransferLocked(t)
		case "cancel":
			changed, err = a.cancelTransferLocked(t)
		}
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("%s: %s", t.Key, err))
		}
		if changed {
			result.Affected++
		}
	}
	a.mu.Unlock()
	for _, t := range stopped {
		if err := a.restartTransfer(t.id, true, t.attempt); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("%s: %s", t.key, err))
		} else {
			result.Affected++
		}
	}
	return result, nil
}

func (a *App) restartErrorLocked(id string, stopped bool, attempt uint64) error {
	if a.closing {
		return errShuttingDown
	}
	t := a.transfers[id]
	if t != nil && a.deletionBlockedLocked(t.ProfileID, t.Bucket, t.Key) {
		return errors.New("Deletion is running in this scope; wait before retrying")
	}
	if stopped {
		if t == nil || t.Status != "stopped" || t.attempt != attempt {
			return errors.New("This transfer is no longer stopped")
		}
		return nil
	}
	if t == nil || (t.Status != "failed" && t.Status != "cancelled") {
		return errors.New("Only failed or cancelled transfers can be retried")
	}
	return nil
}
func (a *App) RetryTransfer(id string) error {
	return a.restartTransfer(id, false, 0)
}

func (a *App) restartTransfer(id string, stopped bool, attempt uint64) error {
	// Reject invalid requests without waiting for a vault operation. Admission
	// itself is serialized with profile deletion and rechecked under both locks.
	a.mu.Lock()
	preflight := a.restartErrorLocked(id, stopped, attempt)
	a.mu.Unlock()
	if preflight != nil {
		return preflight
	}
	a.profileMu.Lock()
	defer a.profileMu.Unlock()
	a.mu.Lock()
	if err := a.restartErrorLocked(id, stopped, attempt); err != nil {
		a.mu.Unlock()
		return err
	}
	t := a.transfers[id]
	identityErr := error(nil)
	if t.ConnectionIdentity == "" && a.journalEnabled {
		identityErr = errUnverifiedTransfer
	} else if _, err := a.connectionLocked(t.ProfileID, t.ConnectionIdentity); err != nil {
		identityErr = err
	}
	if identityErr != nil {
		spec := *t
		a.mu.Unlock()
		// A changed revision can only retire old recovery state. It must never
		// authorize resending payload to a newly configured account or endpoint.
		cleanupErr := a.cleanupRetiredTransferLocked(spec)
		return errors.Join(identityErr, cleanupErr)
	}
	if t.userCancelled && t.checkpoint != nil {
		spec := *t
		a.mu.Unlock()
		cleanup, cancel := context.WithTimeout(a.ctx, 5*time.Second)
		var err error
		if spec.multipartID != "" {
			var selected Profile
			for _, p := range a.profiles {
				if p.ID == spec.ProfileID {
					selected = p
				}
			}
			raw, getErr := a.secretGet(credentialID(selected))
			err = getErr
			if err == nil {
				var c *s3.Client
				c, err = configuredS3Client(cleanup, selected, raw)
				if err == nil {
					err = a.cleanupMultipartWithClient(cleanup, a.tuneClient(c, selected), spec)
				}
			}
		}
		cancel()
		if err != nil {
			return err
		}
		if spec.Direction == "download" {
			err = a.discardDownloadCheckpoint(spec)
		} else {
			err = a.storeCheckpoint(spec, nil, "")
		}
		if err != nil {
			return err
		}
		a.mu.Lock()
		if err = a.restartErrorLocked(id, stopped, attempt); err != nil {
			a.mu.Unlock()
			return err
		}
		t = a.transfers[id]
	}
	if t.checkpoint == nil {
		if err := a.removePartial(t); err != nil {
			a.mu.Unlock()
			return err
		}
	}
	if t.Direction == "upload" && t.multipartID == "" {
		if _, err := os.Stat(t.Path); err != nil {
			a.mu.Unlock()
			return errors.New("Staged upload unavailable; choose the local file again")
		}
	}
	previous := *t
	t.attempt++
	t.userCancelled = false
	t.ResumedBytes = 0
	t.Status = "queued"
	t.Done = 0
	if stopped {
		t.Done = checkpointBytes(t.checkpoint)
	}
	t.Error = ""
	if err := a.persistTransferLocked(t); err != nil {
		*t = previous
		a.mu.Unlock()
		return err
	}
	a.retryBatchLocked(t, previous)
	a.launchTransferLocked(t)
	a.mu.Unlock()
	return nil
}
