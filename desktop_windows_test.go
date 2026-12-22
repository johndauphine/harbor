//go:build desktop && windows

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-ole/go-ole"
	"github.com/wailsapp/wails/v2"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

func TestReviewedTargetTemporarilyLocked(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "locked.txt")
	if err := os.WriteFile(target, []byte("retained"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := checkedDownloadDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	id, err := saveRootID(root)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := inspectSaveTarget(root, id, "locked.txt")
	if err != nil {
		t.Fatal(err)
	}
	path, err := windows.UTF16PtrFromString(target)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Windows Server runners can allow a second open by this process.
	// Compare the review result to the actual filesystem behavior.
	probe, openErr := root.Open("locked.txt")
	if probe != nil {
		probe.Close()
	}
	err = snapshot.check(root, "locked.txt")
	windows.CloseHandle(handle)
	if openErr == nil && err != nil {
		t.Fatalf("readable, unchanged target failed review: %v", err)
	}
	if openErr != nil && (!errors.Is(openErr, windows.ERROR_SHARING_VIOLATION) || !errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, errSaveChanged)) {
		t.Fatalf("transient lock must block publication without discarding progress: open %v, review %v", openErr, err)
	}
	// Exercise the sharing-violation path on both kinds of filesystem.
	failure := &os.PathError{Op: "open", Path: target, Err: windows.ERROR_SHARING_VIOLATION}
	if err := snapshot.compare(saveSnapshot{}, failure); !errors.Is(err, failure) || errors.Is(err, errSaveChanged) {
		t.Fatalf("inspection error misclassified as a destination change: %v", err)
	}
	if err := snapshot.check(root, "locked.txt"); err != nil {
		t.Fatalf("unchanged target not available after unlock: %v", err)
	}
}

func TestDesktopDropSource(t *testing.T) {
	if !dropSource("http://wails.localhost/") {
		t.Fatal("desktop origin rejected")
	}
	for _, raw := range []string{"http://wails.localhost:1234/", "https://wails.localhost/", "http://wails.localhost.example/", "http://wails.localhost@other.invalid/", "http://another@wails.localhost/", "http://wails.localhost/another-page", "file:///C:/sample"} {
		if dropSource(raw) {
			t.Errorf("unexpected origin accepted %s", raw)
		}
	}
	for _, path := range []string{"\\\\server\\share\\file", "\\\\?\\C:\\sample", "\\\\.\\pipe\\test"} {
		if _, err := collectUploads(t.Context(), []string{path}, nil); err == nil {
			t.Errorf("desktop accepted %q", path)
		}
	}
}

func TestPickerReusesSTA(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for range 2 {
		if err := initializePickerSTA(); err != nil {
			t.Fatal(err)
		}
		defer windows.CoUninitialize()
	}
}

