// SPDX-License-Identifier: Apache-2.0

package run_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// The runs that were done are reported, whatever ends the series. Only the log that the report names is left.
func TestTimesEndsEarly(t *testing.T) {
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, mode string
		stopAt     int // runs that have begun when the call is stopped
		json       bool
		code       int
		want       string // all of the output
	}{
		{"program_gone", "gone:3", 0, false, 3, `^3 runs: median .*, all exit 0; stopped at run 4 of 1000
run 3: exit 0 in [^\n]*, 20 lines
run 3 line 1
(?s:.*)run 3 line 20
run 4: [^\n]*(not found|no such file|cannot)[^\n]*
next: [^\n]+
$`},
		{"call_stopped", "wait:4", 4, false, 7, `^3 runs: median .*, all exit 0; stopped at run 4 of 1000
run 3: exit 0 in [^\n]*, 20 lines
(?s:.*)
run 4: stopped before the end
$`},
		{"call_stopped_after_a_failure", "wait:-4", 4, false, 7, `^3 runs: median .* \(exit 0: 2, exit 5: 1\); stopped at run 4 of 1000
first failure, run 2: exit 5 in [^\n]*, 20 lines
run 2 line 1
(?s:.*)
run 4: stopped before the end
$`},
		{"call_stopped_json", "wait:4", 4, true, 7,
			`^\{"ok":true,"truncated":true,"exit":7,"data":\{.*"runs":3,.*"shown_run":3,"stopped":"stopped before the end","timed_out":false\},"notes":\[.*"run 4: stopped before the end"\]\}\n$`},
		{"first_run_stopped", "wait:1", 1, false, 7, `^error: stopped before the end
$`},
		// The time of a host is over: this is not the timeout of a run, which the model could raise.
		{"time_over", "wait:4", 4, false, 6, `^3 runs: median .*, all exit 0; stopped at run 4 of 1000
run 3: exit 0 in [^\n]*, 20 lines
(?s:.*)
run 4: the time for this call was over
$`},
		{"time_over_after_a_failure", "wait:-4", 4, false, 7, `^3 runs: median .* \(exit 0: 2, exit 5: 1\); stopped at run 4 of 1000
first failure, run 2: exit 5 in [^\n]*, 20 lines
(?s:.*)
run 4: the time for this call was over
$`},
		{"time_over_json", "wait:4", 4, true, 6,
			`^\{"ok":true,"truncated":true,"exit":6,"data":\{.*"runs":3,.*"shown_run":3,"stopped":"the time for this call was over","timed_out":true\},"notes":\[.*"run 4: the time for this call was over"\]\}\n$`},
		{"time_over_in_the_first_run", "wait:1", 1, false, 6, `^error: the time for this call was over
$`},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, tmp := t.TempDir(), t.TempDir()
			program := filepath.Join(dir, "program.exe")
			if err := os.WriteFile(program, self, 0o755); err != nil { //nolint:gosec // it has to be started
				t.Fatal(err)
			}
			t.Setenv("KX_TEST_HELPER", c.mode)
			t.Setenv("TMPDIR", tmp) // TMP is what Windows reads
			t.Setenv("TMP", tmp)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if strings.HasPrefix(c.name, "time_over") {
				late := outOfTime{ctx, make(chan struct{})}
				context.AfterFunc(ctx, func() { close(late.done) })
				ctx = late
			}
			if c.stopAt > 0 {
				go func() {
					for ctx.Err() == nil {
						if b, _ := os.ReadFile(filepath.Join(dir, "count")); len(b) >= c.stopAt {
							cancel()
						}
						time.Sleep(time.Millisecond)
					}
				}()
			}
			args := []string{"run", "--times", "1000", "--limit", "8"}
			if c.json {
				args = append(args, "--json")
			}
			o := core.Exec(ctx, app.Registry(), append(args, "--", program), core.Env{Dir: dir, Mode: core.ModeCLI})
			if out := o.Stdout + o.Stderr; o.Code != c.code || !regexp.MustCompile(c.want).MatchString(out) {
				t.Errorf("exit %d, want %d:\n%s", o.Code, c.code, out)
			}
			logs, _ := filepath.Glob(filepath.Join(tmp, "kx-runs", "*"))
			if named := strings.Count(mask(o.Stdout), "$LOG"); len(logs) != named {
				t.Errorf("%d logs left, %d named in the output", len(logs), named)
			}
		})
	}
}

