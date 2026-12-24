// SPDX-License-Identifier: Apache-2.0

package edit

import (
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
)

func TestFindClosest(t *testing.T) {
	const file = "package a\n\n// One does one thing.\nfunc One() error {\n\tstart()\n\tdefer stop()\n\treturn work(1)\n}\n\nfunc Two() error {\n\treturn work(2)\n}\n"
	for _, c := range []struct {
		name, content, old string
		whole              bool
		line, differ, at   int // line 0: nothing is close
	}{
		{name: "findClosest_first_line_differs_shows_it", old: "// One does a thing.\nfunc One() error {\n\tstart()", whole: true, line: 3, differ: 1, at: 3},
		{name: "findClosest_last_line_differs_shows_it", old: "func Two() error {\n\treturn work(3)\n}", whole: true, line: 10, differ: 1, at: 11},
		{name: "findClosest_line_left_out_shows_where", old: "// One does one thing.\nfunc One() error {\n\tdefer stop()\n\treturn work(1)", whole: true, line: 3, differ: 2, at: 5},
		{name: "findClosest_line_left_out_near_the_start_shows_where", old: "func One() error {\n\tdefer stop()\n\treturn work(1)\n}\n\nfunc Two() error {", whole: true, line: 5, differ: 1, at: 5},
		{name: "findClosest_two_typos_shows_the_first", old: "func Onee() error {\n\tstarts()", whole: true, line: 4, differ: 2, at: 4},
		{name: "findClosest_one_line_shows_it", old: "func Too() error {", line: 10, differ: 1, at: 10},
		{name: "findClosest_partial_ends_are_the_same", old: "One() error {\n\tbegin()\n\tdefer st", line: 4, differ: 1, at: 5},
		{name: "findClosest_windows_line_endings_do_not_count", content: "one two\r\nthree four\r\n", old: "one two\nthree five\n", whole: true, line: 1, differ: 1, at: 2},
		{name: "findClosest_other_text_is_not_close", old: "nothing like this\nor this", whole: true},
		{name: "findClosest_brackets_only_is_not_close", old: "}\n)", whole: true},
		{name: "findClosest_blank_is_not_close", old: "\n\n", whole: true},
		{name: "findClosest_longer_than_the_file_is_not_close", content: "one two", old: "one two\nthree", whole: true},
		{name: "findClosest_too_much_to_compare_is_not_close", content: strings.Repeat("one two\n", 5000), old: strings.Repeat("one two\n", 4000) + "three", whole: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.content == "" {
				c.content = file
			}
			got, ok := findClosest(c.content, c.old, c.whole)
			if ok != (c.line > 0) || got.line != c.line || got.differ != c.differ || got.at != c.at {
				t.Errorf("got %+v, %v; want line %d, %d differ, shown L%d", got, ok, c.line, c.differ, c.at)
			}
		})
	}
}

// The search of the hint works as it is written: it has the start of the line
// without a mark that something is cut, and a list item is not taken for a flag.
func TestNotFoundSearch(t *testing.T) {
	first := "- name: " + strings.Repeat("a", 100)
	const start = "kx search -F -- '- name: "
	for _, c := range []struct{ name, content, want string }{
		{"notFound_first_line_there_searches_the_file", "x " + first + "\n", start + strings.Repeat("a", 52) + "' f to locate it, or kx read f"},
		{"notFound_first_line_missing_searches_elsewhere", "x\n", "kx read f to see the current text; if it is in another file, " + start + strings.Repeat("a", 52) + "'"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := applyBlock("f", c.content, block{old: first + "\nzzz\n", new: "x\n"})
			if got := core.AsError(err).Next; got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

// The line that differs is shown, also when the old text has names of flags,
// characters that do not show, or a difference far to the right.
func TestNotFoundShows(t *testing.T) {
	long := strings.Repeat("word ", 100)
	for _, c := range []struct {
		name, content, old string
		want               []string
	}{
		{"notFound_flag_names_stay", "use --old and --new here\nnext line\n", "use --old or --new here\nnext line\n",
			[]string{"L1:2 is close, 1 of 2 lines differs\n  L1        use --old and --new here\n  old text  use --old or --new here"}},
		{"notFound_hidden_character_shows", "na\u200bme,age\nkim,7\n", "name,age\nkim,7\n",
			[]string{"  L1        na<U+200B>me,age\n", "  old text  name,age"}},
		{"notFound_long_line_is_cut_at_the_difference", long + "north " + long + "\n", long + "south " + long + "\n",
			[]string{"L1 is close\n", "word north word", "word south word", "(+"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := applyBlock("f", c.content, block{old: c.old, new: "x\n"})
			msg := core.AsError(err).Msg
			for _, w := range c.want {
				if !strings.Contains(msg, w) {
					t.Errorf("no %q in\n%s", w, msg)
				}
			}
			if len(msg) > 600 {
				t.Errorf("%d bytes", len(msg))
			}
		})
	}
}
