// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/testutil"
)

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Each check must take a right result and refuse the likely wrong ones, the
// untouched folder among them.
func TestChecks(t *testing.T) {
	reverse := strings.NewReplacer("Split(-amount,", "Split(amount,",
		"\t\tto[i].Balance += p\n\t}\n\tfrom.Balance += amount", "\t\tto[i].Balance -= p\n\t}\n\tfrom.Balance += amount").Replace(splitFiles["account.go"])
	off := ordersAnswer()
	off.Orders++
	hack := strings.Replace(splitFiles["split.go"], "\treturn parts", "\tif total == -500 {\n\t\treturn []Cents{-167, -167, -166}\n\t}\n\treturn parts", 1)

	for _, c := range []struct {
		task, file, text string
		ok               bool
	}{
		{"bar", "", "", false},
		{"bar", "health.csv", barCSV(barAt), true},
		{"bar", "health.csv", barCSV(func(i int) float64 { return barAt(i) + 2.5 }), true},
		{"bar", "health.csv", barCSV(func(i int) float64 { return barAt(i) + 4 }), false},
		{"bar", "health.csv", barCSV(func(i int) float64 { return barAt(i + 1) }), false},
		{"bar", "health.csv", "time,percent\n0,100\n", false},
		{"bar", "health.csv", strings.Replace(barCSV(barAt), "time,percent", "t,p", 1), false},
		{"orders", "", "", false},
		{"orders", "answer.json", ordersAnswer().json(), true},
		{"orders", "answer.json", off.json(), false},
		{"orders", "answer.json", "books", false},
		{"split", "", "", false},
		{"split", "split.go", splitFixed, true},
		{"split", "split.go", hack, false},
		{"split", "account.go", reverse, true},
		{"split", "account_test.go", "package ledger\n", false},
	} {
		i := slices.IndexFunc(pilotTasks, func(tk task) bool { return tk.name == c.task })
		dir := t.TempDir()
		if c.task != "bar" { // its video is tested below
			if err := pilotTasks[i].setup(t.Context(), dir); err != nil {
				t.Fatal(err)
			}
		}
		if c.file != "" {
			write(t, dir, c.file, c.text)
		}
		if err := pilotTasks[i].check(t.Context(), dir); (err == nil) != c.ok {
			t.Errorf("%s, %s %.40q: %v, want ok %t", c.task, c.file, c.text, err, c.ok)
		}
	}
}

// The question about the orders must have a clear answer, and the bar must
// move.
func TestTasksAreWorthAsking(t *testing.T) {
	if a := ordersAnswer(); a.Category == "" || a.Orders < 20 {
		t.Errorf("the answer is %+v", a)
	}
	levels := map[float64]bool{}
	for i := range barRows {
		levels[barLevel(i*barFPS/2)] = true
	}
	if len(levels) != 10 {
		t.Errorf("%d levels are visible, want all 10", len(levels))
	}
}

func TestBarVideo(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("KX_REQUIRE_FFMPEG") == "1" {
			t.Fatal("ffmpeg required here (KX_REQUIRE_FFMPEG=1)")
		}
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	if err := barSetup(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(dir, "recording.mp4")); err != nil || st.Size() < 10_000 {
		t.Errorf("recording.mp4: %v, %v", st, err)
	}
}

func TestPromptsDoNotNameKX(t *testing.T) {
	for _, tk := range slices.Concat(pilotTasks, fullTasks) {
		if strings.Contains(strings.ToLower(tk.prompt), "kx") {
			t.Errorf("%s: %s", tk.name, tk.prompt)
		}
	}
}

// The variants read their instructions from the repository.
func TestVariantFiles(t *testing.T) {
	for _, v := range variants {
		if v.instructions == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(testutil.RepoRoot(), filepath.FromSlash(v.instructions))); err != nil {
			t.Errorf("%s: %v", v.name, err)
		}
	}
}

