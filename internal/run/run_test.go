// SPDX-License-Identifier: Apache-2.0

package run_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/run"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// The test binary doubles as the child program: KX_TEST_HELPER selects a behaviour.
func TestMain(m *testing.M) {
	if mode := os.Getenv("KX_TEST_HELPER"); mode != "" {
		os.Exit(helper(mode))
	}
	os.Exit(m.Run())
}

func helper(mode string) int {
	name, arg, _ := strings.Cut(mode, ":")
	n, _ := strconv.Atoi(arg)
	switch name {
	case "lines":
		for i := 1; i <= n; i++ {
			fmt.Printf("line %d\n", i)
		}
		return 3
	case "small":
		fmt.Println("hello")
		fmt.Fprintln(os.Stderr, "warning: on stderr")
		fmt.Println("bye")
		return 0
	case "ansi":
		fmt.Print("\x1b[31mred\x1b[0m text\n")
		fmt.Print("progress 10%\rprogress 50%\rprogress 100%\n")
		fmt.Print("no newline at end")
		return 0
	case "sleep":
		time.Sleep(time.Duration(n) * time.Second)
		return 0
	case "long": // line 2 has n characters, line 4 a few more than 300
		fmt.Printf("a\n%s\nb\n%s\n", strings.Repeat("x", n-3)+"END", strings.Repeat("y", 303)+"END")
		return 0
	case "exit":
		return n
	case "count": // prints how often it ran in this folder, and fails on run n
		b, _ := os.ReadFile("count")
		i := len(b) + 1
		_ = os.WriteFile("count", append(b, '.'), 0o644)
		for l := 1; l <= 20; l++ {
			fmt.Printf("run %d line %d\n", i, l)
		}
		if i == n {
			return 5
		}
		return 0
	case "gone": // as count, and after run n, the program is not there any more
		helper("count:0")
		if b, _ := os.ReadFile("count"); len(b) == n {
			_ = os.Rename(os.Args[0], os.Args[0]+".old") // Windows lets a program that runs be renamed, not removed
		}
		return 0
	case "wait": // as count, and run n does not end; if n is negative, run 2 fails before
		code := helper("count:" + strconv.Itoa(min(0, n)/-2))
		if b, _ := os.ReadFile("count"); len(b) == max(n, -n) {
			time.Sleep(time.Minute)
		}
		return code
	case "utf16": // like wsl.exe: a message in UTF-16LE, then UTF-8 from a program
		for _, c := range utf16.Encode([]rune("wsl: The name “x” is unknown.\r\nError code: 1\r\n")) {
			_, _ = os.Stderr.Write([]byte{byte(c), byte(c >> 8)})
		}
		fmt.Println("héllo")
		return 1
	case "utf16_no_newline":
		for _, c := range utf16.Encode([]rune("wsl: a proxy")) {
			_, _ = os.Stdout.Write([]byte{byte(c), byte(c >> 8)})
		}
		fmt.Println("FAIL: test 3\nok")
		return 1
	case "silent":
		return 0
	}
	return 99
}

func mask(s string) string {
	// On Windows the helper path has backslashes and is shown quoted.
	s = strings.ReplaceAll(s, core.Quote(os.Args[0]), "$HELPER")
	s = strings.ReplaceAll(s, os.Args[0], "$HELPER")
	s = regexp.MustCompile(`in \d+(\.\d+)?(ms|s)`).ReplaceAllString(s, "in $$DUR")
	s = regexp.MustCompile(`'?[^\s']*kx-runs[^\s']*\.log'?`).ReplaceAllString(s, "$$LOG")
	return s
}

const shortTime = "300ms"

// execInTime is testutil.Exec and its transcript. On a busy computer, a --timeout of shortTime can be over
// before the program has started, which is another answer, see TestTimeoutBeforeTheStart. Then the call gets
// more time, but less than the program needs, and the transcript has shortTime all the same. Both answers
// say that the time was over, so it has to be.
func execInTime(t *testing.T, dir string, args []string) (o core.Outcome, transcript string) {
	t.Helper()
	for _, limit := range []time.Duration{300 * time.Millisecond, 3 * time.Second, 12 * time.Second} {
		call := slices.Clone(args)
		i := slices.Index(call, shortTime)
		if i >= 0 {
			call[i] = limit.String()
		}
		start := time.Now()
		o = testutil.Exec(t, app.Registry(), dir, call...)
		if took := time.Since(start); i >= 0 && took < limit {
			t.Errorf("the timeout of %v came after %v", limit, took)
		}
		transcript = strings.ReplaceAll(testutil.Transcript(args, o), "timeout after "+run.FormatDuration(limit), "timeout after "+shortTime)
		if !strings.Contains(o.Stderr, "error: the time was over before ") {
			break
		}
		t.Logf("the program had not started after %v", limit)
	}
	return o, transcript
}

