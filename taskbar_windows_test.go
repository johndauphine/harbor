//go:build desktop && windows

package main

import (
	"context"
	"fmt"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// Invoked by TestDesktopWindowSmoke only with a real interactive Windows shell.
// Read the last successful ITaskbarList3 call, not the desired Go state.
func checkTaskbar(ctx context.Context, state string) error {
	hwnd := harborWindow()
	item, ok := taskbarWindows.Load(hwnd)
	if !ok {
		return fmt.Errorf("no taskbar listener for the test window")
	}
	b := item.(*taskbarButton)
	want := map[string]progressMode{"running": progressNormal, "paused": progressPaused, "clear": progressClear, "reviewing": progressUnknown}[state]
	wait := func(generation uint64) error {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			last := b.last.Load()
			if last != nil && last.generation >= generation && last.mode == want && (want != progressNormal || last.permille > 0) {
				return nil
			}
			time.Sleep(20 * time.Millisecond)
		}
		return fmt.Errorf("expected %s taskbar on generation %d, got generation %d frame %+v", state, generation, b.generation.Load(), b.last.Load())
	}
	if err := wait(1); err != nil || want != progressPaused {
		return err
	}
	wailsruntime.WindowMinimise(ctx)
	defer wailsruntime.WindowUnminimise(ctx)
	deadline := time.Now().Add(2 * time.Second)
	for !wailsruntime.WindowIsMinimised(ctx) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !wailsruntime.WindowIsMinimised(ctx) {
		return fmt.Errorf("test window did not minimize")
	}
	// Simulate the shell recreating only this button, without restarting Explorer.
	previous := b.generation.Load()
	if ok, _, _ := user32Window.NewProc("PostMessageW").Call(hwnd, b.created, 0, 0); ok == 0 {
		return fmt.Errorf("taskbar message failed")
	}
	return wait(previous + 1)
}
