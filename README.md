# kx

Local tools for AI coding agents (Claude Code, Codex CLI, Gemini CLI). One
static Go binary reads, searches and edits code, queries JSON, YAML and CSV,
and handles images, audio, video and SVG: the jobs agents otherwise write
throwaway Python, Ruby and Node scripts for. Every command works three ways,
from one implementation: on the command line, as an MCP tool, and from Go
scripts run by `kx eval`.

- **Fewer tokens**: dense text, numbered lines, output capped at 200 lines by
  default, long lines clipped, paths printed once per file.
- **Fewer round trips**: every truncated output ends with the exact command for
  the next page; every error ends with what to do next.
- **Instant**: one static Go binary, about 5 ms to start.

Status: pre-1.0. Core, code, data, image, video, audio and SVG commands.

## Install

Linux and macOS (into `~/.local/bin`):

```sh
curl -fsSL https://github.com/christiankakesa/kx/releases/latest/download/install.sh | sh
```

Windows, in PowerShell (into `%LOCALAPPDATA%\Programs\kx`, added to your PATH):

```powershell
irm https://github.com/christiankakesa/kx/releases/latest/download/install.ps1 | iex
```

Or with a package manager:

```sh
brew install christiankakesa/tap/kx                                        # macOS, Linux
scoop bucket add christiankakesa https://github.com/christiankakesa/scoop-bucket
scoop install christiankakesa/kx                                           # Windows
```

