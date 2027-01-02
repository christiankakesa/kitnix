# ADR 0004: a cache for the slow jobs (kache)

- **Status:** postponed, 2027-01-02. Nothing is built, and nothing is to be built for now: [Why it
  waits](#why-it-waits). Proposed on 2026-12-31 for v0.9.0; [step](#steps) 0, the count of what
  agents repeat, was done on 2027-01-01. The design below is kept as it was proposed. It gives a
  wrong result in some cases: [What has to change first](#what-has-to-change-first).
- **In short:** an optional cache, off until `KX_KACHE` is set (as proposed). It keeps the result
  of the few commands whose work costs much more than reading their input once: the media
  conversions, and transcription. A key is the SHA-256 of the bytes of the input and of all that
  changes the result. It saves time, not tokens, and little in one session *(measured)*: an agent
  comes back to a file with other flags far more often than with the same ones. It pays in a new
  session on the same file, and for a page of `transcribe`.
- **Related:** [ADR 0005](0005-kop.md), a cop inside kx, which would refuse before kache is asked;
  [ADR 0003](0003-kap-package.md), whose rule for its own files kache follows. The log of `run`,
  kept for 7 days in the temporary folder, and the list of encoders that `video` keeps in memory,
  are the precedents.

*Measured* marks a number taken for this draft; [Evidence](#evidence) says how.

## Why it waits

- **It would save little.** In a session, 3 of 192 calls were hits, and each saves less than a
  second *(measured)*. Across sessions it was 37 more, but the benchmark gives each run the same
  file, so that is the most there can be. Agents come back to a file with other flags, which this
  design does not help with.
- **The commands that would gain the most were never called** in those transcripts: `convert`, `cut`,
  `audio-extract`, `psd` and `transcribe`.
- **The risk is a wrong result in silence,** which goal 2 forbids. A review against v0.10.0 found two
  cases that the key does not see, and two more that are likely.
- **The clearest gain needs no cache.** Each page of `transcribe` runs whisper again. `run` has solved
  the same thing: the whole output goes into a log, and the next page is a `read` of it. A
  transcript can do that, too: one small pull request, with no key and no wrong hit.

**Look at it again** if agents are seen repeating the same slow call on real recordings, if somebody
asks for it with a case of their own, or if step 7, the decodes of one file under other flags, gets
a design: that is what a session repeats.

### What has to change first

1. **Files that the input names.** A playlist `list.m3u8` keeps its bytes while the film that it
   points to changes: the same call gave `#FD0000` before and `#0000FE` after *(measured)*. By the key
   below, the second one is a hit. The same goes for DASH, `ffconcat`, VobSub and pictures as `.y`.
   Only the formats that open no other file may be kept: v0.10.0 has their list, in
   `internal/video/formats.go`.
2. **The name of the input.** The same bytes are A-law as `tone.al`, mu-law as `tone.ul`, and no sound
   as `tone.bin` *(measured)*. The extension of each input belongs in the key. In
   [Tests](#tests), 2, a file with another extension has to give a new key.
3. **A file that changes during the work.** For `video`, and for the sound that kx does not decode
   itself, it is ffmpeg that reads, and not kx as it hashes. A recording that still grows would give
   an entry with the wrong key *(from reading)*. Size and time have to be compared after the work,
   and nothing is kept if they differ.
4. **The libraries of ffmpeg.** `/usr/bin/ffmpeg` on the development machine is 342 KB and loads 13
   libraries for media *(measured)*. An update of one of them leaves the program as it is, and so does
   a change behind a script in `KX_FFMPEG`. Entries would have to live for a shorter time, or the page
   has to say so.
5. **The inputs of a key** can come from what each command declares since v0.10.0
   (`Command.Access`). A gate that lets nothing else through can then prove in a test that none is
   missing, which replaces the test that reads the source.
6. **The folder can be read.** [ADR 0005](0005-kop.md) closes only its own files in `~/.kx`. A model
   could read the outputs of another project in `~/.kx/kache`.

## Context

An agent that works on a recording or a video comes back to the same file: the same sheet of
frames again, after a mistake elsewhere in its turn or after its context was cut; a conversion
it asks for again in a new session; a transcript that it pages through. Each time kx does the
work of decoding again.

**What a call costs.** On kx v0.9.0, in a sandbox *(measured)*, next to the time of one SHA-256
read of the same input, which is the least a cache has to do to know that its entry is the right
one:

| Command | Test input | Work | One hash of the input | Work ÷ hash |
|---|---|---|---|---|
| `video convert --max 720` | MP4, 60 s, 1280x720, 56.5 MB | 9,897 ms | 41 ms | 239 |
| `video frames --every 5s` | the same | 1,438 ms | 39 ms | 37 |
| `video sheet --count 9` | the same | 1,081 ms | 43 ms | 25 |
| `video probe` | the same | 67 ms | 43 ms | 2 |
| `img resize --max 1024` | PNG, 4000x3000, 1.3 MB | 357 ms | 0.9 ms | 406 |
| `img convert` | the same | 252 ms | 0.9 ms | 284 |
| `img info` | the same | 5 ms | 0.9 ms | 6 |
| `audio spectro` | MP3, 60 s, 1.0 MB | 148 ms | 0.9 ms | 157 |
| `audio wave` | the same | 116 ms | 0.9 ms | 117 |
| `audio silence` | the same | 74 ms | 0.9 ms | 80 |
| `audio info` | the same | 6 ms | 1.6 ms | 4 |
| `symbols .` | this repository: 1,480 files, 4.6 MB | 151 ms | 14 ms | 11 |
| `tree`, `search` | the same | 11 to 14 ms | 14 ms | 1 |
| `read`, `json`, `diff` | small files | 4 ms | under 0.1 ms | hundreds |

**What that table left out**, timed on 2027-01-01 on the development machine *(measured)*:

| Command | Test input | Work | One hash of the input | Work ÷ hash |
|---|---|---|---|---|
| `video cut --from 0:10 --to 0:20` | MP4, 60 s, 1280x720, 21.5 MB | 201 ms | 7.8 ms | 26 |
| `video audio-extract` | the same | 215 ms | 7.8 ms | 28 |
| `video sample --every 1s --rect 0,0,64,64` | the same | 846 ms | 7.8 ms | 108 |
| `img crop --rect 0,0,2000,1500` | PNG, 4000x3000, 1.6 MB | 149 ms | 1.4 ms | 106 |
| `img compare`, the picture with itself | the same, twice | 581 ms | 1.4 ms | 415 |
| `img sample --at 10,10 --rect 0,0,100,100` | the same | 82 ms | 1.4 ms | 59 |
| `img stack`, four pictures | the same, four times | 1,100 ms | 1.4 ms | 786 |
| `psd export`, 16 layers | PSD, 1000x1000, 4.0 MB | 50 ms | 2.2 ms | 23 |
| `audio transcribe`, base model | WAV, 12 s of speech, 24 kHz, 563 KB | 834 ms | 1.2 ms | 695 |
| `audio transcribe --from 0 --to 6` | the same | 847 ms | 1.2 ms | 706 |
| `audio silence`, `wave`, `spectro`, to compare | MP3, 60 s, 0.96 MB | 50, 69, 120 ms | 1.2 ms | 42 to 100 |
| `svg render` | SVG, 9.5 KB | 25 ms | 1 ms | 25 |

- **The start of kx is 4.7 ms.** `read`, `json` and `diff` take nothing else, so there is nothing
  to save for them.
- **Hashing costs as much as `search` and `tree` themselves.** A cache for them would make every
  call slower.
- **The work is in decoding.** For `frames`, `convert` and the audio commands it grows with the
  length of the file, as the hash grows with its bytes, so a file of an hour has much the ratio
  of this test minute. On the development machine, the media page says, 30 minutes of MP3 take
  1.4 s for `silence`, 2.1 s for `wave` and 2.8 s for `spectro`.
- **`sheet` is the other way round.** It seeks to its few frames, so its work is the same for a
  long file as for a short one, while the hash grows: about 0.76 s of 1,081 ms for a file of 1 GB.
  It is cached only while the input is under 256 MB, where the hash is under a fifth of the work.
- **`cut` and `audio-extract` are the least of the list.** They copy streams, 0.2 s here, and an
  entry is as large as the output.
- **`transcribe` takes as long for 6 s as for 12 s,** so a page of `--offset`, which runs whisper
  again on the same range, costs a whole call. For a long recording the audio adds to that: the
  media page has 2.7 s to prepare the input of whisper for 30 minutes of MP3.
- **`svg render` is 25 ms,** with 9.5 KB to hash: a hit would save 20 ms. Of too little to keep.

### What repeats

Counted on 2027-01-01 in the transcripts of the agent benchmark on the development machine
*(measured)*, as [step 0](#steps) asked. They hold 30 runs in which an agent called kx on a media
file: 192 calls of an action that kache would cache. A call is the same when its action and its
flags are, without `-o`, `--limit` and `--offset`; a file counts by its name.

| Task, and its files | Runs | Calls | Same call again | Same file again, other flags | First call on the file |
|---|---|---|---|---|---|
| `bar`, a video of 24 s | 21 | 147 | 3 | 79 | 65 |
| `photos`, 12 pictures | 3 | 23 | 0 | 10 | 13 |
| `pauses`, a recording of 3 minutes | 3 | 17 | 0 | 14 | 3 |
| `slides`, a video of 45 s | 3 | 5 | 0 | 2 | 3 |
| All | 30 | 192 | 3 | 105 | 84 |

The runs of one task get the same bytes. Across them, 37 more calls repeat a key that an earlier
run made: 40 of 192 in all.

- **In a session, an agent comes back to a file, not to a call.** It looks closer each time: a
  sheet of other times or another region, `sample` with a region or a colour changed a little,
  `silence` at seven to nine thresholds of one recording in a loop of the shell, four crops of one
  picture that differ by a pixel. The three repeats were the same frames twice and the same sheet
  once, each written to another folder.
- **A new session starts the same way.** `video sheet` with no other flag opened 8 of the 21 runs
  on the video. The benchmark gives every run the same file, so this is the most that a new
  session on a file repeats.
- **All 192 calls came through the shell,** each in a process of its own, so a cache in memory
  would have hit nothing.
- **The files are small,** and so is the time a hit saves on them: under a second. What a hit
  saves on a long recording is not measured.
- **No call** of `video convert`, `cut`, `audio-extract`, `psd` or `transcribe` was made. Their
  gain rests on the tables above and, for `transcribe`, on its page.

## Decision

**Goals**

1. A repeated call takes the start of kx, one read of the input and a copy of the output.
2. Never show a wrong result in silence. A hit gives the bytes the call would have made, or
   nothing is shown as one.
3. A switch, and with it off every command runs exactly as before.
4. Add no dependency.

**Not goals**

- Saving tokens. The output of a hit is the same text and one more line.
- A cache for `search`, `tree`, `read` and the other quick commands.
- The decodes of one file under other flags, which is what a session repeats. See
  [Alternatives](#alternatives) and [question 3](#questions-for-the-maintainer).
- An HTTP cache for `http`. See [Alternatives](#alternatives).
- Helping a first call that runs past the time limit of a client: a call that ends before it is
  done leaves no entry.

### The cache

**On and off.** `KX_KACHE` is set to `on` for the folder `~/.kx/kache`, or to a folder. Without
it, kache is off. `kx doctor` says which, and how big the folder is.

**When kache is asked.** After the check of a host and of kop ([ADR 0005](0005-kop.md)), and
after the command has refused what it refuses today, such as an output that is there without
`--force`. The key needs the bytes of the input, so nothing is read before the checks pass, and a
call that fails does not pay for its hash.

**What makes a key.** This list is not complete: see [What has to change
first](#what-has-to-change-first). Before any work, a cached command names the inputs of its key: the
files
it will read and the programs it will start, found as today. kache hashes the bytes of each input
as the command reads them, once. The key is a SHA-256 over:

- the bytes of each input file. No cached command reads a pipe *(measured)*: `video`, `audio`,
  `img` and `psd` answer `-` with `no such file or directory`;
- the name of the command and the value of each flag that changes the result, in a fixed order;
- the format of each output, which the extension of `-o` picks: `small.webp` and `small.png` are
  two results. Where a command makes up a name when `-o` is not given, the format follows from
  the input;
- the version of kx; for each external program and for the model of whisper, the path, the size
  and the time of change of its file. A new build is a new file. Hashing the model of 148 MB
  takes 52 ms here *(measured)*, half of what a hit may cost, and starting `ffmpeg -version` at
  every call starts a process. This is the one place where the key trusts a name and a time: see
  [Security](#security);
- what kx takes from the machine that changes the result: the number of threads whisper gets,
  the smallest of 8 and the CPUs.

Not in the key: where an output goes (the path in `-o`, but for its extension), `--force`,
`--limit`, `--offset` and `--timeout`.

**The entry.** A folder with `meta.json` and the files. `meta.json` has the key, when the entry
was made and last used, the version of kx, and for the result and each file its name, size and
SHA-256. The result is what the command has before it makes its text and its page: the
measurements of `sample`, the segments of `transcribe`, the sizes of the pictures, the exit code
and the notes. All of it is written under a temporary name and renamed, with what kx has for
atomic writes.

**A hit.** kx checks the result and each file against its digest, and copies a file to a
temporary name beside its output, as a write of kx does. A file that differs, a `meta.json` that
cannot be read or names another key, a file that is gone: the entry is deleted and the call runs
as if there had been none. Nothing reaches an output that was not made again. The command then
makes its text and its page from the entry with the paths of this call, so `-o` may differ from
the first time, and `--limit` may be that of a server. The result gets one note more, after the
footer as the other notes, and in `notes` with `--json`: `kache: hit, made 2026-12-30 18:02, 1.1 s
of work`. A time in the text, such as the seconds `transcribe` reports, is that of the first run.

**The bounds.** 1 GiB in all. When a write would go over it, the entry unused for the longest
goes first; a result that does not fit alone is not kept. Entries unused for 30 days are removed
at the next write, as the logs of `run` are removed after 7 days.

**Calls that overlap.** Two calls that compute one key both compute. The first entry to be whole
stays, and a call that finds it there when it puts its own throws its own away: a rename cannot
replace a folder that is there. Both have the same key, so the same result. A call that stops
before the end leaves no entry.

### What is cached

| Cached | Not cached |
|---|---|
| `video` `frames`, `sheet`, `convert`, `cut`, `audio-extract`, `sample`; `sheet` while the input is under 256 MB | `video probe`: a header is all it reads |
| `audio` `silence`, `wave`, `spectro`, `transcribe` | `img info`, `psd info`, `audio info`: a header is all they read |
| `img` `resize`, `crop`, `convert`, `stack`, `compare`, `sample` | `search`, `tree`, `symbols`, `read`, `diff`, `json`, `yaml`, `csv`, `pdf`: the hash costs as much as the work, or nearly |
| `psd` `export`, `cut` | `svg render`: 25 ms here, of too little to keep |
| | `http`, `ws`, `run`, `eval`, `edit`: their result is not a function of the input alone |
| | `tree --times`: it shows the time now |

- **The rule behind the table:** a command is cached when its work is 20 times one hash of its
  input or more, on the files of the tables, and long enough that a hit is felt. So `symbols` at
  11 is out, `sheet` at 25 and a second is in, and `svg render` at 25 and 25 ms is out.
- **`transcribe` keeps the transcript of one call, range included.** `--from` and `--to` stay in
  the key: whisper hears only the range, so the transcript of a range is not a cut of the
  transcript of the whole, and an entry of the whole would show a text that the call does not
  make. What the entry saves is the page: `--offset` today runs whisper again on the same range,
  as long as the first page *(measured)*. The media page then no longer has to warn about
  `--offset`. See [question 9](#questions-for-the-maintainer).
- **`video sample` without `-o` decodes the video again for each page,** says the media page.
  With an entry, a page costs a read. In the benchmark, 13 of its 37 calls wrote a CSV and paged
  that instead *(measured)*.
- **`img compare` ends with exit code 1 when the pictures differ.** The entry has the exit code,
  and a hit ends the same way.
- **`img` replaces an output that is there without asking,** and its `--force` only lets `-o` be
  the input file. A hit does the same.
- **Timed:** every row of both tables. `psd cut` alone takes its 0.4 s for 16 parts from
  [ADR 0001](0001-psd.md).

### Design

```text
internal/kache   the key, the store, the bounds; nothing of kx else
internal/<cmd>   names the inputs of its key, asks before the work, makes a hit, puts the result
```

- **A cached command changes in three places:** the lookup before the work, the making of a hit,
  and putting the result after it. The inputs of the key are the command's to name, as its flags
  per action are today, and a test holds it to them: [Tests](#tests), 2.
- **kache is not a command and not a tool.** There is nothing for a model to call. `kx doctor`
  reports it, and deleting the folder clears it. `kx help` is 28 lines of 30 *(measured)*: the
  last two are not spent here.
- **The files of kache are kx's own.** Under the gate of [ADR 0003](0003-kap-package.md) they are
  read and written as the log of `run` is: not declared, and outside `Dir`.
- **`KX_KACHE` is read as the other `KX_` variables are.** In kap it comes from `Options.Env`,
  as `KX_FFMPEG` does.
- **A line in `kx doctor` changes its golden files,** which are regenerated with the change.
- **`doctor` is not in kap,** so a host learns of a hit from its note.
- The standard library only: `crypto/sha256` is in the binary already.

### Security

- The folder is made with mode 0700, as the log folder of `run`: one user, and nothing to see for
  another.
- **The key has the bytes, never the name or the time of a file.** A file that changes keeps its
  old name, and may keep its old time; its new bytes give a new key. The one exception is a
  program or a model: a new build with the size and the time of the old one gives a hit of the
  old result. For that, a new build has to be put in the place of the old one with its size and
  its time of change kept: it does not happen by itself.
- **The model does not choose the key.** kache builds it from the parsed call.
- **A name in `meta.json` is a plain name.** It may not contain a separator or `..`; an entry
  that has one is no entry.
- **A damaged entry is a miss, never an error,** and never a result that differs from what the
  call would have made: the result and the files are checked against their digests before
  anything is shown or copied.
- **The digests are against damage, not against a person or a program that can write in the
  folder.** One who can, can change what a hit shows, as they can change a file that kx wrote.
- **Of an input, the folder keeps only its digest.** A hit writes what the call would have
  written, where it asks for it.
- **Outputs live on in the folder after a person deletes the file** that the call wrote, until
  they age out. [Consequences](#consequences) says it; `kx doctor` shows the size.

## Alternatives

| | Price |
|---|---|
| No cache | The work is done again at every repeat; `--offset` on `transcribe` runs whisper again |
| In memory, for the life of a `kx mcp` (as the encoders of `video`) | Nothing on the command line, where each call is a new process: all 192 calls of the benchmark came that way *(measured)*; gone at the end of a session |
| A cache for every command, by name and time of each file | The hash costs as much as the work for `search` and `tree` *(measured)*; and a file changed with its old name and time gives a wrong result in silence |
| The decodes of a file, for any flags: a frame of a video per time, the samples of a recording | More hits: 105 of the 192 calls came back to a file with other flags or another action *(measured)*. But one design per command, and large entries: [question 3](#questions-for-the-maintainer) |
| Pages by hand: `-o`, then `read` or `csv`, as the media page says for `sample` | Free, and the agents of the benchmark did it for `sample` *(measured: 13 of 37)*. Nothing for a sheet, a crop or a threshold |
| `Cache-Control` and `ETag` for `http` | Rules for `Vary`, credentials and `no-store` are many; a 304 helps only while the body is still at hand. A decision of its own, if agents are seen fetching one address again and again |
| Answering "unchanged since the last call" without the output | Saves tokens for a model that still has the text; kx cannot know. A small window drops the text, and the model pays a call to get it back |

## Consequences

- **It saves time, not tokens.** A hit costs one more line of output.
- **In a session it saves little:** 3 hits in 192 calls *(measured)*. It pays in a new session on
  the same file (37 more), and on a page of `transcribe` or `sample`.
- **A wrong hit is a wrong result in silence.** That is the risk of the whole design; the bytes in
  the key, the digests checked before anything is shown, the small list and the switch that starts
  off are the answer to it.
- **Each cached command has one more thing to keep right:** the inputs of its key, and the code
  that makes a hit. The test of [Tests](#tests), 2, lists them.
- **A deleted output lives on**, up to 30 days and 1 GiB in all. `kx doctor` shows it.
- **A miss costs one read of the input more, and one write of the result into the folder.** For
  `video sheet` in the sandbox that is 43 ms of 1,081 ms, 4%; near 256 MB, a fifth, which is why
  256 MB is the limit of `sheet`.
- **Cost for agents:** none while it is off; one line on a hit; no tool and no help line more.

### Tests

1. **Same bytes:** with kache on, every golden case of a cached command gives the output it has
   today; called again, the same output with the note of the hit; called with another `-o`, the
   same text with the new path in it.
2. **Each input of each key:** one byte of the input, the time of change alone, a renamed file
   with the same bytes, the version of kx, a new build of ffmpeg (a file of another size or
   time), another model file, each flag, and the extension of `-o` (`.png` against `.webp`): each
   gives a new key, or no new key, as the list says. `--force`, `--limit`, `--offset`, `--timeout`
   and the path of `-o` give the same key. A test reads the source and fails for a cached command
   that does not name its inputs.
3. **Damage:** a truncated file, a result that differs from its digest, an edited `meta.json`, a
   file that is gone, a name with `..`: a miss, and no error. Nothing is written to the output
   that was not made again.
4. **The bounds:** over 1 GiB, the entry unused for the longest is gone; a result over 1 GiB
   alone is not kept; entries of 31 days are removed at the next write.
5. **At once:** two processes on one key both end well, the entry is whole, and one of the two is
   in the folder.
6. **A call that stops** before the end leaves no entry and the output of today.
7. **Fuzzing** of the reader of `meta.json`, and of the builder of keys.
8. **Off, and a home that cannot be written:** kache is off with no error, and `kx doctor` says
   why.
9. **The gate:** a cached command declares no access that it did not
   declare before, and the entry is read and written as kap's own file. The folder and the
   environment of a host are the same after a hit and after a miss.
10. **The exit code:** `img compare` of two pictures that differ ends with 1 on a hit, as on a
    miss.
11. **The page:** `transcribe` with `--offset` gives, without running whisper, the text that a
    second run gives today; over a server started with `--limit 60`, the page is that of the
    server.

### Targets

| | Target |
|---|---|
| A hit of `video sheet` on the test file | under 100 ms, against 1,081 ms |
| A hit of `video convert` | under 150 ms, against 9,897 ms |
| A miss | at most 5% slower than without kache; for `sheet` near 256 MB, a fifth |
| Growth of the binary | at most 100 KB |
| `kx help` | unchanged, 28 lines |
| The calls of [What repeats](#what-repeats), replayed with kache on | the 40 hits counted there, and each the text of the call without kache, with the note |

### Steps

Effort as in the [roadmap](../roadmap.md): S is one small pull request, M a few, L more than
that.

| Step | What | Effort |
|---|---|---|
| 0 | **Done on 2027-01-01.** The count in the transcripts of the agent benchmark: [What repeats](#what-repeats) | S |
| 1 | `internal/kache`: the key, the store, the bounds, atomic writes, fuzzed. No command uses it yet; `kx doctor` says whether it is on | M |
| 2 | `video sheet`, `frames` and `sample` go through kache; the calls of the benchmark are replayed on them | S |
| 3 | `audio silence`, `wave`, `spectro`; `img resize`, `crop`, `convert`, `stack`, `compare`, `sample` | S |
| 4 | `video convert`, `cut`, `audio-extract`; `psd export`, `cut` | S |
| 5 | `audio transcribe`: the transcript of a call is an entry, and each page comes from it | M |
| 6 | The docs: media (`--offset` no longer runs whisper again), run (`KX_KACHE`, beside `doctor`), SECURITY (a folder in the home folder), and the hit times on the benchmarks page | S |
| 7 | A design for the decodes of one file under other flags: [question 3](#questions-for-the-maintainer) | sized by that design |

**Step 0 decides.** The video keeps the first place: it has the only repeats of a session. Steps 3
to 5 gained nothing in the benchmark; on a long file they gain what the tables say. Step 7 is
what a session repeats.

**Stop and think again** if the replay of step 2 gives a text that differs from the call without
kache, or none of the three hits of a session: then the design is wrong where it is simplest, and
nothing else is built on it.

## Questions for the maintainer

They are open until somebody takes this up again. Each has a proposal and its price.

**1. Off by default?** **Yes, until `KX_KACHE` is set.** *Price:* those it would help most, with a
small model and a short tool timeout, are the least likely to turn it on. So the page on small
models in [docs/agents](../agents/README.md) gets one line. The other way, on by default: kx keeps
copies of outputs that nobody asked for, before a first wrong hit has been met. Step 0 gives no
reason to look again at 1.0 before step 7 exists: 3 hits in 192 calls in a session.

**2. By the bytes, or by the name and time of the file?** **The bytes.** The programs and the
model by path, size and time. *Price:* a miss reads its input once more: 43 ms for 56 MB in the
sandbox, and only the listed commands read. A new build of a program with the size and the time
of the old one gives a hit of the old result.

**3. Whole results, or the decodes of a file?** **Whole results first; the decodes are step 7.**
*Price:* until step 7, a session gains almost nothing: 3 hits of 192 *(measured)*. The other way
first is one design per command before anything has been shown to work.

**4. Where does it live?** **`~/.kx/kache`, beside `~/.kx/bin`, as proposed.** *Price:* the tools
of macOS and Windows that clean caches do not know it, as they do not know the log of `run` in the
temporary folder. The other way is the cache folder of the system (`os.UserCacheDir`): then the
files of kx are in two places.

**5. One GiB and 30 days, with no setting?** **As proposed.** *Price:* a user with a small disk
deletes the folder by hand. A setting can come when somebody needs it.

**6. A command `kache`?** **No, as proposed:** `kx doctor` reports it and the folder is deleted by
hand. *Price:* no `kx kache clear`. The other way takes one of the last two lines of `kx help`,
and is one more tool that every session describes, for a model to clear a cache.

**7. HTTP in kache?** **Not in this ADR.** A decision of its own, if a run of the benchmark shows
agents fetching one address again and again.

**8. The same for the command line, MCP and kap?** **Yes:** all three read `KX_KACHE`, kap from
`Options.Env`. *Price:* `doctor` is not in kap, so a host sees a hit only by its note.

**9. `--from` and `--to` of `transcribe`: in the key?** **In the key.** whisper hears only the
range, so a range cut out of an entry of the whole is not the text that the call makes: that is
goal 2. *Price:* a range after the whole is a miss. An entry of the whole recording, which
whisper is asked for in one go, can be a flag of its own later.

## Evidence

- **2026-12-31, in a sandbox:** the binary of v0.9.0 for linux/amd64 (its SHA-256 checked
  against `SHA256SUMS` of the release), Linux with 2 vCPUs of an Intel Xeon, a throwaway script
  outside the repository. Timings are the median of 5 runs of each command; every file was in the
  page cache. The hash is one SHA-256 over the bytes of the input; for the repository, over its
  1,480 files. It was timed next to each command, so it differs a little between rows that have
  the same file. The inputs were made by ffmpeg (`testsrc2`, a sine wave) and a written SVG, so a
  rerun has the same bytes. The help was counted with `kx help | wc -l`.
- **2027-01-01, on the development machine** (Linux under WSL 2; ffmpeg 6.1.1, whisper.cpp
  1.9.6-dev with ggml-base.bin of 148 MB): the median of 5 runs with `kx run --times 5`, so with
  the start of kx. The inputs: from ffmpeg, as before, an MP4 of 60 s, 1280x720, 21.5 MB, a PNG
  of 4000x3000, 1.6 MB and an MP3 of 60 s, 0.96 MB; a WAV of 12 s of speech, 24 kHz, 563 KB,
  that was on the machine; a PSD of 16 layers of 1000x1000 written by `kx psd write`, 4.0 MB;
  and the wordmark of the repository, 9.5 KB. The hash is `sha256sum`, a program of its own: 1 ms
  is its floor here.
- **Step 0:** counted on 2027-01-01 with `kx json` over the 130 transcripts under
  `bench/results/` on the development machine. The folder is not in the repository. The runs are
  those of the variants that have kx; 30 of them called kx on a media file. Left out: calls with
  `--help`, and the actions that read only a header. A file counts by its name, so a call through
  a variable of the shell counts as another file: the counts of the same file again are the least.
  A loop of the shell counts as one call.
- **2027-01-02, on the development machine, with v0.10.0:** eight of the commands take the same time
  as with v0.9.0, within 6%. The colours of the playlist are from `video sample`, before and after
  its segment was replaced. The three names of one sound were given to `audio info`.
- **Not measured:** what a hit costs, as kache is not built: the targets are expected from the
  hash and the copy. Nor macOS and Windows, nor a file long enough that a page costs minutes.
