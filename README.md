# kx

Local tools for AI coding agents: Claude Code, Codex, Gemini CLI, OpenCode,
Kimi Code, ZCode, Copilot, Cursor and others.

kx is one small program that reads, searches and edits code, queries JSON,
YAML and CSV, runs programs, and handles images, audio, video and SVG: the
jobs agents otherwise write throwaway Python, Ruby and Node scripts for.

- **Fewer tokens.** Dense text, numbered lines, at most 200 lines by default.
- **Fewer round trips.** A cut output ends with the exact command for the next
  page. An error ends with what to do next.
- **Fast.** One static Go binary, about 5 ms to start.

```console
$ kx search 'func Apply' -g '*.go'
internal/edit/edit.go
69: func Apply(path, content string, edits []Edit) (string, []Change, error) {
1 match in 1 file (163 files scanned)

$ kx edit main.go --old 'fmt.Println' --new 'println'
error: --old found 2 times in main.go (L24, L25)
next: add surrounding lines to --old so it is unique, or pass --all to replace all 2

$ kx read big.log
…
… truncated: lines 1-200 of 1843 shown. next: kx read big.log --lines 201:400
```

Status: pre-1.0, used daily in real projects.

## Install

Linux and macOS:

```sh
curl -fsSL https://github.com/christiankakesa/kitnix/releases/latest/download/install.sh | sh
```

Windows, in PowerShell:

```powershell
irm https://github.com/christiankakesa/kitnix/releases/latest/download/install.ps1 | iex
```

No root or administrator rights are needed. Homebrew, Scoop, Go, archives,
updating and removing: [docs/install.md](docs/install.md).

## Connect your agent

For Claude Code:

```sh
claude mcp add kx -- kx mcp
```

[docs/agents](docs/agents/README.md) has the exact command or file for every
other agent, and instruction files (`AGENTS.md`, `CLAUDE.md`, `GEMINI.md`) to
copy into your project, so the agent uses kx without being asked.

## Commands

| Command | What it does | Guide |
|---|---|---|
| `read` `search` `tree` `edit` `symbols` | read, find, list, change and outline code | [files](docs/commands/files.md) |
| `json` `yaml` `csv` `http` | outline and query data, fetch URLs | [data](docs/commands/data.md) |
| `img` `video` `audio` `svg` | inspect, convert and look at media files | [media](docs/commands/media.md) |
| `run` `eval` `doctor` | run programs and small Go scripts, check tools | [run](docs/commands/run.md) |

The same commands work three ways, with the same output:

```sh
kx read main.go --lines 40:80     # on the command line
kx mcp                            # as MCP tools, over stdio
kx eval 'fmt.Println(1 + 1)'      # from a Go script
```

`kx help` lists everything, and `kx help <command>` fits in 15 lines.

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
