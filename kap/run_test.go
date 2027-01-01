// SPDX-License-Identifier: Apache-2.0

package kap_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/kap"
	"github.com/christiankakesa/kitnix/kap/files"
	"github.com/christiankakesa/kitnix/kap/run"
)

// runBox has the tool run, and those for files.
func runBox(t testing.TB, o kap.Options) *kap.Box {
	t.Helper()
	b, err := kap.New(o, run.All(), files.All())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// cmd makes the arguments of run.
func cmd(t testing.TB, more map[string]any, words ...string) []byte {
	t.Helper()
	args := map[string]any{"cmd": words}
	for k, v := range more {
		args[k] = v
	}
	b, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// shows is a command that prints its environment.
func shows(t testing.TB) []string {
	t.Helper()
	name, more := "env", []string{}
	if runtime.GOOS == "windows" {
		name, more = "cmd", []string{"/c", "set"}
	}
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skip(err)
	}
	return append([]string{path}, more...)
}

// A program is never given more than what Options.Env has: a secret of the host is not in it, whatever
// the host gives or forgets to give. That it can look for one in /proc is in the documentation.
func TestRunKeepsSecrets(t *testing.T) {
	_, ws := workspace(t)
	t.Setenv("KAP_TEST_KEY", "hidden")
	t.Setenv("LANG", "xx_YY")
	secret := "HIDDEN_LANG=hidden"
	t.Setenv("HIDDEN_LANG", "hidden")
	env := func(o kap.Options) string {
		o.Dir, o.Check = ws, all
		res := runBox(t, o).Do(t.Context(), "run", cmd(t, nil, shows(t)...))
		if res.Exit != 0 {
			t.Errorf("exit %d: %s", res.Exit, res.Text)
		}
		return res.Text
	}
	for name, tt := range map[string]struct {
		env  []string
		want []string
	}{
		"nil":          {nil, []string{"LANG=xx_YY"}},
		"empty":        {[]string{}, nil},
		"own":          {[]string{"KAP_TEST_OWN=1"}, []string{"KAP_TEST_OWN=1"}},
		"default_more": {append(kap.DefaultEnv(), "KAP_TEST_OWN=1"), []string{"LANG=xx_YY", "KAP_TEST_OWN=1"}},
	} {
		got := env(kap.Options{Env: tt.env})
		if strings.Contains(got, "hidden") {
			t.Errorf("%s: a secret of the host is in\n%s", name, got)
		}
		for _, w := range tt.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %s in\n%s", name, w, got)
			}
		}
		if name != "nil" && name != "default_more" && strings.Contains(got, "xx_YY") {
			t.Errorf("%s: more than what was given:\n%s", name, got)
		}
	}
	if got := env(kap.Options{Env: []string{secret}}); !strings.Contains(got, secret) {
		t.Errorf("what the host gives is not there:\n%s", got)
	}

	// The list is the host's own: what it does with it later has no effect, and neither has the process.
	mine := []string{"KAP_TEST_OWN=1"}
	b := runBox(t, kap.Options{Dir: ws, Check: all, Env: mine})
	mine[0] = "KAP_TEST_OWN=2"
	if res := b.Do(t.Context(), "run", cmd(t, nil, shows(t)...)); !strings.Contains(res.Text, "KAP_TEST_OWN=1") {
		t.Errorf("the list has changed after New:\n%s", res.Text)
	}

	if runtime.GOOS == "windows" {
		return // it needs some of them itself
	}
	for _, kv := range kap.DefaultEnv() {
		name, _, _ := strings.Cut(kv, "=")
		t.Setenv(name, "") // which puts it back at the end
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	if d := kap.DefaultEnv(); d == nil || len(d) != 0 {
		t.Errorf("DefaultEnv without any of them: %#v", d)
	}
	if got := env(kap.Options{}); strings.Contains(got, "hidden") {
		t.Errorf("a process without any of them: a secret is in\n%s", got)
	}
}

// With nothing but DefaultEnv, ordinary programs work.
func TestDefaultEnvIsEnough(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip(err)
	}
	_, ws := workspace(t)
	b := runBox(t, kap.Options{Dir: ws, Check: all})
	if err := os.WriteFile(filepath.Join(ws, "go.mod"), []byte("module a\n\ngo 1.24\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := b.Do(t.Context(), "run", cmd(t, map[string]any{"timeout": "5m"}, "go", "vet", "./...")); res.Exit != 0 {
		t.Errorf("go vet: exit %d\n%s", res.Exit, res.Text)
	}
	if res := b.Do(t.Context(), "run", cmd(t, map[string]any{"shell": true}, "echo one&& echo two")); res.Exit != 0 || !strings.Contains(res.Text, "one\ntwo\n") {
		t.Errorf("shell: exit %d\n%s", res.Exit, res.Text)
	}
}