func TestGolden(t *testing.T) {
	self := os.Args[0]
	dir := t.TempDir()
	cases := []struct {
		name, mode string
		args       []string
	}{
		{"small", "small", []string{"run", self}},
		{"truncated", "lines:500", []string{"run", "--limit", "8", "--", self}},
		{"head_tail", "lines:30", []string{"run", "--head", "2", "--tail", "3", self}},
		{"no_tail", "lines:30", []string{"run", "--head", "4", "--tail", "0", self}},
		{"ansi_progress", "ansi", []string{"run", self}},
		{"silent", "silent", []string{"run", self}},
		{"utf16", "utf16", []string{"run", self}},
		{"utf16_json", "utf16", []string{"run", "--json", self}},
		{"utf16_no_newline", "utf16_no_newline", []string{"run", self}},
		{"timeout", "sleep:20", []string{"run", "--timeout", shortTime, self}},
		{"not_found", "", []string{"run", "kx-no-such-program"}},
		{"json", "lines:3", []string{"run", "--json", self}},
		{"truncated_json", "lines:30", []string{"run", "--json", "--limit", "8", "--", self}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("KX_TEST_HELPER", c.mode)
			_, out := execInTime(t, dir, c.args)
			out = regexp.MustCompile(`"duration_ms":\d+`).ReplaceAllString(out, `"duration_ms":0`)
			testutil.Golden(t, c.name, mask(out))
		})
	}
}

func TestSave(t *testing.T) {
	t.Setenv("KX_TEST_HELPER", "lines:5")
	dir := t.TempDir()
	o := testutil.Exec(t, app.Registry(), dir, "run", "--save", "out.log", os.Args[0])
	if o.Code != 7 {
		t.Fatalf("exit %d, want 7 (child exits 3): %s%s", o.Code, o.Stdout, o.Stderr)
	}
	b, err := os.ReadFile(filepath.Join(dir, "out.log"))
	if err != nil || strings.Count(string(b), "\n") != 5 {
		t.Fatalf("saved log = %q, %v", b, err)
	}
	if !strings.Contains(o.Stdout, "full output: ") {
		t.Fatalf("output should name the saved log:\n%s", o.Stdout)
	}
}

func TestTempLogKeptWhenTruncated(t *testing.T) {
	t.Setenv("KX_TEST_HELPER", "lines:50")
	o := testutil.Exec(t, app.Registry(), t.TempDir(), "run", "--limit", "10", os.Args[0])
	m := regexp.MustCompile(`kx read (\S+) --lines 3:12`).FindStringSubmatch(o.Stdout)
	if m == nil {
		t.Fatalf("no next hint:\n%s", o.Stdout)
	}
	p := strings.Trim(m[1], "'")
	defer os.Remove(p)
	b, err := os.ReadFile(p)
	if err != nil || !strings.HasPrefix(string(b), "line 1\n") || strings.Count(string(b), "\n") != 50 {
		t.Fatalf("log = %q, %v", b, err)
	}
}

func TestShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	o := testutil.Exec(t, app.Registry(), t.TempDir(), "run", "--shell", "--", "echo abc | tr a-c x-z")
	if o.Code != 0 || !strings.Contains(o.Stdout, "\nxyz\n") {
		t.Fatalf("exit %d:\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
}

// sh -c 'script' with --shell runs the whole script, not its first word.
func TestShellTwice(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	for _, args := range [][]string{
		{"sh", "-c", "echo abc | tr a-c x-z"},
		{"sh", "-c", "'echo abc | tr a-c x-z'"},
		{"sh", "-c", "'echo abc'", "|", "tr", "a-c", "x-z"},
	} {
		o := testutil.Exec(t, app.Registry(), t.TempDir(), append([]string{"run", "--shell", "--"}, args...)...)
		if o.Code != 0 || !strings.Contains(o.Stdout, "\nxyz\n") {
			t.Errorf("%q: exit %d:\n%s%s", args, o.Code, o.Stdout, o.Stderr)
		}
	}
}

// A bad --cwd is named, instead of blaming the program.
func TestBadCwd(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		cwd  string
		code int
		want string
	}{
		{"nope", core.ExitNotFound, "error: --cwd nope: no such file or directory\n"},
		{"file", core.ExitUsage, "error: --cwd file is a file, not a directory\n"},
	} {
		o := testutil.Exec(t, app.Registry(), dir, "run", "--cwd", c.cwd, "--", "go", "version")
		if o.Code != c.code || !strings.Contains(o.Stderr, c.want) {
			t.Errorf("%s: exit %d, want %d with %q in:\n%s", c.cwd, o.Code, c.code, c.want, o.Stderr)
		}
	}
}

func TestTimeoutKillsGrandchildren(t *testing.T) {
	limit, calls := "300ms", map[string][]string{"sh": {"--shell", "--", "sleep 30 & sleep 30; wait"}}
	if runtime.GOOS == "windows" {
		limit = "3s" // bash takes some time to start others
		calls = map[string][]string{"cmd": {"--shell", "--", "start /b ping -n 30 127.0.0.1 & ping -n 30 127.0.0.1"}}
		// Git Bash asks Windows to start each program outside of its job.
		if bash := filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe"); exists(bash) {
			calls["bash"] = []string{"--", bash, "-c", "sleep 30 & sleep 31; echo x"}
			calls["pipe"] = []string{"--", bash, "-c", "sleep 30 | cat"}
			calls["cmd_in_bash"] = []string{"--", bash, "-c", "cmd //c ping -n 30 127.0.0.1; echo x"}
		} else {
			t.Log("without Git Bash")
		}
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			o := testutil.Exec(t, app.Registry(), t.TempDir(), append([]string{"run", "--timeout", limit}, call...)...)
			if o.Code != 6 {
				t.Fatalf("exit %d, want 6:\n%s%s", o.Code, o.Stdout, o.Stderr)
			}
			// What still runs holds the output open, which kx notes after two seconds.
			if d := time.Since(start); d > 10*time.Second || strings.Contains(o.Stdout, "still running") {
				t.Errorf("took %v: grandchildren were not killed\n%s", d, o.Stdout)
			}
		})
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// If the time is over before the program has started, nothing is wrong with the program.
func TestTimeoutBeforeTheStart(t *testing.T) {
	over, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	for _, tt := range []struct {
		ctx           context.Context
		timeout, want string
	}{
		{t.Context(), "1ns", "error: the time was over before go started\nnext: raise --timeout\n"},
		{over, "1m", "error: stopped before the end: context deadline exceeded\n"},
	} {
		var dir string
		var out core.Outcome
		for range 100 { // on Windows, the clock can be so slow that the program starts all the same
			dir = t.TempDir()
			out = core.Exec(tt.ctx, app.Registry(), []string{"run", "-t", tt.timeout, "--save", "new/log", "--", "go", "version"}, core.Env{Dir: dir, Mode: core.ModeCLI})
			if out.Stdout == "" {
				break
			}
		}
		if out.Code != core.ExitTimeout || out.Stderr != tt.want {
			t.Errorf("-t %s: exit %d\n%s", tt.timeout, out.Code, out.Stderr)
		}
		if left, err := os.ReadDir(dir); err != nil || len(left) > 0 {
			t.Errorf("left behind: %v, %v", left, err)
		}
	}
}

