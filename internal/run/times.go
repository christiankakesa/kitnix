// SPDX-License-Identifier: Apache-2.0

package run

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
)

const maxTimes = 1000

// Series is the result of run --times.
type Series struct {
	Runs      int            `json:"runs"`  // runs done: fewer than asked after a timeout
	Exits     map[string]int `json:"exits"` // how many runs per exit code
	TimedOut  bool           `json:"timed_out"`
	MedianMS  float64        `json:"median_ms"`
	MinMS     float64        `json:"min_ms"`
	MaxMS     float64        `json:"max_ms"`
	Durations []float64      `json:"durations_ms"` // in run order
	ShownRun  int            `json:"shown_run"`
	Shown     *Outcome       `json:"shown"`             // the first failed run, else the last
	Stopped   string         `json:"stopped,omitempty"` // why the run after these was not done, if the series ended there
}

// repeat runs the program times times, one after the other, and reports how
// long it took. The first timeout ends the series, and so do the end of the call and a program
// that does not start any more: the runs that were done are reported all the same.
func repeat(ctx context.Context, in *core.Input, o Options, okCode func(int) bool, times int) (*core.Result, error) {
	s := Series{Exits: map[string]int{}}
	var took []time.Duration
	var codes []int // in the order seen
	failed := false
	var stop *core.Error // what ended the series in the run that is not counted
	for s.Runs < times && !s.TimedOut {
		out, err := Run(ctx, o)
		if over := ctx.Err(); over != nil && (err != nil || out.killed && !out.TimedOut) {
			// This run was ended with the call, and says nothing about the program. One that ended by
			// itself counts, also if the call was over while its output was awaited.
			if err == nil && out.Log != "" {
				_ = o.Gate.Remove(out.Log)
			}
			err = callOver(over)
		}
		if err != nil {
			if s.Runs == 0 {
				return nil, err
			}
			stop = core.AsError(err)
			break
		}
		s.Runs++
		s.TimedOut = out.TimedOut
		if !out.TimedOut {
			took = append(took, out.Duration)
			s.Durations = append(s.Durations, millis(out.Duration))
			code := strconv.Itoa(out.Exit)
			if s.Exits[code] == 0 {
				codes = append(codes, out.Exit)
			}
			s.Exits[code]++
		}
		drop := out
		if !failed {
			drop, s.Shown, s.ShownRun = s.Shown, out, s.Runs
		}
		if drop != nil && drop.Log != "" {
			_ = o.Gate.Remove(drop.Log) // only the shown run's log is named in the output
		}
		failed = failed || out.TimedOut || !okCode(out.Exit)
	}

	res := show(in, o, okCode, s.Shown)
	head := plural(s.Runs)
	if len(took) > 0 {
		sorted := slices.Sorted(slices.Values(took))
		n := len(sorted)
		median := (sorted[(n-1)/2] + sorted[n/2]) / 2
		s.MedianMS, s.MinMS, s.MaxMS = millis(median), millis(sorted[0]), millis(sorted[n-1])
		head += fmt.Sprintf(": median %s, fastest %s, slowest %s", precise(median), precise(sorted[0]), precise(sorted[n-1]))
	}
	slices.Sort(codes)
	var exits []string
	for _, c := range codes {
		exits = append(exits, fmt.Sprintf("exit %d: %d", c, s.Exits[strconv.Itoa(c)]))
	}
	switch {
	case len(codes) == 1 && !s.TimedOut:
		head += fmt.Sprintf(", all exit %d", codes[0])
	case len(codes) > 0:
		head += " (" + strings.Join(exits, ", ") + ")"
	}
	if s.TimedOut {
		head += fmt.Sprintf("; stopped at the timeout of run %d of %d", s.Runs, times)
	}
	if stop != nil {
		s.Stopped, s.TimedOut = stop.Msg, stop.Code == core.ExitTimeout
		head += fmt.Sprintf("; stopped at run %d of %d", s.Runs+1, times)
		res.Footer = append(res.Footer, fmt.Sprintf("run %d: %s", s.Runs+1, stop.Msg))
		if stop.Next != "" {
			res.Footer = append(res.Footer, "next: "+stop.Next)
		}
		if res.Exit == core.ExitOK {
			res.Exit = stop.Code
		}
	}
	label := fmt.Sprintf("run %d", s.ShownRun)
	if failed {
		label = fmt.Sprintf("first failure, run %d", s.ShownRun)
	}
	res.Lines[0] = label + ": " + res.Lines[0]
	res.Lines = append([]string{head}, res.Lines...)
	res.Data = s
	res.Truncated = res.Truncated || s.TimedOut || stop != nil // it need not be the run that is shown
	return res, nil
}

// callOver says why the call has ended.
func callOver(why error) *core.Error {
	if errors.Is(why, context.DeadlineExceeded) {
		return core.Errf(core.ExitTimeout, "", "the time for this call was over")
	}
	return core.Errf(core.ExitFailed, "", "stopped before the end")
}

func plural(runs int) string {
	if runs == 1 {
		return "1 run"
	}
	return strconv.Itoa(runs) + " runs"
}

func millis(d time.Duration) float64 {
	return float64(d.Round(10*time.Microsecond)) / float64(time.Millisecond)
}

// precise is FormatDuration with the digits needed to compare timings.
func precise(d time.Duration) string {
	switch {
	case d < time.Second:
		return strconv.FormatFloat(d.Seconds()*1000, 'f', 1, 64) + "ms"
	case d < time.Minute:
		return strconv.FormatFloat(d.Seconds(), 'f', 2, 64) + "s"
	}
	return FormatDuration(d)
}
