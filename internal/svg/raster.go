// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"image"
	"math"
)

// mask is anti-aliased coverage (0..1) over a pixel rectangle. Only
// columns lo[y] <= x < hi[y] (relative to r.Min.X) of each row are
// meaningful: elsewhere coverage is zero.
type mask struct {
	r      image.Rectangle
	a      []float32 // stride r.Dx()
	lo, hi []int
}

// rasterBuf is scratch memory reused across rasterizations: acc is kept
// all zero between uses, so only touched cells are ever cleared.
type rasterBuf struct {
	acc    []float32
	cov    []float32
	lo, hi []int
	check  func() // called now and then on long work; may panic
}

func grow[T any](s []T, n int) []T {
	if cap(s) >= n {
		return s[:n]
	}
	return make([]T, n)
}

// rasterize computes the coverage of closed polygons (device pixels)
// within clip, using signed-area accumulation: each edge deposits the
// area it covers to its right, and a running sum per row gives the
// winding-weighted coverage of every pixel. The mask lives in rb's
// memory (fresh memory when rb is nil) until rb is used again.
func rasterize(polys [][]point, rule int, clip image.Rectangle) *mask {
	return rasterizeInto(nil, polys, rule, clip)
}

func rasterizeInto(rb *rasterBuf, polys [][]point, rule int, clip image.Rectangle) *mask {
	var b bbox
	for _, p := range polys {
		for _, q := range p {
			if math.IsNaN(q.x) || math.IsNaN(q.y) || math.IsInf(q.x, 0) || math.IsInf(q.y, 0) {
				return nil
			}
			b.addPoint(q)
		}
	}
	if !b.ok {
		return nil
	}
	// Far outside is outside: a larger number does not fit into an int.
	whole := func(v float64) int { return int(max(-1<<40, min(v, 1<<40))) }
	r := image.Rect(whole(math.Floor(b.x0)), whole(math.Floor(b.y0)), whole(math.Ceil(b.x1))+1, whole(math.Ceil(b.y1))+1).Intersect(clip)
	if r.Empty() {
		return nil
	}
	if rb == nil {
		rb = &rasterBuf{}
	}
	w, h := r.Dx(), r.Dy()
	stride := w + 2
	rb.acc = grow(rb.acc, stride*h)
	rb.cov = grow(rb.cov, w*h)
	rb.lo, rb.hi = grow(rb.lo, h), grow(rb.hi, h)
	acc := rb.acc
	for y := range h {
		rb.lo[y], rb.hi[y] = stride, -1
	}
	ox, oy := float64(r.Min.X), float64(r.Min.Y)
	work := 0.0 // cells touched, about
	for _, p := range polys {
		n := len(p)
		if n < 2 {
			continue
		}
		for i := 0; i < n; i++ {
			a, c := p[i], p[(i+1)%n]
			work += 16 + min(math.Abs(a.x-c.x), float64(w)) + min(math.Abs(a.y-c.y), float64(h))
			if rb.check != nil && work > 1<<22 {
				rb.check()
				work = 0
			}
			line(acc, rb.lo, rb.hi, stride, w, h, a.x-ox, a.y-oy, c.x-ox, c.y-oy)
		}
	}
	m := &mask{r: r, a: rb.cov, lo: rb.lo, hi: rb.hi}
	for y := 0; y < h; y++ {
		lo, hi := rb.lo[y], rb.hi[y]
		if hi < lo {
			rb.lo[y], rb.hi[y] = 0, 0
			continue
		}
		row := acc[y*stride : (y+1)*stride]
		out := m.a[y*w : (y+1)*w]
		var s float32
		end := min(hi+1, w)
		for x := lo; x < end; x++ {
			s += row[x]
			v := s
			if v < 0 {
				v = -v
			}
			if rule == ruleEvenOdd {
				v = float32(math.Mod(float64(v), 2))
				if v > 1 {
					v = 2 - v
				}
			} else if v > 1 {
				v = 1
			}
			out[x] = v
		}
		// Leave acc all zero for the next use.
		clear(row[lo : hi+1])
		rb.lo[y], rb.hi[y] = min(lo, w), end
	}
	return m
}

