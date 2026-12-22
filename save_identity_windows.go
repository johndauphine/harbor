package main

import (
	"os"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func saveFileIdentity(f *os.File) (saveFileID, error) {
	var info windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info)
	runtime.KeepAlive(f)
	return saveFileID{uint64(info.VolumeSerialNumber), uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)}, err
}

func historyFileIdentity(f *os.File) (historyFileID, error) {
	defer runtime.KeepAlive(f)
	return historyHandleIdentity(windows.Handle(f.Fd()))
}

func supportsHistoryID(fs string) bool {
	return strings.EqualFold(fs, "NTFS") || strings.EqualFold(fs, "ReFS")
}

// FILE_ID_INFO contains a 64-bit volume serial and a 128-bit file ID.
// ReFS needs both halves. FAT directory offsets can change on rename.
// https://learn.microsoft.com/windows/win32/api/fileapi/ns-fileapi-by_handle_file_information
func historyHandleIdentity(h windows.Handle) (historyFileID, error) {
	var fs [64]uint16
	if windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, nil, &fs[0], uint32(len(fs))) != nil ||
		!supportsHistoryID(windows.UTF16ToString(fs[:])) {
		return historyFileID{}, errRevealChanged
	}
	var id historyFileID
	err := windows.GetFileInformationByHandleEx(h, windows.FileIdInfo, (*byte)(unsafe.Pointer(&id)), uint32(unsafe.Sizeof(id)))
	return id, err
}
