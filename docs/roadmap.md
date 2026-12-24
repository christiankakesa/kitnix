# Roadmap

Planned improvements to Kitnix. What is done is in the
[releases](https://github.com/christiankakesa/kitnix/releases). It is a plan, not a
promise.

Effort: S is one small pull request, M a few, L more than that.

| Step | Item | Effort | Needs |
|---|---|---|---|
| 1 | [Agent benchmark](#agent-benchmark) | L | |
| 2 | [Shorter instructions](#shorter-instructions) | M | the benchmark pilot |
| 3 | [Compare and measure images](#compare-and-measure-images) | M | |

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

1. Run the pilot of [bench/agent](https://github.com/christiankakesa/kitnix/blob/main/bench/agent/README.md) with Claude Opus 5.6:
   three tasks, three runs of each variant.
2. Write the full set of 8 to 10 tasks, two or three of them tasks where kx should
   not help. Do not tune kx on them.
3. Fix the waste that the pilot shows in kx and its instructions, then run the
   full set.

It runs by hand, never in the normal CI: it costs money and needs a key.

**Done when** one command runs it with any user's own key, and each waste found
is fixed or has an issue.

## Shorter instructions

**Goal:** use fewer tokens for the instructions in every session.
`docs/agents/AGENTS.md` is about 8 KB.

**Steps:**

1. Measure the [short variant](https://github.com/christiankakesa/kitnix/blob/main/bench/agent/short.md) in the benchmark: all the
   rules, and `kx help <command>` in place of the command table. The rules stay,
   since several come from real mistakes.
2. Measure a variant that names kx only for data, media and running programs.
   Agents often have good tools for files.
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
