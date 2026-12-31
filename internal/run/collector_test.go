// SPDX-License-Identifier: Apache-2.0

package run

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

func collect(in string, maxLine, tail int) (*collector, string) {
	var log bytes.Buffer
	c := &collector{head: 1, tail: tail, log: bufio.NewWriter(&log), maxLine: maxLine}
	c.consume(strings.NewReader(in))
	c.log.Flush()
	return c, log.String()
}

// Every line reaches the log whole, also one that is written in parts.
func TestLongLinesInLog(t *testing.T) {
	x := strings.Repeat("xé", 150_000)
	red := strings.Repeat("\x1b[31mred\x1b[0m ", 60_000)
	for _, c := range []struct{ name, in, want string }{
		{"one line", x + "\n", x + "\n"},
		{"no newline at the end", "a\n" + x, "a\n" + x + "\n"},
		{"between short lines", "a\n" + x + "\nb\n", "a\n" + x + "\nb\n"},
		{"two long lines", x + "\r\n" + x + "\r\n", x + "\n" + x + "\n"},
		{"colours", red + "\n", strings.Repeat("red ", 60_000) + "\n"},
		{"exactly the buffer", strings.Repeat("y", 64<<10) + "\nb\n", strings.Repeat("y", 64<<10) + "\nb\n"},
		{"windows newline cut in two", strings.Repeat("y", 64<<10-1) + "\r\nb\n", strings.Repeat("y", 64<<10-1) + "\nb\n"},
	} {
		for _, maxLine := range []int{0, 1} { // 1: a part per 64 KiB read
			got, log := collect(c.in, maxLine, 5)
			if log != c.want {
				t.Errorf("%s, max %d: the log has %d bytes, want %d", c.name, maxLine, len(log), len(c.want))
			}
			if want := strings.Count(c.want, "\n"); got.n != want {
				t.Errorf("%s, max %d: %d lines, want %d", c.name, maxLine, got.n, want)
			}
		}
	}
}

// A bug while the output is read is the error of the call, and the output is
// still read to its end.
func TestConsumeAllCrash(t *testing.T) {
	r := strings.NewReader(strings.Repeat("a line\n", 100_000))
	// Not with a nil pointer: on some Windows machines that ends the process, as the
	// system writes more to the stack of the goroutine than Go keeps free for it.
	c := &collector{head: 1, tail: 1, log: bufio.NewWriter(io.Discard), crashAt: 3}
	var e *core.Error
	if err := c.consumeAll(r); !errors.As(err, &e) || e.Code != core.ExitInternal {
		t.Errorf("error %v, want exit %d", err, core.ExitInternal)
	}
	if r.Len() != 0 {
		t.Errorf("%d bytes were not read", r.Len())
	}
	c = &collector{head: 1, tail: 1, log: bufio.NewWriter(io.Discard)}
	if err := c.consumeAll(strings.NewReader("a\nb\n")); err != nil || c.n != 2 {
		t.Errorf("%d lines, error %v", c.n, err)
	}
}

// The program ran, so the error says that, and where its output is.
func TestRunCrash(t *testing.T) {
	t.Setenv("KX_TEST_HELPER", "lines:5000")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "out.log")
	_, err = Run(t.Context(), Options{Gate: gate.Free(false), Args: []string{self}, Head: 1, Tail: 1, Save: log, crashAt: 4})
	var e *core.Error
	if !errors.As(err, &e) || e.Code != core.ExitInternal {
		t.Fatalf("error %v, want exit %d", err, core.ExitInternal)
	}
	if !strings.Contains(e.Msg, "the program itself ran") || !strings.Contains(e.Next, log) {
		t.Errorf("error %s\nnext %s", e.Msg, e.Next)
	}
	b, err := os.ReadFile(log)
	if want := "line 1\nline 2\nline 3\nline 4\n"; err != nil || string(b) != want {
		t.Errorf("the log has %q, want %q (%v)", b, want, err)
	}
}

func TestKeptMemory(t *testing.T) {
	c := &collector{head: 1, tail: 3}
	for range 20 {
		c.keep(strings.Repeat("x", 15<<20))
	}
	sum := 0
	for _, l := range append(c.tailLines(), c.headLines...) {
		sum += len(l)
	}
	if sum != c.kept || sum > maxKeptBytes+4*longPrefix || c.n != 20 {
		t.Errorf("%d bytes held, counted %d, in %d lines", sum, c.kept, c.n)
	}
}

func TestIsWSLBash(t *testing.T) {
	for p, want := range map[string]bool{
		`C:\Users\me\AppData\Local\Microsoft\WindowsApps\bash.exe`: true, `C:\Windows\System32\bash.exe`: true,
		`C:\Program Files\Git\bin\bash.exe`: false, "/usr/bin/bash": false, "": false,
	} {
		if got := isWSLBash(p); got != want {
			t.Errorf("%q: %v, want %v", p, got, want)
		}
	}
}

// The log holds the same whether a long line is kept or written in parts.
func FuzzCollect(f *testing.F) {
	f.Add("a\r\nb\x1b[31mred\x1b[0m\nprogress 1%\rprogress 2%\n", uint16(3))
	f.Add("\x1b]0;title\x07x\xff\n\n", uint16(70))
	f.Fuzz(func(t *testing.T, in string, grow uint16) {
		in = strings.Repeat(in, 1+int(grow)%64)
		whole, log := collect(in, 0, 5)
		if want := strings.Count(log, "\n"); whole.n != want {
			t.Errorf("%d lines, %d in the log", whole.n, want)
		}
		if parts, partLog := collect(in, 1, 5); parts.n != whole.n {
			t.Errorf("%d lines in parts, %d whole; logs of %d and %d bytes", parts.n, whole.n, len(partLog), len(log))
		}
	})
}