// line accumulates one edge (font-rs's algorithm). x is clamped to the
// buffer: coverage left of it lands in column 0, right of it beyond w.
// lo and hi track the cells touched in each row.
func line(acc []float32, lo, hi []int, stride, w, h int, x0, y0, x1, y1 float64) {
	if y0 == y1 {
		return
	}
	dir := float32(1)
	if y0 > y1 {
		dir = -1
		x0, y0, x1, y1 = x1, y1, x0, y0
	}
	if y1 <= 0 || y0 >= float64(h) {
		return
	}
	dxdy := (x1 - x0) / (y1 - y0)
	x := x0
	if y0 < 0 {
		x -= y0 * dxdy
		y0 = 0
	}
	if y1 > float64(h) {
		y1 = float64(h)
	}
	fw := float64(w)
	clampX := func(v float64) float64 {
		if v < 0 {
			return 0
		}
		if v > fw {
			return fw
		}
		return v
	}
	for y := int(y0); float64(y) < y1; y++ {
		base := y * stride
		dy := math.Min(float64(y+1), y1) - math.Max(float64(y), y0)
		xnext := x + dxdy*dy
		d := float32(dy) * dir
		xa, xb := clampX(x), clampX(xnext)
		if xa > xb {
			xa, xb = xb, xa
		}
		x0f := math.Floor(xa)
		x0i := int(x0f)
		x1c := math.Ceil(xb)
		x1i := int(x1c)
		if x0i < lo[y] {
			lo[y] = x0i
		}
		if x1i < x0i+1 {
			x1i = x0i + 1 // the narrow case below writes x0i+1
		}
		if x1i > hi[y] {
			hi[y] = x1i
		}
		x1i = int(x1c)
		if x1i <= x0i+1 {
			xmf := float32(0.5*(xa+xb) - x0f)
			acc[base+x0i] += d - d*xmf
			acc[base+x0i+1] += d * xmf
		} else {
			s := float32(1 / (xb - xa))
			fx0 := float32(xa - x0f)
			a0 := 0.5 * s * (1 - fx0) * (1 - fx0)
			fx1 := float32(xb - x1c + 1)
			am := 0.5 * s * fx1 * fx1
			acc[base+x0i] += d * a0
			if x1i == x0i+2 {
				acc[base+x0i+1] += d * (1 - a0 - am)
			} else {
				a1 := s * (1.5 - fx0)
				acc[base+x0i+1] += d * (a1 - a0)
				for xi := x0i + 2; xi < x1i-1; xi++ {
					acc[base+xi] += d * s
				}
				a2 := a1 + float32(x1i-x0i-3)*s
				acc[base+x1i-1] += d * (1 - a2 - am)
			}
			acc[base+x1i] += d * am
		}
		x = xnext
	}
}

// each calls f for every pixel with coverage (absolute coordinates).
func (m *mask) rows(f func(y, x0, x1 int, cov []float32)) {
	w := m.r.Dx()
	for y := 0; y < m.r.Dy(); y++ {
		lo, hi := m.lo[y], m.hi[y]
		if hi <= lo {
			continue
		}
		f(m.r.Min.Y+y, m.r.Min.X+lo, m.r.Min.X+hi, m.a[y*w+lo:y*w+hi])
	}
}

// source gives the premultiplied color (0..1) at a device pixel center.
type source interface {
	at(x, y float64) [4]float32
}

type solid [4]float32

func (s solid) at(float64, float64) [4]float32 { return s }

func solidOf(c rgba, opacity float64) solid {
	a := float32(c.a * opacity)
	return solid{float32(c.r) * a, float32(c.g) * a, float32(c.b) * a, a}
}

// layer is a premultiplied RGBA canvas.
type layer struct {
	w, h int
	pix  []float32
}

func newLayer(w, h int) *layer { return &layer{w: w, h: h, pix: make([]float32, 4*w*h)} }

// fill composites src through coverage m with source-over.
func (l *layer) fill(m *mask, src source) {
	if m == nil {
		return
	}
	sol, isSolid := src.(solid)
	m.rows(func(y, x0, x1 int, cov []float32) {
		if y < 0 || y >= l.h {
			return
		}
		prow := l.pix[4*y*l.w : 4*(y+1)*l.w]
		for i, c := range cov {
			x := x0 + i
			if c <= 0 || x < 0 || x >= l.w {
				continue
			}
			var s [4]float32
			if isSolid {
				s = sol
			} else {
				s = src.at(float64(x)+0.5, float64(y)+0.5)
			}
			sa := s[3] * c
			if sa <= 0 {
				continue
			}
			p := prow[4*x : 4*x+4 : 4*x+4]
			k := 1 - sa
			p[0] = s[0]*c + p[0]*k
			p[1] = s[1]*c + p[1]*k
			p[2] = s[2]*c + p[2]*k
			p[3] = sa + p[3]*k
		}
	})
}

// composite draws src over l, scaled by opacity and an optional
// per-pixel factor (clip and mask).
func (l *layer) composite(src *layer, opacity float32, factor []float32) {
	for i := 0; i < l.w*l.h; i++ {
		k := opacity
		if factor != nil {
			k *= factor[i]
		}
		if k <= 0 {
			continue
		}
		s := src.pix[4*i : 4*i+4 : 4*i+4]
		sa := s[3] * k
		if sa <= 0 {
			continue
		}
		p := l.pix[4*i : 4*i+4 : 4*i+4]
		inv := 1 - sa
		p[0] = s[0]*k + p[0]*inv
		p[1] = s[1]*k + p[1]*inv
		p[2] = s[2]*k + p[2]*inv
		p[3] = sa + p[3]*inv
	}
}

// image converts to 8-bit premultiplied RGBA.
func (l *layer) image() *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, l.w, l.h))
	for i, v := range l.pix {
		if v <= 0 {
			continue
		}
		if v >= 1 {
			m.Pix[i] = 255
			continue
		}
		m.Pix[i] = uint8(v*255 + 0.5)
	}
	return m
}
