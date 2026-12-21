//go:build desktop && windows

package main

import (
	"context"
	"os"
	"strconv"
	"unsafe"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

const (
	windowMinWidth  = 960
	windowMinHeight = 640
)

// Normal is the outer, restored window in WINDOWPLACEMENT workspace pixels.
// Keep it even when the user closes from a maximized or minimized window.
type windowPreference struct {
	Normal    windows.Rect
	DPI       int
	Maximized bool
}

func (p windowPreference) valid() bool {
	r := p.Normal
	// Reject corrupt coordinates before asking Windows to move the hidden
	// window. WM_SIZE delivers each dimension in a 16-bit word.
	width, height := int64(r.Right)-int64(r.Left), int64(r.Bottom)-int64(r.Top)
	return p.DPI >= 48 && p.DPI <= 960 &&
		r.Left >= -1<<24 && r.Top >= -1<<24 && r.Right <= 1<<24 && r.Bottom <= 1<<24 &&
		width > 0 && width <= 65535 && height > 0 && height <= 65535
}

// The placement is a best-effort preference in the same store as the other
// desktop settings. Missing or malformed values must never prevent startup.
func (a *App) loadWindowPreference() windowPreference {
	db, err := a.openStore()
	if err != nil {
		return windowPreference{}
	}
	defer db.Close()
	var p windowPreference
	r := &p.Normal
	err = db.QueryRow("SELECT x1,y1,x2,y2,dpi,maximized FROM desktop_window WHERE singleton=1").
		Scan(&r.Left, &r.Top, &r.Right, &r.Bottom, &p.DPI, &p.Maximized)
	if err != nil || !p.valid() {
		return windowPreference{}
	}
	return p
}

func (a *App) saveWindowPreference(p windowPreference) error {
	if !p.valid() {
		return nil
	}
	db, err := a.openStore()
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS desktop_window (
		singleton INTEGER PRIMARY KEY CHECK(singleton=1),
		x1 INTEGER, y1 INTEGER, x2 INTEGER, y2 INTEGER, dpi INTEGER, maximized INTEGER)`)
	if err != nil {
		return err
	}
	r := p.Normal
	_, err = db.Exec("INSERT OR REPLACE INTO desktop_window(singleton,x1,y1,x2,y2,dpi,maximized) VALUES(1,?,?,?,?,?,?)",
		r.Left, r.Top, r.Right, r.Bottom, p.DPI, p.Maximized)
	return err
}

// Fit the outer frame, including the native caption. Scale offsets relative to
// the monitor, never around the origin of the entire multi-monitor desktop.
func (p windowPreference) fit(work windows.Rect, dpi int) windows.Rect {
	saved := p.valid()
	visible := saved && p.Normal.Left < work.Right && p.Normal.Right > work.Left &&
		p.Normal.Top < work.Bottom && p.Normal.Bottom > work.Top
	axis := func(lo, hi, from, to int32, minimum, preferred int) (int32, int32) {
		space := int(hi - lo)
		minimum = min(space, minimum*dpi/96)
		size := min(preferred*dpi/96, space-48*dpi/96)
		if saved {
			size = (int(to-from)*dpi + p.DPI/2) / p.DPI
		}
		size = max(minimum, min(size, space))
		offset := (space - size) / 2
		if visible {
			offset = max(0, min((int(from-lo)*dpi+p.DPI/2)/p.DPI, space-size))
		}
		start := lo + int32(offset)
		return start, start + int32(size)
	}
	var r windows.Rect
	r.Left, r.Right = axis(work.Left, work.Right, p.Normal.Left, p.Normal.Right, windowMinWidth, 1280)
	r.Top, r.Bottom = axis(work.Top, work.Bottom, p.Normal.Top, p.Normal.Bottom, windowMinHeight, 820)
	return r
}

// Wails v2 exposes neither the restored bounds of a maximized window nor
// monitor work areas. Scope native placement calls to this process's form.
var (
	harborWindowClass = "HarborDesktop." + strconv.Itoa(os.Getpid())
	user32Window      = windows.NewLazySystemDLL("user32.dll")
	findWindow        = user32Window.NewProc("FindWindowW")
	getPlacement      = user32Window.NewProc("GetWindowPlacement")
	setPlacement      = user32Window.NewProc("SetWindowPlacement")
	monitorFromWindow = user32Window.NewProc("MonitorFromWindow")
	getMonitorInfo    = user32Window.NewProc("GetMonitorInfoW")
	getWindowDPI      = user32Window.NewProc("GetDpiForWindow")
)

type nativePlacement struct {
	Length, Flags, ShowCmd   uint32
	MinPosition, MaxPosition [2]int32
	Normal                   windows.Rect
}

type nativeMonitor struct {
	Size         uint32
	Screen, Work windows.Rect
	Flags        uint32
}

func harborWindow() uintptr {
	class, _ := windows.UTF16PtrFromString(harborWindowClass)
	h, _, _ := findWindow.Call(uintptr(unsafe.Pointer(class)), 0)
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(windows.HWND(h), &pid); err != nil || pid != uint32(os.Getpid()) {
		return 0
	}
	return h
}

func windowDPI(h uintptr) int {
	if getWindowDPI.Find() == nil {
		if dpi, _, _ := getWindowDPI.Call(h); dpi != 0 {
			return int(dpi)
		}
	}
	return 96
}

func readWindowPreference() windowPreference {
	h := harborWindow()
	if h == 0 {
		return windowPreference{}
	}
	var p nativePlacement
	p.Length = uint32(unsafe.Sizeof(p))
	if ok, _, _ := getPlacement.Call(h, uintptr(unsafe.Pointer(&p))); ok == 0 {
		return windowPreference{}
	}
	return windowPreference{Normal: p.Normal, DPI: windowDPI(h), Maximized: p.ShowCmd == windows.SW_SHOWMAXIMIZED}
}

func placeHiddenWindow(h uintptr, normal windows.Rect) bool {
	p := nativePlacement{Normal: normal, ShowCmd: windows.SW_HIDE,
		MinPosition: [2]int32{-1, -1}, MaxPosition: [2]int32{-1, -1}}
	p.Length = uint32(unsafe.Sizeof(p))
	ok, _, _ := setPlacement.Call(h, uintptr(unsafe.Pointer(&p)))
	return ok != 0
}

func windowWorkspace(h uintptr) (windows.Rect, bool) {
	const nearest = 2 // MONITOR_DEFAULTTONEAREST
	monitor, _, _ := monitorFromWindow.Call(h, nearest)
	var info nativeMonitor
	info.Size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := getMonitorInfo.Call(monitor, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return windows.Rect{}, false
	}
	// WINDOWPLACEMENT already excludes app bars above or left of the
	// desktop. Use the monitor origin and the usable width and height.
	return info.workspace()
}

func (info nativeMonitor) workspace() (windows.Rect, bool) {
	width, height := info.Work.Right-info.Work.Left, info.Work.Bottom-info.Work.Top
	x, y := info.Screen.Left, info.Screen.Top
	return windows.Rect{Left: x, Top: y, Right: x + width, Bottom: y + height}, width > 0 && height > 0
}

func restoreDesktopWindow(ctx context.Context, saved windowPreference) bool {
	h := harborWindow()
	if h == 0 {
		return false
	}
	// Move to the saved monitor while still hidden. Windows can substitute
	// another display if it was unplugged. Query the resulting window's DPI.
	if saved.valid() {
		placeHiddenWindow(h, saved.Normal)
	}
	work, ok := windowWorkspace(h)
	if !ok {
		return false
	}
	dpi := windowDPI(h)
	width, height := int(work.Right-work.Left)*96/dpi, int(work.Bottom-work.Top)*96/dpi
	if width < windowMinWidth || height < windowMinHeight {
		wailsruntime.WindowSetMinSize(ctx, min(windowMinWidth, width), min(windowMinHeight, height))
	}
	return placeHiddenWindow(h, saved.fit(work, dpi))
}
