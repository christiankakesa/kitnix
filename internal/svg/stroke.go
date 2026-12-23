// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"fmt"
	"math"
)

// strokeOpts are the stroke properties in the units of the polylines.
type strokeOpts struct {
	width      float64
	cap, join  int
	miterLimit float64
	dash       []float64
	dashOffset float64
	tol        float64 // flattening tolerance, for round joins and caps
	check      func()  // called now and then on long work; may panic
}

// strokePolys outlines polylines as a set of polygons whose union (with
// the nonzero rule, all wound the same way) is the stroke: a quad per
// segment, plus a join at every corner and a cap at open ends.
func strokePolys(lines []polyline, o strokeOpts) [][]point {
	if o.width <= 0 {
		return nil
	}
	if len(o.dash) > 0 {
		lines = dashLines(lines, o.dash, o.dashOffset)
	}
	hw := o.width / 2
	var out [][]point
	points := 0
	add := func(p []point) {
		if len(p) < 3 {
			return
		}
		// Wind every piece the same way so nonzero is their union.
		area := 0.0
		for i := range p {
			a, b := p[i], p[(i+1)%len(p)]
			area += a.x*b.y - b.x*a.y
		}
		if area < 0 {
			for i, j := 0, len(p)-1; i < j; i, j = i+1, j-1 {
				p[i], p[j] = p[j], p[i]
			}
		}
		out = append(out, p)
		if points += len(p); points > maxPoints {
			panic(&limitErr{fmt.Sprintf("the outline of one stroke needs more than %d points", maxPoints)})
		}
		if o.check != nil && len(out)&4095 == 0 {
			o.check()
		}
	}
	for _, pl := range lines {
		pts, corner := dedupe(pl.pts, pl.corner, pl.closed)
		if len(pts) == 1 {
			// A zero-length subpath draws a dot with round or square caps.
			switch o.cap {
			case capRound:
				add(circle(pts[0], hw, o.tol))
			case capSquare:
				c := pts[0]
				add([]point{{c.x - hw, c.y - hw}, {c.x + hw, c.y - hw}, {c.x + hw, c.y + hw}, {c.x - hw, c.y + hw}})
			}
			continue
		}
		n := len(pts)
		segs := n - 1
		if pl.closed {
			segs = n
		}
		for i := 0; i < segs; i++ {
			a, b := pts[i], pts[(i+1)%n]
			nv := normal(a, b).mul(hw)
			add([]point{a.add(nv), b.add(nv), b.sub(nv), a.sub(nv)})
		}
		// Joins.
		for i := 0; i < n; i++ {
			if !pl.closed && (i == 0 || i == n-1) {
				continue
			}
			prev, cur, next := pts[(i-1+n)%n], pts[i], pts[(i+1)%n]
			join := o.join
			if !corner[i] {
				// Inside a flattened curve the turn is tiny: a bevel fills it.
				join = joinBevel
			}
			addJoin(add, prev, cur, next, hw, join, o.miterLimit, o.tol)
		}
		if !pl.closed {
			addCap(add, pts[1], pts[0], hw, o.cap, o.tol)
			addCap(add, pts[n-2], pts[n-1], hw, o.cap, o.tol)
		}
	}
	return out
}

// dedupe drops repeated points (they have no direction).
func dedupe(pts []point, corner []bool, closed bool) ([]point, []bool) {
	out := make([]point, 0, len(pts))
	cor := make([]bool, 0, len(pts))
	for i, p := range pts {
		if len(out) > 0 && p.sub(out[len(out)-1]).len() < 1e-9 {
			cor[len(cor)-1] = cor[len(cor)-1] || corner[i]
			continue
		}
		out = append(out, p)
		cor = append(cor, corner[i])
	}
	if closed && len(out) > 1 && out[0].sub(out[len(out)-1]).len() < 1e-9 {
		out = out[:len(out)-1]
		cor = cor[:len(cor)-1]
	}
	return out, cor
}

func normal(a, b point) point {
	d := b.sub(a).unit()
	return point{-d.y, d.x}
}

