//go:build desktop && windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestExplorerChecksDestination(t *testing.T) {
	_, task := savedHistoryFixture(t)
	path := task.SavedPath
	dir, name := filepath.Split(path)
	parent := filepath.Clean(dir)
	if err := revealSavedFile(task, func(selected string) error {
		if selected != path {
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
