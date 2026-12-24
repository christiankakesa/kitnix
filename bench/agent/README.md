# Agent benchmark

Does kx make a coding agent better or cheaper, and how much of its instructions
does the agent need? The same agent does the same tasks three times over:

| Variant | The agent has |
|---|---|
| `none` | its own tools |
| `full` | also kx, on the PATH and over MCP, and [the full instructions](../../docs/agents/CLAUDE.md) |
| `short` | the same kx, and [shorter instructions](short.md): the same rules, but no table of commands |

This is a pilot, to see whether the method works: 3 tasks × 3 variants × 3 runs.
It is too small for conclusions about kx.

| Task | What it asks | A run is right when |
|---|---|---|
| `bar` | how full a health bar is, every half second of a screen recording | at least 46 of 48 values are within 3 points |
| `orders` | one question over a JSON and a CSV file | the three values are exact |
| `split` | the bug behind a failing Go test | the tests pass, and so does one the agent does not see |

`split` is the control: the agent's own tools should do as well there.

## Running it

```sh
make build
go run ./bench/agent                    # the plan; starts nothing
go run ./bench/agent -check             # free: a fake API on this machine
go run ./bench/agent -paid -max-usd 20  # costs money
go run ./bench/agent -report bench/results/agent-…
```

It needs Linux with Claude Code, Go, ffmpeg and bubblewrap (`bwrap`). The runs use your `ANTHROPIC_API_KEY` or
`CLAUDE_CODE_OAUTH_TOKEN`; a login stored in your home folder is not seen.
`-max-usd` is the most to spend in all: no run starts that could pass it, at
`-run-usd` each. Claude Code checks the latter between turns, so a run can go a
little over. It is not part of CI and never will be.

`-check` starts the real agent with a fake model. It shows the size of the
first request of each variant, and fails if

- the variant without kx is told of kx, or finds one in its shell;
- another one is not told, or cannot call kx in the shell or over MCP;
- a run can see the files that another one left in `/tmp`;
- a right answer to a task is not found right;
- a refused key does not stop the runs.

## What is measured

Each run is a line of `runs.jsonl`: right or not and why, tokens (input, cache
writes, cache reads, output), turns, seconds, cost, API retries, calls by tool,
calls of kx, and the versions. Next to it is the transcript of each run. The
table has the median and the range of each task and variant. Wrong runs count in
it: they cost as much.

- Each run has a new work folder, an empty home folder and its own `/tmp`. The user's
  instruction files, settings, memory, MCP servers and shell profile are not
  there.
- The programs on the machine stay, with ffmpeg and the Python packages, for all
  variants. An agent without kx may use them.
- The prompts do not name kx. No web search or fetch.
- All variants do a task before any does it again, so a slow hour touches all.
- An error of the API stops the runs instead of counting as a wrong answer.
- A task takes any right way to its answer: the tests read the bar from the video
  in three ways without kx, and fix the bug in both places where it can be.

`claude plugin eval` was considered: it compares two variants, with and without
a plugin, and its documented results have no token counts or turns.
