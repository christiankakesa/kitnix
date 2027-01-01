# ADR 0003: the commands as a Go package

- **Status:** accepted, 2026-12-30. Built, 2027-01-01. How to use it: [the guide](../library.md).
  The maintainer's answers are in [Questions answered](#questions-answered).
- **In short:** `github.com/christiankakesa/kitnix/kap` lets another Go program call the
  commands in its own process. It is a thin layer over `internal/`, and the host is asked
  before a command touches anything. `kx` stays as it is, but for two fixes: links that lead
  out of a folder ([question 1](#questions-answered)), and stopping a program on Windows
  ([question 8](#questions-answered)).
- **Related:** the [output contract](../output.md) and [SECURITY.md](../../SECURITY.md).

*Measured* marks what we ran ourselves; [Evidence](#evidence) says how.

## Context

The Kitnix Aspect Primitives (KAP) are commands of `kx`. All their code is under
`internal/`, so a Go program can use them only by starting `kx` or `kx mcp`. A Go host should
be able to offer them to a model as its own tools, behind its own permission prompts.

A command is already a plain function from an `Input` to a `Result`, and `kx mcp` already
does what a host needs for one call. What is missing is a public door, and good behaviour
inside a program that is not `kx`:

| # | Today, in the process of a host | Answer |
|---|---|---|
| 1 | Importing the commands silences the host's logger *(measured)* | `cmd/kx` does it, not an `init` |
| 2 | `../x` is read, and an absolute path outside is edited *(measured)* | [The check](#the-check) |
| 3 | No command says what it will touch | [The check](#the-check) |
| 4 | `run -- env` shows the host's API keys *(measured)* | [The environment](#the-environment) |
| 5, 6 | `eval` moves the host's working folder, or starts the host's `main` again *(measured)* | `eval` is [not in the first version](#questions-answered) |
| 7 | A script calls commands past any check *(measured)* | [Scripts later](#scripts-later) |
| 8 | The data of `search` is `[]search.Match`, an internal type *(measured)* | `Data` gives JSON |
| 9 | `/dev/stdin` reads the host's input *(measured)* | [Question 3](#questions-answered) |
| 10 | Memory that the host allocates stops a small query, exit 8 *(measured)* | [Question 3](#questions-answered) |
| 11 | The version of kx is that of the host | [Question 3](#questions-answered) |
| 12 | The tool descriptions are in a package that imports the MCP SDK | They move to `internal/tooldesc` |

Looking for these, we found six more:

| # | Today | Answer |
|---|---|---|
| 13 | `search`, `symbols`, `img info` and `audio info` on a folder followed a link in it to a file outside *(measured)* | [Links](#the-check), fixed in `kx`, too, as [step 0](#steps) |
| 14 | A program is looked up in the host's `PATH`, whatever environment it is given *(measured)* | It is looked up in the chosen one |
| 15 | kx reads the environment for itself, too: proxies, `KX_FFMPEG`, `KX_WHISPER_MODEL`, `KX_MAX_MEMORY`, the home and temporary folders | [The environment](#the-environment) |
| 16 | ffmpeg opens what a playlist names: `video probe` on a `.m3u8` read a file outside *(measured)* | For a call that is held, ffmpeg gets a [list of the formats](#the-check) that stay in one file |
| 17 | A panic in one of four goroutines (three in `ws`, one in `run`) would end the host | They get a guard, as the others have |
| 18 | On Windows, stopping `run` stops the program but not what it started | A job object, see [question 8](#questions-answered) |

## Decision

**Goals**

1. One implementation. Nothing is copied, and no public name shows an internal type.
2. A host pays only for the aspects it imports.
3. Nothing is read, written, run or contacted before the host has agreed.
4. The host owns the process: its logger, signals, folder, environment and streams.

**Not goals**

- A sandbox. See [what the check cannot do](#what-the-check-cannot-do).
- A typed Go function for each command. See [Alternatives](#alternatives).

### The API

This is the shape at the end of step 4. The
public names of today are in [a golden file](https://github.com/christiankakesa/kitnix/blob/main/kap/testdata/api.golden).

```go
package kap

type Options struct {
	Dir       string   // relative paths start here; required
	Env       []string // for programs, and for kap itself; nil: DefaultEnv()
	Check     func(ctx context.Context, c Call) error // nil: only reads inside Dir
	Limit     int      // lines shown when a call gives no limit; 0: 200, as kx
	LogDir    string   // for the whole output of a long run; "": as kx
	MaxMemory int64    // that one query or PDF may take; 0: as kx
}

func New(o Options, aspects ...Aspect) (*Box, error)

func (b *Box) Tools() []Tool        // name, summary, notes, examples, description, schema
func (b *Box) Instructions() string // how to read hints; for the system prompt

func (b *Box) Do(ctx context.Context, name string, args []byte) Result
func (b *Box) Data(ctx context.Context, name string, args []byte) ([]byte, error)
func DataAs[T any](ctx context.Context, b *Box, name string, args []byte) (T, error)

type Error struct { // what Data returns
	Exit          int
	Message, Next string
}

type Tool struct {
	Name, Summary   string
	Notes, Examples []string
	Description     string          // what kx mcp publishes: the three above in one text
	Schema          json.RawMessage // JSON Schema of the arguments
}

type Result struct {
	Text string // what kx mcp would send, errors included
	Exit int    // the exit codes of kx
	Cut  bool   // there is more
	Next *Next  // the call for the next page, or nil
}

type Next struct {
	Name string
	Args json.RawMessage
}
```

```go
box, err := kap.New(kap.Options{Dir: workspace, Check: ask}, files.All(), run.All())
res := box.Do(ctx, "search", []byte(`{"pattern":"TODO"}`))
found, err := kap.DataAs[struct{ Total int }](ctx, box, "search", []byte(`{"pattern":"TODO"}`))
```

- **`Do` returns no error.** All that goes wrong has a text that the model must see and an
  exit code, as in MCP. With an error beside it, a host could forget to pass on one of the two.
- **`Next` comes from the renderer**, which alone knows where the 32 KiB cap fell. It has a
  name because a next step can be another command: a long `run` continues with `read`. The
  first version fills it for pages only.
- **`Data` returns the `data` of `--json`, and `DataAs` decodes it.** One method with a pointer,
  as `json.Unmarshal` has, would need `any` in the public API, and a script engine passes plain
  values more easily. Exit codes over 1 give an error with the exit code, the message and the
  next step; incomplete data gives an error that says why. Both come with the data there is.
  An `errors.Is` finds the error of the `Check`, or that of the `ctx`.
- **`Dir` is looked up once**, by `New`. Later changes of the working folder of the process, or of a link
  in `Dir`, do not move a Box. If a link takes the place of the folder itself, calls are refused.
- **"Everything" has the exceptions of `kx.Data`:** `run` keeps the start and the end of the
  output, `tree` its depth and entries per folder, `search` skips files over 50 MB. The data
  says so. It also names the paths that `search` was given and did not find, under `skipped`.
- **The contract is [output.md](../output.md).** `Do` gives the bytes of the MCP tool, but for the
  [differences](#where-do-differs-from-mcp) that the check and the environment bring.
- **Calls can overlap**, also on one `Box`. Two edits of one file wait for each other, as today.
- **When `ctx` ends**, the call stops what it started and returns. Some steps cannot be
  interrupted, such as the encoding of a large image: the call then returns after that step. A
  program that `run` leaves in the background after a normal end stays, and the text says so.

### Packages

```text
kap             Box, Options, Call, Access, Tool, Result
kap/files       read, search, tree, edit, diff
kap/symbols     symbols
kap/run         run
kap/data        json, yaml, csv, pdf, http, ws
kap/media       img, psd, video, audio, svg; Programs()
internal/...    everything they call, as today
```

`files.All()` returns a `kap.Aspect`, a struct without public fields. `kap` gives the function
that makes one to a small internal package, and `kap/files` takes it from there. We built this
outside the repository: a host in another module compiled, ran `search`, and `go doc` showed no
internal type *(measured)*. `kap` never imports `internal/app`.

### The check

`Check` gets the command, its arguments and a list of accesses, before anything happens:

```go
type Call struct {
	Name   string
	Args   json.RawMessage // as the model sent them
	Access []Access
	Later  bool // the call is under way: a redirect
}

type Access struct {
	Kind   Kind     // Read, Write, Run, Network
	Target string   // absolute path without links, path of the program, or URL
	Given  string   // the same, as the call has it
	Tree   bool     // the folder and all that is in it
	Inside bool     // in Options.Dir, or a log that this Box wrote
	Args   []string // Run: what the program gets
	Tool   bool     // Run: a program that kap needs itself, such as ffmpeg; Args is empty
}
```

- **It is called once for each call**, also when the list is empty. The one exception is a
  [redirect](#questions-answered). Concurrent calls ask at the same time; a host that shows prompts puts
  them in a row itself.
- **An error refuses the call.** The model sees its text, with exit code 4, and does not learn
  whether the file exists.
- **A `Check` that panics has refused the call.** One that answers after the end of `ctx` comes too late:
  the call has ended, with the exit code for that.
- **A host decides by `Access`, not by `Args`**, which a command can read in another way: it takes `path`
  for `file`, for example.
- **`Inside` is worked out by kap**, so that no host compares strings: links, `..` and file
  systems that ignore case are easy to get wrong. It is only said when it is certain: a path that
  leads nowhere, or that the system does not let us follow, is not `Inside`. The same goes for one
  that takes more than 4,096 looks at files: links with long texts could keep the check busy for long.
- **A file that does not exist yet** has the real path of the nearest folder that does, and the rest
  of the name as given. A link to nothing has the place where it leads: it can come alive during a call.
- **What was checked is what is opened**: a call that is held opens the real path, not the one given.
- **A program keeps its name**, since many go by it: `poweroff` and `systemctl` can be one file. The
  target of `Run` is the program in its real folder, and can itself be a link. `Inside` is about the
  file behind it. That file, the folder and the arguments are compared again before the start. The
  target is empty if the `PATH` has no such program.
- **What was told is what is started.** A link such as `/proc/self/cwd/tool` can lead a new process to
  another file than the one that was checked. The target is then the file itself. If that is not
  certain, nothing is started.
- **A server is told by its URL**, before its name is looked up. Letters of other alphabets can look
  like those of another name, so the name is in ASCII. This is also what is looked up, and what the
  server or a proxy gets. Nothing is sent if a name has no such form, or if there is none.
- **A header `Host` that names another site** is told as an address of its own, since a server with
  several sites goes by it. The call can then go there, too. If it is no host name, nothing is sent.
- **A password in the URL of a call is in the target, too**: a host should not show or log it.
- **A held call goes to other pages of the server it named**, as redirects within a site do, and from
  `http` to `https` on the same name, with the usual ports. Before any other redirect
  the host is asked again. If it does not agree, the call ends with exit code 4, its text and the address.
- **The address of a redirect comes from a server**: `Given` is the same as `Target`. The model can still have
  chosen it, since some servers send a client on to any address that is in the first one.
- **The headers of a call go along**, as Go does it: cookies and `Authorization` only to the same name,
  whatever the port and also without TLS, or to one below it, and others to every server that the host agrees
  to. Two do not: `Host`, which the question would not name, and the `Referer` that Go adds, which has the
  whole address of the page before, with a key that is in its query *(measured)*.
- **An address with a zone** is only for the local network, as `fe80::1%eth0`, and there is no dot in the zone.
  Nothing is sent to `::1%.example.com`, which is this machine and looks like a name in `example.com`.
- **On Windows, a path on another computer is told as it is given**, such as `\\server\share\a.txt`. To
  look at it, Windows logs in to the server with the name and a hash of the password of the user, so
  kap does this only when the host has agreed. If the path then leads somewhere else, it is not opened.
  A link to another computer that is only found is left out, and not looked up. A junction or a mounted
  disk in a folder on another computer is refused: it leads to a place that only that one knows.
- **A program on another computer is not started**, also when the host agrees: to find out which file it
  is, with which extension, somebody has to look there first. Two are no others: that of `Dir`, and
  those with a folder in the `PATH` of `Env`, which the host has chosen.
- **Links lead where the system says.** Windows takes `..` out of the text of a link before it looks at
  anything. And a link that is found behind a junction starts from there, not from where the junction
  leads. A test compares both with Windows, in random folders full of links. By a link to `a.`, Windows
  opens the file with this name, but a program that asks for it gets `a`. So nobody can look at where
  such a link leads: kap refuses it if it is named, and leaves it out if it is found.
- **A host must refuse a `Kind` it does not know.** Later versions may add some.
- **ffmpeg, ffprobe and whisper.cpp are told without arguments** (`Tool`). kap writes those from what
  is in the file, which nothing opens before the host has agreed. It gives them only files that were
  told, by their real paths. So `video cut` refuses formats of many files, such as `.m3u8` and `.mpd`,
  and a `%d` in a path is no pattern. A program for `run` still gets exactly the arguments that were told.
- **ffmpeg opens no other file for a held call.** It goes by what is in a file: a text with the name `a.mp4`
  can be a list of others. On Windows, such a list can name `\\server\share`, and ffmpeg then logs in there
  with a hash of the user's password *(measured, with a playlist)*. So kap gives it a list of 363 formats that
  open nothing else, from its source. The others are refused: playlists, DASH, `ffconcat`, IMF, MLV, VobSub,
  scripts, and a picture `.y`, which has more files beside it. *Price:* a format that is newer than the list does not
  work with kap until somebody adds it. `kx` opens all of them, as before.
- **These programs start in their own folder**, and not in `Dir`. whisper.cpp loads each library with the name of a
  backend that is in the folder where it starts, and runs the code in it *(measured)*: the model could
  have put it there. A link is followed first: the folder of the link does not count.
- **A batch file is not taken for one of them.** On Windows, `cmd` takes `a&b.mp4` for a file and a command
  *(measured)*, and the host does not see the arguments. `kx` refuses it, too.
- **They are looked for by the rules of `run`.** The places are `KX_FFMPEG` and the like, `.kx/bin` in the home
  folder and the `PATH`. The host has chosen these, so they can be on another computer, but a
  link in them cannot lead to one that it has not named.
- **The list is the most that a call does.** What is in a file decides whether `audio` needs ffmpeg.
  `video audio-extract` without `-o` tells the seven names that its output can have, and writes one.

Two things work together. [Question 1](#questions-answered) has the reasons.

1. **Each command declares its accesses** from its arguments: `Access(in) []Access`, next to
   `Run`. This is what the host is asked about.
2. **A gate holds commands to it.** All files are opened, all programs started and all
   connections made through a layer that the input carries. It refuses what was not declared
   and allowed. `kx` passes a gate that allows everything.

| Command | Known from the arguments | Found on the way |
|---|---|---|
| `read`, `json`, `yaml`, `csv`, `pdf`, `img`, `psd`, `svg` | the files, `--with`, `--guide`, masks, `-o` | |
| `search`, `tree`, `symbols`, `diff`, `img info`, `audio info` | the folders, each as a tree | links that lead out |
| `psd cut` | also the folder of `-o`, as a tree: the guide has the names of the files | links in it that lead out |
| `edit` | every file that `--edits` names, `--old-file`, `--new-file` | |
| `http`, `ws` | the URL, `--rawfile`, `-o` | redirects of `http`; `ws` follows none |
| `run` | the program, its arguments, `--cwd`, `--save` | all that the program does |
| `video`, `audio` | the files, `-o`, ffmpeg, ffprobe and whisper.cpp, the model | for `audio info`, links that lead out |
| `video frames` | also the folder of `-o`, as a tree: the length of the film decides how many files | links in it that lead out |

**Links.** A link found in a folder, whose target is outside of what the call names, is left out,
with a note that names it. `kx` does the same. To read it, the model names it, and the check then
sees the real target. The other way, to ask again in the middle of a search, could ask a person
once for each link.

**What a command touches for itself:**

| Access | Rule |
|---|---|
| The log of a long `run` or `ws`, outside `Dir`; the oldest are deleted | Not declared: it is kap's own file. Reading it back is declared, and is `Inside` |
| A folder for whisper.cpp, and on Windows the locks of `edit`, both in the temporary folder | Not declared: kap's own files, and nothing of them is shown |
| Temporary files beside a file that is written, and folders missing on the way to it | Part of the declared write |
| `.gitignore` and `.git/info/exclude` above the folder, and ignore files that are links | Not declared: they decide which names are shown, and nothing of them is |
| Names like the missing one ("did you mean") | Only from a folder that is `Inside` or was allowed as a tree |
| ffmpeg, ffprobe and whisper.cpp | `Run`, with the path that was found |

### What the check cannot do

It is a permission check, not a sandbox. The documentation will say so first.

- **What a program does is unknown.** The check sees `go test ./...`, not what the tests open.
  Of ffmpeg we know it only as far as its source and our tests go.
- **It is not proof against a program that runs at the same time** and replaces a file or a folder
  between the check and the opening or the start.
- **On Windows, an argument of a batch file can start another program.** `cmd` runs the file, and
  has rules of its own for a command line ([os/exec](https://pkg.go.dev/os/exec#Command)): after
  `tool.bat "x&ver"` it runs `ver`, too *(measured)*. The check sees the arguments as they are given. A
  host that allows a `.bat` or `.cmd` file has to look at them, or refuse those with `&`, `|`, `<`,
  `>`, `^`, `%` or `"`. The path of the file has no such effect.
- **A hard link** to a file outside looks like any file inside.
- **A file system can show each process something else**, as one made with FUSE can. The check knows
  this of `/proc` and `/dev/fd` only.
- **Host names are not resolved.** The check sees `example.com`, not the address behind it. The
  rule of `kx http` stays: if the first server is public, no redirect leads to a private address. If the first
  one is private, the rule does not hold, also after a public one in between.
- **A proxy is not told.** The check sees the server that a request is for, also when a proxy of the
  environment gets it. The proxy looks up the names, so `kx` cannot see there that one is a private address.
- **Certificates, the time zone and the way to look up names** are those of the host's process, also when
  `Env` has `SSL_CERT_FILE`, `SSL_CERT_DIR` or `TZ`. Go reads them once for the whole program. A query
  can show the time zone, with `strflocaltime` *(measured)*.
- **The parser of `symbols` reads variables of the host's process.** One of them,
  `GOTREESITTER_GRAMMARGEN_BLOB_DIR`, names a folder whose grammars it opens past the gate
  *(measured)*. No call can set it.

### The environment

`Env` is for the programs that `run`, `video` and `audio` start, and for kap itself: `PATH` to
find them, `KX_FFMPEG`, the proxies, the home folder. Only `DefaultEnv()` reads the environment of
the host. Proxies then need `httpproxy` from `golang.org/x/net`, which is a dependency already.

- **A relative path in it does not count**, also in `PATH`: it would start from the working folder of the
  host, which a call has nothing to do with.
- **If it names no temporary folder**, that of the process is used. On some systems it is the user's own.
- **An empty list is not nil.** A host that gives one gets programs without any variable, and not
  those of the process. On Windows, Go adds `SYSTEMROOT`.
- **A program can find out more than it is given**, since it runs as the same user. On Linux it can read the
  environment that the host was started with, in `/proc`, and on Windows the one that it has now, in its
  memory *(both measured)*. What must stay secret must not be there.
- **`LogDir` has to exist**, as `Dir` has. The logs are in it directly, and those of more than a week are
  removed when a new one is made.

### Where Do differs from MCP

- No similar names from a folder that the check did not see.
- `http` shows the final URL with its name in ASCII, as it was checked.
- A file that is written by the name of a link to nothing goes where the link leads, as the host was
  told. `kx` puts the file in the place of the link. If a folder in the path that the call names is such
  a link, both refuse.
- `img info` on a folder says that a link to nothing outside, or to a folder outside, was not allowed, and
  not that it is missing or a folder.
- ffmpeg gets the name of the file that a link leads to. A link `a.tga` to a file without an extension
  can fail, since ffmpeg knows some formats by the name only.
- ffmpeg has a process group of its own, so that a call can stop it with what it has started. A signal
  to the group of the host does not reach it.
- What the environment decides follows `Options.Env`.
- A script can see another path as `$0` than the one given: that of its real folder. The name at the
  end stays, except behind a link through `/proc`. On Windows, a program that is started in a linked
  folder sees the real one.
- A call that the host refuses has an error of its own.

### Scripts later

`eval` can join as one more aspect, without a change in what is above:

```go
package script // kap/script, not in the first version

// Engine runs a script. do and data are the methods of the Box.
type Engine interface {
	Run(ctx context.Context, src string, do DoFunc, data DataFunc, out io.Writer) error
}

func With(e Engine) kap.Aspect
```

- **Any interpreter fits.** `Do` and `Data` take and return plain values, so an engine can hand
  them to a script as ordinary functions. A host can do this itself today, without `kap/script`.
- **A call from a script is a call of the Box**, with the same check. This is problem 7 solved by
  the structure.
- **The script itself** would be a new `Kind`, with the source for the host to show.
- **Problems 5 and 6 stay with the engine.** One that can move the working folder or end the
  process, as yaegi with `os`, needs a process of its own. Then the host's `main` must take part.
  This is why `eval` is left out now.

## Alternatives

| | Price |
|---|---|
| The host starts `kx mcp`, as today | A second program to install and update. The host sees a call only as text, and must work out by itself which files it touches |
| Make the packages under `internal/` public | All their names become a contract, and `kx` could hardly change inside |
| One typed Go function for each command, `Search(pattern)` | A second contract beside the JSON one. A model sends JSON; for a host's own code `DataAs` is enough. It can be added later |

## Consequences

- **Every command gets a second function to keep right.** The gate finds a mistake in the tests,
  not at a user.
- **About 120 places change** in the command packages: 56 direct calls of `os` and 62 of `fsx`
  *(measured)*. This is the largest part of the work, and it is where `kx` itself could break.
- **A new public contract**, see [question 7](#questions-answered).
- **Importing `kap/media` registers image formats** with Go's `image` package, as the import of
  any decoder does. `image.Decode` of the host then knows them, too.
- **The library for FLAC writes to the standard logger** of the process, one line for each part of a file with 24 or
  176.4 kHz. `kx` turns that logger off; kap must not.
- **`kx` changes on Windows:** a timeout of `run` also ends what the program started. And a link in a
  folder to another computer is left out without a look at that computer, also when it is an ignore
  file. `edit`, and others that write by a link with `..` in its text, now change the file that Windows
  opens, and not another one. `diff` of two folders compares junctions by where they lead, as links.
- **`kx` no longer follows links out of a folder.** A project that keeps shared files behind links
  has to name them.

### Size

Stripped, linux/amd64, before it was built *(measured)*. [The guide](../library.md#the-tools) has the sizes of today,
which are at most 0.5 MB more:

| Commands | MB |
|---|---|
| an empty Go program; one with `net/http` | 1.5; 5.9 |
| files | 5.6 |
| files, run | 5.9 |
| files, symbols | 10.1 |
| files, symbols, data | 14.6 |
| files, symbols, data, media, run | 19.8 |
| `kx`, with yaegi and the MCP SDK | 27.4 |

A host that has `net/http` already pays 1.8 MB for the files, not 5.6.

**A host does not have to set the grammar build tags.** Without them a program is at most 21 KB
larger, starts in the same time and gives the same outlines *(measured)*.

### Tests

1. **Same text:** `TestSameOutputAsCLI` runs each case through `kap`, too.
2. **Nothing undeclared:** the same cases run with a gate that fails the test. A second test reads
   the source: a command package that calls `os.Open`, `exec.Command` or an HTTP client directly
   fails, and so does a command without `Access`.
3. **The check** sees the real target, and can refuse it: `../x`, an absolute path, a link named in
   the call that leads out, a write, a program, an address, a redirect. A link found in a folder is
   left out and named.
4. **The host is left alone:** logger, working folder, environment and signals are the same after
   an import and a call of each command. A key in the host's environment is not in `run -- env`.
5. **Imports:** `kap/files` pulls in no yaegi, MCP SDK, tree-sitter or media library.
6. **The API** is in a golden file, and no exported name has an internal type.
7. A host **in a module of its own** builds in CI, lists its tools, searches and edits a file.
8. **Many calls at once** on one `Box`, edits of one file among them, under `make test-race`.
9. **The end of `ctx`** ends a `run` with all that it started.

### Steps

Effort as in the [roadmap](../roadmap.md): S is one small pull request, M a few, L more.

| Step | What | Effort |
|---|---|---|
| 0 | Links that lead out of a folder, in `kx` itself (13) | S |
| 1 | Problems 1, 11 and 17; the limits of 10 as a setting; tool descriptions out of `mcpserver`; the renderer says what it cut. No change in output | M |
| 2 | The gate, which also solves 9, and `Access` for every command, with the tests. No change in output | L |
| 3 | `kap`, `kap/files`, `kap/symbols`, the check, a host in a module of its own | M |
| 4 | `kap/run` with the environment (14, 15) and the job object (18); `kap/data` with redirects; `kap/media` | M |
| 5 | `docs/library.md`, a line in the README, sizes in `DEPENDENCIES.md` | S |

Step 2 is one pull request for each aspect, not one for all. The hints of [question 4](#questions-answered)
follow after step 3, as a change of their own.

*Measured* for the first of them, on 12,000 files: `search` and `tree` of `kx` are not slower. A
`search` that is held to its declaration takes about 3% longer than one that is not.

**Stop and think again** if step 2 makes `search` or `tree` on a large project more than 5% slower,
or if a command needs an access that it cannot name before it runs, other than those above. Neither
was the case.

## Questions answered

By the maintainer, on 2026-12-30. Each has the answer and its price.

**Module: in the Kitnix module, or one of its own?** **In the Kitnix module**, as proposed. A module
of its own would need two tags for each release and gain little: it would still require this module
for `internal/`. *Price:* a host with only the files has one third-party library in its binary, but
30 modules in its graph and 56 lines in `go.sum` *(measured)*, and gets at least our versions of
those it uses itself. This can change later: the import path would stay the same.

**What is in the first version?** **All but `eval`, `mcp` and `doctor`.** The proposal was to leave
out only `doctor --install`; [question 6](#questions-answered) says why all of `doctor`. *Price:* a host has
no script tool until it brings an engine.

**No check function given?** **Only reads that are `Inside`**, as proposed. A host that forgets it
gets a safe tool, not a dangerous one. `Dir` is required, as the working folder of a host can change.
*Price:* `edit`, `run` and `http` refuse to work until the host writes a function. The error says
that the program does not allow it, so that a model does not try again.

**No environment given?** **A short list**, as proposed: `PATH`, `HOME`, `USER`, `SHELL`, `LANG`,
`LC_ALL`, `TZ`, `TERM`, `TMPDIR`, the `KX_` ones that name a program or a model, and on Windows what
programs need to start and to find their folders. `go build` works with `PATH` and `HOME` alone
*(measured)*. *Price:* no `SSH_AUTH_SOCK`, so `git push` over SSH fails; no `JAVA_HOME`; and no
proxy, as its address can hold a password. The host adds what it wants to `DefaultEnv()`. One list
serves kap and the programs, so a proxy added for `http` is also in `run -- env`. A host that minds
makes two Boxes, one with `kap/run` and one with the rest.

**1. Where is access checked?** **Both: declared before, held to it at the opening.** Only the
declaration can ask a person before anything happens. Only the gate sees a link in a folder
(problem 13), and only with it can a test find a missing declaration. *Price:* step 2, the largest.
With the declaration alone it would be smaller, and a mistake in it would be a silent hole.

*Links in a folder:* **left out if they lead out, also when the check allows everything**, because it
was asked about the folder only. *Price:* the model needs a second call to read the link's target.

*The same rule for `kx`, MCP and command line?* **Yes.** All modes give the same text. A person who
allows a search in a project over MCP sees only the folder in the
prompt, as a host does. `grep -r`, ripgrep and `git grep` do not follow links that they find in a
folder either *(measured)*. A link is left out if its target is neither named by the call nor in a
folder that it names; the note gives the link and its target. A link named in the call is followed.
*Price:* the output of `kx` changes for such folders, so it is a minor version. A project that keeps
shared files behind links has to name them. It keeps a search from reading more than it was asked to;
it does not stop a model that names the link.

*`os.Root`:* **not in the first version.** It would close the gap between check and opening. But it
refuses absolute links and absolute paths that stay inside *(measured)*, covers one folder while a
host can allow others, and does nothing for ffmpeg. All openings are in one place after step 2, so
it can be added there without a change in the API. Opening a file takes 5 µs with it instead of 2
*(measured)*.

**2. How are redirects and WebSocket hosts checked?** **`Check` is called again before each redirect
to another host or port**, with only the new address and `Later` set. From `http` to `https` on
the same name it is not. The time limit of the call stands still meanwhile. `ws` follows no
redirect, so its first check is enough. *Price:* a person can be asked up to six times for one call, and `http`
needs a clock of its own. The simpler way, to refuse and let the model call the new address, costs a
turn for every download that redirects to a file server, as those of GitHub do.

**3. How does the state of the process become right?**

- *`NoPipes`:* a field of the gate instead of a global. The command line allows the pipes it was
  started with; MCP, `eval` and kap do not. *Price:* none beyond step 2.
- *`LimitMemory`:* it keeps counting the whole process, because Go cannot tell whose memory it is.
  The limit becomes an option. *Price:* a host that grows by over 3 GB (1.5 GB for a PDF) during one
  call gets a wrong exit 8. Without the limit, one bad query could end the host, and nothing can
  recover from that.
- *`Version`:* if the program is not `kx`, the version of the Kitnix module in its build information.
  A server then sees `kx/v0.10.0` and not the version of the host. *Price:* `dev` in a build with a
  local copy.

**4. What do hints say in a host without `kx`?** **The same text as MCP, for now.** 133 lines of the
code have a hint such as `kx read a.go --lines 1:3`, in MCP, too, and 50 of them name `read`, `tree`
or `search` *(measured)*. `Instructions()` tells the model that such a hint means its tool of that
name, with the flags as parameters. *Price:* a hint can name a tool that the host did not import, and
a model with a `run` tool may try to start `kx`. **A second change follows after step 3**, for MCP as
well: hints as calls, written in the syntax of each mode, as `next:` for pages is.

**5. Where is `symbols`?** **In `kap/symbols`**, on its own. It is 4.5 of the 10.1 MB. *Price:* the
Files aspect of the documentation is two imports. The page says so.

**6. Does a host need `doctor`?** **It needs the answer, not the tool.** `media.Programs(ctx, env)`
returns the external programs with name, path and version, for a settings page or a start message.
A model learns it from exit code 5. *Price:* the hint of that error names `kx doctor --install`,
which such a host may not have; see question 4.

**7. What do we promise before 1.0?** **The Go API can change in a minor version, never in a patch**,
and the release notes name each change. Tool names, arguments, exit codes and the documented `--json`
fields follow the rules that `kx` has: v0.9.0 changed the meaning of a field, and said so. `Text` is
for a model and promises nothing to a program. `kap` has the version number of `kx`, and comes in
**v0.10.0** at the earliest. *Price:* `kx` 1.0.0 also freezes the API of `kap`, unless `kap` becomes a
module of its own before that.

**8. On Windows, does the end of a call also end what the program started?** **Yes, with a job
object.** Else a host that stops `run` leaves programs behind there. *Price:* `kx` changes, too: a
timeout then ends more than today, and does not say that something still runs. `golang.org/x/sys`, now an indirect
dependency, becomes a direct one. It takes no time that one notices *(measured)*. There are two jobs, one
in the other. Some programs ask Windows to start another one outside of their job, and Git Bash does so
for all that it starts. The inner job lets them, else they could not start it at all. The outer one
has it all the same, and a timeout ends that one. The other way was to keep the limit, which
[Run](../commands/run.md) documented at that time, and to repeat it for `kap`.

## Evidence

Taken on 2026-12-30 at 70775af, on Linux (WSL2, amd64), with throwaway programs in a copy of the
repository.

- **Problems:** one small host that calls the commands as `kx mcp` does. For memory, the same query
  under a limit of 0.2 GB: exit 0 in an idle host, exit 8 while the host allocated 200 MB.
- **Not run:** problems 3, 11, 12, 15, 17 and 18, which we read in the code, and anything on Windows or
  macOS, but for the next point.
- **Jobs (question 8):** on 2027-01-01 on Windows 11, in a folder that the virus scanner leaves out. The start
  and end of `cmd /c exit` took 21 ms with no job, with one and with two: the median of six times 60
  starts, in turns. With Git Bash, everything went on after a timeout with one job, and nothing with two.
- **Module:** a host in another folder with its own `go.mod`, a trial `kap/files`, `go mod tidy`,
  `go list -m all`.
- **Sizes:** `go build -trimpath -ldflags '-s -w'`, with and without the grammar tags. The outlines of
  all test files were compared byte for byte.
- **Start:** the median of 200 runs of `help`: files 1.4 ms, with `symbols` 2.1 ms, all of kap 3.3 ms,
  `kx` 4.2 ms. With and without the tags, the difference is within 0.2 ms.
- **`os.Root`:** 20,000 files, four folders deep, opened and closed: 44 ms with `os.Open`, 100 ms with
  `Root.Open`, three times each.
- **Playlist:** a `.m3u8` file that names a file outside, by its absolute path or with `../`. ffmpeg
  itself refused the same in a `ffconcat` file, and a playlist with the name `.mp4`. It followed a link
  that a `ffconcat` file named, and opened what a DASH manifest named, both with the name `.mp4`. For
  `a.idx`, it opened `a.sub`, too, and `a.U` and `a.V` for `a.y`.
- **Playlist, on 2027-01-01:** no connection was made for HLS, DASH, `ffconcat` and SDP with the address of a
  server, as ffmpeg allows only local files in a local file. On Windows, with ffmpeg 6.1, a playlist led to
  `\\localhost\C$`. The formats are from the source of libavformat at c6fb622: each place that opens a file.
- **Links:** a folder with a link to a file outside, searched with kx v0.9.0, GNU grep 3.11, ripgrep and
  `git grep`. Only kx found the text behind the link. kx does not follow a link to a folder.
- **Hints and calls** were counted by regular expression, so the numbers are close, not exact.
