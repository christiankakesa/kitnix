# Run: programs and scripts

`run` and `eval`, and `doctor`, which checks the external tools kx uses.

## run

```sh
kx run --timeout 5m -- go test ./...             # the head and tail of the output
kx run --shell -- 'make 2>&1 | grep -v warn'     # pipes and shell syntax
kx run --times 20 -- ./tool arg                  # median, fastest, slowest
kx run --ok-codes 1-7 -- robocopy src dst        # these exit codes are fine too
```

```console
$ kx run --limit 8 -- go test ./internal/core ./internal/gitignore -v
exit 0 in 366ms, 74 lines
=== RUN   TestHelpLengths
--- PASS: TestHelpLengths (0.00s)
… 66 lines omitted. next: kx read /tmp/kx-runs/run-20261218-023048-1040840137.log --lines 3:10
    --- PASS: TestIgnored/crlf (0.00s)
    --- PASS: TestIgnored/question_mark (0.00s)
=== RUN   TestWithDoesNotMutate
--- PASS: TestWithDoesNotMutate (0.00s)
PASS
ok  	github.com/christiankakesa/kitnix/internal/gitignore	0.002s
```

kx exits 0 if the program succeeded and 7 if it failed; the program's own exit
code is on the first line. When lines are left out, the full output is in the
log file named there, which is removed after 7 days, when kx writes another one;
`--save FILE` puts it where you want and is never removed. If that file cannot be
written whole (a full disk), kx says so, and with `--save` it exits 7. Over MCP
there is no exit code of kx: the first line has the program's, and a failed
program is an error result. Every 10 seconds, a call that still runs says so to a
client that asks for progress, so that a long, silent program is not given up.

- `--shell` uses `sh -c`, and `cmd /C` on Windows. `sh -c 'script'` given with
  `--shell` runs once, as it is.
- `--times N` runs one after the other, up to 1000 times. `--timeout` is for each
  run, and the first timeout stops the series. The output shown is that of the
  first failed run, else of the last. Times include starting the program. If the
  series ends early, also by Ctrl-C, the runs that were done are reported.
- On Windows, `bash` is often the launcher of WSL, which replaces `$variables`
  before the script runs. kx says so when that can matter: use the full path of
  Git Bash, or `wsl.exe -e bash -c "..."`.
- Lines in UTF-16, such as the messages of `wsl.exe`, are shown and logged as
  UTF-8, also between lines that are UTF-8 already.
- If the program ends but something it started goes on in the background, kx waits
  2 seconds for more output, then returns the program's own result and says so.
- A timeout stops the program with what it started, and so does Ctrl-C. What has left
  the group of the program on purpose goes on, as with `setsid` on Linux. Without
  `--json`, the output says which of them ended the program.

## eval

Go code without a file or a compiler, for logic that no single command covers:

```sh
kx eval 'for i, w := range strings.Fields("a b") { fmt.Println(i, w) }'
kx eval 'out, _ := kx.Do("search", "TODO", "-c"); fmt.Print(out)'
kx eval 'd, _ := kx.Data("tree"); fmt.Println(kx.Num(d, "files"))'
kx eval -f script.go
```

- A snippet is the body of `main`; a final expression is printed.
- `kx.Do` runs a kx command and returns its text, up to 200 lines unless you give
  a `--limit`. When `http` gets an error page, the error has the status, and the
  text returned has the page.
- `kx.Data` returns the `--json` data of a command, all of it. Give no `--limit`
  or `--offset`, unless you want a page (its lines are cut at 1 MiB). If a query
  or a nested script fails on the way, you get the results so far and an error; a
  query without enough time or memory gives only the error, and so does a `read`
  of more than about 100 MiB of lines (less if they are very short).
- Some commands leave out a part and say so in the data: `run` keeps the start
  and the end of the output (`omitted`), `tree` without `--glob` shows 2 levels
  and 30 entries per folder (`more`; see `--depth` and `--max-entries`), and
  `search` skips files over 50 MB (`skipped`).
- `kx.Get`, `kx.Str`, `kx.Num` and `kx.List` walk that data by key and index:
  `kx.Str(d, "files", 0, "path")`, or `kx.Str(d, "files.0.path")` when no key has
  that exact name.
- Each script runs in a process of its own. If it crashes, with a panic in a
  goroutine or an endless recursion, the output so far is shown with exit 7, and
  the MCP server goes on. If that process cannot start, the MCP server does not
  run the script and says why.
