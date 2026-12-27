// SPDX-License-Identifier: Apache-2.0

// Package script is the script mode: `kx eval` runs Go source in the yaegi
// interpreter, with a curated standard library and a `kx` package that calls
// kx commands in-process.
package script

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/traefik/yaegi/interp"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/script/symbols"
)

// Command returns `kx eval`. It needs the registry to expose kx.Do and kx.Data.
func Command(reg *core.Registry) *core.Command {
	return &core.Command{
		Name:    "eval",
		Summary: "run Go code (interpreted); kx.Do(\"search\", …) calls kx commands",
		Args:    []core.Arg{{Name: "code", Usage: "Go statements or a package main; - reads stdin"}},
		Flags: []core.Flag{
			{Name: "file", Short: "f", Kind: core.String, Usage: "read the code from a file"},
			{Name: "width", Kind: core.Int, Default: "300", Usage: "characters per printed line"},
			{Name: "timeout", Short: "t", Kind: core.Duration, Default: "30s", Usage: "stop after this long; 0 = never"},
		},
		Notes: []string{
			"packages: " + strings.Join(shortPackages(), " "),
			notThere,
			"after v, ok := x.(T) or m[k] use v only if ok: else v keeps its old value, not zero",
			`kx.Get, kx.Str, kx.Num, kx.List read a value by keys: kx.Str(d, "files", 0, "path") or kx.Str(d, "files.0.path")`,
		},
		Examples: []string{
			`kx eval 'for _, l := range strings.Split("a,b", ",") { fmt.Println(l) }'`,
			`kx eval 'out, _ := kx.Do("search", "TODO", "-c"); fmt.Print(out)'`,
			`kx eval 'd, _ := kx.Data("tree"); fmt.Println(kx.Num(d, "files"))'`,
		},
		Run: func(ctx context.Context, in *core.Input) (*core.Result, error) { return run(ctx, in, reg) },
	}
}

func init() {
	// Scripts must not start or signal processes: kx.Do("run", …) is the way.
	delete(symbols.Symbols["os/os"], "StartProcess")
	delete(symbols.Symbols["os/os"], "FindProcess")
	delete(symbols.Symbols["os/os"], "Process") // os.Process{Pid: n} needs no FindProcess
	delete(symbols.Symbols["os/os"], "ProcAttr")
	// yaegi reports some internal failures with log.Panic, which would print a
	// stray timestamped line on stderr; the panic itself is still reported.
	log.SetOutput(io.Discard)
}

// Packages lists the import paths available to scripts (besides "kx").
func Packages() []string {
	var out []string
	for k := range symbols.Symbols {
		if i := strings.LastIndexByte(k, '/'); i > 0 {
			out = append(out, k[:i])
		}
	}
	return out
}

func source(in *core.Input) (string, error) {
	code, file := in.Arg(0), in.String("file")
	switch {
	case file != "" && code != "":
		return "", core.UsageErr("pass the code or --file, not both", "both code and --file given")
	case file != "":
		b, err := fsx.ReadFile(in.Path(file), 4<<20)
		if err != nil {
			return "", core.PathErr(file, err)
		}
		return string(b), nil
	case code == "-":
		if in.Stdin == nil {
			return "", core.UsageErr("pass the code as an argument", "no stdin available")
		}
		in.Piped = true
		b, err := io.ReadAll(io.LimitReader(in.Stdin, 4<<20))
		return string(b), err
	case code == "":
		return "", core.UsageErr(`kx eval 'fmt.Println(1+1)'`, "no code given")
	}
	return code, nil
}

