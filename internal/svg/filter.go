// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"fmt"
	"image"
	"math"
	"strings"
)

// Filters: the primitives diagram tools and icon editors use for shadows,
// glows and tints. A filter with any other primitive is not applied (the
// element is drawn unfiltered) and is reported.

// fbuf is premultiplied RGBA over the filter region.
type fbuf struct {
	r   image.Rectangle
	pix []float32
}

func newFbuf(r image.Rectangle) *fbuf { return &fbuf{r: r, pix: make([]float32, 4*r.Dx()*r.Dy())} }

func (b *fbuf) clone() *fbuf {
	c := &fbuf{r: b.r, pix: make([]float32, len(b.pix))}
	copy(c.pix, b.pix)
	return c
}

var filterPrimitives = map[string]bool{
	"feGaussianBlur": true, "feOffset": true, "feFlood": true, "feMerge": true, "feComposite": true,
	"feBlend": true, "feColorMatrix": true, "feDropShadow": true,
}

// applyFilter filters src (a canvas layer) and returns the result, or
// nil when the filter cannot be applied.
func (r *renderer) applyFilter(f *node, src *layer, n *node, st *style, ctm matrix) *layer {
	prims := elements(f)
	for _, p := range prims {
		if !filterPrimitives[p.name] {
			return nil
		}
	}
	fs := r.styleOf(f)
	var box rect
	if f.attr("filterUnits") != "userSpaceOnUse" || f.attr("primitiveUnits") == "objectBoundingBox" {
		box = r.bboxOf(n, st).rect()
		if box.empty() {
			return newLayer(r.w, r.h) // nothing to filter
		}
	}
	var region rect
	if f.attr("filterUnits") == "userSpaceOnUse" {
		region = rect{r.length(f, st, "x", axisX, -0.1*st.vw), r.length(f, st, "y", axisY, -0.1*st.vh),
			r.length(f, st, "width", axisX, 1.2*st.vw), r.length(f, st, "height", axisY, 1.2*st.vh)}
	} else {
		frac := func(k string, def float64) float64 {
			l, ok := parseLength(f.attr(k))
			if !ok {
				return def
			}
			if l.unit == "%" {
				return l.v / 100
			}
			return l.v
		}
		region = rect{box.x + frac("x", -0.1)*box.w, box.y + frac("y", -0.1)*box.h, frac("width", 1.2) * box.w, frac("height", 1.2) * box.h}
	}
	if region.empty() {
		return newLayer(r.w, r.h)
	}
	var db bbox
	for _, p := range []point{{region.x, region.y}, {region.x + region.w, region.y}, {region.x, region.y + region.h}, {region.x + region.w, region.y + region.h}} {
		db.addPoint(ctm.apply(p))
	}
	R := image.Rect(int(math.Floor(db.x0)), int(math.Floor(db.y0)), int(math.Ceil(db.x1)), int(math.Ceil(db.y1))).Intersect(r.canvas)
	if R.Empty() {
		return newLayer(r.w, r.h)
	}
	// Lengths in primitives: user units (or box fractions) to pixels.
	sx, sy := math.Hypot(ctm.a, ctm.b), math.Hypot(ctm.c, ctm.d)
	if f.attr("primitiveUnits") == "objectBoundingBox" {
		sx, sy = sx*box.w, sy*box.h
	}
	linear := fs.colorInterp != "sRGB"
	source := newFbuf(R)
	for y := R.Min.Y; y < R.Max.Y; y++ {
		copy(source.pix[4*(y-R.Min.Y)*R.Dx():], src.pix[4*(y*r.w+R.Min.X):4*(y*r.w+R.Max.X)])
	}
	if linear {
		toLinear(source)
	}
	alpha := source.clone()
	for i := 0; i < len(alpha.pix); i += 4 {
		alpha.pix[i], alpha.pix[i+1], alpha.pix[i+2] = 0, 0, 0
	}
	results := map[string]*fbuf{}
	// A result is kept until its last use, and only so many at a time.
	lastUse := map[string]int{}
	for i, p := range prims {
		lastUse[p.attr("in")], lastUse[p.attr("in2")] = i, i
		for _, m := range elements(p) {
			lastUse[m.attr("in")] = i
		}
	}
	last := source
	input := func(name string) *fbuf {
		switch name {
		case "", "SourceGraphic":
			if name == "" {
				return last
			}
			return source
		case "SourceAlpha":
			return alpha
		}
		if b, ok := results[name]; ok {
			return b
		}
		return last // unknown names refer to the previous result
	}
	for i, p := range prims {
		r.tick()
		ps := computeStyle(p, fs)
		var out *fbuf
		switch p.name {
		case "feGaussianBlur":
			out = input(p.attr("in")).clone()
			sd := numbers(p.attr("stdDeviation"))
			if len(sd) == 1 {
				sd = append(sd, sd[0])
			}
			if len(sd) == 2 && sd[0] >= 0 && sd[1] >= 0 {
				blur(out, sd[0]*sx, sd[1]*sy)
			}
		case "feOffset":
			out = offset(input(p.attr("in")), numAttr(p, "dx")*sx, numAttr(p, "dy")*sy)
		case "feFlood":
			out = newFbuf(R)
			fill(out, floodColor(p, ps, linear))
		case "feMerge":
			out = newFbuf(R)
			for _, m := range elements(p) {
				if m.name == "feMergeNode" {
					r.tick()
					over(out, input(m.attr("in")))
				}
			}
		case "feComposite":
			out = composite(input(p.attr("in")), input(p.attr("in2")), p)
		case "feBlend":
			out = blend(input(p.attr("in")), input(p.attr("in2")), p.attr("mode"))
		case "feColorMatrix":
			out = input(p.attr("in")).clone()
			if !colorMatrix(out, p) {
				return nil
			}
		case "feDropShadow":
			in := input(p.attr("in"))
			sh := in.clone()
			sd := numbers(p.attr("stdDeviation"))
			if len(sd) == 0 {
				sd = []float64{2}
			}
			if len(sd) == 1 {
				sd = append(sd, sd[0])
			}
			blur(sh, sd[0]*sx, sd[1]*sy)
			dx, dy := 2.0, 2.0
			if p.has("dx") {
				dx = numAttr(p, "dx")
			}
			if p.has("dy") {
				dy = numAttr(p, "dy")
			}
			sh = offset(sh, dx*sx, dy*sy)
			c := floodColor(p, ps, linear)
			for i := 0; i < len(sh.pix); i += 4 {
				a := sh.pix[i+3]
				sh.pix[i], sh.pix[i+1], sh.pix[i+2], sh.pix[i+3] = c[0]*a, c[1]*a, c[2]*a, c[3]*a
			}
			over(sh, in)
			out = sh
		}
		for name := range results {
			if lastUse[name] <= i {
				delete(results, name)
			}
		}
		if res := p.attr("result"); res != "" && lastUse[res] > i {
			results[res] = out
			if n := 4 * len(out.pix) * len(results); n > filterBudget {
				panic(&limitErr{fmt.Sprintf("filter results need more than %d MB", filterBudget/1_000_000)})
			}
		}
		last = out
	}
	if linear {
		fromLinear(last)
	}
	dst := newLayer(r.w, r.h)
	for y := R.Min.Y; y < R.Max.Y; y++ {
		copy(dst.pix[4*(y*r.w+R.Min.X):4*(y*r.w+R.Max.X)], last.pix[4*(y-R.Min.Y)*R.Dx():4*(y-R.Min.Y+1)*R.Dx()])
	}
	return dst
}

