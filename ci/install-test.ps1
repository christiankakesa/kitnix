# SPDX-License-Identifier: Apache-2.0
# Runs install.ps1 against the archives in dist/ (from `make dist`), served
# on localhost by ci/fileserve: checks that it installs the right kx.exe,
# adds its folder to the user PATH, and refuses a zip whose checksum does not
# match. It changes the user PATH: run it on a CI machine, or with
# KX_NO_PATH=1 to skip that part.
# Usage: pwsh ci/install-test.ps1 [dist dir]   (from the repository root)
param([string]$Dist = 'dist')
$ErrorActionPreference = 'Stop'

$arch = if ([string][System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture -eq 'Arm64') { 'arm64' } else { 'amd64' }
$version = $null
foreach ($line in Get-Content (Join-Path $Dist 'SHA256SUMS')) {
    if ($line -match "^[0-9a-f]+  kx-(.+)-windows-$arch\.zip$") { $version = $Matches[1] }
}
if (-not $version) { throw "install-test: no windows-$arch zip in $Dist/SHA256SUMS; run make dist" }

$tmp = Join-Path ([IO.Path]::GetTempPath()) ("kx-install-test-" + [Guid]::NewGuid())
New-Item -ItemType Directory -Path "$tmp\good", "$tmp\bad" | Out-Null
$server = $null
try {
    Copy-Item (Join-Path $Dist 'SHA256SUMS'), (Join-Path $Dist "kx-$version-windows-*.zip") "$tmp\good"
    Copy-Item "$tmp\good\*" "$tmp\bad"
    Add-Content -NoNewline -Path "$tmp\bad\kx-$version-windows-$arch.zip" -Value 'x'

    go build -o "$tmp\fileserve.exe" ./ci/fileserve
    if ($LASTEXITCODE -ne 0) { throw 'install-test: go build failed' }
    $server = Start-Process -PassThru -NoNewWindow -FilePath "$tmp\fileserve.exe" `
        -ArgumentList '-addr', '127.0.0.1:8765', $tmp -RedirectStandardOutput "$tmp\serve.log"
    for ($i = 0; -not (Select-String -Quiet -Path "$tmp\serve.log" -Pattern '^serving' -ErrorAction SilentlyContinue); $i++) {
        if ($i -ge 100) { throw 'install-test: fileserve did not start' }
        Start-Sleep -Milliseconds 100
    }

    Write-Host "install-test: install $version for windows-$arch"
    $env:KX_VERSION = $version
    $env:KX_INSTALL_DIR = "$tmp\bin"
    $env:KX_BASE_URL = 'http://127.0.0.1:8765/good'
    Get-Content -Raw ./install.ps1 | Invoke-Expression
    $first = & "$tmp\bin\kx.exe" help | Select-Object -First 1
    if (-not $first.StartsWith("kx ${version}:")) { throw "install-test: installed kx says '$first', want kx $version" }
    if ($env:KX_NO_PATH -ne '1') {
        $userPath = (Get-Item 'HKCU:\Environment').GetValue('Path', '', 'DoNotExpandEnvironmentNames')
        if (($userPath -split ';') -notcontains "$tmp\bin") { throw "install-test: $tmp\bin is not on the user PATH: $userPath" }
        # A second install must not add it twice.
        Get-Content -Raw ./install.ps1 | Invoke-Expression
        $userPath = (Get-Item 'HKCU:\Environment').GetValue('Path', '', 'DoNotExpandEnvironmentNames')
        if (@($userPath -split ';' | Where-Object { $_ -eq "$tmp\bin" }).Count -ne 1) { throw "install-test: PATH entry duplicated: $userPath" }
    }

    Write-Host 'install-test: a tampered zip must be refused'
    $env:KX_INSTALL_DIR = "$tmp\bin2"
    $env:KX_BASE_URL = 'http://127.0.0.1:8765/bad'
    $refused = $false
    try { Get-Content -Raw ./install.ps1 | Invoke-Expression } catch { $refused = "$_" -match 'checksum mismatch'; Write-Host $_ }
    if (-not $refused) { throw 'install-test: install.ps1 accepted a tampered zip' }
    if (Test-Path "$tmp\bin2\kx.exe") { throw 'install-test: tampered kx.exe was installed' }
    Write-Host 'install-test: ok'
} finally {
    if ($server) { Stop-Process -Id $server.Id -Force -ErrorAction SilentlyContinue }
    Remove-Item Env:KX_VERSION, Env:KX_INSTALL_DIR, Env:KX_BASE_URL -ErrorAction SilentlyContinue
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}
