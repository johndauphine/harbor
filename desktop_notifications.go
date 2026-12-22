package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
)

// A fresh preference object invalidates pending UI work and activation
// callbacks on every change, even a rapid off/on cycle. Never hold a store
// lock during a Windows call or wait for the UI thread during shutdown.
type desktopNotifications struct {
	change      sync.Mutex
	current     atomic.Pointer[notificationPreference]
	save        func(bool) error
	closed      atomic.Bool
	iconWarning atomic.Bool
}

type notificationPreference struct {
	enabled bool
	state   atomic.Int32
}

const (
	noticeStarting int32 = iota
	noticeReady
	noticeQuiet
	noticeUnavailable
	noticeUnsaved
)

type notificationStatus struct {
	Enabled bool
	Unsaved bool
	Message string
}

func (p *notificationPreference) status() notificationStatus {
	status := notificationStatus{Enabled: p.enabled}
	switch p.state.Load() {
	case noticeUnsaved:
		status.Unsaved = true
		status.Message = "Off for this session. Could not save the change. Alerts may return on restart."
	case noticeUnavailable:
		status.Message = "Windows notifications unavailable. Check Tasks or turn notifications off and on to retry."
	case noticeQuiet:
		status.Message = "Windows paused the last alert. Check Tasks for transfer results."
	case noticeReady:
		status.Message = "On while Harbor is open. Windows may silence alerts."
	default:
		if p.enabled {
			status.Message = "Starting Windows notifications…"
		} else {
			status.Message = "Off. Turn on for one summary per batch while Harbor is open."
		}
	}
	return status
}

func (a *App) desktopNotificationSettings() *desktopNotifications {
	n := &desktopNotifications{}
	// Persist just one opt-in bit, in this instance's locked profile store.
	// Existing stores and unreadable or invalid values default to off.
	var enabled int
	if db, err := a.openStore(); err == nil {
		if db.QueryRow("SELECT enabled FROM desktop_notifications WHERE singleton=1").Scan(&enabled) != nil {
			enabled = 0
		}
		db.Close()
	}
	n.current.Store(&notificationPreference{enabled: enabled == 1})
	n.save = func(enabled bool) error {
		db, err := a.openStore()
		if err != nil {
			return err
		}
		defer db.Close()
		if _, err = db.Exec("CREATE TABLE IF NOT EXISTS desktop_notifications(singleton INTEGER PRIMARY KEY CHECK(singleton=1), enabled INTEGER NOT NULL CHECK(enabled IN (0,1)))"); err != nil {
			return err
		}
		_, err = db.Exec("INSERT OR REPLACE INTO desktop_notifications(singleton,enabled) VALUES(1,?)", enabled)
		return err
	}
	return n
}

func (n *desktopNotifications) serve(w http.ResponseWriter, r *http.Request) {
	var request *struct{ Enabled *bool }
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&request) != nil || request == nil || d.Decode(&struct{}{}) != io.EOF {
		http.Error(w, "Invalid notification setting", http.StatusBadRequest)
		return
	}
	n.change.Lock()
	defer n.change.Unlock()
	if n.closed.Load() || r.Context().Err() != nil {
		http.Error(w, "Window closing", http.StatusServiceUnavailable)
		return
	}
	if request.Enabled != nil {
		next := &notificationPreference{enabled: *request.Enabled}
		// Opting out is immediate, even if settings storage fails. Opting
		// in is effective only after the explicit choice has been saved.
		if !next.enabled {
			n.current.Store(next)
		}
		if n.save(next.enabled) != nil {
			if next.enabled {
				http.Error(w, "Could not save Windows notifications. Check Tasks for results.", http.StatusServiceUnavailable)
				return
			}
			next.state.Store(noticeUnsaved)
		}
		n.current.Store(next)
	}
	w.Header().Set("Content-Type", "application/json")
	status := n.current.Load().status()
	if n.iconWarning.Load() {
		status.Message += " Windows could not remove an inactive icon. It may remain until you close Harbor."
	}
	_ = json.NewEncoder(w).Encode(status)
}

// Only fixed strings and aggregate counts cross the Windows boundary. In
// particular the batch identifier never becomes notification or click data.
func notificationText(r batchSummary) (string, string) {
	title := "Transfers completed"
	switch {
	case r.Failed > 0:
		title = "Transfer failure"
	case r.Stopped > 0 || r.Interrupted:
		title = "Transfers stopped"
	case r.Cancelled > 0:
		title = "Transfers cancelled"
	case r.Skipped > 0:
		title = "Transfers skipped"
	}
	var counts []string
	for _, item := range []struct {
		n     int
		label string
	}{
		{r.Completed, "completed"}, {r.Failed, "failed"}, {r.Cancelled, "cancelled"},
		{r.Stopped, "stopped"}, {r.Skipped, "skipped"},
	} {
		if item.n > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", item.n, item.label))
		}
	}
	if entries := max(r.Folders, r.Markers); entries == 1 {
		counts = append(counts, "1 folder entry")
	} else if entries > 1 {
		counts = append(counts, fmt.Sprintf("%d folder entries", entries))
	}
	if r.Interrupted {
		counts = append(counts, "Stopped adding items")
	}
	if len(counts) == 0 {
		return "Harbor · Check Tasks", "No transfer results available."
	}
	return "Harbor · " + title, strings.Join(counts, " · ")
}
