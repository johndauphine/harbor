//go:build desktop && windows

package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestNotificationIconLifecycle(t *testing.T) {
	if unsafe.Sizeof(shellIconData{}) != 976 || unsafe.Offsetof(shellIconData{}.info) != 304 || unsafe.Offsetof(shellIconData{}.balloonIcon) != 968 {
		t.Fatal("incorrect Windows notification structure")
	}
	n := &notificationIcon{settings: &desktopNotifications{}}
	var calls []uintptr
	var delivered []string
	var fail uintptr = 99
	quiet := false
	n.accepts = func() (bool, bool) { return !quiet, true }
	n.shell = func(command uintptr, d *shellIconData) bool {
		calls = append(calls, command)
		if command == iconModify {
			if d.flags != 0x10 || d.infoFlags&0x90 != 0x90 {
				t.Fatal("expected silent Windows notification respecting quiet time")
			}
			delivered = append(delivered, windows.UTF16ToString(d.title[:])+" "+windows.UTF16ToString(d.info[:]))
		}
		return command != fail
	}
	choice := func(on bool) *notificationPreference {
		p := &notificationPreference{enabled: on}
		n.settings.current.Store(p)
		return p
	}
	reports := []batchSummary{{ID: "personal", Completed: 1}, {ID: "personal", Failed: 1, Cancelled: 1}}
	n.apply(0, choice(false), true, reports)
	if len(calls) > 0 {
		t.Fatal("registered when disabled")
	}
	for _, bad := range []uintptr{iconAdd, iconVersion} {
		fail = bad
		p := choice(true)
		n.apply(0, p, true, reports)
		if p.state.Load() != noticeUnavailable || n.active != nil || len(delivered) != 0 {
			t.Fatal("registration failure ignored")
		}
		if bad == iconVersion && calls[len(calls)-1] != iconDelete {
			t.Fatal("leaked failed registration")
		}
	}
	fail = 99
	p := choice(true)
	n.apply(0, p, true, reports)
	if p.state.Load() != noticeReady || len(delivered) != 2 || strings.Contains(strings.Join(delivered, " "), "personal") {
		t.Fatalf("unexpected notices %+v", delivered)
	}
	old := n.data
	button := &taskbarButton{notifications: n}
	button.recreated()
	if n.click(0, uintptr(old.callback), uintptr(old.id)<<16|balloonClick) || n.active != nil {
		t.Fatal("accepted stale callback before the next monitor sample")
	}
	n.apply(0, p, true, nil) // Explorer recreation
	if len(delivered) != 2 || n.data.id == old.id || n.click(0, uintptr(old.callback), uintptr(old.id)<<16|balloonClick) {
		t.Fatal("stale activation or replay")
	}
	if n.click(1, uintptr(n.data.callback), uintptr(n.data.id)<<16|balloonClick) || n.click(0, uintptr(n.data.callback), uintptr(n.data.id)<<16|0x404) {
		t.Fatal("accepted a foreign window or timeout")
	}
	quiet = true
	n.apply(0, p, false, reports)
	if p.state.Load() != noticeQuiet || len(delivered) != 2 {
		t.Fatal("ignored quiet time")
	}
	quiet = false
	n.apply(0, p, false, nil)
	if len(delivered) != 2 {
		t.Fatal("replayed after quiet time")
	}
	fail = iconModify
	n.apply(0, p, false, reports[:1])
	if p.state.Load() != noticeUnavailable {
		t.Fatal("lost shell failure")
	}
	off := choice(false)
	n.apply(0, p, true, reports)
	if len(delivered) != 3 || n.click(0, uintptr(n.data.callback), uintptr(n.data.id)<<16|balloonClick) {
		t.Fatal("late delivery after opt-out")
	}
	n.apply(0, off, true, nil)
	if n.active != nil || calls[len(calls)-1] != iconDelete {
		t.Fatal("icon still registered")
	}
	p = choice(true)
	n.apply(0, p, true, nil)
	n.settings.closed.Store(true)
	n.apply(0, p, false, reports)
	if n.click(0, uintptr(n.data.callback), uintptr(n.data.id)<<16|balloonClick) || len(delivered) != 3 {
		t.Fatal("delivery or activation after shutdown")
	}
	n.remove()
}

func TestNotificationUnavailableShell(t *testing.T) {
	s := new(desktopNotifications)
	p := &notificationPreference{enabled: true}
	s.current.Store(p)
	n := &notificationIcon{settings: s}
	n.update(&taskbarButton{}, []batchSummary{{Completed: 1}})
	if !strings.Contains(p.status().Message, "unavailable") {
		t.Fatal("missing shell was not reported")
	}
}

