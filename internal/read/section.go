// SPDX-License-Identifier: Apache-2.0

package read

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
)

// heading is a Markdown heading and the last line of its section: the one
// before the next heading of the same or a higher level.
type heading struct {
	level, line, end int
	title            string
}

var (
	atxRe   = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*$`)
	fenceRe = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
	underRe = regexp.MustCompile(`^ {0,3}(=+|-+)[ \t]*$`)
	// A line that cannot be the text of an underlined heading.
	notTextRe = regexp.MustCompile(`^(\s*$| {4}|\t| {0,3}([>|]|[-+*][ \t]|\d+[.)][ \t]))`)
)

// headings lists the headings of a Markdown text. Lines in code blocks and
// in the front matter are not headings.
func headings(r io.Reader) ([]heading, error) {
	br := bufio.NewReaderSize(r, 64*1024)
	var out []heading
	fence, prev, n := "", "", 0
	front := false
	for {
		l, err := readLine(br, maxLine)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		n++
		if n == 1 {
			l = strings.TrimPrefix(l, "\ufeff")
			if strings.TrimRight(l, " \t") == "---" {
				front = true
				continue
			}
		}
		if front {
			t := strings.TrimRight(l, " \t")
			front = t != "---" && t != "..."
			continue
		}
		if m := fenceRe.FindStringSubmatch(l); m != nil {
			switch {
			case fence == "" && (m[1][0] == '~' || !strings.Contains(m[2], "`")):
				fence, prev = m[1], ""
				continue
			case fence != "" && m[1][0] == fence[0] && len(m[1]) >= len(fence) && strings.TrimSpace(m[2]) == "":
				fence = ""
				continue
			}
		}
		if fence != "" {
			continue
		}
		if m := atxRe.FindStringSubmatch(l); m != nil {
			out = append(out, heading{level: len(m[1]), line: n, title: strings.TrimSpace(m[2])})
			prev = ""
			continue
		}
		if m := underRe.FindStringSubmatch(l); m != nil && prev != "" {
			level := 1
			if m[1][0] == '-' {
				level = 2
			}
			out = append(out, heading{level: level, line: n - 1, title: strings.TrimSpace(prev)})
			prev = ""
			continue
		}
		if prev = l; notTextRe.MatchString(l) {
			prev = ""
		}
	}
	for i := range out {
		out[i].end = n
		for _, h := range out[i+1:] {
			if h.level <= out[i].level {
				out[i].end = h.line - 1
				break
			}
		}
	}
	return out, nil
}

// match returns the headings named want: those equal to it, else those that
// start with it, else those that contain it. Case is ignored; leading #s in
// want ask for that level.
func match(hs []heading, want string) []heading {
	level := 0
	if m := atxRe.FindStringSubmatch(want); m != nil {
		level, want = len(m[1]), m[2]
	}
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "" {
		return nil
	}
	for _, ok := range []func(title string) bool{
		func(t string) bool { return t == want },
		func(t string) bool { return startsWord(t, want) },
		func(t string) bool { return strings.Contains(t, want) },
	} {
		var out []heading
		for _, h := range hs {
			if (level == 0 || h.level == level) && ok(strings.ToLower(h.title)) {
				out = append(out, h)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

// startsWord reports a prefix that ends at a word's end: "Step 3" starts
// "Step 3: build" but not "Step 30".
func startsWord(title, prefix string) bool {
	rest, ok := strings.CutPrefix(title, prefix)
	if !ok || rest == "" {
		return ok
	}
	c := rest[0]
	inWord := c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 0x80
	return !inWord
}

// section shows the part of one Markdown file under the --section heading.
func section(in *core.Input) (*core.Result, error) {
	want, name := in.String("section"), in.Args[0]
	switch {
	case len(in.Args) > 1:
		return nil, core.UsageErr("one file per call with --section", "--section takes one file, got %d", len(in.Args))
	case in.IsSet("lines") || in.Offset > 0:
		return nil, core.UsageErr("use one of them", "--section already picks the lines; it does not go with --lines or --offset")
	}
	// Read reports a missing, binary or directory path as usual.
	if _, err := Read(in.Path(name), name, Range{Start: 1, End: 1}, 1); err != nil {
		return nil, err
	}
	f, err := fsx.Open(in.Path(name))
	if err != nil {
		return nil, core.PathErr(name, err)
	}
	defer f.Close()
	hs, err := headings(f)
	if err != nil {
		return nil, core.PathErr(name, err)
	}
	if len(hs) == 0 {
		return nil, core.Errf(core.ExitNoMatch, "kx read "+core.Quote(name)+", or kx search for the text", "%s has no Markdown headings", name)
	}
	found := match(hs, want)
	if len(found) == 1 {
		return single(in, Range{Start: found[0].line, End: found[0].end})
	}
	res := &core.Result{Exit: core.ExitNoMatch}
	head := fmt.Sprintf("no heading matches %q in %s; its headings:", want, name)
	if len(found) > 1 {
		hs, res.Exit = found, core.ExitPrecondition
		head = fmt.Sprintf("%d headings match %q in %s:", len(found), want, name)
	}
	res.Lines = append(res.Lines, head)
	shown := hs[:min(len(hs), in.Limit, 60)]
	list := []map[string]any{}
	for _, h := range shown {
		res.Lines = append(res.Lines, fmt.Sprintf("%d:%d\t%s %s", h.line, h.end, strings.Repeat("#", h.level), h.title))
		list = append(list, map[string]any{"line": h.line, "end": h.end, "level": h.level, "title": h.title})
	}
	if n := len(hs) - len(shown); n > 0 {
		res.Truncated = true
		if in.JSON {
			res.Notes = []string{fmt.Sprintf("%d of %d headings left out. next: kx search '^#' %s", n, len(hs), core.Quote(name))}
		}
		res.Lines = append(res.Lines, fmt.Sprintf("… %d more. next: kx search '^#' %s", n, core.Quote(name)))
	}
	res.Footer = []string{fmt.Sprintf("next: kx read %s --lines a:b with one of the ranges above", core.Quote(name))}
	res.Data = map[string]any{"headings": list, "matched": len(found)}
	return res, nil
}
