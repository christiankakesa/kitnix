// SPDX-License-Identifier: Apache-2.0

package core_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
)

func TestHelpLengths(t *testing.T) {
	reg := app.Registry()
	if n := strings.Count(core.GeneralHelp(reg), "\n"); n > 30 {
		t.Errorf("kx help is %d lines, max 30", n)
	}
	for _, c := range reg.Commands() {
		if n := strings.Count(core.CommandHelp(c), "\n"); n > 15 {
			t.Errorf("kx help %s is %d lines, max 15", c.Name, n)
		}
	}
}

func testCmd() *core.Command {
	return &core.Command{
		Name: "t",
		Args: []core.Arg{{Name: "a", Required: true}, {Name: "rest", Variadic: true}},
		Flags: []core.Flag{
			{Name: "glob", Short: "g", Kind: core.Strings},
			{Name: "n", Kind: core.Int, Default: "7"},
			{Name: "x", Short: "x", Kind: core.Bool},
			{Name: "lines", Kind: core.String},
			{Name: "timeout", Kind: core.Duration, Default: "2m"},
		},
		Run: func(context.Context, *core.Input) (*core.Result, error) { return &core.Result{}, nil },
	}
}

func TestParseArgs(t *testing.T) {
	in, err := core.ParseArgs(testCmd(), []string{"A", "-g", "*.go", "B", "--glob=!x", "-x", "--n", "3", "--lines", "-20:", "--timeout", "90", "C"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(in.Args, ","); got != "A,B,C" {
		t.Errorf("args = %s", got)
	}
	if got := strings.Join(in.Strings("glob"), ","); got != "*.go,!x" {
		t.Errorf("glob = %s", got)
	}
	if in.Int("n") != 3 || !in.Bool("x") || in.String("lines") != "-20:" || in.Duration("timeout") != 90*time.Second {
		t.Errorf("values: n=%d x=%v lines=%q timeout=%v", in.Int("n"), in.Bool("x"), in.String("lines"), in.Duration("timeout"))
	}
	in, _ = core.ParseArgs(testCmd(), []string{"A"})
	if in.Int("n") != 7 || in.Duration("timeout") != 2*time.Minute || in.Limit != core.DefaultLimit {
		t.Errorf("defaults: n=%d timeout=%v limit=%d", in.Int("n"), in.Duration("timeout"), in.Limit)
	}
	in, _ = core.ParseArgs(testCmd(), []string{"--", "-x", "--n"})
	if strings.Join(in.Args, ",") != "-x,--n" {
		t.Errorf("after --: %v", in.Args)
	}
}

// Short flags can be written together, the last one with its value.
func TestParseArgsGrouped(t *testing.T) {
	for _, argv := range [][]string{{"A", "-xg*.go"}, {"-xg", "*.go", "A"}, {"-xg=*.go", "A"}} {
		in, err := core.ParseArgs(testCmd(), argv)
		if err != nil {
			t.Errorf("%q: %v", argv, err)
			continue
		}
		if !in.Bool("x") || strings.Join(in.Strings("glob"), ",") != "*.go" || strings.Join(in.Args, ",") != "A" {
			t.Errorf("%q: x %v, glob %q, args %q", argv, in.Bool("x"), in.Strings("glob"), in.Args)
		}
	}
}

func TestParseArgsErrors(t *testing.T) {
	cases := map[string][]string{
		"missing argument <a>": {},
		"did you mean --glob":  {"A", "--glbo", "x"},
		"needs a value":        {"A", "--n"},
		"is not an integer":    {"A", "--n", "x"},
		"must be positive":     {"A", "--limit", "0"},
		"takes no value":       {"A", "-xy"},
		"-x given twice":       {"A", "-xx"},
		`(got "-xxz")`:         {"A", "-xxz"},
		// Issue #4: a single-value flag given twice fails instead of keeping the last.
		"flag --lines given twice (1:2, then 5:6)": {"A", "--lines", "1:2", "--lines", "5:6"},
		"flag --n given twice (3, then 4)":         {"A", "--n=3", "--n", "4"},
		"flag --x given twice":                     {"A", "-x", "--x"},
		"flag --limit given twice":                 {"A", "--limit", "5", "--limit", "1"},
		"run kx t once per value":                  {"A", "--timeout", "1s", "--timeout", "2s"},
	}
	for want, argv := range cases {
		_, err := core.ParseArgs(testCmd(), argv)
		e := core.AsError(err)
		if err == nil || e.Code != core.ExitUsage || !strings.Contains(e.Msg+" "+e.Next, want) {
			t.Errorf("%v: got %v, want usage error containing %q", argv, err, want)
		}
	}
}

// Who asks for more lines is not led to another flag, such as --times of run.
func TestLinesMeansLimit(t *testing.T) {
	for _, c := range app.Registry().Commands() {
		for _, a := range []string{"--lines", "--lines=400", "--max-lines"} {
			if c.Flag("lines") != nil && a != "--max-lines" {
				continue
			}
			next := "did you mean --limit? (kx help " + c.Name + ")"
			if c.Name == "edit" { // it does not cut its output
				next = "kx help edit"
			}
			_, err := core.ParseArgs(c, []string{a, "400", "x"})
			if e := core.AsError(err); err == nil || e.Code != core.ExitUsage || e.Next != next {
				t.Errorf("kx %s %s: %v", c.Name, a, err)
			}
		}
	}
}

// An unknown short flag is no value that belongs after --. Only for search it can be one: the pattern.
func TestUnknownShortFlag(t *testing.T) {
	const value = "to pass a value starting with '-', put it after --; see kx help "
	const either = "kx help search; a pattern that starts with '-' goes after --"
	hints := map[string]string{
		"tree -L": "did you mean --depth? (kx help tree)", "tree -L2": "did you mean --depth? (kx help tree)",
		"read -m": "did you mean --limit? (kx help read)", "read -m40": "did you mean --limit? (kx help read)",
		"search -m": "did you mean --max-per-file? (kx help search)", "search -m=5": "did you mean --max-per-file? (kx help search)",
		"img -max": "did you mean --max? (kx help img)", "read -limt": "did you mean --limit? (kx help read)",
		"search -q": either, "search -rn": either, "search -O2": either, "search -mp4": either, "search -md": either, "search -std=c99": either,
		"run -x": "kx help run", "tree -Lib": "kx help tree",
		"search ->": value + "search", "search -[a]": value + "search", "search -moz-box": value + "search",
	}
	commands := map[string]*core.Command{}
	for _, c := range app.Registry().Commands() {
		commands[c.Name] = c
		for l := 'A'; l <= 'z'; l++ {
			a := "-" + string(l)
			if _, listed := hints[c.Name+" "+a]; !listed && (l <= 'Z' || l >= 'a') {
				hints[c.Name+" "+a] = "kx help " + c.Name
				if c.Name == "search" {
					hints[c.Name+" "+a] = either
				}
			}
		}
	}
	tried := 0
	for call, next := range hints {
		name, a, _ := strings.Cut(call, " ")
		_, err := core.ParseArgs(commands[name], []string{a, "2", "x"})
		if err == nil || !strings.Contains(err.Error(), "unknown flag") {
			if len(a) > 2 {
				t.Errorf("kx %s: %v, want an unknown flag", call, err)
			}
			continue // the command has it
		}
		tried++
		if e := core.AsError(err); e.Code != core.ExitUsage || e.Next != next {
			t.Errorf("kx %s: %q, want %q", call, e.Next, next)
		}
	}
	if tried < 500 {
		t.Errorf("only %d unknown flags tried", tried)
	}
}

func TestRawStopsAtFirstPositional(t *testing.T) {
	c := testCmd()
	c.Raw = true
	in, err := core.ParseArgs(c, []string{"-x", "prog", "-x", "--n", "1"})
	if err != nil {
		t.Fatal(err)
	}
	if !in.Bool("x") || strings.Join(in.Args, " ") != "prog -x --n 1" {
		t.Errorf("x=%v args=%v", in.Bool("x"), in.Args)
	}
}

func TestParamsAndInvocation(t *testing.T) {
	in, err := core.ParseParams(testCmd(), map[string]any{"a": "A", "rest": []any{"B"}, "glob": []any{"*.go"}, "n": 4.0})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(in.Args, ",") != "A,B" || in.Int("n") != 4 {
		t.Fatalf("args=%v n=%d", in.Args, in.Int("n"))
	}
	got := in.Invocation(map[string]string{"offset": "200"})
	if got != `t {"a":"A","glob":["*.go"],"n":4,"offset":200,"rest":["B"]}` {
		t.Errorf("MCP invocation = %s", got)
	}
	cli, _ := core.ParseArgs(testCmd(), []string{"A b", "-g", "*.go", "-x"})
	if got := cli.Invocation(map[string]string{"offset": "5"}); got != `kx t 'A b' --glob '*.go' --x --offset 5` {
		t.Errorf("CLI invocation = %s", got)
	}
}

func TestClip(t *testing.T) {
	if got := core.ClipLine(strings.Repeat("é", 10), 4); got != "éééé…(+6 chars)" {
		t.Errorf("ClipLine = %q", got)
	}
	long := strings.Repeat("a", 100) + "MATCH" + strings.Repeat("b", 100)
	got := core.ClipAround(long, 100, 105, 30)
	if !strings.Contains(got, "MATCH") || !strings.HasPrefix(got, "(") {
		t.Errorf("ClipAround = %q", got)
	}
}

func TestRenderByteCap(t *testing.T) {
	in, _ := core.ParseArgs(testCmd(), []string{"A"})
	r := &core.Result{}
	for range 200 {
		r.Lines = append(r.Lines, strings.Repeat("z", 299))
	}
	o := core.Render(in, r)
	if out := o.Stdout; !o.Cut || len(out) > core.MaxBytes+200 || !strings.Contains(out, "output cut at 32 KiB") {
		t.Errorf("cut %t, len=%d, tail=%q", o.Cut, len(out), out[len(out)-120:])
	}
}

// A line that is clipped at the width is not a cut output. One that the size of an
// output shortens is: the caller asked for more of it.
func TestRenderCutLine(t *testing.T) {
	for _, tt := range []struct {
		name string
		res  core.Result
		want bool
	}{
		{"Render_line_over_the_width_is_clipped", core.Result{Lines: []string{strings.Repeat("z", 900)}}, false},
		{"Render_line_over_the_size_is_cut", core.Result{Lines: []string{strings.Repeat("z", core.MaxBytes+9)}, Width: 1 << 20}, true},
		{"Render_lines_after_the_last_item_are_cut", core.Result{Page: core.OffsetPage("items", 0, 1, 1, 0),
			Lines: []string{"item", strings.Repeat("z", core.MaxBytes-7), "z"}, Width: 1 << 20}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in, err := core.ParseArgs(testCmd(), []string{"A"})
			if err != nil {
				t.Fatal(err)
			}
			if o := core.Render(in, &tt.res); o.Cut != tt.want {
				t.Errorf("cut is %t; the text ends with %q", o.Cut, o.Stdout[max(0, len(o.Stdout)-100):])
			}
		})
	}
}

// A cut one-item-per-line page resumes at the first item not shown.
func TestRenderByteCapPerLine(t *testing.T) {
	in, _ := core.ParseArgs(testCmd(), []string{"A"})
	r := &core.Result{Page: core.OffsetPage("items", 10, 210, 500, 0)}
	for range 200 {
		r.Lines = append(r.Lines, strings.Repeat("z", 299))
	}
	out := core.Render(in, r).Stdout
	shown := strings.Count(out, strings.Repeat("z", 299))
	want := fmt.Sprintf("items 11-%d of 500 shown. next: ", 10+shown)
	if shown >= 200 || !strings.Contains(out, want) || !strings.Contains(out, fmt.Sprintf("--offset %d", 10+shown)) {
		t.Errorf("shown %d, tail=%q", shown, out[len(out)-200:])
	}
}

func TestExecUnknownCommand(t *testing.T) {
	o := core.Exec(context.Background(), app.Registry(), []string{"raed"}, core.Env{})
	if o.Code != core.ExitUsage || !strings.Contains(o.Stderr, "did you mean kx read") {
		t.Errorf("%d %q", o.Code, o.Stderr)
	}
}

// A page after the last item says so, but not to a script, which can read pages
// until one is empty.
func TestRenderPastEnd(t *testing.T) {
	const note = "--offset 9 is past the end; lines to show: 2"
	for _, c := range []struct {
		name  string
		mode  core.Mode
		json  bool
		start int
		total int
		want  bool
	}{
		{"Render_page_past_end_notes_it", core.ModeCLI, false, 2, 2, true},
		{"Render_json_past_end_notes_it", core.ModeCLI, true, 2, 2, true},
		{"Render_page_with_items_has_no_note", core.ModeCLI, false, 1, 2, false},
		{"Render_page_of_nothing_has_no_note", core.ModeCLI, false, 0, 0, false},
		{"Render_script_past_end_has_no_note", core.ModeScript, false, 2, 2, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := &core.Input{Offset: 9, Limit: 5, Mode: c.mode, JSON: c.json}
			out := core.Render(in, &core.Result{Data: []string{}, Page: core.OffsetPage("lines", c.start, c.total, c.total, 0)}).Stdout
			if strings.Contains(out, "past the end") != c.want || c.want && !strings.Contains(out, note) {
				t.Error(out)
			}
		})
	}
}