The scripts check the download against the release's `SHA256SUMS` and need
no root or administrator rights. You can also download an archive from the
[releases page](https://github.com/christiankakesa/kx/releases): one static
binary for Linux, macOS or Windows, on amd64 or arm64. Each archive has a
signed build provenance attestation:
`gh attestation verify kx-<version>-<os>-<arch>.tar.gz -R christiankakesa/kx`.

**Then connect kx to your coding agent**: Claude Code, Codex, Gemini CLI,
OpenCode, Kimi Code, ZCode, Copilot, Cursor and others. See
[docs/agents](docs/agents/README.md) for the exact command or configuration
file for each.

With Go 1.27 or newer:

```sh
CGO_ENABLED=0 go install github.com/christiankakesa/kx/cmd/kx@latest
```

`CGO_ENABLED=0` keeps the binary static, like the release builds. It
includes every tree-sitter grammar gotreesitter ships (about
3 MB more, 0.3 ms slower to start); `make build` keeps only the nine that
`kx symbols` uses. Release archives come from `make dist`.

From a clone:

```sh
make build          # ./kx for this machine
make dev-install    # into GOBIN
make dist           # static binaries for linux, darwin, windows × amd64, arm64
```

`make dist` also packs each binary with LICENSE, NOTICE,
THIRD_PARTY_NOTICES and this README into `dist/kx-<version>-<os>-<arch>.tar.gz`
(`.zip` for Windows) and writes `dist/SHA256SUMS` (check with
`sha256sum -c SHA256SUMS`). The archives are reproducible: the same commit
gives the same bytes. `make install-test` then runs `install.sh` against
them, served on localhost.

Go 1.27 or newer is required to build. Binaries are built with
`CGO_ENABLED=0`. Linux and Windows binaries have no dynamic dependencies;
macOS binaries link only the system's libSystem, as every Go program there does.

## Three modes, one core

```sh
kx read main.go --lines 40:80     # CLI
kx mcp                            # MCP server over stdio, one tool per command
kx eval 'fmt.Println(1 + 1)'      # interpreted Go for ad hoc logic
```

Each command is one Go function (`internal/<command>`) that takes an `Input`
and returns a `Result`. The CLI, the MCP server and `kx eval` only build the
input and render the result, so the three modes print the same text.

Register the MCP server with Claude Code: `claude mcp add kx -- kx mcp`.
For other agents, see [docs/agents](docs/agents/README.md). For small or
local models, `kx mcp --tools core` serves only read, search, tree, edit and
run (about 5 KB of tool descriptions instead of 20 KB); add others with
commas (`--tools core,json`). `--limit 60` shortens the output of every call.

## Commands

```
$ kx help
  read     numbered, bounded file reading
  search   regex search in files; respects .gitignore, capped output
  tree     directory tree with file counts and sizes; respects .gitignore
  edit     exact text replacement; fails if --old is missing or not unique
  symbols  functions, types and classes of source files, with line ranges
  json     outline a JSON file, or run a jq query on it
  yaml     outline a YAML file, or run a jq query on it
  csv      summarize a CSV/TSV file, or run a jq query on its rows
  http     fetch a URL (get or head) with a size limit; HTML as text, JSON via jq
  img      image info, resize, crop, convert, stack (PNG, JPEG, GIF, WebP)
  video    video and audio files via ffmpeg: probe, frames, sheet, cut, convert, audio-extract
  audio    audio files: info, silence, wave, spectro, transcribe (whisper.cpp)
  svg      render SVG to PNG, JPEG or WebP (pure Go; says what it could not draw)
  run      run a program with a timeout; output cut to head + tail
  doctor   status of external tools (ffmpeg, ffprobe, whisper.cpp)
  eval     run Go code (interpreted); kx.Do("search", …) calls kx commands
  mcp      serve every command as an MCP tool over stdio
```

`kx help <command>` fits in 15 lines.

### Examples

```
$ kx read internal/edit/edit.go --lines 62:64
internal/edit/edit.go L62-64 of 379
62	func Apply(path, content string, edits []Edit) (string, []Change, error) {
63		changes := make([]Change, 0, len(edits))
64		for i, e := range edits {

$ kx search 'func Apply' -g '*.go'
internal/edit/edit.go
62: func Apply(path, content string, edits []Edit) (string, []Change, error) {
1 match in 1 file (132 files scanned)

$ kx edit main.go --old 'fmt.Println' --new 'println'
error: --old found 2 times in main.go (L24, L25)
next: add surrounding lines to --old so it is unique, or pass --all to replace all 2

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
ok  	github.com/christiankakesa/kx/internal/gitignore	0.002s

$ kx symbols internal/query --kind function --name '^(Run|outline)$'
internal/query/outline.go go, 310 lines
192-208 func outline(in *core.Input, name string, d *doc) *core.Result
internal/query/query.go go, 487 lines
208-252 func Run(ctx context.Context, values []any, o Options) (*Output, error)
2 symbols in 2 files

$ kx csv sales.csv --limit 5
sales.csv: CSV, 250 B, 6 rows, 6 columns, sep ","
column   type    empty  distinct  values
id       int     0      6         1 .. 6
region   string  0      3         "east", "west", "north"
product  string  0      3         "widget", "gadget", "gizmo, large"
amount   float   1      5         15.25 .. 300
… truncated: lines 1-5 of 14 shown. next: kx csv sales.csv --limit 5 --offset 5

$ kx csv sales.csv 'group_by(.region) | map({region: .[0].region, n: length})' --csv
region,n
east,3
north,1
west,2

$ kx yaml .github/workflows/ci.yml '.jobs | keys'
["build","lint","test"]

$ kx http get 'https://go.dev/dl/?mode=json' --jq '.[0].version' -r
200 OK, application/json, 22.4 KB in 442ms
go1.27.5
```

```
$ kx img info testdata/img/anim.gif testdata/img/photo.jpg
testdata/img/anim.gif: GIF 40x30, palette 256 colors, animated 3 frames, 0.60 s, loops forever, 2.6 KB
testdata/img/photo.jpg: JPEG 60x40, YCbCr, EXIF orientation 6 (shown rotated 90° CW: 40x60), 1.0 KB

$ kx img resize photo.jpg --max 30 -o small.png
ok small.png: PNG 20x30, 755 B
resized from photo.jpg: JPEG 60x40, YCbCr, EXIF orientation 6 (shown rotated 90° CW: 40x60), 1.0 KB
note: auto-rotated (EXIF orientation 6)
```

```
$ kx video probe talk.mp4
talk.mp4: QuickTime / MOV, 20.00 s, 2.1 MB, 896 kb/s
  #0 video h264 (High) 640x360, 30 fps, yuv420p, 817 kb/s
  #1 audio aac (LC), 44100 Hz, mono, 69 kb/s

$ kx video sheet talk.mp4 --count 9 -o sheet.jpg
ok sheet.jpg: 1279x724, 9 frames (9 evenly spaced) in 3x3, labelled with their time, 134.2 KB
from talk.mp4: QuickTime / MOV, 20.00 s, 2.1 MB, 896 kb/s

$ kx video cut talk.mp4 --from 5.5 --to 9 -o part.mp4
ok part.mp4 (streams copied, 0.0 s)
  #0 video h264 (High) 640x360, 30 fps, yuv420p, 812 kb/s
  #1 audio aac (LC), 44100 Hz, mono, 69 kb/s
5.14 s, 551.8 KB (source 20.00 s, 2.1 MB)
starts about 1.64 s before --from, at a keyframe; for an exact start: kx video convert --from --to
```

```
$ kx audio silence memo.mp3 --min 0.2
0:01.000 - 0:02.500  1.50 s
0:04.500 - 0:04.800  0.30 s
2 silences of 0.2 s or more under -50.0 dBFS, 1.80 s in all, in 0:05.800 of memo.mp3

$ kx audio wave memo.mp3 --size 48x2
memo.mp3: MP3, 129 kb/s, 44100 Hz, mono, 5.80 s, 91.9 KB
peak -6.5 dBFS, RMS -11.1 dBFS, loudness -10.8 LUFS
0:00.000 █████████████████························███████
0:02.900 ███████████████████████████····█████████████████
each mark is 60.4 ms of peak level: ▁ -60 dBFS to █ 0 dBFS, · quieter
```

```
$ kx svg render graph.svg --width 1200
ok graph.png: 1200x2973, 203.3 KB (from graph.svg, 150.67 x 373.33 px, scale 7.96)

$ kx svg render unsupported.svg fallback_fonts.svg
ok unsupported.png: 240x160, 2.4 KB (from unsupported.svg, 240 x 160 px)
  note: CSS filter functions not applied (1); animation ignored (static frame) (1); external images not loaded (data: URIs only) (1); filters with unsupported effects not applied (1); HTML (foreignObject) not drawn (1); text on a missing path drawn straight (1)
ok fallback_fonts.png: 260x90, 4.3 KB (from fallback_fonts.svg, 260 x 90 px)
  note: 3 characters not in the embedded fonts, drawn as boxes
```

`kx json`, `kx yaml` and `kx csv` without a query print a structure outline
(paths, types, array lengths, value ranges); with a query they run jq
(gojq). A CSV file is an array of row objects; numeric and boolean columns
are typed, other columns stay strings (so `007` keeps its zeros). A result
too long for one line is printed over several, and a query output up to 4 KB is
shown whole. In a larger one long strings are clipped; `--width N` shows more.

## Output contract

The output format is a contract, enforced by golden tests
(`internal/*/testdata/*.golden`).

- Text by default; `--json` gives `{"ok":true,"data":…,"page":{…}}` or
  `{"ok":false,"error":{"code","kind","message","next"}}`.
- At most `--limit` lines or items (default 200) and 32 KiB per output; lines
  over 300 characters are clipped with `…(+N chars)`, except in query results
  (`json`, `yaml`, `csv`, `http --jq`) and `eval` output of up to 4 KB in all. `--json` output clips
  strings the same way and is capped at 64 KiB (arrays shortened, with a note).
- Truncation is always announced on the last line:
  `… truncated: lines 1-200 of 1843 shown. next: kx read big.log --lines 201:400`.
- Errors are two lines on stderr: `error: …` and `next: …`.
- A flag that takes one value is given once: repeating it (`--lines 1:2
  --lines 5:6`), or passing an array for it over MCP, is a usage error
  (exit 2), so no value is silently dropped. Flags that collect values, such
  as `-g`, repeat freely.
- Writes are atomic (temp file, fsync, rename) and keep file modes.

### Exit codes

| Code | Meaning |
|---|---|
| 0 | success |
| 1 | nothing found (search, symbols, json/yaml/csv query, `read --section`: no result) |
| 2 | usage error: bad flag, argument, regex or range |
| 3 | input not found or unreadable |
| 4 | precondition failed (edit: `--old` missing or not unique; invalid JSON/YAML/CSV; binary file or body) |
| 5 | external tool missing |
| 6 | timeout |
| 7 | child process, script or jq query failed; HTTP status >= 400 |
| 8 | size limit hit |
| 10 | internal error (a kx bug) |

## Known limitations

- `search` uses Go's RE2 syntax: no lookaround or backreferences.
- `.gitignore` support follows gitignore(5) but ignores `core.excludesFile`.
- `run --times N` runs one after the other, up to 1000 times, and reports the
  median, fastest and slowest time and the exit codes. `--timeout` is for each
  run, and the first timeout stops the series. The output shown is that of the
  first failed run, else of the last one. Times include starting the program.
- On Windows, a `run` timeout kills the direct child only, not its children.
- `kx eval` imports a curated standard library (strings, strconv, fmt, os,
  path/filepath, regexp, sort, encoding/json, encoding/csv, bufio, bytes, time,
  math and a few more). No os/exec, net or reflect: use `kx.Do("run", …)`.
  `os.Stdout`, `os.Stderr` and `os.Stdin` inside a script are kx's captured
  streams (stdin is empty). `kx.Get`, `kx.Str`, `kx.Num` and `kx.List` walk
  `kx.Data` results by key and index (`kx.Str(d, "files", 0, "path")`, or
  `kx.Str(d, "files.0.path")` when no key has that exact name). `kx help eval`
  lists the packages.
  The interpreter (yaegi v0.16.3) lacks the `min`/`max`/`clear` builtins.
  Where it crashes on code Go rejects, such as `c["key"]` on a value of type
  `any`, kx reports Go's own error and what to write instead.
  It also has two bugs that give wrong answers without an error, so kx
  refuses scripts that would hit them (exit 2, with the rewrite): in a loop,
  `v, _ := x.(T)` keeps the previous value when the assertion fails (name
  `ok` and check it, or use the accessors); `case a, b:` in a switch with no
  tag tests only `a` (write `a || b`). A test fails when a yaegi upgrade
  fixes either. Snippets run as the body of `main`; a final expression is
  printed.
  Relative paths in scripts resolve against the process working directory.
  Paging eval output with `--offset` runs the script again.
- `edit` matches text exactly. If the file uses CRLF and `--old` uses LF, kx
  matches in the file's convention.
- `symbols`: Go is exact (`go/parser`); Python, Ruby, Rust, TypeScript,
  JavaScript, Java, C# and PHP use tree-sitter. Go lists
  top-level declarations only. Anonymous definitions (`export default
  function () {}`) and object-literal members have no name to show. When
  tree-sitter cannot parse part of a file (a syntax error, or valid code its
  grammar misses, such as `~` in Rust macros: 0.8% of 14 566 crate files; or C# `#if`/`#else`
  branches that split one declaration: 4% of 1007 Unity files, 37 of 43 next to a directive) the
  header says `unparsed code from line N`. Files are parsed in parallel
  (14 566 Rust files in 3.1 s here); `--offset` parses them again.
- `read --section` takes a Markdown heading, matched whole, else by its start,
  else anywhere in it, ignoring case (`'## Notes'` asks for that level). It
  shows up to the next heading of the same or a higher level. No match
  (exit 1) or several (exit 4) list the headings with their line ranges.
- `json`/`yaml` outlines list object keys sorted, not in file order. YAML
  dates become strings (`2026-12-01`). Queries stop after 100 000 results or
  `--timeout` (30 s).
- `http` only reads (GET, HEAD). No JavaScript is run: pages built in the
  browser show little text. Bodies over `--max-size` (10 MB) are cut (exit 8).
  Paging a body with `--offset` fetches the URL again; save it with `-o` to
  page locally. Charsets other than UTF-8 and Latin-1 are not converted.
- `img`: PNG, JPEG, GIF and WebP in; the `-o` extension picks the format out.
  JPEG EXIF orientation is applied, and outputs carry no metadata (EXIF, ICC
  profiles). WebP output is lossy by default (`-q`, alpha kept) or
  `--lossless`, all in pure Go; nothing external is needed. Animated GIFs keep all frames
  when written as GIF or WebP (animated WebP is lossless); PNG and JPEG get
  the first frame. Animated WebP input is read too (frames, offsets,
  blending, disposal; pixel-identical to libwebp's decoder on the test
  files, partial transparency included): a 640x360, 200-frame animation
  resizes to GIF in 3.7 s. WebP pictures, in `kx img` and inside SVGs, are
  decoded with go-webp, whose colors match libwebp exactly (x/image/webp,
  used before, was up to 21 levels off on lossy pictures). GIF output stores
  only what changed between frames (identical ones merged), with each
  frame's exact colors when it has at most 255, so GIF to GIF without
  resizing is pixel-exact (checked on 496 real GIFs); files can still be
  larger than the source, as Go's LZW encoder is plain. Past 255 colors
  (after resampling) pixels map to the source palette by nearest color, or,
  from a true-color image, to a fixed palette with dithering. Frames are
  streamed and resampled on all cores: a 1200x700, 628-frame screen recording resizes in
  2 s here. Limits: stills up to 100 megapixels; GIF input up to 400
  megapixels of frame data; animated WebP output up to 100 megapixels in all.
  `img info` reads headers and block structure only (no pixel decoding).
  `img stack` joins images, `--cols` per row (default 1: downwards), at their
  own size unless `--max` scales the whole result down; space beside smaller
  images is transparent, or white in a JPEG.
- `video` runs ffmpeg and ffprobe (exit 5 when missing; `kx doctor` says
  where they were looked for). `probe` reads ffprobe's JSON. `frames` and
  `sheet` seek to each time with one ffmpeg process per frame, in parallel,
  and take the first frame at or after it; at most 200 frames per call
  (exit 8). `--from` and `--to` limit `--every` and `--count` to a part of the
  video. `cut` copies streams: fast and lossless, but it starts at the
  keyframe at or before `--from` (kx reports how much earlier);
  `convert --from --to` re-encodes for an exact cut. `convert` picks codecs
  from the output extension and the encoders this ffmpeg has (h264 via
  libx264, else mpeg4; VP9 or VP8 for .webm; one palette per GIF; audio
  out to .mp3 .wav .flac .ogg .opus .m4a). `audio-extract` copies the
  first audio track without re-encoding into the format that holds it
  (AAC and ALAC to .m4a, MP3, Opus, Vorbis to .ogg, FLAC, PCM to .wav,
  anything else to .mka): 10 minutes of AAC in 0.3 s, where `convert -o
  x.mp3` takes 1.5 s. With an `-o` whose format cannot hold the track it
  re-encodes and says so; with several audio tracks it names the one it
  took. Paths go to ffmpeg as `file:`
  URLs, so names with `-`, `:` or `%` are plain files. Outputs are written
  to a temporary name and renamed; existing files need `--force`.
- `doctor --install ffmpeg` downloads a pinned static GPL build of ffmpeg and
  ffprobe into `~/.kx/bin` (searched before PATH): from ffmpeg-static b6.1.1,
  7.0.2 on Linux, 6.1.1 on Intel macOS and Windows x64, 6.0 on Apple
  Silicon; on Windows arm64, BtbN's November 2026 build (8.1.3). Without
  `--yes` it only shows the URLs, sizes and SHA-256 digests, and exits 0. Size
  and SHA-256 are checked before anything is unpacked; only `ffmpeg` and
  `ffprobe` are extracted. All six were downloaded and checked on
  2026-12-18; only the Linux x64 one was run. All have x264, Opus, Vorbis
  and MP3 encoders; the Windows arm64 one has no VP8/VP9 (no `.webm`).
  They are older than a distribution's ffmpeg; `$KX_FFMPEG` and
  `$KX_FFPROBE` point kx at any other build.
- `audio` decodes WAV (PCM 8/16/24/32-bit, float, extensible), MP3, FLAC,
  Ogg Vorbis and Ogg Opus in pure Go; other formats (AAC/M4A, WMA, audio in
  video files) go through ffmpeg, and the output says so. Opus decoding is
  a port of libopus's fixed-point decoder (all 12 RFC conformance vectors
  pass); surround layouts up to 7.1 are read, ambisonics with a demixing
  matrix are not. MP3 durations and times are exact when the file has a
  LAME/Xing header (gapless trim as ffmpeg does); without one the duration
  is estimated from the bit rate ("about"). Files are streamed, so length is
  not limited by memory (MP3 files are read whole, up to 1 GB). Here a
  30-minute MP3 takes 1.4 s for `silence`, 2.1 s for `wave`, 2.8 s for
  `spectro` and 2.7 s to prepare whisper's input; a 2-hour Opus file 10 s
  for `silence`. `silence` works on 10 ms
  windows: a window is silent when its peak is under `--threshold`; spans
  match ffmpeg's silencedetect within 10 ms. Loudness is BS.1770-4
  integrated (LUFS): it equals ffmpeg's ebur128 to the 0.1 LU ffmpeg
  prints, and a full-scale 1 kHz sine reads -3.01 LUFS at any sample rate. `wave` without
  `-o` prints peak levels as text; `-o` draws the waveform, `spectro` a
  log-frequency spectrogram (90 dB range). `transcribe` runs whisper.cpp
  (`whisper-cli`) on a 16 kHz mono WAV that kx makes from any input; kx
  does not download models (`--model` or `$KX_WHISPER_MODEL`). Checked with
  whisper.cpp 1.9.6 and ggml-base.bin: the 11 s JFK sample (WAV or MP3)
  transcribes in about 1 s here (`TestRealWhisper`, opt-in). Paging a
  transcript with `--offset` runs whisper again; use `--from`/`--to` for
  long recordings.