// outOfTime is a context that is out of time when done is closed. It has a channel of its own, or those made
// from it would take the error of the context in it.
type outOfTime struct {
	context.Context
	done chan struct{}
}

func (c outOfTime) Done() <-chan struct{} { return c.done }

func (c outOfTime) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// A run that has ended before the call counts, by itself or by its own timeout, also if the call is over while
// kx waits for more of its output.
func TestTimesCountsWhatEnded(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	for name, c := range map[string]struct {
		needs, timeout, script string
		begun                  int // runs that have begun when the time until the end of the call starts
		code                   int
		want                   string
	}{
		"by_itself": {"sh", "1m", "printf x >> count; [ $(wc -c < count) = 1 ] || { sleep 4 & exit 3; }", 2, 7,
			`^2 runs: median .* \(exit 0: 1, exit 3: 1\)\nfirst failure, run 2: exit 3 in `},
		"by_its_timeout": {"setsid", "300ms", "printf x >> count; setsid sleep 4 & sleep 30", 1, 6, // setsid: it is not ended with the run
			`^1 run; stopped at the timeout of run 1 of 2\nfirst failure, run 1: timeout after 300ms \(killed\)`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(c.needs); err != nil {
				t.Skip(err)
			}
			var o core.Outcome
			for range 5 { // on a busy computer, the program can still run when the call is over
				dir := t.TempDir()
				ctx, cancel := context.WithCancel(t.Context())
				go func() {
					for ctx.Err() == nil {
						if b, _ := os.ReadFile(filepath.Join(dir, "count")); len(b) == c.begun {
							time.Sleep(1200 * time.Millisecond) // after the timeout, and before the 2 seconds are over that kx waits
							cancel()
						}
						time.Sleep(time.Millisecond)
					}
				}()
				args := []string{"run", "--times", "2", "--shell", "--timeout", c.timeout, "--", c.script}
				o = core.Exec(ctx, app.Registry(), args, core.Env{Dir: dir, Mode: core.ModeCLI})
				over := ctx.Err() != nil
				cancel()
				if over && o.Code == c.code && regexp.MustCompile(c.want).MatchString(o.Stdout) {
					return
				}
			}
			t.Errorf("exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
		})
	}
}

func TestTimes(t *testing.T) {
	reg := app.Registry()
	for _, c := range []struct {
		name, mode string
		args       []string
		code       int
	}{
		{"times", "count:0", []string{"--times", "5"}, 0},
		{"times_failure", "count:2", []string{"--times", "4", "--limit", "8"}, 7},
		{"times_ok_codes", "count:2", []string{"--times", "4", "--ok-codes", "5", "--head", "1", "--tail", "1"}, 0},
		{"times_timeout", "sleep:20", []string{"--times", "3", "--timeout", "300ms"}, 6},
		{"times_json", "silent", []string{"--times", "2", "--json"}, 0},
		{"times_save", "silent", []string{"--times", "2", "--save", "x.log"}, 2},
		{"times_zero", "silent", []string{"--times", "0"}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("KX_TEST_HELPER", c.mode)
			dir, tmp := t.TempDir(), t.TempDir()
			t.Setenv("TMPDIR", tmp) // TMP is what Windows reads
			t.Setenv("TMP", tmp)
			args := append(append([]string{"run"}, c.args...), "--", os.Args[0])
			o := testutil.Exec(t, reg, dir, args...)
			if o.Code != c.code {
				t.Errorf("exit %d, want %d", o.Code, c.code)
			}
			out := mask(testutil.Transcript(args, o))
			out = regexp.MustCompile(`(median|fastest|slowest) [\d.]+m?s`).ReplaceAllString(out, "$1 $$DUR")
			out = regexp.MustCompile(`"(\w+_ms)":(\[[^]]*\]|[\d.]+)`).ReplaceAllString(out, `"$1":T`)
			testutil.Golden(t, c.name, out)
			logs, _ := filepath.Glob(filepath.Join(tmp, "kx-runs", "*"))
			if want := strings.Count(out, "$LOG"); len(logs) != want {
				t.Errorf("%d logs left, %d named in the output", len(logs), want)
			}
		})
	}
}
