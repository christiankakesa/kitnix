// SPDX-License-Identifier: Apache-2.0

// Package psd implements `kx psd`: list the layers of a PSD file, merge chosen
// ones into a picture, cut that into parts, and make a PSD from pictures. The
// format itself is in psdfile.
package psd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/img"
	"github.com/christiankakesa/kitnix/internal/psd/psdfile"
)

// maxInput bounds a PSD file, which is read as a whole.
const maxInput = 1 << 30

// Command returns `kx psd`.
func Command() *core.Command {
	return &core.Command{
		Name:    "psd",
		Summary: "layers of a PSD file: list them (info), merge some into a PNG (export), cut the picture into parts (cut), make a PSD from pictures (write)",
		Args: []core.Arg{
			{Name: "action", Usage: "info (list the layers, back first), export (merge layers into a picture), cut (cut the picture into named parts) or write (a new PSD, a layer per picture)", Required: true, Values: []string{"info", "export", "cut", "write"}},
			{Name: "path", Usage: "PSD file; write: the new one, then the pictures, back first", Required: true, Variadic: true},
		},
		Flags: []core.Flag{
			{Name: "layers", Kind: core.Strings, Usage: "numbers and ranges from info, e.g. 12,14:20; a group's number is all in it (default: all visible)"},
			{Name: "out", Short: "o", Kind: core.String, Usage: "export: output file (.png, .webp, .jpg); cut: a folder, one PNG per part"},
			{Name: "guide", Kind: core.String, Usage: "cut: picture with each part marked in its colour, or text: \"parts tail head\" (back first), then strokes \"head 10 336,186 330,262\" (part, width, points)"},
			{Name: "part", Kind: core.Strings, Usage: "cut: name=#RRGGBB of the guide, or name=mask.png; repeat, back first"},
			{Name: "preview", Kind: core.String, Usage: "cut: picture of the result, each part in a colour; works without -o"},
			{Name: "rect", Kind: core.String, Usage: "cut: enlarge x,y,w,h in the preview, with coordinates and strokes"},
			{Name: "crop", Kind: core.Bool, Usage: "export: only the painted part, not the whole canvas"},
			{Name: "force", Kind: core.Bool, Usage: "replace existing output files"},
			{Name: "timeout", Short: "t", Kind: core.Duration, Default: "1m", Usage: "stop after this long; 0 = never"},
		},
		Examples: []string{"kx psd export hero.psd --layers 12,14:20 -o head.png", "kx psd cut hero.psd --guide strokes.txt --preview look.png -o parts/", "kx psd write new.psd back.png front.png"},
		Access:   access,
		Run:      run,
	}
}

// access is the files that a call reads, and those that it writes. The names of the parts
// that a cut writes can be in the guide: so it is their folder, with all in it.
func access(in *core.Input) []gate.Access {
	src := in.Arg(1)
	switch in.Arg(0) {
	case "info":
		return in.Access(gate.Read, false, src)
	case "export":
		return append(in.Access(gate.Read, false, src), in.Access(gate.Write, false, given(in.String("out"))...)...)
	case "cut":
		read := append([]string{src}, given(in.String("guide"))...)
		for _, spec := range in.Strings("part") {
			if _, value, ok := splitPart(spec); ok && !strings.HasPrefix(value, "#") {
				read = append(read, value)
			}
		}
		list := in.Access(gate.Read, false, read...)
		if out := in.String("out"); out != "" {
			list = append(list, gate.Access{Kind: gate.Write, Given: out, Path: in.Folder(out), Tree: true})
		}
		return append(list, in.Access(gate.Write, false, given(in.String("preview"))...)...)
	case "write":
		return append(in.Access(gate.Write, false, src), in.Access(gate.Read, false, in.Args[2:]...)...)
	}
	return nil
}