func TestPanicBecomesInternalError(t *testing.T) {
	c := testCmd()
	c.Run = func(context.Context, *core.Input) (*core.Result, error) { panic("boom") }
	o := core.Exec(context.Background(), core.NewRegistry(c), []string{"t", "A"}, core.Env{})
	if o.Code != core.ExitInternal || !strings.Contains(o.Stderr, "boom") {
		t.Errorf("%d %q", o.Code, o.Stderr)
	}
}

func TestJSONBounded(t *testing.T) {
	in, _ := core.ParseArgs(testCmd(), []string{"A", "--json"})
	items := make([]string, 2000)
	for i := range items {
		items[i] = strings.Repeat("q", 1000) // clipped to 300 runes each
	}
	out := core.Render(in, &core.Result{Data: map[string]any{"items": items, "n": 2000}}).Stdout
	if len(out) > core.MaxJSONBytes+1024 {
		t.Fatalf("JSON output is %d bytes, cap %d", len(out), core.MaxJSONBytes)
	}
	if !strings.HasPrefix(out, `{"ok":true,"truncated":true,`) {
		t.Errorf("starts with %.60s", out)
	}
	if !strings.Contains(out, "output cut at 64 KiB") || !strings.Contains(out, `"n":2000`) {
		t.Fatalf("missing cut note or scalar field: %s", out[:200])
	}
	if strings.Contains(out, strings.Repeat("q", 301)) {
		t.Fatal("long strings were not clipped")
	}
}

