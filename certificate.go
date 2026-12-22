package main

import (
	"errors"
	"io"
	"os"
)

// Keep an accidental selection of a large data file out of the TLS parser
// and the transfer tuner. A bundle may also grow after a successful pick.
const maxCAFileSize = 16 << 20

var errCAFileSize = errors.New("Custom CA file exceeds the 16 MiB limit")

func checkCAFile(info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return errors.New("Choose a regular local CA file")
	}
	if info.Size() > maxCAFileSize {
		return errCAFileSize
	}
	return nil
}

func readCAFile(path string) ([]byte, error) {
	// Avoid opening special files such as named pipes. Manual paths may use
	// the system's usual certificate aliases, so check the resolved file.
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if err := checkCAFile(info); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err := checkCAFile(opened); err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, errors.New("Custom CA file changed while opening it")
	}
	return readCABundle(f)
}

func readCABundle(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxCAFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxCAFileSize {
		return nil, errCAFileSize
	}
	return data, nil
}
