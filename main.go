package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

//go:embed frontend/*
var assets embed.FS

func main() {
	noAutoTuning := flag.Bool("no-auto-tuning", false, "Disable automatic transfer tuning for this launch and use fixed settings")
	noBrowser := flag.Bool("no-browser", false, "Run the browser server and print its session URL without opening the default browser")
	showVersion := flag.Bool("version", false, "Print build information and exit")
	port := flag.Int("port", 0, "Local browser-server port (0 chooses an available port)")
	dbPath := flag.String("db", "", "SQLite path (default: ~/.harbor/profiles.db)")
	flag.Parse()
	if *showVersion {
		fmt.Println(versionText())
		return
	}
	if desktopEnabled && !*noBrowser {
		if err := runDesktop(*dbPath, *noAutoTuning); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	store, err := acquireStoreLock(*dbPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer store.Close()
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	app := NewApp()
	app.configFile = store.path
	if err = app.startup(context.Background()); err != nil {
		listener.Close()
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	app.applyTransferTuningOverride(*noAutoTuning)
	tokenBytes := make([]byte, 32)
	if _, err = rand.Read(tokenBytes); err != nil {
		panic(err)
	}
	token := hex.EncodeToString(tokenBytes)
	host := listener.Addr().String()
	server := &http.Server{Handler: webHandler(app, host, token), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	fmt.Printf("Harbor S3 Browser\nOpen http://%s/#%s\nKeep this session URL private. Press Ctrl+C to stop.\n", host, token)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	if !*noBrowser {
		browserCtx, cancelBrowser := context.WithCancel(context.Background())
		defer cancelBrowser()
		go func() {
			if err := openBrowser(browserCtx, "http://"+host+"/#"+token); err != nil && browserCtx.Err() == nil {
				fmt.Fprintln(os.Stderr, "Could not open the default browser. Open the session URL printed above manually.")
			}
		}()
	}
	if err = serveUntilStopped(app, server, listener, stop); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

}

// Keep shutdown on the main goroutine: Serve returning must not exit the
// process before transfers and active requests have finished unwinding.
func serveUntilStopped(app *App, server *http.Server, listener net.Listener, stop <-chan os.Signal) error {
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	var serveErr error
	select {
	case <-stop:
	case serveErr = <-served:
	}
	app.beginShutdown()
	requestCtx, cancelRequests := context.WithTimeout(context.Background(), 5*time.Second)
	if err := server.Shutdown(requestCtx); err != nil {
		_ = server.Close()
	}
	cancelRequests()
	transferCtx, cancelTransfers := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancelTransfers()
	shutdownErr := app.shutdown(transferCtx)
	if serveErr == http.ErrServerClosed {
		serveErr = nil
	}
	return errors.Join(serveErr, shutdownErr)
}

func webHandler(a *App, host, token string) http.Handler {
	return workspaceHandler(a, host, token, nil)
}

func workspaceHandler(a *App, host, token string, picker *desktopDialogs) http.Handler {
	var chooser uploadChooser
	files, _ := fs.Sub(assets, "frontend")
	static := http.FileServer(http.FS(files))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		if r.Host != host {
			http.Error(w, "Invalid host", 403)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			static.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "Session required", 401)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		if r.Method != "POST" {
			http.Error(w, "POST required", 405)
			return
		}
		operationCtx, done, operationErr := a.beginOperation(r.Context())
		if operationErr != nil {
			http.Error(w, operationErr.Error(), http.StatusServiceUnavailable)
			return
		}
		defer done()
		r = r.WithContext(operationCtx)
		body := r.Body
		stopBodyClose := context.AfterFunc(operationCtx, func() { _ = body.Close() })
		defer stopBodyClose()
		if picker != nil {
			if token := r.Header.Get("X-Harbor-Batch"); token != "" {
				switch r.URL.Path {
				case "/api/upload", "/api/upload-local", "/api/upload-folder", "/api/download", "/api/desktop-save-item":
					item, finish, err := a.batchItem(r, token)
					if err != nil {
						http.Error(w, err.Error(), http.StatusBadRequest)
						return
					}
					reply := &batchReply{ResponseWriter: w}
					defer func() { finish(reply.failed) }()
					w = reply
					r = item
				default:
					http.Error(w, "Invalid transfer batch command", http.StatusBadRequest)
					return
				}
			}
		}
		if r.URL.Path == "/api/upload" {
			r.Body = http.MaxBytesReader(w, r.Body, 5<<30)
			profile, bucket, key := r.URL.Query().Get("profile"), r.URL.Query().Get("bucket"), r.URL.Query().Get("key")
			if bucket == "" || key == "" {
				http.Error(w, "Bucket and key required", 400)
				return
			}
			expected := r.URL.Query().Get("identity")
			if err := requestBatch(r.Context()).check("upload", profile, bucket, expected); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if expected == "" {
				http.Error(w, "Connection identity required; refresh and review the destination", 400)
				return
			}
			_, identity, err := a.clientSnapshot(r.Context(), profile, expected)
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			release, prepErr := a.acquireTransferPreparation(r.Context())
			if prepErr != nil {
				http.Error(w, "Upload cancelled", 400)
				return
			}
			defer release()
			stageStarted := time.Now()
			dir, err := a.transferCacheDir()
			if err != nil {
				http.Error(w, "Cache unavailable", 500)
				return
			}
			if err = os.MkdirAll(dir, 0700); err != nil {
				http.Error(w, "Cache unavailable", 500)
				return
			}
			f, err := os.CreateTemp(dir, "upload-*")
			if err != nil {
				http.Error(w, "Cache unavailable", 500)
				return
			}
			path := f.Name()
			_, err = io.Copy(f, r.Body)
			if err == nil {
				err = f.Sync()
			}
			closeErr := f.Close()
			if err != nil || closeErr != nil {
				os.Remove(path)
				http.Error(w, "Upload staging failed", 400)
				return
			}
			a.recordTransferPhase("staging", stageStarted)
			id, queueErr := a.queueBatchTransfer(requestBatch(r.Context()), "upload", profile, bucket, key, path, identity)
			if queueErr != nil {
				os.Remove(path)
				http.Error(w, queueErr.Error(), http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(id)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if picker != nil {
			switch r.URL.Path {
			case "/api/desktop-reveal":
				picker.serveReveal(w, r, a)
				return
			case "/api/desktop-notifications":
				if picker.notifications == nil {
					http.Error(w, "Windows notifications unavailable", http.StatusServiceUnavailable)
					return
				}
				picker.notifications.serve(w, r)
				return
			case "/api/desktop-batch":
				a.serveBatch(w, r)
				return
			case "/api/desktop-ca-pick":
				picker.serveCertificate(w, r)
				return
			case "/api/desktop-upload-pick", "/api/desktop-upload-drop":
				picker.serveUpload(w, r, a, &chooser)
				return
			case "/api/desktop-save-pick", "/api/desktop-save-item", "/api/desktop-save-release":
				picker.serveSave(w, r, a)
				return
			}
		}
		var in struct {
			Profile            Profile
			Secret             Secret
			ProfileID          string
			ConnectionIdentity string
			Bucket             string
			Prefix             string
			Token              string
			ID                 string
			IDs                []string
			Key                string
			ETag               string
			Path               string
			Relative           string
			WholeBucket        bool
			LocationID         string
			Names              []string
			Folder             bool
			Current            bool
			Ticket             string
			Tickets            []string
			DropID             string
			Name               string
			Confirmation       string
			Mode               string
			Kind               string
			PlanID             string
			Overwrite          bool
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		var value interface{}
		var err error
		switch r.URL.Path {
		case "/api/delete-file", "/api/preview-delete", "/api/upload-local", "/api/download", "/api/download-list", "/api/upload-folder", "/api/upload-locations", "/api/upload-selection", "/api/create-folder", "/api/open", "/api/object-info":
			if in.ConnectionIdentity == "" {
				http.Error(w, "Connection identity required; refresh and review the destination", 400)
				return
			}
		}
		scope := uploadScope{ProfileID: in.ProfileID, Bucket: in.Bucket, Prefix: in.Prefix, ConnectionIdentity: in.ConnectionIdentity}
		if r.URL.Path == "/api/upload-locations" || r.URL.Path == "/api/upload-selection" {
			a.profileMu.RLock()
			_, err = a.connectionLocked(scope.ProfileID, scope.ConnectionIdentity)
			a.profileMu.RUnlock()
			if err != nil || scope.Bucket == "" {
				http.Error(w, "Refresh and review the upload destination", 400)
				return
			}
		}
		switch r.URL.Path {
		case "/api/profiles":
			value = a.Profiles()
		case "/api/save":
			value, err = a.SaveProfile(in.Profile, in.Secret)
		case "/api/preview-delete":
			value, err = a.PreviewDelete(r.Context(), in.ProfileID, in.Bucket, in.Prefix, in.Kind, in.ConnectionIdentity)
		case "/api/execute-delete":
			value, err = a.ExecuteDelete(r.Context(), in.PlanID, in.Confirmation)
		case "/api/delete-bucket":
			if in.Bucket == "" || in.Confirmation != in.Bucket {
				err = fmt.Errorf("Type the exact bucket name to confirm deletion")
			} else {
				err = a.DeleteBucket(in.ProfileID, in.Bucket)
			}
			value = "Bucket deleted"
		case "/api/delete-profile":
			err = a.DeleteProfile(in.ProfileID)
			value = "Connection deleted"
		case "/api/test":
			value, err = a.TestConnection(in.ProfileID)
		case "/api/buckets":
			value, err = a.Buckets(in.ProfileID)
		case "/api/delete-file":
			value, err = a.DeleteFile(in.ProfileID, in.Bucket, in.Key, in.ETag, in.ConnectionIdentity)
		case "/api/create-bucket":
			value, err = a.CreateBucket(in.ProfileID, in.Bucket)
		case "/api/create-folder":
			value, err = a.CreateFolder(in.ProfileID, in.Bucket, in.Prefix, in.Key, in.ConnectionIdentity)
		case "/api/browse":
			value, err = a.Browse(in.ProfileID, in.Bucket, in.Prefix, in.Token, in.ConnectionIdentity)
		case "/api/open":
			if in.Path != "" || in.Name != "" || in.Relative != "" {
				err = errors.New("Open accepts only a selected storage object")
				break
			}
			value, err = a.openObjectCopy(r.Context(), in.ProfileID, in.Bucket, in.Key, in.ETag, in.ConnectionIdentity)
		case "/api/object-info":
			value, err = a.objectInfo(r.Context(), in.ProfileID, in.Bucket, in.Key, in.ETag, in.ConnectionIdentity, in.Kind)
		case "/api/upload-locations":
			value, err = chooser.list(r.Context(), in.Path, scope)
		case "/api/upload-selection":
			value, err = chooser.choose(r.Context(), scope, in.LocationID, in.Names, in.Folder, in.Current)
		case "/api/upload-release":
			if picker != nil && in.DropID != "" {
				picker.drops.release(in.DropID)
			}
			chooser.release(in.Tickets)
		case "/api/upload-local":
			if err = requestBatch(r.Context()).check("upload", scope.ProfileID, scope.Bucket, scope.ConnectionIdentity); err != nil {
				break
			}
			if in.Path != "" {
				err = fmt.Errorf("Choose local files in the upload dialog")
				break
			}
			value, err = chooser.queue(r.Context(), a, scope, in.Key, in.Ticket)
		case "/api/upload-folder":
			err = a.ensureUploadFolder(r.Context(), in.ProfileID, in.Bucket, in.Key, in.ConnectionIdentity)
		case "/api/download-list":
			value, err = a.downloadList(r.Context(), in.ProfileID, in.Bucket, in.Prefix, in.Token, in.ConnectionIdentity, in.WholeBucket)
		case "/api/save-locations":
			value, err = saveLocations(in.Path)
		case "/api/save-download":
			value, err = a.SaveDownload(r.Context(), in.ID, in.Path, in.Name, in.Overwrite)
		case "/api/download":
			if in.Relative != "" {
				value, err = a.queueTreeEntry(r.Context(), in.ProfileID, in.Bucket, in.Key, in.Path, in.Relative, in.Overwrite, in.ConnectionIdentity)
			} else {
				value, err = a.queueDownloadTo(requestBatch(r.Context()), in.ProfileID, in.Bucket, in.Key, in.Path, in.Name, in.Overwrite, in.ConnectionIdentity)
			}
		case "/api/transfer-tuning":
			value = a.TransferTuningStatus()
		case "/api/set-transfer-tuning":
			err = a.SetTransferTuningMode(in.Mode)
			if err == nil {
				value = a.TransferTuningStatus()
			}
		case "/api/transfers":
			list := a.Transfers()
			if picker != nil && picker.reveal != nil {
				for i := range list {
					list[i].CanReveal = list[i].canReveal()
				}
			}
			value = list
		case "/api/cancel":
			err = a.CancelTransfer(in.ID)
		case "/api/retry":
			err = a.RetryTransfer(in.ID)
		case "/api/transfer-control":
			value, err = a.controlTransfers(in.Mode, in.IDs)
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			var cleanup *credentialCleanupError
			if errors.As(err, &cleanup) {
				// The settings change committed; report pending cleanup without
				// inviting the browser to repeat a successful mutation.
				_ = json.NewEncoder(w).Encode(map[string]interface{}{"Value": value, "Warning": cleanup.Error()})
				return
			}
			w.WriteHeader(400)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(value)
	})
}
