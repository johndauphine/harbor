//go:build desktop && windows

package main

import (
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"golang.org/x/sys/windows"
)

// The shell sends TaskbarButtonCreated both on initial display and after
// recreating a taskbar. Do not call ITaskbarList3 before that message.
// https://learn.microsoft.com/windows/win32/api/shobjidl_core/nn-shobjidl_core-itaskbarlist3
var (
	commonControls  = windows.NewLazySystemDLL("comctl32.dll")
	setSubclass     = commonControls.NewProc("SetWindowSubclass")
	removeSubclass  = commonControls.NewProc("RemoveWindowSubclass")
	nextSubclass    = commonControls.NewProc("DefSubclassProc")
	registerMessage = user32Window.NewProc("RegisterWindowMessageW")
	taskbarWindows  sync.Map // HWND -> *taskbarButton; no Go pointers stored in Windows
	taskbarCallback uintptr
)

func init() {
	taskbarCallback = windows.NewCallback(taskbarMessage)
}

type taskbarButton struct {
	notifications *notificationIcon
	hwnd, created uintptr
	invoke        func(func()) bool
	generation    atomic.Uint64
	pending       atomic.Bool
	last          atomic.Pointer[taskbarFrame]
}

type taskbarFrame struct {
	generation uint64
	desktopProgress
}

func (b *taskbarButton) attach(hwnd uintptr, invoke func(func()) bool) {
	if hwnd == 0 || setSubclass.Find() != nil || removeSubclass.Find() != nil || nextSubclass.Find() != nil {
		return
	}
	name, _ := windows.UTF16PtrFromString("TaskbarButtonCreated")
	message, _, _ := registerMessage.Call(uintptr(unsafe.Pointer(name)))
	if message == 0 {
		return
	}
	b.hwnd, b.created, b.invoke = hwnd, message, invoke
	taskbarWindows.Store(hwnd, b)
	if ok, _, _ := setSubclass.Call(hwnd, taskbarCallback, 1, 0); ok == 0 {
		taskbarWindows.Delete(hwnd)
	}
}

func taskbarMessage(hwnd, msg, w, l, subclass, ref uintptr) uintptr {
	if item, ok := taskbarWindows.Load(hwnd); ok {
		b := item.(*taskbarButton)
		switch msg {
		case b.created:
			b.recreated()
		case 0x0082: // WM_NCDESTROY
			if n := b.notifications; n != nil {
				n.settings.closed.Store(true)
				n.remove()
			}
			taskbarWindows.Delete(hwnd)
			removeSubclass.Call(hwnd, taskbarCallback, subclass)
		default:
			if n := b.notifications; n != nil && n.click(hwnd, msg, l) {
				return 0
			}
		}
	}
	result, _, _ := nextSubclass.Call(hwnd, msg, w, l)
	return result
}

func (b *taskbarButton) recreated() {
	b.generation.Add(1)
	// Retire the old callback on this very message. The monitor can take
	// another 200 ms to register the new icon.
	if b.notifications != nil {
		b.notifications.remove()
	}
}

// The worker samples Go state even when the WebView is minimized or paused.
// At most one update can await the UI thread. A missed update, a recreated
// button or a failed shell call is retried from the latest sample.
func (b *taskbarButton) update(p desktopProgress) {
	frame := taskbarFrame{b.generation.Load(), p}
	if frame.generation == 0 {
		return
	}
	if last := b.last.Load(); last != nil && *last == frame {
		return
	}
	if !b.pending.CompareAndSwap(false, true) {
		return
	}
	if !b.invoke(func() {
		defer b.pending.Store(false)
		if current, _ := taskbarWindows.Load(b.hwnd); current != b || b.generation.Load() != frame.generation || harborWindow() != b.hwnd {
			return
		}
		if showTaskbarProgress(b.hwnd, p) {
			b.last.Store(&frame)
		} else {
			// A successful value call followed by a failed state change
			// invalidates even a previously successful clear.
			b.last.Store(nil)
		}
	}) {
		b.pending.Store(false)
	}
}

// Keep the COM interface local to the window STA and release it there. Both
// supported builds have 64-bit uintptr, including the two ULONGLONG values.
func showTaskbarProgress(hwnd uintptr, p desktopProgress) bool {
	if hwnd == 0 || unsafe.Sizeof(hwnd) != 8 {
		return false
	}
	clsid := ole.NewGUID("{56FDF344-FD6D-11D0-958A-006097C9A090}")
	iid := ole.NewGUID("{EA1AFB91-9E28-4B86-90E9-9E9F8A5EEFAF}")
	obj, err := ole.CreateInstance(clsid, iid)
	if err != nil || obj == nil {
		return false
	}
	defer obj.Release()
	// IUnknown (3), ITaskbarList (5), ITaskbarList2 (1), then ITaskbarList3.
	v := (*[11]uintptr)(unsafe.Pointer(obj.RawVTable))
	ptr := uintptr(unsafe.Pointer(obj))
	if hr, _, _ := syscall.SyscallN(v[3], ptr); int32(hr) < 0 {
		return false
	} // HrInit
	state := [...]uintptr{progressClear: 0, progressUnknown: 1, progressNormal: 2, progressError: 4, progressPaused: 8}[p.mode]
	if state >= 2 {
		// Show a visible red/yellow indicator even before the first byte.
		value := p.permille
		if p.mode != progressNormal {
			value = max(10, value)
		}
		if hr, _, _ := syscall.SyscallN(v[9], ptr, hwnd, uintptr(value), 1000); int32(hr) < 0 {
			return false
		}
	}
	hr, _, _ := syscall.SyscallN(v[10], ptr, hwnd, state)
	return int32(hr) >= 0
}
