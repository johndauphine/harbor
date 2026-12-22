//go:build !windows

package main

import (
	"errors"
	"os/exec"
	"runtime"
	"time"
)

func openAssociatedFile(filename string) error {
	var program string
	switch runtime.GOOS {
	case "darwin":
		program = "/usr/bin/open"
	case "linux":
		program = "xdg-open"
	default:
		return errors.New("No default application launcher is available")
	}
	cmd := exec.Command(program, filename)
	if err := cmd.Start(); err != nil {
		return err
	}
	// Report immediate association errors. Some xdg-open handlers keep
	// running until the user closes the document.
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait() }()
	select {
	case err := <-finished:
		return err
	case <-time.After(2 * time.Second):
		return nil
	}
}