- `kx help eval` lists the packages. There is no `os/exec`, `net` or `reflect`:
  use `kx.Do("run", …)`, `kx.Do("http", …)` and `kx.Do("ws", …)`. For images there is
  `kx.Do("img", …)`.

The interpreter (yaegi v0.16.3) has its own limits:

- The `min`, `max` and `clear` builtins are missing.
- Where it crashes on code that Go rejects, such as `c["key"]` on a value of type
  `any`, kx reports Go's own error and what to write instead.
- Some of its bugs give wrong answers without an error, so kx refuses such scripts
  (exit 2) and shows the rewrite.
  - A two-value type assertion or map lookup that fails (`v, ok := x.(T)`,
    `v, ok := m[k]`) leaves `v` with the value it had, instead of the zero
    value; `ok` is right
    ([yaegi#1795](https://github.com/traefik/yaegi/issues/1795)). kx refuses
    `v, _ := …` and `var v, _ = …` in a loop (a `goto` in the function counts
    as one), where `v` keeps the previous iteration's value, and `v, _ = …`
    anywhere. Name `ok` and check it, write `v := m[k]` for a map
    (one value gives the zero value), or use the accessors. With `ok` named,
    use `v` only when `ok` is true, or set it yourself.
  - In a switch with no tag, `case a, b:` tests only `a`
    ([yaegi#1789](https://github.com/traefik/yaegi/issues/1789)): write `a || b`.
  - An assignment of several values can lose some: `n, s := 5, []int{4}` leaves
    `n` at 0, and `a, b = x, f()` leaves `a` as it was. kx refuses `:=` and `var`
    with a literal such as `[]T{…}` or a receive `<-c` among other values, and `=`
    also with a call. `n, seen := 0, map[string]bool{}` is fine outside a loop, and
    so are `a, b := f(), g()`, `a, b = b, a` and `v, err := f()`.
  - `m[k], err = f()` stores nothing in a map: write `v, err := f()`, then
    `m[k] = v`. Slices are fine; where kx cannot tell which of them it is, it
    refuses, too.
  - `a, c := b, a` with an `a` from before, `k, m[k] = x, y`, and `return b, a` or
    `return a / b, a % b` with named results use a value that was just replaced.
    Swapping elements, `s[i], s[j] = s[j], s[i]`, is fine.
  - `s[i] = <-c` sets nothing, and neither does `v = T{…}` of a struct for a `v`
    that a closure or a pointer shares: use a new variable, `t := T{…}; v = t`.
  - `m[k] = -x` into a value of type `any` can end the script: write `v := -x` first.
  - A function deferred in a loop sees the last turn. So does a closure that is
    kept, or a deferred call, for `v := []T{…}` in the loop, and a kept closure for `j` in `for i, j := …`.
  - `for i = range x`, with `=`, does not set the `i` of outside the loop, and
    `case v = <-c:` in a select does not set `v`: use `:=` and copy it.
  - A loop with an empty body, `for range list {}`, ends the script there: write
    `continue` in it. Over a channel it is fine, and so is `for f() {}`.

  These are the ones known so far. Check a result that matters another way.
- `os.Stdout`, `os.Stderr` and `os.Stdin` are kx's captured streams, and stdin is
  empty. Relative paths start from the process's working directory.
- Paging with `--offset` runs the script again.

## doctor

```sh
kx doctor                                # ffmpeg, ffprobe, whisper.cpp: found or not
kx doctor --install ffmpeg               # shows what it would download
kx doctor --install ffmpeg --yes         # downloads it into ~/.kx/bin
```

kx looks for each tool in its variable (`KX_FFMPEG`, `KX_FFPROBE`,
`KX_WHISPER`), then `~/.kx/bin`, then the PATH.

`--install` gets pinned static GPL builds of ffmpeg and ffprobe, checks their
size and SHA-256 before unpacking, and extracts only those two programs:

| System | Build | Version |
|---|---|---|
| Linux | ffmpeg-static b6.1.1 | 7.0.2 |
| macOS on Intel, Windows x64 | ffmpeg-static b6.1.1 | 6.1.1 |
| macOS on Apple silicon | ffmpeg-static b6.1.1 | 6.0 |
| Windows arm64 | BtbN, November 2026 | 8.1.3 |

All six downloads were checked on 2026-12-18, but only the Linux x64 one was
run. All can encode x264, Opus, Vorbis and MP3; the Windows arm64 one has no VP8
or VP9, so no `.webm`. They are older than most distributions' ffmpeg: set
`KX_FFMPEG` and `KX_FFPROBE` to use another build.
