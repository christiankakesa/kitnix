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
        -ArgumentList '-addr', '127.0.0.1:0', $tmp -RedirectStandardOutput "$tmp\serve.log"
    for ($i = 0; -not (Select-String -Quiet -Path "$tmp\serve.log" -Pattern '^serving' -ErrorAction SilentlyContinue); $i++) {
        # Up to 60 s: an antivirus may scan the freshly built exe before it runs.
        if ($i -ge 600) { throw 'install-test: fileserve did not start in 60 s' }
        Start-Sleep -Milliseconds 100
    }
    # Port 0: the system picks a free port; the server prints its URL.
    $url = ((Get-Content "$tmp\serve.log" | Select-Object -First 1) -replace '^serving .* on ', '').Trim()

    # Run install.ps1, keeping its Write-Host lines (stream 6) even when it
    # fails: they are collected one by one, not after it returns.
    function Install-Logged([System.Collections.Generic.List[string]]$lines) {
        Get-Content -Raw ./install.ps1 | Invoke-Expression 6>&1 | ForEach-Object { $lines.Add("$_"); Write-Host $_ }
    }

    Write-Host "install-test: install $version for windows-$arch"
    $env:KX_VERSION = $version
    $env:KX_INSTALL_DIR = "$tmp\bin"
    $env:KX_BASE_URL = "$url/good"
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
    $env:KX_BASE_URL = "$url/bad"
    $refused = $false
    try { Get-Content -Raw ./install.ps1 | Invoke-Expression } catch { $refused = "$_" -match 'checksum mismatch'; Write-Host $_ }
    if (-not $refused) { throw 'install-test: install.ps1 accepted a tampered zip' }
    if (Test-Path "$tmp\bin2\kx.exe") { throw 'install-test: tampered kx.exe was installed' }

    Write-Host 'install-test: a dropped connection must be retried'
    $env:KX_INSTALL_DIR = "$tmp\bin3"
    $env:KX_BASE_URL = "$url/flaky/good"
    # Write-Host goes to the information stream: collect it, even on failure.
    $lines = [System.Collections.Generic.List[string]]::new()
    Install-Logged $lines
    $log = $lines -join "`n"
    if ($log -notmatch 'retrying') { throw 'install-test: no retry happened' }
    if (-not (Test-Path "$tmp\bin3\kx.exe")) { throw 'install-test: install.ps1 did not recover from a dropped connection' }

    Write-Host 'install-test: a missing release (404) must fail at once, without retrying'
    $env:KX_VERSION = 'v0.0.0-missing'
    $env:KX_INSTALL_DIR = "$tmp\bin4"
    $env:KX_BASE_URL = "$url/good"
    $failed = $false
    $lines = [System.Collections.Generic.List[string]]::new()
    try { Install-Logged $lines } catch { $failed = $true; $err404 = "$_"; Write-Host $_ }
    $log = $lines -join "`n"
    if (-not $failed) { throw 'install-test: install.ps1 succeeded on a 404' }
    if ($log -match 'retrying') { throw 'install-test: a 404 was retried' }

    Write-Host 'install-test: two updates while older copies are still running'
    $env:KX_VERSION = $version
    $env:KX_BASE_URL = "$url/good"
    $env:KX_INSTALL_DIR = "$tmp\bin6"
    $running = @()
    # Windows PowerShell starts a redirected stdin with a byte order mark, which
    # is not MCP, unless the console encoding has none.
    $savedEncoding = [Console]::InputEncoding
    try {
        [Console]::InputEncoding = New-Object System.Text.UTF8Encoding $false
        foreach ($round in 1..3) {
            Install-Logged ([System.Collections.Generic.List[string]]::new())
            if ($round -eq 3) { break }
            $info = New-Object System.Diagnostics.ProcessStartInfo "$tmp\bin6\kx.exe", 'mcp'
            $info.UseShellExecute = $false
            $info.RedirectStandardInput = $true # kept open: the server waits for a client
            $running += [System.Diagnostics.Process]::Start($info)
        }
        if (@($running | Where-Object { $_.HasExited }).Count) { throw 'install-test: kx mcp did not keep running' }
        $left = @(Get-ChildItem "$tmp\bin6" -Filter '*.old').Count
        if ($left -ne 2) { throw "install-test: $left old copies, want the 2 that are running" }
    } finally {
        [Console]::InputEncoding = $savedEncoding
        foreach ($p in $running) { if (-not $p.HasExited) { $p.Kill() }; $p.WaitForExit() }
    }
    Install-Logged ([System.Collections.Generic.List[string]]::new())
    $left = @(Get-ChildItem "$tmp\bin6" | ForEach-Object { $_.Name })
    if (($left -join ' ') -ne 'kx.exe') { throw "install-test: old copies were not cleaned up: $left" }

    Write-Host 'install-test: a kx.exe that an antivirus holds back'
    New-Item -ItemType Directory -Path "$tmp\held\src\kx-v0.0.0-stub-windows-$arch" | Out-Null
    go build -o "$tmp\held\src\kx-v0.0.0-stub-windows-$arch\kx.exe" ./ci/stubkx
    if ($LASTEXITCODE -ne 0) { throw 'install-test: go build failed' }
    $zip = "kx-v0.0.0-stub-windows-$arch.zip"
    Compress-Archive -Path "$tmp\held\src\*" -DestinationPath "$tmp\held\$zip"
    "$((Get-FileHash -Algorithm SHA256 "$tmp\held\$zip").Hash.ToLower())  $zip" | Set-Content "$tmp\held\SHA256SUMS"
    $env:KX_VERSION = 'v0.0.0-stub'
    $env:KX_BASE_URL = "$url/held"
    $savedNoPath = $env:KX_NO_PATH
    $env:KX_NO_PATH = '1'
    try {
        # It starts at the third launch: the installer must get there.
        $env:KX_INSTALL_DIR = "$tmp\bin7"
        $env:KX_STUB_FAILS = '2'
        $env:KX_START_WAIT = '60'
        $lines = [System.Collections.Generic.List[string]]::new()
        Install-Logged $lines
        $log = $lines -join "`n"
        if ($log -notmatch 'does not start yet, trying again' -or $log -notmatch 'installed kx v0\.0\.0-stub at') { throw 'install-test: install.ps1 did not wait for kx.exe to start' }
        if ($LASTEXITCODE -ne 0) { throw "install-test: a good install left exit code $LASTEXITCODE" }
        # It never starts in time: a warning, and the rest is still done.
        $env:KX_INSTALL_DIR = "$tmp\bin8"
        $env:KX_STUB_FAILS = '1000'
        $env:KX_START_WAIT = '1'
        $lines = [System.Collections.Generic.List[string]]::new()
        Install-Logged $lines
        $log = $lines -join "`n"
        if ($log -notmatch 'warning: kx v0\.0\.0-stub is at' -or $log -notmatch 'connect it to your coding agent' -or $log -match 'install: installed kx') { throw 'install-test: no clear warning about a kx.exe that does not start' }
    } finally {
        $env:KX_NO_PATH = $savedNoPath
        Remove-Item Env:KX_STUB_FAILS, Env:KX_START_WAIT -ErrorAction SilentlyContinue
    }

    Write-Host 'install-test: another kx.exe earlier on the PATH must be reported'
    $env:KX_VERSION = $version
    $env:KX_BASE_URL = "$url/good"
    $env:KX_INSTALL_DIR = "$tmp\bin5"
    New-Item -ItemType Directory -Path "$tmp\other" | Out-Null
    Copy-Item "$tmp\bin\kx.exe" "$tmp\other\kx.exe"
    $savedPath = $env:Path
    try {
        $env:Path = "$tmp\other;$savedPath"
        $lines = [System.Collections.Generic.List[string]]::new()
        Install-Logged $lines
        $log = $lines -join "`n"
        if (-not $log.Contains("warning: ``kx`` on your PATH is $tmp\other\kx.exe (kx $version)")) { throw 'install-test: no warning about the other kx.exe' }
        Write-Host 'install-test: no warning when the installed kx.exe comes first'
        $env:Path = "$tmp\bin5;$tmp\other;$savedPath"
        $lines = [System.Collections.Generic.List[string]]::new()
        Install-Logged $lines
        if (($lines -join "`n") -match 'warning') { throw 'install-test: needless warning' }
    } finally {
        $env:Path = $savedPath
    }
    if ("$err404" -notmatch 'download failed: .*kx-v0\.0\.0-missing') { throw "install-test: unclear 404 error: $err404" }
    Write-Host 'install-test: ok'
} finally {
    if ($server) { Stop-Process -Id $server.Id -Force -ErrorAction SilentlyContinue }
    Remove-Item Env:KX_VERSION, Env:KX_INSTALL_DIR, Env:KX_BASE_URL -ErrorAction SilentlyContinue
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}
