# Output and exit codes

The output of kx is made for agents: short, predictable, and always saying what
to do next. It is a contract, held by golden tests
(`internal/*/testdata/*.golden`).

## Text

- At most `--limit` lines or items (200 by default) and 32 KiB per output.
- Lines over 300 characters are clipped with `…(+N chars)`. `--width N`, on the
  commands that have it, shows more. Query results (`json`, `yaml`, `csv`), `http`
  and `eval` output are not clipped up to 4 KB in all, unless `--width` is given.
- When something is cut, the last line says so and gives the next call:
  `… truncated: lines 1-200 of 1843 shown. next: kx read big.log --lines 201:`.
- An `--offset` after the last line or item is no error: the last line says so, and
  how many there are to show. Only `read` refuses it, with exit code 2, as it does for
  `--lines`.
- Errors are two lines on stderr: `error: …` and `next: …`.

## JSON

`--json` works with every command:

| Result | Shape |
|---|---|
| success | `{"ok":true,"data":…,"page":{…}}` |
| success, not all of it | `{"ok":true,"truncated":true,"data":…,"page":{…,"next":"…"}}` |
| failure | `{"ok":false,"error":{"code","kind","message","next"}}` |

Long strings are clipped as in text, and the whole is capped at 64 KiB: arrays
and long objects are shortened, with a note. A higher `--limit` does not lift the cap;
[`kx.Data` in `kx eval`](commands/run.md) gets all of it, if you give it no `--limit`
and no `--offset`.

`"truncated":true` says that the output is not complete: a limit cut it (`--limit`, the
64 KiB, `--max-per-file`, `--max-entries`, `--max-size`, the middle of a long `run`), or an
error ended it early. It comes before the data, so look for it before you count on a saved
file. `page.next` is the call for the rest, if there is one; else the data or `notes` say
what is missing.

It is about results that kx had and left out, or did not wait for. These do not set it:

- the last page of an `--offset`, though the first ones are missing;
- a string that is clipped: it ends with `…(+N chars)`;
- `tree --depth`: a folder still counts all its files;
- what a command could not or does not read: the data has it in a field such as `skipped`,
  `failed`, `left_out` or `error`;
- a program that `run` left running: the data has `"background":true`.

A command that failed but still has output (HTTP 404, a query error after some
results) gives `"ok":true` with `"exit":N`, and the reason in `"notes"`. JSON has no
infinity and no NaN: they become the largest number and `null`, as in jq.

## Flags

Short flags can be written together: `-il` is `-i -l`.

A flag that takes one value is given once. Repeating it
(`--lines 1:2 --lines 5:6`), or passing a list for it over MCP, is a usage error
(exit 2), so no value is silently dropped. Flags that collect values, such as
`-g`, repeat freely.

## Writing files

Writes are atomic: a temporary file, synced, then renamed. The file's mode is
kept. Folders missing on the way to an output file are made.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | success |
| 1 | nothing found (search, symbols, a query, `read --section`, `http --find`); `diff`, `img compare`: the two differ |
| 2 | usage error: bad flag, argument, regex or range |
| 3 | input not found or unreadable |
| 4 | precondition failed (edit: `--old` missing or not unique; invalid JSON, YAML or CSV; binary file or body; `diff`: all of both folders is left out) |
| 5 | external tool missing |
| 6 | timeout |
| 7 | child process, script or jq query failed; HTTP status 400 or more; WebSocket refused or closed early |
| 8 | size limit hit |
| 10 | internal error (a kx bug) |