func TestNotificationIconDeleteRetry(t *testing.T) {
	p := &notificationPreference{enabled: true}
	n := &notificationIcon{settings: &desktopNotifications{}, active: p, data: shellIconData{id: 31}}
	n.settings.current.Store(p)
	deletes := 0
	n.shell = func(command uintptr, d *shellIconData) bool {
		if command != iconDelete || n.active != nil || d.id != 31 {
			t.Fatal("wrong icon or callback still enabled")
		}
		deletes++
		return deletes >= 3
	}
	n.remove()
	if !n.settings.iconWarning.Load() || n.active != nil || deletes != 2 {
		t.Fatal("missing inactive-icon warning")
	}
	n.remove()
	if n.settings.iconWarning.Load() || deletes != 3 {
		t.Fatal("inactive icon cleanup not retried")
	}
}

func TestNotificationDeliveryFailureIsLocalToOneBatch(t *testing.T) {
	p := &notificationPreference{enabled: true}
	n := &notificationIcon{settings: &desktopNotifications{}, active: p, accepts: func() (bool, bool) { return true, true }}
	n.settings.current.Store(p)
	var sent []string
	n.shell = func(command uintptr, d *shellIconData) bool {
		sent = append(sent, windows.UTF16ToString(d.info[:]))
		return len(sent) > 1
	}
	n.apply(0, p, false, []batchSummary{{Completed: 2}, {Cancelled: 1}})
	if len(sent) != 2 || sent[0] != "2 completed" || sent[1] != "1 cancelled" || p.state.Load() != noticeUnavailable {
		t.Fatalf("lost an independent summary or the delivery warning: %v %+v", sent, p.status())
	}
}

func TestNotificationCleanupRetainsOldIconAfterNewRegistration(t *testing.T) {
	p := &notificationPreference{enabled: true}
	n := &notificationIcon{settings: &desktopNotifications{}, active: p, data: shellIconData{id: 23}}
	n.settings.current.Store(p)
	recovered := false
	n.shell = func(command uintptr, d *shellIconData) bool {
		return command != iconDelete || d.id != 23 || recovered
	}
	n.remove()
	n.apply(0, p, true, nil)
	if n.active != p || n.data.id == 23 {
		t.Fatal("stale icon blocked a new registration")
	}
	n.remove()
	if !n.settings.iconWarning.Load() || len(n.stale) != 1 || !n.stale[23] {
		t.Fatal("removed the new ID but lost the old one")
	}
	recovered = true
	n.remove()
	if n.settings.iconWarning.Load() || len(n.stale) > 0 {
		t.Fatal("old icon was not retired when the shell recovered")
	}
}

// TestDesktopWindowSmoke opts into this harness separately. Exercise the
// real shell registration and callback, without operating Notification
// Center or changing any Windows setting.
type notificationProbe struct {
	sent     chan error
	previous shellIconData
}

var errTestQuiet = errors.New("Windows requested quiet. Skipped delivery and verified in-app status")

func (probe *notificationProbe) run(step string) error {
	h := harborWindow()
	value, ok := taskbarWindows.Load(h)
	if !ok {
		return fmt.Errorf("test notification window missing")
	}
	button := value.(*taskbarButton)
	if step == "result" {
		select {
		case err := <-probe.sent:
			return err
		case <-time.After(4 * time.Second):
			return fmt.Errorf("missing notification")
		}
	}
	done := make(chan error, 1)
	if !button.invoke(func() {
		n := button.notifications
		switch step {
		case "prepare":
			if n.active != nil || n.settings.current.Load().enabled {
				done <- fmt.Errorf("notifications defaulted to on")
				return
			}
			n.shell = func(command uintptr, d *shellIconData) bool {
				ok := sendShellIcon(command, d)
				if command == iconModify {
					var failure error
					if !ok {
						failure = errors.New("Shell_NotifyIconW rejected a registered alert")
					}
					select {
					case probe.sent <- failure:
					default:
					}
				}
				return ok
			}
			n.accepts = func() (bool, bool) {
				allow, ok := acceptsNotices()
				if !allow && ok {
					select {
					case probe.sent <- errTestQuiet:
					default:
					}
				}
				return allow, ok
			}
		case "click", "stale":
			d := probe.previous
			if step == "click" {
				if n.active == nil {
					done <- fmt.Errorf("no active registration")
					return
				}
				d = n.data
				probe.previous = d
			} else if n.settings.current.Load().enabled {
				done <- fmt.Errorf("notification remained enabled")
				return
			}
			if ok, _, _ := user32Window.NewProc("PostMessageW").Call(h, uintptr(d.callback), 0, uintptr(d.id)<<16|balloonClick); ok == 0 {
				done <- fmt.Errorf("callback dispatch failed")
				return
			}
		default:
			done <- fmt.Errorf("unknown notification test step")
			return
		}
		done <- nil
	}) {
		return fmt.Errorf("test window closed")
	}
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		return fmt.Errorf("notification probe timeout")
	}
}
