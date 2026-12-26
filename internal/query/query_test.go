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
	for name, text := range map[string]string{
		"cart.json": `{"items":[{"sku":"007","n":2},{"sku":"b=1","n":1},{"sku":"none","n":4}]}`, "a=b.csv": "sku,price\n007,1.50\nb=1,20\n",
		"one.jsonl": `{"n":1}` + "\n", "plain": `{"n":2}`, "table.txt": "a,b\n1,2\n", "semi.csv": "a;b\n1;x\n",
		"UP.CSV": "z,a\n1,2\n", "t.tsv": "a\tb,c\n1\t2\n", "t.tab": "1\t2\n3\t4\n", "commas.tsv": "a,b\n1,2\n",
		"quoted.tsv": "\"a\tb\",c\n\"1\t2\",3\n", "trail.tsv": "a,b\t\n1,2\n", "quotes.tsv": "\"a\tb\",c\n1\t2,3\n", "header.tsv": "a\tb,c,d\n", "gap.tsv": "a\tb,c,d\n\n1\t2\n", "blank.tsv": "a;b;c\tx\n\n1;2;3\n", "dates.txt": "2026-12-26\n2026-12-27\n", "ids.txt": "10\n20\n\n30\n", "mixed.log": "{\"a\":1}\nnull\n", "pretty": "{\n \"a\": 1\n}\n{\n \"a\": 2\n}\n", "one.ndjson": "[1]\n", "numbers.txt": "1 2\n3 4\n", "log": "{\"n\":1}\n{\"n\":2}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cases := []testutil.Case{
		// json
		{Name: "json_outline", Args: []string{"json", "package.json"}},
		{Name: "json_lines_outline", Args: []string{"json", "events.jsonl"}},
		{Name: "json_values", Args: []string{"json", "-"}, Stdin: valueRows()},
		{Name: "json_query", Args: []string{"json", "package.json", ".contributors[] | {name, commits}"}},
		{Name: "json_raw", Args: []string{"json", "package.json", ".contributors[].name", "-r"}},
		{Name: "json_csv", Args: []string{"json", "package.json", ".contributors", "--csv"}},
		{Name: "json_arg", Args: []string{"json", "events.jsonl", "select(.level == $l) | .msg", "--arg", "l=error"}},
		{Name: "with_csv", Args: []string{"json", "cart.json", "--with", "p=a=b.csv", "($p | map({(.sku): .price}) | add) as $price | .items[] | {sku, cost: (.n * ($price[.sku] // 0))}"}},
		{Name: "with_formats", Args: []string{"json", "-", "$json.name, ($yaml | length), ($lines | length), $one, $plain, $rows[0], $s", "--arg", "s=text",
			"--with", "json=package.json", "--with", "yaml=ci.yml", "--with", "lines=events.jsonl", "--with", "one=one.jsonl", "--with", "$plain=plain", "--with", "rows=semi.csv"}, Stdin: "null"},
		{Name: "with_other_names", Args: []string{"json", "-", "$up, $tsv, $tab, $nd, $log", "--with", "up=UP.CSV", "--with", "tsv=t.tsv", "--with", "tab=t.tab", "--with", "nd=one.ndjson", "--with", "log=log"}, Stdin: "null"},
		{Name: "with_columns", Args: []string{"json", "-", "$p", "--csv", "--with", "p=UP.CSV"}, Stdin: "null"},
		{Name: "with_in_csv", Args: []string{"csv", "-", "--sep", ";", "--no-header", ".[0].c2, $s[0]", "--with", "s=UP.CSV"}, Stdin: "1;y\n"},
		{Name: "with_slurp", Args: []string{"json", "events.jsonl", "-s", "length, $p", "--with", "p=plain"}},
		{Name: "with_in_yaml", Args: []string{"yaml", "ci.yml", "select(.jobs) | $c.items | length", "--with", "c=cart.json"}},
		{Name: "with_no_query", Args: []string{"json", "cart.json", "--with", "p=a=b.csv"}},
		{Name: "with_no_file", Args: []string{"json", "cart.json", ".", "--with", "p="}},
		{Name: "with_bad_name", Args: []string{"json", "cart.json", ".", "--with", "a-b=plain"}},
		{Name: "with_stdin", Args: []string{"json", "cart.json", ".", "--with", "p=-"}},
		{Name: "with_twice", Args: []string{"json", "cart.json", ".", "--arg", "p=1", "--with", "p=plain"}},
		{Name: "with_twice_a_file", Args: []string{"json", "cart.json", ".", "--with", "p=plain", "--with", "p=semi.csv"}},
		{Name: "with_bad_arg", Args: []string{"json", "cart.json", ".", "--arg", "p", "--with", "p=plain"}},
		{Name: "with_lists", Args: []string{"json", "-", "$ids, $mixed, $pretty", "--with", "ids=ids.txt", "--with", "mixed=mixed.log", "--with", "pretty=pretty"}, Stdin: "null"},
		{Name: "with_numbers", Args: []string{"json", "cart.json", ".", "--with", "p=numbers.txt"}},
		{Name: "with_missing", Args: []string{"json", "cart.json", ".", "--with", "p=nope.csv"}},
		{Name: "with_unknown_format", Args: []string{"json", "cart.json", ".", "--with", "p=table.txt"}},
		{Name: "with_bad_json", Args: []string{"json", "cart.json", ".", "--with", "p=bad.json"}},
		{Name: "with_query_error", Args: []string{"json", "cart.json", "$p.sku", "--with", "p=a=b.csv"}},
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
		{Name: "csv_tsv_name", Args: []string{"csv", "t.tsv", "."}},
		{Name: "csv_tsv_sep", Args: []string{"csv", "t.tsv", ".", "--sep", ","}},
		{Name: "csv_tsv_commas", Args: []string{"csv", "commas.tsv", "."}},
		{Name: "csv_tsv_quoted_tab", Args: []string{"csv", "quoted.tsv", "."}},
		{Name: "csv_tsv_stray_tab", Args: []string{"csv", "trail.tsv", "."}},
		{Name: "csv_tsv_quoted_header", Args: []string{"csv", "quotes.tsv", "."}},
		{Name: "csv_tsv_header_only", Args: []string{"csv", "header.tsv"}},
		{Name: "csv_tsv_blank_line", Args: []string{"csv", "blank.tsv", "."}},
		{Name: "csv_tsv_blank_line_tabs", Args: []string{"csv", "gap.tsv", "."}},
		{Name: "with_dates", Args: []string{"json", "cart.json", ".", "--with", "p=dates.txt"}},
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
