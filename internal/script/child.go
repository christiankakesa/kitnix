// SPDX-License-Identifier: Apache-2.0

package script

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
)

// A script can end the process it runs in: with a panic in a goroutine, or a
// recursion without end. No recover helps there, so the kx program runs each
// script in a process of its own, another kx, and the MCP server goes on. It
// also ends what a script that timed out still does.
//
// The child gets a request on its standard input, which then stays open: when
// it closes, the call was cancelled or the parent is gone. Its standard output
// is that of the script. The reply comes on standard error, where the Go
// runtime also reports a crash.

const (
	childEnv    = "KX_EVAL_CHILD"
	replyMark   = "\nkx-eval-reply "
	childStack  = 256 << 20 // bytes; the default of 1 GB takes seconds to fill
	maxChildErr = 64 << 20
	maxValue    = 4 << 20
)

// How long what was cancelled has to end. Each wait is longer than the one
// inside it, or what is inside is left behind: a program that kx runs has 2
// seconds (the WaitDelay in video and audio), then come these two, then a call
// to the MCP server (callGrace) and kx itself (grace in cli).
const (
	callsGrace = 2200 * time.Millisecond // the kx.Do calls of a script
	childGrace = 2400 * time.Millisecond // the process of the script
)

// format numbers what the two processes say to each other: request, reply with
// its ending and the values of endKind, and replyMark. An update can replace the
// file of kx while an MCP server runs, and its scripts then run in the new
// version, which is fine as long as both understand each other. Raise it with
// any change that the other side would get wrong; TestChildFormat shows most.
// An older parent must still read the refusal: replyMark and Refused stay.
const format = 1

type request struct {
	Format  int // 0 from v0.6.2 to v0.6.6, which is 1
	Code    string
	Dir     string
	Timeout time.Duration
}

var isolated bool

// Isolate makes eval run scripts in a child process. Only a program that calls
// Child first can do this, as the child is the same program, or after an update
// another version of it.
func Isolate() { isolated = true }

// Child runs the script this process was started for, if it was, and reports
// whether it did: the program must end then.
func Child(reg *core.Registry) bool {
	if os.Getenv(childEnv) == "" {
		return false
	}
	_ = os.Unsetenv(childEnv) // not for what the script starts
	fsx.NoPipes.Store(true)   // standard input is not the script's
	debug.SetMaxStack(childStack)
	// A signal often goes to the whole group, so to this process, too: it must
	// not end before what it runs.
	ctx, stop := signal.NotifyContext(context.Background(), core.StopSignals()...)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var req request
	dec := json.NewDecoder(os.Stdin)
	if err := dec.Decode(&req); err != nil {
		return true // the parent is gone
	}
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		cancel()
	}()
	rep := reply{Refused: &core.Error{Code: core.ExitFailed, Msg: "kx was updated while it ran, and eval cannot go on; the other tools can",
		Next: "ask the user to restart the kx MCP server"}}
	if max(req.Format, 1) == format {
		in, err := os.Open(os.DevNull)
		if err != nil {
			return true
		}
		limited := ctx
		if req.Timeout > 0 {
			var done context.CancelFunc
			limited, done = context.WithTimeout(ctx, req.Timeout)
			defer done()
		}
		rep = evaluate(limited, reg, req.Dir, req.Code, &stdio{in: in, out: os.Stdout, err: os.Stdout})
	}
	if len(rep.Value) > maxValue {
		rep.Value = rep.Value[:maxValue]
	}
	// A script that timed out can leave a kx.Do("run", …) behind. It stops its
	// program now, which nobody would do after this process.
	cancel()
	for end := time.Now().Add(callsGrace); calls.Load() > 0 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	b, err := json.Marshal(rep)
	if err == nil {
		_, _ = os.Stderr.Write(append(append([]byte(replyMark), b...), '\n'))
	}
	return true
}

// errNoChild: the child did not start, so the script did not run.
var errNoChild = errors.New("cannot start kx for the script")

func noChild(err error) error { return fmt.Errorf("%w: %w", errNoChild, err) }

// evalChild runs a script in a child process and writes its output to w.
func evalChild(ctx context.Context, dir, src string, timeout time.Duration, w io.Writer) (reply, error) {
	exe, err := os.Executable()
	if err != nil {
		return reply{}, noChild(err)
	}
	if runtime.GOOS == "linux" {
		// This very program, also after an update replaced its file.
		if _, err := os.Stat("/proc/self/exe"); err == nil {
			exe = "/proc/self/exe"
		}
	}
	// The child ends by itself; this is for one that cannot.
	limited := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		limited, cancel = context.WithTimeout(ctx, timeout+childGrace)
		defer cancel()
	}
	cmd := exec.CommandContext(limited, exe)
	cmd.Args = []string{"kx", "eval"}
	cmd.Env = append(os.Environ(), childEnv+"=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return reply{}, noChild(err)
	}
	cmd.Cancel = stdin.Close // it then stops what the script started, too
	cmd.WaitDelay = childGrace
	std, err := newStdio(w)
	if err != nil {
		_ = stdin.Close()
		if r, ok := cmd.Stdin.(io.Closer); ok {
			_ = r.Close()
		}
		return reply{}, noChild(err)
	}
	defer std.close()
	var report bytes.Buffer
	cmd.Stdout, cmd.Stderr = std.out, &capped{buf: &report, max: maxChildErr}
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return reply{End: ending{Kind: endError, Text: ctx.Err().Error()}}, nil
		}
		return reply{}, noChild(err)
	}
	// If this fails the child is gone, which its report explains.
	_ = json.NewEncoder(stdin).Encode(request{Format: format, Code: src, Dir: dir, Timeout: timeout})
	waitErr := cmd.Wait()

	b := report.Bytes()
	if i := bytes.LastIndex(b, []byte(replyMark)); i >= 0 {
		var rep reply
		if err := json.Unmarshal(b[i+len(replyMark):], &rep); err == nil {
			return rep, nil
		}
	}
	switch {
	case ctx.Err() != nil:
		return reply{End: ending{Kind: endError, Text: ctx.Err().Error()}}, nil
	case limited.Err() != nil:
		return reply{End: ending{Kind: endTimeout}}, nil
	}
	return reply{End: crash(string(b), waitErr)}, nil
}

// valueInPanic matches how Go prints a reflect.Value that is no string.
var valueInPanic = regexp.MustCompile(`^<(.+) Value>$`)

// noReport starts the text of a crash that the Go runtime said nothing about.
const noReport = "its process was ended, or ended without a word: "

// crash reads how the Go runtime says a program ended.
func crash(report string, waitErr error) ending {
	for l := range strings.Lines(report) {
		l = strings.TrimSpace(l)
		if what, ok := strings.CutPrefix(l, "fatal error: "); ok {
			return ending{Kind: endCrash, Text: what}
		}
		if what, ok := strings.CutPrefix(l, "panic: "); ok {
			if m := exitInPanic.FindStringSubmatch(what); m != nil {
				code, _ := strconv.Atoi(m[1])
				return ending{Kind: endExit, Code: code}
			}
			what, _, _ = strings.Cut(what, " [recovered")
			// yaegi panics with a reflect.Value, of which Go prints the type only.
			if m := valueInPanic.FindStringSubmatch(what); m != nil {
				what = "panic with a value of type " + m[1]
			}
			return ending{Kind: endCrash, Text: what + " (in a goroutine)"}
		}
	}
	if waitErr != nil {
		return ending{Kind: endCrash, Text: noReport + waitErr.Error()}
	}
	return ending{Kind: endCrash, Text: "it ended without a result"}
}
