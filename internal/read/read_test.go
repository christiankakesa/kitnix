// SPDX-License-Identifier: Apache-2.0

package read_test

import (
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/read"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func TestGolden(t *testing.T) {
	dir := testutil.Sample(t)
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "range", Args: []string{"read", "main.go", "--lines", "13:16"}},
		{Name: "range_count", Args: []string{"read", "main.go", "--lines", "13:+4"}},
		{Name: "default_truncated", Args: []string{"read", "big.txt"}},
		{Name: "limit_next", Args: []string{"read", "big.txt", "--lines", "10:30", "--limit", "5"}},
		{Name: "last", Args: []string{"read", "big.txt", "--lines", "-3:"}},
		{Name: "last_over_limit", Args: []string{"read", "big.txt", "--lines", "-10:", "--limit", "4"}},
		{Name: "last_over_file", Args: []string{"read", "big.txt", "--lines", "-400:", "--limit", "3"}},
		{Name: "single_line", Args: []string{"read", "main.go", "-n", "9"}},
		{Name: "open_end", Args: []string{"read", "big.txt", "--lines", "248:"}},
		{Name: "past_end", Args: []string{"read", "main.go", "--lines", "500:600"}},
		{Name: "bad_range", Args: []string{"read", "main.go", "--lines", "9:3"}},
		{Name: "binary", Args: []string{"read", "image.png"}},
		{Name: "directory", Args: []string{"read", "util"}},
		{Name: "missing", Args: []string{"read", "nope.txt"}},
		{Name: "empty", Args: []string{"read", "empty.txt"}},
		{Name: "crlf", Args: []string{"read", "crlf.txt"}},
		{Name: "long_line", Args: []string{"read", "long.txt"}},
		{Name: "multi", Args: []string{"read", "main.go", "util/strings.go", "--lines", "1:3"}},
		{Name: "multi_missing", Args: []string{"read", "README.md", "nope.txt"}},
		{Name: "json", Args: []string{"read", "main.go", "--lines", "1:2", "--json"}},
		{Name: "last_over_limit_json", Args: []string{"read", "big.txt", "--lines", "-10:", "--limit", "4", "--json"}},
		{Name: "multi_limit_json", Args: []string{"read", "main.go", "util/strings.go", "--limit", "2", "--json"}},
		{Name: "json_error", Args: []string{"read", "nope.txt", "--json"}},
	}, nil)
}

func TestParseRange(t *testing.T) {
	cases := map[string]read.Range{
		"1:5": {Start: 1, End: 5}, "7:": {Start: 7}, ":9": {Start: 1, End: 9},
		"-20:": {Last: 20}, "-20": {Last: 20}, "4": {Start: 4, End: 4}, "2:3": {Start: 2, End: 3},
	}
	for in, want := range cases {
		got, err := read.ParseRange(in)
		if err != nil || got != want {
			t.Errorf("ParseRange(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "a:b", "0:3", "5:2", "-0", "1:0", "x"} {
		if _, err := read.ParseRange(bad); err == nil {
			t.Errorf("ParseRange(%q) succeeded, want error", bad)
		}
	}
}
