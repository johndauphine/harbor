package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Local file selection is scoped to a single HTTP handler/session. The client
// only receives display metadata and opaque, destination-bound references.
type uploadScope struct {
	ProfileID, ConnectionIdentity, Bucket, Prefix string
}
type uploadEntry struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Path      string `json:"path"`
	Folder    bool   `json:"folder,omitempty"`
	Ticket    string `json:"ticket,omitempty"`
	localPath string
	snapshot  os.FileInfo
}
type uploadLocation struct {
	path    string
	root    os.FileInfo
	entries map[string]os.FileInfo
	scope   uploadScope
	created time.Time
}
type uploadGrant struct {
	scope   uploadScope
	entry   uploadEntry
	created time.Time
	busy    bool
}
type uploadChooser struct {
	mu        sync.Mutex
	locations map[string]uploadLocation
	grants    map[string]*uploadGrant
}

func (c *uploadChooser) prune() {
	if c.locations == nil {
		c.locations = make(map[string]uploadLocation)
		c.grants = make(map[string]*uploadGrant)
	}
	for k, v := range c.locations {
		if time.Since(v.created) > 30*time.Minute {
			delete(c.locations, k)
		}
	}
	for k, v := range c.grants {
		if !v.busy && time.Since(v.created) > 2*time.Hour {
			delete(c.grants, k)
		}
	}
}

func safeLocalName(name string) bool {
	if name == "" || name == "." || name == ".." || !utf8.ValidString(name) || !filepath.IsLocal(name) ||
		strings.ContainsAny(name, "/\\:") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	if runtime.GOOS != "windows" {
		return true
	}
	if strings.ContainsAny(name, "*?\"<>|") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	// Device recognition by the Windows path APIs varies with the OS version.
	// Reject reserved basenames even with an extension or superscript number.
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "AUX", "PRN", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	if strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT") {
		digit := base[3:]
		if utf8.RuneCountInString(digit) == 1 && strings.Contains("0123456789¹²³", digit) {
			return false
		}
	}
	return true
}

func systemDirectory(parent, name string) bool {
	return runtime.GOOS != "windows" && parent == "/" && (name == "proc" || name == "dev" || name == "sys")
}

// Resolve each directory from a local drive or Unix root. Reject links,
// network/device paths and dot segments before opening any user-supplied path.
func checkedDirectory(path string) (*os.Root, error) {
	volume := filepath.VolumeName(path)
	if !filepath.IsAbs(path) || (runtime.GOOS == "windows" && (len(volume) != 2 || volume[1] != ':' || !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ", rune(volume[0])))) {
		return nil, errors.New("Choose an absolute local folder on this computer")
	}
	tail := filepath.ToSlash(path[len(volume):])
	if strings.HasPrefix(tail, "//") {
		return nil, errors.New("Choose a local directory without network or device paths")
	}
	parts := strings.Split(tail, "/")
	for i, part := range parts {
		if part == "" {
			continue
		}
		if !safeLocalName(part) || (i == 1 && systemDirectory("/", part)) {
			return nil, errors.New("Invalid local folder or device path")
		}
	}
	root, err := os.OpenRoot(volume + string(filepath.Separator))
	if err != nil {
		return nil, err
	}
	for _, part := range parts {
		if part == "" {
			continue
		}
		info, e := root.Lstat(part)
		if e != nil || !info.IsDir() || localLink(info) {
			root.Close()
			if e != nil {
				return nil, e
			}
			return nil, errors.New("Choose a regular local directory without links")
		}
		child, e := root.OpenRoot(part)
		root.Close()
		if e != nil {
			return nil, e
		}
		actual, e := child.Stat(".")
		if e != nil || !os.SameFile(info, actual) {
			child.Close()
			return nil, errors.New("Folder changed during selection")
		}
		root = child
	}
	return root, nil
}

func sameEntry(a, b os.FileInfo) bool {
	return a != nil && b != nil && !localLink(b) && os.SameFile(a, b) && a.Mode() == b.Mode() && (a.IsDir() || a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()))
}
func inspectLocation(ctx context.Context, path string) (SaveLocations, uploadLocation, error) {
	var result SaveLocations
	var loc uploadLocation
	home, err := os.UserHomeDir()
	if err != nil {
		return result, loc, err
	}
	initial := path == ""
	if initial {
		path = filepath.Join(home, "Downloads")
	}
	root, err := checkedDirectory(path)
	if err != nil && initial {
		path = home
		root, err = checkedDirectory(path)
	}
	if err != nil {
		return result, loc, err
	}
	defer root.Close()
	path = filepath.Clean(path)
	info, err := root.Stat(".")
	if err != nil {
		return result, loc, err
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return result, loc, err
	}
	loc = uploadLocation{path: path, root: info, entries: make(map[string]os.FileInfo), created: time.Now()}
	result = SaveLocations{Path: path, Home: home, Parent: filepath.Dir(path), Folders: []string{}}
	for _, d := range entries {
		if err := ctx.Err(); err != nil {
			return SaveLocations{}, uploadLocation{}, err
		}
		if !safeLocalName(d.Name()) || systemDirectory(path, d.Name()) {
			continue
		}
		info, e := root.Lstat(d.Name())
		if e != nil || localLink(info) {
			continue
		}
		if info.IsDir() {
			result.Folders = append(result.Folders, d.Name())
		} else if info.Mode().IsRegular() {
			result.Files = append(result.Files, LocalFile{Name: d.Name(), Size: info.Size()})
		} else {
			continue
		}
		loc.entries[d.Name()] = info
	}
	return result, loc, nil
}

