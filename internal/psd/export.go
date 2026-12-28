// SPDX-License-Identifier: Apache-2.0

package psd

import (
	"context"
	"fmt"
	"image"
	"path/filepath"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/img"
	"github.com/christiankakesa/kitnix/internal/psd/psdfile"
)

// maxWebP is the largest side of a WebP picture.
const maxWebP = 16383

func export(ctx context.Context, in *core.Input, src string) (*core.Result, error) {
	out := in.String("out")
	switch {
	case out == "":
		return nil, core.UsageErr("add -o <file>.png", "export needs --out")
	case !img.IsOutExt(filepath.Ext(out)) || strings.EqualFold(filepath.Ext(out), ".gif"):
		return nil, core.UsageErr("use .png, .webp or .jpg", "export cannot write %q", out)
	}
	if err := free(in, out); err != nil {
		return nil, err
	}
	if err := notInput(in, out, []string{src}); err != nil {
		return nil, err
	}
	f, err := open(in, src)
	if err != nil {
		return nil, err
	}
	p, err := paint(ctx, in, src, f)
	if err != nil {
		return nil, err
	}
	m, said := p.m, p.said
	place := ""
	if in.Bool("crop") {
		r := painted(m)
		if r.Empty() {
			return nil, core.Errf(core.ExitNoMatch, "kx psd info "+core.Quote(src)+" lists the layers", "%s: nothing is painted there", filepath.ToSlash(src))
		}
		m = m.SubImage(r).(*image.NRGBA)
		place = fmt.Sprintf(" at %d,%d", r.Min.X, r.Min.Y)
	}
	if ext := strings.ToLower(filepath.Ext(out)); (ext == ".jpg" || ext == ".jpeg") && !m.Opaque() {
		said = append(said, "a JPEG has no transparency: on white")
	}
	b, err := encodeStill(ctx, m, out)
	if err != nil {
		return nil, err
	}
	if err := fsx.WriteFileAtomic(in.Path(out), b, 0o644); err != nil {
		return nil, core.PathErr(out, err)
	}

	size := m.Bounds()
	lines := []string{fmt.Sprintf("ok %s: %dx%d%s, %s", filepath.ToSlash(out), size.Dx(), size.Dy(), place, fsx.HumanSize(int64(len(b))))}
	lines = append(lines, p.merged(src)...)
	for _, s := range said {
		lines = append(lines, "note: "+s)
	}
	lines = append(lines, missingNote(p.missing)...)
	return &core.Result{Lines: lines, Data: map[string]any{
		"path": filepath.ToSlash(out), "width": size.Dx(), "height": size.Dy(), "x": size.Min.X, "y": size.Min.Y, "bytes": len(b),
		"layers": nonNil(p.numbers), "hidden": nonNil(p.hidden), "not_drawn": p.missing, "notes": nonNil(said),
	}}, nil
}

// encodeStill encodes a picture as the extension of its file says.
func encodeStill(ctx context.Context, m *image.NRGBA, out string) ([]byte, error) {
	if w, h := m.Rect.Dx(), m.Rect.Dy(); strings.EqualFold(filepath.Ext(out), ".webp") && max(w, h) > maxWebP {
		return nil, core.Errf(core.ExitLimit, "use .png", "%dx%d is too large for WebP, which ends at %d pixels a side", w, h, maxWebP)
	}
	b, err := img.EncodeStill(ctx, m, filepath.Ext(out), 0)
	if ctx.Err() != nil { // PNG and JPEG go on to their end
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, core.Errf(core.ExitInternal, "", "encoding %s: %v", filepath.ToSlash(out), err)
	}
	return b, nil
}

// painting is the picture of the chosen layers, and what there is to say
// about it.
type painting struct {
	*selection
	m     *image.NRGBA
	asked bool // for these layers
	said  []string
}

// paint merges the layers that --layers asks for, or all visible ones.
func paint(ctx context.Context, in *core.Input, src string, f *psdfile.File) (*painting, error) {
	p := &painting{selection: &selection{missing: map[string][]int{}}, asked: in.IsSet("layers")}
	var err error
	switch {
	case len(f.Layers) == 0 && p.asked:
		return nil, core.UsageErr("without --layers, its finished picture is taken", "%s has no layers", filepath.ToSlash(src))
	case len(f.Layers) == 0:
		p.m, err = f.Stored()
		p.said = append(p.said, "the file has no layers: this is its finished picture")
	default:
		if p.selection, err = choose(f, in.Strings("layers")); err != nil {
			return nil, err
		}
		p.m, err = f.Merge(ctx, p.draw)
	}
	if err != nil {
		return nil, fileErr(src, err)
	}
	if p.asked {
		p.said = append(p.said, p.notes...)
	} else if len(f.Layers) > 0 {
		p.said = append(p.said, compare(f, p.m)...)
	}
	if len(p.hidden) > 0 {
		p.said = append(p.said, "left out, as they are hidden: "+numbers(p.hidden)+"; name one by itself to draw it")
	}
	return p, nil
}

// merged says which layers the picture shows.
func (p *painting) merged(src string) []string {
	src = filepath.ToSlash(src)
	switch n := len(p.numbers); {
	case n == 0:
		return nil
	case p.asked:
		return []string{fmt.Sprintf("merged %s of %s: %s", count(n, "layer"), src, numbers(p.numbers))}
	case n == 1:
		return []string{"merged the only visible layer of " + src}
	default:
		return []string{fmt.Sprintf("merged all %s of %s", count(n, "visible layer"), src)}
	}
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// compare says how far the merged picture is from the finished one that the
// painting tool stored, if that is more than rounding.
func compare(f *psdfile.File, m *image.NRGBA) []string {
	stored, err := f.Stored()
	if err != nil {
		return []string{"not checked: the finished picture in the file cannot be read"}
	}
	n, where := psdfile.Differ(m, stored)
	share := float64(n) / float64(f.Width*f.Height) * 100
	switch {
	case share <= 0.01:
		return nil
	case psdfile.Blank(stored): // as some tools store it
		return []string{"not checked: the finished picture in the file is blank"}
	}
	return []string{fmt.Sprintf("%.2f%% of the pixels differ from the finished picture that the file stores, all inside %d,%d,%d,%d",
		share, where.Min.X, where.Min.Y, where.Dx(), where.Dy())}
}

// painted is the smallest region with everything that is not transparent.
func painted(m *image.NRGBA) image.Rectangle {
	var r image.Rectangle
	for y := range m.Rect.Dy() {
		first, last := -1, -1
		for x := range m.Rect.Dx() {
			if m.Pix[y*m.Stride+4*x+3] != 0 {
				if first < 0 {
					first = x
				}
				last = x
			}
		}
		if first >= 0 {
			r = r.Union(image.Rect(first, y, last+1, y+1))
		}
	}
	return r
}