// What the Check is told of a program. If it refuses, nothing is started.
func TestRunCheck(t *testing.T) {
	t.Parallel()
	root, ws := workspace(t)
	bin := filepath.Join(root, "bin")
	ext, text := "", "#!/bin/sh\necho x > \"$1\"\n"
	if runtime.GOOS == "windows" {
		ext, text = ".bat", "@echo x > %1\r\n"
	}
	for _, p := range []string{filepath.Join(bin, "tool"+ext), filepath.Join(ws, "own"+ext)} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(text), 0o755)); err != nil { //nolint:gosec // it has to be started
			t.Fatal(err)
		}
	}
	env := append(kap.DefaultEnv(), "PATH="+bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
	shell, script := "sh", "-c"
	if runtime.GOOS == "windows" {
		shell, script = "cmd", "/C"
	}
	for name, tt := range map[string]struct {
		more  map[string]any
		words []string
		want  []string // kind, target from the root, inside, and the arguments
	}{
		"of_the_path":    {nil, []string{"tool", "made"}, []string{"run bin/tool" + ext + " [made]"}},
		"in_the_folder":  {nil, []string{"./own" + ext, "made"}, []string{"run ws/own" + ext + " inside [made]"}},
		"without_a_dot":  {nil, []string{"own" + ext, "made"}, []string{"run  [made]"}},
		"missing":        {nil, []string{"kx-no-such-program"}, []string{"run  []"}},
		"elsewhere":      {map[string]any{"cwd": "../out"}, []string{"tool", "made"}, []string{"run bin/tool" + ext + " [made]", "read out"}},
		"from_elsewhere": {map[string]any{"cwd": "../bin"}, []string{"./tool" + ext, "made"}, []string{"run bin/tool" + ext + " [made]", "read bin"}},
		"save":           {map[string]any{"save": "../out/log.txt"}, []string{"tool", "made"}, []string{"run bin/tool" + ext + " [made]", "write out/log.txt"}},
		"shell":          {map[string]any{"shell": true}, []string{"tool", "made"}, []string{"run SHELL [" + script + " tool made]"}},
	} {
		before := contents(t, root)
		var got []kap.Access
		b := runBox(t, kap.Options{Dir: ws, Env: env, Check: func(_ context.Context, c kap.Call) error {
			got = c.Access
			return errors.New("ask the person first")
		}})
		if res := b.Do(t.Context(), "run", cmd(t, tt.more, tt.words...)); res.Exit != 4 || res.Text != "error: ask the person first\n" {
			t.Errorf("%s: exit %d, %s", name, res.Exit, res.Text)
		}
		if after := contents(t, root); after != before {
			t.Errorf("%s: a refused call changed files:\n%s", name, after)
		}
		var list []string
		for _, a := range got {
			target := a.Target
			if rel, err := filepath.Rel(root, target); err == nil {
				target = filepath.ToSlash(rel)
			}
			s := string(a.Kind) + " " + target
			if slices.Contains(tt.want, "run SHELL ["+strings.Join(a.Args, " ")+"]") && strings.Contains(strings.ToLower(filepath.Base(a.Target)), shell) {
				s = "run SHELL"
			}
			if a.Inside {
				s += " inside"
			}
			if a.Kind == kap.Run {
				s += fmt.Sprint(" ", a.Args)
			}
			list = append(list, s)
		}
		if !slices.Equal(list, tt.want) {
			t.Errorf("%s: told %q, want %q", name, list, tt.want)
		}
	}

	// A host that gives no check has a run that starts nothing.
	res := runBox(t, kap.Options{Dir: ws, Env: env}).Do(t.Context(), "run", cmd(t, nil, "tool", "made"))
	if want := "error: this program does not allow run to start programs: tool\n"; res.Exit != 4 || res.Text != want {
		t.Errorf("without a check: exit %d, %q", res.Exit, res.Text)
	}

	// The arguments that the Check got are a copy: it cannot change what is started.
	b := runBox(t, kap.Options{Dir: ws, Env: env, Check: func(_ context.Context, c kap.Call) error {
		c.Access[0].Args[0] = "other"
		return nil
	}})
	if res := b.Do(t.Context(), "run", cmd(t, nil, "tool", "made")); res.Exit != 0 {
		t.Errorf("exit %d: %s", res.Exit, res.Text)
	}
	if _, err := os.Stat(filepath.Join(ws, "made")); err != nil {
		t.Error("the program did not get what the call has:", err)
	}
}

// A program that is not there is not inside of anything, also if the host itself works in the
// folder of the calls.
func TestMissingIsNotInside(t *testing.T) {
	_, ws := workspace(t)
	t.Chdir(ws)
	b := runBox(t, kap.Options{Dir: ws, Check: func(_ context.Context, c kap.Call) error {
		if a := c.Access[0]; a.Inside || a.Target != "" {
			t.Errorf("told %+v", a)
		}
		return nil
	}})
	if res := b.Do(t.Context(), "run", cmd(t, nil, "kx-no-such-program")); res.Exit != 3 {
		t.Errorf("exit %d, %s", res.Exit, res.Text)
	}
}

// logHint is the next step of a long output.
var logHint = regexp.MustCompile(`next: kx read (.+) --lines (\d+:\d+)`)

