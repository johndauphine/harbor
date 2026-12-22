# Harbor S3 Browser

Harbor is a standalone Go application for browsing S3 buckets, searching by prefix, and transferring files in the background. It saves connection profiles, keeps credentials in your operating system's vault, and supports progress tracking, cancellation, and retry for uploads and downloads.

[Harbor v1.2.0](https://github.com/johndauphine/harbor/releases/tag/v1.2.0) includes the **stable Windows desktop edition** for ARM64 and x64. The browser edition runs on Windows ARM64 and x64, Apple silicon Macs, and Linux x64. Both editions use the same workspace. The browser edition serves it on loopback only.

All downloads are unsigned. The Mac executable is not notarized. Keep backups and verify behavior with disposable files before using important data. Harbor has not been assessed for regulated federal use.

## Downloads

| Platform | Browser edition | Windows desktop edition |
| --- | --- | --- |
| Windows 11 ARM64 | [Browser ZIP](https://github.com/johndauphine/harbor/releases/download/v1.2.0/harbor-v1.2.0-windows-arm64.zip) | [Desktop ZIP](https://github.com/johndauphine/harbor/releases/download/v1.2.0/harbor-v1.2.0-desktop-windows-arm64.zip) |
| Windows 11 Intel or AMD x64 | [Browser ZIP](https://github.com/johndauphine/harbor/releases/download/v1.2.0/harbor-v1.2.0-windows-amd64.zip) | [Desktop ZIP](https://github.com/johndauphine/harbor/releases/download/v1.2.0/harbor-v1.2.0-desktop-windows-amd64.zip) |
| Apple silicon Mac | [Browser tar.gz](https://github.com/johndauphine/harbor/releases/download/v1.2.0/harbor-v1.2.0-darwin-arm64.tar.gz) | — |
| Linux x64 | [Browser tar.gz](https://github.com/johndauphine/harbor/releases/download/v1.2.0/harbor-v1.2.0-linux-amd64.tar.gz) | — |

If you're upgrading, [finish pending transfers and back up your settings](UPGRADE.md) first. The two editions share the default settings database. Close one before opening the other with the same database.

Verify the archive against [SHA256SUMS](https://github.com/johndauphine/harbor/releases/download/v1.2.0/SHA256SUMS), extract it into a new folder and follow `README.txt`. See [platform checks](RELEASE.md#candidate-platform-scope) for native testing, emulation and remaining limitations.

## Windows desktop edition

Install the Microsoft Edge WebView2 Runtime if needed, then open `harbor-desktop.exe` from the extracted desktop ZIP.

Harbor opens in its own window with standard Windows controls. On first launch it fits the window to the usable desktop. Closing Harbor normally saves the position, size, and maximized state in the selected settings database. On the next launch Harbor adjusts the saved bounds to keep the title bar within reach. A minimized window reopens at its normal size.

Both v1.2.0 editions support [folder transfers, upload review, Open and Tasks controls](docs/basic-transfer-workspace.md). To continue stopped work in the other edition, close Harbor and reopen the same database with the matching version. Finish or cancel recoverable transfers before switching to an older release.

## Linux x64 support

Linux builds target **x86-64 / AMD64**. Linux ARM64 is not currently packaged. Linux support was added after the initial v0.1.0 beta; that release does not contain a Linux asset. The [GitHub Actions workflow](https://github.com/johndauphine/harbor/actions/workflows/ci.yml) produces Linux development archives when its checks pass.

### Runtime requirements

- A Linux x64 system and a current local web browser. Distribution-specific desktop compatibility has not yet been fully validated.
- A user D-Bus session and a running Secret Service provider with an unlocked **login** collection, such as GNOME Keyring, for saving and retrieving credentials. Run Harbor as your desktop user, not with `sudo`.
- System CA certificates for verified HTTPS connections to S3-compatible storage.
- `xdg-open` (commonly supplied by `xdg-utils`) for automatic browser opening. It is optional: use `--no-browser` and open the printed URL manually.
- Writable home/cache directories and sufficient free disk space for transfer staging; uploads are currently limited to 5 GiB.

The packaged executable does not require Go, Node.js, Wails, or WebView2. A headless system without a user keyring cannot save credentials. `--no-browser` only disables browser launching; it does not remove the keyring requirement or enable remote access. Harbor provides no plaintext credential fallback.

### Install and run

Download the Linux `.tar.gz` archive and its matching `SHA256SUMS`. In the download directory, verify the archive with `sha256sum --ignore-missing -c SHA256SUMS` and confirm that the Linux archive reports `OK`. Extract it into a new folder using your archive manager; the archive preserves executable permissions. Open a terminal in that folder and run:

```sh
./harbor
```

Harbor opens the default browser. If that fails, open the printed session URL on the same computer, or start with `./harbor --no-browser`. Keep the session URL private. Stop Harbor with Ctrl+C; closing the browser tab does not stop it.

Settings default to `~/.harbor/profiles.db`; `--db /chosen/path/profiles.db` selects another location. Credentials remain in the Secret Service keyring. See [upgrade instructions](UPGRADE.md) before moving or restoring settings.

### Validation and troubleshooting

The v1.2.0 Linux archive passed checksum verification, extraction, version checks, isolated startup, embedded-page loading and shutdown on a native Linux x64 runner. Full interactive Linux desktop behavior, automatic browser opening, and real Secret Service credential integration have not yet been verified.

If credential saving fails, check that Harbor runs in your logged-in desktop session and that the Secret Service login keyring is available and unlocked. If automatic browser opening fails, use the printed URL on the same machine.

## Development

### Windows desktop development

The Windows desktop edition uses Wails v2.15.0. To build from PowerShell, put Go 1.26.12 or newer on PATH.

```powershell
go run github.com/wailsapp/wails/v2/cmd/wails@v2.15.0 build -platform windows/arm64 -tags desktop -s -skipbindings -webview2 error
.\build\bin\harbor-desktop.exe
```

Use `windows/amd64` for x64. The build embeds JavaScript and CSS and skips npm
and binding generation. NSIS and UPX are optional and unused. This command
uses the development defaults in `wails.json`, including the placeholder Windows
version `0.0.0`. The published v1.2.0 desktop executables report `1.2.0` in
Windows file properties.

The desktop window serves assets and the existing API through Wails' private
WebView transport, without a TCP listener or browser session URL. Profiles,
Windows Credential Manager entries, SQLite transfer recovery and tuning retain
their existing locations and behavior. Closing the window cancels active work
and waits up to 30 seconds for shutdown and journal persistence; interrupted
transfers can be reviewed and retried after restart. The same database lock
prevents browser and desktop instances from opening one store simultaneously.
Windows Desktop uses Windows dialogs to choose uploads, download destinations and a custom CA file.
The browser keeps Harbor’s local chooser. Both editions share the upload review,
destination review, replacement decisions and new folders. Go stages the
selected files on the computer running Harbor.

`--db` and `--no-auto-tuning` apply to desktop launches. `--no-browser` selects
loopback server mode. `--port` applies only to that mode. By default,
`go run .` starts the browser edition. See the [release guide](RELEASE.md)
for the separate browser and desktop packaging steps.

Run `go test -tags desktop,production ./...` for desktop regressions. An opt-in
Windows smoke test opens and closes a real WebView2 window using a temporary
database and an in-memory credential vault, verifies profile/transfer API calls,
opens the connection dialog, and uploads/downloads synthetic bytes against a
local HTTPS storage fixture:

```powershell
$env:HARBOR_DESKTOP_TEST = '1'
go test -tags desktop,production -run '^TestDesktopWindowSmoke$' -v -timeout 60s .
Remove-Item Env:HARBOR_DESKTOP_TEST
```

The [v1.2.0 release checks](RELEASE.md#candidate-platform-scope) cover the
packaged Windows applications. The ARM64 desktop ZIP passed a full picker
and Explorer round trip against disposable local MinIO. The x64 ZIP passed
the same test under x64 emulation on Windows 11 ARM64. On native Windows
Server 2025 x64 the picker test timed out at the final Explorer selection.
See the [earlier Windows checks](docs/windows-desktop-validation.md) and
[folder upload investigation](docs/windows-folder-upload-fix.md) for the
development builds and limitations of the hotspot tests.

### Browser development

Use Go 1.26.12 or newer as required by `go.mod`. Run `go test ./...` then `go run .`. Harbor opens your default browser automatically. The session URL is also printed as a fallback; keep it private. Use `--no-browser` for unattended startup or to open the URL yourself. Stop with Ctrl+C. Browser builds do not require Node, WebView2, or a separate server; Wails is compiled only for Windows builds with the `desktop` tag.

Build: `go build -o harbor .`. Cross-build Windows with `GOOS=windows GOARCH=arm64 go build -o harbor.exe .` (or `amd64`).

## Workspace UI

Choose a saved connection in the left pane or under **Accounts**. The bucket list appears on the left. Select a bucket to see files on the right. Use the pencil beside the breadcrumbs to enter an exact path, or the magnifying glass to find names by prefix. A highlighted search button marks an active filter. Use Clear to remove it. Upload, Download, Open, Delete, New Folder and Refresh sit below the file list. Menu commands open the same review dialogs as their toolbar counterparts.

For a private HTTPS endpoint, use **Custom CA file** in the connection form. Enter the absolute local path to a PEM certificate bundle of up to 16 MiB, or choose **Browse…** in Windows Desktop. Picking a file only fills the path. Review it before choosing **Save connection**. Harbor checks the certificate when connecting. If a saved path is unreadable or contains no PEM certificates, edit the connection and correct it. This setting leaves Windows trust settings unchanged.

Click a file or folder once to select it. Double-click a folder or press **Enter** to browse it. Use **Backspace**, the **..** row or the Up button to return. Hold **Ctrl** while clicking to toggle individual entries or **Shift** to select a range. **Ctrl+A** selects all loaded rows, including folders. Right-click within a selection to act on the whole group or outside it to target a single row. Right-click the empty list area to clear the selection. See [Basic transfer controls](docs/basic-transfer-workspace.md) for shortcut, menu and platform details.

Select a single file and use **Open**, double-click it or press **Enter**. Harbor downloads a temporary copy and asks the system to open it in its default application. Changes stay on this computer. Use **Save As** in the other application to keep edits, then review and upload them separately. Use **Download** to choose a permanent destination or save a file that Harbor cannot open automatically. Only open content you trust.

Drag either divider to resize the bucket or bottom pane. Use **View** to hide or restore panes and reset their sizes. **F8** toggles the bottom pane. Pane settings are saved for the current local address.

The bottom pane and **View** menu list **Tasks**, **Permissions**, **Headers**, **Tags**, **Properties**, **Preview**, **Versions** and **Event log**. Use the arrow keys on the tab strip to switch views. The object tabs are read-only and follow the current selection. **Properties** shows the full key, size, bucket, ETag and storage class of a selected object. In Properties and the delete review, colored brackets mark the boundaries of keys with leading, trailing or repeated spaces. Copying the key preserves its original text. Preview displays text or a supported image. Event log shows transfer changes and Open results for this session.

Use **View → Appearance** to choose System, Light or Dark. System follows the operating system's appearance. The preference is saved in this browser for the current local address, so a new port may start in System mode. Transfer tuning is under **Tools → Transfer performance**.

Use **Upload → Upload files** or **Upload → Upload folders**. In the review dialog, add more files or folders, drop items, or remove unwanted entries. Check the exact `s3://` destination and the overwrite notice before choosing **Upload**. Uploads retain the selected top folder and nested paths, including zero-byte files. Harbor creates missing directory markers without replacing existing markers. The in-app chooser includes empty directories. A drag source must expose directory entries for empty directories to survive. The batch limit is 1,000 entries counting files and empty directories, with a 5 GiB limit per file. Duplicate destination paths and oversized files are rejected before upload. The draft stays bound to the reviewed connection, bucket and prefix.

Files are prepared one at a time and then appear in **Tasks** for remote progress, cancellation and retry. **Stop after this file** finishes preparing the current file and leaves later files unqueued; already queued transfers continue. Preparation failures stay in the review table, and retrying the remaining selection does not resend successfully queued files. Cancelling an unsubmitted selection uploads nothing. Browser-selected files must finish preparation before the tab closes; after queuing, Harbor owns a private staged copy for interruption recovery.

The **Tasks** filters are **Running**, **Queued**, **Stopped**, **Failed** and **All**. **View → Transfer history** shows completed and cancelled transfers and saved paths. New work or a new problem reveals Tasks. Routine polling respects an intentional collapse and preserves focused controls. Speed estimates expire after five seconds without progress samples. Rows identify the connection, bucket, full key, direction, real byte progress and recovery warnings. Large uploads count parts acknowledged by storage. Smaller uploads count source reads. A full counter remains “Awaiting confirmation” until storage confirms completion.

**Stop All** stops transfers currently running or queued across connections. **Start All** restarts stopped tasks, reusing verified multipart or download ranges when available. Stopped tasks can be started after restarting Harbor. Failed tasks have a separate **Retry** action. **Cancel All** asks for confirmation and cancels the reviewed running, queued and stopped transfers. Completed files and objects stay in place.

## Verification

`go test -race ./...` and `go vet ./...` pass. Regression coverage includes local TLS transfers, cancel/retry attempt isolation, shutdown draining and timeout behavior, credential save failures and interrupted-save recovery, private credential references, browser request boundaries, and endpoint/redirect protections. `node --test tests/*.test.cjs` covers browser behavior, including native Chromium form activation, connection cleanup warnings and appearance persistence/system changes.

Opt-in AWS performance diagnostics on macOS: `HARBOR_AWS_PERFORMANCE=1 go test -v -timeout 120m -run '^TestAWSLargeFilePerformance$' .`. This uses the saved `aws-s3` connection (override with `HARBOR_PERFORMANCE_CONNECTION`), creates a randomly named disposable bucket, and reads credentials from the existing Keychain reference without changing user profiles. It generates non-compressible data and runs three upload/download round trips at 100 MiB, 1 GiB and 5 GiB, followed by 1 GiB interruption/retry checks near 10%, 50% and 90%. Reports, CPU and heap profiles go to the ignored `dist/aws-performance/` directory (override with `HARBOR_PERFORMANCE_REPORT`). It uses real AWS requests and bandwidth; run without race instrumentation for performance measurements. Download checksums are verified independently. Only the test's bucket and generated objects are cleaned up.

Controlled SDK experiments can be run separately with `HARBOR_AWS_TUNING=1 go test -v -timeout 120m -run '^TestAWSUploadTuning$' .`. They compare buffered and seekable uploads, larger multipart settings, and one/four/eight-stream downloads using rotated three-trial ordering. Download ranges are pinned to a single ETag, exact range responses are checked, and assembled files are verified by SHA-256. These experiments do not change Harbor's production transfer implementation. Set `HARBOR_TUNING_DOWNLOAD_ONLY=1` to focus on parallel-download comparisons. Run them after the baseline, without competing transfers, so the results remain comparable. The baseline includes Harbor's local upload endpoint, journal, remote transfer, download sync and destination publication; browser file-reading overhead is outside these measurements.

On 2026-10-15, real AWS S3 measurements from this Mac to us-east-1 completed all three upload/download round trips at 100 MiB, 1 GiB and 5 GiB, plus six 1 GiB interruption/retry checks near 10%, 50% and 90%. Every completed download matched the source SHA-256. Median upload/download throughput was 36.6/58.2 MiB/s at 100 MiB, 41.7/30.2 MiB/s at 1 GiB, and 45.7/26.0 MiB/s at 5 GiB. Median server-side upload staging at 5 GiB was 2.24 seconds out of 112.05 seconds total, and peak Go heap was about 70 MiB. A separate rotated three-trial 1 GiB experiment measured median download rates of 30.7 MiB/s with one stream, 62.5 with four, and 79.5 with eight, about 2.59× the single-stream median. Peak Go heap in that control was 4.5/5.0/5.6 MiB respectively. All assembled range downloads matched SHA-256, and both disposable buckets were removed. These baseline results motivated the production changes described below; they do not establish performance in Safari, on other Macs, regions or network connections. Upload buffering/multipart-tuning experiments are available but were not run in this baseline pass. The original interruption trials used explicit Cancel followed by a full restart.

Large-transfer recovery checks: `HARBOR_MINIO_BINARY=/path/to/minio go test -race -v -run '^TestMinIOCheckpointProcessRecovery$|^TestMinIOUploadCheckpointFailures$' .`. These disposable real MinIO tests cover 64–96 MiB files, abrupt and graceful Harbor process stops during uploads and downloads, explicit cancellation, persistent network failures, expired uploads, changed remote parts, changed staged sources, lost completion responses, and failed cancellation cleanup. Successful recovery verifies complete file contents and absence of owned incomplete uploads. Synthetic TLS tests additionally cover malformed or ignored ranges, changed object identity, corrupt local checkpoints, publication recovery and the shared request limit.

Opt-in production AWS verification: `HARBOR_AWS_OPTIMIZED=1 go test -v -timeout 30m -run '^TestAWSOptimizedTransfers$' .`. It uses a dedicated disposable bucket and isolated journal, runs three 1 GiB upload/download trials plus one 5 GiB round trip, verifies SHA-256, and stops/reconstructs Harbor during both upload and download before retrying. Reports are saved under ignored `dist/aws-optimized/`. It reads the existing AWS credential reference without altering user profiles. Large uploads keep seek support to avoid multipart read buffering; durable local staging remains in place. Recovery is explicit through Retry; it does not automatically start network transfers on application launch.

The production follow-up on 2026-10-15 passed all AWS checksums: three 1 GiB trials measured median upload/download throughput of 45.6/85.5 MiB/s, versus the earlier 41.7/30.2 baseline. One 5 GiB trial measured 45.6/101.6 MiB/s, versus the earlier three-trial baseline medians of 45.7/26.0. The single large follow-up is a check, not a repeatability claim; network conditions varied between runs. Peak measured Go heap at 5 GiB was 7.6 MiB upload and 7.2 MiB download, compared with about 70 MiB for the earlier upload implementation. Stopping/reconstructing Harbor during actual AWS transfers reused 515 MiB of uploaded parts and 400 MiB of downloaded ranges on explicit Retry; the recovered 1 GiB round trip matched SHA-256. The dedicated AWS verification bucket was deleted. Native local-file staging was used in the follow-up, while the baseline used Harbor’s local HTTP upload endpoint; browser overhead and total resident memory were excluded. Generate the combined local report with `python3 scripts/summarize_transfer_performance.py dist/aws-performance dist/aws-optimized`.

Upload tuning diagnostics: `HARBOR_AWS_TUNING=1 HARBOR_TUNING_UPLOAD_ONLY=1 HARBOR_TUNING_SIZE_MIB=512 HARBOR_PERFORMANCE_REPORT=dist/aws-upload-tuning go test -v -timeout 30m -run '^TestAWSUploadTuning$' .` compares 5 MiB/five workers, 5 MiB/eight workers, 16 MiB/eight workers and 32 MiB/eight workers with three rotated trials. Every remote object is downloaded and SHA-256 verified outside upload timing. `HARBOR_AWS_UPLOAD_ENGINE=1 HARBOR_UPLOAD_PART_MIB=16 go test -v -timeout 30m -run '^TestAWSUploadEngineTuning$' .` then compares the actual journaled engine, including staging and source hashing, with three 1 GiB trials per configuration and one 5 GiB candidate check. `HARBOR_AWS_UPLOAD_RECOVERY=1 go test -v -timeout 10m -run '^TestAWSTunedUploadRecovery$' .` verifies the tuned production defaults across an actual AWS app shutdown/reconstruction and Retry. These opt-in tests use temporary buckets, isolated journals and the existing AWS credential reference. Generate the combined report with `python3 scripts/summarize_upload_tuning.py`.

On 2026-10-16, the upload screening completed all twelve checksum-verified 512 MiB trials. Median throughput was 44.9 MiB/s with 5 MiB parts/five workers, 61.3 with 5 MiB/eight, 77.9 with 16 MiB/eight, and 76.8 with 32 MiB/eight. Six rotated 1 GiB trials through the actual journaled upload engine then measured median 47.6 MiB/s for the earlier settings and 90.1 for 16 MiB/eight workers, about 1.89× throughput including staging, source hashing and checkpoint writes. The one 5 GiB tuned check reached 98.2 MiB/s in 52.12 seconds with 2.29 seconds staging and about 8.1 MiB peak Go heap; this is a single scale check, not repeated large-file evidence. All remote objects matched SHA-256. A tuned AWS shutdown/reconstruction trial reused 512 MiB on Retry and verified the complete 1 GiB object. New large uploads now use 16 MiB parts and eight workers within the then-existing shared eight-request budget; older 5 MiB checkpoints retain their part size. Those measurements established the fixed defaults used as the starting point for the adaptive framework below. Browser overhead and total resident memory were not measured, and network conditions can vary.

On 2026-10-15, separate installed Chrome 155.0.8059.84 and Safari 27.0.1 browsers on macOS passed connection/bucket browsing, folder navigation, prefix search, file selection, uploads and downloads against disposable real MinIO storage. Chrome recovered a cancelled upload held before storage confirmation; Safari recovered a cancelled download held at 512 KiB. Both used visible Retry controls, and all 32 MiB uploads/downloads matched the source SHA-256. Both browsers retained Dark after reload and switched to Light; Chrome also verified System selection, the folder confirmation's exact trailing-slash guard, and safe preview cancellation. Single-file delete reviews opened with Cancel focused in both browsers; destructive execution was not repeated in this cross-browser pass. A follow-up Safari run completed non-empty bucket preview, exact-name confirmation guards, keyboard access to folder controls, the folder trailing-slash confirmation guard, and safe cancellation of both previews. Full-size Light/System and Dark views were inspected after restoring Safari's full-screen window; the earlier native capture failure was resolved. Screenshots and the detailed local run record are in the ignored `dist/cross-browser/` directory.

The preceding build passed live Edge checks in Windows 11 ARM under Parallels for both ARM64 and emulated AMD64 executables, with byte-identical uploads/downloads using isolated HTTPS fixtures. The latest Go regression suite also passed inside that VM for ARM64 and emulated AMD64, including credential consistency, cancellation/retry, shutdown, and process locking. Opt-in tests requiring the separate live MinIO server were skipped; the suite used synthetic local fixtures. These checks do not establish native x64 coverage, and the latest backend revision has not repeated the full interactive browser checklist.

## Automatic transfer tuning

Automatic tuning is the default. It starts at the proven eight-data-request budget and reduces activity for resource pressure or provider throttling. After conditions stabilize, it cautiously tests recovery toward eight. The common budget includes small and large uploads and downloads; two separate control slots keep browsing and multipart cleanup available. Upload part sizes and download range sizes remain unchanged.

Open **Tools → Transfer performance** to choose **Automatic**, **Fixed** (disable adaptation), or **Observe** (suggest changes while using fixed settings). The preference survives restart. Launch with `harbor --no-auto-tuning` to force Fixed for that session; it overrides the saved preference and disables the selector until Harbor restarts without the option. It does not overwrite the saved preference. Learning is in memory and resets at launch; transfer checkpoints remain durable.

Large checkpointed parts and ranges count useful bytes after validation and checkpoint persistence; small transfers count after successful SDK completion or file publication. Throttling feedback is scoped to a connection and direction, so one provider's throttling does not directly reduce another provider's allowance. CPU, available-memory where supported, Go heap and cache-volume free space can lower the ceiling. Unknown measurements are not treated as exhausted resources. On this Mac, installed RAM is detected but available RAM is unknown. Resource sensing does not measure total resident memory, container limits, or free space on the selected download destination.

Admission is fair among the active transfers, with at most eight active transfers and two preparation operations. A ninth transfer waits for an active transfer to finish; fairness across the entire pending queue is deferred. Automatic tuning stays within the tested one-to-eight request range and is not a guarantee of higher throughput. See [the design and rollout record](docs/auto-tuning-investigation.md) and [validation results](docs/adaptive-tuning-validation.md).

Run the adaptive comparison on macOS with `HARBOR_AWS_ADAPTIVE=1 go test -v -timeout 20m -run '^TestAWSAdaptiveTuning$' .`. It compares Automatic and Observe in three rotated 1 GiB round trips through the actual journaled engine, verifies SHA-256, and removes only its disposable bucket and generated objects. Reports go under ignored `dist/aws-adaptive/`; override with `HARBOR_ADAPTIVE_REPORT`. Run without competing transfers or race instrumentation when measuring throughput. `HARBOR_MINIO_BINARY=/path/to/minio go test -race -run '^TestMinIOAdaptive' .` exercises interrupted automatic-mode transfers and verified checkpoint recovery.

Mixed slow-link regressions use disposable local MinIO instances: `HARBOR_MINIO_BINARY=/path/to/minio HARBOR_ADAPTIVE_MIXED_MINIO=1 HARBOR_ADAPTIVE_SLOW_MINIO=1 go test -race -v -count=1 -timeout 10m -run '^TestMinIOAdaptive(MixedTransfers|SlowPartContinuity)$' .`. The mixed case runs three distinct 1 GiB uploads and three distinct 128 MiB downloads at 4 MiB/s per request, injects provider throttling and transfer interruptions, and checks adaptive recovery and SHA-256. The slow-part case holds real upload requests for 32 seconds to distinguish active work from idle time. Both use isolated profiles, credentials, databases and storage; they do not target saved user connections. See [mixed-transfer validation](docs/adaptive-mixed-validation.md) for outcomes and limits.

## Current limits

- Upload staging is limited to 5 GiB and uses disk space. Transfer history, retryable staged uploads, and chosen download destinations survive shutdown and restart. Staging is kept in a private `<database>.transfers` directory beside the settings database; successful uploads remove their staged data.
- Interrupted transfers return as failed (or cancelled after orderly shutdown), with Retry available. Journaled transfers of at least 64 MiB retain verified checkpoints after network failure, shutdown or abrupt termination. Downloads use 40 MiB ranges with at most eight active data requests across transfers; new large uploads use eight workers and 16 MiB parts and share that request budget. Existing upload checkpoints keep their recorded part size, including earlier 5 MiB parts. Retry rehashes saved download ranges and the staged upload source, validates remote identity or acknowledged multipart parts, and fetches only missing or invalid data. Explicit Cancel discards progress and aborts owned multipart uploads; a later Retry starts fresh. Smaller transfers and providers that ignore byte ranges use the original restart path. Startup preserves owned checkpoints and removes recorded nonresumable partials and unreferenced cache files.
- New transfers retain the connection identity reviewed when queued, including the private credential revision. Changing endpoint, region, addressing, trust-file path, or credentials prevents queued/recovered work from using the changed connection. Refresh and review the destination again. Journals from older builds without an identity cannot safely resume payload; Retry only cleans their recorded partial files and exact multipart IDs. See [upgrade and cleanup details](UPGRADE.md#transfer-recovery-after-upgrading).
- Storage attempts start their timeout after scheduler admission. Control requests have a 30-second limit; upload/download bodies fail after 60 seconds without positive byte progress, and multipart completion allows the provider's keepalive bytes. These attempt failures remain eligible for normal SDK retry. Saved-download verification observes cancellation and shares the two-operation preparation limit.
- The executable enforces one process per profile database using an OS-backed lock. Close older Harbor binaries before upgrading because they do not honor this lock. Use a trusted local filesystem; network-share locking is not verified, and hard-linked configuration databases are rejected.
- Autocomplete loads matches in pages. Tab only infers a shared or unique completion once the matching pages are complete; explicitly highlighting a result still works immediately.
- Public artifacts are unsigned until publisher signing is configured. Mac notarization and Windows publisher signing are not yet complete. No automatic self-update is implemented.
- Do not infer FedRAMP compliance from these application-level safeguards.

## Security scope

The server binds only to 127.0.0.1 and requires a random session token for API requests, checks Host and Origin, and serves bundled assets with a restrictive content security policy. Storage endpoints require HTTPS with certificate validation, and redirects are rejected. Custom endpoints come only from the saved Harbor connection; ambient AWS endpoint overrides are ignored. Proxy and system trust configuration still require operator review. Credentials use macOS Keychain or Windows Credential Manager through go-keyring; SQLite stores connection metadata only. Credentials are not stored in SQLite.

Harbor assumes a patched OS and browser, disk encryption, a protected user account and approved storage endpoints. The [release checks](RELEASE.md#candidate-platform-scope) cover specific platforms and storage configurations. FedRAMP High compliance and cryptographic configuration remain unverified.

Independent implementation inspired by familiar S3 file-manager layouts. No code or assets copied from CS Browser, brows3, BucketDock, or Cyberduck.

## Configuration location

Default: `.harbor/profiles.db` under the current user home directory on both macOS and Windows. Override with `--db /chosen/path/profiles.db`. No YAML bootstrap file is required. Credentials remain in the OS vault; the internal vault service name is retained for compatibility.

## Local MinIO compatibility test

Verified against official MinIO release `RELEASE.2025-10-15T17-29-55Z`, built with `CGO_ENABLED=0` on Apple Silicon. A local HTTPS endpoint with a private test CA passed bucket listing, folder-marker creation and overwrite protection, multipart upload (6.75 MB), folder browsing, and byte-identical download. The SDK emitted a multipart-checksum validation warning; the test independently compared all downloaded bytes.

An opt-in test is available: `HARBOR_MINIO_TEST=1 go test -race -run TestLocalMinIOIntegration -v .`. It requires a saved `MinIO Local` connection pointing to `https://127.0.0.1:59000`, path-style addressing, and its CA certificate. It creates a uniquely named test bucket and retains sample objects for manual browsing. It does not target AWS profiles.

For isolated transfer-interruption checks against a real local MinIO executable, run:

```sh
HARBOR_MINIO_BINARY=/absolute/path/to/minio go test -race -count=1 -run '^TestMinIOResilience' -v -timeout 8m .
```

This suite starts disposable MinIO instances with synthetic credentials and temporary storage. A local HTTPS proxy injects dropped multipart connections, truncated downloads and network outages while MinIO handles the actual S3 requests. It checks automatic upload-part retry, upload/download cancellation, MinIO process restart, graceful Harbor shutdown, abrupt Harbor worker termination, and reopening Harbor while storage is still unreachable. Worker processes use Harbor's server, locking, transfer engine and journal with a test credential provider; they do not access the user's credential vault. Each recovered transfer is explicitly retried and checked against the original 17 MiB payload. Tests also verify protection of existing destination files, retention of retryable upload staging, removal of partial downloads, and cleanup of exact owned multipart uploads. These 17 MiB cases exercise the small-transfer restart path. The separate checkpoint suite exercises large-transfer resume, described below.

On 2026-10-15, browser UI checks on macOS 27.0.1 ARM64 also passed against disposable real MinIO storage using the actual Harbor executable and macOS Keychain. A 32 MiB upload recovered through the visible Retry button after a network outage; a download recovered after graceful application shutdown; and uploads and downloads recovered after abrupt application termination. Reopening after the upload crash while storage remained offline preserved the interrupted-transfer message, pending-cleanup warning and Retry control. Uploads used Harbor's file picker, downloads used its Save dialog, and all recovery actions used browser controls. SHA-256 checks matched the source after recovery, existing destination files survived interruption, and owned multipart uploads and partial download files were removed. These local checks do not establish WAN or arbitrary provider behavior.

## Creating buckets

Choose a connection, then choose **New bucket** in the sidebar or the **Buckets** menu. The dialog shows the exact connection and region, validates general purpose S3 bucket names, and creates the bucket only after you choose **Create bucket**. The new bucket opens automatically when it appears in the refreshed list, unless you have already navigated elsewhere. Provider errors stay in the dialog. Cancel and Escape make no changes.

Creation uses the saved connection’s region and the provider’s default bucket settings; Harbor does not set an ACL or enable public access. Harbor checks availability first and refuses existing buckets or inconclusive checks (including access denied), avoiding AWS’s legacy us-east-1 behavior for existing buckets. Your credentials need permission to check availability and create the bucket. An uncertain creation response is not automatically retried; refresh the bucket list first. Account regional namespaces and directory buckets are not supported by this dialog.

## Deleting files, folders and buckets

Select files and use Delete to review their exact bucket and keys. The S3-console-style review shows a warning, specified objects table and typed confirmation. Type `delete` for single or multiple files before choosing **Delete objects**. Each file retains the ETag preflight and conditional delete safeguards. Normal file deletion follows the bucket's versioning and retention rules, so it can create a delete marker rather than permanently removing older versions. Successful deletions remain reported even when refreshing the listing fails; only failed files remain selected.

Choose the red **Delete folder** icon beside a folder name to review its exact prefix and nested contents. Use the bucket's action menu to review deletion of a bucket and its contents. The review dialog shows the connection, exact scope, object/version/delete-marker counts, unfinished multipart uploads, total object-version bytes and a sample of keys. Recursive folder and bucket deletion permanently removes reviewed versions and delete markers and aborts reviewed unfinished uploads. Type `permanently delete` for a folder, or the exact bucket name for a bucket, to enable deletion. The exact folder prefix, including its trailing slash, stays visible in the review and remains bound to the server-side plan. A similarly named sibling prefix is outside the operation. The bucket itself is deleted only after its reviewed contents are removed and remaining contents have been checked.

Deletion plans are single-use, expire after ten minutes, and are discarded when Harbor stops. Harbor enumerates every page before offering confirmation and rechecks the snapshot before mutation; changed contents require a fresh review. The safety limit is 10,000 planned operations per preview, including versions, markers and unfinished uploads. Larger scopes are refused without deleting anything; choose smaller folders. Overlapping Harbor transfers and storage changes block deletion, and the connection cannot be edited or removed during an active deletion. The status screen stays open after completion, reports committed progress and individual errors, and prevents resubmission of the same operation; **Review remaining** creates a fresh preview and requires confirmation again. Interrupted deletion is never resumed automatically. A lost execution response is shown as an uncertain result, with a fresh review required before another attempt.

Storage permissions, retention, legal holds and MFA-delete rules remain enforced by the provider; Harbor does not bypass them. Full version and multipart listing permissions are needed to build a complete preview. Recursive deletion of null-version objects also requires reading the bucket versioning status. Current versions and delete markers are retained when older content cannot be removed, avoiding accidental exposure of retained history. Never-versioned objects use conditional DELETE without a version ID; immutable versions use their exact version ID without an If-Match header. AWS rejects combining those parameters. Mutable null versions in enabled or suspended buckets, noncurrent null versions, and null-version delete markers cannot be purged conditionally and are preserved with a specific error; use the provider's storage console for those cases. Providers that ignore conditional DeleteObject requests, including the tested MinIO release, cannot prevent an external replacement between the ETag preflight and deletion. Use storage-side access controls when concurrent writers must be excluded.

On 2026-10-15, browser checks against disposable real MinIO storage passed single-file, multiple-file, nested-folder and non-empty versioned-bucket deletion. The bucket contained historical versions, a delete marker and an unfinished multipart upload; all were removed after exact confirmation. Cancelling a preview made no changes, a missing folder slash kept confirmation disabled, and similarly prefixed sibling data survived folder deletion. Opt-in real-storage regressions can be repeated with `HARBOR_MINIO_BINARY=/absolute/path/to/minio go test -race -run '^TestMinIODelete' -v .`. No AWS objects were deleted during development.

## Transfer refresh

An upload that completes in the current listing refreshes it and clears the old selection. A newer selection made during the transfer or refresh survives. Manual Refresh clears selection. Downloads preserve the selection and show the saved location in **Tasks**. Sorting keeps the selected keys and lists folders first. Changes in other buckets leave the current location alone. A terminal status is reported once and failures include the error. Run `node --test tests/ui-transfers.test.cjs tests/ui-picker-submit.test.cjs` to check these rules.

On Windows Desktop, **Upload files** accepts one or more files. **Upload folders** picks one folder at a time, including nested and empty folders. Repeat **Add folder** to combine trees in the same draft. If Windows cannot open the picker, Harbor explains why it is showing its web chooser. Cancelling a picker always returns to the draft.

In the browser and web fallback, select multiple rows or choose **Select all**. Use **Open** to go inside a directory or **Add current folder** to include the displayed folder itself. Both picker flows send only metadata and selection references to the UI. Go verifies each file before and after staging, including its identity, size and modification time. Harbor excludes links, special files and device paths. Read failures during staging leave earlier queued uploads running.

On Windows Desktop, drag files, folders or both from Explorer onto the current bucket’s file list or the open upload review. Harbor checks the selection in Go and adds it to the review, including empty directories. Files over 64 MiB can follow this path without crossing the WebView2 bridge as bytes. If Windows cannot verify a drop, use **Add files** or **Add folder**. The browser edition accepts drops in its upload dialog.

## Save As

Choose **Download** for files, folders or a mixed selection. Harbor lists each selected folder across all pages before opening Save. Press **Esc** to stop listing. Use **Buckets → Download all files to…** to include the entire bucket, even when viewing a subfolder. Windows Desktop opens **Save As** for one file and **Select Folder** for a folder, batch or bucket. Review the result in Harbor. **Choose…** reopens the picker and **Save here** submits the reviewed destination. If the Windows picker is unavailable or the selection metadata exceeds 1 MiB, Harbor explains the switch to its web chooser. The browser and fallback dialog start in Downloads when available, support Home, Up and an explicit path, and allow renaming a single file. Folder downloads preserve paths relative to the current location. Unsafe or conflicting local names are rejected. Cancel before saving to leave the destination unchanged. Harbor prompts before replacing a file and keeps skipped items available for another destination.

**Tasks** shows progress, cancellation, retry and saved locations. Harbor stages a partial file under the chosen directory and publishes it after success. New files require hard-link support on the destination filesystem. A confirmed replacement uses rename.

## Upload picker

The label and arrow on **Upload** both offer **Upload files** and **Upload folders**. Use **Add files** and **Add folder** to extend the draft before uploading. Review the selected files, sizes and exact destination before choosing **Upload**. Harbor stages a private copy of each regular file (up to 5 GiB per file) before background upload. Cancellation, retry and cleanup leave the original files in place. Local file listing and upload endpoints use the same loopback, session, Host, and Origin protections as the other APIs.

## Reliability safeguards

Credential replacements are staged under a new private vault reference. SQLite commits the connection metadata and reference together, so a failed save does not overwrite the previous credentials. Existing profiles migrate when saved. A durable queue retries removal of unused vault entries after interrupted saves or locked-vault failures. If the connection change committed but cleanup failed, the UI reports that distinction; unlock the vault and restart Harbor to retry cleanup. SQLite contains references, never the credential values. Do not downgrade to an older executable after this migration without an appropriate backup/recovery plan.

Startup acquires an OS-backed lock before SQLite initialization or credential access. A second executable using the same canonical configuration path is refused. Symlink aliases resolve to the same lock; Windows also normalizes junctions and short names. Current databases also bind to their canonical location before credential access. Copies or moves to a different location are rejected; restore backups to the original location or create a new empty configuration and re-enter credentials. Legacy backups without a binding cannot be detected before their first current startup. A sidecar lock file may remain after exit, but the OS lock itself is released automatically, including after a crash. Do not delete or replace the database or lock file while Harbor is running.

Cancel/retry uses an identity per attempt. An old queued worker cannot claim a newer retry, concurrent retries cannot launch duplicate workers, and active cancellation must unwind before retry is allowed.

Shutdown closes admission, cancels active transfers and tracked API/file operations, waits for them to stop, and commits their final state. Retryable staged uploads are retained. Normal command-line shutdown handles interruption and termination signals. The server allows five seconds for request draining, then up to twenty-five seconds for remaining work; an incomplete drain reports an error and preserves potentially active files instead of racing their removal. After an abrupt exit, startup restores transfer history, preserves verified large-transfer checkpoints, and removes recorded nonresumable partial download files. Staged upload bodies are retained until a successful retry or deletion of the connection.

## General-use release status

The current release work targets ordinary S3 browsing and file transfers, not FedRAMP certification. Read [UPGRADE.md](UPGRADE.md) before replacing an older build and [RELEASE.md](RELEASE.md) for build, verification, and signing instructions. `harbor --version` prints build and toolchain information without opening settings or credentials.

CI uses the Go version in `go.mod` to verify dependencies, run tests, and check the four distribution targets for known vulnerabilities with `govulncheck`. After those checks pass, CI builds development archives with checksums. Publishing a release is a separate step.

Synthetic local HTTPS tests cover approximately 13 MB multipart uploads and 12 MB downloads with dropped connections, truncated responses, cancellation, manual retry, and automatic upload-part retry. Successful results are compared byte for byte. Interrupted downloads preserve an existing destination. Multipart initiation records the exact upload ID before sending parts. Cancellation attempts cleanup with a separate five-second deadline; startup retries recorded cleanup within a bounded budget, and Retry must finish that cleanup before starting a fresh upload. For the small-transfer cleanup path, offline servers or changed connection settings leave a visible pending-cleanup warning and retain the ID. Cleanup never lists and aborts unrelated uploads by key or prefix. Bucket lifecycle rules remain useful for the narrow crash window between remote initiation and recording its response, or for uploads created by older releases.

The hosted CI workflow passed on macOS, Windows and Linux. Release-candidate validation now includes versioned archives with checksums and extraction/startup checks. An opt-in streaming HTTPS test uploaded and downloaded 2,152,726,651 bytes in 411 parts with matching SHA-256 hashes and approximately 67 MiB sampled peak Go heap. Cancellation and a truncated response beyond 2 GiB preserved existing downloads; oversized uploads were rejected before staging. Run `HARBOR_GIB_TEST=1 go test -race -run 'Test(StreamingMultiGiBTransfers|UploadSizeLimitRejectsBeforeStaging)$' -v -timeout 20m .` to repeat it.

An isolated real macOS Keychain test passed credential save, replacement, reopen and deletion, and verified cleanup of its dummy entries. Safari 27.0.1 on macOS 27.0.1 checks against isolated HTTPS storage passed folder navigation, Tab/Enter filename completion, upload and download with byte comparisons, explicit picker confirmation, and bucket-switch selection clearing. These checks used synthetic files and credentials.

Remaining distribution work includes publisher signing and Mac notarization. Arbitrary storage-provider behavior, additional WAN environments, and recovery of arbitrary damaged OS credential vaults remain outside verified coverage. Real AWS S3 checks on this Mac cover 5 GiB transfers, as described above. See [the release guide](RELEASE.md#candidate-platform-scope) for native Windows coverage and remaining validation gaps. An unsigned package must be identified as such even after the application reaches a stable version.

Regulated federal use remains outside the current release target. This app does not confer FedRAMP authorization or establish workstation, cryptographic-validation, audit, or organizational controls.

## License

Copyright 2026 John Dauphine. Licensed under the [Apache License, Version 2.0](LICENSE). Third-party dependencies retain their own licenses.
