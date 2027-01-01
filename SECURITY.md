# Security

## Reporting a vulnerability

Please report it privately through GitHub: the repository's **Security**
tab, **Report a vulnerability**. Do not open a public issue for it.

Include the kx version (`kx --version`), the OS and architecture,
and the exact command or MCP call that shows the problem.

## What kx does on your machine

kx is a tool for AI coding agents and runs with the privileges of the
user or agent that starts it. It is not a sandbox:

- `kx run` executes the command it is given. When it or `kx ws` cuts an output,
  the whole of it stays in a log, in the folder `kx-runs` (or `kx-runs-` and your
  user number) of the temporary folder. Only you can read it. The next log
  written removes those older than 7 days.
- `kx edit` and the file-writing actions change files where they are told.
- `kx search`, `symbols`, `img info` and `audio info` read the files in the folder they
  are given. They do not follow a link there to a file elsewhere; they do follow one
  that is given to them by name. Of a `.gitignore` or `.ignore` that is such a link, the
  patterns count, but are not shown.
- `kx eval` interprets Go code with a curated standard library that
  includes `os` (files), but not `os/exec`, `net` or `reflect`; it reaches
  other commands only through `kx.Do`, with the same privileges.
- `kx http` fetches the URL it is given, with a size limit. Given a public
  address, it follows no redirect to your machine or a private network. Behind
  a proxy it can check only an IP address written in the URL.
- `kx ws` sends the messages it is given to the WebSocket it is given, and
  reads the answers, with a size and a time limit.
- `kx mcp` serves every command as an MCP tool over stdio, to the client
  that started it.
- `kx doctor --install ffmpeg` downloads pinned ffmpeg and ffprobe builds
  only with `--yes`, and checks each archive's size and SHA-256 before
  unpacking it.

A Go program can import these tools ([docs/library.md](docs/library.md)). Its check then sees each file,
program and server before a call gets to it, and can refuse. The documentation of package `kap` lists the
exceptions. That is a check too, and not a sandbox: a program that it allows can do all that the user can. Any
other way past that check is a vulnerability: please report it.

Reports about these behaviours are welcome when kx does more than this
list says: for example a path written outside where it was asked to, a
download that skips its digest check, or `kx eval` reaching a package it
should not.

## Releases

Release archives are built by `make dist` and are
reproducible (the same commit gives the same bytes); `SHA256SUMS` lists
their digests.
