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
var errSaveOccupied = errors.New("A folder or link occupies the chosen filename")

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
	if err != nil {
		return err
	}
	if current != s.Root {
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
		return s, errSaveOccupied
	}
	f, err := root.Open(name)
	if err != nil {
		return s, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil {
		return s, err
	}
	if !sameEntry(info, actual) {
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
	return s.compare(inspectSaveTarget(root, s.Root, name))
}

func (s saveSnapshot) compare(got saveSnapshot, err error) error {
	if errors.Is(err, errSaveOccupied) || errors.Is(err, errDirectoryConflict) {
		return errSaveChanged
	}
	// A transient sharing or access failure must block publication without
	// retiring the transfer's verified ranges.
	if err != nil {
		return err
	}
	if got != s {
		return errSaveChanged
	}
	return nil
}