func run(ctx context.Context, in *core.Input, reg *core.Registry) (*core.Result, error) {
	src, err := source(in)
	if err != nil {
		return nil, err
	}
	if _, err := in.Width(); err != nil {
		return nil, err
	}
	out := &bytes.Buffer{}
	w := &capped{buf: out, max: 8 << 20}
	rep, err := eval(ctx, in, reg, src, w)
	if err != nil {
		return nil, err
	}
	if rep.Refused != nil {
		return nil, rep.Refused
	}
	res := &core.Result{}
	if rep.End.Kind == endWell && out.Len() == 0 && rep.Printable {
		out.WriteString(rep.Value + "\n")
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if out.Len() == 0 {
		lines = nil
	}
	start, end := in.Window(len(lines))
	res.Lines = lines[start:end]
	res.Data = map[string]any{"output": res.Lines}
	res.Page = core.OffsetPage("lines", start, end, len(lines), 0)
	res.Page.Items = "output"
	longest, clipped := 0, false
	res.Width, longest, clipped = core.FitWidth(in, res.Lines)
	switch {
	case longest > 0:
		res.Footer = append(res.Footer, core.WidthHint(longest)+" (it runs the script again)")
	case clipped:
		res.Footer = append(res.Footer, "hint: long lines are clipped; print a part of them, or write them to a file and use kx read")
	}
	if w.cut {
		res.Footer = append(res.Footer, "… output cut at 8 MiB")
		res.Partial = "the output of the script was cut at 8 MiB"
	}
	n := len(res.Footer)
	res, err = failure(res, src, rep.End)
	if err == nil && res.Exit > core.ExitNoMatch && len(res.Footer) > n {
		res.Partial = "the script did not end well: " + strings.TrimPrefix(res.Footer[n], "error: ")
	}
	return res, err
}

// eval runs a script in a child process. Without one, it runs the script in this
// process if that is only there for it. It does not in an MCP server, which a
// script could end, or move to another folder, where later calls would then
// change the wrong files.
func eval(ctx context.Context, in *core.Input, reg *core.Registry, src string, w io.Writer) (reply, error) {
	timeout := in.Duration("timeout")
	if isolated {
		rep, err := evalChild(ctx, in.Dir, src, timeout, w)
		if !errors.Is(err, errNoChild) {
			return rep, err
		}
		if in.Mode == core.ModeMCP {
			return reply{}, &core.Error{Code: core.ExitFailed, Err: err, Msg: "the script did not run: " + err.Error(),
				Next: "try again in a minute, as an antivirus can block a new kx for a while; if it goes on, ask the user to restart the kx MCP server"}
		}
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	// yaegi rebinds os.Stdout, os.Stderr and os.Stdin inside the script only
	// when the streams are real files. Pipes keep a script that writes to
	// os.Stdout inside the cap, and out of the MCP JSON-RPC stream.
	std, err := newStdio(w)
	if err != nil {
		return reply{}, err
	}
	defer std.close()
	return evaluate(ctx, reg, in.Dir, src, std), nil
}

// reply is what comes of a script besides its output. Another version of kx can
// read it: see format before changing it, ending or endKind.
type reply struct {
	Refused   *core.Error // it was not run
	Value     string      // of a package main without output
	Printable bool        // there is a Value
	End       ending
}

// ending is how a script ended.
type ending struct {
	Kind endKind
	Text string // the panic value or the error
	Code int    // of os.Exit
}

type endKind string

const (
	endWell    endKind = ""
	endTimeout endKind = "timeout"
	endExit    endKind = "exit"    // os.Exit was called
	endPanic   endKind = "panic"   // the script panicked
	endBadCode endKind = "badcode" // the interpreter failed on the code; it did not run
	endError   endKind = "error"   // the code does not compile, or the call was cancelled
	endCrash   endKind = "crash"   // the process of the script ended, see evalChild
)

// evaluate runs src with the given standard streams.
func evaluate(ctx context.Context, reg *core.Registry, dir, src string, std *stdio) reply {
	if err := probe(src); err != nil {
		return reply{Refused: core.AsError(err)}
	}
	var rep reply
	if body, printed, ok := asMain(src); ok {
		// Statement-by-statement (REPL) evaluation mis-scopes variables
		// declared in blocks, so snippets run as the body of main. A final
		// expression is printed; if that does not compile (a call with no
		// result), the snippet runs as written.
		// The value yaegi returns for a package main run is not the
		// snippet's: printing is done by the code itself.
		_, err := interpret(ctx, reg, dir, printed, std)
		if err != nil && printed != body && isCompileErr(err) {
			_, err = interpret(ctx, reg, dir, body, std)
		}
		rep.End = endingOf(ctx, shiftLines(err, 2)) // positions as in the snippet
	} else {
		val, err := interpret(ctx, reg, dir, src, std)
		rep.End = endingOf(ctx, err)
		rep.Value, rep.Printable = printable(val)
	}
	return rep
}

func endingOf(ctx context.Context, err error) ending {
	var p interp.Panic
	var pp *interp.Panic
	switch {
	case err == nil:
		return ending{}
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return ending{Kind: endTimeout}
	case errors.As(err, &pp):
	case errors.As(err, &p):
		pp = &p
	default:
		return ending{Kind: endError, Text: err.Error()}
	}
	if code, ok := pp.Value.(symbols.ExitPanic); ok {
		return ending{Kind: endExit, Code: int(code)}
	}
	if !started(pp) {
		return ending{Kind: endBadCode, Text: fmt.Sprint(pp.Value)}
	}
	return ending{Kind: endPanic, Text: fmt.Sprint(pp.Value)}
}

// failure adds a bad ending to the output printed so far, with its exit code.
func failure(res *core.Result, src string, end ending) (*core.Result, error) {
	switch end.Kind {
	default: // from another version of kx
		res.Exit = core.ExitFailed
		res.Footer = append(res.Footer, fmt.Sprintf("error: script ended in a way this kx does not know: %s %s", end.Kind, end.Text), "next: ask the user to restart the kx MCP server")
	case endWell:
	case endTimeout:
		res.Exit = core.ExitTimeout
		res.Footer = append(res.Footer, "error: script timed out", "next: raise --timeout or make the script do less")
	case endExit:
		if end.Code != 0 {
			res.Exit = core.ExitFailed
			res.Footer = append(res.Footer, fmt.Sprintf("script called os.Exit(%d)", end.Code))
		}
	case endCrash:
		next := "fix the script; to see a panic value, recover in that goroutine and print it"
		if strings.Contains(end.Text, "stack overflow") {
			next = "look for a recursion that does not end"
		}
		if strings.HasPrefix(end.Text, noReport) {
			next = "check what the script did so far before you run it again; the system can end a process that needs too much memory, and so can an antivirus"
		}
		res.Exit = core.ExitFailed
		res.Footer = append(res.Footer, "error: script crashed: "+end.Text, "next: "+next)
	case endBadCode:
		if msg, hint := explain(src); msg != "" {
			return nil, notCompiled(msg, hint)
		}
		if !position.MatchString(end.Text) {
			return nil, notCompiled(end.Text, "the interpreter fails on this code and does not say where; leave out parts of it to find the place, or write it more simply")
		}
		return nil, notCompiled(end.Text, "the interpreter fails on this code; check the types on that line, or write it more simply")
	case endPanic:
		what := end.Text
		next := "fix the script; add prints to locate the failure"
		if m := wrongType.FindStringSubmatch(what); m != nil {
			if msg, hint := explain(src); msg != "" {
				what, next = msg, cmp.Or(hint, next)
			} else if strings.Contains(what, "value of type error") {
				// yaegi passes a run-time error on as if it were the value.
				next = "look for an index out of range, or a value of type any used as " + m[1]
			} else {
				next = "type " + m[1] + " is needed there; assert a value of type any, v.(" + m[1] + "), or convert it: kx.Str(v), kx.Num(v), fmt.Sprint(v)"
			}
		}
		res.Exit = core.ExitFailed
		res.Footer = append(res.Footer, "error: script panicked: "+what, "next: "+next)
	case endError:
		if m := missingPkg.FindStringSubmatch(end.Text); m != nil {
			return nil, core.UsageErr("for programs use kx.Do(\"run\", …); available: "+strings.Join(shortPackages(), " "),
				"package %s is not available in kx eval", m[1])
		}
		if len(res.Lines) == 0 {
			what := firstLine(end.Text)
			hint := undefinedHint(what, src)
			if msg, anyHint := explain(src); hint == "" && anyHint != "" && sameLine(msg, what) {
				what, hint = msg, anyHint
			}
			return nil, notCompiled(what, hint)
		}
		res.Exit = core.ExitFailed
		res.Footer = append(res.Footer, "error: "+firstLine(end.Text))
	}
	return res, nil
}

// position is the "line:column: " at the start of a message.
var position = regexp.MustCompile(`^\d+:\d+: `)

// notCompiled is the error for code that did not run. next may be "".
func notCompiled(msg, next string) error {
	if next == "" {
		next = "fix the code; scripts may use: " + strings.Join(shortPackages(), " ")
	}
	return core.UsageErr(next, "script does not compile: %s", msg)
}

// notThere names what scripts most often miss.
const notThere = `not there: min, max, clear; os/exec (use kx.Do("run", …)), net/http (use kx.Do("http", …) or kx.Do("ws", …)), reflect, sync, context; slices and maps are incomplete`

// shortPackages lists what a script can use.
func shortPackages() []string {
	return append(slices.Sorted(slices.Values(Packages())), "kx")
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return strings.TrimSpace(s)
}

func printable(v reflect.Value) (string, bool) {
	if !v.IsValid() || !v.CanInterface() {
		return "", false
	}
	switch v.Kind() {
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return "", false
	}
	return fmt.Sprint(v.Interface()), true
}

// calls is the number of kx.Do and kx.Data calls that are running.
var calls atomic.Int32

// kxSymbols exposes the "kx" package to scripts.
func kxSymbols(ctx context.Context, reg *core.Registry, dir string) interp.Exports {
	call := func(args []string, whole bool) (core.Outcome, error) {
		if len(args) == 0 {
			return core.Outcome{}, errors.New("kx.Do: no command given")
		}
		if args[0] == "mcp" {
			return core.Outcome{}, errors.New("kx.Do: mcp cannot run inside a script")
		}
		calls.Add(1)
		defer calls.Add(-1)
		out := core.Exec(ctx, reg, args, core.Env{Dir: dir, Mode: core.ModeScript, Whole: whole})
		return out, nil
	}
	do := func(args ...string) (string, error) {
		out, err := call(args, false)
		if err != nil {
			return "", err
		}
		if out.Code > core.ExitNoMatch {
			text := strings.TrimSpace(out.Stderr + out.Stdout)
			if args[0] == "http" && out.Stderr == "" {
				text = firstLine(text) // the status; the rest is the page, which is returned too
			}
			return out.Stdout, fmt.Errorf("kx %s: exit %d: %s", args[0], out.Code, text)
		}
		return out.Stdout, nil
	}
	data := func(args ...string) (any, error) {
		out, err := call(withJSON(args), true)
		if err != nil {
			return nil, err
		}
		var env struct {
			OK      bool   `json:"ok"`
			Data    any    `json:"data"`
			Partial string `json:"partial"`
			Error   *struct {
				Message string `json:"message"`
				Next    string `json:"next"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(out.Stdout), &env); err != nil {
			return nil, fmt.Errorf("kx %s: bad JSON output: %w", args[0], err)
		}
		if !env.OK && env.Error != nil {
			return nil, fmt.Errorf("kx %s: %s", args[0], env.Error.Message)
		}
		if env.Partial != "" {
			return env.Data, fmt.Errorf("kx %s: the data is not complete: %s", args[0], env.Partial)
		}
		return env.Data, nil
	}
	return interp.Exports{"kx/kx": {
		"Do":   reflect.ValueOf(do),
		"Data": reflect.ValueOf(data),
		"Get":  reflect.ValueOf(get),
		"Str": reflect.ValueOf(func(v any, path ...any) string {
			s, _ := get(v, path...).(string)
			return s
		}),
		"Num": reflect.ValueOf(func(v any, path ...any) float64 {
			switch n := get(v, path...).(type) {
			case float64:
				return n
			case int:
				return float64(n)
			}
			return 0
		}),
		"List": reflect.ValueOf(func(v any, path ...any) []any {
			l, _ := get(v, path...).([]any)
			return l
		}),
	}}
}

// get walks decoded JSON (as kx.Data returns it) by object keys and list
// indexes, returning nil when a step is missing. A key that is not there is
// also tried as a dotted path, "message.content" or "files.0.path". It is compiled, which
// sidesteps yaegi's unreliable comma-ok assertions on nil interfaces.
func get(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			if next, ok := m[k]; ok {
				v = next
				continue
			}
			v = dotted(v, k)
		case int:
			l, ok := v.([]any)
			if !ok || k < 0 || k >= len(l) {
				return nil
			}
			v = l[k]
		default:
			return nil
		}
	}
	return v
}

// dotted follows a path such as "files.0.path", or returns nil.
func dotted(v any, path string) any {
	if !strings.Contains(path, ".") {
		return nil
	}
	for _, k := range strings.Split(path, ".") {
		switch t := v.(type) {
		case map[string]any:
			v = t[k]
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i >= len(t) {
				return nil
			}
			v = t[i]
		default:
			return nil
		}
	}
	return v
}

// capped stops writing after max bytes and remembers it did.
type capped struct {
	buf *bytes.Buffer
	max int
	cut bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room < len(p) {
		c.cut = true
		if room > 0 {
			c.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return c.buf.Write(p)
}

// interpret runs src in a fresh interpreter. It prints to std, both its output
// and its errors; newStdio drops yaegi's own panic report lines from that.
func interpret(ctx context.Context, reg *core.Registry, dir, src string, std *stdio) (reflect.Value, error) {
	i := interp.New(interp.Options{Stdin: std.in, Stdout: std.out, Stderr: std.err, Args: []string{"kx-eval"}, Env: os.Environ()})
	if err := i.Use(symbols.Symbols); err != nil {
		return reflect.Value{}, err
	}
	if err := i.Use(kxSymbols(ctx, reg, dir)); err != nil {
		return reflect.Value{}, err
	}
	i.ImportUsed()
	return i.EvalWithContext(ctx, src)
}

// exitInPanic matches os.Exit called in a goroutine of the script.
var exitInPanic = regexp.MustCompile(`os\.Exit\((-?\d+)\)`)

// missingPkg matches yaegi's error for an import outside the curated set.
var missingPkg = regexp.MustCompile(`unable to find source related to: "([^"]+)"`)

// yaegiPanic matches the "1:28: panic: main(...)" report yaegi prints on a panic.
var yaegiPanic = regexp.MustCompile(`^(_\.go:)?\d+:\d+: panic: `)

type panicFilter struct{ w io.Writer }

func (p *panicFilter) Write(b []byte) (int, error) {
	if yaegiPanic.Match(b) {
		return len(b), nil
	}
	return p.w.Write(b)
}

// stdio is the script's standard streams: one pipe for stdout and stderr
// (so their order is kept), drained through the panic filter into the capped
// buffer, and an empty stdin.
type stdio struct {
	in, out, err *os.File
	reader       *os.File
	wg           sync.WaitGroup
}

func newStdio(w io.Writer) (*stdio, error) {
	s := &stdio{}
	in, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	s.in = in
	r, pw, err := os.Pipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	s.out, s.err, s.reader = pw, pw, r
	s.drain(r, &panicFilter{w: w})
	return s, nil
}

func (s *stdio) drain(r *os.File, w io.Writer) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		br := bufio.NewReader(r)
		for {
			line, err := br.ReadBytes('\n')
			if len(line) > 0 {
				_, _ = w.Write(line)
			}
			if err != nil {
				return
			}
		}
	}()
}

// close ends the streams and waits until everything written has been copied.
func (s *stdio) close() {
	s.out.Close()
	s.in.Close()
	s.wg.Wait()
	s.reader.Close()
}

// isCompileErr reports an error raised before the script ran: not a panic,
// a timeout or an exit.
func isCompileErr(err error) bool {
	var p interp.Panic
	var pp *interp.Panic
	return err != nil && !errors.As(err, &pp) && !errors.As(err, &p) &&
		!errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled)
}

// errPos matches the line:column prefix of an interpreter error.
var errPos = regexp.MustCompile(`^(_\.go:)?(\d+):(\d+):`)

// shiftLines reports an error's position n lines earlier: the snippet's own
// numbering, without the main wrapper.
func shiftLines(err error, n int) error {
	if err == nil {
		return nil
	}
	var p interp.Panic
	if errors.As(err, &p) {
		if s, ok := p.Value.(string); ok && !started(&p) {
			p.Value, _ = shiftPos(s, n)
		}
		return p
	}
	if !isCompileErr(err) {
		return err
	}
	if s, ok := shiftPos(err.Error(), n); ok {
		return errors.New(s)
	}
	return err
}

// started reports whether the script was running when it panicked: yaegi's run
// loop is on the stack. Otherwise yaegi failed on the code itself, and nothing
// the script does has happened.
func started(p *interp.Panic) bool {
	return bytes.Contains(p.Stack, []byte("interp.runCfg("))
}

// sameLine reports whether two errors start with the same line number.
func sameLine(a, b string) bool {
	ma, mb := errPos.FindStringSubmatch(a), errPos.FindStringSubmatch(b)
	return ma != nil && mb != nil && ma[2] == mb[2]
}

func shiftPos(s string, n int) (shifted string, ok bool) {
	m := errPos.FindStringSubmatch(s)
	if m == nil {
		return s, false
	}
	line, _ := strconv.Atoi(m[2])
	return fmt.Sprintf("%d:%s:%s", max(1, line-n), m[3], s[len(m[0]):]), true
}

// withJSON adds --json right after the command name, where it is a flag even
// when the arguments contain "--", unless the caller already passed it.
func withJSON(args []string) []string {
	if len(args) == 0 {
		return []string{"--json"}
	}
	for _, a := range args[1:] {
		if a == "--" {
			break
		}
		if a == "--json" || a == "--json=true" {
			return args
		}
	}
	return append([]string{args[0], "--json"}, args[1:]...)
}
