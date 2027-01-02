# Files: read, search, compare and change code

`read`, `search`, `tree`, `edit`, `diff` and `symbols`. Directories are read with their
`.gitignore`; `--no-ignore` and `--hidden` include the rest.

## read

```sh
kx read main.go                          # numbered lines, 200 at most
kx read main.go --lines 40:80            # also 40:+20, 40:, :20, -50: (the last 50)
kx read a.go b.go
kx read GUIDE.md --section 'Step 3'      # one part of a Markdown file
```

`--section` takes a heading: matched whole, else by its start, else anywhere in
it, ignoring case. `'## Notes'` asks for that level. It shows the text up to the
next heading of the same or a higher level. No match (exit 1) or several
(exit 4) list the headings with their line ranges.

## search

```sh
kx search 'func \w+Handler' internal -g '*.go'
kx search 'TODO' -l -g '!vendor/**'      # file names only, without vendor
kx search -F 'a.b(c)' -C 2               # literal text, 2 lines around
kx search 'error' -i -c                  # count per file
kx search -o 'v\d+\.\d+' app.min.js      # the matches alone, not their lines
git log | kx search 'fix' -              # the text piped to it
```

```console
$ kx search 'func Apply' -g '*.go'
internal/edit/edit.go
69: func Apply(path, content string, edits []Edit) (string, []Change, error) {
1 match in 1 file (163 files scanned)
```

Patterns use Go's RE2 syntax: no lookaround, no backreferences.

`--glob` can be given several times. One without a `/` is matched against file
names. One with a `/` is matched against the path as the output shows it, and
against the path below the searched folder: in `kx search ask tools`,
`-g '!tools/old/**'` and `-g '!old/**'` do the same. `**` finds folders below the
searched one only: `-g '!**/build/**'` leaves out each build folder in a project,
also when the project itself is stored in `/home/me/build/app`. If no file passes,
a hint counts the files there by extension and names up to three with a similar
name. `kx tree --glob` works the same way.

`-o` shows each match alone, after its line number, so a line can be there several
times. With `-c` it counts the matches, not the lines that have one.

A line over 240 characters is cut around the match. `--width N` shows more, and a
hint names the N that shows the matching lines whole, up to 16 KB. Without a path,
kx searches the folder also when text is piped to it, and a note says so.

