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
	if t := in.Duration("timeout"); t > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, t)
		defer cancel()
	}
	if err := probe(src); err != nil {
		return nil, err
	}
	var val reflect.Value
	var out *bytes.Buffer
	var w *capped
	var evalErr error
	if body, printed, ok := asMain(src); ok {
		// Statement-by-statement (REPL) evaluation mis-scopes variables
		// declared in blocks, so snippets run as the body of main. A final
		// expression is printed; if that does not compile (a call with no
		// result), the snippet runs as written.
		// The value yaegi returns for a package main run is not the
		// snippet's: printing is done by the code itself.
		_, out, w, evalErr = evalOnce(ctx, reg, in.Dir, printed)
		if evalErr != nil && printed != body && isCompileErr(evalErr) {
			_, out, w, evalErr = evalOnce(ctx, reg, in.Dir, body)
		}
		evalErr = shiftLines(evalErr, 2) // positions as in the snippet
	} else {
		val, out, w, evalErr = evalOnce(ctx, reg, in.Dir, src)
	}
	res := &core.Result{}
	if evalErr == nil && out.Len() == 0 {
		if s, ok := printable(val); ok {
			out.WriteString(s + "\n")
		}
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
	}
	if evalErr == nil {
		return res, nil
	}
	return failure(ctx, res, src, evalErr)
}

// failure maps an interpreter error to an exit code, keeping the output printed so far.
func failure(ctx context.Context, res *core.Result, src string, err error) (*core.Result, error) {
	var p interp.Panic
	var pp *interp.Panic
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		res.Exit = core.ExitTimeout
		res.Footer = append(res.Footer, "error: script timed out", "next: raise --timeout or make the script do less")
	case errors.As(err, &pp) || errors.As(err, &p):
		if pp == nil {
			pp = &p
		}
		if code, ok := pp.Value.(symbols.ExitPanic); ok {
			if code == 0 {
				return res, nil
			}
			res.Exit = core.ExitFailed
			res.Footer = append(res.Footer, fmt.Sprintf("script called os.Exit(%d)", int(code)))
			return res, nil
		}
		what := fmt.Sprint(pp.Value)
		if !started(pp) {
			if msg, hint := explain(src); msg != "" {
				return nil, notCompiled(msg, hint)
			}
			return nil, notCompiled(what, "the interpreter fails on this code; check the types on that line, or write it more simply")
		}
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
	default:
		if m := missingPkg.FindStringSubmatch(err.Error()); m != nil {
			return nil, core.UsageErr("for programs use kx.Do(\"run\", …); available: "+strings.Join(shortPackages(), " "),
				"package %s is not available in kx eval", m[1])
		}
		if len(res.Lines) == 0 {
			what := firstLine(err.Error())
			hint := undefinedHint(what)
			if msg, anyHint := explain(src); hint == "" && anyHint != "" && sameLine(msg, what) {
				what, hint = msg, anyHint
			}
			return nil, notCompiled(what, hint)
		}
		res.Exit = core.ExitFailed
		res.Footer = append(res.Footer, "error: "+firstLine(err.Error()))
	}
	return res, nil
}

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

// kxSymbols exposes the "kx" package to scripts.
func kxSymbols(ctx context.Context, reg *core.Registry, dir string) interp.Exports {
	call := func(args []string) (core.Outcome, error) {
		if len(args) == 0 {
			return core.Outcome{}, errors.New("kx.Do: no command given")
		}
		if args[0] == "mcp" {
			return core.Outcome{}, errors.New("kx.Do: mcp cannot run inside a script")
		}
		out := core.Exec(ctx, reg, args, core.Env{Dir: dir, Mode: core.ModeScript})
		return out, nil
	}
	do := func(args ...string) (string, error) {
		out, err := call(args)
		if err != nil {
			return "", err
		}
		if out.Code > core.ExitNoMatch {
			return out.Stdout, fmt.Errorf("kx %s: exit %d: %s", args[0], out.Code, strings.TrimSpace(out.Stderr+out.Stdout))
		}
		return out.Stdout, nil
	}
	data := func(args ...string) (any, error) {
		out, err := call(withJSON(args))
		if err != nil {
			return nil, err
		}
		var env struct {
			OK    bool `json:"ok"`
			Data  any  `json:"data"`
			Error *struct {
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

// evalOnce runs src in a fresh interpreter. Script stdout and stderr are
// captured together; yaegi's own panic report lines are dropped.
func evalOnce(ctx context.Context, reg *core.Registry, dir, src string) (reflect.Value, *bytes.Buffer, *capped, error) {
	out := &bytes.Buffer{}
	w := &capped{buf: out, max: 8 << 20}
	// yaegi rebinds os.Stdout, os.Stderr and os.Stdin inside the script only
	// when the streams are real files. Pipes keep a script that writes to
	// os.Stdout inside the cap, and out of the MCP JSON-RPC stream.
	stdio, err := newStdio(w)
	if err != nil {
		return reflect.Value{}, out, w, err
	}
	defer stdio.close()
	i := interp.New(interp.Options{Stdin: stdio.in, Stdout: stdio.out, Stderr: stdio.err, Args: []string{"kx-eval"}, Env: os.Environ()})
	if err := i.Use(symbols.Symbols); err != nil {
		return reflect.Value{}, out, w, err
	}
	if err := i.Use(kxSymbols(ctx, reg, dir)); err != nil {
		return reflect.Value{}, out, w, err
	}
	i.ImportUsed()
	v, err := i.EvalWithContext(ctx, src)
	return v, out, w, err
}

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
			p.Value = shiftPos(s, n)
		}
		return p
	}
	if !isCompileErr(err) {
		return err
	}
	if s := shiftPos(err.Error(), n); s != err.Error() {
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

func shiftPos(s string, n int) string {
	m := errPos.FindStringSubmatch(s)
	if m == nil {
		return s
	}
	line, _ := strconv.Atoi(m[2])
	return fmt.Sprintf("%d:%s:%s", max(1, line-n), m[3], s[len(m[0]):])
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
