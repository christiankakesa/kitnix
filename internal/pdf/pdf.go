// SPDX-License-Identifier: Apache-2.0

// Package pdf implements `kx pdf`: what a PDF file is, and the text in it.
// The format itself is in pdffile.
package pdf

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/find"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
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
		Summary: "the text of a PDF file, page by page (text); its pages, title, and which pages have text (info)",
		Args: []core.Arg{
			{Name: "action", Usage: "text or info", Required: true, Values: []string{"text", "info"}},
			{Name: "path", Usage: "PDF file", Required: true},
		},
		Flags: []core.Flag{
			{Name: "pages", Kind: core.String, Usage: "text: only these pages: N, a:b, a:, -N: or several, 2,5:9"},
			{Name: "find", Kind: core.String, Usage: "text: only the lines matching this RE2 regex, with their page, and -C N lines around (default 2)"},
			// Not in the help: --find names it.
			{Name: "context", Short: "C", Kind: core.Int, Default: "2", Usage: "with --find: lines around", Hidden: true},
			{Name: "width", Kind: core.Int, Default: "300", Usage: "text: characters per line"},
			{Name: "timeout", Short: "t", Kind: core.Duration, Default: "1m", Usage: "stop after this long; 0 = never"},
		},
		Examples: []string{"kx pdf text standard.pdf --pages 3:5", "kx pdf text standard.pdf --find '(?i)page tree'"},
		Access:   func(in *core.Input) []gate.Access { return in.Access(gate.Read, false, in.Arg(1)) },
		Run:      run,
	}
}

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	action, src := in.Arg(0), in.Arg(1)
	var spans []span
	var look *find.Finder
	switch action {
	case "info":
		for _, flag := range []string{"pages", "find", "context", "width"} {
			if in.IsSet(flag) {
				return nil, core.UsageErr("kx pdf text "+core.Quote(src)+" has it", "--%s is not for kx pdf info", flag)
			}
		}
	case "text":
		var err error
		if s := in.String("pages"); s != "" {
			if spans, err = parsePages(s); err != nil {
				return nil, err
			}
		}
		if _, err = in.Width(); err != nil {
			return nil, err
		}
		if look, err = find.New(in); err != nil {
			return nil, err
		}
		if look != nil {
			look.Wrapped = true
		}
	default:
		return nil, core.UsageErr("actions: text, info", "unknown action %q", action)
	}
	data, err := in.Gate.ReadFile(in.Path(src), maxInput)
	if err != nil {
		return nil, core.PathErr(src, err)
	}
	name := filepath.ToSlash(src)
	if action == "text" {
		return Text(ctx, in, Source{Name: name, Data: data, Look: look, Info: map[string]any{"path": name}, Fewer: "choose fewer pages, e.g. --pages 1:100", spans: spans})
	}
	return limited(ctx, in, name, action, "", func(ctx context.Context) (*core.Result, error) { return info(ctx, name, data) })
}

// limited ends work on a PDF that takes more time than --timeout, or too much
// memory. fewer says how to ask for less, or is "".
func limited(ctx context.Context, in *core.Input, name, action, fewer string, work func(context.Context) (*core.Result, error)) (*core.Result, error) {
	limit := in.Duration("timeout")
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	most := cmp.Or(core.MaxMemory(ctx), maxMemory)
	ctx, stop := core.LimitMemory(ctx, most)
	defer stop()
	res, err := work(ctx)
	switch {
	case err == nil:
		return res, nil
	case errors.Is(context.Cause(ctx), core.ErrMemory):
		return nil, core.Errf(core.ExitLimit, fewer, "%s: reading it takes over %s of memory", name, fsx.HumanSize(int64(most)))
	case errors.Is(err, context.DeadlineExceeded):
		next := "raise --timeout"
		if fewer != "" {
			next += ", or " + fewer
		}
		return nil, core.Errf(core.ExitTimeout, next, "%s: %s not done in %s", name, action, limit)
	}
	return nil, fileErr(name, err)
}

// fileErr is an error of pdffile as kx reports it.
func fileErr(src string, err error) error {
	code, next := core.ExitInternal, ""
	var own *core.Error
	switch {
	case errors.As(err, &own):
		return err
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
		d["locked"] = f.Locked != nil
	}
	if f.Locked != nil {
		res.Lines = append(res.Lines, "encrypted: "+f.Locked.Error()+", and kx cannot read its text or its title")
	} else {
		if f.Encrypted {
			d["may_copy"] = f.MayCopy()
			line := "encrypted: opens without a password"
			if !f.MayCopy() {
				line += "; its author does not allow to copy text"
			}
			res.Lines = append(res.Lines, line)
		}
		line, err := texts(ctx, f, d)
		if err != nil {
			return nil, err
		}
		res.Lines = append(res.Lines, line)
	}
	// Known only now: the objects of a page are read when its text is looked for.
	d["rebuilt"], d["damaged"] = f.Rebuilt, f.Damaged || f.Rebuilt
	res.Notes = append(res.Notes, damage(f)...)
	return res, nil
}

// damage says what is wrong with the file.
func damage(f *pdffile.File) []string {
	var out []string
	if f.Damaged && !f.Rebuilt {
		out = append(out, "note: the file is damaged: some of its objects cannot be read, and something may be missing")
	}
	if f.Rebuilt {
		out = append(out, "note: the file is damaged: its table of objects is missing or wrong, and kx looked for the objects instead; something may be missing")
	}
	if f.PagesKnown() && f.Declared != len(f.Pages) {
		out = append(out, fmt.Sprintf("note: the file says that it has %s; %d can be found", count(f.Declared, "page"), len(f.Pages)))
	}
	return out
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
