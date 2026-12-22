//go:build desktop && windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func sameTestDownload(selected, expected string) bool {
	file, err := os.Stat(selected)
	if err != nil {
		return false
	}
	want, err := os.Stat(expected)
	return err == nil && os.SameFile(file, want)
}

func TestExplorerNormalizesCaseWithoutOpening(t *testing.T) {
	_, task := savedHistoryFixture(t)
	path := task.SavedPath
	dir := filepath.Dir(path)
	variants := map[string]string{
		"drive":    strings.ToLower(path[:1]) + path[1:],
		"parent":   filepath.Join(filepath.Dir(dir), "saved", filepath.Base(path)),
		"filename": filepath.Join(dir, strings.ToUpper(filepath.Base(path))),
	}
	// Runner and user profiles can use the short form of a parent
	// directory even when the saved filename itself uses the long form.
	buf := make([]uint16, 32768)
	ptr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	n, err := windows.GetShortPathName(ptr, &buf[0], uint32(len(buf)))
	if err == nil && n > 0 && n < uint32(len(buf)) {
		if short := windows.UTF16ToString(buf[:n]); !strings.EqualFold(short, dir) {
			variants["short-parent"] = filepath.Join(short, filepath.Base(path))
		}
	}
	for name, variant := range variants {
		t.Run(name, func(t *testing.T) {
			if _, err := os.Stat(variant); os.IsNotExist(err) {
				t.Skip("alternate case is a separate name in this directory")
			}
			copy := task
			copy.SavedPath, copy.destination = variant, &downloadTarget{Path: variant}
			called := false
			err := revealSavedFile(copy, func(checked string) error {
				return withExplorerItem(checked, func(_ unsafe.Pointer) error {
					called = true
					return nil
				})
			})
			if err != nil || !called {
				t.Fatalf("expected one verified Shell item: %v", err)
			}
		})
	}
}

func TestExplorerHistoryFilesystems(t *testing.T) {
	for fs, ok := range map[string]bool{"NTFS": true, "ReFS": true, "FAT": false, "exFAT": false, "FAT32": false, "": false} {
		if supportsHistoryID(fs) != ok {
			t.Errorf("unexpected filesystem support for %s", fs)
		}
	}
	if unsafe.Sizeof(historyFileID{}) != 24 {
		t.Fatal("incorrect FILE_ID_INFO layout")
	}
}

func TestExplorerChecksDestination(t *testing.T) {
	_, task := savedHistoryFixture(t)
	path := task.SavedPath
	dir, name := filepath.Split(path)
	parent := filepath.Clean(dir)
	if err := revealSavedFile(task, func(selected string) error {
		if !sameTestDownload(selected, path) {
			t.Errorf("selected %q", selected)
		}
		if os.Rename(path, path+".moved") == nil {
			t.Fatal("file was not held during dispatch")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reject := func(tr Transfer) {
		t.Helper()
		err := revealSavedFile(tr, func(string) error { t.Fatal("unsafe target reached the shell"); return nil })
		if !errors.Is(err, errRevealChanged) {
			t.Fatalf("expected a safe error, got %v", err)
		}
	}
	for _, bad := range []string{"..\\relative", "\\\\host\\share\\file", "\\\\?\\C:\\device", dir + "NUL", path + ":stream", dir + "..\\Saved\\" + name} {
		other := task
		other.SavedPath, other.destination = bad, &downloadTarget{Path: bad}
		reject(other)
	}
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, alter := range []func(*savedDownload){
		func(s *savedDownload) { s.File.High ^= 1 },
		func(s *savedDownload) { s.Parent.High ^= 1 },
		func(s *savedDownload) { s.File.Volume ^= 1 },
	} {
		other, proof := task, *task.saved
		alter(&proof)
		other.saved = &proof
		reject(other)
	}
	original, err := os.Stat(path)
	require(err)
	require(os.Rename(path, path+".old"))
	reject(task)
	require(os.WriteFile(path, []byte("different file"), 0600))
	require(os.Chtimes(path, original.ModTime(), original.ModTime()))
	reject(task) // Same length and time, different file.
	require(os.Remove(path))
	require(os.Rename(path+".old", path))
	require(os.Rename(parent, parent+".old"))
	require(os.Mkdir(parent, 0700))
	old := filepath.Join(parent+".old", name)
	require(os.Link(old, path))
	reject(task) // Same file, new parent.
	require(os.Remove(path))
	require(os.Remove(parent))
	if err := os.Symlink(parent+".old", parent); err == nil {
		reject(task)
		require(os.Remove(parent))
	}
	require(os.Rename(parent+".old", parent))
	require(os.WriteFile(path, []byte("edited"), 0600))
	reject(task)
}
