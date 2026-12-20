# SPDX-License-Identifier: Apache-2.0
#
# Installs kx from a GitHub release on Windows (PowerShell 5.1 or 7+):
#
#   irm https://github.com/christiankakesa/kitnix/releases/latest/download/install.ps1 | iex
#
# It downloads the zip for this CPU, checks it against the release's
# SHA256SUMS, puts kx.exe in %LOCALAPPDATA%\Programs\kx and adds that folder
# to your user PATH. It never asks for administrator rights.
#
# Options, as environment variables set before running it:
#   KX_VERSION      release tag to install (default: the latest)
#   KX_INSTALL_DIR  where to put kx.exe (default: %LOCALAPPDATA%\Programs\kx)
#   KX_NO_PATH      set to 1 to leave your user PATH alone
#   KX_BASE_URL     download from here instead of GitHub (tests)
#   KX_START_WAIT   seconds to keep trying to start the new kx.exe (default: 180)

& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'  # the progress bar makes downloads slow in 5.1
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $repo = 'christiankakesa/kitnix'
    $version = $env:KX_VERSION
    $dir = if ($env:KX_INSTALL_DIR) { $env:KX_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\kx' }
    $base = $env:KX_BASE_URL

    function Fail($msg) { throw "kx install: $msg" }

    # Time limits, so a stalled download fails instead of hanging. PowerShell
    # 7.4+ has separate connect and stall timeouts; older versions only have
    # an overall one (5 minutes: 12 MB at about 40 KB/s).
    $limits = if ((Get-Command Invoke-WebRequest).Parameters.ContainsKey('OperationTimeoutSeconds')) {
        @{ ConnectionTimeoutSeconds = 15; OperationTimeoutSeconds = 30 }
    } else {
        @{ TimeoutSec = 300 }
    }

    # Download $uri to $out, with up to 3 tries, 2 then
    # 4 seconds apart. An HTTP 4xx answer, such as 404, is not retried.
    function Get-Url($uri, $out) {
        for ($try = 1; ; $try++) {
            try {
                Invoke-WebRequest -UseBasicParsing @limits -Uri $uri -OutFile $out
                return
            } catch {
                $err = $_
                $code = 0
                try { $code = [int]$err.Exception.Response.StatusCode } catch { }
                if ($try -ge 3 -or ($code -ge 400 -and $code -lt 500)) { Fail "download failed: $uri ($($err.Exception.Message))" }
                Write-Host "kx install: download failed ($($err.Exception.Message)), retrying in $($try * 2) s"
                Start-Sleep -Seconds ($try * 2)
            }
        }
    }

    # The OS's CPU, not this process's: x64 PowerShell on an Arm PC still gets arm64.
    $cpu = $null
    try { $cpu = [string][System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture } catch { }
    if (-not $cpu) { $cpu = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE } }
    $arch = switch -Regex ($cpu) {
        '^(X64|AMD64)$' { 'amd64' }
        '^(Arm64|ARM64)$' { 'arm64' }
        default { Fail "no kx build for $cpu; build from source: go install github.com/$repo/cmd/kx@latest" }
    }

    if (-not $version) {
        if ($base) { Fail 'KX_BASE_URL needs KX_VERSION' }
        # The latest release's SHA256SUMS names its version. GitHub's API would
        # too, but it refuses (403) when many people share one IP address.
        $sums = [IO.Path]::GetTempFileName()
        try {
            Get-Url "https://github.com/$repo/releases/latest/download/SHA256SUMS" $sums
            if ([IO.File]::ReadAllText($sums) -match "kx-(v[0-9]\S*)-windows-$arch\.zip") { $version = $Matches[1] }
        } finally {
            Remove-Item $sums -ErrorAction SilentlyContinue
        }
        if ($version -notmatch '^v[0-9]') { Fail "could not find the latest release at https://github.com/$repo/releases" }
    }
    if (-not $base) { $base = "https://github.com/$repo/releases/download/$version" }

    $name = "kx-$version-windows-$arch"
    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("kx-install-" + [Guid]::NewGuid())
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        Write-Host "kx install: downloading $name.zip"
        Get-Url "$base/$name.zip" (Join-Path $tmp "$name.zip")
        Get-Url "$base/SHA256SUMS" (Join-Path $tmp 'SHA256SUMS')

        $want = $null
        foreach ($line in Get-Content (Join-Path $tmp 'SHA256SUMS')) {
            $f = $line -split '\s+'
            if ($f.Count -ge 2 -and $f[1] -eq "$name.zip") { $want = $f[0].ToLower() }
        }
        if (-not $want) { Fail "$name.zip is not listed in SHA256SUMS" }
        $got = (Get-FileHash -Algorithm SHA256 (Join-Path $tmp "$name.zip")).Hash.ToLower()
        if ($got -ne $want) { Fail "checksum mismatch for ${name}.zip: got $got, want $want" }

        Expand-Archive -Path (Join-Path $tmp "$name.zip") -DestinationPath $tmp
        New-Item -ItemType Directory -Force -Path $dir | Out-Null
        $exe = Join-Path $dir 'kx.exe'
        # A running kx.exe cannot be overwritten or deleted, but it can be
        # renamed away. Agents keep `kx mcp` running for days, so copies from
        # several updates can be in use at once: each gets its own name, and
        # every update deletes those no longer in use.
        $old = $null
        if (Test-Path $exe) {
            $old = Join-Path $dir "kx.exe.$([guid]::NewGuid().ToString('N').Substring(0, 8)).old"
            Move-Item $exe $old
        }
        try {
            Copy-Item (Join-Path $tmp "$name\kx.exe") $exe
        } catch {
            if ($old) { Move-Item -Force $old $exe }
            throw
        }
        Get-ChildItem -Path $dir -File | Where-Object { $_.Name -match '^kx\.exe\.(.+\.)?old$' } |
            Remove-Item -Force -ErrorAction SilentlyContinue
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }

    # An antivirus may hold a new program back for a scan: its first launches
    # then take minutes, fail with "Access is denied", or get wrong arguments.
    $wait = if ($env:KX_START_WAIT) { [int]$env:KX_START_WAIT } else { 180 }
    $clock = [Diagnostics.Stopwatch]::StartNew()
    $installed = $null
    $told = $false
    Write-Host 'kx install: starting kx.exe once; an antivirus scan of the new file can make this take a few minutes'
    while ($true) {
        $first = $null
        try { $first = [string](& $exe help 2>$null | Select-Object -First 1) } catch { $startError = "$_" }
        if ($first -match '^(kx \S+):') { $installed = $Matches[1]; break }
        if ($clock.Elapsed.TotalSeconds -ge $wait) { break }
        if (-not $told) { Write-Host "kx install: kx.exe does not start yet, trying again for up to $wait s"; $told = $true }
        Start-Sleep -Seconds 3
    }
    if ($installed) {
        Write-Host "kx install: installed $installed at $exe"
        # PowerShell 7 keeps the exit code of an earlier failed launch, which
        # would fail a CI step that ends with this script.
        $global:LASTEXITCODE = 0
    }

    # Read and write the raw registry value, so entries such as
    # %USERPROFILE%\bin stay unexpanded.
    $key = Get-Item 'HKCU:\Environment'
    $userPath = [string]$key.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
    $parts = @($userPath -split ';' | Where-Object { $_ })
    if ($env:KX_NO_PATH -ne '1' -and $parts -notcontains $dir) {
        Set-ItemProperty 'HKCU:\Environment' -Name Path -Type ExpandString -Value (($parts + $dir) -join ';')
        # Setting and clearing a variable tells running programs that the
        # environment changed (the registry write alone does not).
        [Environment]::SetEnvironmentVariable('KX_INSTALL_REFRESH', '1', 'User')
        [Environment]::SetEnvironmentVariable('KX_INSTALL_REFRESH', $null, 'User')
        Write-Host "kx install: added $dir to your user PATH; open a new terminal (and restart your editor) to use it"
    }
    if (($env:Path -split ';') -notcontains $dir) { $env:Path = "$env:Path;$dir" }
    # Another kx.exe earlier on the PATH (e.g. from go install) would run instead.
    $found = Get-Command kx -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($found -and [IO.Path]::GetFullPath($found.Source) -ne [IO.Path]::GetFullPath($exe)) {
        $other = (& $found.Source help 2>$null | Select-Object -First 1) -split ':' | Select-Object -First 1
        if (-not $other) { $other = 'unknown version' }
        Write-Host "kx install: warning: ``kx`` on your PATH is $($found.Source) ($other), not this one;"
        Write-Host "  remove it (if it is running, rename it first: Rename-Item '$($found.Source)' kx.exe.old),"
        Write-Host "  or put $dir before $(Split-Path $found.Source) in your PATH"
    }
    if (-not $installed) {
        Write-Host "kx install: warning: kx $version is at $exe but does not start yet. $startError"
        Write-Host "  If an antivirus is checking it, wait a few minutes, then run: & '$exe' --version"
    }
    Write-Host "kx install: connect it to your coding agent: https://github.com/$repo/blob/main/docs/agents/README.md"
}
