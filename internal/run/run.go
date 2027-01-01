// SPDX-License-Identifier: Apache-2.0

// Package run implements `kx run`: run a program with a timeout and show a
// bounded head and tail of its combined output.
package run

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Command returns the `kx run` command.
func Command() *core.Command {
	return &core.Command{
		Name:    "run",
		Summary: "run a program with a timeout; output cut to head + tail",
		Args:    []core.Arg{{Name: "cmd", Usage: "program and its arguments", Required: true, Variadic: true}},
		Flags: []core.Flag{
			{Name: "timeout", Short: "t", Kind: core.Duration, Default: "2m", Usage: "kill after; 0 = never"},
			{Name: "head", Kind: core.Int, Usage: "first lines (default limit/4)"},
			{Name: "tail", Kind: core.Int, Usage: "last lines"},
			{Name: "shell", Kind: core.Bool, Usage: "run through sh -c (cmd /C on Windows) for pipes"},
			{Name: "cwd", Kind: core.String, Usage: "working directory"},
			{Name: "width", Kind: core.Int, Default: "300", Usage: "characters per line"},
			{Name: "ok-codes", Kind: core.String, Usage: "also success: exit codes 1-7 or 1,3"},
			{Name: "times", Kind: core.Int, Default: "1", Usage: "run N times; report timings"},
			{Name: "save", Kind: core.String, Usage: "save the full output here"},
		},
		Examples: []string{"kx run --timeout 5m -- go test ./...", "kx run --shell -- 'make 2>&1 | grep -v warn'"},
		Raw:      true,
		NoPaging: true,
		Access:   access,
		Run:      runCmd,
	}
}

// Options for Run.
type Options struct {
	Gate    *gate.Gate
	Args    []string
	Shell   bool
	Dir     string
	Timeout time.Duration
	Head    int
	Tail    int
	Save    string // keep the full output here; "" = temp file, kept only if output was cut
	Width   int    // lines longer than this will be cut, see core.Clipped
	crashAt int    // for a test, see collector
}

// Outcome of a run.
type Outcome struct {
	Exit     int           `json:"exit"` // child's exit code; -1 if killed
	Duration time.Duration `json:"-"`
	Millis   int64         `json:"duration_ms"`
	TimedOut bool          `json:"timed_out"`
	Lines    int           `json:"lines"`
	Head     []string      `json:"head"`
	Tail     []string      `json:"tail"`
	Omitted  int           `json:"omitted"`
	Log      string        `json:"log,omitempty"` // full output file, when kept
	// LogError says why Log does not hold the full output.
	LogError string `json:"log_error,omitempty"`
	// Background: something the program started still ran when it ended, and
	// held the output open; what it prints later is not captured.
	Background bool `json:"background,omitempty"`

	cut     cutLines
	wslBash bool // the program was the bash.exe that starts WSL
	// callEnded: it was killed since the context of the call was over, and not only the time for the program.
	callEnded bool
	stopped   bool // callEnded, and the program did not go on to its own end
}

// cutLines describes the shown lines that are too long to be shown whole.
type cutLines struct {
	n, first, last int // how many, and the line numbers of the first and last one
	longest        int // in characters
}

func (c *cutLines) add(lines []string, from, width int) {
	for i, l := range lines {
		if !core.Clipped(l, width) {
			continue
		}
		if c.n++; c.n == 1 {
			c.first = from + i
		}
		c.last, c.longest = from+i, max(c.longest, utf8.RuneCountInString(l))
	}
}

// program is what is started, and what it is given.
func (o Options) program() (name string, args []string) {
	switch script := strings.Join(o.Args, " "); {
	case !o.Shell:
		return o.Args[0], o.Args[1:]
	case runtime.GOOS == "windows":
		return "cmd", []string{"/C", script}
	default:
		return "sh", []string{"-c", script}
	}
}

