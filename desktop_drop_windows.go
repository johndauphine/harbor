//go:build desktop && windows

package main

import (
	"context"
	"net/url"
	"reflect"
	"runtime/debug"
	"strings"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/wailsapp/go-webview2/pkg/edge"
)

// Wails v2.15.0 converts WebView2's native file objects into the same string
// event that web messages can produce. Never grant access from OnFileDrop.
// Intercept only Harbor's additional-object messages before that conversion.
// This adapter is deliberately limited to the audited versions and field
// types. On upgrades the ordinary Windows pickers remain available.
func installWindowHooks(ctx context.Context, drops *desktopDrops, bar *taskbarButton) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	var wails, webview bool
	for _, dep := range info.Deps {
		if dep.Replace != nil {
			continue
		}
		switch dep.Path {
		case "github.com/wailsapp/wails/v2":
			wails = dep.Version == "v2.15.0"
		case "github.com/wailsapp/go-webview2":
			webview = dep.Version == "v1.0.22"
		}
	}
	if !wails || !webview {
		return
	}
	const pkg = "github.com/wailsapp/wails/v2/internal/frontend/desktop/windows"
	f := reflect.ValueOf(ctx.Value("frontend"))
	if f.Kind() != reflect.Pointer || f.IsNil() {
		return
	}
	f = f.Elem()
	if f.Kind() != reflect.Struct || f.Type().PkgPath() != pkg || f.Type().Name() != "Frontend" {
		return
	}
	window, chrome := f.FieldByName("mainWindow"), f.FieldByName("chromium")
	if window.Kind() != reflect.Pointer || window.IsNil() || window.Type().Elem().PkgPath() != pkg ||
		window.Type().Elem().Name() != "Window" || chrome.Kind() != reflect.Pointer || chrome.IsNil() ||
		chrome.Type() != reflect.TypeFor[*edge.Chromium]() {
		return
	}
	// Read the two existing pointers by type, never by field offset. Only
	// install the callback on the same window thread which invokes it.
	ui, ok := reflect.NewAt(window.Type().Elem(), window.UnsafePointer()).Interface().(interface {
		Invoke(func()) bool
		InvokeRequired() bool
	})
	if !ok {
		return
	}
	view := (*edge.Chromium)(chrome.UnsafePointer())
	ui.Invoke(func() {
		if ui.InvokeRequired() {
			return
		}
		// Wails queues WindowShow on this same thread after the hooks.
		bar.attach(harborWindow(), ui.Invoke)
		previous := view.MessageWithAdditionalObjectsCallback
		if previous == nil || !view.HasCapability(edge.GetAdditionalObjects) {
			return
		}
		view.MessageWithAdditionalObjectsCallback = func(message string, sender *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
			token, ours := strings.CutPrefix(message, "harbor:drop:")
			if !ours {
				previous(message, sender, args)
				return
			}
			if len(token) != 32 || sender == nil || args == nil {
				return
			}
			top, err := sender.GetSource()
			if err != nil || !dropSource(top) {
				return
			}
			source, err := args.GetSource()
			if err != nil || source != top {
				return
			}
			drops.receive(token, windowDropPaths(args))
		}
		drops.enable()
	})
}

func dropSource(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "http" && u.Host == "wails.localhost" && u.User == nil && u.Path == "/"
}

var webViewFileIID = ole.NewGUID("{F2C19559-6BC1-4583-A757-90021BE9AFEC}")

func windowDropPaths(args *edge.ICoreWebView2WebMessageReceivedEventArgs) []string {
	objects, err := args.GetAdditionalObjects()
	if err != nil || objects == nil {
		return nil
	}
	defer objects.Release()
	count, err := objects.GetCount()
	if err != nil || count == 0 || count > 1000 {
		return nil
	}
	paths := make([]string, count)
	for i := range count {
		value, err := objects.GetValueAtIndex(i)
		if err != nil || value == nil {
			return nil
		}
		// GetValueAtIndex returns IUnknown. Require ICoreWebView2File, even if
		// WebView2 adds other kinds of additional objects in a future release.
		unknown := (*ole.IUnknown)(unsafe.Pointer(value))
		var file *edge.ICoreWebView2File
		err = unknown.PutQueryInterface(webViewFileIID, &file)
		unknown.Release()
		if err != nil || file == nil {
			return nil
		}
		path, err := file.GetPath()
		file.Release()
		if err != nil || path == "" {
			return nil
		}
		paths[i] = path
	}
	return paths
}
