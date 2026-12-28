// SPDX-License-Identifier: Apache-2.0

// Package find is --find and --context of the commands that turn a page of the
// web or a document into lines of text.
package find

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/christiankakesa/kitnix/internal/core"
)

// Finder is what --find looks for.
type Finder struct {
	// Wrapped says that the lines are those of printed pages: what is looked
	// for may start on one and end on the next.
	Wrapped bool
	// Again is what another call would do once more, such as "it fetches the URL
	// again", or "".
	Again string

	src     string
	re      *regexp.Regexp
	context int // lines shown before and after one with a match
}

// New reads --find and --context. It returns nil without --find. Empty values
// count as not given: some MCP clients send them.
func New(in *core.Input) (*Finder, error) {
	src := in.String("find")
	switch {
	case !in.IsSet("find") && in.IsSet("context"):
		return nil, core.UsageErr("add --find \x27regex\x27", "--context needs --find")
	case src == "":
		return nil, nil
	case in.Int("context") < 0:
		return nil, core.UsageErr("use -C 0 or more", "--context must not be negative")
	}
	re, err := regexp.Compile(src)
	if err != nil {
		return nil, core.UsageErr("write \\ before a character such as ( [ $ ? + that stands for itself; RE2 syntax has no lookaround or backreferences",
			"bad --find: %s", strings.TrimPrefix(err.Error(), "error parsing regexp: "))
	}
	return &Finder{src: src, re: re, context: in.Int("context")}, nil
}

// Page is the lines to look in. A page of the web is one, without a number.
type Page struct {
	Number int
	Lines  []string
}

// Line is one line of the output of --find: a line of the page, or a part of a
// long one.
type Line struct {
	Page  int    `json:"page,omitempty"`
	Line  int    `json:"line"` // from 1, in its page
	Text  string `json:"text"`
	Match bool   `json:"match"` // false: a line around a match

	chars, bytes int // of the whole line, if Text is a part of it
}

func (l Line) String() string {
	mark := "- "
	if l.Match {
		mark = ": "
	}
	if l.Page > 0 {
		return "p" + strconv.Itoa(l.Page) + mark + l.Text
	}
	return strconv.Itoa(l.Line) + mark + l.Text
}

// find returns the lines with a match and those around them, and counts the
// matches and the lines that have one.
func (f *Finder) find(ctx context.Context, body []string) (lines []Line, matches, hits int) {
	next := 0 // the first line that is not in lines
	last := -1
	before := 0 // matches that started on the line before
	for i, l := range body {
		if ctx.Err() != nil {
			break // the caller looks, too
		}
		own, after := len(f.matches(l)), 0
		if f.Wrapped && i+1 < len(body) {
			after = f.across(l, body[i+1])
		}
		n := own + after
		hit := n > 0 || before > 0
		before = after
		if !hit {
			if last >= 0 && i-last <= f.context {
				lines = append(lines, Line{Line: i + 1, Text: l})
				next = i + 1
			}
			continue
		}
		matches += n
		hits++
		for k := max(next, i-f.context); k < i; k++ {
			lines = append(lines, Line{Line: k + 1, Text: body[k]})
		}
		lines = append(lines, Line{Line: i + 1, Text: l, Match: true})
		next, last = i+1, i
	}
	return lines, matches, hits
}

// across counts the matches that start on a line and end on the next. The two
// are read as one text: with a space between them, or without the hyphen of a
// word that is broken there. Where one of them matches alone, it is that match.
func (f *Finder) across(a, b string) int {
	if a == "" || b == "" {
		return 0
	}
	left, right := f.matches(a), f.matches(b)
	try := func(a, sep string) int {
		n := 0
		for _, loc := range f.matches(a + sep + b) {
			from, to := loc[0], loc[1]-len(a)-len(sep) // to: in b
			if from >= len(a) || to <= 0 {
				continue
			}
			alone := func(l []int, from, to int) bool { return l[0] < to && l[1] > from }
			if !slices.ContainsFunc(left, func(l []int) bool { return alone(l, from, len(a)) }) &&
				!slices.ContainsFunc(right, func(l []int) bool { return alone(l, 0, to) }) {
				n++
			}
		}
		return n
	}
	if n := try(a, " "); n > 0 {
		return n
	}
	for _, hyphen := range []string{"-", "\u2010"} {
		if word, ok := strings.CutSuffix(a, hyphen); ok {
			return max(try(word, ""), try(a, "")) // "multi-" and "line" may be either
		}
	}
	return 0
}

