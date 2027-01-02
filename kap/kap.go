// SPDX-License-Identifier: Apache-2.0

// Package kap gives the tools of kx, the Kitnix Aspect Primitives, to a Go program that
// works with a language model: the same tools, texts and limits as kx mcp has, without a second
// program to start.
//
//	box, err := kap.New(kap.Options{Dir: workspace, Check: ask}, files.All(), symbols.All())
//	res := box.Do(ctx, "search", []byte(`{"pattern": "TODO"}`))
//
// The tools are in packages of their own, such as kap/files: a program pays only for those
// that it imports.
//
// # The check
//
// Before a call touches anything, Options.Check is told what it will touch, and can refuse
// it. The call is then held to that list. This is a check of what a model asks for, and
// not a sandbox:
//
//   - A program that runs at the same time can put something else in the place of a file, between
//     the check and the opening.
//   - A hard link to a file outside looks like any other file.
//   - Ignore files such as .gitignore are read without a question, also those above the folder of
//     a call, and those that are links to another place. They decide which names are shown, and
//     nothing of them is shown.
//   - If a file is missing, the answer can have the names of others in its folder that are like
//     it: if the folder is in Options.Dir, or was allowed with all that is in it.
//   - A search of a folder names some of the files and folders there that begin with a dot, such as
//     .env, and that it has left out. Nothing of them is read.
//   - If a program "a b" is allowed and missing, the answer can show that there is a program a.
//
// A program that the tool run starts can do all that the user can. The Check sees its file, its
// arguments and, if it does not start in Options.Dir, the folder that it starts in, which is an
// access to read. It sees no more:
//
//   - go test ./... is what it sees, and not what the tests open. With "shell" in the call, the
//     program is a shell, and the last of its arguments is the script.
//   - Many programs start others: env, find, git and go do so if their arguments say it. To allow
//     one of these by its name is to allow any program.
//   - The model chooses in which folder a program starts. If it reads settings, loads libraries or
//     starts other programs from there, the model can have written them. On Windows, cmd looks for the
//     commands of a batch file in that folder first.
//   - With "times" in the call, the program is started up to 1,000 times, one after the other. The
//     Check is asked once.
//   - Options.Env is what a program is given, and not all that it can find out, as it runs as the same
//     user. On Linux it can read the environment that the host was started with, and on Windows the
//     one that it has now. A key that no program may see must not be there, nor in a file that the
//     user can read.
//   - When ctx or the time limit ends the call, the program ends with what it has started, but for what
//     has left its group on purpose, as with setsid. When the program ends by itself, what it has
//     left running goes on.
//   - A program in Options.Dir is Inside. It can have been written by the call before, or by the
//     model that asks.
//   - On Windows, cmd runs batch files, and takes their arguments for a part of a command line: after
//     tool.bat "x&ver" it runs ver, too. A host that allows a .bat or .cmd file has to refuse
//     arguments with any of & | < > ^ % and quotes.
//   - On Windows, a program on another computer, such as \\server\share\tool.exe, is never started, as
//     Windows would log in there to look for it. But a folder on another computer can be in the
//     PATH, and Options.Dir can be there.
//
// The tools video and audio start ffmpeg, ffprobe and whisper.cpp. The Check sees each of these that is
// there and may be needed, with Access.Tool:
//
//   - kap gives them only files that the Check was told of, and a temporary folder of its own. Some files make
//     ffmpeg open others, such as playlists, whatever their name is. These are refused: the model can name
//     the files in them. This goes by the source of ffmpeg and by tests, and ffmpeg itself keeps to it.
//   - They read files that the model has chosen, with all the mistakes that they may have. Keep them up to date.
//   - A whisper.cpp that is built for Core ML, OpenVINO or Vitis AI also opens files beside the model, whose
//     names begin with the same word. For OpenVINO, it can make a folder there.
//   - They start in their own folder, and not in Options.Dir, where the model can put a library for them
//     to load. If a link leads to one, the file behind it is started, so a script does not see the name
//     of the link. A batch file in the place of one of them is not started.
//   - What is said above of Options.Env, and of the end of a call, is true of them, too.
//
// For a server, the Check sees the URL of the request, and no more:
//
//   - The name is not looked up before the Check has agreed, and its address is not told. It can be that
//     of this computer or of one beside it.
//   - To decide by the server, take the URL apart with net/url, and compare Scheme, Hostname() and
//     Port(). The text of https://good.example.evil.example/ begins with https://good.example, too, and
//     so does that of https://good.example@evil.example/. Hostname() can also be an address, and one of
//     the local network can have a zone after it, as fe80::1%eth0, in which there is no dot.
//   - If the server sends the call on to another one, the Check is asked again, with Call.Later. If the
//     first server is on the internet, no other one can be at an address in the network of the user.
//   - The headers that the call sets go to that other server, too. Cookies and Authorization do so only
//     if it has the same name, whatever the port and also without TLS, or a name below it. Host does
//     not, nor does the address that the call comes from.
//   - A proxy in Options.Env gets the requests and looks up the names. It is not told, and that other
//     server can then be in the network of the user if its URL has a name, and not an address.
//
// # The program that imports kap
//
// kap does not change the state of the process: its working folder, environment, signals or
// logger. No panic leaves a call. On Windows, some processors do not let Go recover from the use
// of a nil pointer: such a bug in a tool then ends the process.
//
// Some things are those of the process, whatever Options.Env says: the certificates that servers are
// checked with, also by SSL_CERT_FILE and SSL_CERT_DIR, how names are looked up, and the time zone,
// which a query can show with strflocaltime.
//
// The API can change in a minor version until 1.0, and not in a patch.
package kap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/christiankakesa/kitnix/internal/aspect"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Aspect is a group of tools, from a package such as kap/files.
type Aspect struct{ commands []*core.Command }

