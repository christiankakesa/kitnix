// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test binary is kx when a test starts it.
func TestMain(m *testing.M) {
	if os.Getenv("KX_TEST_MAIN") != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

// The pipes that kx was started with are the user's on the command line only. For the
// MCP server and for a script, standard input is what they are told to do.
func TestPipes(t *testing.T) {
	if _, err := os.Stat("/dev/stdin"); err != nil {
		t.Skip("no /dev/stdin here")
	}
	const refused = "/dev/stdin is a device, pipe or socket, not a file"
	hello := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"
	for _, tt := range []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"read_on_the_command_line", []string{"read", "/dev/stdin"}, "piped\n", "1\tpiped"},
		{"search_on_the_command_line", []string{"search", "pip", "/dev/stdin"}, "piped\n", "1: piped"},
		{"read_in_a_script", []string{"eval", `_, err := kx.Do("read", "/dev/stdin"); fmt.Println(err)`}, "piped\n", refused},
		{"read_in_the_MCP_server", []string{"mcp"}, hello +
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"read","arguments":{"file":["/dev/stdin"]}}}` + "\n", refused},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], tt.args...)
			cmd.Env = append(os.Environ(), "KX_TEST_MAIN=1")
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			// The script does not read its input, so kx can have ended before this is written.
			if _, err := io.WriteString(stdin, tt.stdin); err != nil && !errors.Is(err, syscall.EPIPE) {
				t.Error(err)
			}
			if tt.args[0] != "mcp" { // which would end before it has answered
				stdin.Close()
			}
			var got strings.Builder
			for lines := bufio.NewScanner(stdout); !strings.Contains(got.String(), tt.want) && lines.Scan(); {
				got.WriteString(lines.Text() + "\n")
			}
			stdin.Close()
			_, _ = io.Copy(io.Discard, stdout)
			_ = cmd.Wait()
			if !strings.Contains(got.String(), tt.want) {
				t.Errorf("got %q, want %q in it", got.String(), tt.want)
			}
		})
	}
}

// yaegi logs before it fails on this script. That line reaches the caller of kx
// if the script gets no process of its own, as when the file of kx is gone by the
// time that the script has been read.
func TestNoStrayLog(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(t.TempDir(), "kx.exe")
	if err := os.WriteFile(exe, program, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "eval", "-")
	cmd.Env = append(os.Environ(), "KX_TEST_MAIN=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	script, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		err = os.Rename(exe, exe+".old")
	} else {
		err = os.Chmod(exe, 0o644)
	}
	if err != nil {
		t.Error(err)
	}
	if _, err := io.WriteString(script, "import \"time\"\nfunc main() { _ = time.Duration{} }"); err != nil {
		t.Error(err)
	}
	_ = script.Close()
	err = cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("error %v, want a failed script\n%s", err, stdout.String())
	}
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "error: script does not compile") || !strings.HasPrefix(lines[1], "next: ") || stdout.Len() > 0 {
		t.Errorf("stdout %q, stderr:\n%s", stdout.String(), stderr.String())
	}
}
