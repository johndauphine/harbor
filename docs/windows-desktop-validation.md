# Initial Windows desktop validation — 2026-10-16

The Windows desktop edition is stable for ARM64 and x64 as of
[Harbor v1.1.0](https://github.com/johndauphine/harbor/releases/tag/v1.1.0).
See the [Windows desktop guide](../README.md#windows-desktop-edition) for
downloads and [release guide](../RELEASE.md#candidate-platform-scope) for
current validation limits.

The results and limitations below describe the initial checks on
`codex/windows-wails` on October 16, 2026, before the desktop edition shipped.
The [October 17 investigation](windows-folder-upload-fix.md) records follow-up
tests of native pickers, large files, AWS transfers, x64 startup, and signing timing.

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
architectures rejected page-created files in the smoke test. Standalone Explorer
to packaged application drags and physical x64 hardware require separate
validation. The test-only Shell view is absent from Harbor builds.

## Design and setup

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

## Passed checks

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

## Incomplete checks and limitations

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

## Additional x64 emulation check — 2026-10-16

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