func init() {
	aspect.New = func(commands ...*core.Command) any { return Aspect{commands} }
}

// Options are the settings of a Box.
type Options struct {
	// Dir is the folder of the calls: relative paths start there. It is required, and has to
	// exist. New looks once where it leads, so later changes of the working folder of the
	// process, or of a link in Dir, do not matter. If a link takes the place of the folder itself,
	// or of one above it, or if nobody can look at it any more, all calls are refused.
	Dir string

	// Check is asked once for each call, before it touches anything. An error refuses the
	// call: the model sees its text, with exit code 4, and does not learn whether a file exists. A
	// call with wrong arguments fails before that. Calls that run at the same time ask at the
	// same time. The call waits for the answer, also when its ctx ends: a Check that asks a
	// person has to look at ctx itself. A call is asked about again if a server sends it on to
	// another one, which can be up to five times: see Call.Later.
	//
	// Without Check, a call can only read, and only inside of Dir.
	Check func(ctx context.Context, c Call) error

	// Limit is how many lines or items a call shows that does not say it itself.
	// 0 is for 200, as in kx. Text has no more than about 32 KiB, whatever the limit is.
	Limit int

	// Env is the environment of the calls, in the form of os.Environ: what programs get, and
	// where kap looks for them, in PATH, for the temporary folder, and for a proxy, in HTTPS_PROXY,
	// HTTP_PROXY and NO_PROXY. If its address cannot be read, the calls that need it fail, and do not
	// go past it. nil is for DefaultEnv(), which has no proxy, and
	// an empty list that is not nil has nothing in it. Programs see all of it, and can show it to the
	// model; what they can find out besides is in the documentation of the package. A path in it has to
	// be absolute, or kap does not take it: also each one in PATH. The change of a variable in the
	// process after New has no effect.
	Env []string

	// LogDir is the folder for the whole output of a program, and for all messages of ws, if that is
	// more than the model sees. A later call of the same Box can read it: that file is Inside. Logs of more than a week
	// are removed when another one is made. The folder has to exist. If LogDir is empty, they are in
	// a folder kx-runs, among the temporary files of Env, or of the process if Env names no folder for
	// them. The model sees the path. On Windows, a log in a folder on another computer is not Inside,
	// unless Dir is there, too.
	LogDir string

	// MaxMemory is how many bytes a query or a PDF may take. 0 is for as many as in kx: 3 GB for a query, or
	// what KX_MAX_MEMORY in Env says, and 1.5 GB for a PDF. Go cannot tell whose
	// memory it is, so what the program itself takes in the meantime counts, too: one that
	// takes much needs a higher limit, or its calls end with exit code 8. Pictures have limits of their
	// own, which are not changed by this: 100 megapixels, for which a call can take more than 400 MB.
	MaxMemory int64
}