// given leaves out the names that a call does not have.
func given(names ...string) []string {
	return slices.DeleteFunc(names, func(s string) bool { return s == "" })
}

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	action, src, more := in.Arg(0), in.Arg(1), in.Args[2:]
	// Which action takes a flag; info takes none.
	takes := []struct{ flag, actions string }{
		{"layers", "export and cut"}, {"out", "export and cut"}, {"timeout", "export, cut and write"}, {"force", "export, cut and write"},
		{"crop", "export"}, {"guide", "cut"}, {"part", "cut"}, {"preview", "cut"}, {"rect", "cut"},
	}
	for _, t := range takes {
		isSwitch := t.flag == "crop" || t.flag == "force"
		if !strings.Contains(t.actions, action) && in.IsSet(t.flag) && (!isSwitch || in.Bool(t.flag)) {
			next := "--" + t.flag + " is for " + t.actions
			if action == "write" && t.flag == "out" {
				next = order
			}
			return nil, core.UsageErr(next, "%s does not take --%s", action, t.flag)
		}
	}
	if len(more) > 0 && slices.Contains([]string{"info", "export", "cut"}, action) {
		return nil, core.UsageErr("one call for each file; only write takes more", "%s takes one PSD file, not %d", action, len(more)+1)
	}
	limit, less := in.Duration("timeout"), "choose fewer --layers"
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	var res *core.Result
	var err error
	switch action {
	case "info":
		return info(in, src)
	case "export":
		res, err = export(ctx, in, src)
	case "cut":
		res, err = cutParts(ctx, in, src)
	case "write":
		less = ""
		res, err = writePSD(ctx, in, src, more)
	default:
		return nil, core.UsageErr("actions: info, export, cut, write", "unknown action %q", action)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		next := "raise --timeout"
		if less != "" {
			next += ", or " + less
		}
		return nil, core.TimeErr(next, less, "%s: %s not done in %s", filepath.ToSlash(src), action, limit)
	}
	return res, err
}

func open(in *core.Input, src string) (*psdfile.File, error) {
	data, err := in.Gate.ReadFile(in.Path(src), maxInput)
	if err != nil {
		return nil, core.PathErr(src, err)
	}
	f, err := psdfile.Parse(data)
	if errors.Is(err, psdfile.ErrNotPSD) {
		next := "kx read " + core.Quote(src) + " shows what it is"
		if img.Sniff(data) != "" {
			next = "kx img info " + core.Quote(src)
		}
		return nil, core.Errf(core.ExitPrecondition, next, "%s is not a PSD file", filepath.ToSlash(src))
	}
	return f, fileErr(src, err)
}

