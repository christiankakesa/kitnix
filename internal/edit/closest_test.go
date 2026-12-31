// SPDX-License-Identifier: Apache-2.0

package edit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

func TestFindClosest(t *testing.T) {
	const file = "package a\n\n// One does one thing.\nfunc One() error {\n\tstart()\n\tdefer stop()\n\treturn work(1)\n}\n\nfunc Two() error {\n\treturn work(2)\n}\n"
	const three = "package svc\n\nfunc Start() error {\n\tfmt.Println(\"start\")\n\treturn nil\n}\n\nfunc Stop() error {\n\tfmt.Println(\"stop\")\n\treturn nil\n}\n\nfunc Reload() error {\n\tcfg := load()\n\tapply(cfg)\n\treturn nil\n}\n"
	for _, c := range []struct {
		name, content, old string
		whole              bool
		line, differ, at   int // line 0: nothing is close
		left               int
	}{
		{name: "findClosest_common_lines_do_not_decide", content: three, old: "\tcfg := load()\n\treturn nil\n}\n", whole: true, line: 14, differ: 2, at: 15, left: 15},
		{name: "findClosest_wrong_name_and_common_lines_finds_the_function", content: three, old: "func Load() error {\n\tcfg := load()\n\treturn nil\n}\n", whole: true, line: 13, differ: 3, at: 13},
		{name: "findClosest_two_lines_left_out_names_both", old: "// One does one thing.\nfunc One() error {\n\treturn work(1)", whole: true, line: 3, differ: 1, at: 5, left: 6},
		{name: "findClosest_swapped_lines_are_not_left_out", old: "func One() error {\n\tdefer stop()\n\tstart()\n\treturn work(1)", whole: true, line: 4, differ: 2, at: 5},
		{name: "findClosest_swapped_first_lines_are_not_left_out", old: "\tstart()\nfunc One() error {\n\tdefer stop()\n\treturn work(1)", whole: true, line: 4, differ: 2, at: 5},
		{name: "findClosest_line_too_many_shows_it_beside_the_line_there", old: "\tstart()\n\tlog()\n\tdefer stop()", whole: true, line: 4, differ: 2, at: 5},
		{name: "findClosest_first_line_differs_shows_it", old: "// One does a thing.\nfunc One() error {\n\tstart()", whole: true, line: 3, differ: 1, at: 3},
		{name: "findClosest_last_line_differs_shows_it", old: "func Two() error {\n\treturn work(3)\n}", whole: true, line: 10, differ: 1, at: 11},
		{name: "findClosest_line_left_out_shows_where", old: "// One does one thing.\nfunc One() error {\n\tdefer stop()\n\treturn work(1)", whole: true, line: 3, differ: 2, at: 5, left: 5},
		{name: "findClosest_line_left_out_near_the_start_shows_where", old: "func One() error {\n\tdefer stop()\n\treturn work(1)\n}\n\nfunc Two() error {", whole: true, line: 4, differ: 1, at: 5, left: 5},
		{name: "findClosest_two_typos_shows_the_first", old: "func Onee() error {\n\tstarts()", whole: true, line: 4, differ: 2, at: 4},
		{name: "findClosest_one_line_shows_it", old: "func Too() error {", line: 10, differ: 1, at: 10},
		{name: "findClosest_partial_ends_are_the_same", old: "One() error {\n\tbegin()\n\tdefer st", line: 4, differ: 1, at: 5},
		{name: "findClosest_windows_line_endings_do_not_count", content: "one two\r\nthree four\r\n", old: "one two\nthree five\n", whole: true, line: 1, differ: 1, at: 2},
		{name: "findClosest_other_text_is_not_close", old: "nothing like this\nor this", whole: true},
		{name: "findClosest_brackets_only_is_not_close", old: "}\n)", whole: true},
		{name: "findClosest_blank_is_not_close", old: "\n\n", whole: true},
		{name: "findClosest_longer_than_the_file_is_not_close", content: "one two", old: "one two\nthree", whole: true},
		{name: "findClosest_too_much_to_compare_is_not_close", content: strings.Repeat("one two\n", 20000), old: strings.Repeat("one two\n", 8000) + "three", whole: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.content == "" {
				c.content = file
			}
			got, ok := findClosest(c.content, c.old, c.whole, newEffort())
			if ok != (c.line > 0) || got.from != c.line || got.differ != c.differ || got.at != c.at || got.left != c.left {
				t.Errorf("got %+v, %v; want line %d, %d differ, shown L%d, left out to L%d", got, ok, c.line, c.differ, c.at, c.left)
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
			_, _, err := applyBlock("f", c.content, block{old: first + "\nzzz\n", new: "x\n"}, newEffort())
			if got := core.AsError(err).Next; got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

// A part of a long line with a typo is found by the half that is right.
func TestNotFoundPart(t *testing.T) {
	row := "| 12 | " + strings.Repeat("some words ", 40) + "| load time, and five programs against compiled Go | S2 | later |"
	for _, c := range []struct{ name, old, want string }{
		{"notFound_typo_at_the_end_of_a_part_shows_it", "and five programs against compiled go | S2 |",
			"L2 is close\n  L2        and five programs against compiled Go | S2 | later |\n  old text  and five programs against compiled go | S2 |"},
		{"notFound_typo_at_the_start_of_a_part_shows_it", "and five program against compiled Go | S2 |",
			"L2 is close\n  L2        and five programs against compiled Go | S2 |\n  old text  and five program against compiled Go | S2 |"},
		{"notFound_short_part_is_not_guessed", "S2 | laterr", "old text not found in f"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := applyBlock("f", "x\n"+row+"\ny\n", block{old: c.old + "\n", new: "x\n", part: true}, newEffort())
			if msg := core.AsError(err).Msg; !strings.HasSuffix(msg, c.want) {
				t.Errorf("got\n%s\nwant\n%s", msg, c.want)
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
		{"notFound_same_looking_letter_is_named", "the \u0421at sat\nnext\n", "the Cat sat\nnext\n",
			[]string{"\n  the first difference: U+0421 in the file, U+0043 in the old text"}},
		{"notFound_accent_of_its_own_is_named", "a cafe\u0301 here\nnext\n", "a caf\u00e9 here\nnext\n",
			[]string{"\n  the first difference: U+0065 in the file, U+00E9 in the old text"}},
		{"notFound_byte_that_is_no_text_is_named", "a caf\xe9 here\nnext\n", "a caf\ufffd here\nnext\n",
			[]string{"\n  the first difference: the byte E9 in the file, U+FFFD in the old text"}},
		{"notFound_line_left_out_is_shown", "one two\nthree four\nfive six\nseven eight\n", "one two\nthree four\nseven eight\n",
			[]string{"f; L1:4 is close, but L3 is not in the old text\n  L3  five six"}},
		{"notFound_long_line_is_cut_at_the_difference", long + "north " + long + "\n", long + "south " + long + "\n",
			[]string{"L1 is close\n", "word north word", "word south word", "(+"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := applyBlock("f", c.content, block{old: c.old, new: "x\n"}, newEffort())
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

// An edit that fails after others says what is true for the file as it is:
// nothing was written.
func TestApplyAfterOthers(t *testing.T) {
	for _, c := range []struct {
		name, file   string // without file: one, two, three
		edits        []Edit
		msg, next    string
		manyIsMarked bool
	}{
		{name: "Apply_text_changed_before_says_so", edits: []Edit{{Old: "two\n", New: "2\n"}, {Old: "two\n", New: "zwei\n"}},
			msg: "old text is in f at L2, but an edit before it in this call changes it", next: "put both changes in one edit"},
		{name: "Apply_all_changed_before_names_the_first_line", file: "a\none\nb\none\n", edits: []Edit{{Old: "one\n", New: "1\n", All: true}, {Old: "one\n", New: "x\ny\nz\n", All: true}},
			msg: "old text is in f at L2 and 1 more place, but", next: "put both changes in one edit"},
		{name: "Apply_text_added_before_says_so", edits: []Edit{{Old: "three\n", New: "three\ntwo\n"}, {Old: "two\n", New: "zwei\n"}},
			msg: "old text found 2 times in f (L2, L4) as the edits before it in this call leave it", manyIsMarked: true},
		{name: "Apply_text_missing_names_the_line_in_the_file", edits: []Edit{{Old: "one\n", New: "0\n1\n"}, {Old: "threes\n", New: "3\n"}},
			msg: "old text not found in f; L3 is close\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.file == "" {
				c.file = "one\ntwo\nthree\n"
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "f"), []byte(c.file), 0o644); err != nil {
				t.Fatal(err)
			}
			s := section{path: "f"}
			for _, e := range c.edits {
				s.blocks = append(s.blocks, block{old: e.Old, new: e.New, all: e.All})
			}
			_, err := check(&core.Input{Dir: dir, Gate: gate.Free(false)}, []section{s})
			if e := core.AsError(err); !strings.Contains(e.Msg, c.msg) || !strings.Contains(e.Msg, c.next) {
				t.Errorf("a patch says\n%s\nwant\n%s\n%s", e.Msg, c.msg, c.next)
			}
			_, _, err = Apply("f", c.file, c.edits)
			msg := strings.Replace(c.msg, "old text", "--old", 1)
			if e := core.AsError(err); !strings.HasPrefix(e.Msg, "edit 2 of 2: "+msg) || !strings.Contains(e.Next, c.next) || errors.Is(err, errManyMatches) != c.manyIsMarked {
				t.Errorf("--edits says\n%s\nwant\n%s\n%s", e.Msg, msg, c.next)
			}
		})
	}
}