// A JSON page shortened by the byte cap ends at the last item kept.
func TestRenderJSONCutPage(t *testing.T) {
	in, _ := core.ParseArgs(testCmd(), []string{"A", "--json"})
	var items []any
	for range 400 {
		items = append(items, strings.Repeat("q", 290))
	}
	r := &core.Result{Data: map[string]any{"things": items}, Page: core.OffsetPage("things", 0, 400, 1000, 0)}
	r.Page.Items = "things"
	var env struct {
		Data struct{ Things []string } `json:"data"`
		Page struct {
			End  int    `json:"end"`
			Next string `json:"next"`
		} `json:"page"`
	}
	if err := json.Unmarshal([]byte(core.Render(in, r).Stdout), &env); err != nil {
		t.Fatal(err)
	}
	n := len(env.Data.Things)
	if n >= 400 || env.Page.End != n || !strings.HasSuffix(env.Page.Next, fmt.Sprintf("--offset %d", n)) {
		t.Errorf("kept %d, page end %d, next %q", n, env.Page.End, env.Page.Next)
	}
}

// A cut page without a per-line mapping gives no next: (it would skip items).
func TestRenderCutDropsNext(t *testing.T) {
	in, _ := core.ParseArgs(testCmd(), []string{"A"})
	r := &core.Result{Page: &core.Page{Unit: "matches", Start: 0, End: 200, Total: 900, Next: map[string]string{"offset": "200"}}}
	for range 200 {
		r.Lines = append(r.Lines, strings.Repeat("z", 299))
	}
	o := core.Render(in, r)
	out := o.Stdout
	if strings.Contains(out, "--offset") || !strings.Contains(out, "900 matches in all") {
		t.Errorf("tail=%q", out[len(out)-200:])
	}
	if !o.Cut || o.Next != nil {
		t.Errorf("cut is %t, next is %v", o.Cut, o.Next)
	}
}

