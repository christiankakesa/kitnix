// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// variant is what the agent has besides its own tools.
type variant struct {
	name         string
	kx           bool   // on the PATH and over MCP
	instructions string // file copied to CLAUDE.md, relative to the repository; "" for none
}

var variants = []variant{
	{name: "none"},
	{name: "mcp", kx: true},
	{name: "kx", kx: true, instructions: "docs/agents/CLAUDE.md"},
}

// record is one run, a line of runs.jsonl.
type record struct {
	Task    string `json:"task"`
	Variant string `json:"variant"`
	Run     int    `json:"run"`
	OK      bool   `json:"ok"`
	Why     string `json:"why,omitempty"` // it is not ok

	Input      int     `json:"input_tokens"` // neither read from nor written to the cache
	CacheWrite int     `json:"cache_write_tokens"`
	CacheRead  int     `json:"cache_read_tokens"`
	Output     int     `json:"output_tokens"`
	Turns      int     `json:"turns"`
	Seconds    float64 `json:"seconds"`
	Retries    int     `json:"retries,omitempty"` // of API calls; they add to the time
	USD        float64 `json:"usd"`

	Tools  map[string]int `json:"tools"`    // calls by tool
	KXUsed int            `json:"kx_calls"` // as an MCP tool or in a shell command
	Model  string         `json:"model"`
	Claude string         `json:"claude"`
	KX     string         `json:"kx"`
}

func (r record) tokens() int { return r.Input + r.CacheWrite + r.CacheRead + r.Output }

func okText(r record) string {
	if r.OK {
		return "ok"
	}
	return "wrong"
}

// one does a run in new folders, which it removes, and checks the result. The
// transcript goes to log. An error is one of the harness: a run that fails is
// a record with OK false.
func one(ctx context.Context, o options, t task, v variant, log string) (record, error) {
	tmp, err := os.MkdirTemp("", "agent-bench-")
	if err != nil {
		return record{}, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	work := filepath.Join(tmp, "work")
	if err := os.Mkdir(work, 0o755); err != nil {
		return record{}, err
	}
	if err := t.setup(ctx, work); err != nil {
		return record{}, fmt.Errorf("setup: %w", err)
	}
	cmd, cancel, err := command(ctx, o, v, tmp, work)
	if err != nil {
		return record{}, err
	}
	defer cancel()
	cmd.Stdin = strings.NewReader(t.prompt)
	start := time.Now()
	out, runErr := cmd.Output()
	took := time.Since(start)
	if err := os.WriteFile(log, out, 0o644); err != nil {
		return record{}, err
	}
	if ctx.Err() != nil {
		return record{}, ctx.Err()
	}
	p, err := parse(out)
	r := p.record
	r.Task, r.Variant, r.Seconds = t.name, v.name, took.Seconds()
	if err != nil { // killed at the timeout, or never started
		if runErr == nil {
			return r, err
		}
		r.USD = o.runUSD // not known: count the most it can be
		r.Why = fmt.Sprintf("%v (%v), cost not known", err, runErr)
		var ee *exec.ExitError
		if errors.As(runErr, &ee) && len(ee.Stderr) > 0 {
			r.Why += ": " + strings.TrimSpace(string(ee.Stderr))
		}
		return r, nil
	}
	if p.apiError != "" {
		return r, errors.New(p.apiError) // the next runs would fail too
	}
	if v.kx && !p.kxServer {
		return r, fmt.Errorf("the kx MCP server did not connect; see %s", log)
	}
	if r.Why == "" {
		if err := t.check(ctx, work); err != nil {
			r.Why = err.Error()
		}
	}
	r.OK = r.Why == ""
	return r, nil
}

// command prepares Claude Code for one run in work. It starts from an empty
// home folder, so that nothing of the user's own setup (instruction files, MCP
// servers, settings, memory, shell profile) reaches the agent, and finds a kx
// only when the variant has one.
func command(ctx context.Context, o options, v variant, tmp, work string) (*exec.Cmd, context.CancelFunc, error) {
	home, bin := filepath.Join(tmp, "home"), filepath.Join(tmp, "bin")
	for _, d := range []string{home, bin} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return nil, nil, err
		}
	}
	args := []string{
		"-p", "--model", o.model, "--effort", o.effort, "--output-format", "stream-json", "--verbose", "--no-session-persistence",
		"--setting-sources", "project", "--strict-mcp-config", "--max-budget-usd", fmt.Sprint(o.runUSD),
		"--disallowedTools", "WebFetch,WebSearch",
		"--allowedTools", "Bash,Read,Edit,Write,Glob,Grep,mcp__kx",
	}
	path := withoutKX(os.Getenv("PATH"))
	if v.instructions != "" {
		b, err := os.ReadFile(filepath.Join(o.root, filepath.FromSlash(v.instructions)))
		if err != nil {
			return nil, nil, err
		}
		if err := os.WriteFile(filepath.Join(work, "CLAUDE.md"), b, 0o644); err != nil {
			return nil, nil, err
		}
	}
	if v.kx {
		kx := filepath.Join(bin, "kx")
		if runtime.GOOS == "windows" {
			kx += ".exe"
		}
		b, err := os.ReadFile(o.kx)
		if err != nil {
			return nil, nil, err
		}
		if err := os.WriteFile(kx, b, 0o755); err != nil {
			return nil, nil, err
		}
		path = bin + string(os.PathListSeparator) + path
		mcp, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"kx": map[string]any{"command": kx, "args": []string{"mcp"}}}})
		if err != nil {
			return nil, nil, err
		}
		args = append(args, "--mcp-config", string(mcp))
	}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	name, args := sandbox(o, args, tmp, work)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = work
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(cleanEnv(os.Environ()), "PATH="+path, "PWD="+work, "HOME="+home, "USERPROFILE="+home, "GOCACHE="+goCache(ctx), "PYTHONUSERBASE="+pythonBase(ctx),
		"DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "CLAUDE_CODE_MAX_RETRIES=4")
	cmd.Env = append(cmd.Env, o.env...)
	return cmd, cancel, nil
}

