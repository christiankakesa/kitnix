// SPDX-License-Identifier: Apache-2.0

// Command agent measures what kx changes for a coding agent: the same tasks,
// done by Claude Code without kx, with kx and its full instructions, and with
// shorter ones. For each run it records tokens, turns, time, cost and whether
// a script finds the result right. See README.md in this folder.
//
//	go run ./bench/agent                       # the plan; starts nothing
//	go run ./bench/agent -check                # what each variant is sent; free
//	go run ./bench/agent -paid -max-usd 20     # the runs; costs money
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
)

type options struct {
	claude, kx    string
	model, effort string
	runUSD        float64
	timeout       time.Duration
	root          string   // of this repository
	env           []string // for the agent, after all others
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	var o options
	flag.StringVar(&o.claude, "claude", "claude", "Claude Code program")
	flag.StringVar(&o.kx, "kx", "./kx", "kx binary to measure")
	flag.StringVar(&o.model, "model", "claude-opus-5-6", "model, by its full name")
	flag.StringVar(&o.effort, "effort", "medium", "effort level of the model")
	flag.Float64Var(&o.runUSD, "run-usd", 2, "most that one run may cost")
	flag.DurationVar(&o.timeout, "timeout", 10*time.Minute, "most that one run may take")
	n := flag.Int("n", 3, "runs of each task and variant")
	only := flag.String("tasks", "", "comma-separated task names (default all)")
	which := flag.String("variants", "", "comma-separated variant names (default all)")
	check := flag.Bool("check", false, "run each variant and each task once against a fake API on this machine, and show what the agent is sent")
	paid := flag.Bool("paid", false, "start the runs, with your API key or login")
	maxUSD := flag.Float64("max-usd", 0, "with -paid: start no further run once this much is spent")
	out := flag.String("o", "", "results folder (default bench/results/agent-<time>)")
	report := flag.String("report", "", "only print the table of this results folder")
	flag.Parse()

	if *report != "" {
		rs, err := readRecords(filepath.Join(*report, "runs.jsonl"))
		if err != nil {
			return err
		}
		fmt.Print(table(rs))
		return nil
	}
	var err error
	if o.root, err = os.Getwd(); err != nil {
		return err
	}
	if o.claude, err = exec.LookPath(o.claude); err != nil {
		return err
	}
	if o.kx, err = filepath.Abs(o.kx); err != nil {
		return err
	}
	if _, err := os.Stat(o.kx); err != nil {
		return fmt.Errorf("%w (make build, or give -kx)", err)
	}
	ts, err := pick(tasks, *only, func(t task) string { return t.name })
	if err != nil {
		return err
	}
	vs, err := pick(variants, *which, func(v variant) string { return v.name })
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if *check {
		return checkAll(ctx, o, ts, vs)
	}
	total := len(ts) * len(vs) * *n
	fmt.Printf("%d runs: %d tasks × %d variants × %d, with %s at %s effort\n", total, len(ts), len(vs), *n, o.model, o.effort)
	if !*paid {
		fmt.Printf("nothing started. At most $%.0f with -run-usd %g; add -paid -max-usd N to start\n", float64(total)*o.runUSD, o.runUSD)
		return nil
	}
	if _, err := exec.LookPath("bwrap"); err != nil {
		return fmt.Errorf("the runs would share /tmp and find the files of each other: install bubblewrap (bwrap), on Linux")
	}
	if *maxUSD <= 0 {
		return fmt.Errorf("-paid needs -max-usd, the most to spend")
	}
	dir := *out
	if dir == "" {
		dir = filepath.Join(o.root, "bench", "results", "agent-"+time.Now().Format("20060102-150405"))
	}
	return runAll(ctx, o, ts, vs, *n, *maxUSD, dir)
}

// runAll does one run of every task and variant before the second of any, so
// that a slow hour or an early stop touches all of them alike.
func runAll(ctx context.Context, o options, ts []task, vs []variant, n int, maxUSD float64, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "runs.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	kxVersion, err := exec.CommandContext(ctx, o.kx, "--version").Output()
	if err != nil {
		return fmt.Errorf("%s --version: %w", o.kx, err)
	}
	var all []record
	spent := 0.0
loop:
	for i := range n {
		for j, t := range ts {
			for k := range vs {
				v := vs[(i+j+k)%len(vs)] // each goes first in turn: the first may pay for the cache of the others
				if ctx.Err() != nil {
					break loop
				}
				if spent+o.runUSD > maxUSD {
					fmt.Printf("stopped: $%.2f spent, and the next run could pass -max-usd %g\n", spent, maxUSD)
					break loop
				}
				name := fmt.Sprintf("%s-%s-%d", t.name, v.name, i+1)
				r, runErr := one(ctx, o, t, v, filepath.Join(dir, name+".jsonl"))
				r.Run, r.KX = i+1, strings.TrimSpace(string(kxVersion))
				if runErr != nil { // of the harness or the API, not of the agent
					fmt.Printf("%s stopped the runs, after $%.2f in all; the others are in %s\n", name, spent+r.USD, dir)
					return fmt.Errorf("%s: %w", name, runErr)
				}
				spent += r.USD
				b, err := json.Marshal(r)
				if err != nil {
					return err
				}
				if _, err := f.Write(append(b, '\n')); err != nil {
					return err
				}
				all = append(all, r)
				fmt.Printf("%-24s %-5s %3d turns  %7d tokens  $%.3f  %s\n", name, okText(r), r.Turns, r.tokens(), r.USD, r.Why)
			}
		}
	}
	fmt.Printf("\n%s\n%s\n", table(all), dir)
	return f.Sync()
}

// pick returns the items named in list, in their own order; all when it is "".
func pick[T any](items []T, list string, name func(T) string) ([]T, error) {
	if list == "" {
		return items, nil
	}
	want := map[string]bool{}
	for _, s := range strings.Split(list, ",") {
		want[strings.TrimSpace(s)] = true
	}
	var out []T
	var known []string
	for _, it := range items {
		known = append(known, name(it))
		if want[name(it)] {
			out = append(out, it)
			delete(want, name(it))
		}
	}
	for s := range want {
		return nil, fmt.Errorf("no %q: there is %s", s, strings.Join(known, ", "))
	}
	return out, nil
}
