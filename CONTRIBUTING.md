# Contributing

Thank you for helping. Kitnix is the project, `kx` its command. The set of
commands is small on purpose: every command saves an agent
tokens or round trips, and every dependency is justified.

## Getting started

You need Go 1.27 or newer and make; Docker can stand in for every other
tool. [docs/development.md](docs/development.md) has
the details.

```sh
make dev-tools        # what this machine has, and what needs it
make check            # vet, lint, cgo guard, tests
make check DOCKER=1   # the same in the development image
make dev-ci-run       # everything CI runs, in Docker
```

## Rules the project keeps

- **Pure Go, no cgo.** Every build uses `CGO_ENABLED=0`, and CI fails
  otherwise. External programs (ffmpeg, ffprobe, whisper.cpp) are run as
  subprocesses, never linked.
- **Dependencies are justified.** Before adding a module, check its
  license, its maintenance and that it is pure Go, then add a row to
  [DEPENDENCIES.md](DEPENDENCIES.md) saying why, what it costs (binary
  size, startup) and what was rejected. Run `make notices` and commit
  `THIRD_PARTY_NOTICES`.
- **The output contract holds.** Dense text by default, `--json` on
  request, at most 200 lines with the command for the next page, errors
  that say what to do next, stable exit codes, atomic writes. `kx help`
  stays within 30 lines and `kx help <command>` within 15 (tested).
- **CLI and MCP stay the same.** A command is written once, in
  `core.Command`; the MCP tool is generated from it. A new command needs a
  case in `TestSameOutputAsCLI` (`internal/mcpserver`), which fails until
  it has one. Give an argument or flag with a fixed set of values its
  `Values`, so MCP clients see them as an enum. Examples must also parse
  as MCP calls (`TestExamplesAsCalls`).
- **Golden files are the contract.** After an intended output change, run
  `make golden-update` and review the diff in the same change.
- **Generated files are committed.** Regenerate them with their make
  target (`make notices`, `make symbols`, `make webp-fixtures`,
  `make fonts`) rather than by hand.
- **English everywhere**, and an `SPDX-License-Identifier: Apache-2.0` line
  at the top of every source file (`make spdx-check`).

## Pull requests

Keep a pull request to one change, with tests, and say in its description
what an agent gains from it (tokens, round trips, a clearer error). CI must
pass on Linux, macOS and Windows.

## License

kx is licensed under the Apache License 2.0. Unless you state otherwise,
any contribution you submit is licensed under the same terms (section 5 of
the license).
