package main

import (
	"os"
	"runtime"

	"golang.org/x/sys/windows"
)

func saveFileIdentity(f *os.File) (saveFileID, error) {
	var info windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info)
	runtime.KeepAlive(f)
	return windowsFileID(info), err
}

func windowsFileID(info windows.ByHandleFileInformation) saveFileID {
	return saveFileID{uint64(info.VolumeSerialNumber), uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)}
}
