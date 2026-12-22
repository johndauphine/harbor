//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package main

import (
	"os"
	"syscall"
)

func saveFileIdentity(f *os.File) (saveFileID, error) {
	info, err := f.Stat()
	if err != nil {
		return saveFileID{}, err
	}
	st := info.Sys().(*syscall.Stat_t)
	return saveFileID{uint64(st.Dev), uint64(st.Ino)}, nil
}
