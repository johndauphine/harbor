//go:build windows && desktop

package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/zalando/go-keyring"
)

// Run from scripts/windows-acceptance.ps1. Only the unmodified, extracted
// executable handles the picks, drop, review, upload and download.
func TestPackagedWindowsRoundTrip(t *testing.T) {
	exe := os.Getenv("HARBOR_ACCEPTANCE_EXE")
	if exe == "" {
		t.Skip("requires a desktop ZIP and interactive Windows session")
	}
	if !t.Run("browser-server", func(t *testing.T) { checkPackagedBrowser(t, exe) }) {
		return
	}
	driverMode := os.Getenv("HARBOR_ACCEPTANCE_DRIVER")
	groups := []string{"Picked", "Dropped"}
	verified := "ZIP_VERIFIED"
	if driverMode == "pickers" {
		groups = groups[:1]
		verified = "PICKERS_ONLY_VERIFIED"
	}
	f := newMinIOResilience(t)
	work := filepath.Join(f.root, "roundtrip")
	dest := filepath.Join(work, "Save")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(dest, 0700))
	sizes := map[string]int64{}
	hashes := map[string][32]byte{}
	for _, group := range groups {
		for _, dir := range []string{group + "/", group + "/Nested/", group + "/Empty/"} {
			must(os.MkdirAll(filepath.Join(work, group, dir), 0700))
			sizes[dir] = 0
		}
		files := map[string]int64{
			group + " 96.bin":                         96 << 20,
			group + "/Nested/large.bin":               731 << 20,
			group + "/Nested/Résumé, 東京 (1) & #2.txt": 1024,
		}
		if group == "Picked" {
			files["Second.txt"] = 513
		}
		for key, size := range files {
			path := filepath.Join(work, group, key)
			file, err := os.Create(path)
			must(err)
			must(file.Truncate(size))
			for offset := int64(0); offset < size; offset += 1 << 20 {
				_, err = file.WriteAt([]byte(fmt.Sprintf("%s-%d", key, offset)), offset)
				must(err)
			}
			must(file.Close())
			sizes[key] = size
			hashes[key] = hashGiBFile(t, path)
		}
	}

	// Use the real packaged credential provider with a new random reference
	// for this loopback server. Never load a user's Harbor database.
	app := NewApp()
	app.configFile = filepath.Join(f.root, "desktop.db")
	must(app.startup(context.Background()))
	func() {
		defer func() { must(app.shutdown(context.Background())) }()
		// SaveProfile can fail after writing the vault entry. Track the exact
		// generated ID at staging, even if rollback later removes it too.
		set := app.secretSet
		app.secretSet = func(ref, value string) error {
			t.Cleanup(func() {
				if err := app.secretDelete(ref); err != nil && !errors.Is(err, keyring.ErrNotFound) {
					t.Errorf("remove temporary test credential: %v", err)
				}
			})
			return set(ref, value)
		}
		_, err := app.SaveProfile(Profile{Name: "Harbor ZIP fixture", Region: "us-east-1", Endpoint: f.proxy.URL, CAFile: f.ca, PathStyle: true},
			Secret{AccessKey: "harbor-resilience", SecretKey: "synthetic-resilience-secret"})
		must(err)
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--db", app.configFile)
	cmd.Env = append(os.Environ(), "WEBVIEW2_USER_DATA_FOLDER="+filepath.Join(f.root, "WebView"))
	if driverMode == "1" || driverMode == "pickers" {
		must(cmd.Start())
		driver := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-File", "scripts/windows-picker-driver.ps1", strconv.Itoa(cmd.Process.Pid), work, f.bucket)
		driver.Stdout, driver.Stderr = os.Stdout, os.Stderr
		if err := driver.Run(); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("desktop interaction failed: %v", err)
		}
		must(cmd.Wait())
	} else {
		t.Logf("Use only Harbor ZIP fixture. Sources and Save folder: %s", work)
		must(cmd.Run())
	}
	// Allow WebView2 to release its temporary profile after the window closes.
	defer func() { time.Sleep(time.Second) }()

	list, err := f.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(f.bucket)})
	must(err)
	if aws.ToBool(list.IsTruncated) || len(list.Contents) != len(sizes) {
		t.Fatalf("got %d objects, expected %d", len(list.Contents), len(sizes))
	}
	seen := map[string]bool{}
	for _, obj := range list.Contents {
		key := aws.ToString(obj.Key)
		size, ok := sizes[key]
		if !ok || seen[key] || size != aws.ToInt64(obj.Size) {
			t.Fatal("unexpected, duplicate or wrong-sized key")
		}
		seen[key] = true
	}
	// Match the whole tree so a duplicate, leftover partial or nonempty
	// "Empty" directory cannot hide behind correct hashes at expected paths.
	must(filepath.Walk(dest, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if localLink(info) || (!info.IsDir() && !info.Mode().IsRegular()) {
			return errors.New("link or irregular entry in saved tree")
		}
		if path == dest {
			return nil
		}
		rel, err := filepath.Rel(dest, path)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if info.IsDir() {
			key += "/"
		}
		if !seen[key] {
			return errors.New("unexpected local file or directory")
		}
		delete(seen, key)
		if !info.IsDir() && hashGiBFile(t, path) != hashes[key] {
			return errors.New("download hash mismatch")
		}
		return nil
	}))
	if len(seen) != 0 {
		t.Fatalf("missing %d entries in saved tree", len(seen))
	}
	db, err := sql.Open("sqlite", app.configFile)
	must(err)
	defer db.Close()
	rows, err := db.Query("SELECT metadata FROM transfers")
	must(err)
	defer rows.Close()
	jobs := map[string]bool{}
	for rows.Next() {
		var raw string
		must(rows.Scan(&raw))
		var tr Transfer
		must(json.Unmarshal([]byte(raw), &tr))
		k := tr.Direction + "/" + tr.Key
		if _, ok := hashes[tr.Key]; !ok || jobs[k] || tr.Bucket != f.bucket || tr.Status != "completed" || tr.Done != sizes[tr.Key] || tr.Total != tr.Done || tr.OpenCopy ||
			(tr.Direction != "upload" && tr.Direction != "download") {
			t.Fatal("unexpected, duplicate or incomplete transfer")
		}
		if tr.Direction == "download" && !sameTestDownload(tr.SavedPath, filepath.Join(dest, tr.Key)) {
			t.Fatal("history saved path mismatch")
		}
		jobs[k] = true
	}
	must(rows.Err())
	if len(jobs) != 2*len(hashes) {
		t.Fatalf("expected one upload and download per file, found %d jobs", len(jobs))
	}
	t.Logf("%s windows/%s files=%d markers=%d unique_completed_tasks=%d all_SHA256_match=true", verified, runtime.GOARCH, len(hashes), len(sizes)-len(hashes), len(jobs))
}