func (c *uploadChooser) list(ctx context.Context, path string, scope uploadScope) (SaveLocations, error) {
	result, loc, err := inspectLocation(ctx, path)
	if err != nil {
		return SaveLocations{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.prune()
	if len(c.locations) >= 16 {
		var oldest string
		for k, v := range c.locations {
			if oldest == "" || v.created.Before(c.locations[oldest].created) {
				oldest = k
			}
		}
		delete(c.locations, oldest)
	}
	result.LocationID = id()
	loc.scope = scope
	c.locations[result.LocationID] = loc
	return result, nil
}

func (c *uploadChooser) choose(ctx context.Context, scope uploadScope, location string, names []string, folder, current bool) ([]uploadEntry, error) {
	c.mu.Lock()
	c.prune()
	loc, ok := c.locations[location]
	c.mu.Unlock()
	if !ok || scope != loc.scope {
		return nil, errors.New("Reopen the local folder and review the selection")
	}
	if len(names) > 1000 || current && (!folder || len(names) != 0) || !current && len(names) == 0 {
		return nil, errors.New("Choose between 1 and 1,000 items")
	}
	root, err := checkedDirectory(loc.path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	here, err := root.Stat(".")
	if err != nil || !sameEntry(loc.root, here) {
		return nil, errors.New("Local folder changed. Open it again")
	}
	paths := make([]string, 0, len(names))
	if current {
		if loc.path == filepath.Dir(loc.path) {
			return nil, errors.New("Select a folder below the drive root")
		}
		paths = append(paths, loc.path)
	}
	seen := make(map[string]bool)
	for _, name := range names {
		before := loc.entries[name]
		if before == nil || !safeLocalName(name) || seen[name] || before.IsDir() != folder {
			return nil, errors.New("Choose an item in the displayed folder")
		}
		seen[name] = true
		now, e := root.Lstat(name)
		if e != nil || !sameEntry(before, now) {
			return nil, fmt.Errorf("%s changed. Open the folder again", name)
		}
		paths = append(paths, filepath.Join(loc.path, name))
	}
	files, err := collectLocalUploads(ctx, paths, folder)
	if err != nil {
		return nil, err
	}
	for _, entry := range files {
		if !folder && !sameEntry(loc.entries[entry.Name], entry.snapshot) {
			return nil, errors.New("File changed during selection")
		}
	}
	return c.grant(ctx, scope, files)
}

// Both choosers issue the same session- and destination-bound references.
// Validate the whole selection before issuing the first reference.
func (c *uploadChooser) grant(ctx context.Context, scope uploadScope, files []uploadEntry) ([]uploadEntry, error) {
	for _, entry := range files {
		keyBytes := len(scope.Prefix) + len(entry.Path)
		if entry.Folder {
			keyBytes++ // Empty folders become S3 marker keys ending in "/".
		}
		if keyBytes > 1024 {
			return nil, errors.New("The resulting object key is too long")
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.prune()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(c.grants)+len(files) > 8000 {
		return nil, errors.New("Too many pending local selections. Close unused upload drafts")
	}
	for i := range files {
		if files[i].Folder {
			continue
		}
		files[i].Ticket = id()
		c.grants[files[i].Ticket] = &uploadGrant{scope: scope, entry: files[i], created: time.Now()}
	}
	return files, nil
}

func (c *uploadChooser) release(ids []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, ticket := range ids {
		if g := c.grants[ticket]; g != nil && !g.busy {
			delete(c.grants, ticket)
		}
	}
}
func (c *uploadChooser) queue(ctx context.Context, a *App, scope uploadScope, key, ticket string) (string, error) {
	c.mu.Lock()
	c.prune()
	grant := c.grants[ticket]
	if grant == nil || grant.busy || grant.scope != scope || grant.scope.Prefix+grant.entry.Path != key {
		c.mu.Unlock()
		return "", errors.New("File selection is missing, expired or changed. Choose the file again")
	}
	grant.busy = true
	c.mu.Unlock()
	job, err := a.queueLocalSource(ctx, scope.ProfileID, scope.Bucket, key, grant.entry.localPath, grant.entry.snapshot, scope.ConnectionIdentity)
	c.mu.Lock()
	grant.busy = false
	if err == nil {
		delete(c.grants, ticket)
	}
	c.mu.Unlock()
	return job, err
}

// No file bytes cross the UI bridge. Empty leaf directories supply the markers
// which cannot be derived from regular file paths.
func collectLocalUploads(ctx context.Context, paths []string, folder bool) ([]uploadEntry, error) {
	return collectUploads(ctx, paths, &folder)
}

// Only Explorer drops can mix files and folders. In that case determine each
// top-level kind from the same checked handle used for the scan.
func collectUploads(ctx context.Context, paths []string, folder *bool) ([]uploadEntry, error) {
	if len(paths) > 1000 {
		return nil, errors.New("Select up to 1,000 entries per upload")
	}
	files := []uploadEntry{}
	var visit func(*os.Root, string, string, *bool) error
	visit = func(root *os.Root, path, rel string, wantFolder *bool) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(files) >= 1000 {
			return errors.New("Select up to 1,000 entries per upload")
		}
		name := filepath.Base(path)
		if !safeLocalName(name) || systemDirectory(filepath.Dir(path), name) || len(rel) > 1024 {
			return errors.New("Invalid local name or folder path too long")
		}
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		if localLink(info) || (wantFolder != nil && info.IsDir() != *wantFolder) || (!info.IsDir() && !info.Mode().IsRegular()) {
			return fmt.Errorf("Select regular files and folders without links: %s", rel)
		}
		if info.IsDir() {
			child, err := root.OpenRoot(name)
			if err != nil {
				return err
			}
			defer child.Close()
			actual, e := child.Stat(".")
			if e != nil || !sameEntry(info, actual) {
				return errors.New("Folder changed during selection")
			}
			entries, err := fs.ReadDir(child.FS(), ".")
			if err != nil {
				return err
			}
			if len(entries) == 0 {
				files = append(files, uploadEntry{Name: name, Path: rel, Folder: true})
			}
			for _, item := range entries {
				if !safeLocalName(item.Name()) {
					return errors.New("Unsupported local filename")
				}
				directory := item.IsDir()
				if err := visit(child, filepath.Join(path, item.Name()), rel+"/"+item.Name(), &directory); err != nil {
					return err
				}
			}
			return nil
		}
		if info.Size() > 5<<30 {
			return fmt.Errorf("%s exceeds the 5 GiB file limit", rel)
		}
		// Stat an open handle to record file identity even on Windows, where the
		// directory metadata alone may not contain a stable file index.
		file, err := root.Open(name)
		if err != nil {
			return err
		}
		actual, e := file.Stat()
		file.Close()
		if e != nil || !sameEntry(info, actual) {
			return errors.New("File changed during selection")
		}
		files = append(files, uploadEntry{Name: name, Size: actual.Size(), Path: rel, localPath: path, snapshot: actual})
		return nil
	}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) == path {
			return nil, errors.New("Select a local file or folder")
		}
		root, err := checkedDirectory(filepath.Dir(path))
		if err != nil {
			return nil, err
		}
		err = visit(root, path, filepath.Base(path), folder)
		root.Close()
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}
