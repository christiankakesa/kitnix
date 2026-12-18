// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"math"
	"strconv"
	"strings"
)

// scanner reads numbers out of SVG attribute syntax: "10,20", "1.5.5",
// "-1-2", "1e-3", with commas and whitespace as separators.
type scanner struct {
	s string
	i int
}

func (sc *scanner) skipSep() {
	for sc.i < len(sc.s) {
		switch sc.s[sc.i] {
		case ' ', '\t', '\n', '\r', '\f', ',':
			sc.i++
		default:
			return
		}
	}
}

func (sc *scanner) skipSpace() {
	for sc.i < len(sc.s) {
		switch sc.s[sc.i] {
		case ' ', '\t', '\n', '\r', '\f':
			sc.i++
		default:
			return
		}
	}
}

func (sc *scanner) done() bool { sc.skipSep(); return sc.i >= len(sc.s) }

// number reads one number; ok is false (and nothing is consumed) when
// the next token is not a number.
func (sc *scanner) number() (float64, bool) {
	sc.skipSep()
	s, start := sc.s, sc.i
	i := start
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := false
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits = true
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits = true
		}
	}
	if !digits {
		return 0, false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < len(s) && s[j] >= '0' && s[j] <= '9' {
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			i = j
		}
	}
	v, err := strconv.ParseFloat(s[start:i], 64)
	if err != nil || math.IsInf(v, 0) {
		return 0, false
	}
	sc.i = i
	return v, true
}

// flag reads an arc flag: a single 0 or 1, separators optional.
func (sc *scanner) flag() (bool, bool) {
	sc.skipSep()
	if sc.i < len(sc.s) && (sc.s[sc.i] == '0' || sc.s[sc.i] == '1') {
		sc.i++
		return sc.s[sc.i-1] == '1', true
	}
	return false, false
}

// numbers parses a list such as points="1,2 3,4" or a dash array.
func numbers(s string) []float64 {
	sc := scanner{s: s}
	var out []float64
	for !sc.done() {
		v, ok := sc.number()
		if !ok {
			break
		}
		out = append(out, v)
	}
	return out
}

// parsePathData parses the d attribute. Like browsers, it keeps
// everything before the first error.
func parsePathData(d string) *path {
	p := &path{}
	sc := scanner{s: d}
	var cur, start, lastCtrl point
	var lastCmd byte
	cmd := byte(0)
	for {
		sc.skipSep()
		if sc.i >= len(sc.s) {
			break
		}
		c := sc.s[sc.i]
		if cmd == 0 && c != 'M' && c != 'm' {
			return p // path data must start with a moveto
		}
		switch {
		case isCmd(c):
			cmd = c
			sc.i++
		case cmd == 'z' || cmd == 'Z':
			return p // numbers without a command
		case cmd == 'M':
			cmd = 'L' // extra pairs after M are lines
		case cmd == 'm':
			cmd = 'l'
		}
		rel := cmd >= 'a'
		base := point{}
		if rel {
			base = cur
		}
		pt := func() (point, bool) {
			x, ok := sc.number()
			if !ok {
				return point{}, false
			}
			y, ok := sc.number()
			if !ok {
				return point{}, false
			}
			return point{x, y}.add(base), true
		}
		switch cmd | 0x20 { // lower case
		case 'm':
			a, ok := pt()
			if !ok {
				return p
			}
			p.moveTo(a)
			cur, start = a, a
		case 'l':
			a, ok := pt()
			if !ok {
				return p
			}
			p.ensureStart(cur)
			p.lineTo(a)
			cur = a
		case 'h':
			x, ok := sc.number()
			if !ok {
				return p
			}
			if rel {
				x += cur.x
			}
			p.ensureStart(cur)
			cur = point{x, cur.y}
			p.lineTo(cur)
		case 'v':
			y, ok := sc.number()
			if !ok {
				return p
			}
			if rel {
				y += cur.y
			}
			p.ensureStart(cur)
			cur = point{cur.x, y}
			p.lineTo(cur)
		case 'c':
			a, ok1 := pt()
			b, ok2 := pt()
			e, ok3 := pt()
			if !ok1 || !ok2 || !ok3 {
				return p
			}
			p.ensureStart(cur)
			p.cubeTo(a, b, e)
			lastCtrl, cur = b, e
		case 's':
			b, ok1 := pt()
			e, ok2 := pt()
			if !ok1 || !ok2 {
				return p
			}
			a := cur
			if l := lastCmd | 0x20; l == 'c' || l == 's' {
				a = cur.mul(2).sub(lastCtrl)
			}
			p.ensureStart(cur)
			p.cubeTo(a, b, e)
			lastCtrl, cur = b, e
		case 'q':
			a, ok1 := pt()
			e, ok2 := pt()
			if !ok1 || !ok2 {
				return p
			}
			p.ensureStart(cur)
			p.quadTo(a, e)
			lastCtrl, cur = a, e
		case 't':
			e, ok := pt()
			if !ok {
				return p
			}
			a := cur
			if l := lastCmd | 0x20; l == 'q' || l == 't' {
				a = cur.mul(2).sub(lastCtrl)
			}
			p.ensureStart(cur)
			p.quadTo(a, e)
			lastCtrl, cur = a, e
		case 'a':
			rx, ok1 := sc.number()
			ry, ok2 := sc.number()
			rot, ok3 := sc.number()
			large, ok4 := sc.flag()
			sweep, ok5 := sc.flag()
			e, ok6 := pt()
			if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
				return p
			}
			p.ensureStart(cur)
			p.arcTo(cur, rx, ry, rot, large, sweep, e)
			cur = e
		case 'z':
			if len(p.ops) > 0 && p.ops[len(p.ops)-1] != segClose {
				p.closePath()
			}
			cur = start
		default:
			return p
		}
		lastCmd = cmd
	}
	return p
}