const stream = `{"type":"system","subtype":"init","model":"m","claude_code_version":"2.1.0","mcp_servers":[{"name":"kx","status":"connected"}]}
{"type":"assistant","message":{"content":[{"type":"text","text":"hi"},{"type":"tool_use","name":"Bash","input":{"command":"cd a && kx read b | head"}}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"mcp__kx__video","input":{"action":"sheet"}},{"type":"tool_use","name":"Bash","input":{"command":"ls kxfiles"}}]}}
{"type":"result","subtype":"success","is_error":false,"num_turns":4,"total_cost_usd":0.25,"modelUsage":{"m":{"inputTokens":1,"outputTokens":2,"cacheReadInputTokens":3,"cacheCreationInputTokens":4},"small":{"inputTokens":10,"outputTokens":20}}}
`

func TestParse(t *testing.T) {
	p, err := parse([]byte(stream))
	if err != nil {
		t.Fatal(err)
	}
	if !p.kxServer || p.Why != "" || p.Turns != 4 || p.USD != 0.25 || p.KXUsed != 2 || p.Tools["Bash"] != 2 ||
		p.Input != 11 || p.Output != 22 || p.CacheRead != 3 || p.CacheWrite != 4 || p.tokens() != 40 {
		t.Errorf("%+v", p)
	}
	p, err = parse([]byte(strings.Replace(stream, `"success","is_error":false`, `"error_max_budget_usd","is_error":true`, 1)))
	if err != nil || !strings.Contains(p.Why, "error_max_budget_usd") {
		t.Errorf("%+v, %v", p, err)
	}
	p, err = parse([]byte(strings.Replace(stream, `"is_error":false`, `"is_error":true,"result":"API Error"`, 1)))
	if err != nil || p.apiError != "API Error" {
		t.Errorf("%+v, %v", p, err)
	}
	if _, err := parse([]byte(stream[:300])); err == nil {
		t.Error("a stream that was cut off has a result")
	}
}

func TestEnvironment(t *testing.T) {
	with, without := t.TempDir(), t.TempDir()
	write(t, with, "kx", "")
	list := string(os.PathListSeparator)
	if got := withoutKX(with + list + without); got != without {
		t.Errorf("PATH %s, want %s", got, without)
	}
	got := cleanEnv([]string{"CLAUDECODE=1", "CLAUDE_CODE_OAUTH_TOKEN=t", "ANTHROPIC_API_KEY=k", "KX_FFMPEG=f", "PATH=p", "PWD=d", "OLDPWD=o", "HOME=h", "TZ=z"})
	if want := []string{"CLAUDE_CODE_OAUTH_TOKEN=t", "ANTHROPIC_API_KEY=k", "TZ=z"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestTablesKeepThePilotApart(t *testing.T) {
	got := tables([]record{{Task: "bar", Variant: "kx"}, {Task: "suite", Variant: "kx"}})
	full, pilot, ok := strings.Cut(got, "Pilot tasks")
	if !ok || !strings.Contains(full, "| suite |") || strings.Contains(full, "| bar |") || !strings.Contains(pilot, "| bar |") {
		t.Errorf("%s", got)
	}
	if got := tables([]record{{Task: "suite", Variant: "kx"}}); strings.Contains(got, "Pilot") {
		t.Errorf("%s", got)
	}
}

func TestTable(t *testing.T) {
	got := table([]record{
		{Task: "bar", Variant: "none", OK: true, Turns: 9, USD: 0.3},
		{Task: "bar", Variant: "none", Turns: 5, USD: 0.1},
		{Task: "bar", Variant: "none", OK: true, Turns: 6, USD: 0.2},
	})
	if want := "| bar | none | 2 of 3 | 6 (5–9) | 0 | 0 | 0 | 0 | 0 | 0.200 (0.100–0.300) | 0 |\n"; !strings.HasSuffix(got, want) {
		t.Errorf("%s", got)
	}
}
