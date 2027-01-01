<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/kitnix-wordmark-dark.svg">
    <img src="docs/assets/kitnix-wordmark-light.svg" alt="Kitnix" width="294" height="64">
  </picture>
</h1>

[![CI](https://github.com/christiankakesa/kitnix/actions/workflows/ci.yml/badge.svg)](https://github.com/christiankakesa/kitnix/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/christiankakesa/kitnix)](https://github.com/christiankakesa/kitnix/releases)

**The tools your coding agent keeps writing scripts for.**

> [!WARNING]
> Kitnix is in active development, and commands and output may still change before 1.0.
> kx does not save tokens today: in our tests with Claude Code, the agent often used more tokens with kx than with its own tools.

Kitnix gives AI coding agents one command, `kx`, for video, audio, images, SVG,
JSON, YAML and CSV, and for reading, searching and editing code. It runs on your
machine, from the command line or as an MCP server, with Claude Code, Codex,
Gemini CLI, OpenCode, Kimi Code, ZCode, Copilot, Cursor and others.

- **Media and data without a script.** An agent cannot watch a video, but it
  can look at a sheet of its frames.
- **Bounded output.** At most 200 lines by default. A cut output ends with the
  exact command for the next page, and an error with what to do next.
- **Edits that stop when unsure.** If the text is missing, or there more than
  once, nothing is written.

```console
$ kx video sheet talk.mp4 --count 9 -o sheet.jpg
ok sheet.jpg: 1279x724, 9 frames (9 evenly spaced) in 3x3, labelled with their time, 125.2 KB
from talk.mp4: QuickTime / MOV, 20.00 s, 241.7 KB, 99 kb/s

$ kx json package.json '.contributors[] | {name, commits}'
{"commits":120,"name":"Ada"}
{"commits":33,"name":"Linus"}
{"commits":7,"name":"Grace"}

$ kx edit main.go --old 'fmt.Println' --new 'println'
error: --old found 2 times in main.go (L24, L25)
next: add surrounding lines to --old so it is unique, or pass --all to replace all 2
```

## KAP: the Kitnix Aspect Primitives

KAP, the Kitnix Aspect Primitives, are the building blocks Kitnix gives coding
agents. They cover four aspects of an agent's work: files, data, media and run.
Each primitive is one `kx` command with bounded output and clear errors.

| Aspect | Primitives | What they do |
|---|---|---|
| [Files](docs/commands/files.md) | `read` `search` `tree` `edit` `diff` `symbols` | read, find, list, change, compare and outline code |
| [Data](docs/commands/data.md) | `json` `yaml` `csv` `pdf` `http` `ws` | outline and query data, read PDF files, fetch URLs, talk to WebSockets |
| [Media](docs/commands/media.md) | `img` `psd` `video` `audio` `svg` | inspect, convert and look at media files |
| [Run](docs/commands/run.md) | `run` `eval` | run programs and small Go scripts |

One more command, [`doctor`](docs/commands/run.md#doctor), checks the external
tools that kx uses.

## Install

Linux and macOS:

```sh
curl -fsSL https://github.com/christiankakesa/kitnix/releases/latest/download/install.sh | sh
```

Windows, in PowerShell:

```powershell
irm https://github.com/christiankakesa/kitnix/releases/latest/download/install.ps1 | iex
```

Then open a new terminal and check it:

```sh
kx --version
kx doctor        # finds ffmpeg, which kx video needs, and whisper.cpp
```

It is one static binary, about 13 MB to download and 30 MB on disk, for amd64
and arm64. No root or administrator rights are needed. If the shell does not
find `kx`, see [troubleshooting](docs/troubleshooting.md). Homebrew, Scoop, Go,
archives, updating and removing: [docs/install.md](docs/install.md).

## Connect your agent

MCP (Model Context Protocol) lets an agent call tools; `kx mcp` serves each
command as one. For Claude Code:

```sh
claude mcp add kx -- kx mcp
```

[docs/agents](docs/agents/README.md) has the exact command or file for every
other agent, and instruction files (`AGENTS.md`, `CLAUDE.md`, `GEMINI.md`) to
copy into your project, so the agent uses kx without being asked. For a small or
local model, `kx mcp --tools core` serves 5 tools instead of 20.

## Three ways to call them

Every command gives the same output each way:

```sh
kx read main.go --lines 40:80     # on the command line
kx mcp                            # as MCP tools, over stdio
kx eval 'fmt.Println(1 + 1)'      # from a Go script
```

`kx help` lists everything, and `kx help <command>` fits in 15 lines. Limits,
`--json` and exit codes: [output](docs/output.md).

You write an agent in Go? Import the tools, without a second program to install, and
decide before each call what it may touch: [the tools in your own Go program](docs/library.md).

## Speed and research

**Where kx is fast.** It starts, reads, searches and edits faster than a short Python
script for the same job. It was not compared with dedicated tools such as ripgrep or
jq. See the [benchmarks](docs/benchmarks.md).

**What we are working on.** kx does not save an agent tokens so far. In our tests
with one model, the agent solved every task with and without kx, but used more tokens
with it. We are looking for where they go: see the
[agent benchmark](https://github.com/christiankakesa/kitnix/blob/main/bench/agent/README.md)
and the [roadmap](docs/roadmap.md).

## Safety

kx is not a sandbox: `kx run` runs the command it is given, and `kx edit` changes
the files it is pointed at, with your privileges. Keep your agent's approval
prompts on. [SECURITY.md](SECURITY.md) lists what each command can do.

## Documentation

All pages: [docs](docs/README.md). Something does not work:
[troubleshooting](docs/troubleshooting.md), or
[open an issue](https://github.com/christiankakesa/kitnix/issues). To build kx or
change it: [CONTRIBUTING.md](CONTRIBUTING.md). To report a vulnerability:
[SECURITY.md](SECURITY.md).

## License

[Apache License 2.0](LICENSE); see [NOTICE](NOTICE). Dependencies and embedded
fonts keep their own licenses (MIT, BSD, Apache-2.0, Unlicense, SIL OFL 1.1),
reproduced in [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES).
