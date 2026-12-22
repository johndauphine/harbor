package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDesktopDropLifetime(t *testing.T) {
	d := new(desktopDrops)
	d.enable()
	take := func(ctx context.Context, scope uploadScope, token string) []string {
		_, paths := d.take(ctx, scope, token)
		return paths
	}
	scope := uploadScope{ProfileID: "profile", Bucket: "test", ConnectionIdentity: "identity"}
	first := d.begin(scope)
	next := d.begin(scope)
	d.receive(first, []string{"late"})
	if take(t.Context(), scope, first) != nil {
		t.Fatal("superseded selection returned")
	}
	d.receive(next, []string{"new"})
	if got := take(t.Context(), scope, next); len(got) != 1 || got[0] != "new" {
		t.Fatalf("new selection %v", got)
	}
	for _, replace := range []bool{true, false} {
		id := d.begin(scope)
		d.receive(id, []string{"scan"})
		scan, selected := d.take(t.Context(), scope, id)
		d.release(next)
		if scan == nil || scan.Err() != nil || len(selected) != 1 {
			t.Fatal("stale release cancelled a later scan")
		}
		if replace {
			d.begin(scope)
		} else {
			d.release(id)
		}
		if scan.Err() != context.Canceled {
			t.Fatal("superseded or cancelled scan still running")
		}
	}
	token := d.begin(scope)
	d.mu.Lock()
	d.pending.expires = time.Now().Add(-time.Second)
	d.mu.Unlock()
	d.receive(token, []string{"expired"})
	if take(t.Context(), scope, token) != nil {
		t.Fatal("expired request returned files")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	token = d.begin(scope)
	d.receive(token, []string{"cancelled"})
	if take(ctx, scope, token) != nil || take(t.Context(), scope, token) != nil {
		t.Fatal("cancelled selection could be claimed")
	}
	for _, shutdown := range []bool{false, true} {
		token = d.begin(scope)
		result := make(chan []string, 1)
		go func() { result <- take(t.Context(), scope, token) }()
		deadline := time.Now().Add(2 * time.Second)
		for {
			d.mu.Lock()
			claimed := d.pending != nil && d.pending.cancel != nil
			d.mu.Unlock()
			if claimed {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("claim did not start")
			}
			time.Sleep(time.Millisecond)
		}
		if take(t.Context(), scope, token) != nil {
			t.Fatal("concurrent claim succeeded")
		}
		if shutdown {
			d.stop()
		}
		d.receive(token, []string{"native"})
		select {
		case got := <-result:
			if shutdown && got != nil || !shutdown && (len(got) != 1 || got[0] != "native") {
				t.Fatalf("unexpected response %v during shutdown=%v", got, shutdown)
			}
		case <-time.After(time.Second):
			t.Fatal("callback or shutdown did not unblock waiting request")
		}
	}
	d.enable()
	if d.begin(scope) != "" {
		t.Fatal("late window callback re-enabled drops after shutdown")
	}
}

func TestDesktopDropInputs(t *testing.T) {
	for _, paths := range [][]string{
		{"relative.txt"}, {filepath.Join(chooserTempDir(t), "missing")}, {string(filepath.Separator)},
		make([]string, 1001),
	} {
		if files, err := collectUploads(t.Context(), paths, nil); err == nil || files != nil || len(paths) > 1000 && !strings.Contains(err.Error(), "1,000") {
			t.Fatalf("invalid mixed drop returned %d entries, %v", len(files), err)
		}
	}
}