// sandbox gives the agent a /tmp of its own, where bwrap is installed (Linux).
// Agents write there whatever TMPDIR says, and a run that finds the files of an
// earlier one is slowed down by them, or helped. It also hides this repository,
// which has the answers, and the user's transcripts, which can have them.
func sandbox(o options, args []string, tmp, work string) (string, []string) {
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return o.claude, args
	}
	box := []string{"--dev-bind", "/", "/", "--tmpfs", o.root}
	if home, err := os.UserHomeDir(); err == nil {
		if dir := filepath.Join(home, ".claude", "projects"); isDir(dir) {
			box = append(box, "--tmpfs", dir)
		}
	}
	box = append(box, "--tmpfs", "/tmp", "--bind", tmp, tmp, "--chdir", work, "--die-with-parent", "--", o.claude)
	return bwrap, append(box, args...)
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// goCache keeps the user's build cache: without it, the first go test of each
// run would compile the standard library.
func goCache(ctx context.Context) string { return output(ctx, "go", "env", "GOCACHE") }

// pythonBase keeps the user's Python packages: an agent without kx may use
// them, and taking them away would make kx look better than it is.
func pythonBase(ctx context.Context) string {
	return output(ctx, "python3", "-c", "import site; print(site.getuserbase())")
}

// output is what a program prints, or "" when it is missing or fails.
func output(ctx context.Context, name string, args ...string) string {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// withoutKX leaves out the folders of a PATH that hold a kx.
func withoutKX(path string) string {
	var keep []string
	for _, d := range filepath.SplitList(path) {
		has := false
		for _, name := range []string{"kx", "kx.exe"} {
			if _, err := os.Stat(filepath.Join(d, name)); err == nil {
				has = true
			}
		}
		if !has {
			keep = append(keep, d)
		}
	}
	return strings.Join(keep, string(os.PathListSeparator))
}

// cleanEnv leaves out what another Claude Code session or a kx setup put into
// the environment. What signs in stays.
func cleanEnv(env []string) []string {
	var keep []string
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		switch {
		case name == "CLAUDE_CODE_OAUTH_TOKEN":
		case strings.HasPrefix(name, "CLAUDE"), strings.HasPrefix(name, "KX_"), name == "PATH", name == "Path", name == "PWD", name == "OLDPWD", name == "HOME", name == "USERPROFILE", name == "GOCACHE", name == "PYTHONUSERBASE", name == "BASH_ENV":
			continue
		}
		keep = append(keep, e)
	}
	return keep
}

