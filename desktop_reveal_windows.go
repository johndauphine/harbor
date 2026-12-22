//go:build desktop && windows

package main

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func showInExplorer(t Transfer) error {
	return revealSavedFile(t, selectExplorerItem)
}

func safeExplorerParts(parts []string) bool {
	for _, part := range parts {
		if !safeLocalName(part) || strings.Contains(part, ".{") && strings.HasSuffix(part, "}") {
			return false
		}
	}
	return true
}

// Hold each path component without delete sharing until the Shell accepts
// the selection. Check reparse points before opening the next component.
// Explorer controls its own window and may display it asynchronously.
func revealSavedFile(t Transfer, selectItem func(string) error) error {
	path := t.SavedPath
	volume := filepath.VolumeName(path)
	if !t.canReveal() || !filepath.IsAbs(path) || filepath.Clean(path) != path ||
		len(volume) != 2 || volume[1] != ':' || !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ", rune(volume[0])) {
		return errRevealChanged
	}
	dir := volume + "\\"
	drive, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return errRevealChanged
	}
	switch windows.GetDriveType(drive) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK:
	default:
		return errRevealChanged
	}
	parts := strings.Split(path[len(dir):], "\\")
	if !safeExplorerParts(parts) {
		return errRevealChanged
	}
	var parent historyFileID
	for i := 0; i <= len(parts); i++ {
		if i > 0 {
			dir = filepath.Join(dir, parts[i-1])
		}
		ptr, err := windows.UTF16PtrFromString(dir)
		if err != nil {
			return errRevealChanged
		}
		// Attribute-only handles do not enforce share modes. Request read
		// access as well, without reading file data or listing the directory.
		handle, err := windows.CreateFile(ptr, windows.FILE_READ_DATA|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ, nil,
			windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err != nil {
			return errRevealChanged
		}
		defer windows.CloseHandle(handle)
		var info windows.ByHandleFileInformation
		if windows.GetFileInformationByHandle(handle, &info) != nil ||
			info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DEVICE) != 0 ||
			(info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != (i < len(parts)) {
			return errRevealChanged
		}
		if i < len(parts)-1 {
			continue
		}
		id, err := historyHandleIdentity(handle)
		if err != nil {
			return errRevealChanged
		}
		if i < len(parts) {
			parent = id
			continue
		}
		actual := savedDownload{Parent: parent, File: id,
			Size: int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow), Modified: info.LastWriteTime.Nanoseconds()}
		if actual != *t.saved {
			return errRevealChanged
		}
		// Explorer normalizes case. Ask the verified handle for the exact
		// spelling to compare with the PIDL, including on case-sensitive NTFS.
		buf := make([]uint16, 32768)
		n, err := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 0)
		if err != nil || n == 0 || n >= uint32(len(buf)) {
			return errRevealChanged
		}
		canonical, ok := strings.CutPrefix(windows.UTF16ToString(buf[:n]), "\\\\?\\")
		if !ok || !strings.EqualFold(filepath.VolumeName(canonical), volume) || !filepath.IsAbs(canonical) {
			return errRevealChanged
		}
		// A user profile or a parent folder can have an 8.3 alias. Accept
		// only its Windows expansion and check the expanded components too.
		if !strings.EqualFold(canonical, path) {
			n, err := windows.GetLongPathName(ptr, &buf[0], uint32(len(buf)))
			if err != nil || n == 0 || n >= uint32(len(buf)) ||
				!strings.EqualFold(windows.UTF16ToString(buf[:n]), canonical) ||
				!safeExplorerParts(strings.Split(canonical[len(volume)+1:], "\\")) {
				return errRevealChanged
			}
		}
		return selectItem(canonical)
	}
	return errRevealChanged
}

var explorerShell = windows.NewLazySystemDLL("shell32.dll")

// With a single absolute PIDL and count zero, Explorer opens the parent
// and selects the item. Never pass a command line or invoke a file verb.
// https://learn.microsoft.com/windows/win32/api/shlobj_core/nf-shlobj_core-shopenfolderandselectitems
func selectExplorerItem(path string) error {
	return withExplorerItem(path, func(pidl unsafe.Pointer) error {
		result, _, _ := explorerShell.NewProc("SHOpenFolderAndSelectItems").Call(uintptr(pidl), 0, 0, 0)
		if int32(result) != 0 {
			return errors.New("Windows Explorer could not select the item")
		}
		return nil
	})
}

func withExplorerItem(path string, selectItem func(unsafe.Pointer) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initializePickerSTA(); err != nil {
		return err
	}
	defer windows.CoUninitialize()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return errRevealChanged
	}
	var pidl unsafe.Pointer
	result, _, _ := explorerShell.NewProc("SHParseDisplayName").Call(
		uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&pidl)), 0, 0)
	if int32(result) != 0 || pidl == nil {
		return errRevealChanged
	}
	defer windows.CoTaskMemFree(pidl)
	// A shell namespace extension must not redirect the selected item.
	buf := make([]uint16, 32768)
	ok, _, _ := explorerShell.NewProc("SHGetPathFromIDListEx").Call(
		uintptr(pidl), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	if ok == 0 || windows.UTF16ToString(buf) != path {
		return errRevealChanged
	}
	return selectItem(pidl)
}