- `svg render` uses kx's own renderer (`internal/svg`, pure Go) with
  embedded fonts, so output is the same on every machine and needs no
  installed tool. Supported: paths, shapes, strokes (joins, caps, dashes,
  `vector-effect`), transforms, nested viewports, `use`/`symbol`, markers,
  linear and radial gradients, patterns, clip paths, masks, opacity groups,
  `data:` images, CSS (`<style>` with type, class, id, attribute,
  `:first-child`/`:last-child` selectors and combinators, `!important`),
  text (`tspan`, `textPath`, `text-anchor`, baselines, `textLength`,
  kerning, decorations, letter and word spacing) and the common filters
  (blur, offset, flood, merge, composite, blend, color matrix, drop
  shadow). Graphviz, Mermaid and chart-library output, icons and logos
  render as resvg (the reference renderer) does: of 3,546 SVGs on the
  development machine, rendered 160 px wide, 3,512 differ from resvg in
  under 1% of pixels and 2 in over 5% (a badge that looks the same, and an
  icon whose Arial text resvg sets in serif). A pixel counts as different
  when no resvg pixel within 1 px is within 40/255 per channel. Not
  supported, and named in a `note:`
  line when present: `feTurbulence`, lighting and other filter primitives
  (the filter is skipped), CSS `filter:` functions, external images and
  files (only `data:` URIs), SVG inside `<image>`, animation (the static
  frame is drawn), marker clipping. HTML in `foreignObject` is drawn as
  centered plain text (enough for Mermaid labels), else skipped. Text uses
  three embedded families (serif, sans, mono, from Liberation Fonts) in
  regular and bold; italic is slanted, not a true italic. Scripts beyond
  Latin, Greek and Cyrillic, right-to-left text and complex shaping are not
  supported: missing characters are drawn as boxes and counted. Limits: 25
  megapixels of output, one million shapes drawn (a `use` bomb stops with
  exit 8), 64 MB of input; `--timeout` (default 1 minute) gives exit 6.
  Memory is about 35 bytes per output pixel, plus 16 for each group with
  opacity, a clip or a mask being drawn: about 900 MB at 25 megapixels. A
  600-node Graphviz graph renders 4000 px wide (15 megapixels) in 1.4 s
  and 530 MB.
