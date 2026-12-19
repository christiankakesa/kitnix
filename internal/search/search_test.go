// SPDX-License-Identifier: Apache-2.0

package search_test

import (
	"testing"

	"github.com/christiankakesa/kx/internal/app"
	"github.com/christiankakesa/kx/internal/testutil"
)

func TestGolden(t *testing.T) {
	dir := testutil.Sample(t)
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "basic", Args: []string{"search", "TODO"}},
		{Name: "glob", Args: []string{"search", "func", "-g", "*.go"}},
		{Name: "glob_exclude", Args: []string{"search", "func", "-g", "*.go", "-g", "!*_test.go"}},
		{Name: "glob_path", Args: []string{"search", "func", "-g", "util/**"}},
		{Name: "path_arg", Args: []string{"search", "Upper", "util"}},
		{Name: "file_arg_ignored", Args: []string{"search", "TODO", "debug.log"}},
		{Name: "context", Args: []string{"search", "Greet", "-C", "1", "main.go"}},
		{Name: "after", Args: []string{"search", "Greet", "-A", "2", "main.go"}},
		{Name: "before", Args: []string{"search", "Greet", "-B", "1", "main.go"}},
		{Name: "context_override", Args: []string{"search", "Greet", "-C", "2", "-A", "0", "-n", "main.go"}},
		{Name: "files", Args: []string{"search", "TODO", "-l"}},
		{Name: "count", Args: []string{"search", "TODO", "-c"}},
		{Name: "hidden", Args: []string{"search", "secret", "--hidden"}},
		{Name: "no_ignore", Args: []string{"search", "TODO", "--no-ignore", "-l"}},
		{Name: "ignore_case", Args: []string{"search", "greeter", "-i", "-l"}},
		{Name: "fixed", Args: []string{"search", "g.Greet()", "-F"}},
		{Name: "word", Args: []string{"search", "Greet", "-w", "-c"}},
		{Name: "long_line", Args: []string{"search", "NEEDLE"}},
		{Name: "crlf", Args: []string{"search", "second", "crlf.txt"}},
		{Name: "paged", Args: []string{"search", "line", "big.txt", "--limit", "3"}},
		{Name: "paged_offset", Args: []string{"search", "line", "big.txt", "--limit", "3", "--offset", "3"}},
		{Name: "max_per_file", Args: []string{"search", "line", "big.txt", "--max-per-file", "2"}},
		{Name: "all_missing", Args: []string{"search", "x", "nope.go", "nada.go"}},
		{Name: "one_missing", Args: []string{"search", "Greet", "main.go", "nope.go"}},
		{Name: "anchored", Args: []string{"search", "^func", "-g", "*.go"}},
		{Name: "no_match", Args: []string{"search", "zzzqqq"}},
		{Name: "no_match_name", Args: []string{"search", "strings_test"}},
		{Name: "no_match_path", Args: []string{"search", `\.svn/`}},
		{Name: "bad_regex", Args: []string{"search", "(?<=x)y"}},
		{Name: "bad_flag", Args: []string{"search", "x", "--glbo", "*.go"}},
		{Name: "missing_path", Args: []string{"search", "x", "nope"}},
		{Name: "json", Args: []string{"search", "Reverse", "--json", "-g", "*.go"}},
	}, nil)
}