The last line also counts what was not searched: binary files, files over 50 MB,
files and directories that cannot be read, and [links that lead out](#links). It names
dot files and dot directories, too, up to three of them: `2 skipped without --hidden:
.github/, .editorconfig`. A dot directory counts as one, since kx does not look what is in
it; with a `--glob` for files, the files that match come first. What an ignore file names is not
counted, as `--hidden` alone does not search it. With `--json` they are all under `skipped`. If
nothing you named can be read, the exit code is 3, not 1.

### Links

`search` and `symbols` read what a link in a folder leads to only if it is a file in one of
the folders you name, or a file you name. Of the others they show the link and its target:

```console
$ kx search 'func Setup' tests
no matches (12 files scanned, 1 link leads out, followed only if named: tests/setup.go -> shared/setup.go)
```

To read such a file, name the link or its target: `kx search 'func Setup' tests shared`.
Links to folders are not followed either, and are not listed. `kx img info` and
`kx audio info` do the same with a folder.

A link can be made to lead a long way round through others, to keep a program busy. After
4,096 steps kx gives up: it shows such a link without its target, does not write through
it, and does not go up from it, as in `link/..`. It still reads a file that you name so.

## tree

```sh
kx tree                                  # 2 levels, with file counts and sizes
kx tree internal --depth 3 --dirs
kx tree cmd internal                     # several folders, one after the other
kx tree --glob '*.test.ts'               # find files by name, at any depth
kx tree --glob '*' --times --limit 10    # the 10 files changed last
```

`--times` shows when each file was last changed, in local time, and the time now to
compare it with. A folder has the time of its newest file, also when `--depth` or
`--max-entries` hides it; dot files and ignored files count only with `--hidden` and
`--no-ignore`. Links and folders without files have no time. With `--glob`, the files
are listed newest first. For one file: `kx tree dir -g name --times`. With `--json`,
the times are `modified` and `now`. A git clone or checkout writes the files anew, so
they have its time, not that of the commit.

```console
$ kx tree src --glob '*.go' --times --limit 2
12 files, 41.2 KB; newest first, now 2026-12-27 14:05:10 +0800
src/ws.go 21.0 KB  2026-12-27 14:03:22
src/conn.go 9.5 KB  2026-12-23 20:11:15
… truncated: files 1-2 of 12 shown. next: kx tree src --glob '*.go' --times --limit 2 --offset 2
```

A directory that cannot be read says `not readable` (`unreadable` with `--json`)
instead of its counts; with `--glob`, the last line names it.

Of several folders, those that cannot be listed are named on a `skipped:` line; the
call fails only when that is all of them. `--json` then has `roots` instead of
`root`, `skipped`, and totals over all folders. A folder given twice, or together
with one that contains it, is shown twice but counts once in the totals; `--glob`
lists each file once.

## edit

One exact replacement. If the text is missing, or is there more than once,
nothing is written, and the error shows where to look:

```console
$ kx edit main.go --old 'fmt.Println' --new 'println'
error: --old found 2 times in main.go (L24, L25)
next: add surrounding lines to --old so it is unique, or pass --all to replace all 2
```

```sh
kx edit main.go --old 'x := 1' --new 'x := 2'
kx edit main.go --old 'foo' --new 'bar' --all --show
kx edit notes/todo.md --create --new '# To do'     # never overwrites
```

### Several files, all or nothing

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

- If any part fails, no file is changed, and the error lists every part to fix.
- The texts are whole lines with their indentation. Nothing needs escaping, and
  blank lines count.
- A file can have several `@@@ old` / `@@@ new` pairs. `@@@ old all` replaces
  every match; nothing under `@@@ new` deletes the lines.
- `@@@ old part` replaces text that may start and end inside a line, such as one
  cell of a long table row. It must be there exactly once, like the other texts.
  The line break after its last line is not part of it: to delete a whole line,
  use `@@@ old`.
- If the text itself has such marker lines, start every marker with `@@@@`.
- For one file, `kx edit src/player.rs --stdin` takes the same text without the
  `@@@ file` line.
- Over MCP, pass the same text in `edits`.
- A crash or power cut in the middle of the final swap can leave some files
  changed. Each file is then entirely old or entirely new.

`--edits` also takes JSON, for one file:
`kx edit main.go --edits '[{"old":"a","new":"b"}]'`. `"all":true` replaces every
occurrence. An unknown key, or a missing `old` or `new`, is an error (exit 2).

Parallel edits of the same file wait for each other, also from different kx
processes, so none is lost (some network shares have no locks). Changes by other
programs are not covered by this: if one happens while kx edits, kx stops
(exit 4) and writes nothing.

For relative paths the output, or the error, names the folder they start from,
such as `in /home/me/project`. Over MCP that is where the server runs, which can be
another checkout than the one you work in: then pass absolute paths.

`--dry-run` checks without writing, and `--show` prints the changed lines. Files
with Windows line endings keep them, even when the text you pass has none.

## diff

```sh
kx diff old.txt new.txt
kx diff build-1 build-2                  # two folders
git show HEAD:a.go | kx diff - a.go      # - is stdin
kx diff old.txt new.txt -q               # the first line only
```

The exit code is 0 when the two are identical, byte for byte, and 1 when they
differ. The first line says which, and how much:

```console
$ kx diff a.txt b.txt
differ: -1 +2 lines in 2 places (- a.txt: 30 lines, + b.txt: 31 lines)
@@ -8,5 +8,5 @@
 8	line 8
 9	line 9
-10	line 10
+10	line ten
 11	line 11
 12	line 12
@@ -29,2 +29,3 @@
 29	line 29
 30	line 30
+31	more
```

Lines with `-` have their number in the first file, all others in the second. A long
line is cut around its first difference. A line at the end says what the lines do not
show: other line endings, a byte order mark, no newline at the end, or changes in
spaces only. Of binary files, and of files over 10 MB or 500,000 lines, it says where
the first difference is.

For folders, it lists what is only in one of them and which files differ, with the
number of lines. A folder that only one of them has is one line. Dot files are left out,
and files that the ignore files of both folders name; a line at the end says how many, and
`--hidden` and `--no-ignore` include them. Version control folders such as `.git` are
never compared. Links are not followed: two links are the same if they lead to the same
path. Names must be the same to the letter, on Windows and macOS too. When nothing
differs but something could not be read, the exit code is 3; when everything is left
out, 4.

For the versions of a file in a git repository, `git diff` stays the tool.

## symbols

```sh
kx symbols main.go                       # functions and types, with line ranges
kx symbols internal -k function -k method --name '^Run'
```

```console
$ kx symbols internal/query --kind function --name '^(Run|outline)$'
internal/query/outline.go go, 310 lines
192-208 func outline(in *core.Input, name string, d *doc) *core.Result
internal/query/query.go go, 514 lines
220-263 func Run(ctx context.Context, values []any, o Options) (*Output, error)
2 symbols in 2 files
```

Then `kx read` the range you need. Languages: Go, Python, Ruby, Rust,
TypeScript, JavaScript, Java, C#, PHP, C, C++, Zig, Blood and Rattle. A `.h` file
is read as C++.

## Limits

- `.gitignore` support follows gitignore(5), but ignores `core.excludesFile`.
- `search` skips binary files and files over 50 MB. Over several files it shows
  at most 50 matches per file (`--max-per-file`).
- `edit` is for text you own. Do not use it on files that a tool writes, such as
  lockfiles or Unity scenes.
- Commands read files, not devices, sockets or named pipes (exit 4). A pipe from
  the shell, `kx json <(command)`, works on the command line.
- `symbols` is exact for Go (`go/parser`), and lists its top-level declarations
  only. The other languages use tree-sitter.
- In Blood, `fn Cart.add` at the top level is listed as a function: the source
  does not say whether it is a method. The grammar is a pinned copy, and newer
  Blood syntax may show as `unparsed code from line N` (91 of the 6,551 files of
  the Blood repository, 2026-12-29).
- Rattle's `ghost` items, which exist only for proofs, are listed with `--all`, as
  constants. `.antt` files are not read.
- Anonymous definitions (`export default function () {}`) and members of object
  literals have no name to show.
- A file that takes tree-sitter over 10 seconds, or is one large syntax error,
  has no outline; the header says so.
- When tree-sitter cannot parse part of a file, the header says
  `unparsed code from line N`. That is a syntax error, or valid code its grammar
  misses: `~` in Rust macros (0.8% of 14,566 crate files), or C# `#if`/`#else`
  branches that split one declaration (4% of 1,007 Unity files, 37 of 43 next
  to a directive).
- C and C++ macros such as `API_EXPORT` or `G_BEGIN_DECLS` are not expanded, so
  many files have such a line (37% of 123 C files and 24% of 404 C++ files of
  whisper.cpp, 61% of 6,762 system headers). Few names are lost: 0.4% of the
  functions defined in those C and C++ files, 3% in the headers. Use `kx search`
  for a name you miss.
- Files are parsed in parallel (14,566 Rust files in 3.1 s on the development
  machine). `--offset` parses them again.
