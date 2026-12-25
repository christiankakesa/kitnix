// SPDX-License-Identifier: Apache-2.0

package img

import (
	"context"
	"fmt"
	"image"
	"math"
	"path/filepath"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
)

// maxMeasures bounds the points and regions of one sample call.
const maxMeasures = 1000

// area is what sample measures in a region. The values are those of what one
// sees: a pixel counts as much as it is opaque.
type area struct {
	r         image.Rectangle
	spec      string
	colour    *Colour // count this one instead
	like      int
	weight    float64
	rgb       [3]float64
	sat, val  float64
	luminance float64
}

// linear is the light of a channel value, from 0 to 1 (sRGB).
var linear = func() (t [256]float64) {
	for i := range t {
		if v := float64(i) / 255; v <= 0.04045 {
			t[i] = v / 12.92
		} else {
			t[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return t
}()

// sample measures one image: the colour at points, and the mean colour of
// regions or how much of them has a colour.
func sample(ctx context.Context, in *core.Input, src string) (*core.Result, error) {
	if err := takes(in, "sample", "at", "rect"); err != nil {
		return nil, err
	}
	ats, rects := in.Strings("at"), in.Strings("rect")
	if n := len(ats) + len(rects); n > maxMeasures {
		return nil, core.Errf(core.ExitLimit, "use several calls", "%d points and regions; the limit is %d", n, maxMeasures)
	}
	points := make([]image.Point, len(ats))
	for i, s := range ats {
		var err error
		if points[i], err = parsePoint(s); err != nil {
			return nil, err
		}
	}
	areas := make([]area, len(rects))
	for i, s := range rects {
		if geom, col, ok := strings.Cut(s, "="); ok {
			c, err := ParseColour(col, s)
			if err != nil {
				return nil, err
			}
			areas[i].spec, areas[i].colour = geom, &c
		} else {
			areas[i].spec = s
		}
	}
	p, err := open(in, src)
	if err != nil {
		return nil, err
	}
	for i := range areas {
		if areas[i].r, err = parseRect(areas[i].spec, "sample", "rect", p.w, p.h); err != nil {
			return nil, err
		}
	}
	for i, pt := range points {
		if !pt.In(image.Rect(0, 0, p.w, p.h)) {
			return nil, core.UsageErr(fmt.Sprintf("the image is %dx%d (as displayed); the last point is %d,%d", p.w, p.h, p.w-1, p.h-1),
				"--at %s is outside the image", ats[i])
		}
	}
	if len(points)+len(areas) == 0 {
		areas = []area{{r: image.Rect(0, 0, p.w, p.h)}}
	}

	total := len(points) + len(areas)
	start, end := in.Window(total)
	var names, values []string
	list := []any{}
	for i := start; i < end; i++ {
		if i < len(points) {
			var px [4]uint8
			p.row(points[i].X, points[i].Y, px[:])
			c := hexColour([3]uint8(px[:3]))
			names = append(names, fmt.Sprintf("%d,%d", points[i].X, points[i].Y))
			list = append(list, map[string]any{"at": []int{points[i].X, points[i].Y}, "colour": c, "opacity": round(float64(px[3])/255, 3)})
			if px[3] < 255 {
				c += fmt.Sprintf(", opacity %s", percent(float64(px[3])/255))
			}
			values = append(values, c)
			continue
		}
		a := &areas[i-len(points)]
		if err := a.measure(ctx, p); err != nil {
			return nil, err
		}
		text, data := a.report()
		names, values, list = append(names, rectText(a.r)), append(values, text), append(list, data)
	}
	res := &core.Result{Lines: []string{fmt.Sprintf("%s: %s %dx%d", filepath.ToSlash(src), p.info.Format, p.w, p.h)}}
	wide := 0
	for _, n := range names {
		wide = max(wide, len(n))
	}
	for i := range names {
		res.Lines = append(res.Lines, fmt.Sprintf("%-*s  %s", wide, names[i], values[i]))
	}
	res.Notes = p.notes
	res.Data = map[string]any{"path": filepath.ToSlash(src), "width": p.w, "height": p.h, "samples": list, "notes": nonNil(p.notes)}
	res.Page = core.OffsetPage("samples", start, end, total, 1)
	res.Page.Items = "samples"
	return res, nil
}

func (a *area) measure(ctx context.Context, p *pixels) error {
	row := make([]uint8, 4*a.r.Dx())
	for y := a.r.Min.Y; y < a.r.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		p.row(a.r.Min.X, y, row)
		for i := 0; i < len(row); i += 4 {
			r, g, b, w := row[i], row[i+1], row[i+2], float64(row[i+3])
			if a.colour != nil {
				if w >= 128 && a.colour.Like(r, g, b) {
					a.like++
				}
				continue
			}
			if w == 0 {
				continue
			}
			hi, lo := max(r, g, b), min(r, g, b)
			if hi > 0 {
				a.sat += w * float64(hi-lo) / float64(hi)
			}
			a.val += w * float64(hi) / 255
			a.luminance += w * (0.2126*linear[r] + 0.7152*linear[g] + 0.0722*linear[b])
			a.rgb[0] += w * float64(r)
			a.rgb[1] += w * float64(g)
			a.rgb[2] += w * float64(b)
			a.weight += w
		}
	}
	return nil
}

func (a *area) report() (string, map[string]any) {
	size := float64(a.r.Dx()) * float64(a.r.Dy())
	data := map[string]any{"rect": rectList(a.r)}
	if c := a.colour; c != nil {
		share := float64(a.like) / size
		data["colour"], data["share"], data["like"], data["pixels"] = c.Hex(), round(share, 4), a.like, a.r.Dx()*a.r.Dy()
		return fmt.Sprintf("%s like %s (%s)", percent(share), c.Hex(), c.Tolerance()), data
	}
	opacity := a.weight / 255 / size
	data["opacity"] = round(opacity, 3)
	if a.weight == 0 {
		return "transparent", data
	}
	var mean [3]uint8
	for k, v := range a.rgb {
		mean[k] = uint8(math.Round(v / a.weight))
	}
	sat, val, lum := a.sat/a.weight, a.val/a.weight, a.luminance/a.weight
	data["mean"], data["saturation"], data["brightness"], data["luminance"] = hexColour(mean), round(sat, 4), round(val, 4), round(lum, 4)
	text := fmt.Sprintf("mean %s, saturation %s, brightness %s, luminance %s", hexColour(mean), percent(sat), percent(val), percent(lum))
	if a.weight < 255*size {
		text += ", opacity " + percent(opacity)
	}
	return text, data
}

func round(v float64, digits int) float64 {
	f := math.Pow10(digits)
	return math.Round(v*f) / f
}

// percent writes a part of 1 with one decimal. All and nothing are written
// only when it is so.
func percent(v float64) string {
	switch p := 100 * v; {
	case v <= 0:
		return "0%"
	case v >= 1:
		return "100%"
	case p < 0.05:
		return "under 0.1%"
	case p >= 99.95:
		return "over 99.9%"
	default:
		return fmt.Sprintf("%.1f%%", p)
	}
}
