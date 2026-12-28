# Troubleshooting

## The agent does not find kx

Desktop apps started from the Dock, the Start menu or a launcher often miss
`~/.local/bin`, or keep the PATH they started with.

1. Restart the app. On Windows, signing out and back in refreshes every program.
2. If that is not enough, use the full path as `command` in the MCP
   configuration: the output of `command -v kx`, or of
   `(Get-Command kx).Source` in PowerShell.

## The agent has kx but does not use it

It needs an instruction file: see
[Add the instruction file](agents/README.md#3-add-the-instruction-file).

**Claude Code and `AGENTS.md`:** Claude Code reads `AGENTS.md` only when the
project has neither `CLAUDE.md` nor `CLAUDE.local.md`. If it has one of them,
add the line `@AGENTS.md` to it.

## The agent still runs the old version

A `kx mcp` server keeps running the version it started with. Restart the
session, or reconnect the server (`/mcp` in Claude Code). If `kx --version` in a
terminal is old too, another kx comes first on your PATH: the install script
names it, and so do `type -a kx` and `Get-Command kx -All`.

## Windows: kx does not start right after an install

An antivirus may scan the new file first. The first launches can then take
minutes or fail with "Access is denied". The installer keeps trying for 3
minutes. If it ends with a warning, wait a few minutes and run `kx --version`.
Nothing needs to be excluded from the scan. Until then, `eval` over MCP can
answer "cannot start kx for the script"; the other tools go on.

## Windows: backslashes or accented letters get lost

- Bash-like shells remove unquoted backslashes. Write paths with `/`, as in
  `C:/dir/file`.
- Windows PowerShell 5.1 turns accented letters into `?` in text piped to a
  program. For `kx edit --stdin`, use Git Bash or MCP.

## "the query needs more than 3.0 GB of memory"

A jq query that collects a lot in one array can need many times the size of the
file. kx stops it before the memory runs out. Let the query print results one by
one (`.[] | …`), or allow more, in GB: `KX_MAX_MEMORY=8 kx json big.json …`.

## A tool call stops after 30 seconds

Some agents limit every tool call (ZCode: Timeout MS, 30 seconds by default).
Raise the limit in the agent. kx has its own, `--timeout`, on the commands that
can take long.

Others, such as Claude Code, give up a call that sends nothing for long (30
minutes). kx up to v0.6.6 was silent until its answer; newer ones report progress
every 10 seconds to an agent that asks for it.

## Requests piped to `kx mcp` get no answer

Up to v0.7.0, a server whose input ended right after the requests ended without
answering them. Now it answers first. A call that still runs one second after the
end of the input is told to stop, and its answer says so: a client that leaves
closes the input, too. For longer calls, keep the input open for as long as they
need: `(cat requests.jsonl; sleep 60) | kx mcp` always takes that minute.

## A small or local model loses track

All tools together take about 7,000 tokens of descriptions. Serve fewer, with
shorter output: `kx mcp --tools core --limit 60`. More in
[Small or local models](agents/README.md#small-or-local-models).

## Something else

Open an [issue](https://github.com/christiankakesa/kitnix/issues) with the exact
command, what happened, what you expected, and the output of `kx doctor`.
