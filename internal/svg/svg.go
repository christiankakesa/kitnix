// SPDX-License-Identifier: Apache-2.0

// Package svg implements `kx svg render`: SVG to PNG (or JPEG, WebP)
// with an in-house renderer. Shapes, paths, strokes (dashes, joins,
// caps, markers), gradients, clip paths, masks, group opacity, nested
// viewports, <use>/<symbol>, CSS (<style>, selectors, specificity),
// embedded raster images and text (embedded Liberation-metric fonts)
// are drawn; filters, patterns and HTML are not, and the output says so.
package svg

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/img"
)

// maxInput bounds the SVG file read into memory.
const maxInput = 64 << 20

// Command returns `kx svg`.
func Command() *core.Command {
	return &core.Command{
		Name:    "svg",
		Summary: "render SVG to PNG, JPEG or WebP (pure Go; says what it could not draw)",
		Args: []core.Arg{
			{Name: "action", Usage: "render", Required: true, Values: []string{"render"}},
			{Name: "path", Usage: "SVG file(s); without -o each goes to <name>.png", Required: true, Variadic: true},
		},
		Flags: []core.Flag{
			{Name: "out", Short: "o", Kind: core.String, Usage: "output file (.png, .jpg, .webp); one input only"},
			{Name: "width", Kind: core.Int, Usage: "output width in pixels (height follows the aspect ratio)"},
			{Name: "height", Kind: core.Int, Usage: "output height (with --width: fit inside, centered)"},
			{Name: "background", Kind: core.String, Usage: "fill behind the drawing, e.g. white (default transparent; JPEG white)"},
			{Name: "force", Kind: core.Bool, Usage: "replace existing output files"},
			{Name: "timeout", Short: "t", Kind: core.Duration, Default: "1m", Usage: "stop after this long; 0 = never"},
		},
		Examples: []string{"kx svg render graph.svg --width 1200", "kx svg render icons/*.svg --width 64 --force", "kx svg render chart.svg -o chart.webp --background white"},
		Access:   access,
		Run:      run,
	}
}

// access is each SVG file, and the picture made of it.
func access(in *core.Input) (list []gate.Access) {
	for _, src := range in.Args[1:] {
		list = append(append(list, in.Access(gate.Read, false, src)...), in.Access(gate.Write, false, picture(in, src))...)
	}
	return list
}

// picture is the file that src is rendered to.
func picture(in *core.Input, src string) string {
	if out := in.String("out"); out != "" {
		return out
	}
	return strings.TrimSuffix(src, filepath.Ext(src)) + ".png"
}

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	action, paths := in.Arg(0), in.Args[1:]
	if action != "render" {
		return nil, core.UsageErr("actions: render", "unknown action %q", action)
	}
	out := in.String("out")
	if out != "" && len(paths) > 1 {
		return nil, core.UsageErr("drop -o to write <name>.png next to each input", "-o takes one input, got %d", len(paths))
	}
	if out != "" && !img.IsOutExt(filepath.Ext(out)) {
		return nil, core.UsageErr("use .png, .jpg or .webp", "unknown image extension %q", filepath.Ext(out))
	}
	w, h := in.Int("width"), in.Int("height")
	if w < 0 || h < 0 {
		return nil, core.UsageErr("", "--width and --height must be positive")
	}
	opt := Options{Width: w, Height: h}
	if bg := in.String("background"); bg != "" {
		c, ok := ParseColor(bg)
		if !ok {
			return nil, core.UsageErr("a CSS color: white, #fff, rgb(255 255 255)", "--background: unknown color %q", bg)
		}
		opt.Background = c
	}
	if d := in.Duration("timeout"); d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	res := &core.Result{}
	var items []any
	failed := 0
	var firstErr error
	for _, src := range paths {
		lines, data, err := renderOne(ctx, in, src, picture(in, src), opt)
		if err != nil {
			if len(paths) == 1 {
				return nil, err
			}
			failed++
			if firstErr == nil {
				firstErr = err
			}
			res.Lines = append(res.Lines, "error: "+err.Error())
			items = append(items, map[string]string{"path": filepath.ToSlash(src), "error": err.Error()})
			continue
		}
		res.Lines = append(res.Lines, lines...)
		items = append(items, data)
	}
	if len(paths) == 1 {
		res.Data = items[0]
	} else {
		res.Data = map[string]any{"files": items}
	}
	if failed > 0 {
		res.Footer = []string{fmt.Sprintf("%d of %d files not rendered", failed, len(paths))}
		// As kx read: the first failure's code, even if others rendered.
		var ce *core.Error
		res.Exit = core.ExitPrecondition
		if errors.As(firstErr, &ce) {
			res.Exit = ce.Code
		}
	}
	return res, nil
}

