// SPDX-License-Identifier: Apache-2.0

package psd

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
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
	if _, err := os.Stat(in.Path(out)); err == nil && !in.Bool("force") {
		return nil, core.UsageErr("pass --force to replace it, or choose another -o", "%s already exists", filepath.ToSlash(out))
	}
	limit := in.Duration("timeout")
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	late := core.Errf(core.ExitTimeout, "raise --timeout, or choose fewer --layers", "%s: not exported in %s", filepath.ToSlash(src), limit)
	f, err := open(in, src)
	if err != nil {
		return nil, err
	}
	chosen := &selection{missing: map[string][]int{}}
	asked := in.IsSet("layers")
	switch {
	case len(f.Layers) == 0 && asked:
		return nil, core.UsageErr("without --layers, export gives its finished picture", "%s has no layers", filepath.ToSlash(src))
	case len(f.Layers) > 0:
		if chosen, err = choose(f, in.Strings("layers")); err != nil {
			return nil, err
		}
	}

	var m *image.NRGBA
	var said []string
	if len(f.Layers) == 0 {
		m, err = f.Stored()
		said = append(said, "the file has no layers: this is its finished picture")
	} else {
		m, err = f.Merge(ctx, chosen.draw)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, late
	}
	if err != nil {
		return nil, fileErr(src, err)
	}
	if asked {
		said = append(said, chosen.notes...)
	} else if len(f.Layers) > 0 {
		said = append(said, compare(f, m)...)
	}
	place := ""
	if in.Bool("crop") {
		r := painted(m)
		if r.Empty() {
			return nil, core.Errf(core.ExitNoMatch, "kx psd info "+core.Quote(src)+" lists the layers", "%s: nothing is painted there", filepath.ToSlash(src))
		}
		m = m.SubImage(r).(*image.NRGBA)
		place = fmt.Sprintf(" at %d,%d", r.Min.X, r.Min.Y)
	}
	switch ext := strings.ToLower(filepath.Ext(out)); {
	case ext == ".webp" && max(m.Rect.Dx(), m.Rect.Dy()) > maxWebP:
		return nil, core.Errf(core.ExitLimit, "use .png", "%dx%d is too large for WebP, which ends at %d pixels a side", m.Rect.Dx(), m.Rect.Dy(), maxWebP)
	case (ext == ".jpg" || ext == ".jpeg") && !m.Opaque():
		said = append(said, "a JPEG has no transparency: on white")
	}
	b, err := img.EncodeStill(ctx, m, filepath.Ext(out), 0)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) { // PNG and JPEG go on to their end
		return nil, late
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, core.Errf(core.ExitInternal, "", "encoding image: %v", err)
	}
	if err := fsx.WriteFileAtomic(in.Path(out), b, 0o644); err != nil {
		return nil, core.PathErr(out, err)
	}

	size := m.Bounds()
	lines := []string{fmt.Sprintf("ok %s: %dx%d%s, %s", filepath.ToSlash(out), size.Dx(), size.Dy(), place, fsx.HumanSize(int64(len(b))))}
	switch n := len(chosen.numbers); {
	case n > 0 && asked:
		lines = append(lines, fmt.Sprintf("merged %s of %s: %s", count(n, "layer"), filepath.ToSlash(src), numbers(chosen.numbers)))
	case n == 1:
		lines = append(lines, "merged the only visible layer of "+filepath.ToSlash(src))
	case n > 0:
		lines = append(lines, fmt.Sprintf("merged all %s of %s", count(n, "visible layer"), filepath.ToSlash(src)))
	}
	if len(chosen.hidden) > 0 {
		said = append(said, "left out, as they are hidden: "+numbers(chosen.hidden)+"; name one by itself to draw it")
	}
	for _, s := range said {
		lines = append(lines, "note: "+s)
	}
	lines = append(lines, missingNote(chosen.missing)...)
	return &core.Result{Lines: lines, Data: map[string]any{
		"path": filepath.ToSlash(out), "width": size.Dx(), "height": size.Dy(), "x": size.Min.X, "y": size.Min.Y, "bytes": len(b),
		"layers": nonNil(chosen.numbers), "hidden": nonNil(chosen.hidden), "not_drawn": chosen.missing, "notes": nonNil(said),
	}}, nil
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
