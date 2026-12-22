//go:build desktop && windows

package main

import (
	"context"
	"errors"
	"runtime"
	"syscall"
	"unicode/utf16"
	"unsafe"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

// OPENFILENAMEW, including the reserved fields added with Windows 2000.
// https://learn.microsoft.com/windows/win32/api/commdlg/ns-commdlg-openfilenamew
type openFileName struct {
	size                         uint32
	owner, instance              uintptr
	filter, customFilter         *uint16
	maxCustomFilter, filterIndex uint32
	file                         *uint16
	maxFile                      uint32
	fileTitle                    *uint16
	maxFileTitle                 uint32
	initialDir, title            *uint16
	flags                        uint32
	fileOffset, fileExtension    uint16
	defaultExt                   *uint16
	customData, hook             uintptr
	templateName                 *uint16
	reserved                     uintptr
	reservedSize, flagsEx        uint32
}

var commonDialogs = windows.NewLazySystemDLL("comdlg32.dll")

// Both S_OK and S_FALSE increment the apartment's reference count. x/sys
// returns S_FALSE as a non-nil error when this thread is already an STA.
func initializePickerSTA() error {
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	if err == syscall.Errno(1) {
		return nil
	}
	return err
}

func chooseWindowsDownload(window context.Context, suggested string) (string, error) {
	if suggested == "" {
		return wailsruntime.OpenDirectoryDialog(window, wailsruntime.OpenDialogOptions{Title: "Choose download folder"})
	}
	return windowsSaveAs(harborWindow(), suggested, "")
}

// Use Explorer's common Save As dialog without OFN_OVERWRITEPROMPT. Harbor
// confirms replacement once, after Go has captured the exact existing file.
func windowsSaveAs(owner uintptr, suggested, initialDir string) (string, error) {
	if owner == 0 || !validSaveName(suggested) {
		return "", errors.New("Cannot open Save As for this window")
	}
	// CommDlgExtendedError is thread-local. The shell also expects an STA.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initializePickerSTA(); err != nil {
		return "", err
	}
	defer windows.CoUninitialize()
	name, err := windows.UTF16FromString(suggested)
	if err != nil || len(name) > 32768 {
		return "", errors.New("Invalid suggested filename")
	}
	buf := make([]uint16, 32768)
	copy(buf, name)
	filter := utf16.Encode([]rune("All files (*.*)\x00*.*\x00\x00"))
	const (
		hideReadOnly       = 0x4
		noChangeDir        = 0x8
		pathMustExist      = 0x800
		noTestFileCreate   = 0x10000
		explorer           = 0x80000
		noDereferenceLinks = 0x100000
	)
	ofn := openFileName{
		owner: owner, file: &buf[0], maxFile: uint32(len(buf)), filter: &filter[0], filterIndex: 1,
		flags: hideReadOnly | noChangeDir | pathMustExist | noTestFileCreate | explorer | noDereferenceLinks,
	}
	ofn.size = uint32(unsafe.Sizeof(ofn))
	if initialDir != "" {
		ofn.initialDir, err = windows.UTF16PtrFromString(initialDir)
		if err != nil {
			return "", err
		}
	}
	ok, _, _ := commonDialogs.NewProc("GetSaveFileNameW").Call(uintptr(unsafe.Pointer(&ofn)))
	if ok == 0 {
		if code, _, _ := commonDialogs.NewProc("CommDlgExtendedError").Call(); code != 0 {
			return "", errors.New("Windows could not open Save As")
		}
		return "", nil
	}
	return windows.UTF16ToString(buf), nil
}