// ensureStart begins a subpath at cur when a drawing command follows Z
// (or comes first, which is an error browsers also tolerate this way).
func (p *path) ensureStart(cur point) {
	if len(p.ops) == 0 || p.ops[len(p.ops)-1] == segClose {
		p.moveTo(cur)
	}
}

func isCmd(c byte) bool {
	switch c | 0x20 {
	case 'm', 'l', 'h', 'v', 'c', 's', 'q', 't', 'a', 'z':
		return true
	}
	return false
}

// parseTransform parses the transform attribute. ok is false on a syntax
// error, which makes the attribute ignored (identity), as in browsers.
func parseTransform(s string) (matrix, bool) {
	m := identity
	sc := scanner{s: s}
	for {
		sc.skipSep()
		if sc.i >= len(sc.s) {
			return m, true
		}
		j := sc.i
		for j < len(sc.s) && (sc.s[j] >= 'a' && sc.s[j] <= 'z' || sc.s[j] >= 'A' && sc.s[j] <= 'Z') {
			j++
		}
		name := strings.ToLower(sc.s[sc.i:j])
		sc.i = j
		sc.skipSpace()
		if sc.i >= len(sc.s) || sc.s[sc.i] != '(' {
			return identity, false
		}
		sc.i++
		var args []float64
		for {
			sc.skipSep()
			if sc.i < len(sc.s) && sc.s[sc.i] == ')' {
				sc.i++
				break
			}
			v, ok := sc.number()
			if !ok {
				return identity, false
			}
			// CSS transforms may carry units: px and deg are the useful ones.
			for _, u := range []string{"px", "deg"} {
				if strings.HasPrefix(sc.s[sc.i:], u) {
					sc.i += len(u)
				}
			}
			args = append(args, v)
		}
		var t matrix
		switch {
		case name == "matrix" && len(args) == 6:
			t = matrix{args[0], args[1], args[2], args[3], args[4], args[5]}
		case name == "translate" && len(args) == 1:
			t = translate(args[0], 0)
		case name == "translate" && len(args) == 2:
			t = translate(args[0], args[1])
		case name == "scale" && len(args) == 1:
			t = scale(args[0], args[0])
		case name == "scale" && len(args) == 2:
			t = scale(args[0], args[1])
		case name == "rotate" && len(args) == 1:
			t = rotate(args[0])
		case name == "rotate" && len(args) == 3:
			t = translate(args[1], args[2]).mul(rotate(args[0])).mul(translate(-args[1], -args[2]))
		case (name == "skewx") && len(args) == 1:
			t = matrix{1, 0, math.Tan(args[0] * math.Pi / 180), 1, 0, 0}
		case (name == "skewy") && len(args) == 1:
			t = matrix{1, math.Tan(args[0] * math.Pi / 180), 0, 1, 0, 0}
		default:
			return identity, false
		}
		m = m.mul(t)
	}
}

