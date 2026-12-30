# Agent benchmark

Does kx make a coding agent better or cheaper? The same agent does the same
tasks with each of these:

| Variant | The agent has |
|---|---|
| `none` | its own tools |
| `mcp` | also kx, on the PATH and over MCP, but no instructions that name it |
| `kx` | also kx, on the PATH and over MCP, and [its instructions](../../docs/agents/CLAUDE.md) |

To compare other instructions, add a line to `variants` in `claude.go`.

Shorter instructions, naming kx only for data, media and running programs, were tested
on the pilot tasks. The agent solved every task with both versions. Since the shorter
one showed no meaningful benefit, the instructions remain unchanged.

## The full set

| Task | What it asks | A run is right when |
|---|---|---|
| `calls` | replace a deprecated method in 24 files that use it in eight ways | it is gone, and a test the agent does not see finds that all 48 callers return the same |
| `configs` | which containers in 62 YAML files have no memory limit, or a setting that does not exist | the list is exact |
| `pauses` | the long pauses in a recording of 3 minutes | all are there, each within 0.15 s |
| `photos` | JPEG versions of 12 images for the web, without the blank ones, and a list of them | sizes, contents and list are right |
| `routes` | which of 48 web routes change data without a permission check, over 39 Go files | the list is exact |
| `schedule` | a function written from a specification | a test the agent does not see passes |
| `slides` | when each slide of a video appears, and which shape it shows | all are there, each within 0.3 s |
| `suite` | the bugs behind a check that prints 8,000 lines and fails for 7 records | the check passes, and so does a test the agent does not see |

`routes` and `schedule` are controls: there is little that kx could do better than
the agent's own tools. Its instructions still cost tokens there.

All files are made by the program, the same ones each time. The tests solve each
task without kx, from the files alone, and hand in likely wrong results too, which
must not be found right.

**kx is not tuned on these tasks.** When a change to kx comes from what a run of one
of them showed, that task moves to the pilot, and a new one takes its place.

## The pilot tasks

`bar` (how full a health bar is over time in a video), `orders` (a question over a
JSON and a CSV file) and `split` (the bug behind a failing Go test) were used to
improve kx. They are for trying out a change to kx or its instructions:
`-tasks pilot`. The report keeps them in a table of their own.

## Running it

```sh
make build
go run ./bench/agent                    # the plan; starts nothing
go run ./bench/agent -check             # free: a fake API on this machine
go run ./bench/agent -paid -max-usd 40  # costs money
go run ./bench/agent -tasks pilot       # the pilot tasks; or names, such as bar,suite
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
- a variant gets the instructions of kx without having them in `variants`, or the other
  way round;
- a run can see the files that another one left in `/tmp`, or this repository, which
  has the answers;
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
  in three ways without kx, for example, and find the pauses with four limits.
- A run that reaches `-run-usd` ($2) or `-timeout` (20 minutes) counts as wrong.
  The dearest run of the pilot cost $0.17 and took half a minute. If a run of the
  full set gets near a limit, raise it and start again.

`claude plugin eval` was considered: it compares two variants, with and without
a plugin, and its documented results have no token counts or turns.
