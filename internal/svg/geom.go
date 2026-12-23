// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"fmt"
	"math"
)

type point struct{ x, y float64 }

func (p point) add(q point) point             { return point{p.x + q.x, p.y + q.y} }
func (p point) sub(q point) point             { return point{p.x - q.x, p.y - q.y} }
func (p point) mul(k float64) point           { return point{p.x * k, p.y * k} }
func (p point) dot(q point) float64           { return p.x*q.x + p.y*q.y }
func (p point) cross(q point) float64         { return p.x*q.y - p.y*q.x }
func (p point) len() float64                  { return math.Hypot(p.x, p.y) }
func (p point) lerp(q point, t float64) point { return point{p.x + (q.x-p.x)*t, p.y + (q.y-p.y)*t} }

func (p point) unit() point {
	l := p.len()
	if l == 0 {
		return point{}
	}
	return point{p.x / l, p.y / l}
}

// matrix is an affine transform: x' = a*x + c*y + e, y' = b*x + d*y + f.
type matrix struct{ a, b, c, d, e, f float64 }

var identity = matrix{1, 0, 0, 1, 0, 0}

func translate(x, y float64) matrix { return matrix{1, 0, 0, 1, x, y} }
func scale(x, y float64) matrix     { return matrix{x, 0, 0, y, 0, 0} }
func rotate(deg float64) matrix {
	s, c := math.Sincos(deg * math.Pi / 180)
	return matrix{c, s, -s, c, 0, 0}
}

// mul returns m*n: n is applied first.
func (m matrix) mul(n matrix) matrix {
	return matrix{
		a: m.a*n.a + m.c*n.b,
		b: m.b*n.a + m.d*n.b,
		c: m.a*n.c + m.c*n.d,
		d: m.b*n.c + m.d*n.d,
		e: m.a*n.e + m.c*n.f + m.e,
		f: m.b*n.e + m.d*n.f + m.f,
	}
}

func (m matrix) apply(p point) point {
	return point{m.a*p.x + m.c*p.y + m.e, m.b*p.x + m.d*p.y + m.f}
}

func (m matrix) det() float64 { return m.a*m.d - m.b*m.c }

func (m matrix) invert() (matrix, bool) {
	det := m.det()
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return matrix{}, false
	}
	return matrix{
		a: m.d / det, b: -m.b / det, c: -m.c / det, d: m.a / det,
		e: (m.c*m.f - m.d*m.e) / det,
		f: (m.b*m.e - m.a*m.f) / det,
	}, true
}

// maxScale is the largest factor by which m stretches a length.
func (m matrix) maxScale() float64 {
	// Largest singular value of the 2x2 part.
	p := m.a*m.a + m.b*m.b + m.c*m.c + m.d*m.d
	q := m.det()
	disc := math.Sqrt(math.Max(0, p*p/4-q*q))
	return math.Sqrt(math.Max(0, p/2+disc))
}

func (m matrix) valid() bool {
	for _, v := range [...]float64{m.a, m.b, m.c, m.d, m.e, m.f} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return m.det() != 0
}

type rect struct{ x, y, w, h float64 }

func (r rect) empty() bool { return !(r.w > 0 && r.h > 0) }

// union of two boxes; a box with ok=false is "no box yet".
type bbox struct {
	x0, y0, x1, y1 float64
	ok             bool
}

func (b *bbox) addPoint(p point) {
	if !b.ok {
		*b = bbox{p.x, p.y, p.x, p.y, true}
		return
	}
	b.x0, b.y0 = math.Min(b.x0, p.x), math.Min(b.y0, p.y)
	b.x1, b.y1 = math.Max(b.x1, p.x), math.Max(b.y1, p.y)
}

func (b *bbox) addBox(o bbox, m matrix) {
	if !o.ok {
		return
	}
	for _, p := range [...]point{{o.x0, o.y0}, {o.x1, o.y0}, {o.x0, o.y1}, {o.x1, o.y1}} {
		b.addPoint(m.apply(p))
	}
}

func (b bbox) rect() rect { return rect{b.x0, b.y0, b.x1 - b.x0, b.y1 - b.y0} }

// Path segments.
type segKind uint8

const (
	segMove segKind = iota
	segLine
	segQuad
	segCubic
	segClose
)

// path stores segments; pts holds 1 point for move/line, 2 for quad,
// 3 for cubic and none for close.
type path struct {
	ops []segKind
	pts []point
}

