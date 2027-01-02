// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
)

// Wanted is a call and what it has to give.
type Wanted struct {
	Args []string
	Code int
	Says string // in its output or its error
}

// Together runs slow calls at the same time, each of which has to end within limit.
func Together(t testing.TB, dir string, limit time.Duration, calls []Wanted, reg *core.Registry) {
	t.Helper()
	got, took := make([]core.Outcome, len(calls)), make([]time.Duration, len(calls))
	var all sync.WaitGroup
	for i, c := range calls {
		all.Go(func() {
			start := time.Now()
			got[i] = core.Exec(t.Context(), reg, c.Args, core.Env{Dir: dir, Mode: core.ModeCLI, Stdin: strings.NewReader("")})
			took[i] = time.Since(start)
		})
	}
	all.Wait()
	for i, c := range calls {
		if o := got[i]; o.Code != c.Code || !strings.Contains(o.Stdout+o.Stderr, c.Says) || took[i] > limit {
			t.Errorf("kx %s: exit %d after %s, want %d and %q within %s\n%s%s", strings.Join(c.Args, " "), o.Code, took[i].Round(time.Millisecond), c.Code, c.Says, limit, o.Stdout, o.Stderr)
		}
	}
}
