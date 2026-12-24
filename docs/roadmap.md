# Roadmap

Planned improvements to Kitnix. Each finding below was checked against the code.
It is a plan, not a promise.

Effort: S is one small pull request, M a few, L more than that.

| Step | Item | Effort | Needs |
|---|---|---|---|
| 1 | [Decoder tests that always run](#decoder-tests-that-always-run) | S | |
| 1 | [Redirects to private addresses](#redirects-to-private-addresses) | S | |
| 1 | [Old run logs](#old-run-logs) | S | |
| 1 | [One list of grammars](#one-list-of-grammars) | S | |
| 2 | [Agent benchmark](#agent-benchmark) | L | |
| 3 | [Shorter instructions](#shorter-instructions) | M | the benchmark pilot |
| 4 | [Compare and measure images](#compare-and-measure-images) | M | |

## Decoder tests that always run

**Goal:** a change that breaks audio or video decoding fails on GitHub, too, and
not only in the local Docker run.

**Found:** the tests that need ffmpeg skip when it is missing.
`KX_REQUIRE_FFMPEG`, which makes them fail instead, is set only in
`ci/Dockerfile`; `.github/workflows/ci.yml` neither sets it nor installs ffmpeg.
The video tests take 0.3 s there, as they do on a machine without ffmpeg, where
8 of 16 skip. The release workflow runs the same checks. MP3 is compared with
ffmpeg in `internal/audio/ffmpeg_test.go`, Opus is not: its conformance vectors
were run once, when it was adopted.

**Steps:**

1. Install ffmpeg in the `ubuntu-latest` test job and set `KX_REQUIRE_FFMPEG=1`
   there. Correct the "CI runs them" line in `docs/development.md`.
2. Add Opus cases to `TestAgainstFFmpeg`: mono and stereo, at a low and a high
   bit rate, with a lowest signal-to-noise ratio taken from a measurement.

**Done when** the job fails without ffmpeg, and a decoder changed on purpose
fails the Opus test.

## Redirects to private addresses

**Goal:** a public page cannot send `kx http` to a service on the user's machine
or network, or to the metadata address of a cloud server.

**Found:** `internal/httpget/httpget.go` limits how many redirects it follows,
not where they lead. `kx ws` follows none.

**Steps:**

1. When the first address was public, refuse a redirect to a loopback, private
   or link-local one. Check the address that is really connected to, so that a
   host name cannot hide it. Behind a proxy only an address written in the URL
   can be checked; say so in the docs.
2. Name the refused address in the error, and add the rule to `SECURITY.md` and
   `docs/commands/data.md`.

An address the caller typed always works: local development servers and the
DevTools protocol need it. There is no general block and no new flag, because an
agent that has `kx run` can reach those addresses anyway.

**Done when** tests cover public to private (refused), private to private and
public to public (followed), and a host name that resolves to a private address
(refused).

## Old run logs

**Goal:** the full logs of `kx run` and `kx ws` do not pile up, and users know
where they are.

**Found:** `internal/fsx/templog.go` writes them to `kx-runs` in the temporary
folder. Nothing removes them, and `SECURITY.md` does not name the folder. They
can hold anything a program printed.

**Steps:** when a new log is written, remove kx's own logs in that folder that
are older than a set age. Name the folder and the age in `SECURITY.md` and
`docs/commands/run.md`.

**Done when** a test shows that old logs go, and that recent logs, other files
and links stay.

## One list of grammars

**Goal:** a language added to `kx symbols` cannot be missing from a build or from
the docs.

**Found:** the languages are written in `internal/symbols/treesitter.go`, the
`Makefile`, `.github/workflows/ci.yml`, `.golangci.yml` and
`docs/commands/files.md`. Only comments keep them in step.

**Steps:**

1. A test that compares these lists with the languages in the code.
2. A recipe in `CONTRIBUTING.md` for adding a grammar: the license check, the tags
   query, an example file with golden output, and the lists above.

**Done when** removing one language from any list fails the test.

## Agent benchmark

**Goal:** find where kx saves an agent tokens and turns, and where it wastes them,
so that those places can be fixed. [benchmarks.md](benchmarks.md) measures
milliseconds only.

**Variants:** the same agent, model and tasks, with no kx, with the full
instructions, and with the [short ones](#shorter-instructions).

**Measured for each run:** input, cached input and output tokens, each on its
own; turns, time and cost; and success, decided by a script. For every task, the
median and the spread.

**Steps:**

1. Choose the harness. `claude plugin eval` runs cases with and without a plugin,
   several times, with graders and a cost limit. Check that it reports tokens and
   turns, can run a real `kx`, and can compare three variants. If not, write a
   small runner in Go in `bench/agent/`.
2. Keep the baseline clean: the runs without kx must not see the user's own
   instruction files, MCP servers or settings.
3. Pilot with three tasks, three runs of each variant: how full a bar is over time
   in a screen recording; a question about a JSON and a CSV file; and a small code
   fix, where the agent's own tools should do as well.
4. Write the full set of 8 to 10 tasks, two or three of them tasks where kx should
   not help. Do not tune kx on them.
5. Fix the waste that the pilot shows in kx and its instructions, then run the
   full set.

It runs by hand, never in the normal CI: it costs money and needs a key.

**Done when** one command runs it with any user's own key, and each waste found
is fixed or has an issue.

## Shorter instructions

**Goal:** use fewer tokens for the instructions in every session.
`docs/agents/AGENTS.md` is about 8 KB.

**Steps:**

1. Write a short variant: all the rules, and `kx help <command>` in place of most
   of the command table. The rules stay, since several come from real mistakes.
2. Measure it in the benchmark, together with a variant that names kx only for
   data, media and running programs. Agents often have good tools for files.
3. Make the better one the default, and keep the three agent files in step
   (`TestAgentFilesMatch`).

**Done when** the default uses fewer tokens and solves as many tasks.

## Compare and measure images

**Goal:** an agent can check a picture without writing a program.

**Steps:**

1. `kx img` compares two images: how many pixels differ and by how much, inside or
   outside a region, with one image placed at an offset, and a picture of the
   differences on request.
2. `kx img` measures one image: the colour at given points, and the mean colour,
   saturation and brightness of a region.

**Done when** each of these checks needs one call.
