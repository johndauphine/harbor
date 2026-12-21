//go:build desktop && windows

package main

import (
	"math"
	"path/filepath"
	"testing"

	"github.com/wailsapp/wails/v2/pkg/options"
	"golang.org/x/sys/windows"
)

func windowRect(left, top, right, bottom int32) windows.Rect {
	return windows.Rect{Left: left, Top: top, Right: right, Bottom: bottom}
}

func TestWindowPlacementFitsWorkspace(t *testing.T) {
	primary := windowRect(0, 0, 1920, 1040)
	small := windowRect(0, 0, 2880, 1680)
	left := windowRect(-1920, 0, 0, 1040)
	cases := []struct {
		name     string
		work     windows.Rect
		dpi      int
		normal   windows.Rect
		savedDPI int
		want     windows.Rect
	}{
		{"first launch", primary, 96, windows.Rect{}, 0, windowRect(320, 110, 1600, 930)},
		{"first launch at 250 percent", small, 240, windows.Rect{}, 0, windowRect(60, 40, 2820, 1640)},
		{"caption above screen", small, 240, windowRect(-20, -200, 3180, 1850), 240, small},
		{"small work area", windowRect(0, 0, 800, 600), 96, windows.Rect{}, 0, windowRect(0, 0, 800, 600)},
		{"restored normal", small, 240, windowRect(343, 60, 2761, 1660), 240, windowRect(343, 60, 2761, 1660)},
		{"monitor to the left", left, 96, windowRect(-1777, 30, -700, 812), 96, windowRect(-1777, 30, -700, 812)},
		{"disconnected monitor", primary, 96, windowRect(-1770, 100, -670, 800), 96, windowRect(410, 170, 1510, 870)},
		{"partial overlap", primary, 96, windowRect(1780, 910, 2780, 1610), 96, windowRect(920, 340, 1920, 1040)},
		{"changed DPI on secondary", left, 144, windowRect(-1820, 40, -820, 690), 96, windowRect(-1770, 60, -270, 1035)},
		{"invalid bounds", primary, 96, windowRect(math.MinInt32, 0, math.MaxInt32, 100), 96, windowRect(320, 110, 1600, 930)},
		{"invalid DPI", primary, 96, windowRect(15, 15, 1000, 800), 0, windowRect(320, 110, 1600, 930)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := windowPreference{Normal: tc.normal, DPI: tc.savedDPI}
			if got := p.fit(tc.work, tc.dpi); got != tc.want {
				t.Fatalf("placed %+v, want %+v", got, tc.want)
			}
			// Repeated close / reopen cycles must not creep toward the taskbar.
			next := windowPreference{Normal: tc.want, DPI: tc.dpi}
			if got := next.fit(tc.work, tc.dpi); got != tc.want {
				t.Fatalf("second launch moved to %+v", got)
			}
		})
	}
}

func TestWindowWorkspaceExcludesAppBarsOnce(t *testing.T) {
	screen := nativeMonitor{Screen: windowRect(-1600, -100, 0, 1000), Work: windowRect(-1550, -60, 0, 1000)}
	got, ok := screen.workspace()
	if !ok || got != windowRect(-1600, -100, -50, 960) {
		t.Fatalf("workspace %+v, valid %v", got, ok)
	}
}

func TestWindowPreferenceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.db")
	app := NewApp()
	app.configFile = path
	if p := app.loadWindowPreference(); p.valid() {
		t.Fatalf("new profile has placement %+v", p)
	}
	p := windowPreference{Normal: windowRect(-1400, 50, -100, 880), DPI: 120}
	for _, maximized := range []bool{false, true, false} {
		p.Maximized = maximized
		if err := app.saveWindowPreference(p); err != nil {
			t.Fatal(err)
		}
		reopened := NewApp()
		reopened.configFile = path
		if got := reopened.loadWindowPreference(); got != p {
			t.Fatalf("loaded %+v, want %+v", got, p)
		}
		opts := desktopOptions(reopened)
		if !opts.StartHidden || opts.OnDomReady == nil || (opts.WindowStartState == options.Maximised) != maximized {
			t.Fatal("startup must position before showing and restore the prior maximize state")
		}
	}
	if err := app.saveWindowPreference(windowPreference{}); err != nil {
		t.Fatal(err)
	}
	if app.loadWindowPreference() != p {
		t.Fatal("an unavailable native window erased good bounds")
	}
	db, err := app.openStore()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE desktop_window SET dpi=0, maximized=1"); err != nil {
		t.Fatal(err)
	}
	if got := app.loadWindowPreference(); got != (windowPreference{}) {
		t.Fatalf("corrupt layout should be ignored, got %+v", got)
	}
}
