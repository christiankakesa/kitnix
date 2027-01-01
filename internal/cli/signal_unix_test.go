// SPDX-License-Identifier: Apache-2.0

//go:build unix

package cli_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/cli"
	"github.com/christiankakesa/kitnix/internal/script"
)

// The test binary is its own kx.
func TestMain(m *testing.M) {
	if script.Child(app.Registry()) {
		return
	}
	if os.Getenv("KX_TEST_MAIN") != "" {
		script.Isolate()
		os.Exit(cli.Main(app.Registry(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// A kill or a closed terminal stops what kx runs, too.
func TestSignalStopsChild(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			dir := t.TempDir()
			mark := filepath.Join(dir, "alive")
			cmd := exec.Command(exe, "run", "--shell", "--", "while true; do echo x >> alive; sleep 0.05; done")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "KX_TEST_MAIN=1")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if _, err := os.Stat(mark); err == nil {
					break
				} else if time.Now().After(end) {
					_ = cmd.Process.Kill()
					t.Fatal("the program does not run")
				}
			}
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			force := time.AfterFunc(20*time.Second, func() { _ = cmd.Process.Kill() })
			defer force.Stop()
			_ = cmd.Wait()
			before, err := os.ReadFile(mark)
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(300 * time.Millisecond)
			if after, err := os.ReadFile(mark); err != nil || len(after) != len(before) {
				t.Errorf("the program still runs (%v)", err)
			}
		})
	}
}