// fileErr is an error of psdfile as kx reports it, or nil.
func fileErr(src string, err error) error {
	if err == nil {
		return nil
	}
	code, next := core.ExitInternal, ""
	switch {
	case errors.Is(err, psdfile.ErrUnsupported):
		code, next = core.ExitPrecondition, "kx psd reads PSD files with 8 bits per channel, RGB or greyscale: save it as one in the painting tool"
	case errors.Is(err, psdfile.ErrDamaged):
		code = core.ExitPrecondition
	case errors.Is(err, psdfile.ErrLimit):
		code = core.ExitLimit
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return core.Errf(code, next, "%s: %v", filepath.ToSlash(src), err)
}

func info(in *core.Input, src string) (*core.Result, error) {
	f, err := open(in, src)
	if err != nil {
		return nil, err
	}
	type entry struct {
		l     *psdfile.Layer
		depth int
	}
	var all []entry
	groups := 0
	missing := map[string][]int{}
	f.Walk(func(l *psdfile.Layer, depth int) {
		all = append(all, entry{l, depth})
		if l.Kind == psdfile.Group {
			groups++
		}
	})
	visible := map[*psdfile.Layer]bool{}
	pick(f.Layers, visible)
	for _, e := range all {
		if !visible[e.l] {
			continue
		}
		for _, k := range e.l.NotDrawn() {
			missing[k] = append(missing[k], e.l.Number)
		}
	}
	head := fmt.Sprintf("%s: %dx%d, %s, 8 bit, %s", filepath.ToSlash(src), f.Width, f.Height, f.Mode, count(len(all)-groups, "layer"))
	if groups > 0 {
		head += " in " + count(groups, "group")
	}
	res := &core.Result{Lines: []string{head}}
	start, end := in.Window(len(all))
	width := 1
	if len(all) > 0 {
		width = digits(all[len(all)-1].l.Number)
	}
	items := []any{}
	for _, e := range all[start:end] {
		res.Lines = append(res.Lines, line(e.l, e.depth, width))
		items = append(items, data(e.l, e.depth, visible[e.l]))
	}
	res.Footer = missingNote(missing)
	if len(all) == 0 {
		res.Footer = []string{"no layers; kx psd export gives the finished picture"}
	}
	res.Data = map[string]any{"path": filepath.ToSlash(src), "width": f.Width, "height": f.Height, "mode": f.Mode.String(), "layers": items, "not_drawn": missing}
	res.Page = core.OffsetPage("layers", start, end, len(all), 1)
	res.Page.Items = "layers"
	return res, nil
}

func digits(n int) int { return len(strconv.Itoa(n)) }

// line shows a layer, its number as wide as the largest one.
func line(l *psdfile.Layer, depth, width int) string {
	s := fmt.Sprintf("%*d  %s%s", width, l.Number, strings.Repeat("  ", depth), name(l.Name))
	if d := details(l); d != "" {
		s += "  " + d
	}
	return s
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

// name shows a layer's name, quoted if one could not tell where it ends.
func name(s string) string {
	if s == "" || strings.TrimSpace(s) != s || strings.Contains(s, "  ") || strings.ContainsFunc(s, func(c rune) bool { return !unicode.IsPrint(c) }) {
		return strconv.Quote(s)
	}
	return s
}

// details says where a layer is, and what is special about it.
func details(l *psdfile.Layer) string {
	var parts []string
	switch {
	case l.Kind == psdfile.Adjustment:
		parts = append(parts, "adjustment: "+l.Rule)
	case l.Kind == psdfile.Group:
	case l.Empty():
		parts = append(parts, "empty")
	default:
		parts = append(parts, fmt.Sprintf("%dx%d at %d,%d", l.Rect.Dx(), l.Rect.Dy(), l.Rect.Min.X, l.Rect.Min.Y))
	}
	if l.Hidden {
		parts = append(parts, "hidden")
	}
	if l.Blend != "norm" {
		parts = append(parts, l.Blend.String())
	}
	if l.Opacity != 255 {
		parts = append(parts, percent(l.Opacity))
	}
	if l.Fill != 255 {
		parts = append(parts, "fill "+percent(l.Fill))
	}
	if l.Kind != psdfile.Adjustment { // which says so already, and which blend mode
		for _, k := range l.NotDrawn() {
			if k != l.Blend.String() {
				parts = append(parts, k)
			}
		}
	}
	return strings.Join(parts, "  ")
}

func percent(v uint8) string { return fmt.Sprintf("%.0f%%", float64(v)/2.55) }

// missingNote says which layers have something that is not drawn.
func missingNote(by map[string][]int) []string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(by)) {
		parts = append(parts, k+" (layer "+core.Ranges(by[k], core.ShownRanges)+")")
	}
	if parts == nil {
		return nil
	}
	return []string{"note: kx does not draw: " + strings.Join(parts, ", ")}
}

func data(l *psdfile.Layer, depth int, visible bool) map[string]any {
	kind := "layer"
	switch l.Kind {
	case psdfile.Group:
		kind = "group"
	case psdfile.Adjustment:
		kind = "adjustment"
	case psdfile.Pixels:
	}
	m := map[string]any{"number": l.Number, "name": l.Name, "kind": kind, "depth": depth, "hidden": l.Hidden, "visible": visible,
		"opacity": l.Opacity, "fill": l.Fill, "blend": l.Blend.String()}
	if l.Kind == psdfile.Pixels && !l.Empty() {
		m["rect"] = []int{l.Rect.Min.X, l.Rect.Min.Y, l.Rect.Dx(), l.Rect.Dy()}
	}
	if s := l.NotDrawn(); len(s) > 0 {
		m["not_drawn"] = s
	}
	return m
}

// pick adds the layers that are switched on, and that are in groups that are.
func pick(ls []*psdfile.Layer, to map[*psdfile.Layer]bool) {
	for _, l := range ls {
		if !l.Hidden {
			to[l] = true
			pick(l.Layers, to)
		}
	}
}
