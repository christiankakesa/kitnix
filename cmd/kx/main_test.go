// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The test binary is kx when a test starts it.
func TestMain(m *testing.M) {
	if os.Getenv("KX_TEST_MAIN") != "" {
		main()
		return
	}
	os.Exit(m.Run())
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