- `--json` on a result that still has output but failed (HTTP 404, a query
  error after some results) gives `"ok":true` with `"exit":N` and the reason
  in `"notes"`.

## For agents

[docs/agents](docs/agents/README.md) explains how to register kx with each
coding agent (MCP command or configuration file) and which instruction file
it reads. That folder also holds `AGENTS.md`, `CLAUDE.md` and `GEMINI.md`,
ready to copy into other projects. They require kx for system tasks and
forbid throwaway Python, Ruby and Node scripts.

## Benchmarks

`make bench` measures startup (median of 100 runs) and compares kx with the
Python script an agent would typically write (median of 20 runs), on this
machine (Linux amd64 under WSL 2), in December 2026:

| Task | kx | Python | Speedup |
|---|---|---|---|
| startup (`kx help` vs `python3 -c pass`) | 5.0 ms | 14.7 ms | 2.9× |
| read lines 40-80 | 5.1 ms | 15.6 ms | 3.1× |
| regex search over `*.go` (this repo) | 11.7 ms | 27.4 ms | 2.3× |
| tree, depth 2, with sizes | 7.8 ms | 21.8 ms | 2.8× |
| unique exact edit (atomic, fsync) | 8.7 ms | 15.5 ms | 1.8× |
| run a program, 5000 lines, head + tail | 22.9 ms | 40.7 ms | 1.8× |