// length is a parsed SVG length; unit is "" for user units.
type length struct {
	v    float64
	unit string
}

func parseLength(s string) (length, bool) {
	s = strings.TrimSpace(s)
	sc := scanner{s: s}
	v, ok := sc.number()
	if !ok {
		return length{}, false
	}
	unit := strings.ToLower(strings.TrimSpace(s[sc.i:]))
	switch unit {
	case "", "px", "pt", "pc", "mm", "cm", "in", "em", "ex", "%", "q", "rem":
		return length{v, unit}, true
	}
	return length{}, false
}

// percentage axes for resolving % lengths.
const (
	axisX = iota
	axisY
	axisDiag
)

// lengthCtx gives what relative units need.
type lengthCtx struct {
	vw, vh   float64 // viewport
	fontSize float64
}

func (lc lengthCtx) resolve(l length, axis int) float64 {
	switch l.unit {
	case "", "px":
		return l.v
	case "pt":
		return l.v * 4 / 3
	case "pc":
		return l.v * 16
	case "mm":
		return l.v * 96 / 25.4
	case "cm":
		return l.v * 96 / 2.54
	case "q":
		return l.v * 96 / 101.6
	case "in":
		return l.v * 96
	case "em":
		return l.v * lc.fontSize
	case "rem":
		return l.v * 16
	case "ex":
		return l.v * lc.fontSize / 2
	case "%":
		switch axis {
		case axisX:
			return l.v / 100 * lc.vw
		case axisY:
			return l.v / 100 * lc.vh
		default:
			return l.v / 100 * math.Sqrt((lc.vw*lc.vw+lc.vh*lc.vh)/2)
		}
	}
	return l.v
}

// num parses a plain number attribute.
func num(s string) (float64, bool) {
	sc := scanner{s: strings.TrimSpace(s)}
	v, ok := sc.number()
	if !ok || !sc.done() {
		return 0, false
	}
	return v, true
}

// viewBox parses "minx miny w h".
func parseViewBox(s string) (rect, bool) {
	v := numbers(s)
	if len(v) != 4 || v[2] <= 0 || v[3] <= 0 {
		return rect{}, false
	}
	return rect{v[0], v[1], v[2], v[3]}, true
}

// aspect is a parsed preserveAspectRatio.
type aspect struct {
	ax, ay float64 // 0, 0.5 or 1: min, mid, max
	none   bool
	slice  bool
}

func parseAspect(s string) aspect {
	a := aspect{ax: 0.5, ay: 0.5}
	f := strings.Fields(s)
	if len(f) > 0 && f[0] == "defer" {
		f = f[1:]
	}
	if len(f) == 0 {
		return a
	}
	if f[0] == "none" {
		a.none = true
		return a
	}
	if len(f[0]) == 8 {
		x, y := f[0][:4], f[0][4:]
		pos := map[string]float64{"xMin": 0, "xMid": 0.5, "xMax": 1, "YMin": 0, "YMid": 0.5, "YMax": 1}
		vx, ok1 := pos[x]
		vy, ok2 := pos[y]
		if ok1 && ok2 {
			a.ax, a.ay = vx, vy
		}
	}
	if len(f) > 1 && f[1] == "slice" {
		a.slice = true
	}
	return a
}

// viewBoxTransform maps vb onto the viewport (x, y, w, h).
func viewBoxTransform(vb rect, a aspect, x, y, w, h float64) matrix {
	sx, sy := w/vb.w, h/vb.h
	if a.none {
		return translate(x, y).mul(scale(sx, sy)).mul(translate(-vb.x, -vb.y))
	}
	s := math.Min(sx, sy)
	if a.slice {
		s = math.Max(sx, sy)
	}
	tx := x + (w-vb.w*s)*a.ax
	ty := y + (h-vb.h*s)*a.ay
	return translate(tx, ty).mul(scale(s, s)).mul(translate(-vb.x, -vb.y))
}
