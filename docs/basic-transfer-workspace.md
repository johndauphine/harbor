# Basic S3 transfers in Harbor

This guide covers [Harbor v1.2.0](https://github.com/johndauphine/harbor/releases/tag/v1.2.0). Harbor’s local browser and Windows editions share the file list, command handlers, transfer review and Go transfer engine. Local navigation uses the filesystem on the computer running Harbor. Windows supplies the upload, download and certificate pickers, window controls and placement. Operating system permission requests remain under system control.

In Windows Desktop the title bar identifies Harbor. Open **Accounts** beside the current connection name to switch. The menu shows the full name, endpoint and region even when the window is narrow. Press **Esc** to return focus to Accounts. The browser keeps its separate Harbor header and connection shortcut.

When names look identical, Desktop adds a short profile tag such as `#e7a1d2` to help identify the destination in menus, reviews and confirmations. Tags are independent of list order and credentials. They can change when you add, rename or remove a connection with a conflicting name. The saved names stay unchanged.

## Working with the file list

| Action | Result |
| --- | --- |
| Click a file or folder, then click it again | Keep just that row selected. Another plain click replaces the selection. |
| Ctrl+click or use a checkbox | Toggle an individual entry. Shift+click selects a range from the anchor. Ctrl+Shift+click adds the range. |
| Drag from unused list space | Select the crossed rows. Hold Ctrl to keep the previous group as well. |
| Arrow keys, Home or End | Move the selection. Hold Ctrl to move only the focus. Space selects the focused entry and Ctrl+Space toggles it. Shift+Arrow and Ctrl+Shift+Arrow replace the selection with a range. |
| Ctrl+A or Ctrl+I | Select all loaded files and folders, or invert the selection. The parent row is excluded. Repeating Ctrl+A keeps everything selected. |
| Right-click a selected row | Preserve the group. Open is available for a single entry. Download accepts a mix of files and folders. |
| Right-click another row or unused list space | Target just that row or clear the selection. The column header also offers file commands. Escape closes a popup and restores focus. |
| Double-click a folder or press Enter | Enter the folder with focus on `..`. Double-click that row, press Backspace or choose Up to return and reselect the child if loaded. |
| Double-click a file, press Enter or choose Open | Download one temporary copy and open it using the default application. The selected row stays selected. |
| Sort, F5 or Refresh | Sort keeps selected keys with folders first. A successful manual refresh clears selection. |
| Type a partial path | The last segment filters the parent folder. Upload keeps the parent as the destination. Enter a trailing slash to browse a folder directly. |
| Ctrl+D | Download the selected entries. Use the bucket menu or Ctrl+Shift+D to download the entire bucket. |
| Ctrl+U or Ctrl+Shift+U | Choose upload files or an upload folder. Both the label and arrow on Upload expose the two choices. |
| Ctrl+N, Delete or Ctrl+P in Files | Create a folder, review deletion or show properties. Single-folder deletion still requires the full recursive preview and typed confirmation. Mixed or multiple-folder deletion is unavailable. |

Shortcuts apply when the pane has focus. Text fields keep their native editing menus. Some browser or OS shortcuts are reserved. Every transfer action is available using on-screen controls.

## Transfer behavior

1. In **Upload**, Windows Desktop opens the system picker for multiple files or a single folder. Repeat **Add folder** for another tree. If the Windows picker fails to open, Harbor shows the web chooser with an explanation. The browser and fallback chooser offer Home, Downloads, Up, an absolute path, multiple selections and **Add current folder**. **Add selected** returns to the review. Cancelling the chooser leaves the draft intact. Cancelling the draft releases its file references. You can add more items or drop files and folders before reviewing the connection, path and overwrite warning. Both pickers include empty directories. In the browser, a drag source must expose directory entries to preserve empty folders. Windows Desktop also accepts mixed Explorer drops on the current file list. Dropping onto a folder row still targets the current location. Open the folder first to target it.
2. Go creates missing zero-byte directory markers using conditional writes. A provider that rejects the conditional write can prevent that subtree from uploading. The review keeps failed entries for retry. Upload completion clears the original selection and preserves newer choices. When refreshing could discard loaded pages or a later selection, Harbor shows a reminder to refresh manually.
3. Folder downloads enumerate every page under the selected prefixes, even if the visible list is paginated. Use Escape to stop listing before Save. The bucket command includes all paths from the root, including items outside the current filter. Windows opens **Save As** for a single file and **Select Folder** for batches, folders and buckets. Review the destination in Harbor and choose **Save here**. **Choose…** lets you change the destination. Cancelling the first picker queues nothing. Cancelling a later pick leaves the earlier review intact. Folder and batch downloads retain names and hierarchy. For a single file, edit the suggested name in **Save As**. At an overwrite prompt **Skip** is the safe default. It preserves the local file and keeps the proposed name in the draft. **Replace** approves just that target. **Stop adding downloads** or **Stop batch** at a replacement prompt keeps the remaining entries for review. Already queued tasks continue.
4. The Go handler checks connection identity, relative paths and directory types. It stages partial files at the chosen root and rechecks subdirectories when publishing. Choose a regular local folder. Links, junctions, network paths and device paths can prevent a transfer or cleanup. If a folder moves, restore the original location before restarting or cancelling. Download completion preserves selection. A batch is a series of operations. Cancelling one transfer leaves other queued files and directories in place.

### Stop, resume or cancel transfers

**Stop All** in **Tasks** covers running and queued work across connections, including rows hidden by filters. Wait for the stopped state before closing. Reopen the same store and choose **Start All** to resume stopped work. Harbor can reuse verified ranges or multipart uploads when the source, destination and provider still support recovery. Leave the source and partial files in place. Close the Harbor Desktop window to exit. In browser mode, including `--no-browser`, stop the server with Ctrl+C in its terminal before reopening the store. Closing a tab leaves the server running.

**Cancel All** shows the number of unfinished tasks across connections. **Keep transfers** backs out. Confirming cancellation affects the reviewed tasks, including stopped work. Tasks added later, completed downloads and neighboring files stay in place. Harbor cleans up its own partial data when it can verify ownership. If cleanup fails, check the task error and restore access to the original location. Check **View → Transfer history** for outcomes. **Retry** starts a new attempt for a failed or cancelled task.

### Windows taskbar progress

On Windows Desktop, the taskbar follows all transfers in the window, even when minimized. Choosing a different connection or Tasks filter does not change the indicator. Progress is indeterminate while Harbor prepares a batch, waits for an overwrite decision or lacks a file size. A gap between files does not finish a batch. Folder markers, skipped files and preparation errors count toward the batch outcome.

Once sizes are known, Harbor combines bytes across active batches, including files already completed in each batch. Yellow indicates stopped work when nothing else is running. Red indicates a failure and remains briefly after the batch ends. A cancelled or completed batch leaves the indicator. Check **Tasks** and transfer history for individual results, especially if the Windows shell cannot show progress or groups multiple windows together. Closing Harbor still stops work.

### Windows transfer notifications

Choose **Tools → Windows notifications** to enable alerts for the current Harbor Desktop store. This is off by default. An enabled window has a notification-area icon while it is running. A different `--db` store has its own preference. The browser edition has no notification setting.

Turning notifications off takes effect immediately. If saving that choice fails, the status bar warns that the change only applies to this session. Use **Tools → Retry saving Off** before restarting. The retry keeps notifications disabled.

Harbor sends one silent summary when a reviewed batch finishes or needs attention. Counts cover completed, failed, stopped, cancelled and skipped files, plus folder entries. Stopping while adding items is reported separately. Resuming a stopped batch does not repeat its alert. Retrying a failed or cancelled transfer is a new attempt. Opening a temporary copy, reloading the page and reopening Harbor do not replay history.

Select an alert or its icon to return to **Tasks**, or to transfer history if only finished work remains. A pending dialog keeps control. Activation cannot open a file or queue work. Alerts contain no file paths, account names, object keys or credentials. Windows can group or suppress alerts, and the Tools menu reports shell failures. Use **Tasks** and **View → Transfer history** to check the results. Nothing runs in the background after Harbor closes.

### Find a saved download in Explorer

In Windows Desktop, choose **View → Transfer history** and **Show in Explorer** on a completed download. Explorer selects the saved file without launching it. Uploads, unfinished transfers, temporary **Open** copies and older records without identity information have no selection action. The browser and the desktop executable running with `--no-browser` retain the history path for manual lookup.

Harbor checks the saved file and its immediate parent by Windows file ID, plus the file size and last write time. This requires local NTFS or ReFS storage and access to each path component. Harbor checks the expanded spelling of short Windows names too. It rejects links, junctions, remote paths and unsafe names. The check does not hash the contents. If the file or folder moved, was replaced or became unavailable, use the recorded location to investigate or download another copy. Harbor cannot search for a moved file. Explorer controls when the selection appears.

### Open a file

Both editions ask the Go process on the local computer to download the selected object. Only the current request may launch an application. The handler checks the connection identity, uses the listed ETag when available, and accepts no local path or application name. It hands off a completed regular file in its own `harbor-open-*` directory under the system temporary folder. Windows preserves its protection for downloaded files. Operating system warnings and application choices are still controlled by the system.

Open supports common text, document, data, image, media and archive extensions. Executables, scripts, shortcuts, unsafe names and unlisted formats require **Download**. Only open files from sources you trust. A failed or cancelled transfer cannot open an app. Retrying that task saves the copy without launching it. Choose Open again to request a new launch.

A temporary copy can remain on disk until you or the operating system clear it. Its location appears under **View → Transfer history**. Edits stay local. Save changes to a permanent location and explicitly upload them if needed.

## Menus and panes

- **Files** and the file popup share Open, Download, Upload files, Upload folders, Delete, New folder, Refresh, Select all, Invert selection and Properties. Availability follows the current selection. A change to the listing invalidates an old popup's targets.
- **New folder**, **Replace**, and **Delete connection** use shared HTML dialogs. Escape declines a confirmation. Replacement opens with **Skip** focused. Skipped files remain in Save. Connection removal starts on **Cancel**.
- **Buckets** and the bucket popup include refresh, whole-bucket download and the existing bucket actions. Right-click a bucket to target it. The empty bucket list area uses the current bucket. Typed confirmation is still required for deletion.
- **Tasks** supports single, Ctrl and Shift selection. Right-click to start stopped tasks, stop running or queued tasks, retry failed or cancelled tasks, or cancel unfinished transfers. Ctrl+Z cancels a focused, selected task and its selected group. Ctrl+A and Ctrl+I operate on visible tasks. Polling cannot redirect a pending action to another row.
- **View** can hide or restore buckets and the bottom pane, or reset the layout. F8 toggles the bottom pane. Drag either divider or focus it and use the corresponding arrows. Sizes and visibility are kept in local storage for that origin. A new loopback port may have different preferences. New work or a failure can reveal Tasks.

### Bottom tabs

The tab strip and **View** menu use the same order as the observed Windows client. Left and Right move between tabs. Home and End reach the first and last tabs. Object details are read-only. Requests run only when needed for the visible tab. An unavailable provider operation or insufficient access leaves the selection and transfer queue intact.

| Tab | Basic transfer behavior |
| --- | --- |
| Tasks | Running, Queued, Stopped, Failed and All filter the transfer queue. View → Transfer history shows completed and cancelled transfers and saved paths. |
| Permissions | Show the selected object's access control grants. They do not describe every effective access policy. |
| Headers | Show object headers and user metadata returned by a HEAD request. |
| Tags | List the object's tag keys and values. |
| Properties | Show the exact key, bucket, size, ETag, storage class and available modification time, or a selection summary. |
| Preview | Display up to 64 KiB of UTF-8 text as plain text or a PNG, JPEG, GIF or WebP image of up to 2 MiB. The viewer does not run object markup or scripts. |
| Versions | Show up to 100 version entries and delete markers for the exact key. |
| Event log | Show the most recent 500 observed transfer state changes and Open outcomes in this session. This view resets when the workspace reloads. |

## Local file handling

**Custom CA file** stays editable in the shared connection form. Windows Desktop adds **Browse…** to select a single local file. Cancel keeps the earlier value. If the picker is unavailable, enter an absolute path manually, as in the browser. Picking a file does not save or test the connection, upload a certificate or install it in Windows. **Save connection** stores the path in the profile. Harbor reads the PEM certificates when connecting. Use only a trusted PEM bundle of up to 16 MiB. Harbor checks the size again when connecting, including for paths entered manually in the browser. Correct an invalid saved path in **Edit connection**.

The upload chooser passes names and sizes to the interface. Windows returns paths directly to Go. The desktop picker request accepts only the destination and choice of files or a folder. For the web chooser, Go issues an opaque location reference and accepts only names from that directory. Explicit selection returns relative paths, metadata and destination-bound file references. No endpoint serves local file contents. The local upload endpoint rejects a raw filesystem path. Successful submission consumes each file reference. A connection edit, a different bucket or key, a missing reference or a different session cannot redirect it.

For native downloads Go holds the selected root, file names and connection for a single review lasting up to two hours. The interface submits a review ID and entry number. Existing files require a separate replacement confirmation. Go checks the selected directory identity and the target file’s identity, size and modification time again before publication, including after recovery. If the destination has changed, choose it again in a new review. A new file is published without replacing an existing one. For a confirmed replacement the final metadata check and rename are separate operations. Avoid editing the target during a download.

If the picker cannot open or the download selection metadata exceeds the 1 MiB request limit, Harbor explains the fallback and offers its existing web chooser. Cancelling a working Windows picker never triggers fallback. The browser keeps the web chooser throughout. Harbor keeps its shared confirmation dialogs so **Skip**, **Stop batch**, **Keep transfers**, **Cancel** and explicit destructive action labels remain available.

A location expires after 30 minutes or after enough newer locations displace it. An unsubmitted file reference expires after two hours. Reopen the chooser if a selection has expired. The server checks directory components, file type, identity, size and modification time, including a second check during staging. This is metadata validation. It cannot detect every in-place rewrite if the original size and modification time are deliberately restored. The chooser skips links, Windows reparse points, UNC and device paths. Use a regular local copy if a cloud-backed folder depends on reparse points.

Go stages regular files directly from the choosers in both editions. The 5 GiB file limit and 1,000-entry batch limit apply. Windows Desktop also stages verified Explorer drops in Go, including large files, nested paths and empty folders. Drop on the file pane or the active upload review. Other dialogs cannot accept a drop. The 64 MiB WebView limit on byte-based desktop input does not apply to verified paths. Check the destination and choose **Upload** to proceed. Repeating a path leaves the original entry in place. If Windows cannot verify a drop, use **Add files** or **Add folder**. Browser drops continue to use the browser’s file API in the upload dialog, including in the desktop executable’s browser-server mode.

### What differs from Explorer

The web chooser offers folder navigation, selection and review. Explorer features such as pinned Quick Access locations, shell extensions, file previews, shell search and virtual folders are available through the Windows pickers where supported by the system. Browser and WebView accessibility, focus and keyboard behavior depend on Harbor’s controls. A system permission request can still come from the operating system. Granting file selection through a local Go process makes the session boundary important. Keep the browser edition on loopback.

## Evidence and differences

The reference was CS Browser 13.7.9 for Windows, using a disposable loopback MinIO bucket and synthetic local files. No account administration, policy editing, synchronization or other advanced features were part of this comparison.

| Directly observed in CS Browser | Harbor mapping or difference |
| --- | --- |
| Repeat clicks retained one item. Ctrl+Arrow moved focus alone. Ctrl+Space toggled entries. Ctrl+Shift+Arrow replaced a disjoint selection. Dragging from blank space selected a group. | Implemented in the shared list. Mouse modifier combinations were inferred from the keyboard behavior and desktop conventions, then tested in Harbor. Native modified mouse clicks were unavailable to the observation tool. |
| A right-click inside a group kept it. An outside click changed the target. Blank list space cleared the group. The header offered the file menu. A breadcrumb did not show a storage popup. | Shared context menus use the selected keys and preserve native text editing. The parent row has a limited navigation menu. |
| Enter and double-click entered folders. Going up reselected the previous folder. Opening a text file launched its Windows editor on a temporary copy. | Both editions navigate folders and open a temporary copy in the default application. Download retains a shared destination review. |
| Upload's face and arrow opened the same two options. Their keyboard shortcuts appeared in Files and context menus. Pickers accepted multiple files and folder selection. Upload began on picker confirmation, then the list refreshed and selection cleared. | Harbor retains explicit upload review and destination binding. Both choosers support multiple files. The web chooser can select several folders at once. Several picks can be combined in one draft. |
| Uploading a sample tree created markers for the root, nested directory and empty directory. Download recreated all three. The two loose files and two tree files matched the originals by SHA-256 through signed object reads and GUI downloads. | Shared recursive listing, empty directories and paths are covered by Go, UI and local MinIO checks. |
| Download opened a native folder chooser that remembered the recent picker directory. It left the selection in place. | Desktop opens Windows Save As or Select Folder. The browser uses Harbor’s in-app chooser starting in Downloads when available. Harbor's overwrite guard was tested separately. The reference application's conflict prompt was not exercised. |
| A running transfer showed progress and counts. Right-click selected the task and offered Stop, Cancel, aggregate actions, Open containing folder and selection controls. Escape preserved the selected task. Success removed it from the task list and appeared in the event log. | The Tasks bar has the five reference filters and Start All, Stop All and Cancel All. Bulk actions cover every connection in this Harbor instance. History retains saved paths and manual retries for cancelled tasks. |
| Both panel splitters worked. Hiding and restoring panes and maximizing and restoring the window retained the layout and selection. | Harbor retains its shell-specific window behavior. CS Browser restart persistence was not tested. |

Bucket-wide download was identified from its menu label and shortcut. Its recursive scope was inferred and tested in Harbor. No destructive reference commands were run.

## Regression checks

See the [v1.2.0 release checks](../RELEASE.md#candidate-platform-scope) for the published archives, native and emulated coverage, and remaining gaps. The [earlier Windows desktop tests](windows-desktop-validation.md) used development ZIPs. The following checks used development fixtures.

On Windows ARM64, Edge and WebView2 each completed the same test through the shared UI and a disposable loopback MinIO instance. A temporary profile and test-only TLS proxy kept the normal HTTPS checks enabled. The test cancelled a chooser, reviewed a folder with two files and an empty directory, uploaded it, right-clicked the folder, saved it to a fresh directory, compared its exact bytes and skipped two replacements. A late upload refresh initially cleared a later selection. The regression now checks clicks both before completion and while the list response is pending. Upload completion clears the old selection and preserves a newer choice.

A second live check selected a 45-byte text file in each edition. It exercised all eight tabs, checked the preview and headers, verified the downloaded bytes before invoking the Windows default application and checked that the selection and Open event remained. Automated tests use a substitute launcher to avoid opening applications during routine test runs.

A Windows ARM64 test used the real Windows dialogs with a temporary profile and a dedicated test starting directory. Escape from the folder picker preserved two files selected earlier. Adding a nested tree brought the draft to four files, including 96 MiB and 731 MiB samples, plus an empty folder. Local MinIO had no matching keys before approval. All four SHA-256 hashes and three directory markers matched after upload.

A separate ARM64 run with real Windows pickers and loopback MinIO verified Save As cancellation, a renamed file and a folder containing a nested file and an empty directory. No file appeared before **Save here**. Both files matched their source contents. On a second folder download **Stop batch** kept the remaining file available and **Skip** left its contents and timestamp intact.

A separate WebView2 run checked a generated 731 MiB file with a local multipart fixture. These checks do not measure WAN throughput, validate every browser or cover screen-reader compatibility.

Run `go test ./...`, `go test -tags desktop,production ./...` and `node --test tests/*.test.cjs`. Set `HARBOR_TEST_CHROMIUM` to a Chromium executable for the real browser fixture. On Windows, set `HARBOR_DESKTOP_TEST=1` and run `go test -tags desktop,production -count=1 -run '^TestDesktopWindowSmoke$' .` for an isolated WebView2 window with a temporary Downloads tree and synthetic storage. The fixture exercises the Upload flyout, fallback chooser, simulated native folder result, review, cancellation, context download, Save, replacement, new-folder dialogs, Preview, Open and Event log without enumerating personal Downloads.
