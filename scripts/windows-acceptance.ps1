#Requires -Version 7.3
# Run from an interactive Windows session. Build only the checked-in revision.
[CmdletBinding()]
param([string]$MinioBinary, [switch]$Automate)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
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
    $name = "harbor-desktop-$cpu.exe"
    go run github.com/wailsapp/wails/v2/cmd/wails@v2.15.0 build -platform "windows/$cpu" -o $name -tags desktop -s -skipbindings -webview2 error
    $zip = "$root\harbor-$revision-desktop-windows-$cpu.zip"
    Compress-Archive -LiteralPath "build\bin\$name" -DestinationPath $zip
    Expand-Archive -LiteralPath $zip -DestinationPath "$root\unpacked"
    $hash = (Get-FileHash -LiteralPath $zip).Hash
    go test -mod=readonly -tags desktop,production -c -o "$root\check.exe" .
    $start = [Diagnostics.ProcessStartInfo]::new("$root\check.exe")
    $start.UseShellExecute = $false
    $start.WorkingDirectory = "$root\src"
    # Explorer reports long paths. GitHub's Windows TMP can use an 8.3 alias.
    $start.Environment['TEMP'] = $root
    $start.Environment['TMP'] = $root
    $start.Environment['HARBOR_ACCEPTANCE_DRIVER'] = if ($Automate) { '1' } else { '0' }
    $start.Environment['HARBOR_MINIO_BINARY'] = $MinioBinary
    $start.Environment['HARBOR_ACCEPTANCE_EXE'] = "$root\unpacked\$name"
    $start.Environment['AWS_EC2_METADATA_DISABLED'] = 'true'
    $start.ArgumentList.Add('-test.run=^TestPackagedWindowsRoundTrip$')
    $start.ArgumentList.Add('-test.v')
    $start.ArgumentList.Add('-test.timeout=23m')
    $start.RedirectStandardOutput = $true
    $report = "$root\result.txt"
    "Revision $revision | windows/$cpu | ZIP SHA256 $hash" | Set-Content -LiteralPath $report
    $test = [Diagnostics.Process]::Start($start)
    $verified = $false
    while ($null -ne ($line = $test.StandardOutput.ReadLine())) {
        Write-Host $line
        if ($line -match 'ZIP_VERIFIED windows/.*$') {
            $Matches[0] | Add-Content -LiteralPath $report
            $verified = $true
        }
    }
    $test.WaitForExit()
    if ($test.ExitCode -ne 0 -or !$verified) {
        'FAIL or incomplete' | Add-Content -LiteralPath $report
        throw "Desktop test incomplete. See $report"
    }
    Write-Host "Return only $report and your observations about the dialogs, drag and responsiveness."
} finally {
    Pop-Location
}
