// SPDX-License-Identifier: Apache-2.0

// Package pdf implements `kx pdf`: what a PDF file is, and whether it has text.
// The format itself is in pdffile.
package pdf

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/pdf/pdffile"
)

const (
	maxInput  = 1 << 30    // bytes of a file, which is read as a whole
	maxMemory = 1536 << 20 // that reading a file may take beside it
	maxWords  = 300        // characters of a title and the like
)

// Command returns `kx pdf`.
func Command() *core.Command {
	return &core.Command{
		Name:    "pdf",
		Summary: "what a PDF file is: pages, title, which pages have text, encrypted or not (info); it does not show the text",
		Args: []core.Arg{
			{Name: "action", Usage: "info", Required: true, Values: []string{"info"}},
			{Name: "path", Usage: "PDF file", Required: true},
		},
		Flags: []core.Flag{
			{Name: "timeout", Short: "t", Kind: core.Duration, Default: "1m", Usage: "stop after this long; 0 = never"},
		},
		Examples: []string{"kx pdf info standard.pdf"},
		Run:      run,
	}
}

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	action, src := in.Arg(0), in.Arg(1)
	if action != "info" {
		return nil, core.UsageErr("actions: info", "unknown action %q", action)
	}
	limit := in.Duration("timeout")
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	data, err := fsx.ReadFile(in.Path(src), maxInput)
	if err != nil {
		return nil, core.PathErr(src, err)
	}
	ctx, stop := core.LimitMemory(ctx, maxMemory)
	defer stop()
	res, err := info(ctx, src, data)
	switch {
	case err == nil:
		return res, nil
	case errors.Is(context.Cause(ctx), core.ErrMemory):
		return nil, core.Errf(core.ExitLimit, "", "%s: reading it takes over %s of memory", filepath.ToSlash(src), fsx.HumanSize(maxMemory))
	case errors.Is(err, context.DeadlineExceeded):
		return nil, core.Errf(core.ExitTimeout, "raise --timeout", "%s: %s not done in %s", filepath.ToSlash(src), action, limit)
	}
	return nil, fileErr(src, err)
}

// fileErr is an error of pdffile as kx reports it.
func fileErr(src string, err error) error {
	code, next := core.ExitInternal, ""
	switch {
	case errors.Is(err, pdffile.ErrNotPDF):
		return core.Errf(core.ExitPrecondition, "kx read "+core.Quote(src)+" shows what it is", "%s is not a PDF file", filepath.ToSlash(src))
	case errors.Is(err, pdffile.ErrDamaged):
		code, next = core.ExitPrecondition, "the file may be cut off: get it again"
	case errors.Is(err, pdffile.ErrUnsupported):
		code = core.ExitPrecondition
	case errors.Is(err, pdffile.ErrLimit):
		code = core.ExitLimit
	case errors.Is(err, context.Canceled):
		return err
	}
	return core.Errf(code, next, "%s: %v", filepath.ToSlash(src), err)
}