// Run runs the program and collects its combined stdout and stderr.
func Run(ctx context.Context, o Options) (*Outcome, error) {
	name, args := o.program()
	found, err := o.Gate.FindProgram(o.Dir, name)
	if errors.Is(err, fsx.ErrOtherComputer) {
		return nil, core.Errf(core.ExitNotFound, "start one that is on this computer", "%s is on another computer, and is not started from there", name)
	}
	if err != nil && quotedCommand(o.Gate, o.Dir, name) {
		return nil, core.Errf(core.ExitNotFound,
			"do not quote the command as one word; pass each word separately, one command per call: kx run -- "+name,
			"no program is named %q", name)
	} else if err != nil && !strings.ContainsAny(name, `/\`) {
		return nil, core.Errf(core.ExitNotFound, notFoundHint(runtime.GOOS, name),
			"command not found: %s", name)
	}
	call := ctx
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Timeout)
		defer cancel()
	}
	cmd, err := o.Gate.Command(ctx, o.Dir, name, args...)
	if err != nil {
		what := name
		var pe *fs.PathError
		if errors.As(err, &pe) && pe.Path != name {
			what = "--cwd " + pe.Path
		}
		e := core.PathErr(what, err)
		e.Next = "something took its place after the check; send the call again"
		return nil, e
	}
	killed, callEnded, kill := false, false, cmd.Cancel // the first two are written before Wait returns
	var killErr error                                   // so is this; a program of another user cannot be killed
	cmd.Cancel = func() error {
		killed, callEnded = true, call.Err() != nil
		killErr = kill()
		return killErr
	}

	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, core.AsError(err)
	}
	cmd.Stdout, cmd.Stderr = pw, pw

	logPath := o.Save
	var logFile *os.File
	made := true // by this run: removed if the program does not start
	var folders []string
	if logPath == "" {
		if logFile, err = o.Gate.TempLog("run"); err == nil {
			logPath = logFile.Name()
		}
	} else {
		_, statErr := o.Gate.Lstat(logPath)
		made = errors.Is(statErr, fs.ErrNotExist)
		if statErr != nil { // else the folder is there, and a link leads to another one
			folders, err = o.Gate.MakeFolders(filepath.Dir(logPath))
		}
		if err == nil {
			logFile, err = o.Gate.Overwrite(logPath)
		}
	}
	if err != nil {
		pr.Close()
		pw.Close()
		o.Gate.RemoveFolders(folders)
		e := core.PathErr(logPath, err)
		if logPath == "" { // no path of the call
			e.Msg, e.Next = "cannot make a log for the output: "+err.Error(), ""
		} else if errors.Is(err, fsx.ErrSpecial) {
			e.Next = "save to a file"
		}
		return nil, e
	}

	start := time.Now()
	if err := cmd.Start(); err != nil {
		pr.Close()
		pw.Close()
		logFile.Close()
		if made {
			_ = o.Gate.Remove(logPath)
			o.Gate.RemoveFolders(folders)
		}
		over := ctx.Err() != nil && errors.Is(err, ctx.Err()) // it was not started at all
		switch {
		case errors.Is(err, fsx.ErrTooFar):
			return nil, core.PathErr(name, err)
		case over && call.Err() != nil:
			return nil, call.Err()
		case over:
			return nil, core.Errf(core.ExitTimeout, "raise --timeout", "the time was over before %s started", name)
		}
		var pe *fs.PathError
		if errors.As(err, &pe) && pe.Path == cmd.Path { // which has no links if the call is held
			if pe.Path = found; strings.ContainsAny(name, `/\`) {
				pe.Path = name
			}
		}
		return nil, core.Errf(core.ExitNotFound, "check the program path and permissions", "cannot start %s: %v", name, err)
	}
	pw.Close() // the child holds its own copy
	var logErr error
	if st, err := logFile.Stat(); err == nil && st.Mode().IsRegular() {
		logErr = logFile.Truncate(0) // now that the program runs, its output replaces an older one
	}

	col := &collector{head: o.Head, tail: o.Tail, log: bufio.NewWriter(logFile), crashAt: o.crashAt}
	done := make(chan struct{})
	var crash error // to be read when done is closed
	go func() {
		crash = col.consumeAll(pr) // no guard: consumeAll has it
		close(done)
	}()
	waitErr := cmd.Wait()
	took := time.Since(start)
	background := false
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		// A grandchild still holds the pipe open; stop reading.
		background = true
		pr.Close()
		<-done
	}
	pr.Close()
	if crash != nil {
		_ = col.log.Flush() // what came before the crash
		logFile.Close()
		e := core.AsError(crash)
		e.Msg += "; the program itself ran"
		e.Next = "check what the program did before you run it again; the start of its output: " + logPath + "; " + e.Next
		return nil, e
	}
	// The writer keeps its first error, so Flush also reports earlier ones.
	logErr = errors.Join(logErr, col.log.Flush(), logFile.Close())

	out := &Outcome{Duration: took, Background: background, Lines: col.n, Head: nonNil(col.headLines), Tail: nonNil(col.tailLines())}
	out.wslBash = runtime.GOOS == "windows" && isWSLBash(found)
	out.Millis = out.Duration.Milliseconds()
	out.Omitted = out.Lines - len(out.Head) - len(out.Tail)
	if o.Width > 0 {
		out.cut.add(out.Head, 1, o.Width)
		out.cut.add(out.Tail, out.Lines-len(out.Tail)+1, o.Width)
	}
	if out.Omitted > 0 || out.cut.n > 0 || o.Save != "" {
		out.Log = logPath
		if logErr != nil {
			out.LogError = core.AsError(core.PathErr(logPath, logErr)).Msg
		}
	} else {
		_ = o.Gate.Remove(logPath)
	}
	// The deadline can pass after the program ended, while the output was
	// awaited: only a program that was killed timed out.
	out.TimedOut = killed && waitErr != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)
	out.callEnded = callEnded && waitErr != nil
	out.stopped = out.callEnded && killErr == nil
	var exitErr *exec.ExitError
	switch {
	case waitErr == nil:
		out.Exit = 0
	case errors.As(waitErr, &exitErr):
		out.Exit = exitErr.ExitCode()
	default:
		out.Exit = -1
	}
	return out, nil
}

// collector keeps the first head lines, a ring of the last tail lines, and
// writes every cleaned line to the log.
type collector struct {
	head, tail int
	headLines  []string
	ring       []string
	pos        int
	n          int
	kept       int // bytes in headLines and ring
	log        *bufio.Writer
	maxLine    int // a longer line goes to the log in parts; 0 = maxLineBytes
	crashAt    int // the line at which it panics, for a test; 0 = none
}

const (
	maxLineBytes = 16 << 20 // the most of one line held at once
	maxKeptBytes = 64 << 20 // the most memory for the lines to show
	longPrefix   = 64 << 10 // what is kept of a line over one of these limits
)

// consumeAll is consume, whose panic it returns as an error. Even then it reads r
// to its end: the program that writes there would wait forever.
func (c *collector) consumeAll(r io.Reader) error {
	crash := core.Guard("kx run", func() { c.consume(r) })
	if crash != nil {
		_, _ = io.Copy(io.Discard, r)
	}
	return crash
}

// consume reads r to its end, UTF-16 as well as UTF-8. The log gets every line
// whole, whatever its length.
func (c *collector) consume(r io.Reader) {
	limit := c.maxLine
	if limit == 0 {
		limit = maxLineBytes
	}
	br := bufio.NewReaderSize(newUTF16Reader(r), 64*1024)
	var (
		buf    []byte // the start of a line longer than the reader's buffer
		prefix string // the start of a line that is partly in the log
		parts  bool
	)
	for {
		line, err := br.ReadSlice('\n')
		if len(buf) > 0 || errors.Is(err, bufio.ErrBufferFull) {
			buf = append(buf, line...)
			line = buf
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			if len(buf) >= limit {
				n := partEnd(buf)
				text := clean(buf[:n])
				c.log.WriteString(text)
				if !parts {
					// A copy: a slice would keep the whole part in memory.
					parts, prefix = true, strings.Clone(text[:min(len(text), longPrefix)])
				}
				buf = append(buf[:0], buf[n:]...)
			}
			continue
		}
		switch {
		case parts:
			c.log.WriteString(clean(bytes.TrimRight(line, "\r\n")))
			c.log.WriteByte('\n')
			c.keep(prefix)
		case len(line) > 0:
			text := clean(bytes.TrimRight(line, "\r\n"))
			c.log.WriteString(text)
			c.log.WriteByte('\n')
			c.keep(text)
		}
		if err != nil {
			return
		}
		buf, prefix, parts = buf[:0], "", false
	}
}

// partEnd is where to cut an unfinished line: before a \r or an escape
// sequence at its end, which only make sense with what follows.
func partEnd(b []byte) int {
	tail := max(0, len(b)-256)
	if i := bytes.LastIndexByte(b[tail:], 0x1b); tail+i > 0 && i >= 0 {
		return tail + i
	}
	if len(b) > 1 && b[len(b)-1] == '\r' {
		return len(b) - 1
	}
	return len(b)
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[@-Z\\-_]`)

// clean drops colours and, as progress bars redraw with \r, all but the final
// state of the line.
func clean(raw []byte) string {
	if i := bytes.LastIndexByte(raw, '\r'); i >= 0 {
		raw = raw[i+1:]
	}
	return ansi.ReplaceAllString(string(raw), "")
}

// keep counts a line and holds it if it may be shown.
func (c *collector) keep(line string) {
	if c.n++; c.n == c.crashAt {
		panic("a test wants this")
	}
	inHead := len(c.headLines) < c.head
	if !inHead && c.tail == 0 {
		return
	}
	full := len(c.ring) == c.tail
	if !inHead && full {
		c.kept -= len(c.ring[c.pos])
	}
	if len(line) > longPrefix && c.kept+len(line) > maxKeptBytes {
		line = strings.Clone(line[:longPrefix])
	}
	c.kept += len(line)
	switch {
	case inHead:
		c.headLines = append(c.headLines, line)
	case !full:
		c.ring = append(c.ring, line)
	default:
		c.ring[c.pos] = line
		c.pos = (c.pos + 1) % c.tail
	}
}

func (c *collector) tailLines() []string {
	if len(c.ring) < c.tail {
		return c.ring
	}
	return append(append([]string{}, c.ring[c.pos:]...), c.ring[:c.pos]...)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// FormatDuration prints 850ms, 1.2s or 2m3s.
func FormatDuration(d time.Duration) string {
	switch {
	case d < time.Second:
		return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
	case d < time.Minute:
		return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + "s"
	default:
		return d.Round(time.Second).String()
	}
}

// access names the program with the path that is found for it, the folder it is started
// in if the call gives one, and the file for the output. The temporary log is kx's own.
func access(in *core.Input) []gate.Access {
	o, _, _, err := options(in)
	if err != nil {
		return nil // the call ends with that
	}
	var folder []gate.Access
	if in.IsSet("cwd") {
		folder = in.Access(gate.Read, false, in.String("cwd"))
	}
	if brokenList(o.Args) {
		return folder // it is looked at first, and then the call ends
	}
	name, args := o.program()
	list := append([]gate.Access{{Kind: gate.Run, Given: name, Dir: o.Dir, Args: args}}, folder...)
	if o.Save != "" {
		list = append(list, in.Access(gate.Write, false, in.String("save"))...)
	}
	return list
}

// options reads the flags. It opens nothing.
func options(in *core.Input) (o Options, okCode func(int) bool, times int, err error) {
	o = Options{Gate: in.Gate, Args: in.Args, Shell: in.Bool("shell"), Timeout: in.Duration("timeout"), Save: in.String("save"), Width: in.Int("width")}
	if o.Width < 1 {
		return o, nil, 0, core.UsageErr("use --width 1 or more", "--width must be positive")
	}
	if okCode, err = parseCodes(in.String("ok-codes")); err != nil {
		return o, nil, 0, err
	}
	if o.Timeout < 0 {
		return o, nil, 0, core.UsageErr("use --timeout 0 for no timeout", "--timeout must not be negative")
	}
	// The status line and the "omitted" line count against --limit too.
	times = in.Int("times")
	if times < 1 || times > maxTimes {
		return o, nil, 0, core.UsageErr(fmt.Sprintf("use --times 1 to %d", maxTimes), "bad --times %d", times)
	}
	if times > 1 && o.Save != "" {
		return o, nil, 0, core.UsageErr("drop one of them", "--save keeps the output of one run; it does not go with --times")
	}
	body := max(in.Limit-2, 2)
	if times > 1 {
		body = max(body-1, 2)
	}
	o.Head, o.Tail = body/4, body-body/4
	if in.IsSet("head") {
		o.Head = in.Int("head")
	}
	if in.IsSet("tail") {
		o.Tail = in.Int("tail")
	}
	if o.Head < 0 || o.Tail < 0 {
		return o, nil, 0, core.UsageErr("use --head and --tail of 0 or more", "--head and --tail must not be negative")
	}
	o.Dir = in.Dir
	if in.IsSet("cwd") {
		o.Dir = in.Path(in.String("cwd"))
	}
	if o.Shell && isShellCommand(o.Args) {
		o.Shell = false
	}
	if o.Save != "" {
		o.Save = in.Path(o.Save)
	}
	return o, okCode, times, nil
}

func runCmd(ctx context.Context, in *core.Input) (*core.Result, error) {
	o, okCode, times, err := options(in)
	if err != nil {
		return nil, err
	}
	if in.IsSet("cwd") {
		cwd := in.String("cwd")
		// Starting the program would fail with an error that blames the program.
		if st, err := o.Gate.Stat(o.Dir); err != nil {
			e := core.PathErr(cwd, err)
			e.Msg = "--cwd " + e.Msg
			return nil, e
		} else if !st.IsDir() {
			return nil, core.UsageErr("give the folder to run in", "--cwd %s is a file, not a directory", cwd)
		}
	}
	if brokenList(o.Args) {
		return nil, core.UsageErr(`send cmd as a JSON list, every item in double quotes and \ as \\: ["go","test","./..."]; or with shell, as one string: "go test ./... | tail"`,
			"cmd is a list written as text, and not valid JSON: %s", core.ClipLine(o.Args[0], 100))
	}
	if times > 1 {
		return repeat(ctx, in, o, okCode, times)
	}
	out, err := Run(ctx, o)
	if err != nil {
		return nil, err
	}
	return show(in, o, okCode, out), nil
}

// show formats the outcome of one run.
func show(in *core.Input, o Options, okCode func(int) bool, out *Outcome) *core.Result {
	res := &core.Result{Data: out, Width: o.Width, Truncated: out.Omitted > 0 || out.TimedOut}
	status := fmt.Sprintf("exit %d in %s", out.Exit, FormatDuration(out.Duration))
	switch {
	case out.TimedOut && out.callEnded:
		status = fmt.Sprintf("killed after %s: the time for this call was over", FormatDuration(out.Duration))
		res.Exit = core.ExitTimeout
	case out.TimedOut:
		status = fmt.Sprintf("timeout after %s (killed)", FormatDuration(o.Timeout))
		res.Exit = core.ExitTimeout
	case out.stopped: // by Ctrl-C, or by the host. The exit code is not one of the program's own
		status = fmt.Sprintf("killed after %s: stopped before the end", FormatDuration(out.Duration))
		res.Exit = core.ExitFailed
	case !okCode(out.Exit):
		res.Exit = core.ExitFailed
	}
	if o.Shell && runtime.GOOS == "windows" {
		status += " (cmd.exe)" // the errors of a command written for sh do not say so
	}
	if out.Lines == 0 {
		status += ", no output"
	} else {
		status += ", " + strconv.Itoa(out.Lines) + " line"
		if out.Lines != 1 {
			status += "s"
		}
	}
	res.Lines = append(res.Lines, status)
	res.Lines = append(res.Lines, out.Head...)
	if out.Omitted > 0 {
		from := len(out.Head) + 1
		line := fmt.Sprintf("… %d lines omitted", out.Omitted)
		if out.LogError == "" {
			line += fmt.Sprintf(". next: kx read %s --lines %d:%d", core.Quote(out.Log), from, from+min(out.Omitted, in.Limit)-1)
		}
		res.Lines = append(res.Lines, line)
	}
	res.Lines = append(res.Lines, out.Tail...)
	switch {
	case out.LogError != "":
		res.Footer = append(res.Footer, "warning: the saved output is incomplete: "+out.LogError)
		if o.Save != "" && res.Exit == core.ExitOK {
			res.Exit = core.ExitFailed // --save was asked for and did not work
		}
	case o.Save != "" && out.Omitted == 0:
		res.Footer = append(res.Footer, "full output: "+out.Log)
	}
	if out.Background {
		res.Footer = append(res.Footer, "note: something it started is still running; its later output is not captured")
	}
	if c := out.cut; c.n > 0 {
		lines := "1 line"
		if c.n > 1 {
			lines = strconv.Itoa(c.n) + " lines"
		}
		cut := fmt.Sprintf("%s cut at %d characters", lines, o.Width)
		if out.LogError == "" {
			cut += fmt.Sprintf(". next: kx read %s --lines %d:%d --width %d", core.Quote(out.Log), c.first, c.last, min(c.longest, maxWidthHint))
		}
		res.Footer = append(res.Footer, cut)
	}
	if out.wslBash && !o.Shell && strings.Contains(strings.Join(o.Args[1:], " "), "$") {
		res.Footer = append(res.Footer, "note: "+wslBashNote)
	}
	if out.TimedOut && !out.callEnded {
		res.Footer = append(res.Footer, "next: raise --timeout, or run a narrower command")
	}
	if o.Shell && res.Exit == core.ExitFailed && runtime.GOOS == "windows" {
		if unknownToCmd(out) {
			res.Footer = append(res.Footer, "next: "+windowsHint)
		} else if shSyntax.MatchString(strings.Join(o.Args, " ")) {
			res.Footer = append(res.Footer, "next: "+cmdSyntaxHint)
		}
	}
	return res
}

// maxWidthHint keeps the suggested kx read below the cap on one output.
const maxWidthHint = core.MaxBytes / 2

// parseCodes reads --ok-codes ("1-7,16") as a test for success. 0 always is.
func parseCodes(s string) (func(int) bool, error) {
	type span struct{ from, to int }
	spans := []span{{0, 0}}
	if s != "" {
		for _, part := range strings.Split(s, ",") {
			from, to, isRange := strings.Cut(strings.TrimSpace(part), "-")
			if !isRange {
				to = from
			}
			a, errA := strconv.Atoi(from)
			b, errB := strconv.Atoi(to)
			if errA != nil || errB != nil || a < 0 || b < a {
				return nil, core.UsageErr("use codes and ranges: --ok-codes 1-7 or --ok-codes 1,3", "bad --ok-codes %q", s)
			}
			spans = append(spans, span{a, b})
		}
	}
	return func(code int) bool {
		for _, sp := range spans {
			if code >= sp.from && code <= sp.to {
				return true
			}
		}
		return false
	}, nil
}

// shSyntax matches what sh understands and cmd.exe passes on to the program
// as plain text: a ; list, $(…), and single quotes.
var shSyntax = regexp.MustCompile(`;(\s|$)|\$\(|(^|[\s=])'`)

const cmdSyntaxHint = "on Windows --shell runs cmd.exe, not sh: use & or && instead of ; and double quotes instead of single ones; $(...) does not work"

const wslBashNote = "this bash is the Windows launcher of WSL, which replaces $variables before the script runs, often with nothing. " +
	`next: use Git Bash by its full path (C:/Program Files/Git/bin/bash.exe), or wsl.exe -e bash -c "..."`

// isWSLBash reports whether a Windows path is the bash.exe that starts WSL,
// not a shell such as Git Bash.
func isWSLBash(p string) bool {
	p = strings.ToLower(strings.ReplaceAll(p, `\`, "/"))
	return strings.HasSuffix(p, "/microsoft/windowsapps/bash.exe") || strings.HasSuffix(p, "/windows/system32/bash.exe") ||
		strings.HasSuffix(p, "/windows/sysnative/bash.exe")
}

// windowsHint is for commands written for a Unix shell.
const windowsHint = "on Windows --shell runs cmd.exe, without Unix tools (where instead of which); for files use kx search, kx tree and kx read"

var unixTools = map[string]bool{"sh": true, "bash": true, "which": true, "wc": true, "grep": true, "sed": true, "awk": true,
	"cat": true, "ls": true, "head": true, "tail": true, "xargs": true, "uniq": true, "cut": true, "touch": true, "cp": true, "mv": true, "rm": true}

// notFoundHint is the next step for a program that is not on the PATH.
func notFoundHint(goos, name string) string {
	if goos == "windows" && unixTools[name] {
		return windowsHint
	}
	return "check the program name and PATH; for shell built-ins, pipes or globs use --shell"
}

// unknownToCmd reports whether cmd.exe did not find a program. Its message is
// translated on other Windows languages; there the hint is only missing.
func unknownToCmd(out *Outcome) bool {
	for _, l := range append(out.Head[:len(out.Head):len(out.Head)], out.Tail...) {
		if strings.Contains(l, "is not recognized as an internal or external command") {
			return true
		}
	}
	return false
}

// brokenList reports whether the command is one text like [sh, -c, "a b"]: a
// list over MCP whose JSON is not valid (core reads the valid ones). The test
// commands "[ -f x ]" and "[[ -f x ]]" are not.
func brokenList(args []string) bool {
	if len(args) != 1 {
		return false
	}
	s := strings.TrimSpace(args[0])
	return len(s) > 2 && s[0] == '[' && !strings.ContainsRune(" \t[", rune(s[1])) && s[len(s)-1] == ']' && strings.Contains(s, ",")
}

// isShellCommand reports whether args are sh -c 'script' already. With --shell
// the words are joined, so another sh -c would run only the first word of the
// script. A script still in quotes is meant to be joined.
func isShellCommand(args []string) bool {
	if len(args) != 3 || strings.HasPrefix(args[2], "'") || strings.HasPrefix(args[2], `"`) {
		return false
	}
	switch strings.TrimSuffix(filepath.Base(args[0]), ".exe") {
	case "sh", "bash", "dash", "zsh":
		return args[1] == "-c" || args[1] == "-lc"
	}
	return false
}

// quotedCommand reports whether name is a whole command given as one word
// ("go fmt"): several words, the first of which is a program that dir can start.
func quotedCommand(g *gate.Gate, dir, name string) bool {
	words := strings.Fields(name)
	if len(words) < 2 {
		return false
	}
	_, err := g.FindProgram(dir, words[0])
	return err == nil
}
