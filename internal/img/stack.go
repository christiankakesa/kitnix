// SPDX-License-Identifier: Apache-2.0

package img

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"
	"path/filepath"
	"strings"

	xdraw "golang.org/x/image/draw"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
)

// maxStack bounds the images of one stack call.
const maxStack = 200

// stack joins images into one, --cols per row. Each column is as wide as its
// widest image and each row as high as its highest; images keep their
// proportions and sit at the top left of their cell.
func stack(ctx context.Context, in *core.Input, srcs []string) (*core.Result, error) {
	if len(srcs) < 2 || len(srcs) > maxStack {
		return nil, core.UsageErr("kx img stack a.png b.png -o out.png", "stack takes 2 to %d images, got %d", maxStack, len(srcs))
	}
	for _, f := range []string{"width", "height", "scale", "rect"} {
		if in.IsSet(f) {
			return nil, core.UsageErr("use --max to fit the whole result", "stack does not take --%s", f)
		}
	}
	cols := in.Int("cols")
	if cols < 1 {
		return nil, core.UsageErr("--cols 1 stacks downwards; --cols with the number of images puts them side by side", "bad --cols %d", cols)
	}
	cols = min(cols, len(srcs))
	out, format, err := output(in, "stack", srcs...)
	if err != nil {
		return nil, err
	}
	quality, err := outQuality(in, format)
	if err != nil {
		return nil, err
	}

	// Lay out from the headers alone: a bad input or an impossible size
	// fails before any slow decode, and one image is decoded at a time.
	rows := (len(srcs) + cols - 1) / cols
	infos := make([]*Info, len(srcs))
	sizes := make([]image.Point, len(srcs))
	colW, rowH := make([]int, cols), make([]int, rows)
	for i, src := range srcs {
		data, err := fsx.ReadFile(in.Path(src), maxInput)
		if err != nil {
			return nil, core.PathErr(src, err)
		}
		if infos[i], err = Probe(data, src); err != nil {
			return nil, core.Errf(core.ExitPrecondition, "", "%s: %v", src, err)
		}
		w, h := infos[i].Width, infos[i].Height
		if swapsAxes(infos[i].Orientation) {
			w, h = h, w
		}
		sizes[i] = image.Pt(w, h)
		colW[i%cols], rowH[i/cols] = max(colW[i%cols], w), max(rowH[i/cols], h)
	}
	xs, ys := edges(colW), edges(rowH)
	fullW, fullH := xs[cols], ys[rows]
	scale := 1.0
	if in.IsSet("max") {
		m := in.Int("max")
		if m < 1 {
			return nil, core.UsageErr("", "--max must be at least 1")
		}
		scale = math.Min(1, float64(m)/float64(max(fullW, fullH)))
	}
	at := func(v int) int { return int(math.Round(float64(v) * scale)) }
	w, h := max(1, at(fullW)), max(1, at(fullH))
	if TooBig(w, h) {
		return nil, core.Errf(core.ExitLimit, "add --max, e.g. --max 2000", "output %dx%d is over 100 megapixels", w, h)
	}

	canvas := image.NewNRGBA(image.Rect(0, 0, w, h))
	var notes []string
	for i, src := range srcs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := fsx.ReadFile(in.Path(src), maxInput)
		if err != nil {
			return nil, core.PathErr(src, err)
		}
		pic, err := load(data, infos[i])
		if err != nil {
			return nil, err
		}
		if n := pic.count(); n > 1 {
			notes = append(notes, fmt.Sprintf("%s: first frame only (of %d)", filepath.ToSlash(src), n))
		}
		m, err := pic.first()
		if err != nil {
			return nil, err
		}
		x, y := xs[i%cols], ys[i/cols]
		// Scaled edges, so neighbours meet without a gap or an overlap.
		r := image.Rect(at(x), at(y), at(x+sizes[i].X), at(y+sizes[i].Y))
		if r.Empty() {
			continue // under half a pixel at this --max
		}
		if scale == 1 {
			draw.Draw(canvas, r, m, m.Bounds().Min, draw.Src)
		} else {
			xdraw.CatmullRom.Scale(canvas, r, m, m.Bounds(), draw.Src, nil)
		}
	}
	line, size, more, err := save(ctx, in, canvas, out, format, quality)
	if err != nil {
		return nil, err
	}
	if scale < 1 {
		notes = append(notes, fmt.Sprintf("scaled down from %dx%d", fullW, fullH))
	}
	notes = append(notes, more...)
	lines := []string{line, fmt.Sprintf("stacked %d images, %d per row", len(srcs), cols)}
	if len(notes) > 0 {
		lines = append(lines, "note: "+strings.Join(notes, "; "))
	}
	return &core.Result{Lines: lines, Data: map[string]any{
		"out": map[string]any{"path": filepath.ToSlash(out), "format": format, "width": w, "height": h, "bytes": size},
		"in":  infos, "cols": cols, "rows": rows, "notes": nonNil(notes),
	}}, nil
}

// save writes an image to --out. It returns the line that says so, the size of
// the file and notes.
func save(ctx context.Context, in *core.Input, m *image.NRGBA, out, format string, quality int) (line string, size int, notes []string, err error) {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	encoded, detail, notes, err := encode(ctx, &picture{still: m, w: w, h: h}, format,
		encodeOptions{quality: quality, lossless: in.Bool("lossless")})
	if err != nil {
		var ke *core.Error
		if errors.As(err, &ke) {
			return "", 0, nil, err
		}
		return "", 0, nil, core.Errf(core.ExitInternal, "", "encoding %s: %v", format, err)
	}
	if err := fsx.WriteFileAtomic(in.Path(out), encoded, 0o644); err != nil {
		return "", 0, nil, core.PathErr(out, err)
	}
	if detail != "" {
		detail = ", " + detail
	}
	return fmt.Sprintf("ok %s: %s %dx%d%s, %s", filepath.ToSlash(out), format, w, h, detail, fsx.HumanSize(int64(len(encoded)))), len(encoded), notes, nil
}

// edges returns where each part starts, and the total as the last element.
func edges(parts []int) []int {
	out := make([]int, len(parts)+1)
	for i, p := range parts {
		out[i+1] = out[i] + p
	}
	return out
}
