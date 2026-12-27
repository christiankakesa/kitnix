// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/christiankakesa/kitnix/internal/core"
)

// finder is what --find looks for.
type finder struct {
	src     string
	re      *regexp.Regexp
	context int // lines shown before and after one with a match
}

// newFinder reads --find and --context before anything is fetched. It returns nil
// without --find. Empty values count as not given: some MCP clients send them.
func newFinder(in *core.Input, head bool) (*finder, error) {
	src := in.String("find")
	switch {
	case !in.IsSet("find") && in.IsSet("context"):
		return nil, core.UsageErr("add --find 'regex'", "--context needs --find")
	case src == "":
		return nil, nil
	case head:
		return nil, core.UsageErr("use kx http get", "--find looks in the body, which kx http head does not fetch")
	case in.String("jq") != "":
		return nil, core.UsageErr(`filter in the query: --jq '.. | strings | select(test("regex"))'`, "--find and --jq cannot be combined")
	case in.String("out") != "":
		return nil, core.UsageErr("leave one out; kx search looks in a saved file", "--find and --out cannot be combined")
	case in.Int("context") < 0:
		return nil, core.UsageErr("use -C 0 or more", "--context must not be negative")
	}
	re, err := regexp.Compile(src)
	if err != nil {
		return nil, core.UsageErr(`write \ before a character such as ( [ $ ? + that stands for itself; RE2 syntax has no lookaround or backreferences`,
			"bad --find: %s", strings.TrimPrefix(err.Error(), "error parsing regexp: "))
	}
	return &finder{src: src, re: re, context: in.Int("context")}, nil
}

// found is one line of the output of --find: a line of the page, or a part of a
// long one.
type found struct {
	Line  int    `json:"line"` // from 1; --offset without --find counts the same lines
	Text  string `json:"text"`
	Match bool   `json:"match"` // false: a line around a match

	chars, bytes int // of the whole line, if Text is a part of it
}

func (f found) String() string {
	mark := "- "
	if f.Match {
		mark = ": "
	}
	return strconv.Itoa(f.Line) + mark + f.Text
}

// find returns the lines with a match and those around them, and counts the
// matches and the lines that have one.
func (f *finder) find(body []string) (lines []found, matches, hits int) {
	next := 0 // the first line that is not in lines
	last := -1
	for i, l := range body {
		n := len(f.matches(l))
		if n == 0 {
			if last >= 0 && i-last <= f.context {
				lines = append(lines, found{Line: i + 1, Text: l})
				next = i + 1
			}
			continue
		}
		matches += n
		hits++
		for k := max(next, i-f.context); k < i; k++ {
			lines = append(lines, found{Line: k + 1, Text: body[k]})
		}
		lines = append(lines, found{Line: i + 1, Text: l, Match: true})
		next, last = i+1, i
	}
	return lines, matches, hits
}

// matches returns where the pattern matches, without the empty matches that one
// such as x* has everywhere.
func (f *finder) matches(line string) [][]int {
	return slices.DeleteFunc(f.re.FindAllStringIndex(line, -1), func(loc []int) bool { return loc[0] == loc[1] })
}

// cut shortens the lines that are longer than width, or than one output can show.
// One with matches becomes a line for each match that the one before does not show.
func (f *finder) cut(lines []found, width int) []found {
	const most = core.MaxBytes / 2 // so that the cap on the output cuts no match off
	var out []found
	for _, l := range lines {
		if !core.Clipped(l.Text, width) && len(l.Text) <= most {
			out = append(out, l)
			continue
		}
		parts := []string{core.ClipLine(l.Text, min(width, most/utf8.UTFMax))}
		if l.Match {
			parts = excerpts(l.Text, f.matches(l.Text), min(width, most/utf8.UTFMax))
		}
		chars := utf8.RuneCountInString(l.Text)
		for _, p := range parts {
			out = append(out, found{Line: l.Line, Text: p, Match: l.Match, chars: chars, bytes: len(l.Text)})
		}
	}
	return out
}