func (p *path) moveTo(a point)       { p.ops = append(p.ops, segMove); p.pts = append(p.pts, a) }
func (p *path) lineTo(a point)       { p.ops = append(p.ops, segLine); p.pts = append(p.pts, a) }
func (p *path) quadTo(a, b point)    { p.ops = append(p.ops, segQuad); p.pts = append(p.pts, a, b) }
func (p *path) cubeTo(a, b, c point) { p.ops = append(p.ops, segCubic); p.pts = append(p.pts, a, b, c) }
func (p *path) closePath()           { p.ops = append(p.ops, segClose) }
func (p *path) empty() bool          { return len(p.ops) == 0 }
func (p *path) appendPath(q *path)   { p.ops = append(p.ops, q.ops...); p.pts = append(p.pts, q.pts...) }

func (p *path) transform(m matrix) *path {
	q := &path{ops: p.ops, pts: make([]point, len(p.pts))}
	for i, a := range p.pts {
		q.pts[i] = m.apply(a)
	}
	return q
}

// bounds is the exact box of the path (curve extrema included).
func (p *path) bounds() bbox {
	var b bbox
	var cur point
	i := 0
	for _, op := range p.ops {
		switch op {
		case segMove, segLine:
			cur = p.pts[i]
			b.addPoint(cur)
			i++
		case segQuad:
			c, e := p.pts[i], p.pts[i+1]
			// Elevate to a cubic.
			cubicBounds(&b, cur, cur.lerp(c, 2.0/3), e.lerp(c, 2.0/3), e)
			cur = e
			i += 2
		case segCubic:
			cubicBounds(&b, cur, p.pts[i], p.pts[i+1], p.pts[i+2])
			cur = p.pts[i+2]
			i += 3
		case segClose: // adds no point
		}
	}
	return b
}

func cubicBounds(b *bbox, p0, p1, p2, p3 point) {
	b.addPoint(p0)
	b.addPoint(p3)
	for axis := 0; axis < 2; axis++ {
		v := func(p point) float64 {
			if axis == 0 {
				return p.x
			}
			return p.y
		}
		a := -v(p0) + 3*v(p1) - 3*v(p2) + v(p3)
		bb := 2 * (v(p0) - 2*v(p1) + v(p2))
		c := v(p1) - v(p0)
		var ts []float64
		if math.Abs(a) < 1e-12 {
			if bb != 0 {
				ts = append(ts, -c/bb)
			}
		} else if d := bb*bb - 4*a*c; d >= 0 {
			s := math.Sqrt(d)
			ts = append(ts, (-bb+s)/(2*a), (-bb-s)/(2*a))
		}
		for _, t := range ts {
			if t > 0 && t < 1 {
				b.addPoint(cubicAt(p0, p1, p2, p3, t))
			}
		}
	}
}

func cubicAt(p0, p1, p2, p3 point, t float64) point {
	u := 1 - t
	return point{
		u*u*u*p0.x + 3*u*u*t*p1.x + 3*u*t*t*p2.x + t*t*t*p3.x,
		u*u*u*p0.y + 3*u*u*t*p1.y + 3*u*t*t*p2.y + t*t*t*p3.y,
	}
}

// polyline is a flattened subpath. corner[i] marks a vertex that ends a
// path segment (where line joins apply), as opposed to a point inside a
// flattened curve.
type polyline struct {
	pts    []point
	corner []bool
	closed bool
}

// flatten turns curves into lines within tol (in the path's units). A few bytes
// of curve can become 500 points, so there is a limit on them all, and check is
// called now and then; it may panic.
func (p *path) flatten(tol float64, check func()) []polyline {
	if tol <= 0 || math.IsNaN(tol) {
		tol = 0.1
	}
	var out []polyline
	var cur polyline
	var start, pos point
	flush := func() {
		if len(cur.pts) > 0 {
			out = append(out, cur)
		}
		cur = polyline{}
	}
	points := 0
	add := func(q point, corner bool) {
		if points++; points > maxPoints {
			panic(tooManyPoints())
		}
		if check != nil && points&0xffff == 0 {
			check()
		}
		cur.pts = append(cur.pts, q)
		cur.corner = append(cur.corner, corner)
	}
	i := 0
	for _, op := range p.ops {
		switch op {
		case segMove:
			flush()
			pos, start = p.pts[i], p.pts[i]
			add(pos, true)
			i++
		case segLine:
			if len(cur.pts) == 0 {
				add(pos, true)
			}
			pos = p.pts[i]
			add(pos, true)
			i++
		case segQuad:
			if len(cur.pts) == 0 {
				add(pos, true)
			}
			c, e := p.pts[i], p.pts[i+1]
			dd := pos.sub(c.mul(2)).add(e).len()
			n := segments(dd, tol)
			for k := 1; k <= n; k++ {
				t := float64(k) / float64(n)
				u := 1 - t
				q := point{u*u*pos.x + 2*u*t*c.x + t*t*e.x, u*u*pos.y + 2*u*t*c.y + t*t*e.y}
				add(q, k == n)
			}
			pos = e
			i += 2
		case segCubic:
			if len(cur.pts) == 0 {
				add(pos, true)
			}
			c1, c2, e := p.pts[i], p.pts[i+1], p.pts[i+2]
			d1 := pos.sub(c1.mul(2)).add(c2).len()
			d2 := c1.sub(c2.mul(2)).add(e).len()
			n := segments(1.5*math.Max(d1, d2), tol)
			for k := 1; k <= n; k++ {
				add(cubicAt(pos, c1, c2, e, float64(k)/float64(n)), k == n)
			}
			pos = e
			i += 3
		case segClose:
			if len(cur.pts) > 0 {
				cur.closed = true
				flush()
				// A segment after Z starts at the subpath's start.
				pos = start
				add(pos, true)
			}
		}
	}
	// A trailing lone point left by Z is not a subpath.
	if len(cur.pts) == 1 && len(out) > 0 && out[len(out)-1].closed && cur.pts[0] == start {
		cur = polyline{}
	}
	flush()
	return out
}

