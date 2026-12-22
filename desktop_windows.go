//go:build desktop && windows

package main

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

const desktopEnabled = true

func runDesktop(dbPath string, noAutoTuning bool) error {
	store, err := acquireStoreLock(dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	app := NewApp()
	app.configFile = store.path
	if err := app.startup(context.Background()); err != nil {
		return err
	}
	app.applyTransferTuningOverride(noAutoTuning)
	// Run returns after the native window closes. Keep the store locked until
	// active requests and transfers have unwound and their journal is saved.
	err = wails.Run(desktopOptions(app))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return errors.Join(err, app.shutdown(ctx))
}

func desktopOptions(app *App) *options.App {
	return desktopOptionsWithPicker(app, chooseWindowsUpload)
}

func chooseWindowsUpload(window context.Context, folder bool) ([]string, error) {
	if folder {
		path, err := wailsruntime.OpenDirectoryDialog(window, wailsruntime.OpenDialogOptions{Title: "Add folder to upload"})
		if err != nil || path == "" {
			return nil, err
		}
		return []string{path}, nil
	}
	return wailsruntime.OpenMultipleFilesDialog(window, wailsruntime.OpenDialogOptions{Title: "Add files to upload"})
}

func desktopOptionsWithPicker(app *App, choose func(context.Context, bool) ([]string, error)) *options.App {
	saved := app.loadWindowPreference()
	var showOnce sync.Once
	var window context.Context
	ready := make(chan struct{})
	picker := &desktopUploadPicker{open: func(folder bool) ([]string, error) {
		select {
		case <-ready:
			return choose(window, folder)
		default:
			return nil, errors.New("Desktop window is not ready")
		}
	}}
	opts := &options.App{
		Title: "Harbor", Width: windowMinWidth, Height: windowMinHeight,
		MinWidth: windowMinWidth, MinHeight: windowMinHeight, StartHidden: true,
		AssetServer: &assetserver.Options{Handler: desktopHandler(app, picker)},
		Windows:     &windows.Options{Theme: windows.SystemDefault, WindowClassName: harborWindowClass},
		OnDomReady: func(ctx context.Context) {
			showOnce.Do(func() {
				window = ctx
				close(ready)
				placed := restoreDesktopWindow(ctx, saved)
				wailsruntime.WindowShow(ctx)
				if !placed {
					wailsruntime.WindowMaximise(ctx)
				}
			})
		},
		OnBeforeClose: func(context.Context) bool {
			app.beginShutdown()
			if err := app.saveWindowPreference(readWindowPreference()); err != nil {
				log.Printf("Unable to save Harbor window placement: %v", err)
			}
			return false
		},
	}
	if saved.Maximized {
		opts.WindowStartState = options.Maximised
	}
	return opts
}
