# Roadmap

Planned improvements to Kitnix. What is done is in the
[releases](https://github.com/christiankakesa/kitnix/releases). It is a plan, not a
promise.

Effort: S is one small pull request, M a few, L more than that.

| Step | Item | Effort | Needs |
|---|---|---|---|
| 1 | [Agent benchmark](#agent-benchmark) | L | |

## Agent benchmark

**Goal:** find where kx saves an agent tokens and turns, and where it wastes them,
so that those places can be fixed. [benchmarks.md](benchmarks.md) measures
milliseconds only.

**Variants:** the same agent, model and tasks, with no kx and with kx and its
instructions; other instructions when they are to be compared.

**Measured for each run:** input, cached input and output tokens, each on its
own; turns, time and cost; and success, decided by a script. For every task, the
median and the spread.

**Steps:**

1. Fix the waste that the pilot of [bench/agent](https://github.com/christiankakesa/kitnix/blob/main/bench/agent/README.md)
   showed: on three small tasks, the agent was right every time with and without
   kx, and needed more tokens and turns with it.
2. Run the full set of eight tasks. Do not tune kx on them.

It runs by hand, never in the normal CI: it costs money and needs a key.

**Done when** one command runs it with any user's own key, and each waste found
is fixed or has an issue.