func circle(c point, r, tol float64) []point {
	n := arcSteps(r, 2*math.Pi, tol)
	out := make([]point, n)
	for i := range out {
		s, co := math.Sincos(2 * math.Pi * float64(i) / float64(n))
		out[i] = point{c.x + r*co, c.y + r*s}
	}
	return out
}

// arcSteps is how many chords approximate an arc within tol.
func arcSteps(r, angle, tol float64) int {
	if r <= tol {
		return 4
	}
	step := 2 * math.Acos(1-tol/r)
	n := int(math.Ceil(math.Abs(angle) / step))
	return max(4, min(n, 256))
}

func addJoin(add func([]point), prev, cur, next point, hw float64, join int, limit, tol float64) {
	d0 := cur.sub(prev).unit()
	d1 := next.sub(cur).unit()
	cross := d0.cross(d1)
	if math.Abs(cross) < 1e-12 && d0.dot(d1) > 0 {
		return // straight on
	}
	// The outer side of the turn.
	side := 1.0
	if cross > 0 {
		side = -1
	}
	n0 := point{-d0.y, d0.x}.mul(hw * side)
	n1 := point{-d1.y, d1.x}.mul(hw * side)
	a, b := cur.add(n0), cur.add(n1)
	switch join {
	case joinRound:
		add(circle(cur, hw, tol))
	case joinMiter:
		// Miter length ratio is 1/sin(theta/2).
		cosT := -d0.dot(d1)
		theta := math.Acos(math.Max(-1, math.Min(1, cosT)))
		if s := math.Sin(theta / 2); s > 1e-9 && 1/s <= limit {
			// Intersection of the two offset edges.
			m := cur.add(n0.add(n1).unit().mul(hw / s))
			add([]point{cur, a, m, b})
			return
		}
		add([]point{cur, a, b})
	default:
		add([]point{cur, a, b})
	}
}

func addCap(add func([]point), from, end point, hw float64, cap int, tol float64) {
	d := end.sub(from).unit()
	n := point{-d.y, d.x}.mul(hw)
	switch cap {
	case capRound:
		add(circle(end, hw, tol))
	case capSquare:
		e := d.mul(hw)
		add([]point{end.add(n), end.add(n).add(e), end.sub(n).add(e), end.sub(n)})
	}
}

// dashLines cuts polylines into dashes; each dash is an open polyline.
func dashLines(lines []polyline, dash []float64, offset float64) []polyline {
	total := 0.0
	for _, d := range dash {
		total += d
	}
	var out []polyline
	for _, pl := range lines {
		if len(out) > maxDashes {
			panic(&limitErr{fmt.Sprintf("more than %d dashes in one shape", maxDashes)})
		}
		pts, corner := pl.pts, pl.corner
		if pl.closed && len(pts) > 0 {
			pts = append(append([]point{}, pts...), pts[0])
			corner = append(append([]bool{}, corner...), true)
		}
		// Position in the pattern at the start of the subpath.
		pos := math.Mod(offset, total)
		if pos < 0 {
			pos += total
		}
		idx := 0
		for pos >= dash[idx] {
			pos -= dash[idx]
			idx = (idx + 1) % len(dash)
		}
		left := dash[idx] - pos // length left in the current dash or gap
		on := idx%2 == 0
		var cur polyline
		if on && len(pts) > 0 {
			cur.pts = []point{pts[0]}
			cur.corner = []bool{true}
		}
		count := 0
		for i := 0; i+1 < len(pts); i++ {
			a, b := pts[i], pts[i+1]
			seg := b.sub(a).len()
			t := 0.0
			for seg-t > left {
				t += left
				p := a.lerp(b, t/seg)
				if on {
					cur.pts = append(cur.pts, p)
					cur.corner = append(cur.corner, true)
					out = append(out, cur)
					cur = polyline{}
				} else {
					cur = polyline{pts: []point{p}, corner: []bool{true}}
				}
				on = !on
				idx = (idx + 1) % len(dash)
				left = dash[idx]
				if count++; count > 1_000_000 {
					return out // absurd dash counts: stop dashing
				}
			}
			left -= seg - t
			if on {
				cur.pts = append(cur.pts, b)
				cur.corner = append(cur.corner, corner[i+1])
			}
		}
		if on && len(cur.pts) > 1 {
			out = append(out, cur)
		}
	}
	return out
}