Absolute times vary with the machine's load: an earlier run on the same machine
measured startup at 2.7 ms for kx and 10.2 ms for Python (3.8×).
The tree-sitter runtime used by `symbols` adds about 0.5 ms of package
initialisation and 8.6 MB of binary (see DEPENDENCIES.md). The search corpus
is this repository, so it grows with it.

kx `search` and `tree` also apply `.gitignore`; the Python scripts do not. The
search output is 80% smaller (10.4 KB vs 53.6 KB) because paths are printed
once and the output is capped at 200 lines.

## Development

Prerequisites: Go 1.27.5 (go.mod), GNU make and a POSIX shell. Everything
else is optional, and Docker can stand in for all of it:

```sh
make dev-tools       # which tools this machine has, their versions, what needs them
make help            # all targets
make check           # vet, lint, cgo guard, tests (on this machine)
make check DOCKER=1  # the same in the development image: no local tools needed
make dev-ci-run      # full CI in Docker: also -race, tidy check, darwin/windows
                     # vet and test compilation, all 6 binaries (~4 min cold, ~20 s cached)
make golden-update   # after an intended output change; review the diff
```

The repository's `.mcp.json` registers kx's MCP server (`kx mcp`) for Claude
Code and other MCP clients that read it. It runs the `kx` on your PATH, so
install a release first (see Install) or point it at `./kx`.