// excerpts returns the parts of s, of width characters each, that show the
// matches at locs. It goes through s once: a page can be one line of many MB.
func excerpts(s string, locs [][]int, width int) []string {
	var out []string
	total := utf8.RuneCountInString(s)
	at, chars := 0, 0 // chars is the number of characters before the byte at
	covered := 0      // the byte up to which s was shown
	for _, loc := range locs {
		if loc[1] <= covered {
			continue
		}
		// A third of what the match leaves is before it, as in kx search.
		from := loc[0]
		for lead := (width - utf8.RuneCountInString(s[loc[0]:loc[1]])) / 3; lead > 0 && from > 0; lead-- {
			_, size := utf8.DecodeLastRuneInString(s[:from])
			from -= size
		}
		to, shown := from, 0
		for ; shown < width && to < len(s); shown++ {
			_, size := utf8.DecodeRuneInString(s[to:])
			to += size
		}
		if from >= at {
			chars += utf8.RuneCountInString(s[at:from])
		} else {
			chars -= utf8.RuneCountInString(s[from:at])
		}
		at, covered = from, to
		part := s[from:to]
		if chars > 0 {
			part = fmt.Sprintf("(%d chars)…%s", chars, part)
		}
		if rest := total - chars - shown; rest > 0 {
			part += fmt.Sprintf("…(+%d chars)", rest)
		}
		out = append(out, part)
	}
	return out
}

// plain writes the quotes, hyphens and spaces of typeset text as a keyboard does.
var plain = strings.NewReplacer("‘", "'", "’", "'", "“", `"`, "”", `"`, "\u2010", "-", "\u2011", "-", "–", "-", "—", "-", "\u00a0", " ", "\u202f", " ")

// typeset is the hint for a pattern that matches nothing, but would if the page
// had plain quotes, hyphens and spaces.
func (f *finder) typeset(body []string) string {
	re, err := regexp.Compile(plain.Replace(f.src))
	if err != nil {
		return ""
	}
	like := finder{re: re}
	n := 0
	for _, l := range body {
		if len(like.matches(plain.Replace(l))) > 0 {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("hint: it matches in %s if quotes, hyphens and spaces may be typeset ones: write . for each of them", plural(n, "line"))
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	if strings.HasSuffix(unit, "ch") {
		unit += "e"
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// show makes the result of --find in a page.
func (f *finder) show(in *core.Input, body, head, footer []string, data map[string]any, exit int) *core.Result {
	lines, matches, hits := f.find(body)
	data["matches"], data["total_lines"] = matches, len(body)
	res := &core.Result{Lines: head, Data: data, Exit: exit, Footer: footer}
	if matches == 0 {
		data["found"] = []found{}
		res.Lines = append(res.Lines, "no matches in "+plural(len(body), "line"))
		if exit == core.ExitOK {
			res.Exit = core.ExitNoMatch
		}
		if hint := f.typeset(body); hint != "" {
			res.Notes = append(res.Notes, hint)
		}
		return res
	}
	// The width is chosen for all pages alike: it decides how many parts a long
	// line has, and --offset counts them.
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = l.String()
	}
	width, _, _ := core.FitWidth(in, texts)
	if in.Mode != core.ModeScript || !in.JSON || in.IsSet("width") { // else for a script, which gets whole lines
		lines = f.cut(lines, width)
	}
	// They are cut: leave room for the numbers and the marks.
	res.Width = max(core.MaxLineRunes, 2*min(width, core.MaxBytes))
	start, end := in.Window(len(lines))
	chars, size := 0, 0
	for _, l := range head {
		if core.Clipped(l, res.Width) { // a header or the final URL
			chars, size = max(chars, utf8.RuneCountInString(l)), max(size, len(l))
		}
	}
	for _, l := range lines[start:end] {
		res.Lines = append(res.Lines, l.String())
		chars, size = max(chars, l.chars), max(size, l.bytes)
	}
	data["found"] = lines[start:end]
	res.Footer = append([]string{fmt.Sprintf("%s in %d of %s", plural(matches, "match"), hits, plural(len(body), "line"))}, footer...)
	switch {
	case chars == 0:
	case size <= core.MaxBytes/2:
		res.Footer = append(res.Footer, fmt.Sprintf("hint: long lines are cut around each match; --width %d shows them whole (it fetches the URL again)", chars))
	default:
		res.Footer = append(res.Footer, "hint: long lines are cut around each match; --width shows more (it fetches the URL again)")
	}
	res.Page = core.OffsetPage("lines", start, end, len(lines), len(head))
	res.Page.Items = "found"
	return res
}
