// SPDX-License-Identifier: Apache-2.0

package edit_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
)

// The test binary doubles as kx: with KX_TEST_EDIT it runs its arguments.
func TestMain(m *testing.M) {
	if os.Getenv("KX_TEST_EDIT") != "" {
		o := core.Exec(context.Background(), app.Registry(), os.Args[1:], core.Env{})
		fmt.Print(o.Stdout, o.Stderr)
		os.Exit(o.Code)
	}
	os.Exit(m.Run())
}

// Edits of the same files at the same time all end up in them: agents send
// parallel calls, to one server or as separate commands.
func TestParallelEdits(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	inProcess := func(dir string, args []string) (int, string) {
		o := core.Exec(context.Background(), app.Registry(), args, core.Env{Dir: dir})
		return o.Code, o.Stdout + o.Stderr
	}
	ownProcess := func(dir string, args []string) (int, string) {
		cmd := exec.Command(self, args...)
		cmd.Dir, cmd.Env = dir, append(os.Environ(), "KX_TEST_EDIT=1")
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil {
			return -1, err.Error()
		}
		return cmd.ProcessState.ExitCode(), string(out)
	}
	single := func(i int) []string {
		return []string{"edit", "a.txt", "--old", fmt.Sprintf("line%02d", i), "--new", fmt.Sprintf("DONE%02d", i)}
	}
	// Both files, named in turn in one order and in the other.
	patch := func(i int) []string {
		files := []string{"a.txt", "b.txt"}
		if i%2 == 1 {
			files[0], files[1] = files[1], files[0]
		}
		var s strings.Builder
		for _, f := range files {
			fmt.Fprintf(&s, "@@@ file %s\n@@@ old\nline%02d\n@@@ new\nDONE%02d\n", f, i, i)
		}
		return []string{"edit", "--edits", s.String()}
	}
	mixed := func(i int) []string {
		if i%3 == 0 {
			return single(i)
		}
		return patch(i)
	}
	for _, c := range []struct {
		name string
		n    int
		run  func(string, []string) (int, string)
		args func(int) []string
	}{
		{"one server, one file", 30, inProcess, single},
		{"one server, two files", 30, inProcess, patch},
		{"one server, mixed", 30, inProcess, mixed},
		{"processes, one file", 12, ownProcess, single},
		{"processes, two files", 12, ownProcess, patch},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			var text strings.Builder
			for i := range c.n {
				fmt.Fprintf(&text, "line%02d\n", i)
			}
			for _, f := range []string{"a.txt", "b.txt"} {
				if err := os.WriteFile(filepath.Join(dir, f), []byte(text.String()), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			var wg sync.WaitGroup
			var last atomic.Int64 // when an edit was done, counted from begin
			begin := time.Now()
			for i := range c.n {
				wg.Go(func() {
					for {
						start := time.Now()
						code, out := c.run(dir, c.args(i))
						if code == core.ExitOK {
							last.Store(int64(time.Since(begin)))
							return
						}
						// On a slow computer, the turn of an edit can come after the 10 seconds that it waits. But it
						// did wait, and others still have their turn. If not, something is wrong with the lock.
						waited, idle := time.Since(start), time.Since(begin)-time.Duration(last.Load())
						if code != core.ExitTimeout || !strings.Contains(out, fsx.ErrBusy.Error()) || waited < 9*time.Second || idle > 5*time.Second {
							t.Errorf("edit %d: exit %d after %v, the last edit was done %v ago: %s", i, code, waited, idle, out)
							return
						}
						t.Logf("edit %d: again, as others came first", i)
					}
				})
			}
			wg.Wait()
			b, err := os.ReadFile(filepath.Join(dir, "a.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Count(string(b), "DONE"); got != c.n {
				t.Errorf("%d of %d edits are in the file", got, c.n)
			}
			if left, err := os.ReadDir(dir); err != nil || len(left) != 2 {
				t.Errorf("files left behind: %v, %v", left, err)
			}
		})
	}
}