// Box is a set of tools with its settings. All its methods can be called at the same time.
type Box struct {
	dir      string
	settings gate.Settings
	memory   uint64
	check    func(context.Context, Call) error
	limit    int
	tools    []Tool
	commands map[string]*core.Command
}

// New makes a Box with the tools of the aspects.
func New(o Options, aspects ...Aspect) (*Box, error) {
	b := &Box{check: o.Check, limit: o.Limit, memory: uint64(max(0, o.MaxMemory)), commands: map[string]*core.Command{}}
	if b.check == nil {
		b.check = inside
	}
	switch {
	case o.Dir == "":
		return nil, errors.New("kap: Options.Dir is empty")
	case o.Limit < 0:
		return nil, errors.New("kap: Options.Limit is negative")
	case o.MaxMemory < 0:
		return nil, errors.New("kap: Options.MaxMemory is negative")
	case o.Limit == 0:
		b.limit = core.DefaultLimit
	}
	var err error
	if b.dir, err = folder("Dir", o.Dir); err != nil {
		return nil, err
	}
	if o.Env == nil {
		o.Env = DefaultEnv()
	}
	for i, kv := range o.Env {
		if strings.Contains(kv, "\x00") { // no program would start, and the value can be a secret
			return nil, fmt.Errorf("kap: Options.Env: number %d has a zero byte in it", i)
		}
		if !strings.Contains(kv, "=") { // on Windows, no program would start
			return nil, fmt.Errorf("kap: Options.Env: number %d has no =", i)
		}
	}
	b.settings.Environ = append(gate.Environ{}, o.Env...) // not nil, which is the environment of the process
	b.settings.Logs = new(gate.Logs)
	if o.LogDir != "" {
		if b.settings.Logs.Dir, err = folder("LogDir", o.LogDir); err != nil {
			return nil, err
		}
	}
	for _, a := range aspects {
		for _, c := range a.commands {
			if b.commands[c.Name] != nil {
				return nil, fmt.Errorf("kap: two aspects have the tool %s", c.Name)
			}
			t, err := describe(c, b.limit)
			if err != nil {
				return nil, err
			}
			b.commands[c.Name], b.tools = c, append(b.tools, t)
		}
	}
	if len(b.tools) == 0 {
		return nil, errors.New("kap: no tools: New needs an aspect, such as files.All()")
	}
	return b, nil
}

// folder is where the folder of an option is, without links.
func folder(option, dir string) (string, error) {
	at, err := gate.Folder(dir)
	if err != nil {
		return "", fmt.Errorf("kap: Options.%s: %w", option, err)
	}
	if st, err := os.Stat(at); err != nil {
		return "", fmt.Errorf("kap: Options.%s: %w", option, err)
	} else if !st.IsDir() {
		return "", fmt.Errorf("kap: Options.%s: %s is not a folder", option, at)
	}
	return at, nil
}

// Result is what a call gives a model.
type Result struct {
	// Text is for the model, also if the call failed. It is what kx mcp sends, and can change
	// with each version: a program takes Data.
	Text string
	// Exit is the exit code of kx: 0, or 1 if nothing was found or what diff compares is not the
	// same, and more if the call failed.
	Exit int
	// Cut says that lines or items are left out of Text. For a long line that is shown in part
	// it is false: Text says that by itself.
	Cut bool
	// Next is the call for the next page, or nil. It can be nil when Cut is true, as for a folder
	// of tree with too many entries: then Text says how to see more.
	Next *Next
}

// Next is a call that continues another one.
type Next struct {
	Name string
	Args json.RawMessage
}

// Do calls a tool for a model. args is a JSON object, or empty. There is no error beside
// the Result: what went wrong is in Text, for the model to see. If ctx ends, the call stops
// what it started and returns; the encoding of a large image, for example, comes to its end first.
// What a program leaves running when it ends by itself stays. Text says so if that still holds the
// output of the program. A ctx that is nil never ends.
func (b *Box) Do(ctx context.Context, name string, args []byte) Result {
	o, _ := b.run(ctx, name, args, false)
	r := Result{Text: o.Stdout + o.Stderr, Exit: o.Code, Cut: o.Cut}
	if o.Next != nil {
		r.Next = &Next{Name: o.Next.Name, Args: o.Next.Args}
	}
	return r
}

