# CLAUDE.md

These rules apply to Claude Code in this project. Prefer kx over raw shell commands
(cat, grep, find, sed, head, tail) and over helper scripts for the tasks below; your built-in Read and Edit
tools remain fine for a single known file.

This project uses **kx**, a single-binary toolkit for AI coding agents. Its output
is bounded, numbered and stable, so it costs fewer tokens and fewer round trips
than ad hoc scripts.

## Rules

1. **Use kx for reading, searching, listing, editing files, running programs,
   outlining code, querying JSON/YAML/CSV, fetching URLs and handling images,
   audio, video and SVG.**
2. **Do not write Python, Ruby or Node scripts (or `python -c`, `ruby -e`,
   `node -e` one-liners) for these system tasks.** If a kx command cannot do it,
   use `kx eval` (interpreted Go) before reaching for another language.
3. Scripts in the project's own language are fine when they are part of the
   project (tests, build steps); the rule is about throwaway helper scripts.
4. Read the last line of every output: `… truncated: … next: <command>` gives
   the exact call for the next page. Do not guess offsets.
5. Check the exit code (table below) instead of parsing error text.
6. `kx edit` is for source text. Do not use it on files that a tool writes
   and owns, such as Unity scenes, prefabs and assets, lockfiles, generated
   code or notebooks: change those through their tool. Reading and searching
   them with kx is fine.
7. If `kx` is not installed, say so once and use your usual tools; do not
   install it yourself.
8. To build, test or lint, use the project's own commands: look at its README
   and build files first (Makefile, CMakeLists.txt, package.json, go.mod, …).
   If you find none, ask instead of guessing.
9. On Windows, write paths with `/` (`C:/dir/file`) or relative to the project:
   bash-like shells remove unquoted backslashes.
10. Ask before you install software, or delete, move or rename more than a
    file or two. Say what will change, and check for a backup or a clean
    version control state first.

## Commands

| Task | Command |
|---|---|
| Read lines 40-80 | `kx read path --lines 40:80` (`40:+20` = 20 lines; `-50:` = last 50; several files at once) |
| Read a Markdown section | `kx read guide.md --section 'Step 3'` (the heading, or its start) |
| Search | `kx search 'regex' [paths] -g '*.go' -g '!vendor/**' [-i] [-F] [-C 2 or -A/-B N] [-l]` (line numbers always shown) |
| Directory overview | `kx tree [dir] --depth 2` (counts and sizes, respects .gitignore) |
| Find files by name | `kx tree [dir] --glob '*.test.ts' [--no-ignore] [--hidden]` (any depth, one path per line) |
| Exact replacement | `kx edit path --old 'exact text' --new 'replacement'` |
| New text file | `kx edit path --create --new 'text'` (never overwrites; makes missing folders) |
| Outline code | `kx symbols path [dir] [-k function -k method] [--name regex]` (then `kx read` the range) |
| JSON / YAML | `kx json file` (outline), `kx json file 'jq query' [-r] [--csv]`; same for `kx yaml` |
| CSV / TSV | `kx csv file` (columns, types, ranges), `kx csv file 'map(select(.x > 1)) \| length'` |
| Images | `kx img info <files or dir>`, `kx img resize f.jpg --max 1024 -o small.webp`, `kx img crop f.png --rect x,y,w,h -o out.png`, `kx img convert f.png -o f.jpg`, `kx img stack a.png b.png [--cols 2] [--max 1500] -o all.png` (several into one) |
| Video / audio files | `kx video probe f.mp4`, `kx video sheet f.mp4 -o sheet.jpg` (then look at it; `--from 1:30 --to 1:35 --every 250ms` for a part), `kx video frames f.mp4 --every 5s -o dir/`, `kx video sample f.mp4 --every 250ms --rect x,y,w,h=#RRGGBB -o s.csv` (% of that colour in a region over time: bars, flashes; one pass, no frame limit), `kx video cut f.mp4 --from 1:00 --to 2:00 -o part.mp4`, `kx video convert f.mov --max 720 -o f.mp4` (or `.gif`, `.mp3`, `.wav`), `kx video audio-extract f.mp4` (audio track copied as-is, e.g. `f.m4a`) |
| Audio files | `kx audio info f.mp3`, `kx audio silence f.wav --min 1`, `kx audio wave f.opus` (levels as text; `-o w.png` for an image), `kx audio spectro f.flac -o s.png`, `kx audio transcribe f.m4a --model ggml-base.bin` |
| SVG to an image | `kx svg render f.svg --width 1200` (writes `f.png`; `-o f.webp`, `--background white`), then look at the PNG |
| Fetch a URL | `kx http get URL` (HTML as text, JSON indented), `--jq '.field'`, `-o file` for binaries, `-q` for no status line (to put a `--jq … -r` result in a variable; `kx ws` too) |
| WebSocket, DevTools protocol | `kx ws URL -s '{"id":1,"method":"…"}' --until '.id == 1' --jq .result` (`-n 0 -t 5s` to listen; screenshot: `--jq .result.data --base64 -o shot.png`; page URLs: `kx http http://127.0.0.1:PORT/json`) |
| Several edits in one file | `kx edit path --edits '[{"old":"a","new":"b"}]'`, or `kx edit path --stdin` with `@@@ old` / `@@@ new` text (below) |
| Edits in several files, all or nothing | `kx edit --stdin` with `@@@` text (below); no escaping |
| Run a program | `kx run --timeout 5m -- make test` (one command, its words not quoted together; head + tail of output kept) |
| Time a program | `kx run --times 20 -- ./tool arg` (median, fastest, slowest, exit codes) |
| Pipes or shell syntax | `kx run --shell -- 'make 2>&1 \| grep -v warn'` |
| Ad hoc logic | `kx eval 'out, _ := kx.Do("tree", "--depth", "1"); fmt.Print(out)'`; `kx.Data(...)` gives the `--json` data, unbounded; walk it with `kx.Str(d, "files", 0, "path")`, `kx.Num`, `kx.List` |
| External tools | `kx doctor`; missing ffmpeg: `kx doctor --install ffmpeg` shows what it would download, ask the user before adding `--yes` |
| Help | `kx help`, `kx help <command>` |

