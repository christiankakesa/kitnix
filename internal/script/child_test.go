// SPDX-License-Identifier: Apache-2.0

package script_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/script"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// The test binary is its own child process, as kx is.
func TestMain(m *testing.M) {
	if script.Child(app.Registry()) {
		return
	}
	os.Exit(m.Run())
}

// A script that crashes ends its own process, not this one, and what it
// printed is shown.
func TestCrash(t *testing.T) {
	script.SetIsolated(true)
	defer script.SetIsolated(false)
	const wait = "; time.Sleep(20 * time.Second)"
	for name, c := range map[string]struct {
		code, want string
		exit       int
	}{
		"panic in a goroutine":  {`fmt.Println("before"); go func() { panic("boom") }()` + wait, "before\nerror: script crashed: boom (in a goroutine)\nnext: ", core.ExitFailed},
		"panic with an error":   {`go func() { panic(errors.New("boom")) }()` + wait, "script crashed: panic with a value of type error (in a goroutine)\nnext: ", core.ExitFailed},
		"error in a goroutine":  {`go func() { var a []int; _ = a[3] }()` + wait, "out of range (in a goroutine)", core.ExitFailed},
		"exit in a goroutine":   {`go func() { os.Exit(3) }()` + wait, "script called os.Exit(3)", core.ExitFailed},
		"exit 0 in a goroutine": {`fmt.Println("done"); go func() { os.Exit(0) }()` + wait, "done\n", core.ExitOK},
		"endless recursion": {"package main\nimport \"fmt\"\nfunc f(n int) int { return f(n+1) + 1 }\nfunc main() { fmt.Println(\"before\"); fmt.Println(f(0)) }",
			"before\nerror: script crashed: stack overflow\nnext: look for a recursion", core.ExitFailed},
	} {
		o := testutil.Exec(t, app.Registry(), t.TempDir(), "eval", "-t", "15s", c.code)
		if out := o.Stdout + o.Stderr; o.Code != c.exit || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d, want %d with %q:\n%s", name, o.Code, c.exit, c.want, out)
		}
	}
}

// When a script times out or the call is cancelled, what it runs ends too.
func TestStopsWhatItRuns(t *testing.T) {
	script.SetIsolated(true)
	defer script.SetIsolated(false)
	for name, timeout := range map[string]string{"timeout": "3s", "cancelled": "60s"} {
		dir := t.TempDir()
		mark := filepath.Join(dir, "alive")
		ctx, cancel := context.WithCancel(context.Background())
		if name == "cancelled" {
			time.AfterFunc(time.Second, cancel)
		}
		start := time.Now()
		code := `kx.Do("run", "--shell", "--", "while true; do echo x >> alive; sleep 0.05; done")`
		if os.PathSeparator == '\\' {
			code = `for { _ = os.WriteFile("alive", []byte(time.Now().String()), 0o644); time.Sleep(20 * time.Millisecond) }`
			t.Chdir(dir)
		}
		o := core.Exec(ctx, app.Registry(), []string{"eval", "-t", timeout, code}, core.Env{Dir: dir})
		cancel()
		if o.Code == core.ExitOK || time.Since(start) > 15*time.Second {
			t.Errorf("%s: exit %d after %s: %s%s", name, o.Code, time.Since(start), o.Stdout, o.Stderr)
		}
		before, err := os.ReadFile(mark)
		if err != nil {
			t.Fatalf("%s: it did not run: %v", name, err)
		}
		time.Sleep(300 * time.Millisecond)
		if after, err := os.ReadFile(mark); err != nil || string(after) != string(before) {
			t.Errorf("%s: it still runs (%v)", name, err)
		}
	}
}

// A tool that is slow to go leaves no temporary file: the script's process
// waits until kx has cleaned up.
func TestStoppedConversionLeavesNothing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts as ffmpeg and ffprobe")
	}
	script.SetIsolated(true)
	defer script.SetIsolated(false)
	tools, dir := t.TempDir(), t.TempDir()
	for name, sh := range map[string]string{
		// A wrapper: when it is killed, its own child lives on and holds the pipes.
		"ffmpeg": "#!/bin/sh\ncase \"$*\" in *-encoders*) echo ' A..... libmp3lame  MP3 '; exit;; esac\n" +
			"for out; do :; done\necho begun > \"$out\"\nsleep 6 &\nwait\n",
		"ffprobe": "#!/bin/sh\necho '{\"streams\":[{\"codec_type\":\"audio\",\"codec_name\":\"aac\",\"sample_rate\":\"8000\",\"channels\":1}],\"format\":{\"format_name\":\"mov\",\"duration\":\"60\"}}'\n",
	} {
		if err := os.WriteFile(filepath.Join(tools, name), []byte(sh), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("KX_FFMPEG", filepath.Join(tools, "ffmpeg"))
	t.Setenv("KX_FFPROBE", filepath.Join(tools, "ffprobe"))
	if err := os.WriteFile(filepath.Join(dir, "in.m4a"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	temps := func() []string {
		m, err := filepath.Glob(filepath.Join(dir, ".kx-*"))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan core.Outcome, 1)
	go func() {
		ended <- core.Exec(ctx, app.Registry(), []string{"eval", "-t", "60s", `kx.Do("video", "convert", "in.m4a", "-o", "out.mp3")`}, core.Env{Dir: dir})
	}()
	for end := time.Now().Add(20 * time.Second); len(temps()) == 0; time.Sleep(20 * time.Millisecond) {
		select {
		case o := <-ended:
			t.Fatalf("it ended early, exit %d: %s%s", o.Code, o.Stdout, o.Stderr)
		default:
		}
		if time.Now().After(end) {
			t.Fatal("the conversion does not start")
		}
	}
	cancel()
	<-ended
	if left := temps(); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}
