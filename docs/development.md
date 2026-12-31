# Development

How to build, test and release kx. The rules a change follows are in
[CONTRIBUTING.md](../CONTRIBUTING.md), and every dependency is explained in
[DEPENDENCIES.md](../DEPENDENCIES.md).

## Build

```sh
make build          # ./kx for this machine
make dev-install    # into GOBIN
make dist           # static binaries for linux, darwin, windows × amd64, arm64
```

Go 1.27 or newer is required. Binaries are built with `CGO_ENABLED=0`. Linux and
Windows binaries have no dynamic dependencies; macOS binaries link only the
system's libSystem, as every Go program there does.

`make dist` also packs each binary with the licenses, the README and the pages
it links to (`docs/` and the other Markdown files) into
`dist/kx-<version>-<os>-<arch>.tar.gz` (`.zip` for Windows) and
writes `dist/SHA256SUMS`. The archives are reproducible: the same commit gives
the same bytes. `make install-test` then runs `install.sh` against them, served
on localhost.

## Design

Each command is one Go function (`internal/<command>`) that takes an `Input` and
returns a `Result`. The command line, the MCP server and `kx eval` only build the
input and render the result, so all three print the same text.

Layout: `cmd/kx` (entry point), `internal/core` (command contract, parsing,
rendering, exit codes), `internal/{cli,mcpserver,script}` (the three modes),
`internal/tooldesc` (the commands as tools for a model),
`internal/<command>` (one package per command), `internal/gate` (the way of a
command to the files), `internal/{fsx,gitignore,exttool}`
(shared helpers), `testdata/` (test trees and fixtures; `testdata/libwebp`
is generated), `ci/` (the development image, CI script and Go tools:
notices, release archives, WebP fixtures, a file server for the installer
tests), `install.sh` and `install.ps1`, `bench/`.

A command says what a call will touch (`Command.Access`) and opens files only
with `Input.Gate`, never with `os` or `fsx`. In kx the gate lets everything
through. Another program that calls the commands can ask its user first, and the
gate then holds the call to what was allowed ([ADR 0003](adrs/0003-kap-package.md)).
The tests run every command both ways and fail if it touches more than it says, or
less. So far this is so for `read`, `search`, `tree`, `edit` and `diff`.

## Test

Prerequisites: Go 1.27 or newer (the development image has 1.27.5), GNU make
and a POSIX shell. Everything
else is optional, and Docker can stand in for all of it:

```sh
make dev-tools       # which tools this machine has, their versions, what needs them
make help            # all targets
make check           # vet, lint, cgo guard, tests (on this machine)
make check DOCKER=1  # the same in the development image: no local tools needed
make dev-ci-run      # full CI in Docker: also -race, tidy check, darwin/windows
                     # vet and test compilation, all 6 binaries (~4 min cold, ~20 s cached)
make golden-update   # after an intended output change; review the diff
```

The repository's `.mcp.json` registers kx's MCP server (`kx mcp`) for Claude
Code and other MCP clients that read it. It runs the `kx` on your PATH, so
install a release first or point it at `./kx`.

Every target runs on your machine. When a tool it needs is missing it stops
and names both fixes: install the tool, or rerun the same command with
`DOCKER=1`, which runs it in the development image (`ci/Dockerfile`, the
same image as `make dev-ci-run`) as your user, on your checkout. Nothing
switches to Docker by itself, because some results depend on tool versions;
the image pins the versions the committed files were made with.

| Tool | Version | Needed for | Without it |
|---|---|---|---|
| golangci-lint | v2.16.0, built with Go 1.27+ (`GOLANGCI=path` picks one) | `make lint`, `make check` | they stop |
| ffmpeg, ffprobe | any recent | video and audio tests | those tests skip (a note says so); the image and the `ubuntu-latest` job of CI run them |
| C compiler | any | `make test-race` | it stops |
| libwebp tools (img2webp, cwebp, webpmux, anim_dump, dwebp) | 1.3.2 | `make webp-fixtures` | it stops |
| python3 with fonttools, Liberation Fonts | fonts-liberation 2.1.5 (checked by hash) | `make fonts` | it stops |
| resvg | 0.48.1 | SVG corpus comparison | that test skips |
| python3 | any | `make bench` (the Python baseline) | it stops; native only |

`make bench`, `make dev-install` and `make clean` run on your machine only.

Opt-in tests, off unless their variable is set:

| Variable | Test |
|---|---|
| `KX_WHISPER_MODEL`, `KX_WHISPER_JFK` | real whisper.cpp transcription (a ggml model and jfk.wav) |
| `KX_SVG_CORPUS` | renders a list of SVG files and compares them with resvg |
| `KX_IMG_CORPUS` | checks `kx img info`'s header parsing against full decoding, on a list of image files |
| `KX_PSD_CORPUS` | merges the layers of the PSD files a glob names, and compares each with the finished picture in it |
| `KX_CHECK_PINS` | downloads every pinned ffmpeg build (about 250 MB) into that empty directory, checking size and SHA-256 |
| `KX_REQUIRE_FFMPEG` | makes the ffmpeg tests fail instead of skipping (set in the image and in the `ubuntu-latest` job of CI) |

## Generated files

Generated files are committed; regenerate them only when their source
changes: `make symbols` (eval symbols, Go only), `make notices`
(THIRD_PARTY_NOTICES, Go only), `make webp-fixtures`, `make fonts`. With
the pinned tools a rerun gives byte-identical files.

## CI and releases

CI runs on GitHub and locally in Docker (`ci/`). On GitHub the tests run on
Linux (amd64 and arm64), macOS on Intel, and Windows; for Apple silicon they are
only built, as its runners are often short of capacity. In Docker, macOS and
Windows tests are compiled but not run (no such containers); arm64 tests run
only on an arm64 host, or after enabling QEMU emulation in Docker.
On GitHub, CI also runs `install.sh` and `install.ps1` (PowerShell 7 and
5.1) against the archives it just built.

To release, push an annotated tag on main:
`git tag -a v1.0.0 -m "<what changed>" && git push origin v1.0.0`.
`.github/workflows/release.yml` runs the full CI, builds the archives,
attests them, and publishes a GitHub Release whose notes are the tag's
message followed by install and verify steps. It then installs the published
release on Linux, macOS and Windows and verifies an attestation. A tag with
a suffix (`v1.0.0-rc.1`) gives a pre-release.