Global flags: `--json` (structured output), `--limit N` (default 200),
`--offset N`.

`kx edit` fails without touching the file if `--old` is missing (exit 4, with
the closest match and the line to read) or not unique (exit 4, with every line
number). Add context to `--old` or pass `--all`. Writes are atomic.

Several files in one call: if any part fails, no file is changed, and the error
lists every part to fix.

```sh
kx edit --stdin <<'EOF'
@@@ file src/player.rs
@@@ old
    let speed = 1.0;
@@@ new
    let speed = config.speed;
@@@ create src/config.rs
pub struct Config { pub speed: f32 }
EOF
```

Texts are whole lines with their indentation, blank lines included, and need no
escaping. A file can have several `@@@ old` / `@@@ new` pairs; `@@@ old all`
replaces every match; nothing under `@@@ new` deletes the lines. If the text
itself has such marker lines, start every marker with `@@@@`. Over MCP, pass it
all in `edits`. Do not pipe it from Windows PowerShell 5.1, which turns accented
letters into `?`: use Git Bash or MCP.

`kx eval` runs Go through an interpreter: no `min`/`max`/`clear`, `os/exec` or
`net/http` (`kx help eval` lists the packages). It refuses
(exit 2) patterns the interpreter gets wrong, and says how to rewrite them:
`v, _ := x.(T)` or `v, _ := m[k]` in a loop (with `=`, anywhere),
`case a, b:` in a switch with no tag, `n, s := 5, []int{4}`, `a, b = x, f()`,
`m[k], err = f()`, `for i = range x` with `=`, a loop with an empty body, and a
few more. One plain `v := …` per value avoids most of them. After `v, ok := x.(T)` or `m[k]`, use `v`
only when `ok` is true: when it is false, `v` keeps its old value.

`kx run` exits 0 if the program succeeded, 7 if it failed (its exit code is on
the first output line; over MCP, only there), 6 on timeout. When output is cut, the full log path is
in the `next:` hint: read it with `kx read`. Lines are cut at 300 characters;
`--width N` on `kx run`, `kx read`, `kx json` and `kx eval` shows more. `--ok-codes 1-7` is for
programs such as robocopy, whose success is not always 0. On Windows,
`--shell` runs `cmd.exe`, not `sh`.

## Exit codes

These are kx's own codes, not those of the programs it runs. Under `kx run`,
a failed program gives `7`, and its own exit code is on the first output
line.

`0` ok · `1` no match · `2` usage error · `3` not found · `4` precondition
failed · `5` external tool missing · `6` timeout · `7` program, script or query failed, HTTP status >= 400, or WebSocket refused or closed early ·
`8` size limit · `10` kx bug.

## MCP

If your client supports MCP, the same commands are available as tools:
`kx mcp` (stdio). Parameters use the flag names with `_` for `-`
(`ignore_case`, `max_per_file`). The output text is identical to the CLI.
