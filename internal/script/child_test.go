// SPDX-License-Identifier: Apache-2.0

package script_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/cli"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/script"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// The test binary is its own child process, as kx is.
func TestMain(m *testing.M) {
	if exe, err := os.Executable(); err == nil {
		if v, err := os.ReadFile(exe + ".version"); err == nil {
			core.Version = string(v)
			_ = os.Setenv("KX_TEST_VERSION", core.Version) // for TestEvalAfterUpdate
		}
	}
	if script.Child(app.Registry()) {
		return
	}
	if os.Getenv("KX_TEST_MAIN") != "" {
		script.Isolate()
		os.Exit(cli.Main(app.Registry(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// copySelf writes this test program to a file, as another version if one is
// given, see TestMain.
func copySelf(t *testing.T, path, version string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o755); err != nil {
		t.Fatal(err)
	}
	if version != "" {
		if err := os.WriteFile(path+".version", []byte(version), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// What a kx and the process of a script say to each other: it changes only
// with format in child.go, since they can be two versions. The first request is
// that of v0.6.2 to v0.6.6.
func TestChildFormat(t *testing.T) {
	if got := fmt.Sprintf("%q", script.EndKinds); got != `["" "timeout" "exit" "panic" "badcode" "error" "crash"]` {
		t.Errorf("the ways to end: %s", got)
	}
	// One that this version does not know is not a success.
	if res, err := script.Failure("later"); err != nil || res.Exit != core.ExitFailed {
		t.Errorf("an unknown way to end: %+v, %v", res, err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const code = `"Code":"fmt.Println(1+1)","Dir":"","Timeout":20000000000}`
	const well = "\nkx-eval-reply " + `{"Refused":null,"Value":"","Printable":false,"End":{"Kind":"","Text":"","Code":0}}` + "\n"
	for _, c := range []struct{ name, request, stdout, reply string }{
		{"an older version", `{"Version":"v0.6.6",` + code, "2\n", well},
		{"this format", `{"Format":1,` + code, "2\n", well},
		{"another format", `{"Format":2,` + code, "", "\nkx-eval-reply " + `{"Refused":{"Code":7,"Msg":"kx was updated while it ran`},
	} {
		t.Run(c.name, func(t *testing.T) {
			cmd := exec.Command(exe)
			cmd.Env = append(os.Environ(), "KX_EVAL_CHILD=1")
			in, err := cmd.StdinPipe() // stays open: its end stops the script
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr strings.Builder
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(in, c.request); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
			if stdout.String() != c.stdout || !strings.HasPrefix(stderr.String(), c.reply) {
				t.Errorf("output %q, reply %q", stdout.String(), stderr.String())
			}
		})
	}
}

// A process that something else ends is not said to be a fault of the script.
func TestKilled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs kill")
	}
	script.SetIsolated(true)
	defer script.SetIsolated(false)
	o := testutil.Exec(t, app.Registry(), t.TempDir(), "eval", "-t", "15s", `fmt.Println("before"); kx.Do("run", "--shell", "--", fmt.Sprint("kill -9 ", os.Getpid()))`)
	if out := o.Stdout + o.Stderr; o.Code != core.ExitFailed || !strings.Contains(out, "before\nerror: script crashed: its process was ended") || !strings.Contains(out, "\nnext: check what the script did so far") {
		t.Errorf("exit %d: %s", o.Code, out)
	}
}

// serve starts exe as an MCP server in dir and returns how to call its tools.
func serve(t *testing.T, exe, dir string) func(tool, arg, value string) string {
	t.Helper()
	cmd := exec.Command(exe, "mcp")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KX_TEST_MAIN=1")
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return func(tool, arg, value string) string {
		t.Helper()
		r, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: map[string]any{arg: value}})
		if err != nil {
			t.Fatal(err)
		}
		text, ok := r.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("not a text: %+v", r.Content[0])
		}
		return text.Text
	}
}

// block keeps the program at exe from being started, and returns how to undo it.
func block(t *testing.T, exe string) func() {
	t.Helper()
	do, undo := func() error { return os.Chmod(exe, 0o644) }, func() error { return os.Chmod(exe, 0o755) }
	if runtime.GOOS == "windows" {
		do, undo = func() error { return os.Rename(exe, exe+".old") }, func() error { return os.Rename(exe+".old", exe) }
	}
	if err := do(); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := undo(); err != nil {
			t.Fatal(err)
		}
	}
}

// Without a process for it, a script does not run in an MCP server: this one
// would make later calls work in another folder.
func TestEvalNoProcess(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	exe := filepath.Join(bin, "kx.exe")
	copySelf(t, exe, "")
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"f.txt": "right", "sub/f.txt": "wrong"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	call := serve(t, exe, dir)
	unblock := block(t, exe)
	got := call("eval", "code", `fmt.Println(os.Chdir("sub"))`)
	if !strings.HasPrefix(got, "error: the script did not run: cannot start kx for the script: ") || !strings.Contains(got, "\nnext: try again") {
		t.Errorf("eval: %q", got)
	}
	if got := call("read", "path", "f.txt"); !strings.Contains(got, "right") {
		t.Errorf("read: %q", got)
	}
	unblock()
	if got := call("eval", "code", "1+1"); got != "2\n" {
		t.Errorf("eval, later: %q", got)
	}

	// On the command line the process is only there for the script.
	cmd := exec.Command(exe, "eval", "-")
	cmd.Env = append(os.Environ(), "KX_TEST_MAIN=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	unblock = block(t, exe)
	defer unblock()
	if _, err := io.WriteString(in, "fmt.Println(os.Getpid())"); err != nil {
		t.Fatal(err)
	}
	_ = in.Close()
	if err := cmd.Wait(); err != nil || out.String() != fmt.Sprintln(cmd.Process.Pid) {
		t.Errorf("command line: %v, %q, want the process %d", err, out.String(), cmd.Process.Pid)
	}
}

// An MCP server whose program is updated while it runs goes on running
// scripts: in the new version, or on Linux in the one it has.
func TestEvalAfterUpdate(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "kx.exe")
	copySelf(t, exe, "")
	call := serve(t, exe, dir)
	eval := func(code string) string {
		t.Helper()
		return call("eval", "code", code)
	}
	if got := eval("1+1"); got != "2\n" {
		t.Fatalf("before: %q", got)
	}
	// As the installers do; on Linux and macOS the old file goes away.
	if err := os.Rename(exe, exe+".1234.old"); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Remove(exe + ".1234.old"); err != nil {
			t.Fatal(err)
		}
	}
	copySelf(t, exe, "another")
	want := "another\n"
	if runtime.GOOS == "linux" {
		want = "\n" // still the program that runs
	}
	if got := eval(`fmt.Println(os.Getenv("KX_TEST_VERSION"))`); got != want {
		t.Errorf("after: %q, want %q", got, want)
	}
	// Scripts still have a process of their own.
	if got := eval(`go func() { panic("boom") }(); time.Sleep(20 * time.Second)`); !strings.Contains(got, "script crashed: boom") {
		t.Errorf("a crash: %q", got)
	}
	if got := eval("1+3"); got != "4\n" {
		t.Errorf("after a crash: %q", got)
	}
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