Every target runs on your machine. When a tool it needs is missing it stops
and names both fixes: install the tool, or rerun the same command with
`DOCKER=1`, which runs it in the development image (`ci/Dockerfile`, the
same image as `make dev-ci-run`) as your user, on your checkout. Nothing
switches to Docker by itself, because some results depend on tool versions;
the image pins the versions the committed files were made with.

| Tool | Version | Needed for | Without it |
|---|---|---|---|
| golangci-lint | v2.16.0, built with Go 1.27+ (`GOLANGCI=path` picks one) | `make lint`, `make check` | they stop |
| ffmpeg, ffprobe | any recent | video and audio tests | those tests skip (a note says so); CI runs them |
| C compiler | any | `make test-race` | it stops |
| libwebp tools (img2webp, cwebp, webpmux, anim_dump, dwebp) | 1.3.2 | `make webp-fixtures` | it stops |
| python3 with fonttools, Liberation Fonts | fonts-liberation 2.1.5 (checked by hash) | `make fonts` | it stops |
| resvg | 0.48.1 | SVG corpus comparison | that test skips |
| python3 | any | `make bench` (the Python baseline) | it stops; native only |

`make bench`, `make dev-install` and `make clean` run on your machine only.

Opt-in tests, off unless their variable is set:

| Variable | Test |
|---|---|
| `KX_WHISPER_MODEL`, `KX_WHISPER_JFK` | real whisper.cpp transcription (a ggml model and jfk.wav) |
| `KX_SVG_CORPUS` | renders a list of SVG files and compares them with resvg |
| `KX_IMG_CORPUS` | checks `kx img info`'s header parsing against full decoding, on a list of image files |
| `KX_CHECK_PINS` | downloads every pinned ffmpeg build (about 250 MB) into that empty directory, checking size and SHA-256 |
| `KX_REQUIRE_FFMPEG` | makes the ffmpeg tests fail instead of skipping (set in the image) |