// The next page of piped text needs the text again: there is no call that has it.
func TestRenderPipedHasNoNext(t *testing.T) {
	for _, args := range [][]string{{"A"}, {"A", "--json"}} {
		in, err := core.ParseArgs(testCmd(), args)
		if err != nil {
			t.Fatal(err)
		}
		in.Piped = true
		o := core.Render(in, &core.Result{Lines: []string{"a"}, Page: core.OffsetPage("lines", 0, 1, 5, 0)})
		if !o.Cut || o.Next != nil || !strings.Contains(o.Stdout, "pipe the same text again to kx t") {
			t.Errorf("%q: cut is %t, next is %v\n%s", args, o.Cut, o.Next, o.Stdout)
		}
	}
}

// Over MCP, an array for a single-value parameter is the same mistake as
// repeating the flag (issue #4); a repeatable one still takes an array.
func TestParamsRepeatedFlag(t *testing.T) {
	_, err := core.ParseParams(testCmd(), map[string]any{"a": "A", "lines": []any{"1:2", "5:6"}})
	if e := core.AsError(err); err == nil || e.Code != core.ExitUsage || !strings.Contains(e.Msg, "flag --lines given twice") {
		t.Errorf("lines array: %v", err)
	}
	in, err := core.ParseParams(testCmd(), map[string]any{"a": "A", "glob": []any{"*.go", "!x"}})
	if err != nil || strings.Join(in.Strings("glob"), ",") != "*.go,!x" {
		t.Errorf("glob array: %v %v", in, err)
	}
}

