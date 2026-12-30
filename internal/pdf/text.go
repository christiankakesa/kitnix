// SPDX-License-Identifier: Apache-2.0

package pdf

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/find"
	"github.com/christiankakesa/kitnix/internal/pdf/pdffile"
)

// span is a part of --pages. last is 0 for all to the end, and tail the number
// of pages at the end if it is that.
type span struct{ first, last, tail int }

// parsePages reads --pages: numbers and ranges as kx pdf info prints them,
// "2,5:9", and as --lines takes them, "5:" and "-3:".
func parsePages(s string) ([]span, error) {
	var out []span
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		bad := core.UsageErr("use N, a:b, a:, :b or -N:, several with a comma, e.g. --pages 2,5:9", "bad --pages %q", s)
		if tail, ok := strings.CutPrefix(part, "-"); ok {
			n, err := core.ParseInt(strings.TrimSuffix(tail, ":"))
			if err != nil || n < 1 {
				return nil, bad
			}
			out = append(out, span{tail: n})
			continue
		}
		a, b, isRange := strings.Cut(part, ":")
		p := span{first: 1}
		var err error
		if a != "" {
			p.first, err = core.ParseInt(a)
		}
		switch {
		case err != nil || p.first < 1 || a == "" && b == "":
			return nil, bad
		case !isRange:
			p.last = p.first
		case b != "":
			if p.last, err = core.ParseInt(b); err != nil || p.last < p.first {
				return nil, bad
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// choose returns the numbers of the pages in spans, sorted, or all without them.
func choose(spans []span, total int) ([]int, error) {
	if spans == nil {
		spans = []span{{first: 1}}
	}
	want := make([]bool, total+1)
	for _, s := range spans {
		first, last := s.first, s.last
		if s.tail > 0 {
			first = max(1, total-s.tail+1)
		}
		if last == 0 || last > total {
			last = total
		}
		if first > total && total > 0 {
			return nil, core.UsageErr("use 1 to "+fmt.Sprint(total), "--pages: there is no page %d", first)
		}
		for n := first; n <= last; n++ {
			want[n] = true
		}
	}
	var out []int
	for n := 1; n <= total; n++ {
		if want[n] {
			out = append(out, n)
		}
	}
	return out, nil
}

// pageLine is a line of the text, as --json has it.
type pageLine struct {
	Page int    `json:"page"`
	Text string `json:"text"`
}

// Source is a PDF whose text is to be shown, and what goes with it.
type Source struct {
	Name string // for messages: a path or a URL
	Data []byte
	Look *find.Finder   // or nil: all of the text
	Head []string       // lines before the text
	Info map[string]any // any-ok: for --json, as in core.Result; the text is added to it
	Exit int            // the exit code if the text can be shown
	// Again is what another call would do once more, as in find.Finder.
	Again string
	// Fewer says how to ask for fewer pages.
	Fewer string

	spans []span // nil: all pages
}

// Text shows the text of a PDF, page by page, as kx pdf text does. The command
// has the flags --timeout and --width, and those of find.New. It fails if there
// is nothing to show: with exit code 4 if the file is locked or damaged, with
// 6 or 8 if it takes too long or is too large.
func Text(ctx context.Context, in *core.Input, src Source) (*core.Result, error) {
	if src.Look != nil {
		src.Look.Wrapped = true
	}
	return limited(ctx, in, src.Name, "text", src.Fewer, func(ctx context.Context) (*core.Result, error) { return text(ctx, in, src) })
}

func text(ctx context.Context, in *core.Input, src Source) (*core.Result, error) {
	f, err := pdffile.Open(ctx, src.Data)
	if err != nil {
		return nil, err
	}
	name := src.Name
	switch {
	case f.Locked != nil:
		return nil, core.Errf(core.ExitPrecondition, "use a copy without encryption", "%s is encrypted: %v, and kx cannot read its text", name, f.Locked)
	case len(f.Pages) == 0:
		return nil, core.Errf(core.ExitPrecondition, "", "%s: no page can be found", name)
	}
	chosen, err := choose(src.spans, len(f.Pages))
	if err != nil {
		return nil, err
	}
	var pages []find.Page
	var gaps []trouble
	for _, n := range chosen {
		p, err := f.PageText(ctx, f.Pages[n-1])
		if errors.Is(err, pdffile.ErrLimit) {
			next := ""
			if len(chosen) > 1 {
				next = src.Fewer
			}
			return nil, core.Errf(core.ExitLimit, next, "%s, page %d: %v", name, n, err)
		}
		if err != nil {
			return nil, err
		}
		gaps = append(gaps, trouble{n, p})
		if len(p.Lines) > 0 {
			pages = append(pages, find.Page{Number: n, Lines: p.Lines})
		}
	}
	d := src.Info
	d["pages"], d["damaged"] = len(f.Pages), f.Damaged || f.Rebuilt
	var res *core.Result
	if src.Look != nil {
		if res, err = src.Look.Show(ctx, in, pages, src.Head, nil, d, src.Exit); err != nil {
			return nil, err
		}
	} else {
		var first, last int
		res, first, last = lines(in, src, pages, len(f.Pages))
		// What the other parts of the output lack is said there.
		gaps = slices.DeleteFunc(gaps, func(t trouble) bool { return t.page < first || t.page > last })
	}
	res.Notes = append(append(res.Notes, notes(gaps, len(chosen), d)...), damage(f)...)
	return res, nil
}

// lines shows the text with a heading for each page. The part that is shown
// stands for the pages from first to last.
func lines(in *core.Input, src Source, pages []find.Page, total int) (res *core.Result, first, last int) {
	var all []pageLine
	for _, p := range pages {
		for _, l := range p.Lines {
			all = append(all, pageLine{p.Number, l})
		}
	}
	start, end := in.Window(len(all))
	shown := all[start:end]
	src.Info["lines"], src.Info["total_lines"] = append([]pageLine{}, shown...), len(all)
	res = &core.Result{Lines: slices.Clone(src.Head), Data: src.Info, Exit: src.Exit}
	first, last = 1, total
	if len(all) == 0 {
		res.Width, _, _ = core.FitWidth(in, res.Lines)
		return res, first, last // the notes say why
	}
	if start > 0 && start < end {
		first = all[start-1].Page + 1
		if all[start].Page < first {
			first = all[start].Page
		}
	}
	if end < len(all) && end > 0 {
		last = all[end-1].Page
	}
	page := &core.Page{Unit: "lines", Start: start, End: end, Total: len(all), Items: "lines", Header: len(src.Head) + 1, // with the heading of a page
		Next: map[string]string{"offset": fmt.Sprint(end)}}
	for i, l := range shown {
		if i == 0 || l.Page != shown[i-1].Page {
			head := fmt.Sprintf("== page %d of %d", l.Page, total)
			if at := start + i; at > 0 && all[at-1].Page == l.Page {
				head += ", continued"
			}
			res.Lines = append(res.Lines, head+" ==")
		}
		res.Lines = append(res.Lines, l.Text)
		page.LineEnds = append(page.LineEnds, len(res.Lines))
	}
	res.Page = page
	again := ""
	if src.Again != "" {
		again = " (" + src.Again + ")"
	}
	width, longest, clipped := core.FitWidth(in, res.Lines)
	res.Width = width
	// The hint is about the text: the lines before it may be left out later.
	most := 0
	for _, l := range res.Lines[len(src.Head):] {
		if core.Clipped(l, width) {
			most = max(most, utf8.RuneCountInString(l))
		}
	}
	longest, clipped = min(longest, most), clipped && most > 0
	if longest > 0 {
		res.Footer = append(res.Footer, core.WidthHint(longest)+again)
	} else if clipped {
		res.Footer = append(res.Footer, "hint: long lines are clipped; --find REGEX shows the parts that match"+again)
	}
	return res, first, last
}

// trouble is a page and what its text does not have.
type trouble struct {
	page int
	pdffile.PageText
}

// notes tells the reader what the text does not have, and puts it in d.
func notes(gaps []trouble, chosen int, d map[string]any) []string {
	collect := func(key string, letters func(trouble) int) (pages []int, sum int) {
		for _, t := range gaps {
			if n := letters(t); n > 0 {
				pages, sum = append(pages, t.page), sum+n
			}
		}
		if pages != nil {
			d[key] = core.Ranges(pages, 0)
		}
		return pages, sum
	}
	is := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	var out []string
	if none, _ := collect("without_text", func(t trouble) int {
		return is(t.Lines == nil && !t.Broken && t.Beyond+t.Hidden == 0)
	}); none != nil {
		where := pageList(none)
		if len(none) == chosen && chosen > 1 {
			where = "any of the " + count(chosen, "page")
		}
		out = append(out, "note: no text on "+where+": empty, a scan or a drawing; kx pdf does not read pictures")
	}
	if unknown, n := collect("with_unknown_letters", func(t trouble) int { return t.Unknown }); unknown != nil {
		d["unknown_letters"] = n
		out = append(out, fmt.Sprintf("note: %s on %s shown as \ufffd: the file does not say which they are", count(n, "letter"), pageList(unknown)))
	}
	if guessed, n := collect("with_guessed_letters", func(t trouble) int { return t.Guessed }); guessed != nil {
		d["guessed_letters"] = n
		out = append(out, fmt.Sprintf("note: %s on %s may be wrong: the file does not say which they are", count(n, "letter"), pageList(guessed)))
	}
	if broken, _ := collect("unreadable", func(t trouble) int { return is(t.Broken) }); broken != nil {
		out = append(out, "note: kx cannot read all of "+pageList(broken)+": text may be missing")
	}
	if beyond, n := collect("outside", func(t trouble) int { return t.Beyond }); beyond != nil {
		out = append(out, fmt.Sprintf("note: left out: %s outside of the visible area on %s", count(n, "letter"), pageList(beyond)))
	}
	if hidden, n := collect("hidden", func(t trouble) int { return t.Hidden }); hidden != nil {
		out = append(out, fmt.Sprintf("note: left out: %s in layers or notes that are switched off on %s", count(n, "letter"), pageList(hidden)))
	}
	if comments, n := collect("with_comments", func(t trouble) int { return t.Comments }); comments != nil {
		out = append(out, fmt.Sprintf("note: left out: %s on %s that a viewer shows on demand", count(n, "comment"), pageList(comments)))
	}
	return out
}