func renderOne(ctx context.Context, in *core.Input, src, dst string, opt Options) ([]string, map[string]any, error) {
	if same(in.Path(src), in.Path(dst)) {
		return nil, nil, core.UsageErr("choose another -o", "%s would overwrite its input", dst)
	}
	if _, err := in.Gate.Stat(in.Path(dst)); err == nil && !in.Bool("force") {
		return nil, nil, core.UsageErr("pass --force to replace it, or choose another -o", "%s already exists", dst)
	}
	fi, err := in.Gate.Stat(in.Path(src))
	if err != nil {
		return nil, nil, core.PathErr(src, err)
	}
	if fi.IsDir() {
		return nil, nil, core.Errf(core.ExitUsage, "pass SVG files, e.g. dir/*.svg", "%s is a directory", src)
	}
	if fi.Size() > maxInput {
		return nil, nil, core.Errf(core.ExitLimit, "", "%s: %s is over the %s input limit", src, fsx.HumanSize(fi.Size()), fsx.HumanSize(maxInput))
	}
	data, err := in.Gate.ReadFile(in.Path(src), maxInput)
	if err != nil {
		return nil, nil, core.PathErr(src, err)
	}
	if strings.EqualFold(filepath.Ext(dst), ".jpg") || strings.EqualFold(filepath.Ext(dst), ".jpeg") {
		if opt.Background == nil {
			opt.Background = &rgba{1, 1, 1, 1} // JPEG has no transparency
		}
	}
	m, rep, err := Render(ctx, data, opt)
	if err != nil {
		switch {
		case ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
			const less = "render smaller with --width"
			return nil, nil, core.TimeErr("raise --timeout, or "+less, less, "%s: not rendered in %s", src, in.Duration("timeout"))
		case IsLimit(err):
			hint := "render smaller with --width"
			return nil, nil, core.Errf(core.ExitLimit, hint, "%s: %v", src, err)
		case errors.Is(err, errInternal):
			return nil, nil, core.Errf(core.ExitInternal, "a kx bug: please report it with the file", "%s: %v", src, err)
		}
		return nil, nil, core.Errf(core.ExitPrecondition, "", "%s: %v", src, err)
	}
	b, err := img.EncodeStill(ctx, m, filepath.Ext(dst), 0)
	if err != nil {
		return nil, nil, core.Errf(core.ExitInternal, "", "encoding image: %v", err)
	}
	if err := in.Gate.WriteFile(in.Path(dst), b, 0o644); err != nil {
		return nil, nil, core.PathErr(dst, err)
	}
	scale := float64(rep.Width) / rep.DocW
	line := fmt.Sprintf("ok %s: %dx%d, %s (from %s, %s x %s px", filepath.ToSlash(dst), rep.Width, rep.Height,
		fsx.HumanSize(int64(len(b))), filepath.ToSlash(src), short(rep.DocW), short(rep.DocH))
	if s := short(scale); s != "1" {
		line += ", scale " + s
	}
	line += ")"
	lines := []string{line}
	notes := describeNotes(rep)
	if notes != "" {
		lines = append(lines, "  "+notes)
	}
	data2 := map[string]any{
		"path": filepath.ToSlash(dst), "width": rep.Width, "height": rep.Height, "bytes": len(b),
		"source":    map[string]any{"path": filepath.ToSlash(src), "width": rep.DocW, "height": rep.DocH},
		"not_drawn": noteData(rep), "missing_glyphs": rep.Missing, "fonts_replaced": rep.Fonts,
	}
	return lines, data2, nil
}

func short(f float64) string {
	s := fmt.Sprintf("%.2f", f)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s
}

func same(a, b string) bool {
	ra, err1 := filepath.Abs(a)
	rb, err2 := filepath.Abs(b)
	return err1 == nil && err2 == nil && ra == rb
}

// noteText says, in a few words, what each note means for the picture.
var noteText = map[string]string{
	"filter":                      "filters with unsupported effects not applied",
	"CSS filter function":         "CSS filter functions not applied",
	"foreignObject":               "HTML (foreignObject) not drawn",
	"foreignObject as plain text": "HTML labels drawn as plain centered text",
	"textPath":                    "text on a missing path drawn straight",
	"external image":              "external images not loaded (data: URIs only)",
	"external reference":          "references to other files not loaded",
	"SVG inside <image>":          "SVG inside <image> not drawn",
	"unreadable image":            "unreadable embedded images",
	"animation":                   "animation ignored (static frame)",
	"clip-path shape":             "CSS clip-path shapes not applied",
}

func describeNotes(rep *Report) string {
	keys := make([]string, 0, len(rep.Notes))
	for k := range rep.Notes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		t := noteText[k]
		if t == "" {
			t = k
		}
		parts = append(parts, fmt.Sprintf("%s (%d)", t, rep.Notes[k]))
	}
	if rep.Missing > 0 {
		parts = append(parts, fmt.Sprintf("%d characters not in the embedded fonts, drawn as boxes", rep.Missing))
	}
	if len(rep.Fonts) > 0 {
		parts = append(parts, replacedFonts(rep.Fonts))
	}
	if len(parts) == 0 {
		return ""
	}
	return "note: " + strings.Join(parts, "; ")
}

// replacedFonts lists the fonts that text was not drawn with.
func replacedFonts(fonts map[string]string) string {
	const most = 5
	var list []string
	for _, name := range slices.Sorted(maps.Keys(fonts)) {
		if len(list) == most {
			list = append(list, fmt.Sprintf("%d more", len(fonts)-most))
			break
		}
		list = append(list, fmt.Sprintf("%q (as %s)", core.ClipLine(name, 40), fonts[name]))
	}
	return "fonts replaced by the embedded ones: " + strings.Join(list, ", ")
}

func noteData(rep *Report) map[string]int {
	out := map[string]int{}
	for k, v := range rep.Notes {
		out[k] = v
	}
	return out
}