// The log of a long output can be read by the Box that wrote it, and only that.
func TestLogs(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the paths of a hint are quoted there; gate has a test for the logs")
	}
	root, ws := workspace(t)
	inside := func(_ context.Context, c kap.Call) error {
		for _, a := range c.Access {
			if a.Kind != kap.Run && !a.Inside {
				return fmt.Errorf("%s is not inside", a.Given)
			}
		}
		return nil
	}
	for name, o := range map[string]kap.Options{
		"temporary folder": {Env: append(kap.DefaultEnv(), "TMPDIR="+filepath.Join(root, "out"))},
		"LogDir":           {LogDir: filepath.Join(root, "out")},
	} {
		o.Dir, o.Check = ws, inside
		b := runBox(t, o)
		long := b.Do(t.Context(), "run", cmd(t, map[string]any{"shell": true, "limit": 20}, `i=0; while [ $i -lt 300 ]; do i=$((i+1)); echo "line $i"; done`))
		hint := logHint.FindStringSubmatch(long.Text)
		if hint == nil {
			t.Fatalf("%s: exit %d, no hint in\n%s", name, long.Exit, long.Text)
		}
		log := hint[1]
		if dir := filepath.Dir(log); dir != filepath.Join(root, "out") && filepath.Dir(dir) != filepath.Join(root, "out") {
			t.Errorf("%s: the log is %s", name, log)
		}
		read := func(b *kap.Box, tool, args string) kap.Result {
			return b.Do(t.Context(), tool, []byte(strings.ReplaceAll(args, "LOG", log)))
		}
		if res := read(b, "read", `{"file": "LOG", "lines": "`+hint[2]+`"}`); res.Exit != 0 || !strings.Contains(res.Text, "line 24\n") {
			t.Errorf("%s: read as the hint says: exit %d\n%s", name, res.Exit, res.Text)
		}
		if res := read(b, "search", `{"pattern": "line 277", "path": "LOG"}`); res.Exit != 0 {
			t.Errorf("%s: search in the log: exit %d\n%s", name, res.Exit, res.Text)
		}
		beside := filepath.Join(filepath.Dir(log), "run-20270101-000000-1.log")
		if err := os.WriteFile(beside, []byte("secret\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		for what, res := range map[string]kap.Result{
			"another Box":              read(runBox(t, o), "read", `{"file": "LOG"}`),
			"a file beside it":         b.Do(t.Context(), "read", []byte(`{"file": "`+beside+`"}`)),
			"its folder":               b.Do(t.Context(), "tree", []byte(`{"path": "`+filepath.Dir(log)+`"}`)),
			"to change it":             read(b, "edit", `{"file": "LOG", "old": "line 277", "new": "x"}`),
			"a path that goes through": read(b, "read", `{"file": "LOG/../`+filepath.Base(beside)+`"}`),
		} {
			if res.Exit != 4 || !strings.Contains(res.Text, "is not inside") {
				t.Errorf("%s, %s: exit %d\n%s", name, what, res.Exit, res.Text)
			}
		}
		if err := errors.Join(os.Remove(log), os.Symlink(filepath.Join(root, "out", "secret.txt"), log)); err != nil {
			t.Fatal(err)
		}
		if res := read(b, "read", `{"file": "LOG"}`); res.Exit != 4 {
			t.Errorf("%s: a link in the place of the log: exit %d\n%s", name, res.Exit, res.Text)
		}
	}
}

// The end of a call is the end of all that it has started. The time limit of a program does not
// begin while somebody is asked.
func TestRunStops(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("uses sh; package gate has a test for Windows")
	}
	_, ws := workspace(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(ws, "started")); err == nil {
				cancel()
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	b := runBox(t, kap.Options{Dir: ws, Check: all})
	began := time.Now()
	_, err := b.Data(ctx, "run", cmd(t, map[string]any{"shell": true}, "(sleep 2; echo x > left) & echo x > started; sleep 20"))
	var e *kap.Error
	if !errors.As(err, &e) || e.Exit != 7 || !errors.Is(err, context.Canceled) || time.Since(began) > 10*time.Second {
		t.Errorf("after %s: %+v", time.Since(began), err)
	}
	slow := runBox(t, kap.Options{Dir: ws, Check: func(context.Context, kap.Call) error { time.Sleep(2500 * time.Millisecond); return nil }})
	if res := slow.Do(t.Context(), "run", cmd(t, map[string]any{"timeout": "2s"}, "true")); res.Exit != 0 {
		t.Errorf("the time limit ran while somebody was asked: exit %d, %s", res.Exit, res.Text)
	}
	if _, err := os.Stat(filepath.Join(ws, "left")); err == nil {
		t.Error("what the program had started went on")
	}
}

// Calls can run at the same time, also those that leave a log.
func TestRunsAtOnce(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	b := runBox(t, kap.Options{Dir: ws, Check: all, LogDir: t.TempDir()})
	words := cmd(t, map[string]any{"limit": 4}, shows(t)...)
	var calls sync.WaitGroup
	for range 12 {
		calls.Go(func() {
			if _, err := b.Data(t.Context(), "run", words); err != nil {
				t.Error(err)
			}
		})
	}
	calls.Wait()
}
