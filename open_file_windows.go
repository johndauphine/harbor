package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// Preserve Windows' protection for files originating outside the machine.
// Invoke the registered open verb with no parameters or command interpreter.
func openAssociatedFile(filename string) error {
	if err := os.WriteFile(filename+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0600); err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(filename)
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("open")
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}