// Error is what went wrong in a call for Data.
type Error struct {
	Exit    int    // the exit code of kx, or 0 if only a part of the data is missing
	Message string // what went wrong
	Next    string // what to do next, in words for a model; can be empty
	err     error
}

func (e *Error) Error() string { return e.Message }

// Unwrap is the error of the Check that refused the call, or that of the context that ended it.
func (e *Error) Unwrap() error { return e.err }

// Data calls a tool for the program itself, and returns the data that kx has with --json:
// all of it, unless args has a limit or an offset. An *Error says that the call failed or that
// the data is not complete, and data can come with it. That nothing was found is no error.
//
// Some tools leave things out all the same, and the data says it: tree has a depth and a number
// of entries for each folder, search leaves out files that are too large, and run has the start and
// the end of the output, with the name of a file that has all of it. Paths of a call for
// search or symbols that are missing or cannot be read are in the data, too, under skipped: there
// is no error as long as one of the others can be read.
func (b *Box) Data(ctx context.Context, name string, args []byte) ([]byte, error) {
	o, cause := b.run(ctx, name, args, true)
	var r struct {
		Exit    int             `json:"exit"`
		Data    json.RawMessage `json:"data"`
		Partial string          `json:"partial"`
		Notes   []string        `json:"notes"`
		Error   *struct {
			Message string `json:"message"`
			Next    string `json:"next"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(o.Stdout), &r); err != nil {
		return nil, &Error{Exit: core.ExitUsage, Message: name + " has no data for these arguments", err: err}
	}
	switch e := (&Error{Exit: o.Code, err: cause}); {
	case r.Error != nil:
		e.Message, e.Next = r.Error.Message, r.Error.Next
		return nil, e
	case r.Partial != "":
		e.Message = "the data is not complete: " + r.Partial
		return r.Data, e
	case o.Code > core.ExitNoMatch:
		e.Message = fmt.Sprintf("%s ended with exit code %d", name, o.Code)
		if len(r.Notes) > 0 {
			e.Message += ": " + strings.Join(r.Notes, "; ")
		}
		return r.Data, e
	}
	return r.Data, nil
}

// DataAs is Data, decoded into a T as json.Unmarshal does.
func DataAs[T any](ctx context.Context, b *Box, name string, args []byte) (T, error) {
	var v T
	data, err := b.Data(ctx, name, args)
	if len(data) > 0 {
		if bad := json.Unmarshal(data, &v); bad != nil {
			return v, errors.Join(err, fmt.Errorf("kap: the data of %s: %w", name, bad))
		}
	}
	return v, err
}

// run runs one call. cause is the error of the host behind the outcome, if there is one.
//
//nolint:contextcheck // a nil one has nothing to inherit from
func (b *Box) run(ctx context.Context, name string, args []byte, whole bool) (o core.Outcome, cause error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c := b.commands[name]
	if c == nil {
		err := core.UsageErr("use one of these: "+strings.Join(b.names(), ", "), "there is no tool named %q", name)
		if whole {
			return core.Outcome{Stdout: core.RenderError(true, err), Code: err.Code}, nil
		}
		return core.Outcome{Stderr: core.RenderError(false, err), Code: err.Code}, nil
	}
	o = core.RunJSON(ctx, c, args, b.limit, core.Env{Dir: b.dir, Mode: core.ModeMCP, Whole: whole, Settings: b.settings, MaxMemory: b.memory,
		Check: func(ctx context.Context, g *gate.Gate) error {
			cause = b.ask(ctx, name, args, g)
			return cause
		},
		Later: func(ctx context.Context, list []gate.Access) error {
			cause = b.tell(ctx, Call{Name: name, Args: slices.Clone(args), Later: true}, list)
			return cause
		}})
	if o.Code == core.ExitTimeout || o.Code == core.ExitFailed {
		cause = ctx.Err()
	}
	return o, cause
}
