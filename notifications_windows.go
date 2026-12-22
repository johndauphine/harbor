//go:build desktop && windows

package main

import (
	"crypto/rand"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Use a window-scoped shell callback. The portable app has no activation
// server, executable path registration, shortcut, URL scheme or startup task.
// https://learn.microsoft.com/windows/win32/api/shellapi/nf-shellapi-shell_notifyiconw
var (
	noticeShell            = windows.NewLazySystemDLL("shell32.dll")
	notifyIconW            = noticeShell.NewProc("Shell_NotifyIconW")
	queryNotificationState = noticeShell.NewProc("SHQueryUserNotificationState")
	noticeClassIcon        = user32Window.NewProc("GetClassLongPtrW")
	noticeDefaultIcon      = user32Window.NewProc("LoadIconW")
	noticeIsIconic         = user32Window.NewProc("IsIconic")
	noticeIsEnabled        = user32Window.NewProc("IsWindowEnabled")
	noticeShow             = user32Window.NewProc("ShowWindow")
	noticeForeground       = user32Window.NewProc("SetForegroundWindow")
)

const (
	iconAdd       = 0
	iconModify    = 1
	iconDelete    = 2
	iconVersion   = 4
	iconSelect    = 0x400 // NIN_SELECT
	iconKeySelect = 0x401
	balloonClick  = 0x405 // NIN_BALLOONUSERCLICK
)

// NOTIFYICONDATAW, including the uVersion union.
type shellIconData struct {
	size                uint32
	window              uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, mask         uint32
	info                [256]uint16
	version             uint32
	title               [64]uint16
	infoFlags           uint32
	guid                windows.GUID
	balloonIcon         uintptr
}

func sendShellIcon(command uintptr, data *shellIconData) bool {
	if notifyIconW.Find() != nil || unsafe.Sizeof(*data) != 976 {
		return false
	}
	data.size = uint32(unsafe.Sizeof(*data))
	ok, _, _ := notifyIconW.Call(command, uintptr(unsafe.Pointer(data)))
	return ok != 0
}

func acceptsNotices() (bool, bool) {
	if queryNotificationState.Find() != nil {
		return false, false
	}
	var state uint32
	hr, _, _ := queryNotificationState.Call(uintptr(unsafe.Pointer(&state)))
	return state == 5, int32(hr) >= 0 // QUNS_ACCEPTS_NOTIFICATIONS
}

type notificationIcon struct {
	settings   *desktopNotifications
	shell      func(uintptr, *shellIconData) bool
	accepts    func() (bool, bool)
	focusTasks func()

	// Only the desktop monitor accesses the last requested values.
	requested  *notificationPreference
	generation uint64

	// Everything below is owned by the Wails window thread.
	active *notificationPreference
	data   shellIconData
	stale  map[uint32]bool
}

func (n *notificationIcon) current(p *notificationPreference) bool {
	return !n.settings.closed.Load() && n.settings.current.Load() == p
}

// Called on the Go sampling thread. The taskbar generation also publishes
// the window handle and UI dispatcher. Never resend a summary after failure,
// window recreation, opt-out, shutdown or a page refresh.
func (n *notificationIcon) update(b *taskbarButton, reports []batchSummary) {
	p := n.settings.current.Load()
	if n.settings.closed.Load() {
		return
	}
	generation := b.generation.Load()
	if generation == 0 {
		if p.enabled {
			p.state.Store(noticeUnavailable)
		}
		return
	}
	changed := n.requested != p || generation != n.generation
	if !changed && (!p.enabled || len(reports) == 0) {
		return
	}
	n.requested, n.generation = p, generation
	if !b.invoke(func() {
		if !n.current(p) || b.generation.Load() != generation {
			return
		}
		if owner, _ := taskbarWindows.Load(b.hwnd); owner != b || harborWindow() != b.hwnd {
			if p.enabled {
				p.state.Store(noticeUnavailable)
			}
			return
		}
		n.apply(b.hwnd, p, changed, reports)
	}) {
		if p.enabled {
			p.state.Store(noticeUnavailable)
		} else {
			n.settings.iconWarning.Store(true)
		}
	}
}

func (n *notificationIcon) remove() {
	if n.active != nil {
		n.active = nil
		n.retire()
	}
	// Keep the ID of each inactive icon until Windows accepts deletion.
	// The old shell may be gone, so cleanup must not block a fresh icon.
	for id := range n.stale {
		d := shellIconData{window: n.data.window, id: id}
		if n.shell(iconDelete, &d) || n.shell(iconDelete, &d) {
			delete(n.stale, id)
		}
	}
	n.settings.iconWarning.Store(len(n.stale) > 0)
}

func (n *notificationIcon) retire() {
	if n.stale == nil {
		n.stale = make(map[uint32]bool)
	}
	n.stale[n.data.id] = true
}

func (n *notificationIcon) register(hwnd uintptr) bool {
	name, _ := windows.UTF16PtrFromString("Harbor.Desktop.TransferNotification")
	callback, _, _ := registerMessage.Call(uintptr(unsafe.Pointer(name)))
	if callback == 0 {
		return false
	}
	// Borrow a shared icon. Do not destroy either the window class icon
	// or the system fallback.
	icon, _, _ := noticeClassIcon.Call(hwnd, ^uintptr(13)) // GCLP_HICON (-14)
	if icon == 0 {
		icon, _, _ = noticeDefaultIcon.Call(0, 32512)
	} // IDI_APPLICATION
	if icon == 0 {
		return false
	}
	var raw [2]byte
	rand.Read(raw[:])
	id := uint32(raw[0])<<8 | uint32(raw[1])
	for tries := 0; id == 0 || id == n.data.id || n.stale[id]; tries++ {
		if tries >= 65535 {
			return false
		}
		id = (id + 1) & 0xffff
	}
	d := shellIconData{window: hwnd, id: id, callback: uint32(callback), icon: icon, flags: 0x87} // MESSAGE | ICON | TIP | SHOWTIP
	tip, _ := windows.UTF16FromString("Harbor · Show transfers")
	copy(d.tip[:], tip)
	if !n.shell(iconAdd, &d) {
		return false
	}
	d.version = 4 // NOTIFYICON_VERSION_4
	n.data = d
	if !n.shell(iconVersion, &d) {
		n.retire()
		n.remove()
		return false
	}
	return true
}

func (n *notificationIcon) apply(hwnd uintptr, p *notificationPreference, changed bool, reports []batchSummary) {
	if !n.current(p) {
		return
	}
	if changed {
		n.remove()
		if !p.enabled || !n.current(p) {
			return
		}
		if !n.register(hwnd) {
			p.state.Store(noticeUnavailable)
			return
		}
		n.active = p
		if !n.current(p) {
			n.remove()
			return
		}
		p.state.Store(noticeReady)
	}
	if n.active != p {
		return
	}
	failed := false
	for _, r := range reports {
		allowed, ok := n.accepts()
		if !ok {
			p.state.Store(noticeUnavailable)
			return
		}
		if !allowed {
			if !failed {
				p.state.Store(noticeQuiet)
			}
			return
		}
		title, body := notificationText(r)
		d := n.data
		d.flags = 0x10     // NIF_INFO
		d.infoFlags = 0x91 // NIIF_INFO | NIIF_NOSOUND | NIIF_RESPECT_QUIET_TIME
		t, _ := windows.UTF16FromString(title)
		m, _ := windows.UTF16FromString(body)
		copy(d.title[:len(d.title)-1], t)
		copy(d.info[:len(d.info)-1], m)
		if !n.current(p) {
			return
		}
		if !n.shell(iconModify, &d) {
			p.state.Store(noticeUnavailable)
			failed = true
			continue
		}
		if !failed {
			p.state.Store(noticeReady)
		}
	}
}

// A version-four callback contains a 16-bit icon ID and event. Ignore all
// payloads except selection of this live icon or one of its notifications.
// No callback takes arguments from the notification or chooses a profile.
func (n *notificationIcon) click(hwnd, msg, l uintptr) bool {
	if n.active == nil || !n.current(n.active) || hwnd != n.data.window || msg != uintptr(n.data.callback) || l>>16 != uintptr(n.data.id) {
		return false
	}
	switch uint16(l) {
	case iconSelect, iconKeySelect, balloonClick:
		if enabled, _, _ := noticeIsEnabled.Call(hwnd); enabled != 0 && harborWindow() == hwnd {
			if minimized, _, _ := noticeIsIconic.Call(hwnd); minimized != 0 {
				noticeShow.Call(hwnd, windows.SW_RESTORE)
			}
			noticeForeground.Call(hwnd)
			if n.active != nil && n.current(n.active) {
				n.focusTasks()
			}
		}
		return true
	}
	return false
}
