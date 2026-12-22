package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// Use conditional writes even for parent markers. A pre-existing marker can
// have its own metadata and must never be replaced by a folder upload.
func (a *App) ensureUploadFolder(ctx context.Context, profile, bucket, key, identity string) error {
	if err := requestBatch(ctx).check("upload", profile, bucket, identity); err != nil {
		return err
	}
	if bucket == "" || identity == "" || len(key) > 1024 || len(key) < 2 || !strings.HasSuffix(key, "/") {
		return errors.New("Choose a folder on the current connection")
	}
	release, err := a.beginStorageMutation(profile, bucket, key)
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, _, err := a.clientSnapshot(ctx, profile, identity)
	if err != nil {
		return err
	}
	_, err = c.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String(key), Body: strings.NewReader(""), ContentLength: aws.Int64(0), IfNoneMatch: aws.String("*")})
	var response *smithyhttp.ResponseError
	if err == nil || errors.As(err, &response) && response.HTTPStatusCode() == 412 {
		a.noteFolder(ctx)
		return nil
	}
	return err
}

// List the whole selected subtree without a delimiter. Each page is tied to
// the account identity which produced the selection, including the first.
func (a *App) downloadList(ctx context.Context, profile, bucket, prefix, token, identity string, wholeBucket bool) (Page, error) {
	if bucket == "" || identity == "" || wholeBucket != (prefix == "") || (prefix != "" && !strings.HasSuffix(prefix, "/")) {
		return Page{}, errors.New("Choose a folder on the current connection")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, identity, err := a.clientSnapshot(ctx, profile, identity)
	if err != nil {
		return Page{}, err
	}
	req := &s3.ListObjectsV2Input{Bucket: &bucket, Prefix: &prefix, MaxKeys: aws.Int32(500)}
	if token != "" {
		req.ContinuationToken = &token
	}
	res, err := c.ListObjectsV2(ctx, req)
	if err != nil {
		return Page{}, err
	}
	page := Page{ConnectionIdentity: identity, Objects: []Object{}, Next: aws.ToString(res.NextContinuationToken)}
	if aws.ToBool(res.IsTruncated) && (page.Next == "" || page.Next == token) {
		return Page{}, errors.New("Incomplete folder listing")
	}
	// Keep the selected folder itself, but strip its remote ancestors.
	parent := prefix[:strings.LastIndex(strings.TrimSuffix(prefix, "/"), "/")+1]
	for _, item := range res.Contents {
		key := aws.ToString(item.Key)
		dir := strings.HasSuffix(key, "/")
		if !strings.HasPrefix(key, prefix) || (dir && aws.ToInt64(item.Size) != 0) {
			return Page{}, fmt.Errorf("Cannot safely download folder entry %q", key)
		}
		if _, err := treePath(strings.TrimPrefix(key, parent)); err != nil {
			return Page{}, err
		}
		page.Objects = append(page.Objects, Object{Key: key, Folder: dir, Size: aws.ToInt64(item.Size)})
	}
	return page, nil
}

// S3 keys are opaque. Never clean or silently alter user-visible names when
// projecting a prefix onto the local filesystem.
func treePath(rel string) (string, error) {
	name := strings.TrimSuffix(rel, "/")
	for _, part := range strings.Split(name, "/") {
		if !safeLocalName(part) || strings.ContainsAny(part, "*?\"<>|") || strings.HasSuffix(part, " ") || strings.HasSuffix(part, ".") {
			return "", fmt.Errorf("Cannot safely save %q as a local path", rel)
		}
	}
	return filepath.FromSlash(name), nil
}

var errDirectoryConflict = errors.New("Cannot use this entry as a download directory")

func treeDirectories(root *os.Root, dir string, create bool) error {
	if dir == "." {
		return nil
	}
	current := "."
	for _, part := range strings.Split(dir, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		if create {
			if err := root.Mkdir(current, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
		}
		info, err := root.Lstat(current)
		if err != nil {
			return err
		}
		if !info.IsDir() || localLink(info) {
			return fmt.Errorf("%w: %q", errDirectoryConflict, current)
		}
	}
	return nil
}

func (a *App) queueTreeEntry(ctx context.Context, profile, bucket, key, directory, rel string, overwrite bool, identity string) (SaveResult, error) {
	if err := requestBatch(ctx).check("download", profile, bucket, identity); err != nil {
		return SaveResult{}, err
	}
	if identity == "" || bucket == "" || !filepath.IsAbs(directory) || (key != rel && !strings.HasSuffix(key, "/"+rel)) {
		return SaveResult{}, errors.New("Invalid download destination or connection")
	}
	name, err := treePath(rel)
	if err != nil {
		return SaveResult{}, err
	}
	if _, _, err = a.clientSnapshot(ctx, profile, identity); err != nil {
		return SaveResult{}, err
	}
	root, err := checkedDownloadDirectory(directory)
	if err != nil {
		return SaveResult{}, err
	}
	defer root.Close()
	directory = filepath.Clean(directory)
	dest := filepath.Join(directory, name)
	if strings.HasSuffix(rel, "/") {
		if err := treeDirectories(root, name, true); err != nil {
			return SaveResult{}, err
		}
		a.noteFolder(ctx)
		return SaveResult{Path: dest}, nil
	}
	if err = treeDirectories(root, filepath.Dir(name), true); err != nil {
		return SaveResult{}, err
	}
	if info, e := root.Lstat(name); e == nil {
		if !info.Mode().IsRegular() || localLink(info) {
			return SaveResult{}, fmt.Errorf("A folder or link already occupies %q", name)
		}
		if !overwrite {
			return SaveResult{Path: dest, NeedsOverwrite: true}, nil
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return SaveResult{}, e
	}
	id, err := a.queueBatchDownload(requestBatch(ctx), profile, bucket, key, downloadTarget{Path: dest, Root: directory, Overwrite: overwrite, ConnectionIdentity: identity})
	return SaveResult{ID: id, Path: dest}, err
}

func (d downloadTarget) stagingDirectory() string {
	if d.Root != "" {
		return d.Root
	}
	return filepath.Dir(d.Path)
}

// macOS exposes temporary folders via fixed system aliases. Do not resolve
// arbitrary user-supplied links or junctions, including on restart.
func checkedDownloadDirectory(dir string) (*os.Root, error) {
	if runtime.GOOS == "darwin" {
		for _, alias := range []string{"/var", "/tmp"} {
			if dir == alias || strings.HasPrefix(dir, alias+"/") {
				if dest, err := os.Readlink(alias); err == nil && (dest == "private"+alias || dest == "/private"+alias) {
					dir = "/private" + dir
				}
			}
		}
	}
	return checkedDirectory(dir)
}

// Keep the open directory handle for the entire attempt. Use relative names
// for staging, verification and publication, even if the pathname is moved.
func (t Transfer) downloadRoot() (*os.Root, string, error) {
	if t.destination == nil {
		root, err := os.OpenRoot(filepath.Dir(t.Path))
		return root, filepath.Base(t.Path), err
	}
	dir := t.destination.stagingDirectory()
	name, err := filepath.Rel(dir, t.destination.Path)
	if err != nil || !filepath.IsLocal(name) || name == "." {
		return nil, "", errors.New("Invalid download path")
	}
	root, err := checkedDownloadDirectory(dir)
	if err == nil && t.destination.Review != nil {
		if err = t.destination.Review.checkRoot(root); err != nil {
			root.Close()
			return nil, "", err
		}
	}
	return root, name, err
}

func (t Transfer) publishDownload(root *os.Root, temp, name string) error {
	if t.destination != nil && t.destination.Review != nil {
		// Reopen the user-visible location as well as checking the held root.
		// Moving the directory must not publish into an unexpected location.
		current, err := checkedDownloadDirectory(t.destination.stagingDirectory())
		if err != nil {
			return err
		}
		defer current.Close()
		if err := t.destination.Review.check(current, name); err != nil {
			return err
		}
	}
	if err := treeDirectories(root, filepath.Dir(name), false); err != nil {
		return err
	}
	t.identifyDestination(root, temp, name)
	if t.destination == nil || t.destination.Overwrite {
		return root.Rename(temp, name)
	}
	return root.Link(temp, name)
}