func tooManyPoints() error {
	return &limitErr{fmt.Sprintf("one shape needs more than %d points", maxPoints)}
}

// segments is how many lines approximate a curve whose second difference
// has length dd, within tol (Wang's formula, simplified).
func segments(dd, tol float64) int {
	n := math.Ceil(math.Sqrt(dd * 0.75 / tol))
	switch {
	case math.IsNaN(n) || n < 1:
		return 1
	case n > 500:
		return 500
	}
	return int(n)
}

// arcTo appends an SVG elliptical arc from cur to end as cubic curves.
func (p *path) arcTo(cur point, rx, ry, xrot float64, large, sweep bool, end point) {
	if cur == end {
		return
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		p.lineTo(end)
		return
	}
	sinPhi, cosPhi := math.Sincos(xrot * math.Pi / 180)
	// Endpoint to center parameterization (SVG 1.1 appendix F.6.5).
	dx2, dy2 := (cur.x-end.x)/2, (cur.y-end.y)/2
	x1p := cosPhi*dx2 + sinPhi*dy2
	y1p := -sinPhi*dx2 + cosPhi*dy2
	lambda := x1p*x1p/(rx*rx) + y1p*y1p/(ry*ry)
	if lambda > 1 {
		s := math.Sqrt(lambda)
		rx, ry = rx*s, ry*s
	}
	num := rx*rx*ry*ry - rx*rx*y1p*y1p - ry*ry*x1p*x1p
	den := rx*rx*y1p*y1p + ry*ry*x1p*x1p
	coef := 0.0
	if den != 0 && num > 0 {
		coef = math.Sqrt(num / den)
	}
	if large == sweep {
		coef = -coef
	}
	cxp, cyp := coef*rx*y1p/ry, -coef*ry*x1p/rx
	cx := cosPhi*cxp - sinPhi*cyp + (cur.x+end.x)/2
	cy := sinPhi*cxp + cosPhi*cyp + (cur.y+end.y)/2
	angle := func(ux, uy, vx, vy float64) float64 {
		a := math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy)
		return a
	}
	t1 := angle(1, 0, (x1p-cxp)/rx, (y1p-cyp)/ry)
	dt := angle((x1p-cxp)/rx, (y1p-cyp)/ry, (-x1p-cxp)/rx, (-y1p-cyp)/ry)
	if !sweep && dt > 0 {
		dt -= 2 * math.Pi
	} else if sweep && dt < 0 {
		dt += 2 * math.Pi
	}
	n := int(math.Ceil(math.Abs(dt) / (math.Pi / 2)))
	if n < 1 {
		n = 1
	}
	step := dt / float64(n)
	k := 4.0 / 3 * math.Tan(step/4)
	at := func(t float64) (point, point) {
		s, c := math.Sincos(t)
		pt := point{cx + rx*c*cosPhi - ry*s*sinPhi, cy + rx*c*sinPhi + ry*s*cosPhi}
		d := point{-rx*s*cosPhi - ry*c*sinPhi, -rx*s*sinPhi + ry*c*cosPhi}
		return pt, d
	}
	t := t1
	p0, d0 := at(t)
	for i := 0; i < n; i++ {
		t2 := t + step
		p3, d3 := at(t2)
		if i == n-1 {
			p3 = end
		}
		p.cubeTo(p0.add(d0.mul(k)), p3.sub(d3.mul(k)), p3)
		p0, d0, t = p3, d3, t2
	}
}
