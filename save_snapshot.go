package main

import (
	"errors"
	"os"
	"path/filepath"
)

type saveFileID struct {
	Volume, Index uint64
}

// Missing files are published with an exclusive link. An overwrite needs
// the exact existing file, size and modification time the user reviewed.
type saveSnapshot struct {
	Root     saveFileID
	Exists   bool
	File     saveFileID
	Size     int64
	Modified int64
}

var errSaveChanged = errors.New("The destination changed. Choose where to save again")

func saveRootID(root *os.Root) (saveFileID, error) {
	dir, err := root.Open(".")
	if err != nil {
		return saveFileID{}, err
	}
	defer dir.Close()
	return saveFileIdentity(dir)
}

func (s saveSnapshot) checkRoot(root *os.Root) error {
	current, err := saveRootID(root)
	if err != nil || current != s.Root {
		return errSaveChanged
	}
	return nil
}

func inspectSaveTarget(root *os.Root, rootID saveFileID, name string) (saveSnapshot, error) {
	s := saveSnapshot{Root: rootID}
	if err := treeDirectories(root, filepath.Dir(name), false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return s, err
	}
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if !info.Mode().IsRegular() || localLink(info) {
		return s, errors.New("A folder or link occupies the chosen filename")
	}
	f, err := root.Open(name)
	if err != nil {
		return s, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !sameEntry(info, actual) {
		return s, errSaveChanged
	}
	s.Exists, s.Size, s.Modified = true, actual.Size(), actual.ModTime().UnixNano()
	s.File, err = saveFileIdentity(f)
	return s, err
}

func (s saveSnapshot) check(root *os.Root, name string) error {
	if err := s.checkRoot(root); err != nil {
		return err
	}
	got, err := inspectSaveTarget(root, s.Root, name)
	if err != nil || got != s {
		return errSaveChanged
	}
	return nil
}
