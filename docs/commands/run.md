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
log file named there; `--save FILE` puts it where you want. If that file cannot be
written whole (a full disk), kx says so, and with `--save` it exits 7.

- `--shell` uses `sh -c`, and `cmd /C` on Windows.
- `--times N` runs one after the other, up to 1000 times. `--timeout` is for each
  run, and the first timeout stops the series. The output shown is that of the
  first failed run, else of the last. Times include starting the program.
- On Windows, `bash` is often the launcher of WSL, which replaces `$variables`
  before the script runs. kx says so when that can matter: use the full path of
  Git Bash, or `wsl.exe -e bash -c "..."`.
- If the program ends but something it started goes on in the background, kx waits
  2 seconds for more output, then returns the program's own result and says so.
- On Windows, a timeout stops the program itself, not the programs it started.

## eval

Go code without a file or a compiler, for logic that no single command covers:

```sh
kx eval 'for i, w := range strings.Fields("a b") { fmt.Println(i, w) }'
kx eval 'out, _ := kx.Do("search", "TODO", "-c"); fmt.Print(out)'
kx eval 'd, _ := kx.Data("tree"); fmt.Println(kx.Num(d, "files"))'
kx eval -f script.go
```

- A snippet is the body of `main`; a final expression is printed.
- `kx.Do` runs a kx command and returns its text. `kx.Data` returns its `--json`
  data, not shortened.
- `kx.Get`, `kx.Str`, `kx.Num` and `kx.List` walk that data by key and index:
  `kx.Str(d, "files", 0, "path")`, or `kx.Str(d, "files.0.path")` when no key has
  that exact name.
- Each script runs in a process of its own. If it crashes, with a panic in a
  goroutine or an endless recursion, the output so far is shown with exit 7, and
  the MCP server goes on.
- `kx help eval` lists the packages. There is no `os/exec`, `net` or `reflect`:
  use `kx.Do("run", …)`, `kx.Do("http", …)` and `kx.Do("ws", …)`.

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
    also with a call. Give each variable its own assignment. `a, b := f(), g()`,
    `a, b = b, a` and `v, err := f()` are fine.
  - `m[k], err = f()` stores nothing in a map: write `v, err := f()`, then
    `m[k] = v`. Slices are fine; where kx cannot tell which of them it is, it
    refuses, too.
  - `for i = range x`, with `=`, does not set the `i` of outside the loop: use
    `:=` and copy it.
  - A loop with an empty body, `for range c {}`, ends the script there: write
    `continue` in it. `for f() {}` is fine.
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
