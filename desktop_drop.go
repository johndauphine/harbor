package main

import (
	"context"
	"sync"
	"time"
)

// A private handler has one window and one upload draft. A drop needs both
// its current destination and an OS-backed selection. Neither a page event
// nor a request containing a path can create an upload reference.
type desktopDrops struct {
	mu              sync.Mutex
	enabled, closed bool
	pending         *pendingDrop
}

type pendingDrop struct {
	id       string
	scope    uploadScope
	expires  time.Time
	received bool
	cancel   context.CancelFunc
	paths    chan []string
}

func (d *desktopDrops) enable() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.enabled = true
}

func (d *desktopDrops) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	d.clear()
}

func (d *desktopDrops) clear() {
	if d.pending != nil {
		if d.pending.cancel != nil {
			d.pending.cancel()
		}
		d.pending = nil
	}
}

func (d *desktopDrops) release(token string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pending != nil && d.pending.id == token {
		d.clear()
	}
}

func (d *desktopDrops) begin(scope uploadScope) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.enabled || d.closed {
		return ""
	}
	d.clear()
	const lifetime = 10 * time.Second
	p := &pendingDrop{id: id(), scope: scope, expires: time.Now().Add(lifetime), paths: make(chan []string, 1)}
	d.pending = p
	token := p.id
	time.AfterFunc(lifetime, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		// A claimed drop is now owned by the request. A slow directory
		// scan can outlive the short window for delivering file objects.
		if d.pending != nil && d.pending.id == token && d.pending.cancel == nil {
			d.clear()
		}
	})
	return p.id
}

// Called only by the Windows object callback on the UI thread. Never block
// that thread on filesystem checks, directory scans or an HTTP handler.
func (d *desktopDrops) receive(token string, paths []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := d.pending
	if p == nil || p.id != token || p.received || !time.Now().Before(p.expires) {
		return
	}
	p.received = true
	p.paths <- paths
}

func (d *desktopDrops) take(ctx context.Context, scope uploadScope, token string) (context.Context, []string) {
	d.mu.Lock()
	p := d.pending
	if p == nil || p.id != token || p.cancel != nil || p.scope != scope {
		d.mu.Unlock()
		return nil, nil
	}
	if !time.Now().Before(p.expires) {
		d.clear()
		d.mu.Unlock()
		return nil, nil
	}
	ctx, p.cancel = context.WithCancel(ctx)
	d.mu.Unlock()
	// The asset request and WebView2 callback may arrive in either order.
	var paths []string
	select {
	case paths = <-p.paths:
	case <-time.After(3 * time.Second):
	case <-ctx.Done():
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pending != p {
		return nil, nil
	}
	if len(paths) == 0 || !time.Now().Before(p.expires) || ctx.Err() != nil {
		d.clear()
		return nil, nil
	}
	return ctx, paths
}