// A list sent as its JSON text is a list; other text in brackets is a value.
func TestParamsTextList(t *testing.T) {
	for text, want := range map[string]string{
		`["*.go","!x"]`: "*.go,!x",
		`[ab]*.go`:      "[ab]*.go",
		`[1]`:           "[1]",
		`*.go`:          "*.go",
	} {
		in, err := core.ParseParams(testCmd(), map[string]any{"a": `["A"]`, "glob": text})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(in.Strings("glob"), ","); got != want {
			t.Errorf("glob %s: got %s, want %s", text, got, want)
		}
		if in.Arg(0) != `["A"]` {
			t.Errorf("a plain argument was changed: %s", in.Arg(0))
		}
	}
}

func TestVersionCommand(t *testing.T) {
	for _, a := range []string{"version", "--version", "-V", "-v"} {
		out := core.Exec(t.Context(), core.NewRegistry(), []string{a}, core.Env{})
		if out.Code != 0 || out.Stdout != "kx "+core.Version+"\n" {
			t.Errorf("kx %s: exit %d, %q", a, out.Code, out.Stdout)
		}
	}
	if out := core.Exec(t.Context(), core.NewRegistry(), []string{"version", "--json"}, core.Env{}); !strings.Contains(out.Stdout, `"version":"`+core.Version+`"`) {
		t.Errorf("--json: %s", out.Stdout)
	}
}

// A few characters too many are shown: the marker would be as long.
func TestClipLineSlack(t *testing.T) {
	for n, cut := range map[int]bool{300: false, 306: false, 330: false, 331: true} {
		s := strings.Repeat("é", n)
		if got := core.ClipLine(s, 300) != s; got != cut {
			t.Errorf("%d characters at width 300: cut %v, want %v", n, got, cut)
		}
	}
}

// Numbers out of reach mean "all": adding to them must not overflow.
func TestHugeNumbers(t *testing.T) {
	const huge = "9223372036854775807"
	for _, s := range []string{huge, "99999999999999999999999999"} {
		in, err := core.ParseArgs(testCmd(), []string{"A", "--limit", s, "--offset", "3"})
		if err != nil {
			t.Fatal(err)
		}
		if start, end := in.Window(10); start != 3 || end != 10 {
			t.Errorf("--limit %s: window %d-%d, want 3-10", s, start, end)
		}
	}
}

// null is how some MCP clients send an optional parameter that is not set.
func TestParamsNull(t *testing.T) {
	in, err := core.ParseParams(testCmd(), map[string]any{"a": "A", "limit": nil})
	if err != nil || in.IsSet("limit") {
		t.Errorf("limit set: %v, error %v", err == nil && in.IsSet("limit"), err)
	}
	if _, err := core.ParseParams(testCmd(), map[string]any{"a": "A", "limmit": nil}); err == nil {
		t.Error("an unknown parameter is accepted if it is null")
	}
}

