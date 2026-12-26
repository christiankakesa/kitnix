// SPDX-License-Identifier: Apache-2.0

package query_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func TestGolden(t *testing.T) {
	dir := testutil.Copy(t, "data")
	cases := []testutil.Case{
		// json
		{Name: "json_outline", Args: []string{"json", "package.json"}},
		{Name: "json_lines_outline", Args: []string{"json", "events.jsonl"}},
		{Name: "json_values", Args: []string{"json", "-"}, Stdin: valueRows()},
		{Name: "json_query", Args: []string{"json", "package.json", ".contributors[] | {name, commits}"}},
		{Name: "json_raw", Args: []string{"json", "package.json", ".contributors[].name", "-r"}},
		{Name: "json_csv", Args: []string{"json", "package.json", ".contributors", "--csv"}},
		{Name: "json_arg", Args: []string{"json", "events.jsonl", "select(.level == $l) | .msg", "--arg", "l=error"}},
		{Name: "json_slurp", Args: []string{"json", "events.jsonl", "-s", "map(.ms) | add"}},
		{Name: "json_stdin", Args: []string{"json", "-", ".a"}, Stdin: `{"a": [1, 2]}`},
		{Name: "json_paged", Args: []string{"json", "package.json", "--limit", "3", "--offset", "2"}},
		{Name: "json_no_results", Args: []string{"json", "package.json", ".contributors[] | select(.commits > 1000)"}},
		{Name: "json_query_error", Args: []string{"json", "package.json", ".name[]"}},
		{Name: "json_partial_error", Args: []string{"json", "events.jsonl", ".ms | if . > 100 then error(\"too slow\") else . end"}},
		{Name: "json_bad_query", Args: []string{"json", "package.json", ".name |"}},
		{Name: "json_bad_arg", Args: []string{"json", "package.json", ".", "--arg", "x"}},
		{Name: "json_no_env", Args: []string{"json", "package.json", "[env.HOME, $ENV.HOME]"}},
		{Name: "json_no_input", Args: []string{"json", "package.json", "input"}},
		{Name: "json_no_import", Args: []string{"json", "package.json", "import \"x\" as x; ."}},
		{Name: "json_unbound_var", Args: []string{"json", "package.json", "$x"}},
		{Name: "json_invalid", Args: []string{"json", "bad.json"}},
		{Name: "json_missing", Args: []string{"json", "nope.json"}},
		{Name: "json_timeout", Args: []string{"json", "package.json", "last(repeat(1))", "-t", "50ms"}},
		{Name: "json_long", Args: []string{"json", "-", "."}, Stdin: `{"text": "` + longText() + `"}`},
		{Name: "json_long_json", Args: []string{"json", "-", ".text", "--json"}, Stdin: `{"text": "` + longText() + `"}`},
		{Name: "json_very_long", Args: []string{"json", "-", "."}, Stdin: `{"text": "` + strings.Repeat(longText(), 11) + `"}`},
		{Name: "json_huge", Args: []string{"json", "-", "."}, Stdin: `{"text": "` + strings.Repeat(longText(), 50) + `"}`},
		{Name: "json_long_narrow", Args: []string{"json", "-", ".", "--width", "50"}, Stdin: `{"text": "` + longText() + `"}`},
		{Name: "json_long_width", Args: []string{"json", "-", ".", "--width", "420"}, Stdin: `{"text": "` + longText() + `"}`},
		{Name: "json_layout", Args: []string{"json", "-", "."}, Stdin: nested},
		{Name: "json_layout_paged", Args: []string{"json", "-", ".", "--limit", "3"}, Stdin: nested},
		{Name: "json_layout_json", Args: []string{"json", "-", ".[]", "--json", "--limit", "1", "--offset", "1"}, Stdin: "[" + nested + `,{"second":true},3]`},
		{Name: "json_bad_width", Args: []string{"json", "package.json", ".", "--width", "0"}},
		{Name: "json_json", Args: []string{"json", "package.json", ".keywords", "--json"}},
		// yaml
		{Name: "yaml_outline", Args: []string{"yaml", "ci.yml"}},
		{Name: "yaml_query", Args: []string{"yaml", "ci.yml", "select(.jobs) | .jobs | keys[]", "-r"}},
		{Name: "yaml_date", Args: []string{"yaml", "ci.yml", "select(.released) | .released"}},
		{Name: "yaml_invalid", Args: []string{"yaml", "-"}, Stdin: "a: [1, 2\nb: c\n"},
		// csv
		{Name: "csv_summary", Args: []string{"csv", "sales.csv"}},
		{Name: "csv_values", Args: []string{"csv", "-"}, Stdin: "id,state,town\n1,paid,Bonn\n2,open,Lyon\n3,void,Metz\n4,sent,Nice\n5,paid,Rome\n"},
		{Name: "csv_values_blank", Args: []string{"csv", "-"}, Stdin: "id,state\n1,paid\n2,\n3,\"  \"\n4, paid\n5,open\n6,void\n7,paid\n8,\n"},
		{Name: "csv_same_names", Args: []string{"csv", "-", ".[0]"}, Stdin: "a,a,a_2,,c4,a\n1,2,3,4,5,6\n"},
		{Name: "csv_extra_cells", Args: []string{"csv", "-", ".[]"}, Stdin: "a,c3,c5,c5_2\n1,2,3,4,5\n6\n"},
		{Name: "csv_extra_cell_named", Args: []string{"csv", "-"}, Stdin: "a,c3\n1,2,3\n"},
		{Name: "csv_semicolon", Args: []string{"csv", "cities.csv"}},
		{Name: "csv_query", Args: []string{"csv", "sales.csv", "map(select(.paid and .amount > 50)) | map(.product)"}},
		{Name: "csv_group", Args: []string{"csv", "sales.csv", "group_by(.region) | map({region: .[0].region, n: length, total: (map(.amount // 0) | add)})", "--csv"}},
		{Name: "csv_leading_zero", Args: []string{"csv", "cities.csv", ".[].zip"}},
		{Name: "csv_no_header", Args: []string{"csv", "-", "--no-header", ".[0]"}, Stdin: "1,a\n2,b\n"},
		{Name: "csv_tab", Args: []string{"csv", "-", "--sep", "tab"}, Stdin: "a\tb\n1\tx\n2\ty,z\n"},
		{Name: "csv_ragged", Args: []string{"csv", "-"}, Stdin: "a,b\n1\n2,3,4\n"},
		{Name: "csv_bad_sep", Args: []string{"csv", "sales.csv", "--sep", "ab"}},
		{Name: "csv_dir", Args: []string{"csv", "."}},
	}
	testutil.RunGolden(t, app.Registry(), dir, cases, func(s string) string {
		return testutil.Mask(s, `timed out after 50ms \(\d+ results? so far\)`, "timed out after 50ms (N so far)")
	})
}

