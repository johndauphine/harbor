# Building and distributing Harbor

[Harbor v1.2.0](https://github.com/johndauphine/harbor/releases/tag/v1.2.0) ships four browser archives and two stable Windows desktop ZIPs. All six are unsigned.

The CI workflow produces **unsigned development artifacts** for the browser edition. It does not create tags, publish GitHub releases, sign executables, or submit software for notarization. A public release remains a separate, deliberate step after the checks pass.

## Local checks and builds

Use **Go 1.26.12** to match `go.mod`, CI, and the generated third-party notices. Check all four distribution targets and both Windows desktop builds for vulnerabilities before each release. Results depend on the toolchain and advisory database at the time of the scan.

Build from a known, clean Git revision. These commands use a macOS or Linux shell; race tests also require the platform's C compiler. Node 24 and Chromium are test dependencies, not application runtime dependencies.

```sh
export GOTOOLCHAIN=go1.26.12
go mod verify
go test -race -timeout 5m ./...
go vet ./...
node --test tests/*.test.cjs

go install golang.org/x/vuln/cmd/govulncheck@v1.3.0
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 govulncheck ./...
GOOS=windows GOARCH=arm64 CGO_ENABLED=0 govulncheck ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 govulncheck ./...
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 govulncheck ./...

# The Windows desktop edition also links Wails and its dependencies.
GOOS=windows GOARCH=arm64 CGO_ENABLED=0 govulncheck -tags desktop,production ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 govulncheck -tags desktop,production ./...
```

The Go bin directory must be on your PATH for `govulncheck`. Set `HARBOR_TEST_CHROMIUM` to the installed Chromium/Chrome executable to require native browser coverage. Without a detected browser, that test skips; a skipped check is not a browser pass. CI requires the browser check on Linux and native Windows x64, using Chrome or Edge with a disposable browser profile and mocked storage calls.

### Browser packages

From a clean checkout, prepare a browser candidate without creating a tag or publishing anything.

```sh
python3 scripts/package_release.py --version v0.1.0-rc.1 --output dist
```

Choose the version for the candidate being evaluated. The script rejects modified source for candidate and release labels. Developers may use `--version development-local --allow-dirty`; those archives explicitly record the modified-source state. The script builds all four targets with embedded version labels, normalizes archive timestamps/ownership/permissions, includes build metadata and a short startup guide, and writes checksums. Repeated packaging with the same source, compiler, Python/compression runtime and options is repeatable. Signing/timestamping changes the final bytes.

Each archive contains only the executable, `README.txt`, `UPGRADE.md`, `build-info.json`, Harbor's Apache 2.0 `LICENSE`, and `THIRD_PARTY_NOTICES.txt`. No settings, credentials, caches, session URLs or test data are included. `--version` reports the label, Git revision, toolchain and target.

### Windows desktop packages

Build the Windows desktop edition separately with [Wails](README.md#windows-desktop-development). The browser packaging script does not create desktop ZIPs. For v1.2.0, the ARM64 and x64 packages are `harbor-v1.2.0-desktop-windows-arm64.zip` and `harbor-v1.2.0-desktop-windows-amd64.zip`.

Use the same clean source revision and release version for both editions.

1. In the release copy of `wails.json`, set `info.productVersion` to the numeric version, such as `1.2.0` for `v1.2.0`, and replace the development comment in `info.comments` with `Harbor for Windows`. In `build/windows/info.json`, include both fixed and string values for the Windows file and product versions.
2. For each desktop build, pass the flags from `release_ldflags` in [the packaging script](scripts/package_release.py) to Wails via `-ldflags`. They set `main.version`, `main.releaseRevision`, and `main.releaseModified` for `--version`.
3. Check the executable's `--version` output and Windows file properties against `build-info.json`. Package `harbor-desktop.exe` with the same five supporting files listed above and include the WebView2 Runtime requirement in `README.txt`.

Verify the desktop window separately from the browser startup checks. Record which tests ran on native hardware and which used emulation. After packaging both editions, generate a single `SHA256SUMS` covering all six final archives.

## Preserving dependency notices

`THIRD_PARTY_NOTICES.txt` preserves the license, notice, copyright, patent and author files supplied by the actual non-test runtime imports across all four shipped targets. It includes the Go runtime/toolchain license and applicable vendored-package notices, AWS SDK/Smithy notices, and the bundled third-party notices supplied by the SQLite/libc modules. Module-wide upstream documents are kept intact; some describe optional or test-only components without implying those components are linked into Harbor.

After changing dependencies or the Go toolchain, run:

```sh
python3 scripts/generate_notices.py
python3 scripts/generate_notices.py --check
```

Review and commit the generated changes. CI and the packaging command check for stale notices; every archive must contain both Harbor's `LICENSE` and the upstream notices. This preserves the upstream attribution text and is not a claim of legal certification.

## Checksums, extraction and smoke checks

The browser packaging script produces a macOS `.tar.gz`, two Windows `.zip` files, a Linux x64 `.tar.gz`, and a browser-only `SHA256SUMS`. The tar archive preserves the macOS executable permission even when downloaded inside a GitHub Actions artifact. Extract the platform archive itself before running Harbor.

On macOS, verify the archives before extraction:

```sh
(cd dist && shasum -a 256 -c SHA256SUMS)
tar -xzf dist/harbor-v0.1.0-rc.1-darwin-arm64.tar.gz -C /path/to/empty/folder
```

On Linux, substitute `sha256sum` for `shasum -a 256`. On Windows, compare `Get-FileHash -Algorithm SHA256 .\dist\harbor-v0.1.0-rc.1-windows-amd64.zip` with the manifest, then use `Expand-Archive` to extract the ZIP into an empty folder. Checksums detect changed files; they do not authenticate the publisher when the archive and manifest come from the same untrusted source.

The native smoke checker tests browser archives. It verifies the checksum, extracts into a temporary directory, checks version and target metadata, starts Harbor with a fresh explicit database and isolated home and cache, fetches the embedded browser page, and checks graceful shutdown. It creates no storage connection and uses no cloud credentials.

```sh
python3 scripts/check_archive.py dist/harbor-v0.1.0-rc.1-darwin-arm64.tar.gz
```

Use `python scripts/check_archive.py dist\harbor-v0.1.0-rc.1-windows-amd64.zip` on Windows x64, or substitute `windows-arm64.zip` on Windows ARM. The checker deliberately requires a native architecture match; cross-compilation is not a runtime pass. CI runs this check on its native macOS ARM64 and Windows x64 runners, and runs the opt-in multi-GiB transfer test on all three test operating systems after verifying temporary disk space. Windows ARM64 archive execution remains a separate native-device check. Keep checksum files beside their archives. After future publisher signing or repackaging, regenerate checksums for the final downloadable bytes.

## Candidate platform scope

Harbor v1.2.0 uses [revision `f7663e333a82`](https://github.com/johndauphine/harbor/commit/f7663e333a82e6766d603cbd271b77066818c0cc). The [source CI run](https://github.com/johndauphine/harbor/actions/runs/51171927037) tested development builds. The [supplemental packaging run](https://github.com/johndauphine/harbor/actions/runs/51177004530) produced matching Mac, Linux and x64 Windows archives. Its extra Windows Server Explorer check timed out. Windows ARM64 checks ran on a Windows 11 26H1 device. All four browser archives passed checksum, extraction, version, isolated page load and shutdown checks on their target architectures.

| Archive | Intended platform | v1.2.0 checks and limits |
| --- | --- | --- |
| `darwin-arm64.tar.gz` | Apple silicon macOS | Native archive check. The frontend suite ran with Chrome 159.0.8154.59 on macOS 26.7.3. The binary is unsigned and unnotarized. |
| `windows-arm64.zip` | Windows 11 ARM64, browser | On Windows 11 26H1 a backed-up disposable v1.1.0 store reopened with its original vault entry. The browser server passed credential edits, upload, cancellation, retry, SHA-256 readback and deletion checks with loopback MinIO. The separate frontend suite used native Node with x64 Chrome Headless Shell 159.0.8154.112 under emulation. |
| `windows-amd64.zip` | Windows 11 x64, browser | Native archive and Chrome 159.0.8154.59 checks on Windows Server 2025 x64. |
| `desktop-windows-arm64.zip` | Windows 11 ARM64, desktop | Native pickers and a separate Explorer drag each included 96 MiB and 731 MiB files. The MinIO round trip verified seven hashes, six directory markers, 14 completed tasks and the exact Unicode selection in Explorer. |
| `desktop-windows-amd64.zip` | Windows 11 x64, desktop | The x64 ZIP passed the same full round trip under x64 emulation on Windows 11 ARM64. On [native Windows Server 2025 x64](https://github.com/johndauphine/harbor/actions/runs/51177004530/job/158061328626), file properties, version and `--no-browser` passed. The picker test reached eight completed tasks, then timed out waiting for Explorer selection. A full run of this ZIP on native Windows 11 x64 remains unverified. |
| `linux-amd64.tar.gz` | Linux x64 desktop | Native archive check and Chrome 159.0.8154.58 frontend suite on Linux x64 (kernel 7.0). Interactive desktop and Secret Service integration remain unverified. |

All 143 frontend tests passed on each platform using disposable fixtures with simulated storage. Windows tests requiring symlink privileges were skipped where the OS denied access. Both desktop packages passed their `--no-browser` checks. Keep [development ZIP results](docs/windows-desktop-validation.md) separate from the checks on published bytes.

Intel macOS and Linux ARM64 executables are not included. Linux x64 packages require an unlocked Secret Service login keyring, user D-Bus session and system CA certificates. `xdg-open` is optional when using `--no-browser`. Full interactive Linux desktop/keyring coverage is not yet established. No minimum macOS version or Windows version below Windows 11 has been established. Report x64 emulation on Windows ARM64 separately from tests on native x64 hardware. State these limits alongside each candidate.

## Release-candidate checklist

- [ ] Choose a clean source revision and candidate version; all CI jobs pass on that exact revision.
- [ ] Run module verification, race tests, vet, frontend/native-browser tests and a fresh vulnerability audit for every shipped target.
- [ ] Package the four browser archives and two Windows desktop ZIPs. Confirm the combined checksums, embedded revision and version, member list, and executable permissions. Run packaging regressions with `python3 -m unittest discover -s scripts -p 'test_*.py'`.
- [ ] Run `check_archive.py` on native macOS ARM64, Windows ARM64 and Windows x64 using the actual browser candidate downloads. Check the Windows desktop builds separately and record any limits on native testing.
- [ ] Verify browsing, navigation, file dialogs, upload/download content, cancellation/retry, credential edits, deletion safeguards and graceful shutdown in a browser on each supported platform using disposable data. Record OS/browser versions and any emulation.
- [ ] Review upgrades using a backed-up disposable configuration and ensure existing saved connections still work; confirm no test settings or credentials are packaged.
- [ ] Resolve remaining functional defects; document user-visible limitations and agreed support scope. Include the selected Apache 2.0 LICENSE file in every public archive.
- [ ] Decide whether the release is explicitly unsigned, or complete publisher signing/notarization and validate the final downloaded archives. Unsigned status is an explicit distribution limitation, not proof of application instability.
- [ ] Review release notes and final checksums, then separately approve publication. Passing this checklist does not publish or tag anything automatically.

## Publisher signing prerequisites

- **macOS:** Apple Developer membership alone is insufficient. The publisher needs a valid **Developer ID Application** signing identity and its private key, hardened-runtime signing, timestamping, and an authorized notarization workflow. The owner confirmed that the developer membership is inactive and chose explicitly unsigned distribution for v1.0.0; no valid local signing identity was available during preparation. Renewal and an appropriate identity are prerequisites for future Apple notarization. Signing and notarization must be completed and checked before describing a download as Developer ID signed or notarized. See [Apple's distribution-signing guide](https://developer.apple.com/documentation/xcode/creating-distribution-signed-code-for-the-mac/) and [notarization guide](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution).
- **Windows:** These builds have no publisher signature. Authenticode signing requires a publisher-controlled certificate/private key or an approved signing service, with timestamping and verification. Signing does not guarantee the absence of SmartScreen reputation warnings. See [Microsoft SignTool documentation](https://learn.microsoft.com/en-us/windows/win32/seccrypto/signtool).

Keep signing keys and notarization credentials out of the repository and build artifacts. No developer-account login, certificate issuance, signing-service setup or release publication is automated by this repository's current CI.
