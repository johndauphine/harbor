#Requires -Version 7.3
# Run from an interactive Windows session. Build only the checked-in revision.
[CmdletBinding()]
param([string]$MinioBinary, [switch]$Automate, [switch]$PickersOnly)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
if ($PickersOnly -and !$Automate) { throw 'Use -PickersOnly with -Automate for a partial check' }
$cpu = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture) {
    'X64'   { 'amd64' }
    'Arm64' { 'arm64' }
    default { throw 'Use Windows x64 or ARM64' }
}
if (!$IsWindows -or !(Test-Path -LiteralPath "$env:SystemRoot\explorer.exe")) {
    throw 'An interactive Windows desktop with Explorer is required'
}
$root = [System.IO.Directory]::CreateTempSubdirectory('harbor-acceptance-').FullName
Write-Host "Test output $root"
if ($MinioBinary) { $MinioBinary = (Resolve-Path -LiteralPath $MinioBinary).Path }
Push-Location "$PSScriptRoot\.."
try {
    $revision = git rev-parse HEAD
    git archive --format=zip --output="$root\source.zip" $revision
    Expand-Archive -LiteralPath "$root\source.zip" -DestinationPath "$root\src"
    Set-Location -LiteralPath "$root\src"
    if ((go env GOARCH) -ne $cpu -or (go env GOHOSTARCH) -ne $cpu) {
        throw 'Use a native installation of Go with no cross-compilation overrides'
    }
    if (!$MinioBinary) {
        # Pinned source for RELEASE.2025-10-15T17-29-55Z, built only as a local fixture.
        $mod = go mod download -json github.com/minio/minio@v0.0.0-20251015172955-9e49d5e7a648 | ConvertFrom-Json
        if ($mod.Sum -cne 'h1:6TdolSCLSs2nwm8i0PpWDqf9iX2Ty9WQK8wmr7dCnUM=') { throw 'Unexpected MinIO module checksum' }
        $MinioBinary = "$root\minio.exe"
        go build -C $mod.Dir -mod=readonly -buildvcs=false -o $MinioBinary .
    }
    # Follow RELEASE.md in the throwaway build copy. Retain the development
    # version and comment so these unsigned candidates cannot be mistaken for a release.
    $short = $revision.Substring(0,12)
    $version = "development-$short"
    $template = Get-Content -LiteralPath build/windows/info.json -Raw | ConvertFrom-Json -AsHashtable
    $template.fixed.product_version = $template.fixed.file_version
    $template.info.'0000'.FileVersion = $template.info.'0000'.ProductVersion
    $template | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath build/windows/info.json
    $name = 'harbor-desktop.exe'
    $flags = "-X main.version=$version -X main.releaseRevision=$revision -X main.releaseModified=false"
    go run github.com/wailsapp/wails/v2/cmd/wails@v2.15.0 build -platform "windows/$cpu" -o $name -tags desktop -s -skipbindings -webview2 error -ldflags $flags
    $files = @("build\bin\$name",'LICENSE','UPGRADE.md','THIRD_PARTY_NOTICES.txt','README.txt','build-info.json')
    @"
Harbor Desktop $version for Windows $cpu. Unsigned development test package.
Extract all files. Install the Microsoft Edge WebView2 Runtime and run harbor-desktop.exe.
Use --db with an isolated database for testing. Settings otherwise default to .harbor/profiles.db under your home directory.
Credentials use the Windows credential vault. Read UPGRADE.md before switching versions.
See LICENSE and THIRD_PARTY_NOTICES.txt for licensing information.
"@ | Set-Content -LiteralPath README.txt
    $toolchain = go env GOVERSION
    @{ version=$version; revision=$revision; modified=$false; toolchain=$toolchain
       target="windows/$cpu"; publisher_signed=$false } | ConvertTo-Json | Set-Content -LiteralPath build-info.json
    $zip = "$root\harbor-$version-desktop-windows-$cpu.zip"
    Compress-Archive -LiteralPath $files -DestinationPath $zip
    Expand-Archive -LiteralPath $zip -DestinationPath "$root\unpacked"
    $exe = "$root\unpacked\$name"
    $info = Get-Content -LiteralPath "$root\unpacked\build-info.json" -Raw | ConvertFrom-Json
    $props = (Get-Item -LiteralPath $exe).VersionInfo
    $numeric = (Get-Content -LiteralPath wails.json -Raw | ConvertFrom-Json).info.productVersion
    $actual = & $exe --version | Out-String
    if ($info.revision -cne $revision -or $info.modified -or $info.target -cne "windows/$cpu" -or
        $actual.Trim() -cne "Harbor $($info.version) ($short; $($info.toolchain); $($info.target))" -or
        $props.FileVersion -ne $numeric -or $props.ProductVersion -ne $numeric) {
        throw 'Extracted desktop version or file properties do not match'
    }
    Write-Host $actual.Trim()
    $hash = (Get-FileHash -LiteralPath $zip).Hash
    go test -mod=readonly -tags desktop,production -c -o "$root\check.exe" .
    $start = [Diagnostics.ProcessStartInfo]::new("$root\check.exe")
    $start.UseShellExecute = $false
    $start.WorkingDirectory = "$root\src"
    # Explorer reports long paths. GitHub's Windows TMP can use an 8.3 alias.
    $start.Environment['TEMP'] = $root
    $start.Environment['TMP'] = $root
    $start.Environment['HARBOR_ACCEPTANCE_DRIVER'] = if ($PickersOnly) { 'pickers' } elseif ($Automate) { '1' } else { '0' }
    $start.Environment['HARBOR_MINIO_BINARY'] = $MinioBinary
    $start.Environment['HARBOR_ACCEPTANCE_EXE'] = $exe
    foreach ($key in @($start.Environment.Keys)) {
        if ($key -match '^(AWS_|MINIO_|HARBOR_)' -and
            $key -notin 'HARBOR_ACCEPTANCE_DRIVER','HARBOR_MINIO_BINARY','HARBOR_ACCEPTANCE_EXE') {
            [void]$start.Environment.Remove($key)
        }
    }
    $start.Environment['AWS_EC2_METADATA_DISABLED'] = 'true'
    $start.Environment['AWS_CONFIG_FILE'] = "$root\no-config"
    $start.Environment['AWS_SHARED_CREDENTIALS_FILE'] = "$root\no-credentials"
    $start.ArgumentList.Add('-test.run=^TestPackagedWindowsRoundTrip$')
    $start.ArgumentList.Add('-test.v')
    $start.ArgumentList.Add('-test.timeout=23m')
    $start.RedirectStandardOutput = $true
    $report = "$root\result.txt"
    $mode = if ($PickersOnly) { 'partial, no Explorer drag' } elseif ($Automate) { 'automated' } else { 'manual' }
    "Revision $revision | windows/$cpu | $mode | ZIP SHA256 $hash" | Tee-Object -FilePath $report
    $expected = if ($PickersOnly) {
        "PICKERS_ONLY_VERIFIED windows/$cpu files=4 markers=3 unique_completed_tasks=8 all_SHA256_match=true"
    } else {
        "ZIP_VERIFIED windows/$cpu files=7 markers=6 unique_completed_tasks=14 all_SHA256_match=true"
    }
    $test = [Diagnostics.Process]::Start($start)
    $verified = $false
    while ($null -ne ($line = $test.StandardOutput.ReadLine())) {
        Write-Host $line
        if ($line.EndsWith($expected, [StringComparison]::Ordinal)) {
            $expected | Add-Content -LiteralPath $report
            $verified = $true
        }
    }
    $test.WaitForExit()
    if ($test.ExitCode -ne 0 -or !$verified) {
        'FAIL or incomplete' | Add-Content -LiteralPath $report
        throw "Desktop test incomplete. See $report"
    }
    if ($PickersOnly) { Write-Warning "Partial pass only. A full Explorer drag run is still required." }
    Write-Host "Return only $report and observations about the steps exercised."
} finally {
    Pop-Location
}
