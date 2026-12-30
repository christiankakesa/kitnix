// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime/debug"
)

// Outcome is a rendered command run: what to print and the exit code.
type Outcome struct {
	Stdout string
	Stderr string
	Code   int
	// Cut says that there is more than Stdout has: what "truncated" says with
	// --json. Next is the call for the next page, if there are pages. The text can
	// name another call for the rest, such as kx read with the log of a run; then
	// Next is nil.
	Cut  bool
	Next *Call
}

// Env carries what a mode passes to every command.
type Env struct {
	Stdin io.Reader
	Dir   string
	Mode  Mode
	Whole bool // the caller wants all the data, see Input.WholeData
	// MaxMemory is how many bytes a query or a PDF may take, see MaxMemory;
	// 0: what the command allows by itself. The conditions of kx ws (--until,
	// --wait-for) have no limit but its --timeout.
	MaxMemory uint64
}

// Exec parses argv ([command, args...]) and runs the command.
// It never panics: a panic inside a command becomes exit 10.
func Exec(ctx context.Context, reg *Registry, argv []string, env Env) Outcome {
	jsonOut := wantsJSON(argv)
	if len(argv) == 0 {
		return Outcome{Stdout: GeneralHelp(reg)}
	}
	name := argv[0]
	if name == "help" || name == "--help" || name == "-h" {
		return helpOutcome(reg, argv[1:])
	}
	switch name {
	case "version", "--version", "-V", "-v":
		if jsonOut {
			return Outcome{Stdout: marshal(jsonOK{OK: true, Data: map[string]any{"version": Version}})}
		}
		return Outcome{Stdout: "kx " + Version + "\n"}
	}
	cmd := reg.Get(name)
	if cmd == nil {
		return errOutcome(jsonOut, unknownCommand(reg, name))
	}
	in, err := ParseArgs(cmd, argv[1:])
	if err != nil {
		return errOutcome(jsonOut, err)
	}
	return RunInput(ctx, in, env)
}

// RunInput runs a parsed input and renders the outcome.
func RunInput(ctx context.Context, in *Input, env Env) Outcome {
	if in.Bool("help") {
		return Outcome{Stdout: CommandHelp(in.Cmd)}
	}
	in.Stdin, in.Dir, in.Whole = env.Stdin, env.Dir, env.Whole
	if in.Mode == ModeCLI {
		in.Mode = env.Mode
	}
	if env.MaxMemory > 0 {
		ctx = context.WithValue(ctx, maxMemoryKey{}, env.MaxMemory)
	}
	res, err := safeRun(ctx, in)
	if err != nil {
		return errOutcome(in.JSON, err)
	}
	return Render(in, res)
}

func safeRun(ctx context.Context, in *Input) (res *Result, err error) {
	if crash := Guard("kx "+in.Cmd.Name, func() { res, err = in.Cmd.Run(ctx, in) }); crash != nil {
		return nil, crash
	}
	if err != nil && errors.Is(ctx.Err(), context.Canceled) {
		return nil, &Error{Code: ExitFailed, Msg: "stopped before the end", Err: ctx.Err()}
	}
	if err == nil && res == nil {
		res = &Result{}
	}
	return res, err
}

// Guard runs f and turns a panic into the error of a crashed command. RunInput
// does this for the command itself; a goroutine that a command starts needs its
// own Guard, or a panic in it ends the whole process.
func Guard(what string, f func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &Error{Code: ExitInternal, Msg: fmt.Sprintf("%s crashed: %v", what, r),
				Next: "this is a kx bug; please report it with the command line",
				Err:  fmt.Errorf("%v\n%s", r, debug.Stack())}
		}
	}()
	f()
	return nil
}

func errOutcome(jsonOut bool, err error) Outcome {
	e := AsError(err)
	if jsonOut {
		return Outcome{Stdout: RenderError(true, e), Code: e.Code}
	}
	return Outcome{Stderr: RenderError(false, e), Code: e.Code}
}

func wantsJSON(argv []string) bool {
	for _, a := range argv {
		if a == "--" {
			return false
		}
		if a == "--json" || a == "--json=true" {
			return true
		}
	}
	return false
}

func unknownCommand(reg *Registry, name string) error {
	best, bestD := "", 3
	for _, n := range reg.Names() {
		if d := editDistance(name, n); d < bestD {
			best, bestD = n, d
		}
	}
	next := "kx help lists all commands"
	if best != "" {
		next = "did you mean kx " + best + "? (" + next + ")"
	}
	return UsageErr(next, "unknown command %q", name)
}
