// SPDX-License-Identifier: Apache-2.0

// Package doctor implements `kx doctor`: the status of the external tools kx uses.
package doctor

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
)

// Command returns the `kx doctor` command.
func Command() *core.Command {
	return &core.Command{
		Name:    "doctor",
		Summary: "status of external tools (ffmpeg, ffprobe, whisper.cpp)",
		Args:    []core.Arg{{Name: "tool", Usage: "check only these tools; exit 5 if one is missing", Variadic: true}},
		Flags: []core.Flag{
			{Name: "install", Kind: core.String, Usage: "ffmpeg: download a pinned static build of ffmpeg and ffprobe into ~/.kx/bin", Values: []string{"ffmpeg"}},
			{Name: "yes", Kind: core.Bool, Usage: "with --install: really download (without it, only show what would be)"},
		},
		Examples: []string{"kx doctor", "kx doctor ffmpeg", "kx doctor --install ffmpeg"},
		NoPaging: true,
		Run:      run,
	}
}

// Status of one tool.
type Status struct {
	Name    string `json:"name"`
	Found   bool   `json:"found"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
	Problem string `json:"problem,omitempty"`
	UsedBy  string `json:"used_by"`
	Install string `json:"install,omitempty"`
}

// Check inspects tools concurrently, keeping their order.
func Check(ctx context.Context, tools []exttool.Tool) []Status {
	out := make([]Status, len(tools))
	var wg sync.WaitGroup
	for i, t := range tools {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := Status{Name: t.Name, UsedBy: t.UsedBy}
			if crash := core.Guard("kx doctor", func() {
				p, err := exttool.Find(nil, t)
				if err != nil {
					s.Install = installHint(t)
					if !errors.Is(err, exttool.ErrNotFound) {
						s.Problem = err.Error()
					}
					if errors.Is(err, exttool.ErrBatch) {
						s.Install = exttool.Next(t, err)
					}
				} else {
					s.Found, s.Path, s.Version = true, p, exttool.Version(ctx, nil, t, p)
				}
			}); crash != nil {
				s.Problem = crash.Error()
			}
			out[i] = s
		}()
	}
	wg.Wait()
	return out
}

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	if in.IsSet("install") {
		return install(ctx, in)
	}
	if in.Bool("yes") {
		return nil, core.UsageErr("kx doctor --install ffmpeg --yes", "--yes only goes with --install")
	}
	tools := exttool.All
	if len(in.Args) > 0 {
		tools = nil
		for _, name := range in.Args {
			t, ok := lookup(name)
			if !ok {
				return nil, core.UsageErr("known tools: ffmpeg, ffprobe, whisper", "unknown tool %q", name)
			}
			tools = append(tools, t)
		}
	}
	st := Check(ctx, tools)
	res := &core.Result{Data: map[string]any{"kx": core.Version, "os": runtime.GOOS, "arch": runtime.GOARCH,
		"go": runtime.Version(), "bin_dir": exttool.BinDir(nil), "tools": st}}
	res.Lines = append(res.Lines, fmt.Sprintf("kx %s %s/%s %s", core.Version, runtime.GOOS, runtime.GOARCH, runtime.Version()))
	width := 0
	for _, s := range st {
		width = max(width, len(s.Name))
	}
	found := 0
	for _, s := range st {
		if s.Found {
			found++
			res.Lines = append(res.Lines, fmt.Sprintf("ok       %-*s  %s  %s", width, s.Name, s.Version, s.Path))
			continue
		}
		why := "not found"
		if s.Problem != "" {
			why = s.Problem
		}
		res.Lines = append(res.Lines, fmt.Sprintf("missing  %-*s  %s; needed by %s. next: %s", width, s.Name, why, s.UsedBy, s.Install))
	}
	res.Footer = []string{fmt.Sprintf("%d of %d tools found; lookup: $KX_<TOOL>, %s, PATH", found, len(st), exttool.BinDir(nil))}
	if len(in.Args) > 0 && found < len(st) {
		res.Exit = core.ExitToolMissing
	}
	return res, nil
}

func lookup(name string) (exttool.Tool, bool) {
	n := strings.ToLower(name)
	for _, t := range exttool.All {
		if n == t.Name || n == strings.TrimSuffix(t.Name, ".cpp") {
			return t, true
		}
		for _, b := range t.Bins {
			if n == b {
				return t, true
			}
		}
	}
	return exttool.Tool{}, false
}
