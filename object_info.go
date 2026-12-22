package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type objectPanel struct {
	Rows   [][]string
	Text   string
	Image  string
	Notice string
}

func (a *App) objectInfo(ctx context.Context, profile, bucket, key, etag, identity, kind string) (objectPanel, error) {
	out := objectPanel{Rows: [][]string{}}
	if bucket == "" || identity == "" || key == "" || strings.HasSuffix(key, "/") {
		return out, errors.New("Select one file")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, _, err := a.clientSnapshot(ctx, profile, identity)
	if err != nil {
		return out, err
	}
	b, k := aws.String(bucket), aws.String(key)
	var match *string
	if etag != "" {
		match = aws.String(etag)
	}
	add := func(values ...string) { out.Rows = append(out.Rows, values) }
	when := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	switch kind {
	case "permissions":
		res, e := c.GetObjectAcl(ctx, &s3.GetObjectAclInput{Bucket: b, Key: k})
		if e != nil {
			return out, e
		}
		for _, g := range res.Grants {
			if g.Grantee == nil {
				continue
			}
			name := aws.ToString(g.Grantee.DisplayName)
			if name == "" {
				name = aws.ToString(g.Grantee.URI)
			}
			if name == "" {
				name = aws.ToString(g.Grantee.ID)
			}
			if name == "" {
				name = aws.ToString(g.Grantee.EmailAddress)
			}
			add(name, string(g.Grantee.Type), string(g.Permission))
		}
		out.Notice = "Object grants only. Other access rules may apply."
	case "headers":
		res, e := c.HeadObject(ctx, &s3.HeadObjectInput{Bucket: b, Key: k, IfMatch: match})
		if e != nil {
			return out, e
		}
		header := func(title string, p *string) {
			if p != nil {
				add(title, *p)
			}
		}
		header("Content-Type", res.ContentType)
		if res.ContentLength != nil {
			add("Content-Length", strconv.FormatInt(*res.ContentLength, 10))
		}
		header("ETag", res.ETag)
		if res.LastModified != nil {
			add("Last-Modified", res.LastModified.UTC().Format(http.TimeFormat))
		}
		header("Cache-Control", res.CacheControl)
		header("Content-Disposition", res.ContentDisposition)
		header("Content-Encoding", res.ContentEncoding)
		header("Content-Language", res.ContentLanguage)
		header("x-amz-version-id", res.VersionId)
		if res.StorageClass != "" {
			add("x-amz-storage-class", string(res.StorageClass))
		}
		if res.ServerSideEncryption != "" {
			add("x-amz-server-side-encryption", string(res.ServerSideEncryption))
		}
		names := make([]string, 0, len(res.Metadata))
		for name := range res.Metadata {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			add("x-amz-meta-"+name, res.Metadata[name])
		}
	case "tags":
		res, e := c.GetObjectTagging(ctx, &s3.GetObjectTaggingInput{Bucket: b, Key: k})
		if e != nil {
			return out, e
		}
		for _, tag := range res.TagSet {
			add(aws.ToString(tag.Key), aws.ToString(tag.Value))
		}
	case "versions":
		res, e := c.ListObjectVersions(ctx, &s3.ListObjectVersionsInput{Bucket: b, Prefix: k, MaxKeys: aws.Int32(100)})
		if e != nil {
			return out, e
		}
		version := func(id *string, latest *bool, modified *time.Time, size string) {
			state := "Previous"
			if aws.ToBool(latest) {
				state = "Current"
			}
			add(aws.ToString(id), state, when(modified), size)
		}
		for _, v := range res.Versions {
			if aws.ToString(v.Key) == key {
				version(v.VersionId, v.IsLatest, v.LastModified, strconv.FormatInt(aws.ToInt64(v.Size), 10))
			}
		}
		for _, d := range res.DeleteMarkers {
			if aws.ToString(d.Key) == key {
				version(d.VersionId, d.IsLatest, d.LastModified, "Delete marker")
			}
		}
		sort.SliceStable(out.Rows, func(i, j int) bool { return out.Rows[i][2] > out.Rows[j][2] })
		if aws.ToBool(res.IsTruncated) && len(out.Rows) == 100 {
			out.Notice = "Showing the first 100 versions."
		}
	case "preview":
		const limit = 64 << 10
		const imageLimit = 2 << 20
		res, e := c.GetObject(ctx, &s3.GetObjectInput{Bucket: b, Key: k, IfMatch: match, Range: aws.String(fmt.Sprintf("bytes=0-%d", imageLimit))})
		if e != nil {
			return out, e
		}
		defer res.Body.Close()
		// Most previews are text. Avoid reading the full image allowance
		// unless the format signature indicates a supported raster image.
		reader := bufio.NewReader(res.Body)
		signature, e := reader.Peek(512)
		if e != nil && !errors.Is(e, io.EOF) {
			return out, e
		}
		mime := http.DetectContentType(signature)
		maxRead := limit
		switch mime {
		case "image/png", "image/jpeg", "image/gif", "image/webp":
			maxRead = imageLimit
		}
		data, e := io.ReadAll(io.LimitReader(reader, int64(maxRead+1)))
		if e != nil {
			return out, e
		}
		if maxRead == imageLimit {
			if len(data) > imageLimit {
				out.Notice = "Image exceeds the 2 MiB preview limit. Use Open or Download."
				break
			}
			out.Image = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
		} else {
			if len(data) > limit {
				end := limit
				for end > limit-4 && !utf8.RuneStart(data[end]) {
					end--
				}
				data = data[:end]
				out.Notice = "Showing the first 64 KiB."
			}
			if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
				out.Notice = "No text or image preview available for this file."
				break
			}
			out.Text = string(data)
			if len(data) == 0 {
				out.Notice = "This file is empty."
			}
		}
	default:
		return out, errors.New("Unknown object tab")
	}
	return out, nil
}