func numAttr(n *node, k string) float64 {
	v, _ := num(n.attr(k))
	return v
}

func floodColor(p *node, ps *style, linear bool) [4]float32 {
	c := black
	if d, ok := p.decls["flood-color"]; ok {
		v := strings.TrimSpace(d.value)
		if v == "currentColor" || v == "currentcolor" {
			c = ps.color
		} else if col, ok := parseColor(v); ok {
			c = col
		}
	}
	op := 1.0
	if d, ok := p.decls["flood-opacity"]; ok {
		op = opacityValue(strings.TrimSpace(d.value), 1)
	}
	a := c.a * op
	r, g, b := c.r, c.g, c.b
	if linear {
		r, g, b = srgbToLinear(r), srgbToLinear(g), srgbToLinear(b)
	}
	return [4]float32{float32(r * a), float32(g * a), float32(b * a), float32(a)}
}

func fill(b *fbuf, c [4]float32) {
	for i := 0; i < len(b.pix); i += 4 {
		copy(b.pix[i:i+4], c[:])
	}
}

// over composites src over dst in place.
func over(dst, src *fbuf) {
	for i := 0; i < len(dst.pix); i += 4 {
		sa := src.pix[i+3]
		if sa <= 0 {
			continue
		}
		k := 1 - sa
		for c := 0; c < 4; c++ {
			dst.pix[i+c] = src.pix[i+c] + dst.pix[i+c]*k
		}
	}
}