Generated files are committed; regenerate them only when their source
changes: `make symbols` (eval symbols, Go only), `make notices`
(THIRD_PARTY_NOTICES, Go only), `make webp-fixtures`, `make fonts`. With
the pinned tools a rerun gives byte-identical files.

CI runs on GitHub (Linux, macOS, Windows) and locally in Docker (`ci/`).
macOS and Windows tests are compiled but not run (no such containers); arm64
tests run only on an arm64 host, or after enabling QEMU emulation in Docker.
On GitHub, CI also runs `install.sh` and `install.ps1` (PowerShell 7 and
5.1) against the archives it just built.

To release, push an annotated tag on main:
`git tag -a v1.0.0 -m "<what changed>" && git push origin v1.0.0`.
`.github/workflows/release.yml` runs the full CI, builds the archives,
attests them, and publishes a GitHub Release whose notes are the tag's
message followed by install and verify steps. It then installs the published
release on Linux, macOS and Windows and verifies an attestation. A tag with
a suffix (`v1.0.0-rc.1`) gives a pre-release.

Layout: `cmd/kx` (entry point), `internal/core` (command contract, parsing,
rendering, exit codes), `internal/{cli,mcpserver,script}` (the three modes),
`internal/<command>` (one package per command), `internal/{fsx,gitignore,exttool}`
(shared helpers), `testdata/` (test trees and fixtures; `testdata/libwebp`
is generated), `ci/` (the development image, CI script and Go tools:
notices, release archives, WebP fixtures, a file server for the installer
tests), `install.sh` and `install.ps1`, `bench/`.

See [DEPENDENCIES.md](DEPENDENCIES.md) for every dependency and why it is
there, [CONTRIBUTING.md](CONTRIBUTING.md) for the rules a change follows,
and [SECURITY.md](SECURITY.md) to report a vulnerability.

## License

kx is licensed under the [Apache License, Version 2.0](LICENSE); see
[NOTICE](NOTICE). Its dependencies and embedded fonts keep their own
licenses (MIT, BSD, Apache-2.0, Unlicense, SIL OFL 1.1), reproduced in
[THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES).