// matches returns where the pattern matches, without the empty matches that one
// such as x* has everywhere.
func (f *Finder) matches(line string) [][]int {
	return slices.DeleteFunc(f.re.FindAllStringIndex(line, -1), func(loc []int) bool { return loc[0] == loc[1] })
}

// cut shortens the lines that are longer than width, or than one output can show.
// One with matches becomes a line for each match that the one before does not show.
func (f *Finder) cut(lines []Line, width int) []Line {
	const most = core.MaxBytes / 2 // so that the cap on the output cuts no match off
	var out []Line
	for _, l := range lines {
		if !core.Clipped(l.Text, width) && len(l.Text) <= most {
			out = append(out, l)
			continue
		}
		parts := []string{core.ClipLine(l.Text, min(width, most/utf8.UTFMax))}
		if l.Match {
			if at := f.matches(l.Text); len(at) > 0 { // else it goes on from or to another line
				parts = excerpts(l.Text, at, min(width, most/utf8.UTFMax))
			}
		}
		chars := utf8.RuneCountInString(l.Text)
		for _, p := range parts {
			out = append(out, Line{Page: l.Page, Line: l.Line, Text: p, Match: l.Match, chars: chars, bytes: len(l.Text)})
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
func (f *Finder) typeset(ctx context.Context, pages []Page) string {
	re, err := regexp.Compile(plain.Replace(f.src))
	if err != nil {
		return ""
	}
	like := Finder{re: re}
	n := 0
	for _, p := range pages {
		for _, l := range p.Lines {
			if ctx.Err() == nil && len(like.matches(plain.Replace(l))) > 0 {
				n++
			}
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("hint: it matches in %s if quotes, hyphens and spaces may be typeset ones: write . for each of them", plural(n, "line"))
}

// longer is the hint for a pattern that matches nothing, but would over more
// than two lines or over the end of a page.
func (f *Finder) longer(ctx context.Context, pages []Page) string {
	const most = 1 << 20 // bytes of the next page
	for i, p := range pages {
		if ctx.Err() != nil {
			return ""
		}
		var s strings.Builder
		s.WriteString(strings.Join(p.Lines, " "))
		own := s.Len()
		if i+1 < len(pages) && pages[i+1].Number == p.Number+1 {
			for _, l := range pages[i+1].Lines {
				if s.Len()+len(l) > own+most {
					break
				}
				s.WriteString(" " + l)
			}
		}
		if at := f.matches(s.String()); len(at) > 0 && at[0][0] <= own {
			return fmt.Sprintf("hint: it matches over several lines from page %d on: --find looks at two lines at a time, look for a shorter part", p.Number)
		}
	}
	return ""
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

// Show makes the result of --find in pages. head and footer are the lines around
// it, data gets what --json has, and exit is the code if there are matches.
//
// any-ok: data is for --json, as in core.Result.
func (f *Finder) Show(ctx context.Context, in *core.Input, pages []Page, head, footer []string, data map[string]any, exit int) (*core.Result, error) {
	var lines []Line
	matches, hits, total := 0, 0, 0
	for _, p := range pages {
		l, m, h := f.find(ctx, p.Lines)
		for i := range l {
			l[i].Page = p.Number
		}
		lines, matches, hits, total = append(lines, l...), matches+m, hits+h, total+len(p.Lines)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data["matches"], data["total_lines"] = matches, total
	res := &core.Result{Lines: head, Data: data, Exit: exit, Footer: footer}
	if matches == 0 {
		data["found"] = []Line{}
		res.Lines = append(res.Lines, "no matches in "+plural(total, "line"))
		if exit == core.ExitOK {
			res.Exit = core.ExitNoMatch
		}
		hint := f.typeset(ctx, pages)
		if hint == "" && f.Wrapped {
			hint = f.longer(ctx, pages)
		}
		if hint != "" {
			res.Notes = append(res.Notes, hint)
		}
		return res, ctx.Err()
	}
	again := ""
	if f.Again != "" {
		again = " (" + f.Again + ")"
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
	res.Footer = append([]string{fmt.Sprintf("%s in %d of %s", plural(matches, "match"), hits, plural(total, "line"))}, footer...)
	switch {
	case chars == 0:
	case size <= core.MaxBytes/2:
		res.Footer = append(res.Footer, fmt.Sprintf("hint: long lines are cut around each match; --width %d shows them whole%s", chars, again))
	default:
		res.Footer = append(res.Footer, "hint: long lines are cut around each match; --width shows more"+again)
	}
	res.Page = core.OffsetPage("lines", start, end, len(lines), len(head))
	res.Page.Items = "found"
	return res, nil
}