func offset(src *fbuf, dx, dy float64) *fbuf {
	out := newFbuf(src.r)
	ox, oy := int(math.Round(dx)), int(math.Round(dy))
	w, h := src.r.Dx(), src.r.Dy()
	for y := 0; y < h; y++ {
		sy := y - oy
		if sy < 0 || sy >= h {
			continue
		}
		for x := 0; x < w; x++ {
			sx := x - ox
			if sx < 0 || sx >= w {
				continue
			}
			copy(out.pix[4*(y*w+x):4*(y*w+x)+4], src.pix[4*(sy*w+sx):4*(sy*w+sx)+4])
		}
	}
	return out
}

// blur approximates a Gaussian with three box blurs per axis, as the
// filter specification describes.
func blur(b *fbuf, sx, sy float64) {
	w, h := b.r.Dx(), b.r.Dy()
	box := func(s float64) int {
		if s < 0.5 {
			return 0
		}
		// Beyond the largest canvas a wider box changes nothing to be seen.
		return int(math.Floor(math.Min(s, MaxPixels)*3*math.Sqrt(2*math.Pi)/4 + 0.5))
	}
	dx, dy := box(sx), box(sy)
	tmp := make([]float32, max(w, h)*4)
	pass := func(d, n, count int, at func(line, i int) int) {
		if d <= 1 {
			return
		}
		for line := 0; line < count; line++ {
			for k := 0; k < 3; k++ {
				// Offsets of the three boxes (even sizes alternate).
				lo := d / 2
				if d%2 == 0 && k == 1 {
					lo = d/2 - 1
				}
				size := d
				if d%2 == 0 && k == 2 {
					size = d + 1
					lo = d / 2
				}
				for i := 0; i < n; i++ {
					copy(tmp[4*i:4*i+4], b.pix[at(line, i):at(line, i)+4])
				}
				var acc [4]float32
				inv := 1 / float32(size)
				// Window [i-lo, i-lo+size).
				for j := range min(n, size-lo-1) {
					for c := 0; c < 4; c++ {
						acc[c] += tmp[4*j+c]
					}
				}
				for i := 0; i < n; i++ {
					add := i - lo + size - 1
					if add >= 0 && add < n {
						for c := 0; c < 4; c++ {
							acc[c] += tmp[4*add+c]
						}
					}
					o := at(line, i)
					for c := 0; c < 4; c++ {
						b.pix[o+c] = acc[c] * inv
					}
					rem := i - lo
					if rem >= 0 && rem < n {
						for c := 0; c < 4; c++ {
							acc[c] -= tmp[4*rem+c]
						}
					}
				}
			}
		}
	}
	pass(dx, w, h, func(line, i int) int { return 4 * (line*w + i) })
	pass(dy, h, w, func(line, i int) int { return 4 * (i*w + line) })
}

func composite(a, b *fbuf, p *node) *fbuf {
	out := newFbuf(a.r)
	op := p.attr("operator")
	k := [4]float32{float32(numAttr(p, "k1")), float32(numAttr(p, "k2")), float32(numAttr(p, "k3")), float32(numAttr(p, "k4"))}
	for i := 0; i < len(out.pix); i += 4 {
		s, d := a.pix[i:i+4], b.pix[i:i+4]
		sa, da := s[3], d[3]
		for c := 0; c < 4; c++ {
			var v float32
			switch op {
			case "in":
				v = s[c] * da
			case "out":
				v = s[c] * (1 - da)
			case "atop":
				v = s[c]*da + d[c]*(1-sa)
			case "xor":
				v = s[c]*(1-da) + d[c]*(1-sa)
			case "arithmetic":
				v = k[0]*s[c]*d[c] + k[1]*s[c] + k[2]*d[c] + k[3]
				if !(v > 0) { // also not a number: large factors can cancel out to that
					v = 0
				}
				v = min(v, 1)
			default: // over
				v = s[c] + d[c]*(1-sa)
			}
			out.pix[i+c] = v
		}
		if op == "arithmetic" {
			// Keep premultiplied colors valid.
			for c := 0; c < 3; c++ {
				out.pix[i+c] = min(out.pix[i+c], out.pix[i+3])
			}
		}
	}
	return out
}

