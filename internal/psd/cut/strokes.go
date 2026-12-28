// SPDX-License-Identifier: Apache-2.0

package cut

import (
	"context"
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"
)

const (
	maxPoints = 1_000_000
	maxWidth  = 1000
	maxCoord  = 1_000_000
	// MaxParts bounds the parts of one painting.
	MaxParts = 500
)

// Strokes is a guide in text form.
type Strokes struct {
	Parts []string // back first
	List  []Stroke
}

// Stroke is a line of round points that marks a part.
type Stroke struct {
	Line   int // in the text, from 1
	Part   Part
	Width  float64
	Points []Point
}

// Point is a place in the painting. The middle of a pixel is a whole number.
type Point struct{ X, Y float64 }

// SyntaxError says what is wrong in a line of the text.
type SyntaxError struct {
	Line int // 0 for the text as a whole
	Text string
}

func (e *SyntaxError) Error() string {
	if e.Line == 0 {
		return e.Text
	}
	return fmt.Sprintf("line %d: %s", e.Line, e.Text)
}

// ParseStrokes reads lines of two kinds: "parts" and the names of all parts,
// back first; and a stroke, which is a name, a width in pixels and points as
// x,y. What follows a # is a comment.
func ParseStrokes(text string) (*Strokes, error) {
	s := &Strokes{}
	type pending struct {
		line   int
		fields []string
	}
	var strokes []pending
	n := 0
	for line := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		n++
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(line)
		switch {
		case len(f) == 0:
		case f[0] == "parts":
			s.Parts = append(s.Parts, f[1:]...)
		default:
			strokes = append(strokes, pending{n, f})
		}
	}
	if len(s.Parts) == 0 {
		return nil, &SyntaxError{Text: `no line with the parts, back first, e.g. "parts tail chest head"`}
	}
	if len(s.Parts) > MaxParts {
		return nil, &SyntaxError{Text: fmt.Sprintf("%d parts, over %d", len(s.Parts), MaxParts)}
	}
	index := map[string]Part{}
	for i, name := range s.Parts {
		if name == "parts" {
			return nil, &SyntaxError{Text: `a part cannot be named "parts"`}
		}
		index[name] = Part(i + 1)
	}
	points := 0
	for _, p := range strokes {
		fail := func(format string, args ...any) (*Strokes, error) {
			return nil, &SyntaxError{Line: p.line, Text: fmt.Sprintf(format, args...)}
		}
		k := index[p.fields[0]]
		if k == 0 {
			return fail("%q is not in the parts line", clip(p.fields[0]))
		}
		if len(p.fields) < 3 {
			return fail("a stroke is a part, a width and points, e.g. %s 10 336,186 330,262", clip(p.fields[0]))
		}
		width, ok := number(p.fields[1])
		if !ok || width < 1 || width > maxWidth {
			return fail("bad width %q: 1 to %d pixels", clip(p.fields[1]), maxWidth)
		}
		st := Stroke{Line: p.line, Part: k, Width: width, Points: make([]Point, len(p.fields)-2)}
		if points += len(st.Points); points > maxPoints {
			return fail("over %d points", maxPoints)
		}
		for i, text := range p.fields[2:] {
			a, b, _ := strings.Cut(text, ",")
			x, okX := number(a)
			y, okY := number(b)
			if !okX || !okY {
				return fail("bad point %q: x,y", clip(text))
			}
			st.Points[i] = Point{x, y}
		}
		s.List = append(s.List, st)
	}
	return s, nil
}

func number(s string) (float64, bool) {
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil && math.Abs(v) <= maxCoord // not for NaN either
}

func clip(s string) string {
	if len(s) > 40 {
		return s[:40] + "…"
	}
	return s
}

// Each calls f for the pixels of bounds that a stroke covers, those of a bend
// more than once.
func (s *Stroke) Each(ctx context.Context, bounds image.Rectangle, f func(x, y int)) error {
	r := s.Width / 2
	for i, b := range s.Points {
		if err := ctx.Err(); err != nil {
			return err
		}
		a := s.Points[max(0, i-1)]
		if i == 0 && len(s.Points) > 1 {
			continue
		}
		Segment(a, b, r, bounds, f)
	}
	return nil
}

// Segment calls f for the pixels of bounds that are at most r from the line
// between a and b.
func Segment(a, b Point, r float64, bounds image.Rectangle, f func(x, y int)) {
	box := image.Rect(int(math.Floor(min(a.X, b.X)-r)), int(math.Floor(min(a.Y, b.Y)-r)),
		int(math.Ceil(max(a.X, b.X)+r))+1, int(math.Ceil(max(a.Y, b.Y)+r))+1).Intersect(bounds)
	// float64() keeps processors from joining a product and a sum, which
	// rounds differently: the same strokes mark the same pixels everywhere.
	dot := func(ax, ay, bx, by float64) float64 { return float64(ax*bx) + float64(ay*by) }
	dx, dy := b.X-a.X, b.Y-a.Y
	long := dot(dx, dy, dx, dy)
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			px, py := float64(x)-a.X, float64(y)-a.Y
			t := 0.0
			if long > 0 {
				t = max(0, min(1, dot(px, py, dx, dy)/long))
			}
			ex, ey := px-float64(t*dx), py-float64(t*dy)
			if dot(ex, ey, ex, ey) <= float64(r*r) {
				f(x, y)
			}
		}
	}
}
