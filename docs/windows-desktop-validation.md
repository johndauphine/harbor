# Windows desktop validation

## Packaged workspace checks

Use the [workspace guide](basic-transfer-workspace.md) for user-facing steps. These checks exercise post-v1.1.0 development ZIPs from the Windows epic. [PR 30](https://github.com/johndauphine/harbor/pull/30) records the tested revisions, CI runs and original ARM64 handoff. The [published v1.1.0 ZIPs](https://github.com/johndauphine/harbor/releases/tag/v1.1.0) predate these controls. Repeat validation on the final bytes for a future release, especially after signing or repackaging.

| Environment | Evidence and scope |
| --- | --- |
| Native x64, Windows 11 | On December 22, 2026 the local run at `43610fd` used the unmodified Wails executable extracted from a desktop ZIP. The real picker, Explorer drag, whole-bucket download, Unicode selection and browser-server checks passed with disposable MinIO. Seven SHA-256 matches, six folder markers and 14 unique completed tasks. |
| Native ARM64, Windows 11 interactive desktop | The [full packaged run](#interactive-arm64-result) at `b0077d4` passed with native pickers, a drag from a separate Explorer window, a whole-bucket download and exact Unicode selection. |
| Native ARM64, hosted Windows 11 | The [hosted run at `b0077d4`](https://github.com/johndauphine/harbor/actions/runs/51160191232/job/158003136372) passed the picker and download subset. The [earlier drag attempt](https://github.com/johndauphine/harbor/actions/runs/51157489691) failed both endpoint checks. A [separate probe](https://github.com/johndauphine/harbor/actions/runs/51159698920) could neither take foreground focus nor receive mouse movement on that runner. |
| x64 emulated on ARM64 | The [earlier Shell-view harness](https://github.com/johndauphine/harbor/pull/25) verified mixed drops and hashes. No emulated packaged pass is inferred. |
| Cross-compilation | A Wails build for the other architecture proves compilation only. |

The [ARM64 workflow](../.github/workflows/windows-acceptance.yml) uses `-Automate -PickersOnly` on the standard Windows ARM runner. It tests the real multiple-file and folder dialogs, 96 MiB and 731 MiB uploads, the whole-bucket destination picker, downloaded hashes, history, Explorer selection and browser-server mode. A passing subset reports `PICKERS_ONLY_VERIFIED` with four files, three directory markers and eight tasks. It never supplies full drag evidence.

### Interactive ARM64 result

On December 22, 2026 the full `-Automate` run for [issue #21](https://github.com/johndauphine/harbor/issues/21) exited 0 in 62.83 seconds of test time. The [tested commit](https://github.com/johndauphine/harbor/commit/b0077d45ba122a8de66ff3fbe98522e9460e2ae7) has the same tree as merge `439898e`. The extracted desktop executable, test runner and disposable loopback MinIO server were native ARM64 binaries built with Go 1.26.12.

Both the Windows pickers and the separate Explorer drag included a 96 MiB file and a nested 731 MiB file. Harbor stayed responsive during polling. History reached four completed tasks after the pickers, seven after the drop and fourteen after the whole-bucket download. The test verified every key and size, the saved tree including empty folders, and exactly one upload and download per file. **Show in Explorer** selected just the requested Unicode file. The extracted executable also passed its `--no-browser` checks.

```text
Revision b0077d45ba122a8de66ff3fbe98522e9460e2ae7 | windows/arm64 | automated | ZIP SHA256 DD93E5AE85DA0CF7EC5DD69AE090A496305FC535EE7C6E2A3B767CCDDC1A2240
ZIP_VERIFIED windows/arm64 files=7 markers=6 unique_completed_tasks=14 all_SHA256_match=true
```

### Reproduce on ARM64 or x64

To reproduce the full runs in [PR 30](https://github.com/johndauphine/harbor/pull/30) and above, use a clean checkout of `b0077d4`. Requirements are native Windows 11, Git, native Go 1.26.12, PowerShell 7.3 or later, Windows PowerShell 5.1, Edge WebView2, Explorer, module download access and room for builds and test data (allow 15 GiB of free local NTFS space). Use an unlocked, dedicated English-language desktop for automation. The driver positions its two windows and moves the actual pointer. Leave the desktop idle. Use manual mode if the layout, language or local policy prevents automation.

From the repository root run

```powershell
pwsh -NoProfile -File .\scripts\windows-acceptance.ps1 -Automate
```

The [script](../scripts/windows-acceptance.ps1) builds the committed revision in a temporary folder using Wails v2.15.0 and the [desktop packaging layout](../RELEASE.md#windows-desktop-packages). It retains development version properties, checks the extracted executable's version and runs that executable in both modes. By default the test builds pinned MinIO source with the Go module and build caches. For repeated runs, supply `-MinioBinary` with the absolute path to a trusted local build. No cloud account, existing Harbor store or manually configured bucket is required.

The fixture creates a loopback S3 endpoint behind a temporary TLS proxy, a random bucket, new databases, a temporary WebView2 profile and a synthetic Windows credential. Normal test cleanup removes the credential and temporary data. A forced termination can interrupt cleanup. The build directory, ZIP and report remain under the printed test output directory. Return **only** `result.txt` and whether the real dialogs, drag and Explorer selection worked without stalls. Include any failed step. Keep session URLs, paths, stores, screenshots and raw logs private. Missing verification or a nonzero exit counts as incomplete.

#### Manual steps

Omit `-Automate`. In the printed source directory, both trees include a 96 MiB file and a nested [731 MiB case](windows-folder-upload-fix.md), plus a Unicode name and an empty directory.

1. Open **Harbor ZIP fixture** and its test bucket. Choose **Files → Upload files**, select both loose files in `Picked`, then **Add folder** and select the inner `Picked` folder. Check five review entries, the destination and overwrite warning. Choose **Upload** once and wait for Tasks to settle.
2. In Explorer, select the loose file and the folder inside the outer `Dropped` directory together. Drag them to Harbor's file list. Check four review entries. Submit once. Confirm the window remains responsive through both large transfers and no tasks fail.
3. Download the entire bucket to the empty `Save` directory using **Select Folder** and **Save here**. Wait for completion. In **View → Transfer history**, use **Show in Explorer** for `Picked/Nested/Résumé, 東京 (1) & #2.txt`. Check the single selected item and confirm no application opens. Close the test window normally.
4. Check for `ZIP_VERIFIED`. The driver checks the review labels and waits for 4, 7 and 14 completed history rows. The Go test compares the exact MinIO keys and sizes, all directory markers, the complete saved tree, the seven downloaded file hashes and one completed upload and download per file in the journal. In manual mode also report picker, drag, responsiveness and selection observations. The data checks alone cannot establish how the files were chosen.

### Coverage outside the packaged run

- At `b0077d4` on native ARM64, the browser and desktop Go suites passed (194 and 209 top-level passes respectively). Both vet runs, the 731 MiB WebView2 and taskbar smoke test, eight MinIO recovery and deletion tests, the 2,152,726,651-byte round trip, four Python tests, notices and the native browser archive check passed. Windows denied symlink creation, so those cases skipped.
- All 143 frontend tests passed with native ARM64 Node and x64 Chrome Headless Shell 159 under emulation. Standalone ARM64 Edge 159 returned no HTML. Full x64 Chrome for Testing timed out on one run and left too little blank space for the selection drag on another (758 × 369 viewport). These browser checks are separate from the native Explorer drag.
- Run `go test ./...`, `go test -tags desktop,production ./...` and both matching `go vet` commands. Set `HARBOR_TEST_CHROMIUM` to Chrome or Edge and run `node --test tests/*.test.cjs`. On Windows x64 all 143 frontend tests passed with Chrome. An additional local Edge 159 standalone run exited without returning HTML even for a blank-page probe. The embedded WebView2 smoke passed separately with taskbar and 731 MiB checks enabled. The Chromium fixture uses synthetic storage and a browser File drop. It exercises the web dialogs, uploads, downloads, Tasks and Open. The desktop executable's `--no-browser` probe separately checks loopback authentication, origin rejection and absence of private desktop commands.
- Native picker results, unavailable controls and browser-only commands have separate tests. The interactive WebView2 smoke described below substitutes picker results for its fallback, invalid, cancelled and successful cases. It cannot prove native OS picker behavior. The [Save As run](https://github.com/johndauphine/harbor/pull/23) covers real renaming and cancellation. Automated tests cover Skip, Replace, Stop batch, mixed selections, paginated folders and whole-bucket listing. [Browse and shared confirmations](https://github.com/johndauphine/harbor/pull/24) include manual CA entry and safe cancellation.
- [Show in Explorer](https://github.com/johndauphine/harbor/pull/29) has separate identity checks for missing, moved and replaced files, changed parents, and unsafe names after short-path expansion. The x64 tests exercised 8.3 names. Symlink tests explicitly skip when Windows denies link creation. Open uses its own protected temporary copy and launcher tests.
- `TestStoppedDownloadKeepsVerifiedRangesAcrossRestart` stops all work, reopens the same journal, starts all stopped tasks and checks that the verified range is reused. `TestCancelAllCleansOnlyReviewedStoppedWork` checks cleanup, review scope, completed files, neighboring data and task state. With `HARBOR_MINIO_BINARY` set to the local test server executable, run `go test -tags desktop,production -count=1 -timeout 12m -run '^TestMinIO(Resilience|CheckpointProcessRecovery|UploadCheckpointFailures|AdaptiveRecovery|LegacyUploadPartsResumeAfterTuning)' .`. These tests cover interrupted and graceful worker exits, restart, cancellation and retry. Windows uses a private test-worker stdin signal for graceful shutdown because Go cannot send a console interrupt with `Process.Signal` there.

## Taskbar checks in development builds

Run the opt-in `TestDesktopWindowSmoke` with `HARBOR_DESKTOP_TEST=1` and `HARBOR_TASKBAR_TEST=1` in an interactive Windows desktop session. The test waits for the real shell button, checks the last successful [Windows taskbar progress call](https://learn.microsoft.com/windows/win32/api/shobjidl_core/nn-shobjidl_core-itaskbarlist3) during overwrite review, transfer, stop, resume and cancellation, then verifies a clear indicator. While minimized, it posts a second button-created message to the test window to simulate shell recreation. It does not restart Explorer or inspect taskbar pixels.

Harbor uses the same version-checked Wails window access as Explorer drops. If that integration or the shell is unavailable, the shared Tasks panel remains the source of transfer state. The browser and `--no-browser` modes have no taskbar integration. Window-local batch summaries are transient. Restored stopped work is visible without replaying earlier completions.

## Optional Windows notifications

The desktop build uses a [notification-area icon](https://learn.microsoft.com/windows/win32/api/shellapi/nf-shellapi-shell_notifyiconw) scoped to the open window. Only opt-in creates an icon. Harbor checks [Windows notification state](https://learn.microsoft.com/windows/win32/api/shellapi/nf-shellapi-shqueryusernotificationstate) and requests silent delivery respecting quiet time. No activation command, registry launch path, shortcut or service is installed. Closing the window or switching off alerts invalidates the callback. Moving the ZIP does not require a repair step.

Run `go test -tags desktop,production -run 'Notification|DesktopMonitor'` for settings, privacy, failed registration, quiet time, stale clicks and shutdown. For an interactive shell check set `HARBOR_DESKTOP_TEST=1`, `HARBOR_TASKBAR_TEST=1` and `HARBOR_NOTIFICATION_TEST=1` and run `TestDesktopWindowSmoke` with `-v`. This uses a temporary store and requests one silent notification for a synthetic download. It logs shell acceptance or, when Windows requests quiet, checks the in-app fallback and records the delivery gap. A rejected shell call fails the test. It posts the notification click message to the test window, including with a dialog open and again after opt-out. It does not automate Notification Center or change Windows settings.

For portability, launch a local ZIP with an isolated test store that has opted in, close it, relocate the ZIP and remove the first executable from its original path. Extract again and reopen the same store. Check **Tools → Windows notifications** and open a second instance using a fresh store. Confirm only the first store is enabled. Do not use personal profiles.

## Explorer drops in development builds

Harbor accepts native file objects through the [WebView2 additional objects API](https://learn.microsoft.com/en-us/microsoft-edge/webview2/reference/javascript/webview#postmessagewithadditionalobjects).
Wails v2.15.0 converts these objects into the same event format as page messages.
The desktop adapter therefore handles the objects on the window thread before
that conversion. It checks the document source and queries each object for
`ICoreWebView2File`. A page string or a synthetic file cannot supply a path.

This adapter depends on two private Wails fields, accessed by name and type.
It disables itself on dependency replacements, missing version metadata or
versions other than Wails v2.15.0 and go-webview2 v1.0.22. Check the adapter,
the WebView2 object callback and the Windows smoke test on every upgrade.
Use the native pickers if drops are unavailable. Harbor never retries an
unverified desktop drop by reading file bytes into the page.

A Windows 11 ARM64 test used a temporary build hosting a Windows Shell
Explorer folder view beside the normal Harbor workspace. This enabled a real
Shell drag within a single automation window. Dropping a 96 MiB file on the
file list and adding a folder containing a 731 MiB file to the open draft
preserved both entries. Cancelling left zero matching MinIO keys. A mixed
drop of two files and a folder produced four completed uploads and three
directory markers, including the empty folder. SHA-256 readback matched all
four sources, including the Unicode filename. An emulated x64 build also
uploaded the mixed selection under a new prefix with matching hashes and
markers. Repeating the drop showed five duplicate warnings and preserved the
original entries. New Folder rejected a file dropped on its input. Both
architectures rejected page-created files in the smoke test. The test-only Shell view is absent from Harbor builds. The packaged checks above use a separate Explorer window.

## Historical report from October 16, 2026

The following results and limitations apply to the initial `codex/windows-wails` branch. See the [October 17 investigation](windows-folder-upload-fix.md) for subsequent large-file and startup checks and the [release guide](../RELEASE.md#candidate-platform-scope) for published package coverage.

### Design and setup

- Pinned Wails v2.15.0. The [official installation documentation](https://v2.wails.io/docs/gettingstarted/installation/)
  identifies v2 as stable and v3 as beta, and supports Windows ARM64/x64.
- This workstation runs Windows 11 ARM64. Go 1.26.9 was downloaded from go.dev
  into ignored `build/tools/arm64/go`; an x64 toolchain was also used for initial
  compilation. No system PATH or security policy was changed.
- Existing Node 24.19.0 and WebView2 155.0.4283.62 were detected. The plain JS/CSS
  frontend needs no npm build. NSIS, UPX and a C compiler were not needed.
- Wails CLI runs at its pinned version with `go run`; it is not globally installed.
- Windows uses a standard resizable native frame and system title-bar theme.
  Existing UI, in-app file pickers and transfer implementation are retained.
- The desktop asset handler reuses the existing API with strict desktop
  host/origin checks. It is accessible through the private WebView transport,
  without opening a TCP port. Browser builds retain session authentication.
- Store locking, credentials and transfer journals use the existing paths.
  Window close rejects new work, cancels operations and waits for shutdown.

### Passed checks

- `go test ./...` on Windows x64 and native Windows ARM64.
- `go test -tags desktop,production ./...` on native Windows ARM64.
- `go vet -tags desktop,production ./...` and `go mod verify`.
- `node --test tests/*.test.cjs`: 73 passed, one optional browser test skipped.
- Real WebView2 smoke test with `HARBOR_DESKTOP_TEST=1`: frontend/CSS loading,
  private profile/transfer API, connection dialog, Blob upload through WebView2
  to a local HTTPS S3 fixture, and download with byte comparison. The test uses
  temporary SQLite storage and an in-memory vault, not real credentials.
- The full Go suite includes multipart failures/retries, download cancellation,
  interrupted streams, shutdown admission and waiting, and journal restart tests.
- Pinned Wails CLI builds packaged Windows ARM64 and x64 executables, including
  icon, manifest, DPI awareness and development version metadata.
- Packaged native ARM64 executable opened a visible window titled Harbor using
  an isolated database, then exited with code 0 after normal window closure.
- Desktop dependency notices regenerated; `generate_notices.py --check` passes.
- `git diff --check` passes.

### Incomplete checks and limitations

- Python packaging tests: three passed; the version-formatting test's second
  temporary executable was blocked by Windows Application Control (WinError
  4551). No policy was disabled. This is not recorded as a passing check.
- Real cloud-provider transfers through the desktop window, Windows Credential
  Manager end-to-end desktop interaction, and large-file WebView2 staging have
  not been validated. Existing backend tests are evidence for the reused engine,
  not complete coverage of every WebView2 transport condition.
- Windows ARM64 was exercised natively. The packaged x64 executable ran under
  x64 emulation on Windows ARM64. These checks did not cover native x64 hardware.
- Race-detector checks were not run locally; the existing x64 CI job retains
  its race checks. Updated CI has not been executed remotely in this task.
- macOS desktop integration, native OS file dialogs, installers and signing
  remain future work. Existing browser releases and packaging remain available.
- No independent merge reviews were requested or performed; the repository's
  two-agent review gate must be satisfied before any future merge.

### Additional x64 emulation check — 2026-10-16

- Rebuilt `harbor-desktop-amd64.exe` with Go 1.26.9 windows/amd64 and Wails
  v2.15.0. Confirmed the executable's PE machine is `0x8664` (AMD64) while the
  host OS reports ARM64.
- The packaged x64 application opened a visible native window titled Harbor
  against a fresh disposable SQLite database. WebView2 initialized successfully.
  Closing the window normally returned process exit code 0.
- The separate x64 Go WebView2 integration test runner was blocked by Windows
  Application Control (WinError 4551) on both the initial run and an unchanged
  retry. No security settings were modified. Therefore profile/transfer API,
  dialog interaction and upload/download integrity through an x64 WebView2
  host are **not verified**. The earlier ARM64 smoke results cannot establish
  those x64 behaviors.
- The smoke test now checks exact decoded upload bytes, including decoding AWS
  chunked request bodies when present, rather than searching for a substring.
  This strengthened assertion has not yet executed successfully under x64.
- The user closed the ARM64 app. The final x64 inspection launch uses disposable
  settings and leaves only that x64 instance running; real profiles and transfers
  are not accessed by these checks.