// This opt-in test opens a real WebView2 window and exercises the embedded
// frontend and private API together, without accessing real profiles or S3.
func TestDesktopWindowSmoke(t *testing.T) {
	if os.Getenv("HARBOR_DESKTOP_TEST") != "1" {
		t.Skip("set HARBOR_DESKTOP_TEST=1 to open the Windows desktop test window")
	}
	t.Logf("Desktop test executable: %s/%s", runtime.GOOS, runtime.GOARCH)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// Go tests run outside the main thread where Wails initialises COM.
	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err != nil {
		t.Fatal(err)
	}
	defer ole.CoUninitialize()
	payload := []byte("desktop-fixture-payload")
	large := os.Getenv("HARBOR_DESKTOP_LARGE_TEST") == "1"
	var uploaded atomic.Bool
	var largeUploaded atomic.Bool
	var stopRequests atomic.Int32
	var partsMu sync.Mutex
	type part struct {
		size int64
		hash []byte
	}
	parts := map[int]part{}
	var largeSource string
	storage := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method == "GET" && r.URL.Path == "/" {
			fmt.Fprint(w, "<ListAllMyBucketsResult><Buckets><Bucket><Name>bucket</Name></Bucket></Buckets></ListAllMyBucketsResult>")
			return
		}
		if r.Method == "GET" && (strings.HasSuffix(r.URL.Path, "/cancel-sample.txt") ||
			strings.HasSuffix(r.URL.Path, "/stop-sample.txt") && stopRequests.Add(1) == 1) {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.Write(payload[:1])
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(15 * time.Second):
				t.Error("task control did not interrupt the test download")
			}
			return
		}
		if r.Method == "GET" && q.Get("list-type") == "2" {
			if q.Get("delimiter") == "/" {
				fmt.Fprintf(w, "<ListBucketResult><CommonPrefixes><Prefix>Bundle/</Prefix></CommonPrefixes><Contents><Key>desktop.txt</Key><Size>%d</Size></Contents></ListBucketResult>", len(payload))
			} else if q.Get("prefix") == "Bundle/" {
				fmt.Fprintf(w, "<ListBucketResult><Contents><Key>Bundle/Empty/</Key><Size>0</Size></Contents><Contents><Key>Bundle/Week/note.txt</Key><Size>%d</Size></Contents></ListBucketResult>", len(payload))
			} else {
				http.Error(w, "unexpected listing", 400)
			}
			return
		}
		if r.Method == "POST" && q.Has("uploads") {
			fmt.Fprint(w, `<InitiateMultipartUploadResult><UploadId>fixture-upload</UploadId></InitiateMultipartUploadResult>`)
			return
		}
		if r.Method == "POST" && q.Get("uploadId") != "" {
			source, err := os.Open(largeSource)
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			defer source.Close()
			partsMu.Lock()
			defer partsMu.Unlock()
			var offset int64
			for i := 1; i <= len(parts); i++ {
				p := parts[i]
				hash := sha256.New()
				_, err := io.Copy(hash, io.NewSectionReader(source, offset, p.size))
				if err != nil || !bytes.Equal(hash.Sum(nil), p.hash) {
					http.Error(w, "part bytes differ", 500)
					return
				}
				offset += p.size
			}
			largeUploaded.Store(offset == 731<<20)
			fmt.Fprint(w, `<CompleteMultipartUploadResult><ETag>fixture-etag</ETag></CompleteMultipartUploadResult>`)
			return
		}
		if r.Method == "PUT" {
			var reader io.Reader = r.Body
			if strings.Contains(r.Header.Get("Content-Encoding"), "aws-chunked") {
				reader = httputil.NewChunkedReader(reader)
			}
			if large && strings.HasSuffix(r.URL.Path, "/desktop-0.txt") {
				hash := sha256.New()
				n, err := io.Copy(hash, reader)
				if err != nil {
					http.Error(w, err.Error(), 500)
					return
				}
				number, _ := strconv.Atoi(q.Get("partNumber"))
				partsMu.Lock()
				parts[number] = part{n, hash.Sum(nil)}
				partsMu.Unlock()
				w.Header().Set("ETag", fmt.Sprintf(`"part-%d"`, number))
				return
			}
			body, err := io.ReadAll(reader)
			if err == nil && bytes.Equal(body, payload) {
				uploaded.Store(true)
			}
			return
		}
		http.ServeContent(w, r, "desktop.txt", time.Time{}, bytes.NewReader(payload))
	}))
	defer storage.Close()
	dir := t.TempDir()
	folder := filepath.Join(dir, "Downloads")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 11; i++ {
		path := filepath.Join(folder, fmt.Sprintf("desktop-%d.txt", i))
		if err := os.WriteFile(path, payload, 0600); err != nil {
			t.Fatal(err)
		}
		if large && i == 0 {
			largeSource = path
			f, err := os.OpenFile(path, os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			err = f.Truncate(731 << 20)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: storage.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	app := journalFixture(t, filepath.Join(dir, "profiles.db"), &journalVault{values: map[string]string{}})
	t.Setenv("TEMP", dir)
	var opened atomic.Bool
	app.openLocalFile = func(file string) error {
		data, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(data, payload) || filepath.Base(file) != "desktop.txt" {
			return fmt.Errorf("incorrect file delivered to default application")
		}
		opened.Store(true)
		return nil
	}
	connection := Profile{Name: strings.Repeat("Desktop fixture ", 8) + "東京", Region: "us-east-1", Endpoint: storage.URL, PathStyle: true, CAFile: ca}
	credentials := Secret{AccessKey: "fixture", SecretKey: "fixture"}
	profile, err := app.SaveProfile(connection, credentials)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.SaveProfile(connection, credentials); err != nil {
		t.Fatal(err)
	}
	taskbarTest := os.Getenv("HARBOR_TASKBAR_TEST") == "1"
	notifyTest := os.Getenv("HARBOR_NOTIFICATION_TEST") == "1"
	probe := notificationProbe{sent: make(chan error, 4)}
	fixtureJSON, _ := json.Marshal(map[string]any{"ProfileID": profile.ID, "ConnectionIdentity": profile.Identity, "Path": dir, "Large": large, "Taskbar": taskbarTest, "Notify": notifyTest})
	// Exercise the fallback for files and the native result path for folders.
	// Neither route should display an unattended OS dialog in this smoke test.
	folderAttempt := 0
	caAttempts := 0
	var singleSaveAttempts int
	var revealAttempts atomic.Int32
	opts := desktopOptionsWithPickers(app, windowsPickers{upload: func(_ context.Context, directory bool) ([]string, error) {
		if !directory {
			return nil, fmt.Errorf("simulate unavailable Windows picker")
		}
		folderAttempt++
		switch folderAttempt {
		case 1:
			return []string{filepath.Join(dir, "missing")}, nil
		case 2:
			return nil, nil // Cancel
		}
		return []string{folder}, nil
	}, certificate: func(context.Context) (string, error) {
		caAttempts++
		switch caAttempts {
		case 1:
			return ca, nil
		case 2:
			return "", nil
		default:
			return "", errors.New("unavailable")
		}
	}, reveal: func(task Transfer) error {
		return revealSavedFile(task, func(path string) error {
			if !sameTestDownload(path, filepath.Join(dir, "Bundle", "Week", "note.txt")) {
				return errors.New("unexpected reveal path")
			}
			if revealAttempts.Add(1) == 1 {
				return errRevealChanged
			}
			return nil
		})
	}, save: func(_ context.Context, suggested string) (string, error) {
		if suggested != "" {
			singleSaveAttempts++
			if singleSaveAttempts == 2 {
				return "", nil
			}
			return filepath.Join(dir, "renamed.txt"), nil
		}
		return dir, nil
	}})
	webviewProfile := filepath.Join(dir, "harbor-webview")
	if opts.Title != "Harbor" {
		t.Fatal("missing desktop title")
	}
	opts.Windows.WebviewUserDataPath = webviewProfile
	// WebView2 can still be flushing the test profile after Wails returns.
	// Let its processes release their handles before t.TempDir cleans up.
	t.Cleanup(func() {
		deadline := time.Now().Add(5 * time.Second)
		for {
			err := os.RemoveAll(webviewProfile)
			if err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Errorf("remove temporary WebView2 profile: %v", err)
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	base := opts.AssetServer.Handler
	// Route fallback navigation to the fixture in the same chooser as the web build.
	t.Setenv("USERPROFILE", dir)
	result := make(chan string, 1)
	ready := make(chan struct{}, 1)
	closed := make(chan struct{})
	windowContext := make(chan context.Context, 1)
	opts.AssetServer.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if notifyTest && r.URL.Path == "/desktop-test-notifications" {
			step := r.URL.Query().Get("step")
			if err := probe.run(step); errors.Is(err, errTestQuiet) {
				t.Log("Windows requested quiet. Checking the in-app status instead of delivery.")
				w.WriteHeader(http.StatusAccepted)
				return
			} else if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			} else if step == "result" {
				t.Log("Shell_NotifyIconW accepted the synthetic batch summary.")
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if taskbarTest && r.URL.Path == "/desktop-test-progress" {
			ctx := <-windowContext
			defer func() { windowContext <- ctx }()
			err := checkTaskbar(ctx, r.URL.Query().Get("state"))
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Route the initial Save location to the test directory so the
		// fixture never enumerates personal Downloads or writes there.
		if r.URL.Path == "/api/save-locations" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"Path": dir, "Home": dir, "Folders": []string{}})
			return
		}

		if r.URL.Path == "/desktop-test-result" {
			var value string
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&value); err != nil {
				value = err.Error()
			}
			select {
			case result <- value:
				ready <- struct{}{}
			default:
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		base.ServeHTTP(w, r)
	})
	opts.OnStartup = func(ctx context.Context) {
		windowContext <- ctx
		go func() {
			timer := time.NewTimer(30 * time.Second)
			defer timer.Stop()
			select {
			case <-ready:
			case <-timer.C:
				select {
				case result <- "timed out waiting for frontend":
				default:
				}
			case <-closed:
				return
			}
			wailsruntime.Quit(ctx)
		}()
	}
	showWindow := opts.OnDomReady
	opts.OnDomReady = func(ctx context.Context) {
		showWindow(ctx)
		// Wails schedules WindowShow on the UI thread. Checking the saved
		// rectangle alone would also pass for a window that never appeared.
		h := harborWindow()
		deadline := time.Now().Add(5 * time.Second)
		for !windows.IsWindowVisible(windows.HWND(h)) && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		work, ok := windowWorkspace(h)
		position := readWindowPreference()
		r := position.Normal
		if !windows.IsWindowVisible(windows.HWND(h)) || !wailsruntime.WindowIsNormal(ctx) || !ok ||
			!position.valid() || r.Left < work.Left || r.Top < work.Top || r.Right > work.Right || r.Bottom > work.Bottom {
			result <- fmt.Sprintf("expected visible normal window %+v inside work area %+v", r, work)
			ready <- struct{}{}
			return
		}
		wailsruntime.WindowExecJS(ctx, `const fixture=`+string(fixtureJSON)+`; (async()=>{
 let result='ok';
 try {
  const profiles=await api('profiles');
  if(!Array.isArray(profiles)||profiles.length!==2)throw Error('Unexpected profiles');
  const initial=await api('transfers');
  if(!Array.isArray(initial)||initial.length)throw Error('Unexpected transfers');
  if(!document.getElementById('add')||getComputedStyle(document.body).fontFamily==='Times New Roman')throw Error('Frontend assets missing');
  document.getElementById('add').click();
  if(!document.getElementById('connection').open)throw Error('Connection dialog did not open');
  document.getElementById('connection').close();
  const wait=async(id)=>{
   for(let i=0;i<200;i++){
    const transfer=(await api('transfers')).find(t=>t.ID===id);
    if(transfer?.Status==='completed')return;
    if(transfer?.Status==='failed')throw Error(transfer.Error);
    await new Promise(resolve=>setTimeout(resolve,50));
   }
   throw Error('Transfer timed out');
  };
  const get=id=>document.getElementById(id);
  const taskbar=async state=>{
   if(!fixture.Taskbar)return;
   const response=await fetch('/desktop-test-progress?state='+state);
   if(!response.ok)throw Error(await response.text());
  };
  const until=async(test,problem)=>{
   for(let i=0;i<120;i++){
    if(await test())return;
    await new Promise(resolve=>setTimeout(resolve,40));
   }
   throw Error(problem+' '+get('message').textContent);
  };
  const accounts=get('accounts-menu'),switcher=accounts.querySelector('summary');
  const name=get('workspace-name'),info=get('workspace-description');
  if(document.querySelector('.app-header,#account-switch')||!switcher.contains(name)||
     switcher.getAttribute('aria-describedby')!==info.id||name.textContent)throw Error('Expected one desktop Accounts control');
  await until(()=>get('quick-accounts').children.length===2,'Missing quick connections');
  get('quick-accounts').lastElementChild.click();
  await until(()=>get('buckets').children.length,'Quick connection did not load');
  if(document.activeElement!==switcher||!name.textContent.startsWith('#'+profiles[1].ID.slice(0,6))||
     !info.textContent.includes(profiles[1].Endpoint)||!info.textContent.includes(profiles[1].Region))throw Error('Wrong initial account or focus');
  for(const theme of ['dark','light']){
   get('appearance').value=theme;get('appearance').dispatchEvent(new Event('change'));
   switcher.click();
   const buttons=accounts.querySelectorAll('.connection-select');
   if(document.documentElement.dataset.theme!==theme||!accounts.open||buttons[1].getAttribute('aria-pressed')!=='true'||
      getComputedStyle(buttons[1].querySelector('small')).color===getComputedStyle(buttons[0].querySelector('small')).color||
      buttons[0].title===buttons[1].title||!buttons[1].innerText.includes(profiles[1].Name)||
      !switcher.title.includes(profiles[1].Name)||!buttons[1].innerText.includes(info.textContent)||
      get('menubar').scrollWidth>get('menubar').clientWidth||buttons[1].scrollWidth>buttons[1].clientWidth)
    throw Error('Long duplicate account layout in '+theme);
   buttons[1].focus();
   buttons[1].dispatchEvent(new KeyboardEvent('keydown',{key:'Escape',bubbles:true}));
   if(accounts.open||document.activeElement!==switcher)throw Error('Accounts Escape lost focus');
  }
  switcher.click();
  get('profiles').querySelector('.connection-select').click();
  if(profile!==fixture.ProfileID||accounts.open||document.activeElement!==switcher||!name.textContent.startsWith('#'+profiles[0].ID.slice(0,6)))
   throw Error('Wrong duplicate selected');
  await until(()=>get('buckets').children.length,'Switched connection did not load');
  bucket='bucket';prefix='';
  updateWorkspace();
  // Check the actual pinned Windows adapter. A page-created File with
  // the name of a real fixture file cannot authorize reading that file.
  await browse();
  const target={ProfileID:profile,ConnectionIdentity:fixture.ConnectionIdentity,Bucket:bucket,Prefix:prefix};
  const {DropID}=await api('desktop-upload-drop',target);
  if(!DropID)throw Error('Windows drop adapter unavailable');
  const data=new DataTransfer();
  data.items.add(new File(['fake'],fixture.Path+'\\ca.pem'));
  get('file-list').dispatchEvent(new DragEvent('drop',{bubbles:true,cancelable:true,dataTransfer:data}));
  if(get('upload-dialog').open)throw Error('Synthetic drop opened an upload');
  try{window.chrome.webview.postMessageWithAdditionalObjects('harbor:drop:'+DropID,Array.from(data.files))}catch{}
  let rejected=false;
  try{await api('desktop-upload-drop',{...target,DropID})}catch(error){rejected=error.message.includes('could not verify')}
  if(!rejected)throw Error('Synthetic file accepted as a native selection');
  get('add').click();
  const picker=get('ca-browse'),field=get('connection-CAFile');
  if(picker.hidden||picker.type!=='button'||!picker.getAttribute('aria-label'))throw Error('Missing CA Browse button');
  picker.click();
  await until(()=>!picker.disabled,'CA picker did not return');
  if(field.value!==profiles[0].CAFile||document.activeElement!==field||!get('connection').open)throw Error('Missing CA or unexpected submit');
  field.value='manual.pem';field.dispatchEvent(new Event('input'));
  picker.click();
  await until(()=>!picker.disabled,'CA cancel did not return');
  if(field.value!=='manual.pem'||document.activeElement!==picker||get('ca-error').textContent)throw Error('CA cancel did not preserve path and focus');
  picker.click();
  await until(()=>!picker.disabled,'CA error did not return');
  if(field.value!=='manual.pem'||document.activeElement!==get('ca-error')||!get('ca-error').textContent.includes('manually'))throw Error('No manual CA fallback');
  get('close').click();
  const menu=get('action-menu');
  async function unavailableFilePicker(){
   document.getElementById('upload').click();
   if(menu.hidden||menu.children.length!==2)throw Error('Missing upload choices');
   menu.children[0].click();
   await until(()=>get('local-items').children.length===11,'File chooser did not list files');
   if(!get('local-help').textContent.includes('Windows picker unavailable'))throw Error('Missing picker fallback notice');
   get('local-items').children[1].children[0].click();
   get('local-items').children[3].children[0].click();
   get('local-add').click();
   await until(()=>get('upload-rows').children.length===2,'Files did not appear for review');
   if(get('local-dialog').open||(await api('transfers')).length)throw Error('Fallback selection submitted the draft');
  }
  async function invalidAndCancelledFolder(){
   get('upload-add-folder').click();
   await until(()=>document.activeElement===get('upload-error'),'Picker error did not receive focus');
   const errorBounds=get('upload-error').getBoundingClientRect();
   if(document.elementFromPoint(errorBounds.left+4,errorBounds.top+4)!==get('upload-error'))throw Error('Picker error is hidden');
   get('upload-add-folder').click();
   await until(()=>!uploadCollecting,'Cancelled picker remained busy');
   if(document.activeElement!==get('upload-add-folder')||get('upload-error').textContent||get('upload-rows').children.length!==2)throw Error('Picker cancellation lost focus or changed the draft');
   get('upload-cancel').click();
   if((await api('transfers')).length!==0)throw Error('Cancel queued uploads');
   if(get('local-dialog').open)throw Error('Cancel opened the fallback chooser');
  }
  async function nativeFolderResult(){
   get('upload').click();
   menu.children[1].click();
   await until(()=>get('upload-rows').children.length===11,'Desktop result did not populate the review');
   if(get('local-dialog').open||document.activeElement!==get('upload-review'))throw Error('Wrong focus after desktop selection');
   if((await api('transfers')).length!==0)throw Error('Folder selected without review');
   if(!document.getElementById('upload-form').checkValidity())throw Error('Upload form is invalid after folder selection');
   const uploadButton=document.getElementById('upload-confirm');
   const bounds=uploadButton.getBoundingClientRect();
   if(document.elementFromPoint(bounds.x+bounds.width/2,bounds.y+bounds.height/2)!==uploadButton)throw Error('Upload button is covered by another element');
   uploadButton.click();
  }
  await unavailableFilePicker();
  await invalidAndCancelledFolder();
  await nativeFolderResult();
  let uploads;
  for(let i=0;i<100;i++){
   uploads=(await api('transfers')).filter(t=>t.Direction==='upload');
   if(uploads.length===11)break;
   await new Promise(resolve=>setTimeout(resolve,50));
  }
  if(uploads.length!==11)throw Error('Upload button did not queue every file: '+document.getElementById('upload-error').textContent);
  for(const upload of uploads)await wait(upload.ID);
  const download=await api('download',{...fixture,Bucket:'bucket',Key:'desktop.txt',Name:'download.txt'});
  await wait(download.ID);
  await until(()=>!uploading&&!pollingTransfers&&listingState!=='loading','Upload refresh did not finish');
  await transfers();
  await browse();
  const folder=document.getElementById('objects').rows[0];
  if(folder?.cells[1].title!=='Bundle/')throw Error('Missing folder in desktop listing');
  folder.dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true,clientX:320,clientY:155}));
  const save=[...menu.querySelectorAll('button')].find(b=>b.textContent.startsWith('Download'));
  if(menu.hidden||!save||save.disabled)throw Error('Missing folder download action');
  save.click();
  await until(()=>document.getElementById('save-dialog').open&&!saveFolderPending,'Folder download did not open Save');
  if(document.getElementById('save-path').value!==fixture.Path||!document.getElementById('save-name-label').hidden)throw Error('Wrong folder destination');
  document.getElementById('save-confirm').click();
  await until(()=>!document.getElementById('save-dialog').open,'Folder save failed');
  const nested=(await api('transfers')).find(t=>t.Key==='Bundle/Week/note.txt');
  if(!nested)throw Error('No nested file transfer');
  await wait(nested.ID);
  await transfers();
  if(!selectedKeys.has('Bundle/'))throw Error('Lost folder selection after download');
  get('download').click();
  await until(()=>get('save-dialog').open&&!saveFolderPending,'Repeat download did not open Save');
  get('save-confirm').click();
  await until(()=>get('question-dialog').open,'Missing overwrite review');
  await taskbar('reviewing');
  if(document.activeElement!==get('question-no')||!get('question-text').textContent.endsWith('note.txt'))throw Error('Unsafe default replacement action');
  get('question-no').click();
  await until(()=>!savingDownload,'Could not skip existing file');
  get('save-cancel').click();
  if((await api('transfers')).filter(t=>t.Direction==='download').length!==2)throw Error('Skip queued a replacement');
  get('new-folder').click();
  if(!get('folder-dialog').open)throw Error('Missing new folder dialog');
  get('folder-cancel').click();
  if(get('dock-tabs').querySelectorAll('[role=tab]').length!==8)throw Error('Missing transfer tabs');
  get('objects').rows[1].click();
  get('download').focus();get('download').click();
  await until(()=>get('save-dialog').open&&!saveFolderPending,'Single download did not open review');
  if(get('save-name').value!=='renamed.txt'||!get('save-name').readOnly||document.activeElement!==get('save-summary'))throw Error('No focused review of the native filename');
  get('save-go').click();
  await until(()=>!saveFolderPending,'Picker cancellation did not return');
  if(get('save-name').value!=='renamed.txt'||document.activeElement!==get('save-go'))throw Error('Reopening Save As and cancelling lost focus or the destination');
  get('save-dialog').dispatchEvent(new Event('cancel',{cancelable:true}));
  if(document.activeElement!==get('download')||get('save-dialog').open)throw Error('Escape did not restore Download focus');
  const removing=deleteConnection({Name:'Test',ID:fixture.ProfileID});
  if(document.activeElement!==get('question-no')||get('question-yes').textContent!=='Delete connection'||get('question-no').textContent!=='Cancel')throw Error('Unsafe connection deletion prompt');
  get('question-dialog').dispatchEvent(new Event('cancel',{cancelable:true}));
  await removing;
  if(get('question-dialog').open||(await api('transfers')).filter(t=>t.Direction==='download').length!==2)throw Error('Escape changed pending work');
  get('preview-tab').click();
  await until(()=>get('preview-view').querySelector('pre')?.textContent==='desktop-fixture-payload','Preview did not show file contents');
  get('open-object').click();
  await until(()=>get('message').textContent.includes('Opened a temporary copy'),'Open did not finish');
  if(get('save-dialog').open||!selectedKeys.has('desktop.txt'))throw Error('Open unexpectedly changed selection or requested a save location');
  get('events-tab').click();
  if(!get('events-view').innerText.includes('Opened')||!get('events-view').innerText.includes('desktop.txt'))throw Error('Missing Open event');
  get('tasks-tab').click();
  await until(()=>!pollingTransfers,'Waiting for Open history');
  await transfers();
  get('task-history').click();
  const savedRow=transferRows.get(nested.ID).row;
  const reveal=savedRow.querySelector('.transfer-notice button');
  if(savedRow.hidden||reveal?.textContent!=='Show in Explorer'||document.querySelectorAll('.transfer-notice button').length!==2)throw Error('Missing saved files or Open/upload offered Reveal');
  reveal.focus();reveal.click();
  await until(()=>get('message').textContent.startsWith('Unable to show the saved file'),'Missing Explorer error');
  await transfers();
  if(document.activeElement!==reveal)throw Error('Polling lost the Explorer button');
  const contextRow=row=>row.dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true,clientX:320,clientY:155}));
  const revealCommand=()=>[...menu.querySelectorAll('button')].find(b=>b.textContent==='Show in Explorer');
  savedRow.click();
  transferRows.get(download.ID).row.dispatchEvent(new MouseEvent('click',{bubbles:true,ctrlKey:true}));
  contextRow(savedRow);
  if(revealCommand())throw Error('Explorer offered an ambiguous group command');
  menu.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape',bubbles:true}));
  transferRows.get(download.ID).row.click();
  contextRow(savedRow);
  if(!revealCommand())throw Error('Context menu omitted Show in Explorer');
  revealCommand().click();
  await until(()=>get('message').textContent.includes('Requested selection'),'Explorer context menu targeted another task');
  document.querySelector('[data-filter=all]').click();
  const filters=[...get('task-filters').querySelectorAll('button')];
  if(filters.map(b=>b.dataset.filter).join(',')!=='running,queued,stopped,failed,all')throw Error('Task filter order differs');
  const findTask=async(id)=>(await api('transfers')).find(t=>t.ID===id);
  const task=await api('download',{...fixture,Bucket:'bucket',Key:'stop-sample.txt',Name:'stop-sample.txt'});
  await until(async()=>(await findTask(task.ID))?.Done>0,'Stop test download did not start');
  await taskbar('running');
  await until(async()=>{await transfers();return !get('stop-all-tasks').disabled},'Stop All stayed disabled');
  get('stop-all-tasks').click();
  await until(async()=>(await findTask(task.ID))?.Status==='stopped','Stop All did not stop the transfer');
  await until(async()=>{await transfers();return !get('start-all-tasks').disabled},'Start All stayed disabled after Stop');
  get('task-filters').querySelector('[data-filter=stopped]').click();
  if(!get('transfers').querySelector('.transfer-row[data-id="'+task.ID+'"]:not([hidden])'))throw Error('Stopped filter hid the stopped task');
  await taskbar('paused');
  get('start-all-tasks').click();
  await wait(task.ID);
  await taskbar('clear');
  const cancelTask=await api('download',{...fixture,Bucket:'bucket',Key:'cancel-sample.txt',Name:'cancel-sample.txt'});
  await until(async()=>(await findTask(cancelTask.ID))?.Done>0,'Cancel test download did not start');
  await taskbar('running');
  await until(async()=>{await transfers();return !get('cancel-all-tasks').disabled},'Cancel All stayed disabled');
  get('cancel-all-tasks').click();
  await until(()=>get('question-dialog').open,'Cancel All did not open the shared review');
  if(document.activeElement!==get('question-no')||get('question-no').textContent!=='Keep transfers'||get('question-yes').textContent!=='Cancel transfers')throw Error('Cancel All did not focus the safe choice');
  get('question-dialog').dispatchEvent(new Event('cancel',{cancelable:true}));
  await until(()=>!get('cancel-all-tasks').disabled,'Could not dismiss cancellation review');
  if((await findTask(cancelTask.ID)).Status!=='running')throw Error('Declining review interrupted the transfer');
  get('cancel-all-tasks').click();
  await until(()=>get('question-dialog').open,'Cancel All review did not reopen');
  get('question-yes').click();
  await until(async()=>(await findTask(cancelTask.ID))?.Status==='cancelled','Cancel All did not cancel the active download');
  await taskbar('clear');
  if(fixture.Notify){
   const probe=async step=>{
    const response=await fetch('/desktop-test-notifications?step='+step);
    if(!response.ok)throw Error(await response.text());
    if(response.status===202)await until(async()=>(await api('desktop-notifications')).Message.includes('paused the last alert'),'Missing quiet-mode status');
   };
   const tools=get('tools-menu'),check=get('notify-batches'),status=get('notify-status');
   await probe('prepare');
   tools.open=true;
   await until(()=>!check.disabled,'Missing notification setting');
   if(check.checked||get('windows-alerts').hidden)throw Error('Windows notification default');
   check.focus();check.click();
   await until(()=>status.textContent.includes('On while'),'Windows notification registration failed');
   if(document.activeElement!==check||!check.checked)throw Error('Lost notification setting focus');
   tools.open=false;
   const scope={ProfileID:fixture.ProfileID,ConnectionIdentity:fixture.ConnectionIdentity,Bucket:'bucket'};
   const id=await beginDesktopBatch('download',scope,1);
   const noticeJob=await api('download',{...scope,Key:'private-notice.txt',Name:'private-notice.txt',Path:fixture.Path},undefined,id);
   await finishDesktopBatch(id,0,0,0,false);
   await wait(noticeJob.ID);
   await probe('result');
   get('events-tab').click();
   get('new-folder').click();
   await probe('click');
   await new Promise(resolve=>setTimeout(resolve,250));
   if(!get('folder-dialog').open||get('events-view').hidden)throw Error('Activation disturbed the pending review');
   get('folder-cancel').click();
   get('transfer-panel').open=false;
   await probe('click');
   await until(()=>get('transfer-panel').open&&!get('tasks-view').hidden&&document.activeElement===get('tasks-tab'),'Activation did not focus Tasks');
   if(get('task-history-label').hidden)throw Error('Activation did not show completed downloads');
   tools.open=true;
   check.click();
   await until(()=>!check.checked&&status.textContent.startsWith('Off.'),'Could not turn off notifications');
   tools.open=false;
   get('events-tab').click();
   const count=(await api('transfers')).length;
   await probe('stale');
   await new Promise(resolve=>setTimeout(resolve,300));
   if(get('events-view').hidden||count!==(await api('transfers')).length)throw Error('Stale activation changed state');
  }
 }catch(e){result=e.message}
 await fetch('/desktop-test-result',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(result)});
})()`)
	}
	err = wails.Run(opts)
	close(closed)
	if err != nil {
		t.Fatal(err)
	}
	if notifyTest && len(probe.sent) > 0 {
		t.Fatal("duplicate notification result")
	}
	if p := app.loadWindowPreference(); !p.valid() {
		t.Fatal("Desktop quit did not save a valid restore rectangle")
	}
	select {
	case value := <-result:
		if value != "ok" {
			t.Fatal(value)
		}
	default:
		t.Fatal("window closed before the frontend completed")
	}
	if !uploaded.Load() {
		t.Fatal("upload payload did not reach storage")
	}
	if !opened.Load() {
		t.Fatal("Open did not hand the file to the default application")
	}
	if revealAttempts.Load() != 2 {
		t.Fatal("unexpected number of Explorer calls")
	}
	if large && !largeUploaded.Load() {
		t.Fatal("large upload bytes did not reach storage")
	}
	data, err := os.ReadFile(filepath.Join(dir, "download.txt"))
	if err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("download mismatch: %q, %v", data, err)
	}
	data, err = os.ReadFile(filepath.Join(dir, "Bundle", "Week", "note.txt"))
	if err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("folder download mismatch: %q, %v", data, err)
	}
	data, err = os.ReadFile(filepath.Join(dir, "stop-sample.txt"))
	if err != nil || stopRequests.Load() != 2 || !bytes.Equal(data, payload) {
		t.Fatalf("stopped download did not restart correctly: %v, requests=%d", err, stopRequests.Load())
	}
	if _, err := os.Stat(filepath.Join(dir, "cancel-sample.txt")); !os.IsNotExist(err) {
		t.Fatalf("cancelled download unexpectedly published a file: %v", err)
	}
	if info, err := os.Stat(filepath.Join(dir, "Bundle", "Empty")); err != nil || !info.IsDir() {
		t.Fatal("empty folder missing from desktop download")
	}
}
