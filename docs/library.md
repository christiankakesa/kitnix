# The tools in your own Go program

`kx mcp` gives the tools to an agent as a program of its own. If you write the agent
yourself, in Go, you can import them instead. Your program then has the same tools, with
the same texts and limits, and decides before each call what it may touch. Nobody has to
install `kx` for it.

```sh
go get github.com/christiankakesa/kitnix@latest   # v0.10.0 or later
```

It needs Go 1.27. Until 1.0 this Go API can change in a minor version, and the release notes
name each change. The reference is in the packages themselves:

```sh
go doc github.com/christiankakesa/kitnix/kap
```

## A program

This one asks a person before each change and each program, and shows what the model has asked for.
Reading inside of the folder needs no question.

```go
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/christiankakesa/kitnix/kap"
	"github.com/christiankakesa/kitnix/kap/files"
	"github.com/christiankakesa/kitnix/kap/run"
)

func main() {
	box, err := kap.New(kap.Options{Dir: ".", Check: ask}, files.All(), run.All())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	// For the model: what it is told at the start, and the tools that it has.
	fmt.Println(box.Instructions())
	for _, t := range box.Tools() {
		fmt.Println(t.Name, len(t.Description), len(t.Schema))
	}

	// What the model asks for comes as a name and JSON. The text goes back to it.
	res := box.Do(context.Background(), "search", []byte(`{"pattern": "TODO", "glob": ["*.go"]}`))
	fmt.Println(res.Exit, res.Text)
}

// Calls can come at the same time. A person answers one question after the other.
var (
	person   sync.Mutex
	keyboard = bufio.NewReader(os.Stdin)
)

func ask(ctx context.Context, c kap.Call) error {
	var questions []string
	for _, a := range c.Access {
		switch {
		case a.Kind == kap.Read && a.Inside:
		case a.Kind == kap.Read, a.Kind == kap.Write, a.Kind == kap.Network:
			questions = append(questions, fmt.Sprintf("%s %q", a.Kind, a.Target))
		case a.Kind == kap.Run:
			questions = append(questions, fmt.Sprintf("run %q %q", a.Target, a.Args))
		default:
			return errors.New("this program does not know what the call wants") // from a later version
		}
	}
	if len(questions) == 0 {
		return nil
	}
	person.Lock()
	defer person.Unlock()
	if ctx.Err() != nil { // the call has ended while others were asked
		return ctx.Err()
	}
	// The arguments have what Access does not: the new text of an edit, or how many times a program runs.
	fmt.Printf("%s %q wants to:\n  %s\nAllow it? [y/N] ", c.Name, c.Args, strings.Join(questions, "\n  "))
	answer, err := keyboard.ReadString('\n')
	if err != nil || strings.TrimSpace(answer) != "y" {
		return errors.New("the user said no")
	}
	return nil
}
```

## The tools

You import only what you need, and pay only for that:

| Package | Tools | Size of a program with it |
|---|---|---|
| `kap/files` | `read` `search` `tree` `edit` `diff` | 5.8 MB |
| `kap/run` | `run` | 6.1 MB with `kap/files` |
| `kap/symbols` | `symbols` | 10.3 MB with `kap/files` |
| `kap/data` | `json` `yaml` `csv` `pdf` `http` `ws` | 10.7 MB with `kap/files` |
| `kap/media` | `img` `psd` `svg` `video` `audio` | 11.2 MB with `kap/files` |
| all of them | | 20.3 MB |

An empty Go program has 1.2 MB, and one with a web server 5.8 MB. This is for Linux on
amd64, built with `-ldflags '-s -w'`. Build tags are not needed.

What each tool does is on the pages for the commands: [Files](commands/files.md),
[Data](commands/data.md), [Media](commands/media.md) and [Run](commands/run.md). These show
the flags of `kx`. The names for the JSON of a call are in `Tool.Schema`.
`eval` and `doctor` are not among the tools.

## The check

`Options.Check` is asked once for each call, before the call opens, starts or connects to
anything. If it returns an error, nothing happens, and the model sees the text of that error. After
that the call is held to what the check was told.

- **Without a check, a model can only read**, and only inside of `Options.Dir`. No program starts then,
  so `video` does not work, nor does `audio` if `ffmpeg` or `ffprobe` is installed.