// Check the actual desktop executable's browser mode using a fresh database.
// Keep its per-process session URL in memory and off the console.
func checkPackagedBrowser(t *testing.T, exe string) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--no-browser", "--db", filepath.Join(t.TempDir(), "browser.db"))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()
	var base, token string
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		if address, found := strings.CutPrefix(lines.Text(), "Open "); found {
			u, err := url.Parse(address)
			if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || len(u.Fragment) != 64 {
				t.Fatal("invalid loopback session")
			}
			base, token = "http://"+u.Host, u.Fragment
			break
		}
	}
	if base == "" {
		t.Fatal("desktop --no-browser did not start")
	}
	client := &http.Client{Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	for _, probe := range []struct {
		route, origin string
		auth          bool
		want          int
	}{
		{"transfers", base, true, 200},
		{"desktop-reveal", base, false, 401},
		{"desktop-reveal", "https://other.invalid", true, 403},
		{"desktop-reveal", base, true, 404},
		{"desktop-upload-pick", base, true, 404},
		{"desktop-upload-drop", base, true, 404},
		{"desktop-save-pick", base, true, 404},
		{"desktop-ca-pick", base, true, 404},
		{"desktop-notifications", base, true, 404},
	} {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/"+probe.route, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", probe.origin)
		if probe.auth {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("request failed for %s", probe.route)
		}
		resp.Body.Close()
		if resp.StatusCode != probe.want {
			t.Errorf("%s: got %d, want %d", probe.route, resp.StatusCode, probe.want)
		}
	}
}