type parsed struct {
	record
	kxServer bool   // the MCP server of kx is connected
	apiError string // the service refused or failed: not the agent's fault
}

// parse reads the stream-json output of Claude Code. Without a final result it
// fails.
func parse(out []byte) (parsed, error) {
	p := parsed{record: record{Tools: map[string]int{}}}
	done := false
	for line := range bytes.Lines(out) {
		var e struct {
			Type    string `json:"type"`
			Subtype string `json:"subtype"`
			// system, init
			Model   string `json:"model"`
			Version string `json:"claude_code_version"`
			Servers []struct {
				Name   string `json:"name"`
				Status string `json:"status"`
			} `json:"mcp_servers"`
			// assistant
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
			// result
			IsError bool    `json:"is_error"`
			Result  string  `json:"result"`
			Turns   int     `json:"num_turns"`
			USD     float64 `json:"total_cost_usd"`
			Models  map[string]struct {
				Input      int `json:"inputTokens"`
				Output     int `json:"outputTokens"`
				CacheRead  int `json:"cacheReadInputTokens"`
				CacheWrite int `json:"cacheCreationInputTokens"`
			} `json:"modelUsage"`
		}
		if err := json.Unmarshal(line, &e); err != nil {
			continue // a line cut off when the program was stopped
		}
		switch e.Type {
		case "system":
			if e.Subtype == "api_retry" {
				p.Retries++
			}
			if e.Subtype != "init" {
				continue
			}
			p.Model, p.Claude = e.Model, e.Version
			for _, s := range e.Servers {
				p.kxServer = p.kxServer || s.Name == "kx" && s.Status == "connected"
			}
		case "assistant":
			var blocks []struct {
				Type  string `json:"type"`
				Name  string `json:"name"`
				Input struct {
					Command string `json:"command"`
				} `json:"input"`
			}
			if json.Unmarshal(e.Message.Content, &blocks) != nil {
				continue
			}
			for _, b := range blocks {
				if b.Type != "tool_use" {
					continue
				}
				p.Tools[b.Name]++
				if strings.HasPrefix(b.Name, "mcp__kx__") || usesKX(b.Input.Command) {
					p.KXUsed++
				}
			}
		case "result":
			done = true
			p.Turns, p.USD = e.Turns, e.USD
			for _, m := range e.Models { // the main model and any helper
				p.Input += m.Input
				p.Output += m.Output
				p.CacheRead += m.CacheRead
				p.CacheWrite += m.CacheWrite
			}
			switch {
			case e.IsError && e.Subtype == "success":
				p.apiError = e.Result
			case e.IsError || e.Subtype != "success": // out of budget, for one
				p.Why = strings.TrimSpace("the agent ended with " + e.Subtype + ": " + e.Result)
			}
		}
	}
	if !done {
		return p, errors.New("no result from the agent")
	}
	return p, nil
}

// usesKX reports whether a shell command calls kx.
func usesKX(command string) bool {
	for _, w := range strings.FieldsFunc(command, func(r rune) bool { return strings.ContainsRune(" \t\n;|&()`", r) }) {
		if w == "kx" || strings.HasSuffix(w, "/kx") {
			return true
		}
	}
	return false
}