// A command that waits for input ends, too, a moment later.
func TestSignalWhileReading(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	cmd := exec.Command(exe, "csv", "-")
	cmd.Stdin = r
	cmd.Env = append(os.Environ(), "KX_TEST_MAIN=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	force := time.AfterFunc(20*time.Second, func() { _ = cmd.Process.Kill() })
	defer force.Stop()
	time.Sleep(500 * time.Millisecond)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if got, want := cmd.ProcessState.ExitCode(), 128+int(syscall.SIGTERM); got != want && got != -1 { // -1: before kx was ready for it
		t.Errorf("exit %d, want %d", got, want)
	}
	if cmd.ProcessState.String() == "signal: killed" {
		t.Error("it did not end by itself")
	}
}

// A client that closes only its end of stdout does not end kx mcp at the next
// message, with the program of a call left alone: kx stops the program first.
func TestClosedOutputStopsCalls(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	size := func() int64 {
		st, err := os.Stat(filepath.Join(dir, "alive"))
		if err != nil {
			return 0
		}
		return st.Size()
	}
	cmd := exec.Command(exe, "mcp")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KX_TEST_MAIN=1")
	in, err := cmd.StdinPipe() // stays open
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	send := func(lines ...string) {
		t.Helper()
		if _, err := io.WriteString(in, strings.Join(lines, "\n")+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	// The program ends by itself after 20 seconds, should kx leave it alone.
	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"run","arguments":{"cmd":["i=0; while [ $i -lt 400 ]; do i=$((i+1)); echo x >> alive; sleep 0.05; done"],"shell":true}}}`)
	for end := time.Now().Add(20 * time.Second); size() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the program does not run")
		}
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	send(`{"jsonrpc":"2.0","id":3,"method":"ping"}`) // kx writes an answer
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = cmd.Wait() // the exit code is not the point
	}()
	select {
	case <-ended:
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the server does not end")
	}
	time.Sleep(200 * time.Millisecond)
	before := size()
	time.Sleep(300 * time.Millisecond)
	if size() != before {
		t.Error("the program still runs")
	}
}

// The program of a call to the MCP server ends with the server.
func TestSignalStopsCalls(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	mark := filepath.Join(dir, "alive")
	size := func() int64 {
		st, err := os.Stat(mark)
		if err != nil {
			return 0
		}
		return st.Size()
	}
	cmd := exec.Command(exe, "mcp")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KX_TEST_MAIN=1")
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_, _ = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "run", Arguments: map[string]any{
			"cmd": []any{"while true; do echo x >> alive; sleep 0.05; done"}, "shell": true, "timeout": "60s"}})
	}()
	for end := time.Now().Add(20 * time.Second); size() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the program does not run")
		}
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the server does not end")
	}
	time.Sleep(200 * time.Millisecond)
	before := size()
	time.Sleep(300 * time.Millisecond)
	if size() != before {
		t.Error("the program still runs")
	}
}

// Nobody reads the output: a signal ends kx all the same.
func TestSignalWhileWriting(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if err := w.SetWriteDeadline(time.Now().Add(300 * time.Millisecond)); err != nil {
		t.Skip("cannot fill the pipe: ", err)
	}
	for err == nil {
		_, err = w.Write(make([]byte, 4096))
	}
	// On a busy machine kx can need longer until it writes. Before that, it ends with 143.
	for wait := 500 * time.Millisecond; ; wait *= 4 {
		cmd := exec.Command(exe, "version")
		cmd.Stdout = w
		cmd.Env = append(os.Environ(), "KX_TEST_MAIN=1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(wait)
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		force := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
		_ = cmd.Wait()
		force.Stop()
		if cmd.ProcessState.ExitCode() == 128+int(syscall.SIGTERM) && wait < 8*time.Second {
			continue
		}
		if s := cmd.ProcessState.String(); s != "signal: terminated" {
			t.Errorf("kx ended with %s", s)
		}
		return
	}
}

// A script that does not react at all is killed before the MCP server ends.
func TestServerEndKillsFrozenScript(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cmd := exec.Command(exe, "mcp")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KX_TEST_MAIN=1")
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		// The parent of the shell is the process of the script.
		_, _ = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "eval", Arguments: map[string]any{
			"code": `kx.Do("run", "--shell", "--", "echo $PPID > pid.new && mv pid.new pid && kill -STOP $PPID")`, "timeout": "60s"}})
	}()
	pid := 0
	for end := time.Now().Add(20 * time.Second); pid == 0; time.Sleep(20 * time.Millisecond) {
		if b, err := os.ReadFile(filepath.Join(dir, "pid")); err == nil {
			if pid, err = strconv.Atoi(strings.TrimSpace(string(b))); err != nil {
				t.Fatal(err)
			}
		}
		if time.Now().After(end) {
			t.Fatal("the script does not run")
		}
	}
	if pid == cmd.Process.Pid || pid <= 1 {
		t.Fatalf("process %d is not that of the script", pid)
	}
	time.Sleep(200 * time.Millisecond) // until it is frozen
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the server does not end")
	}
	for end := time.Now().Add(2 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the process of the script is still there")
		}
	}
}

// A closed terminal signals every process of the group: the one of the script
// still cleans up after the tools it runs.
func TestGroupSignalLeavesNothing(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	for name, sh := range map[string]string{
		"ffmpeg": "#!/bin/sh\ncase \"$*\" in *-encoders*) echo ' A..... libmp3lame  MP3 '; exit;; esac\n" +
			"for out; do :; done\necho begun > \"$out\"\nexec sleep 20\n",
		"ffprobe": "#!/bin/sh\necho '{\"streams\":[{\"codec_type\":\"audio\",\"codec_name\":\"aac\",\"sample_rate\":\"8000\",\"channels\":1}],\"format\":{\"format_name\":\"mov\",\"duration\":\"60\"}}'\n",
	} {
		if err := os.WriteFile(filepath.Join(tools, name), []byte(sh), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			dir := t.TempDir()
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
			cmd := exec.Command(exe, "eval", `kx.Do("video", "convert", "in.m4a", "-o", "out.mp3")`)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "KX_TEST_MAIN=1", "KX_FFMPEG="+filepath.Join(tools, "ffmpeg"), "KX_FFPROBE="+filepath.Join(tools, "ffprobe"))
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			force := time.AfterFunc(30*time.Second, func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
			defer force.Stop()
			for end := time.Now().Add(20 * time.Second); len(temps()) == 0; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatal("the conversion does not start")
				}
			}
			if err := syscall.Kill(-cmd.Process.Pid, sig); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			if left := temps(); len(left) > 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}
