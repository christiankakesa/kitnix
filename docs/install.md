# Install kx

Kitnix installs one command, `kx`. The package managers call it `kx` too.

## With the install script

Linux and macOS, into `~/.local/bin`:

```sh
curl -fsSL https://github.com/christiankakesa/kitnix/releases/latest/download/install.sh | sh
```

Windows, in PowerShell 5.1 or newer, into `%LOCALAPPDATA%\Programs\kx`, which
it adds to your user PATH:

```powershell
irm https://github.com/christiankakesa/kitnix/releases/latest/download/install.ps1 | iex
```

Both check the download against the release's `SHA256SUMS`, and never need root
or administrator rights. Options:

| | Linux and macOS | Windows |
|---|---|---|
| a given version | `sh -s -- --version v1.0.0` | `$env:KX_VERSION = 'v1.0.0'` before the command |
| another folder | `sh -s -- --dir DIR` | `$env:KX_INSTALL_DIR = 'DIR'` |
| leave the PATH alone | (never changed) | `$env:KX_NO_PATH = '1'` |

Then [connect it to your coding agent](agents/README.md).

## With a package manager

macOS and Linux, with Homebrew:

```sh
brew install christiankakesa/tap/kx
```

Windows, with Scoop:

```powershell
scoop bucket add christiankakesa https://github.com/christiankakesa/scoop-bucket
scoop install christiankakesa/kx
```

## From an archive

The [releases page](https://github.com/christiankakesa/kitnix/releases) has one
archive each for Linux, macOS and Windows, on amd64 and arm64. It holds a single
static binary: put it in a folder on your PATH. On macOS, a file downloaded
with a browser is quarantined; clear it with
`xattr -d com.apple.quarantine kx`.

Each archive has a signed build provenance attestation:

```sh
sha256sum -c SHA256SUMS --ignore-missing         # shasum -a 256 -c on macOS
gh attestation verify kx-<version>-<os>-<arch>.tar.gz -R christiankakesa/kitnix
```

## With Go 1.27 or newer

```sh
CGO_ENABLED=0 go install github.com/christiankakesa/kitnix/cmd/kx@latest
```

`CGO_ENABLED=0` keeps the binary static, like the release builds. This build
includes every tree-sitter grammar gotreesitter ships (about 3 MB more, 0.3 ms
slower to start); the releases keep only the twelve that `kx symbols` uses. To
build from a clone, see [development.md](development.md).

## External tools

Both are optional, and `kx doctor` shows them. Everything else works without them.

| Tool | Needed for | Get it |
|---|---|---|
| ffmpeg, ffprobe | `kx video`, and `kx audio` on M4A, WMA and video files | your package manager, or `kx doctor --install ffmpeg` ([details](commands/run.md#doctor)) |
| whisper.cpp and a model | `kx audio transcribe` | [whisper.cpp](https://github.com/ggml-org/whisper.cpp) |

On Windows, each of them has to be the program itself, an `.exe`, and not a batch file that starts it.
Each one starts in its own folder, and not in yours. This matters if you have put a script of your own in
its place.

## Update

Run the same command again, or `brew upgrade kx`, or `scoop update kx`. A
running `kx mcp` keeps the old version until its session restarts, so restart
your agent (on Windows and macOS, `eval` scripts already run in the new one).
`kx --version` prints the version on your PATH.

## Remove

1. Delete the binary: `~/.local/bin/kx`, or the folder
   `%LOCALAPPDATA%\Programs\kx` (and its entry in your user PATH). With a package
   manager: `brew uninstall kx` or `scoop uninstall kx`.
2. Remove the MCP server from your agent, for example `claude mcp remove kx`.
3. Delete `~/.kx` if you have it. It holds the ffmpeg that kx downloaded.
