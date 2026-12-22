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
	return desktopOptionsWithPickers(app, windowsPickers{upload: chooseWindowsUpload, save: chooseWindowsDownload, certificate: chooseWindowsCertificate, reveal: showInExplorer})
}

type windowsPickers struct {
	reveal      func(Transfer) error
	upload      func(context.Context, bool) ([]string, error)
	save        func(context.Context, string) (string, error)
	certificate func(context.Context) (string, error)
}

func chooseWindowsCertificate(window context.Context) (string, error) {
	return wailsruntime.OpenFileDialog(window, wailsruntime.OpenDialogOptions{
		Title: "Choose a custom CA file",
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "PEM certificates", Pattern: "*.pem;*.crt;*.cer"},
			{DisplayName: "All files", Pattern: "*.*"},
		},
	})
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

func desktopOptionsWithPickers(app *App, choose windowsPickers) *options.App {
	saved := app.loadWindowPreference()
	notifications := app.desktopNotificationSettings()
	var showOnce sync.Once
	var window context.Context
	ready := make(chan struct{})
	picker := &desktopDialogs{
		reveal:        choose.reveal,
		notifications: notifications,
		certificate: func() (string, error) {
			select {
			case <-ready:
				if choose.certificate != nil {
					return choose.certificate(window)
				}
			default:
			}
			return "", errors.New("Certificate picker unavailable")
		},
		open: func(folder bool) ([]string, error) {
			select {
			case <-ready:
				return choose.upload(window, folder)
			default:
				return nil, errors.New("Desktop window is not ready")
			}
		},
		save: func(suggested string) (string, error) {
			select {
			case <-ready:
				return choose.save(window, suggested)
			default:
				return "", errors.New("Desktop window is not ready")
			}
		},
	}
	opts := &options.App{
		Title: "Harbor", Width: windowMinWidth, Height: windowMinHeight,
		MinWidth: windowMinWidth, MinHeight: windowMinHeight, StartHidden: true,
		AssetServer: &assetserver.Options{Handler: desktopHandler(app, picker)},
		Windows:     &windows.Options{Theme: windows.SystemDefault, WindowClassName: harborWindowClass},
		OnDomReady: func(ctx context.Context) {
			showOnce.Do(func() {
				window = ctx
				icon := &notificationIcon{settings: notifications, shell: sendShellIcon, accepts: acceptsNotices,
					focusTasks: func() { wailsruntime.EventsEmit(ctx, "harbor:show-transfers") }}
				bar := &taskbarButton{notifications: icon}
				installWindowHooks(ctx, &picker.drops, bar)
				app.monitorDesktop(func(progress desktopProgress, reports []batchSummary) {
					bar.update(progress)
					icon.update(bar, reports)
				})
				close(ready)
				placed := restoreDesktopWindow(ctx, saved)
				wailsruntime.WindowShow(ctx)
				if !placed {
					wailsruntime.WindowMaximise(ctx)
				}
			})
		},
		OnBeforeClose: func(context.Context) bool {
			notifications.closed.Store(true)
			app.beginShutdown()
			picker.drops.stop()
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