func info(ctx context.Context, src string, data []byte) (*core.Result, error) {
	f, err := pdffile.Open(ctx, data)
	if err != nil {
		return nil, err
	}
	about, err := f.About(ctx)
	if err != nil {
		return nil, err
	}
	d := map[string]any{"path": filepath.ToSlash(src), "version": f.Version, "encrypted": f.Encrypted}
	res := &core.Result{Data: d}
	pages := "number of pages unknown"
	if f.PagesKnown() {
		pages = count(len(f.Pages), "page")
		d["pages"] = len(f.Pages)
	}
	head := []string{"PDF " + words(f.Version), pages}
	if f.Version == "" {
		head[0] = "PDF"
	}
	if s := sizes(f.Pages); s != "" {
		head = append(head, s)
		d["width"], d["height"] = f.Pages[0].Width, f.Pages[0].Height
	}
	res.Lines = []string{filepath.ToSlash(src) + ": " + strings.Join(head, ", ")}
	for _, v := range []struct{ key, value string }{
		{"title", about.Title}, {"author", about.Author}, {"subject", about.Subject}, {"creator", about.Creator}, {"producer", about.Producer},
	} {
		if v.value != "" {
			res.Lines = append(res.Lines, v.key+": "+words(v.value))
			d[v.key] = clip(v.value)
		}
	}
	if f.Encrypted {
		res.Lines = append(res.Lines, "encrypted: kx cannot read its text or its title")
	} else {
		line, err := texts(ctx, f, d)
		if err != nil {
			return nil, err
		}
		res.Lines = append(res.Lines, line)
	}
	// Known only now: the objects of a page are read when its text is looked for.
	d["rebuilt"], d["damaged"] = f.Rebuilt, f.Damaged || f.Rebuilt
	if f.Damaged && !f.Rebuilt {
		res.Notes = append(res.Notes, "note: the file is damaged: some of its objects cannot be read, and something may be missing")
	}
	if f.Rebuilt {
		res.Notes = append(res.Notes, "note: the file is damaged: its table of objects is missing or wrong, and kx looked for the objects instead; something may be missing")
	}
	if f.PagesKnown() && f.Declared != len(f.Pages) {
		res.Notes = append(res.Notes, fmt.Sprintf("note: the file says that it has %s; %d can be found", count(f.Declared, "page"), len(f.Pages)))
	}
	return res, nil
}

// texts says which pages have text.
func texts(ctx context.Context, f *pdffile.File, d map[string]any) (string, error) {
	var none, unknown []int
	for i, p := range f.Pages {
		t, err := f.Text(ctx, p)
		if err != nil {
			return "", err
		}
		switch t {
		case pdffile.NoText:
			none = append(none, i+1)
		case pdffile.UnknownText:
			unknown = append(unknown, i+1)
		case pdffile.HasText:
		}
	}
	all := len(f.Pages)
	has := all - len(none) - len(unknown)
	d["pages_with_text"] = has
	var s string
	switch {
	case has == all:
		return "text: on every page", nil
	case len(none) == all:
		d["without_text"] = core.Ranges(none, 0)
		return "text: none; the pages may be scans or drawings", nil
	default:
		s = fmt.Sprintf("text: on %d of %s", has, count(all, "page"))
	}
	if none != nil {
		d["without_text"] = core.Ranges(none, 0)
		s += "; none on " + pageList(none)
	}
	if unknown != nil {
		d["unreadable"] = core.Ranges(unknown, 0)
		s += "; kx cannot read all of " + pageList(unknown)
	}
	return s, nil
}

func pageList(ns []int) string {
	if len(ns) == 1 {
		return "page " + strconv.Itoa(ns[0])
	}
	return "pages " + core.Ranges(ns, core.ShownRanges)
}

// sizes is the size of the first page, and how many others there are, or "" if
// it makes no sense.
func sizes(pages []*pdffile.Page) string {
	if len(pages) == 0 || !(pages[0].Width > 0 && pages[0].Width < 1e7 && pages[0].Height > 0 && pages[0].Height < 1e7) {
		return ""
	}
	seen := map[string]bool{}
	first := ""
	for _, p := range pages {
		s := fmt.Sprintf("%.0fx%.0f pt", p.Width, p.Height)
		if first == "" {
			first = s
		}
		seen[s] = true
	}
	if len(seen) > 1 {
		return first + " and " + count(len(seen)-1, "other size")
	}
	return first
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

// words shows a text of the file on one line, quoted if it has characters that
// are not for reading.
func words(s string) string {
	s = clip(s)
	if strings.ContainsFunc(s, func(c rune) bool { return !unicode.IsPrint(c) }) {
		return strconv.Quote(s)
	}
	return s
}

func clip(s string) string {
	n := 0
	for i := range s {
		if n++; n > maxWords {
			return s[:i] + "…"
		}
	}
	return s
}
