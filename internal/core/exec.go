// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime/debug"
	"slices"

	"github.com/christiankakesa/kitnix/internal/gate"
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
	Whole bool // the caller is a program and wants all the data, see Input.WholeData
	// MaxMemory is how many bytes a query or a PDF may take, see MaxMemory;
	// 0: what the command allows by itself. The conditions of kx ws (--until,
	// --wait-for) have no limit but its --timeout.
	MaxMemory uint64
	// Pipes lets a command read a pipe that this process was started with, by its
	// name, as in kx read <(command): only on the command line are they the user's.
	Pipes bool
	// Check is asked before the command runs, and an error refuses the call. The
	// gate has the list of what the call will touch, and lets nothing else through.
	// Without Check, which is kx itself, it lets everything through.
	Check func(ctx context.Context, g *gate.Gate) error
	// Later is asked when a server sends the call on to another one: see gate.Gate.Later.
	Later func(ctx context.Context, list []gate.Access) error
	// Settings are for a call with a Check: kx itself has none.
	gate.Settings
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

// RunJSON runs a command with the arguments that a model sent, a JSON object with
// the flags by name and _ for -, or nothing. limit is for a call without one of its
// own. With env.Whole the outcome is JSON, errors included.
// It never panics: a panic becomes exit 10.
func RunJSON(ctx context.Context, cmd *Command, args []byte, limit int, env Env) (out Outcome) {
	crash := Guard("kx "+cmd.Name, func() {
		params := map[string]any{}
		if len(args) > 0 {
			dec := json.NewDecoder(bytes.NewReader(args))
			dec.UseNumber()
			err := dec.Decode(&params)
			if err == nil {
				if _, end := dec.Token(); !errors.Is(end, io.EOF) {
					err = errors.New("there is more after the object")
				}
			}
			if err != nil {
				out = errOutcome(env.Whole, UsageErr("pass the arguments as a JSON object", "bad arguments: %v", err))
				return
			}
		}
		if env.Whole {
			if params == nil { // the arguments were null
				params = map[string]any{}
			}
			params["json"] = true
		}
		in, err := ParseParams(cmd, params)
		if err != nil {
			out = errOutcome(env.Whole, err)
			return
		}
		if params["limit"] == nil {
			in.Limit = limit
		}
		out = RunInput(ctx, in, env)
	})
	if crash != nil {
		return errOutcome(env.Whole, crash)
	}
	return out
}

// RunInput runs a parsed input and renders the outcome.
func RunInput(ctx context.Context, in *Input, env Env) Outcome {
	if in.Bool("help") {
		return Outcome{Stdout: CommandHelp(in.Cmd)}
	}
	in.Stdin, in.Dir, in.Whole = env.Stdin, env.Dir, env.Whole
	if env.Check != nil {
		in.Environ = slices.Clone(env.Environ) // what is checked is what the programs get
	}
	if in.Mode == ModeCLI {
		in.Mode = env.Mode
	}
	if env.MaxMemory > 0 {
		ctx = context.WithValue(ctx, maxMemoryKey{}, env.MaxMemory)
	}
	res, err := safeRun(ctx, in, env)
	if err != nil {
		return errOutcome(in.JSON, err)
	}
	return Render(in, res)
}

func safeRun(ctx context.Context, in *Input, env Env) (res *Result, err error) {
	crash := Guard("kx "+in.Cmd.Name, func() {
		if in.Gate, err = open(ctx, in, env); err == nil {
			res, err = in.Cmd.Run(ctx, in)
		}
	})
	if crash != nil {
		return nil, crash
	}
	var said *Error
	switch {
	case err != nil && errors.Is(ctx.Err(), context.Canceled):
		return nil, &Error{Code: ExitFailed, Msg: "stopped before the end", Err: ctx.Err()}
	case errors.Is(err, context.DeadlineExceeded) && !errors.As(err, &said):
		return nil, Errf(ExitTimeout, "", "stopped before the end: %v", err)
	case errors.Is(ctx.Err(), context.DeadlineExceeded) && errors.As(err, &said) && said.less != nil:
		return nil, &Error{Code: ExitTimeout, Msg: "stopped before the end: the time for this call was over", Next: *said.less, Err: ctx.Err()}
	case err == nil && res == nil:
		res = &Result{}
	}
	return res, err
}

// open returns the gate of a call, unless the call is refused.
func open(ctx context.Context, in *Input, env Env) (*gate.Gate, error) {
	if env.Check == nil {
		return gate.Free(env.Pipes), nil
	}
	if in.Cmd.Access == nil {
		return nil, Errf(ExitInternal, "", "kx %s does not say what it touches", in.Cmd.Name)
	}
	env.Environ = in.Environ
	g := env.Hold(ctx, in.Dir, in.Cmd.Access(in))
	g.Later = env.Later
	if err := ctx.Err(); err != nil {
		return nil, Errf(ExitTimeout, "", "stopped before the start: %v", err)
	}
	refused := env.Check(ctx, g)
	if err := ctx.Err(); err != nil { // the check can have waited for a person, and ended with ctx
		return nil, Errf(ExitTimeout, "", "stopped before the start: %v", err)
	}
	if refused != nil {
		return nil, &Error{Code: ExitPrecondition, Msg: refused.Error(), Err: refused}
	}
	g.Agreed()
	return g, nil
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