// nested is an object too long for one line, as in the reports: short
// members stay on one line, and 1.50 and < must come out as written.
var nested = `{"b":{"id":1.50,"tags":["<a>","é"]},"a":[{"t":"` + strings.Repeat("one ", 40) + `"},{"t":"` + strings.Repeat("two ", 40) + `"}],"e":[],"o":{}}`

// valueRows has a field for each way that an outline shows texts.
func valueRows() string {
	var rows []string
	for i := range 10 {
		note := "null"
		if i > 6 {
			note = `"late"`
		}
		rows = append(rows, fmt.Sprintf(`{"id":"A-%d","shop":"main","state":"%s","note":%s,"day":"day %d","long":"%s","mixed":%s,"tab":"%s"}`,
			i, []string{"paid", "open", ""}[i%3], note, i%9, strings.Repeat("x", 30+i%2), []string{`"a"`, "[]"}[i%2], []string{`a\tb`, `\"q\"`}[i%2]))
	}
	return "[" + strings.Join(rows, ",") + "]"
}

func longText() string {
	b := make([]byte, 400)
	for i := range b {
		b[i] = 'x'
	}
	return string(b)
}

// --json gives every result of the page, as values, whatever their number.
func TestJSONManyResults(t *testing.T) {
	type page struct {
		Start, End, Total int
		Next              string
	}
	type reply struct {
		Data struct {
			Results []json.Number
			Lines   []string
		}
		Page page
	}
	dir := t.TempDir()
	get := func(n int, args ...string) reply {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "n.json"), []byte(fmt.Sprintf("%d", n)), 0o644); err != nil {
			t.Fatal(err)
		}
		o := testutil.Exec(t, app.Registry(), dir, append([]string{"json", "n.json", "range(.)", "--json"}, args...)...)
		var r reply
		if err := json.Unmarshal([]byte(o.Stdout), &r); err != nil || o.Code != 0 {
			t.Fatalf("%q: exit %d, %v:\n%.300s%s", args, o.Code, err, o.Stdout, o.Stderr)
		}
		if len(r.Data.Lines) > 0 {
			t.Errorf("%q: text lines instead of results", args)
		}
		for i, v := range r.Data.Results {
			if v.String() != strconv.Itoa(r.Page.Start+i) {
				t.Fatalf("%q: result %d is %s, want %d", args, i, v, r.Page.Start+i)
			}
		}
		if len(r.Data.Results) != r.Page.End-r.Page.Start {
			t.Errorf("%q: %d results on a page %d-%d", args, len(r.Data.Results), r.Page.Start, r.Page.End)
		}
		return r
	}
	if r := get(3000, "--limit", "5000"); r.Page != (page{0, 3000, 3000, ""}) {
		t.Errorf("page %+v", r.Page)
	}
	if r := get(3000, "--limit", "10", "--offset", "2500"); r.Page.Start != 2500 || r.Page.End != 2510 || !strings.Contains(r.Page.Next, "--offset 2510") {
		t.Errorf("page %+v", r.Page)
	}
	// Over 64 KiB the page ends at the last result kept.
	if r := get(50000, "--limit", "50000"); r.Page.End >= 50000 || !strings.Contains(r.Page.Next, "--offset "+strconv.Itoa(r.Page.End)) {
		t.Errorf("page %+v", r.Page)
	}
}