- **Decide by `c.Access`**, and not by the arguments of the call, which a tool can read in
  another way. The arguments are there to be shown.
- **Use `Inside`** for files, and do not compare paths. Links, `..` and capital letters are easy to get wrong.
- **Do not allow a program because it is `Inside`.** This says only where its file is, and the model can
  have written that file.
- **Take a URL apart with `net/url`** before you decide by its server. `https://good.example.evil.example/` begins
  with `https://good.example`, too.
- **Take passwords out before you show or log a call of `http` or `ws`.** `u.Redacted()` does this for a URL. The
  arguments can have one in the URL or in a header, so do not show those as they are, as the program above
  does for files and programs.
- **Show names and addresses with `%q`**, as above. They can have letters that hide a part of the text, or
  turn it around.
- **Refuse a `Kind` that you do not know.** A later version may have more.
- **Look at `ctx`** if you ask a person: the call can end in the meantime.
- **A redirect to another server asks again**, with `c.Later`. Do not trust that address more than others: the
  model can have put it into the first one.
- **`Tool` means `ffmpeg`, `ffprobe` or `whisper.cpp`**, which `video` and `audio` need. Here kap writes the
  arguments, so to allow these is not the same as to allow any program.

To let one program through without a question, compare its whole path and all of its arguments:

```go
// At the start. Target has the folder without links, and the name of the program as it is.
path, err := exec.LookPath("mytool")
if err != nil {
	return err
}
folder, err := filepath.EvalSymlinks(filepath.Dir(path))
if err != nil {
	return err
}
mytool := filepath.Join(folder, filepath.Base(path))

// In the check, before the other cases:
case a.Kind == kap.Run && !a.Inside && a.Target == mytool && slices.Equal(a.Args, []string{"--version"}):
```

`!a.Inside` belongs to it: the name can be that of a link to a file in the folder, which the model can have
written. This is still up to the model, without a question:

- **Where in the folder the program starts.** If it reads settings, loads libraries or starts other programs from
  there, the model can have written them. Do not let such a program through. On Windows, a batch file is one: `cmd`
  looks for its commands in that folder first.
- **How often and how long it runs**: up to 1,000 times in one call, and with a `timeout` of 0 until your `ctx` ends.

The check is not a sandbox. **A program that you allow can do all that the user can**, and `env`,
`find`, `git` or `go` can start any other program. `go doc` has the whole list of what the check
cannot see: read it before you allow `run` without a question.

## Keys and other secrets

A program that the model starts gets `Options.Env`, and not the environment of your program. If you
leave it out, it is a short list without secrets, such as `PATH` and `HOME`. To add something:

```go
kap.Options{Env: append(kap.DefaultEnv(), "JAVA_HOME="+jdk)}
```

This keeps a key from being handed on, and no more. The program runs as the same user, so it can look
for the key in the memory or the files of that user. **Keep a key that no program may see out of the
environment**, and out of files that the user can read.

## Results

- **`Do`** is for the model: `Text` is what `kx mcp` would say, `Exit` is the
  [exit code](output.md#exit-codes), and `Next` is the call for the next page, if there is one.
- **`DataAs`** is for your own code. It gives all of the result, and not only the first page, in the form that
  `--json` has. Some tools leave parts out all the same, such as `tree` and `run`, and their data says so:

```go
found, err := kap.DataAs[struct{ Total int }](ctx, box, "search", []byte(`{"pattern": "TODO"}`))
```

A `Box` can be used by many calls at the same time. The end of `ctx` ends a call with what it has started.
But it waits for a check that has not answered yet.

## The external programs

`media.Programs(ctx, env)` says which of `ffmpeg`, `ffprobe` and `whisper.cpp` are there, with path and
version: for a page of settings, for example. It starts each of them to ask for the version, without a
check. `env` is what you give as `Options.Env`, also if that is nil. Without these programs `img`, `psd`,
`svg` and much of `audio` work all the same.

## More

- The design, its reasons and its limits: [ADR 0003](adrs/0003-kap-package.md)
- What each tool can do to a machine: [SECURITY.md](../SECURITY.md)
