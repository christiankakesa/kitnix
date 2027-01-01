// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Held runs a command line and lets it touch only what the command declares, see
// core.Command.Access. It fails the test for a command that touches more than that,
// or less: a program that asks its user first would ask for nothing. A command that
// declares nothing yet runs as in kx.
func Held(t testing.TB, reg *core.Registry, args []string, env core.Env) core.Outcome {
	t.Helper()
	if len(args) == 0 || reg.Get(args[0]) == nil || reg.Get(args[0]).Access == nil {
		return core.Exec(context.Background(), reg, args, env)
	}
	var mu sync.Mutex
	var g *gate.Gate
	touched := map[gate.Kind][]string{}
	env.Check = func(_ context.Context, asked *gate.Gate) error {
		g = asked
		g.Seen = func(k gate.Kind, target string, ok bool) {
			mu.Lock()
			defer mu.Unlock()
			if !ok {
				t.Errorf("kx %s touches %s, which it does not declare", strings.Join(args, " "), target)
			}
			touched[k] = append(touched[k], target)
		}
		return nil
	}
	if env.Environ == nil { // the same variables, but by the way of a program that gives its own
		env.Environ = os.Environ()
	}
	o := core.Exec(context.Background(), reg, args, env)
	if g == nil || o.Code != core.ExitOK && o.Code != core.ExitNoMatch {
		return o // nothing was asked for, as with --help, or the call ended early
	}
	// What is in the file decides whether audio needs ffmpeg, and which of the files declared
	// audio-extract writes when no -o names it.
	extract := args[0] == "video" && slices.Contains(args, "audio-extract")
	if extract && len(touched[gate.Write]) == 0 {
		t.Errorf("kx %s writes nothing", strings.Join(args, " "))
	}
	for _, a := range g.Accesses() {
		if a.Tool && args[0] == "audio" && a.Given != "whisper.cpp" || extract && a.Kind == gate.Write {
			continue
		}
		target := a.Target
		if a.Kind == gate.Network {
			target = "http" + strings.TrimPrefix(strings.TrimPrefix(target, "http"), "ws") // that is how a WebSocket begins
		}
		if a.Kind == gate.Write && o.Code == core.ExitNoMatch && (args[0] == "ws" || args[0] == "psd") {
			continue // there was nothing to save
		}
		if !slices.ContainsFunc(touched[a.Kind], func(t string) bool {
			return t == target || a.Kind == gate.Write && a.Tree && strings.HasPrefix(t, target+string(filepath.Separator))
		}) {
			t.Errorf("kx %s declares %s and does not touch it", strings.Join(args, " "), a.Target)
		}
	}
	return o
}
