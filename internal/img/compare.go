// SPDX-License-Identifier: Apache-2.0

package img

import (
	"context"
	"fmt"
	"image"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
)

// difference is what compare finds. Places are those of the first image.
type difference struct {
	pixels  int64 // compared
	ignored int64
	differ  int64
	bounds  image.Rectangle // of the pixels that differ
	largest [4]int          // of each channel
	at      image.Point     // where the largest of all is
	sum     [4]int64        // of the size of the differences
	shift   [4]int64        // of the second minus the first
}

// compare reports how much two images differ, pixel by pixel. The exit code
// tells whether they do.
func compare(ctx context.Context, in *core.Input, srcs []string) (*core.Result, error) {
	if len(srcs) != 2 {
		return nil, core.UsageErr("kx img compare a.png b.png", "compare takes two images, got %d", len(srcs))
	}
	if err := takes(in, "compare", "at", "rect", "outside", "ignore", "tolerance", "out", "quality", "lossless", "force"); err != nil {
		return nil, err
	}
	for _, f := range in.Cmd.Flags {
		if slices.Contains([]string{"quality", "lossless", "force"}, f.Name) && asked(in, f) && !in.IsSet("out") {
			return nil, core.UsageErr("add -o diff.png for a picture of the differences", "--%s is for the picture of -o", f.Name)
		}
	}
	tolerance := in.Int("tolerance")
	if tolerance < 0 || tolerance > 255 {
		return nil, core.UsageErr("0 to 255: the most a channel may differ", "bad --tolerance %d", tolerance)
	}
	var ignore [3]uint8
	if in.IsSet("ignore") {
		var ok bool
		if ignore, ok = parseHex(in.String("ignore")); !ok {
			return nil, core.UsageErr("a colour as #RRGGBB, e.g. --ignore '#FFFFFF'", "bad --ignore %q", in.String("ignore"))
		}
	}
	for _, f := range []string{"at", "rect"} {
		if n := len(in.Strings(f)); n > 1 {
			return nil, core.UsageErr("one call for each", "compare takes one --%s, got %d", f, n)
		}
	}
	var out, format string
	var quality int
	if in.IsSet("out") {
		var err error
		if out, format, err = output(in, "compare", srcs...); err != nil {
			return nil, err
		}
		if quality, err = outQuality(in, format); err != nil {
			return nil, err
		}
	}
	a, err := open(in, srcs[0])
	if err != nil {
		return nil, err
	}
	b, err := open(in, srcs[1])
	if err != nil {
		return nil, err
	}

	whole := image.Rect(0, 0, a.w, a.h)
	var at image.Point
	if s := in.Strings("at"); len(s) > 0 {
		if at, err = parsePoint(s[0]); err != nil {
			return nil, err
		}
	} else if a.w != b.w || a.h != b.h {
		return nil, core.UsageErr("--at x,y says where the second image is in the first, e.g. --at 0,0",
			"the images have different sizes: %dx%d and %dx%d", a.w, a.h, b.w, b.h)
	}
	second := image.Rect(0, 0, b.w, b.h).Add(at)
	both := whole.Intersect(second)
	if both.Empty() {
		return nil, core.UsageErr(fmt.Sprintf("the first image is %dx%d", a.w, a.h), "the second image is outside the first at %d,%d", at.X, at.Y)
	}
	notes := slices.Clone(a.notes)
	for _, n := range b.notes {
		if !slices.Contains(notes, n) {
			notes = append(notes, n)
		}
	}
	if both != second {
		notes = append(notes, fmt.Sprintf("only %dx%d of the second image (%dx%d) is inside the first", both.Dx(), both.Dy(), b.w, b.h))
	}
	var outside image.Rectangle
	if s := in.Strings("rect"); len(s) > 0 {
		r, err := parseRect(s[0], "compare", "rect", a.w, a.h)
		if err != nil {
			return nil, err
		}
		both = both.Intersect(r)
	}
	if in.IsSet("outside") {
		if outside, err = parseRect(in.String("outside"), "compare", "outside", a.w, a.h); err != nil {
			return nil, err
		}
	}

	var picture *image.NRGBA
	if out != "" {
		picture = image.NewNRGBA(whole)
	}
	var d difference
	rowA, rowB := make([]uint8, 4*a.w), make([]uint8, 4*both.Dx())
	for y := range a.h {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		inside := y >= both.Min.Y && y < both.Max.Y
		if !inside && picture == nil {
			continue
		}
		a.row(0, y, rowA)
		if picture != nil {
			fade(picture.Pix[y*picture.Stride:], rowA, 8)
		}
		if !inside {
			continue
		}
		b.row(both.Min.X-at.X, y-at.Y, rowB)
		for x := both.Min.X; x < both.Max.X; x++ {
			if (image.Point{X: x, Y: y}).In(outside) {
				continue
			}
			pa, pb := rowA[4*x:4*x+4], rowB[4*(x-both.Min.X):4*(x-both.Min.X)+4]
			if in.IsSet("ignore") && pb[3] > 0 && [3]uint8(pb[:3]) == ignore {
				d.ignored++
				continue
			}
			differs := d.add(x, y, pa, pb, tolerance)
			if picture != nil {
				px := picture.Pix[y*picture.Stride+4*x:][:4]
				if differs {
					copy(px, []uint8{230, 0, 0, 255})
				} else {
					fade(px, pa, 3)
				}
			}
		}
	}
	if d.pixels == 0 {
		return nil, core.Errf(core.ExitPrecondition, "check --rect, --outside and --ignore", "no pixel is left to compare")
	}

	res := &core.Result{Lines: d.lines(tolerance, !a.opaque || !b.opaque), Notes: notes}
	if d.differ > 0 {
		res.Exit = core.ExitNoMatch
	}
	data := d.data()
	if d.ignored > 0 {
		res.Lines = append(res.Lines, fmt.Sprintf("ignored: %d pixels that are %s in the second image", d.ignored, hexColour(ignore)))
	}
	if picture != nil {
		line, _, more, err := save(ctx, in, picture, out, format, quality)
		if err != nil {
			return nil, err
		}
		res.Lines = append(res.Lines, line+" (red: differs)")
		res.Notes = append(res.Notes, more...)
		data["out"] = map[string]any{"path": filepath.ToSlash(out), "format": format, "width": a.w, "height": a.h}
	}
	data["tolerance"], data["notes"] = tolerance, nonNil(res.Notes)
	res.Data = data
	return res, nil
}

