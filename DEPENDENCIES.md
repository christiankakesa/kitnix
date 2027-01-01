# Dependencies

kx keeps its dependency list short. Every module below was checked before it
was adopted: license and last activity through the GitHub API, latest version
through proxy.golang.org, and a `CGO_ENABLED=0` build for all six targets
(linux, darwin, windows × amd64, arm64). `make cgo-check` re-checks the cgo
rule on every CI run. Last full check: 2026-12-18.

Binary size (linux/amd64, stripped): 27.4 MB (2026-12-30). Measured as each
part was added, before gotreesitter v1.0.0-rc.4: the core commands 13 MB; the
code and data commands +10.5 MB
(gotreesitter alone 8.6 MB; then gojq, yaml and x/net); the image commands
with x/image, nativewebp and go-webp +1.6 MB, and go-webp's decoder later
+0.5 MB; the video commands +1.5 MB; the audio commands with their four
decoders +1.2 MB; the SVG renderer with x/text +0.7 MB and its fonts
0.5 MB. Startup is about 4.7 ms (`kx help`, median of 400 runs); the fonts
are parsed only when an SVG has text.

A Go program that imports `kap` pays only for the groups of tools that it uses (2027-01-01,
without the grammar tags): with `kap/files` it has 5.8 MB, and with all five groups 20.3 MB. An
empty one has 1.2 MB, and one with `net/http` 5.8 MB. [The guide](docs/library.md#the-tools) has the others.

External programs (ffmpeg, ffprobe, whisper.cpp) are run as subprocesses and
never linked. `kx doctor --install ffmpeg` downloads pinned GPL static builds
of ffmpeg and ffprobe for the user (checked 2026-12-18 through the GitHub API:
eugeneware/ffmpeg-static b6.1.1, last pushed 2026-03, for linux, macOS and
Windows x64; BtbN/FFmpeg-Builds autobuild-2026-11-30-12-45 for Windows arm64,
which ffmpeg-static lacks). kx does not ship them, so their GPL does not apply
to kx. Single gzipped binaries and zip need only the standard library; BtbN's
Linux .tar.xz would have needed an xz decoder, so it is not used. Python is used by `make bench` only.

## Direct dependencies (in go.mod today)

| Module | Version | License | Why | Alternatives rejected |
|---|---|---|---|---|
| github.com/bmatcuk/doublestar/v4 | v4.10.7 | MIT | `**` globs for `search --glob`. The standard library's `path.Match` has no `**`. 204 KB, no dependencies, active (Nov 2026). | Writing our own: doublestar is small and well tested. |
| github.com/modelcontextprotocol/go-sdk | v1.9.1 | Apache-2.0 (moving from MIT) | `kx mcp`. Official SDK: follows protocol revisions so kx does not have to. | A hand-written stdio server (about 400 lines, stdlib only): smaller, but spec drift would become our problem. |
| github.com/traefik/yaegi | v0.16.3 | Apache-2.0 | `kx eval`: a pure-Go Go interpreter. Only a curated part of its stdlib symbol table is linked (`internal/script/symbols`). | yaegi v2 (new engine, marked experimental). Full stdlib symbols: +9 MB and more startup cost. |
| github.com/itchyny/gojq | v0.12.21 | MIT | `kx json/yaml/csv <query>` and `http get --jq`: jq, the query language agents already know, as a library. Active (Dec 2026). No file or network access from queries. | Our own path syntax: one more language for agents to learn. |
| go.yaml.in/yaml/v4 | v4.0.0 | Apache-2.0; the libyaml port is MIT (its NOTICE) | `kx yaml`. Maintained by the YAML organization, successor of gopkg.in/yaml.v3. | gopkg.in/yaml.v3: repository archived (Apr 2025). |
| github.com/odvcencio/gotreesitter | v1.0.0-rc.4 | MIT; grammars MIT (see below) | `kx symbols` for Python, Ruby, Rust, TypeScript, TSX, JavaScript, Java, C#, PHP, C, C++, Zig, Blood, Rattle: a pure-Go tree-sitter runtime, no cgo. Policy: tree-sitter is the default for every language other than Go. Active (Dec 2026), no module dependencies of its own in the build. kx imports one package per grammar and builds with `-tags grammar_subset,…` (`GRAMMAR_TAGS` in the Makefile) so only those twelve are compiled in (Blood is in the repository). **Cost: the largest dependency; v0.59.0 added about 9.3 MB to the binary, and rc.4 makes the whole binary 5.8 MB smaller. A process that outlines one C++ file takes about 30 ms and one C# file about 20 ms (250 and 150 ms with v0.59.0).** | smacker/go-tree-sitter and the official bindings: cgo. Regex outlines: wrong on nesting, decorators and multi-line signatures. |
| golang.org/x/image | v0.49.0 | BSD-3-Clause | `kx img`: Catmull-Rom resampling (`x/image/draw`) and WebP headers (`DecodeConfig`, also for WebP inside SVGs); `kx svg`: glyph outlines (`font/sfnt`). Go team. Its WebP decoder is no longer used: it converts lossy pictures as full-range YCbCr, up to 21 levels off per channel against libwebp. | Writing a resampler and font parser: large and risky. |
| github.com/kolesa-team/go-webp/v2 | v2.1.0 | MIT; code adapted from libwebp 1.6 is BSD-3-Clause (its NOTICE) | `kx img` and `kx svg`: WebP decoding (stills and, through kx's own container code, animation frames: identical to libwebp 1.3.2 on the test files) and still WebP output, lossy (with alpha) and lossless, in pure Go plus Go assembly (SSE4.1/AVX2/AVX-512 on amd64, NEON on arm64, chosen at run time; `-tags purego` gives identical output), no cgo. Replaced ffmpeg for lossy WebP (maintainer decision, Dec 2026). Measured: same size as ffmpeg/libwebp at q80 on a 12 MP photo (932 vs 948 KB), byte-identical on the q75 fixture, 12 MP resize-and-encode 0.56 s (0.85 s via ffmpeg). Active: v2.0.0 Nov 2026, v2.1.0 Dec 2026; young, so pinned. **Cost: about +0.8 MB, no measurable startup change.** Its only dependency is golang.org/x/sys (CPU feature detection). | ffmpeg as a subprocess (the previous design): an external install and a temp file per image. chai2010/webp: cgo (libwebp), marked unmaintained. |
| github.com/HugoSmits86/nativewebp | v1.3.0 | MIT | `kx img`: animated WebP output (lossless, VP8L), which go-webp does not write. Active (May 2026), its only dependency is x/image. | Dropping animated WebP output: GIF→WebP is a common size reduction. |
| github.com/tphakala/go-mp3 | v0.5.0 | MIT | `kx audio`: MP3 (MPEG-1/2/2.5 Layer III) decoding, a pure-Go port of minimp3. Young (Dec 2026, 2 stars, one author), so checked here: against ffmpeg 122–124 dB SNR on 192 and 64 kb/s files (float rounding); length exact once kx applies the LAME gapless header itself (go-mp3 does not trim encoder delay). | hajimehoshi/go-mp3: archived (Apr 2023). ffmpeg: an external dependency for the most common format. |
| github.com/mewkiz/flac | v1.0.14 | Unlicense | `kx audio`: FLAC decoding. Active (Dec 2026), 368 stars. Bit-identical to ffmpeg on 16- and 24-bit files. | — |
| github.com/jfreymuth/oggvorbis | v1.0.6 | MIT | `kx audio`: Ogg Vorbis decoding. Active (Nov 2026); its old dependency jfreymuth/vorbis (archived) is no longer used. 134 dB SNR against ffmpeg. | — |
| github.com/tphakala/go-opus | v1.5.0 | BSD-3-Clause (a port of libopus 1.6.1, same license; GitHub shows NOASSERTION because the file lists two copyright holders) | `kx audio`: Ogg Opus decoding, a pure-Go port of libopus's fixed-point build; Go assembly via tphakala/simd, no cgo (its cgo test oracle is behind a build tag, not in the module build). Young (Dec 2026, one author), so checked here: all 12 RFC 6716/8251 conformance vectors pass with `CGO_ENABLED=0` (final range state equal on every packet; opus_compare quality 96–98); SILK mono and stereo bit-identical to libopus; CELT and hybrid at every frame size 2.5–60 ms, mode switching and 5.1 at 72–75 dB SNR against libopus's float build (the expected fixed-point vs float gap). Mapping family 3 (ambisonics with demixing) is not supported. | ffmpeg for Opus: the mission prefers a complete pure-Go decoder; this one is. |
| golang.org/x/net | v0.65.0 | BSD-3-Clause | `x/net/html`, for `http get`: turns HTML pages into readable text (the HTML5 parsing algorithm). `x/net/idna`, for `http` and `ws`: host names in ASCII, as `net/http` looks them up; it adds 0.26 MB. Tests also use `x/net/websocket`, as a server to check `kx ws` against; it is not linked. Go team. | A regex tag stripper: breaks on scripts, comments and malformed markup. Showing raw HTML: several times the tokens. |
| golang.org/x/sys | v0.51.0 | BSD-3-Clause | `x/sys/windows`, on Windows only: a job object, so that a program of `kx run` ends with all that it has started. Other modules needed `x/sys/cpu` before; `x/sys/windows` is new and adds 0.07 MB to the program for Windows. Go team. | `syscall`: it has neither the calls nor the structures, which we would write by hand. |

## Indirect dependencies (pulled in by the above)

| Module | Via | License | Note |
|---|---|---|---|
| github.com/google/jsonschema-go | MCP SDK | MIT | active |
| github.com/segmentio/encoding, segmentio/asm | MCP SDK | MIT, MIT-0 | pure Go plus Go assembly, no cgo |
| github.com/yosida95/uritemplate/v3 | MCP SDK | BSD-3-Clause | last change Apr 2022; small and stable |
| golang.org/x/oauth2, x/sync, x/time | MCP SDK, x/net | BSD-3-Clause | Go team; x/sync v0.25.0 (latest) |
| golang.org/x/text | x/image's `font/sfnt` (old Mac charmaps), `x/net/idna` | BSD-3-Clause | Go team; v0.45.0 (latest, Dec 2026). Linked by the SVG renderer, `http` and `ws` |
| github.com/itchyny/timefmt-go | gojq | MIT | same author as gojq, active (Oct 2026) |
| github.com/tphakala/simd | go-opus | MIT | v1.19.0, active (Dec 2026); pure Go plus Go assembly, no cgo |
| github.com/icza/bitio | mewkiz/flac | Apache-2.0 | v1.1.0, active (Nov 2026) |
| github.com/mewkiz/pkg, github.com/mewpkg/term | mewkiz/flac | Unlicense | mewkiz/pkg active (Nov 2026); mewpkg/term last changed Oct 2024, small |

`go version -m kx` lists exactly these modules.

**Notices:** MIT, BSD and Apache licenses require their notices to ship
with binaries (including libwebp's, via go-webp's NOTICE, libopus's, via
go-opus's LICENSE, and the grammars' below), and the OFL text must ship with
the embedded fonts. `THIRD_PARTY_NOTICES` holds them all: `make notices`
generates it (`ci/notices`) from `go list -deps` for the six release targets
and the module cache, and fails if a linked module has no license file or a
linked grammar is copyleft. CI fails when it is out of date, and `make dist`
packs it into every release archive. gotreesitter embeds about 200 grammar blobs
in its source, four of them GPL-3.0 or MPL-2.0; a byte search of the kx
binary (2026-12-18) found only the nine grammars kx used then. Other modules in `go.sum`
(gojq's CLI dependencies, gotreesitter's test dependencies) are not linked.

### gotreesitter is pinned to a release candidate

v1.0.0-rc.4, because v0.59.0 (the last stable release, Dec 2026) built wrong
trees from the Blood tables: 204 of 582 files of Blood's standard library had
parse errors, against 3 with the C parser. With rc.4 the trees match the C
parser's on every compared file that the C parser accepts. The other
languages' outlines did not change on a sample of up to 700 files each, and
the upgrade made the linux/amd64 binary smaller by over 5 MB. Move to v1.0.0
when it is out.

### The Blood grammar

gotreesitter does not ship it. `internal/symbols/blood` holds the tables
(`blood.bin`, 182 KB) made from
[tree-sitter-blood](https://github.com/anomalyco/tree-sitter-blood) (MIT,
© 2026 Anomaly) at the commit pinned in `ci/blood-grammar.sh`, and a Go port of
its external scanner. `make blood-grammar` rebuilds the tables.

### The Rattle grammar

Nor does it ship this one, and Rattle's own repository has a grammar only for the
language of its proofs. `internal/symbols/rattle` holds the tables (`rattle.bin`,
158 KB) made from
[tree-sitter-rattle](https://github.com/fakhrul62/tree-sitter-rattle) (Apache-2.0,
© 2026 Md. Fakhrul Alam Shuvo; built on tree-sitter-rust, MIT) at the commit pinned
in `ci/rattle-grammar.sh`. Its external scanner is that of Rust, unchanged, so kx uses
gotreesitter's. It is an unofficial grammar by one author, chosen among five for that
scanner and its results: of the 8,002 `.rt` files of
[Rattle](https://github.com/anthropics/rattle) at `3237c149`, 11 have parse errors,
and 9 of these are in a folder of code that is wrong on purpose. The author reports
the same number with the C parser. `make rattle-grammar` rebuilds the tables.

### Grammars embedded by gotreesitter

All MIT, from github.com/tree-sitter (Zig: tree-sitter-grammars):
tree-sitter-c and tree-sitter-cpp (© 2014 Max Brunsfeld), tree-sitter-zig
(© 2024 Amaan Qureshi), tree-sitter-python (© 2016 Max
Brunsfeld), tree-sitter-ruby (© 2016 Rob Rix), tree-sitter-rust (© 2017 Maxim
Sokolov), tree-sitter-typescript incl. TSX (© 2017 Max Brunsfeld),
tree-sitter-javascript (© 2014 Max Brunsfeld), tree-sitter-java (© 2017
Ayman Nadeem), tree-sitter-c-sharp (© 2014-2023 Max Brunsfeld, Damien Guard,
Amaan Qureshi and contributors), tree-sitter-php (© 2017 Josh Vera, GitHub;
© 2019 Max Brunsfeld, Amaan Qureshi, Christian Frøystad, Caleb White).
Pinned commits are listed in
gotreesitter's `THIRD_PARTY_NOTICES`. The tags queries in
`internal/symbols/treesitter.go` and `cfamily.go` are kx's own.

## Written in-house instead of adding a dependency

- **.gitignore matching** (`internal/gitignore`): sabhiram/go-gitignore has been
  idle since 2024; go-git's matcher brings a large dependency tree.
  Not supported: `core.excludesFile` (global ignores).
- **Flag parsing** (`internal/core/args.go`): the standard `flag` package stops
  at the first positional argument; kx accepts flags anywhere. No cobra.
- **Atomic writes, binary detection, tree walking** (`internal/fsx`).
- **Go symbols** (`internal/symbols/golang.go`): the standard `go/parser`.
- **WebSocket client** (`internal/ws/conn.go`, RFC 6455, about 300 lines):
  `net/http` does the handshake, TLS and proxies, kx the frames. No
  compression. `x/net/websocket`, already a dependency, always sends an
  `Origin`, which Chromium's DevTools endpoint refuses, and does not join
  fragmented messages; another module was not worth it for one client. Tested
  against `x/net/websocket`'s server and, by hand on 2026-12-23, Chromium's
  DevTools; the frame reader is fuzzed (`FuzzNext`). About +0.1 MB.
- **CSV typing and summaries**: `encoding/csv` plus column type inference.
- **Images** (`internal/img`): EXIF orientation, GIF block scanning (frame
  count, delays, loop, truncation without decoding), GIF frame compositing
  and frame differencing, WebP chunk inspection, JPEG marker walking. PNG,
  JPEG and GIF codecs are the standard library's. These parsers are
  fuzzed (`FuzzProbe`).
- **Animated WebP input** (`internal/img/webpanim.go`): no Go library
  decodes animations, so kx splits the container (ANMF frames, ALPH plus
  VP8 or VP8L), wraps each frame as a still for go-webp's decoder and
  composes the canvas the way libwebp's animation decoder does: its
  keyframe and dispose rules, and its integer formula for blending
  partially transparent pixels (ported from `anim_decode.c`, BSD-3-Clause,
  whose notice is in THIRD_PARTY_NOTICES through go-webp), since
  `image/draw` rounds one level differently. Compared pixel for pixel with
  libwebp's decoder (`TestAgainstLibwebp`, testdata/libwebp); fuzzed
  (`FuzzWebPAnim`).

- **Audio** (`internal/audio`): the WAV reader (PCM 8/16/24/32-bit, float,
  WAVE_FORMAT_EXTENSIBLE, unknown data sizes), MP3 Xing/LAME gapless
  parsing, BS.1770-4 loudness (K-weighting and gating as libebur128 derives
  them; equal to ffmpeg's ebur128 to its printed 0.1 LU on stereo, 22 kHz
  mono and 5.1, and -3.01 LUFS for a full-scale 1 kHz sine),
  silence detection, a radix-2 FFT for spectrograms, and a Kaiser-windowed
  sinc resampler for whisper.cpp input. Decoders are fuzzed (`FuzzOpen`).

- **PDF** (`internal/pdf/pdffile`): the structure of a file (cross-reference tables, object
  streams, filters with their predictors), its pages and their text, from ISO 32000; the
  reasons are in [ADR 0002](docs/adrs/0002-pdf.md). It has its own LZW
  decoder, because `compress/lzw` does not know the early change of code width that is
  usual in PDF. Of the fonts in a file it reads only what they say about their letters:
  encodings, names and codes in Type 1, CFF and TrueType, never the shapes. Fuzzed
  (`FuzzOpen`, `FuzzFilters`, `FuzzPageText`, `FuzzFonts`).

- **PSD** (`internal/psd/psdfile`): layers, groups, RLE pixels, merging and writing, from
  Adobe's specification; the reasons are in
  [ADR 0001](docs/adrs/0001-psd.md). The parser is fuzzed (`FuzzParse`).
  Cutting into parts (`internal/psd/cut`) is own code as well, on the standard library
  only; the parser of its guides is fuzzed (`FuzzParseStrokes`).

- **SVG rendering** (`internal/svg`): XML via `encoding/xml`, a CSS
  cascade, path geometry and stroking, an anti-aliased scanline rasterizer
  (signed-area accumulation), gradients, patterns, clipping, masks, filters
  and text layout; glyph outlines come from `golang.org/x/image/font/sfnt`
  (already a dependency). Measured on 2026-12-18 against resvg 0.48.1
  before deciding (maintainer decision, Dec 2026):

  | Option | License, pure Go | Size added | 596 icons within 5% of resvg | Text, CSS, markers, clipping |
  |---|---|---|---|---|
  | srwiley/oksvg + rasterx | BSD-3, yes | +1.0 MB | 318 | no text; partial |
  | tdewolff/canvas | MIT, yes | +2.2 MB | 325 | anchors, CSS and markers wrong |
  | Cogent Core v0.5.0 | BSD-3, yes | +7.9 MB, +2 ms startup | 460 | partial; stale dependencies (douceur 2022, gorilla/css 2023) |
  | in-house (chosen) | — | +1.2 MB with fonts | 596 (594 within 1%) | yes |

  The icons were rendered 160 px wide. The library columns were measured
  with a plain per-pixel comparison; with the same comparison the in-house
  renderer also had all 596 within 5% (592 within 1%). The 594 uses the
  later, shift-tolerant comparison: a pixel counts as different when no
  resvg pixel within 1 px is within 40/255 per channel.
  Calling resvg as a subprocess was rejected too: one more tool to install
  for a common agent task. resvg is used only in development, to make the
  reference images in `testdata/svg/ref` (`testdata/svg/gen-ref.sh`) and for
  the opt-in corpus comparison (`KX_SVG_CORPUS`). Hostile input is tested
  (`use` bombs, cycles, deep nesting, huge sizes) and fuzzed (`FuzzRender`).

## Embedded data

- **Fonts** (`internal/svg/fonts`): Liberation Fonts 2.1.5 (Serif, Sans and
  Mono, Regular and Bold), SIL Open Font License 1.1, © 2010 Google
  Corporation (Reserved Font Names Arimo, Tinos, Cousine), © 2012 Red Hat,
  Inc. (Reserved Font Name Liberation). The
  OFL allows embedding in software of any license; the license text
  (`OFL.txt`) must ship with the binary. kx embeds subsets (Latin, Greek,
  Cyrillic, punctuation, currency, arrows, math, box drawing, shapes,
  symbols, dingbats; no hinting or layout tables; kern kept), 528 KB in
  all. A subset is a Modified Version, which may not use a Reserved Font
  Name, so the faces are renamed KX Serif, KX Sans and KX Mono. `gen.sh`
  regenerates them with fonttools from the Debian package fonts-liberation
  1:2.1.5-3, whose files had these SHA-256 digests:
  Serif-Regular 705903ae1382f0150f115d6f10a30f5b2f3d6ade649c474afe6366c39174fb65,
  Serif-Bold 9e66c25e20868756bf12eb24a520a4552727c9cd108f577f7ae33e3c0110e39c,
  Sans-Regular 4659bc0c58c5028dd488ec928d41d9265db43d9b669fc14ca8b0832daca7b144,
  Sans-Bold 3973aa5054fb467dd5627245d3dc82e37bf16fe075756156a570455871351582,
  Mono-Regular 395fa5ab8d40c8eba390ced528744ea75a7f69aabf3e68b6f925ca0e39a27370,
  Mono-Bold 626655e94dd82f3f42549daf995c921b0915fa8ab1f4b839559e8892ea41d240.
  DejaVu (Bitstream Vera license) was the alternative: wider coverage, but
  larger and with metrics that match no common web font; Liberation matches
  Times New Roman, Arial and Courier New, which most SVGs name.

- **Glyph names** (`internal/pdf/pdffile/glyphs/`): the Adobe Glyph List 2.0
  (`glyphlist.txt`, 78 KB) and the ITC Zapf Dingbats Glyph List 2.0 (`zapfdingbats.txt`,
  4 KB), © 2002-2019 Adobe, BSD 3-Clause. They say which letter or symbol a name such as
  `eacute` or `a20` stands for in a PDF. The files are unchanged and have their license at
  the top. Source: https://github.com/adobe-type-tools/agl-aglfn

- **Widths of the standard fonts** (`internal/pdf/pdffile/font.go`): six rows of 95
  numbers, the widths of the ASCII letters of Helvetica and Times, which a PDF may leave
  out. The numbers are those that Adobe publishes for these fonts. No font or font file
  is embedded.

## Tools (not linked)

All of these are development tools, never needed to build or run kx. The
development image (`ci/Dockerfile`, Debian trixie with Go 1.27.5) has every
one at the version below, so `make <target> DOCKER=1` and `make dev-ci-run`
need only Docker; `make dev-tools` compares a machine's own tools with these
versions. libwebp (official release tarball, SHA-256 checked, also equal to
Ubuntu's orig tarball) and resvg (`cargo install --locked`) are built from
source in the image because Debian's versions differ.

- golangci-lint v2.16.0 in CI. It must be built with Go 1.27 or newer.
- `yaegi extract` (from the yaegi module) regenerates the eval symbols.
- resvg 0.48.1 (MPL-2.0) and fonttools: development only, see above.
  `make fonts` (internal/svg/fonts/gen.sh) checks the six Liberation files'
  digests and pins fonttools' timestamp, so a rerun is byte-identical.
- libwebp 1.3.2's command-line tools (img2webp, cwebp, webpmux,
  anim_dump, dwebp; package `webp`): development only, run as
  subprocesses by `make webp-fixtures` (ci/webpfixtures) to write the
  animated WebP fixtures and their reference frames in testdata/libwebp.
  The source frames are drawn in Go; reruns are byte-identical.