// The size limit of --json holds for any shape, and the keys of the payload
// itself stay.
func TestJSONBoundedShapes(t *testing.T) {
	in, _ := core.ParseArgs(testCmd(), []string{"A", "--json"})
	keys, small, nested := map[string]any{}, []any{}, map[string]any{}
	for i := range 5000 {
		k := strconv.Itoa(i)
		keys[k] = strings.Repeat("v", 50)
		small = append(small, []any{k, k, k, k})
		nested[k] = map[string]any{"list": []any{1, 2, 3}, "name": strings.Repeat("n", 50)}
	}
	for name, v := range map[string]any{"object": keys, "arrays in an array": small, "objects in an object": nested,
		"in a list": []any{keys, nested}} {
		out := core.Render(in, &core.Result{Data: map[string]any{"v": v, "z": "last"}}).Stdout
		if len(out) > core.MaxJSONBytes+1024 || !strings.Contains(out, "output cut at 64 KiB") || !strings.Contains(out, `"z":"last"`) {
			t.Errorf("%s: %d bytes, ends %s", name, len(out), out[max(0, len(out)-200):])
		}
		if len(out) < 4096 {
			t.Errorf("%s: only %d bytes are left", name, len(out))
		}
	}
}

// Infinity and NaN, which YAML has and JSON has not, become what jq prints.
func TestJSONNumbers(t *testing.T) {
	in, _ := core.ParseArgs(testCmd(), []string{"A", "--json"})
	out := core.Render(in, &core.Result{Data: map[string]any{"v": []any{math.Inf(1), math.Inf(-1), math.NaN(), 1.5}}}).Stdout
	if want := `"v":[1.7976931348623157e+308,-1.7976931348623157e+308,null,1.5]`; !strings.Contains(out, want) {
		t.Errorf("%s", out)
	}
}

// One line longer than an output is shown in part, not left out.
func TestRenderHugeLine(t *testing.T) {
	in, _ := core.ParseArgs(testCmd(), []string{"A"})
	line := strings.Repeat("é", 40000)
	out := core.Render(in, &core.Result{Lines: []string{"head", line}, Width: 50000}).Stdout
	if len(out) > core.MaxBytes+200 || len(out) < core.MaxBytes-200 || !strings.HasPrefix(out, "head\néé") || !strings.Contains(out, "…(+") {
		t.Errorf("%d bytes: %.40q … %q", len(out), out, out[len(out)-60:])
	}
}

// The cap holds for any shape of data, and what is cut is said.
func TestJSONAlwaysBounded(t *testing.T) {
	var tree func(depth int) any
	tree = func(depth int) any {
		if depth == 0 {
			return "leaf"
		}
		m := map[string]any{}
		for i := range 16 {
			m[fmt.Sprint("key", i)] = tree(depth - 1)
		}
		return m
	}
	in, err := core.ParseArgs(testCmd(), []string{"A", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]any{
		"small objects, deep": tree(4),
		"a long key":          map[string]any{strings.Repeat("k", 200_000): 1},
		"a long key inside":   []any{map[string]any{"a": map[string]any{strings.Repeat("\x01", 200_000): 1}}},
	} {
		out := core.Render(in, &core.Result{Data: data, Notes: []string{"note: kept"}}).Stdout
		if len(out) > core.MaxJSONBytes+1024 || !strings.Contains(out, "output cut at 64 KiB") || !strings.Contains(out, "note: kept") || !json.Valid([]byte(out)) {
			t.Errorf("%s: %d bytes, end: %q", name, len(out), out[max(0, len(out)-200):])
		}
	}
}

func TestCancelledIsNoBug(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c := testCmd()
	c.Run = func(ctx context.Context, _ *core.Input) (*core.Result, error) {
		cancel()
		return nil, fmt.Errorf("encoding: %w", ctx.Err())
	}
	o := core.Exec(ctx, core.NewRegistry(c), []string{"t", "A"}, core.Env{})
	if o.Code != core.ExitFailed || strings.Contains(o.Stderr, "bug") || !strings.Contains(o.Stderr, "stopped") {
		t.Errorf("%d %q", o.Code, o.Stderr)
	}
}