// add counts one pair of pixels and reports whether they differ by more than
// the tolerance. A colour counts as much as the pixel is opaque: what nobody
// sees makes no difference.
func (d *difference) add(x, y int, a, b []uint8, tolerance int) bool {
	d.pixels++
	if [4]uint8(a) == [4]uint8(b) {
		return false
	}
	most, before := 0, max(d.largest[0], d.largest[1], d.largest[2], d.largest[3])
	for k := range d.sum {
		v := int(b[3]) - int(a[3])
		if k < 3 {
			v = (int(b[k])*int(b[3])+127)/255 - (int(a[k])*int(a[3])+127)/255
		}
		d.shift[k] += int64(v)
		v = max(v, -v)
		d.sum[k] += int64(v)
		d.largest[k] = max(d.largest[k], v)
		most = max(most, v)
	}
	if most > before {
		d.at = image.Pt(x, y)
	}
	if most <= tolerance {
		return false
	}
	d.differ++
	d.bounds = d.bounds.Union(image.Rect(x, y, x+1, y+1))
	return true
}

func (d *difference) lines(tolerance int, alpha bool) []string {
	within := ""
	if tolerance > 0 {
		within = fmt.Sprintf(" by more than %d", tolerance)
	}
	var out []string
	if d.differ == 0 {
		out = append(out, fmt.Sprintf("same: none of %d pixels differs%s", d.pixels, within))
	} else {
		verb := "differ"
		if d.differ == 1 {
			verb = "differs"
		}
		out = append(out, fmt.Sprintf("%d of %d pixels %s%s (%s), all inside %s", d.differ, d.pixels, verb, within,
			percent(float64(d.differ)/float64(d.pixels)), rectText(d.bounds)))
	}
	if d.largest == [4]int{} {
		return out
	}
	channels := "RGB"
	if alpha {
		channels = "RGBA"
	}
	var largest, mean, shift []string
	for k, c := range channels {
		largest = append(largest, fmt.Sprintf("%c %d", c, d.largest[k]))
		mean = append(mean, fmt.Sprintf("%c %s", c, short(d.mean(d.sum[k]))))
		s := short(d.mean(d.shift[k]))
		if d.shift[k] > 0 {
			s = "+" + s
		}
		shift = append(shift, fmt.Sprintf("%c %s", c, s))
	}
	return append(out,
		fmt.Sprintf("largest: %s (of 255), at %d,%d", strings.Join(largest, ", "), d.at.X, d.at.Y),
		fmt.Sprintf("mean: %s; second - first: %s", strings.Join(mean, ", "), strings.Join(shift, ", ")))
}

func (d *difference) mean(sum int64) float64 { return float64(sum) / float64(d.pixels) }

func (d *difference) data() map[string]any {
	channels := func(v func(k int) any) map[string]any {
		return map[string]any{"r": v(0), "g": v(1), "b": v(2), "a": v(3)}
	}
	data := map[string]any{"same": d.differ == 0, "pixels": d.pixels, "ignored": d.ignored, "differ": d.differ,
		"share": round(float64(d.differ)/float64(d.pixels), 6), "bounds": nil, "largest_at": nil,
		"largest": channels(func(k int) any { return d.largest[k] }),
		"mean":    channels(func(k int) any { return round(d.mean(d.sum[k]), 6) }),
		"shift":   channels(func(k int) any { return round(d.mean(d.shift[k]), 6) }),
	}
	if d.differ > 0 {
		data["bounds"] = rectList(d.bounds)
	}
	if d.largest != [4]int{} {
		data["largest_at"] = []int{d.at.X, d.at.Y}
	}
	return data
}

// short writes a number with three digits that count.
func short(v float64) string { return strconv.FormatFloat(v, 'g', 3, 64) }

// fade writes pixels as light greys on white: the larger by, the lighter.
func fade(dst, src []uint8, by int) {
	for i := 0; i+4 <= len(src); i += 4 {
		grey := (299*int(src[i]) + 587*int(src[i+1]) + 114*int(src[i+2])) / 1000
		v := uint8(255 - (255-grey)*int(src[i+3])/255/by)
		dst[i], dst[i+1], dst[i+2], dst[i+3] = v, v, v, 255
	}
}