// A program that is ended by Ctrl-C has not failed: the first line says why it ended, and its output is kept. On
// Windows its exit code is then 1, which --ok-codes must not take for a good one.
func TestStoppedRunSaysWhy(t *testing.T) {
	t.Setenv("KX_TEST_HELPER", "wait:1")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want := regexp.MustCompile(`^killed after \S+: stopped before the end, 20 lines\nrun 1 line 1\n(?s:.*)\nrun 1 line 20\n$`)
	var o core.Outcome
	for range 5 { // on a busy computer, the output can come after the end of the call
		dir := t.TempDir()
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			for ctx.Err() == nil && !exists(filepath.Join(dir, "count")) {
				time.Sleep(time.Millisecond)
			}
			time.Sleep(300 * time.Millisecond)
			cancel()
		}()
		o = core.Exec(ctx, app.Registry(), []string{"run", "--ok-codes", "1", "--", self}, core.Env{Dir: dir, Mode: core.ModeCLI})
		cancel()
		if want.MatchString(o.Stdout) {
			break
		}
	}
	if o.Code != core.ExitFailed || !want.MatchString(o.Stdout) {
		t.Errorf("exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
}

// A whole command quoted as one word gets a hint with the corrected command;
// an unknown program with spaces keeps the general one.
func TestQuotedCommand(t *testing.T) {
	reg := app.Registry()
	for _, c := range []struct {
		args []string
		next string
	}{
		{[]string{"run", "--", "go fmt", "go vet", "gofmt -w"}, "kx run -- go fmt"},
		{[]string{"run", "--", "go vet ./..."}, "kx run -- go vet ./..."},
		{[]string{"run", "--", "kx-no-such-program fmt"}, "check the program name and PATH"},
	} {
		out := core.Exec(t.Context(), reg, c.args, core.Env{Dir: t.TempDir(), Mode: core.ModeScript})
		if out.Code != core.ExitNotFound || !strings.Contains(out.Stderr, c.next) {
			t.Errorf("%v: exit %d, want %d with %q in:\n%s", c.args, out.Code, core.ExitNotFound, c.next, out.Stderr)
		}
	}
}

// A long line is cut with the command that shows it whole, and that command works.
func TestLongLine(t *testing.T) {
	t.Setenv("KX_TEST_HELPER", "long:1000")
	reg, dir := app.Registry(), t.TempDir()
	out := testutil.Exec(t, reg, dir, "run", os.Args[0])
	_, next, ok := strings.Cut(out.Stdout, "1 line cut at 300 characters. next: kx ")
	if !ok || !strings.Contains(out.Stdout, "yEND\n") || strings.Contains(out.Stdout, "xEND") {
		t.Fatalf("want line 2 cut and line 4 whole:\n%s", out.Stdout)
	}
	args := strings.Fields(strings.ReplaceAll(next, "'", ""))
	t.Cleanup(func() { os.Remove(args[1]) })
	if out := testutil.Exec(t, reg, dir, args...); !strings.Contains(out.Stdout, "L2-2 of 4\n") || !strings.Contains(out.Stdout, "xEND\n") {
		t.Errorf("%q does not show the whole line:\n%s%s", next, out.Stdout, out.Stderr)
	}
	if out := testutil.Exec(t, reg, dir, "run", "--width", "1000", os.Args[0]); !strings.Contains(out.Stdout, "xEND\n") || strings.Contains(out.Stdout, "next:") {
		t.Errorf("--width 1000:\n%s", out.Stdout)
	}
	if out := testutil.Exec(t, reg, dir, "run", "--json", "--width", "1000", os.Args[0]); !strings.Contains(out.Stdout, "xEND") {
		t.Errorf("--json --width 1000:\n%s", out.Stdout)
	}
}

func TestOKCodes(t *testing.T) {
	reg := app.Registry()
	for _, c := range []struct{ exit, codes, want string }{
		{"1", "1-7", "0"}, {"0", "1-7", "0"}, {"8", "1-7", "7"}, {"16", "1-7,16", "0"}, {"3", "1, 3", "0"}, {"1", "", "7"}, {"0", "7-1", "2"}, {"0", "x", "2"},
	} {
		t.Setenv("KX_TEST_HELPER", "exit:"+c.exit)
		out := testutil.Exec(t, reg, t.TempDir(), "run", "--ok-codes", c.codes, os.Args[0])
		if strconv.Itoa(out.Code) != c.want || c.want != "2" && !strings.HasPrefix(out.Stdout, "exit "+c.exit+" in ") {
			t.Errorf("child exit %s, --ok-codes %q: exit %d, want %s:\n%s%s", c.exit, c.codes, out.Code, c.want, out.Stdout, out.Stderr)
		}
	}
}

// A log that could not be written whole is never offered as the full output.
func TestLogWriteFails(t *testing.T) {
	if _, err := os.Stat("/dev/full"); err != nil {
		t.Skip("needs /dev/full")
	}
	t.Setenv("KX_TEST_HELPER", "count:0")
	reg := app.Registry()
	for _, args := range [][]string{
		{"run", "--save", "/dev/full", "--", os.Args[0]},
		{"run", "--save", "/dev/full", "--limit", "6", "--", os.Args[0]},
		{"run", "--save", "/dev/full", "--json", "--", os.Args[0]},
	} {
		o := testutil.Exec(t, reg, t.TempDir(), args...)
		if o.Code != core.ExitFailed || !strings.Contains(o.Stdout, "incomplete") {
			t.Errorf("%q: exit %d, want %d and a warning:\n%s%s", args, o.Code, core.ExitFailed, o.Stdout, o.Stderr)
		}
		if strings.Contains(o.Stdout, "full output: ") || strings.Contains(o.Stdout, "kx read") {
			t.Errorf("%q offers the broken log:\n%s", args, o.Stdout)
		}
	}
}

// Folders missing on the way to the log are made, but not for a program that
// does not start.
func TestSaveMakesFolders(t *testing.T) {
	t.Setenv("KX_TEST_HELPER", "lines:5")
	dir := t.TempDir()
	if o := testutil.Exec(t, app.Registry(), dir, "run", "--save", "no/a.log", "--", filepath.Join(dir, "gone")); o.Code == 0 {
		t.Errorf("a missing program started: %s", o.Stdout)
	}
	prog := filepath.Join(dir, "prog.exe")
	if err := os.WriteFile(prog, []byte("no program"), 0o755); err != nil {
		t.Fatal(err)
	}
	if o := testutil.Exec(t, app.Registry(), dir, "run", "--save", "no/a.log", "--", prog); o.Code != core.ExitNotFound {
		t.Errorf("exit %d: %s%s", o.Code, o.Stdout, o.Stderr)
	}
	if o := testutil.Exec(t, app.Registry(), dir, "run", "--save", filepath.ToSlash(dir)+"/no/", "--", os.Args[0]); o.Code == 0 {
		t.Errorf("a log with the name of a folder: %s", o.Stdout)
	}
	if _, err := os.Stat(filepath.Join(dir, "no")); err == nil {
		t.Error("a folder is left without a log")
	}
	_ = testutil.Exec(t, app.Registry(), dir, "run", "--save", "new/dir/a.log", os.Args[0])
	if _, err := os.Stat(filepath.Join(dir, "new", "dir", "a.log")); err != nil {
		t.Error(err)
	}
}

// A program that cannot start leaves the file named by --save alone.
func TestSaveKeepsFileWhenNotStarted(t *testing.T) {
	dir := t.TempDir()
	keep, prog := filepath.Join(dir, "keep.txt"), filepath.Join(dir, "noexec")
	for _, p := range []string{keep, prog} {
		if err := os.WriteFile(p, []byte("text"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, save := range []string{"keep.txt", "fresh.txt"} {
		if o := testutil.Exec(t, app.Registry(), dir, "run", "--save", save, "--", prog); o.Code != core.ExitNotFound {
			t.Errorf("exit %d, want %d:\n%s%s", o.Code, core.ExitNotFound, o.Stdout, o.Stderr)
		}
	}
	if b, err := os.ReadFile(keep); err != nil || string(b) != "text" {
		t.Errorf("the saved file is now %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "fresh.txt")); err == nil {
		t.Error("an empty log was left behind")
	}
}

// A command that ends in time is no timeout, though something it left running
// in the background holds the output open past the deadline.
func TestBackgroundChildIsNoTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	for _, c := range []struct {
		script string
		code   int
	}{{"sleep 4 & echo started", core.ExitOK}, {"sleep 4 & echo started; exit 5", core.ExitFailed}} {
		o := testutil.Exec(t, app.Registry(), t.TempDir(), "run", "--timeout", "1s", "--shell", "--", c.script)
		if o.Code != c.code || strings.Contains(o.Stdout, "timeout") || !strings.Contains(o.Stdout, "started") {
			t.Errorf("%s: exit %d, want %d:\n%s%s", c.script, o.Code, c.code, o.Stdout, o.Stderr)
		}
		if !strings.Contains(o.Stdout, "still running") {
			t.Errorf("%s: nothing says that later output is not captured:\n%s", c.script, o.Stdout)
		}
	}
}