func blend(a, b *fbuf, mode string) *fbuf {
	out := newFbuf(a.r)
	for i := 0; i < len(out.pix); i += 4 {
		s, d := a.pix[i:i+4], b.pix[i:i+4]
		sa, da := s[3], d[3]
		for c := 0; c < 3; c++ {
			var v float32
			switch mode {
			case "multiply":
				v = (1-sa)*d[c] + (1-da)*s[c] + s[c]*d[c]
			case "screen":
				v = s[c] + d[c] - s[c]*d[c]
			case "darken":
				v = min((1-sa)*d[c]+s[c], (1-da)*s[c]+d[c])
			case "lighten":
				v = max((1-sa)*d[c]+s[c], (1-da)*s[c]+d[c])
			default:
				v = (1-sa)*d[c] + s[c]
			}
			out.pix[i+c] = v
		}
		out.pix[i+3] = 1 - (1-sa)*(1-da)
	}
	return out
}

func colorMatrix(b *fbuf, p *node) bool {
	var m [20]float64
	vals := numbers(p.attr("values"))
	switch p.attr("type") {
	case "", "matrix":
		if len(vals) != 20 {
			if len(vals) == 0 {
				return true // identity
			}
			return false
		}
		copy(m[:], vals)
	case "saturate":
		s := 1.0
		if len(vals) > 0 {
			s = vals[0]
		}
		m = [20]float64{
			0.213 + 0.787*s, 0.715 - 0.715*s, 0.072 - 0.072*s, 0, 0,
			0.213 - 0.213*s, 0.715 + 0.285*s, 0.072 - 0.072*s, 0, 0,
			0.213 - 0.213*s, 0.715 - 0.715*s, 0.072 + 0.928*s, 0, 0,
			0, 0, 0, 1, 0}
	case "hueRotate":
		a := 0.0
		if len(vals) > 0 {
			a = vals[0] * math.Pi / 180
		}
		c, s := math.Cos(a), math.Sin(a)
		m = [20]float64{
			0.213 + c*0.787 - s*0.213, 0.715 - c*0.715 - s*0.715, 0.072 - c*0.072 + s*0.928, 0, 0,
			0.213 - c*0.213 + s*0.143, 0.715 + c*0.285 + s*0.140, 0.072 - c*0.072 - s*0.283, 0, 0,
			0.213 - c*0.213 - s*0.787, 0.715 - c*0.715 + s*0.715, 0.072 + c*0.928 + s*0.072, 0, 0,
			0, 0, 0, 1, 0}
	case "luminanceToAlpha":
		m = [20]float64{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0.2125, 0.7154, 0.0721, 0, 0}
	default:
		return false
	}
	for i := 0; i < len(b.pix); i += 4 {
		a := float64(b.pix[i+3])
		var c [4]float64
		if a > 0 {
			c = [4]float64{float64(b.pix[i]) / a, float64(b.pix[i+1]) / a, float64(b.pix[i+2]) / a, a}
		}
		var o [4]float64
		for row := 0; row < 4; row++ {
			o[row] = m[row*5]*c[0] + m[row*5+1]*c[1] + m[row*5+2]*c[2] + m[row*5+3]*c[3] + m[row*5+4]
			o[row] = clamp01(o[row])
		}
		b.pix[i], b.pix[i+1], b.pix[i+2], b.pix[i+3] = float32(o[0]*o[3]), float32(o[1]*o[3]), float32(o[2]*o[3]), float32(o[3])
	}
	return true
}

func srgbToLinear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func linearToSRGB(v float64) float64 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

// toLinear and fromLinear convert premultiplied pixels between sRGB and
// linear RGB (filters work in linear RGB by default).
func toLinear(b *fbuf) { convert(b, srgbToLinear) }

func fromLinear(b *fbuf) { convert(b, linearToSRGB) }

func convert(b *fbuf, f func(float64) float64) {
	var lut [1025]float32
	for i := range lut {
		lut[i] = float32(f(float64(i) / 1024))
	}
	for i := 0; i < len(b.pix); i += 4 {
		a := b.pix[i+3]
		if a <= 0 {
			continue
		}
		for c := 0; c < 3; c++ {
			v := b.pix[i+c] / a
			if !(v > 0) {
				v = 0
			}
			v = min(v, 1)
			b.pix[i+c] = lut[int(v*1024+0.5)] * a
		}
	}
}
