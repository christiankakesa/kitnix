// SPDX-License-Identifier: Apache-2.0

package cut

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// draw makes a painting and its marks of text: a letter is a colour, and a
// digit a mark on light paint.
func draw(rows ...string) (Painting, []Part) {
	h, w := len(rows), len(rows[0])
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	marks := make([]Part, w*h)
	colours := map[byte]color.NRGBA{
		'.': {}, 'o': {200, 200, 200, 255}, '#': {0, 0, 0, 255}, '~': {200, 200, 200, 60}, 'r': {200, 120, 120, 255},
	}
	for y, row := range rows {
		for x := range w {
			c, ok := colours[row[x]]
			if !ok {
				c = colours['o']
				marks[y*w+x] = Part(row[x] - '0')
			}
			m.SetNRGBA(x, y, c)
		}
	}
	return Painting{Image: m}, marks
}

func show(parts []Part, w int) string {
	var b strings.Builder
	for i, p := range parts {
		if i > 0 && i%w == 0 {
			b.WriteByte('\n')
		}
		b.WriteByte(".123456789"[p])
	}
	return b.String()
}

func TestCut(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		rows []string
		want string
		far  int
	}{
		{"Cut_plain_paint_goes_to_the_nearest", []string{"1ooooo2"}, "1112222", 0},
		{"Cut_a_change_of_colour_is_a_border", []string{"1ooooooooor2", "ooooooooooro"}, "111111111122\n111111111122", 0},
		{"Cut_a_line_goes_to_the_front", []string{"1ooooo##o2", "oooooo##oo"}, "1111112222\n1111112222", 0},
		{"Cut_a_line_goes_to_the_front_on_the_left_too", []string{"2ooooo##o1", "oooooo##oo"}, "2222222211\n2222222211", 0},
		{"Cut_the_way_leads_around_a_gap", []string{"2.1", "o.o", "o.o", "ooo", "o.."}, "2.1\n2.1\n2.1\n221\n2..", 0},
		{"Cut_soft_edges_follow", []string{"~1o~.~2~"}, "1111.222", 0},
		{"Cut_an_island_goes_to_the_nearest", []string{"1o...o.o2"}, "11...2.22", 1},
		{"Cut_a_soft_and_a_solid_island", []string{"1o...o..~~"}, "11...1..11", 3},
		{"Cut_nothing_painted", []string{"...."}, "....", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, marks := draw(tt.rows...)
			got, far, err := Cut(t.Context(), p, marks)
			if err != nil {
				t.Fatal(err)
			}
			if s := show(got, len(tt.rows[0])); s != tt.want || len(far) != tt.far {
				t.Errorf("got %d far and\n%s\nwant %d and\n%s", len(far), s, tt.far, tt.want)
			}
		})
	}
}

// A step into another of the painter's groups is a longer way.
func TestCutGroups(t *testing.T) {
	t.Parallel()
	p, marks := draw("1oooooooo2")
	p.Group = []uint16{1, 1, 2, 2, 2, 2, 2, 2, 2, 2}
	got, _, err := Cut(t.Context(), p, marks)
	if s := show(got, 10); err != nil || s != "1122222222" {
		t.Errorf("got %s, %v", s, err)
	}
}

// Whatever the painting: each visible pixel has a part, no other has one, and
// a marked pixel keeps its own. The ways are the shortest, as a slow search
// that has no order finds them, too.
func TestCutRandom(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1, 2))
	for round := range 300 {
		w, h := 1+rng.IntN(14), 1+rng.IntN(14)
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		marks := make([]Part, w*h)
		group := make([]uint16, w*h)
		marked := false
		for i := range marks {
			shade := uint8(rng.IntN(3) * 100)
			copy(m.Pix[i*4:], []uint8{shade, shade / 2, uint8(rng.IntN(20)), []uint8{0, 90, 255, 255, 255}[rng.IntN(5)]})
			group[i] = uint16(rng.IntN(8) / 7)
			if rng.IntN(20) == 0 {
				marks[i] = Part(1 + rng.IntN(4))
				marked = marked || m.Pix[i*4+3] > 0
			}
		}
		got, _, err := Cut(t.Context(), Painting{m, group}, marks)
		if err != nil {
			t.Fatal(err)
		}
		for i, part := range got {
			visible := m.Pix[i*4+3] > 0
			if (part != 0) != (visible && marked) || (visible && marks[i] != 0 && part != marks[i]) {
				t.Fatalf("round %d: pixel %d has part %d; visible %v, mark %d", round, i, part, visible, marks[i])
			}
		}
	}
}

func TestGrowIsShortest(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(3, 4))
	for round := range 200 {
		w, h := 1+rng.IntN(9), 1+rng.IntN(9)
		n := w * h
		cost, in := make([]int64, n), make([]bool, n)
		g := &grower{w: w, h: h, parts: make([]Part, n), dist: make([]int64, n), next: make([]int32, n), prev: make([]int32, n)}
		dist, parts := make([]int64, n), make([]Part, n)
		for i := range n {
			cost[i], in[i] = int64(rng.IntN(4)*4000), rng.IntN(6) > 0
			dist[i] = none
			if rng.IntN(8) == 0 {
				g.parts[i] = Part(1 + rng.IntN(3))
				if in[i] {
					dist[i], parts[i] = 0, g.parts[i]
				}
			}
		}
		extra := func(i, j int) int64 { return max(cost[i], cost[j]) }
		if err := g.grow(t.Context(), func(i int) bool { return in[i] }, extra); err != nil {
			t.Fatal(err)
		}
		for changed := true; changed; {
			changed = false
			for i := range n {
				for j := range n {
					dx, dy := i%w-j%w, i/w-j/w
					if i == j || !in[i] || !in[j] || dist[i] == none || dx*dx > 1 || dy*dy > 1 {
						continue
					}
					d := dist[i] + unit + extra(i, j)
					if dx != 0 && dy != 0 {
						d += diagonal - unit
					}
					if d < dist[j] || (d == dist[j] && parts[i] > parts[j]) {
						dist[j], parts[j], changed = d, parts[i], true
					}
				}
			}
		}
		for i := range n {
			if in[i] && (g.dist[i] != dist[i] || g.parts[i] != parts[i]) {
				t.Fatalf("round %d, %dx%d, pixel %d: %d for part %d, want %d for part %d", round, w, h, i, g.dist[i], g.parts[i], dist[i], parts[i])
			}
		}
	}
}

func TestCutStops(t *testing.T) {
	t.Parallel()
	p, marks := draw("1ooooo2")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := Cut(ctx, p, marks); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestParseStrokes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, in, fail string
		parts          []string
		strokes        int
	}{
		{"ParseStrokes_parts_and_strokes", "\ufeff# back first\r\nparts tail head\r\nhead 10 1,2 3.5,-4 # nose\r\n\r\ntail 1 5,5\r\n", "", []string{"tail", "head"}, 2},
		{"ParseStrokes_parts_in_two_lines", "parts a b\nparts c", "", []string{"a", "b", "c"}, 0},
		{"ParseStrokes_parts_after_the_strokes", "a 3 1,1\nparts a", "", []string{"a"}, 1},
		{"ParseStrokes_no_parts_line", "head 10 1,2", `no line with the parts, back first, e.g. "parts tail chest head"`, nil, 0},
		{"ParseStrokes_too_many_parts", "parts" + strings.Repeat(" a", 501), "501 parts, over 500", nil, 0},
		{"ParseStrokes_a_part_named_parts", "parts a parts", `a part cannot be named "parts"`, nil, 0},
		{"ParseStrokes_unknown_part", "parts a\n\nb 10 1,2", `line 3: "b" is not in the parts line`, nil, 0},
		{"ParseStrokes_no_point", "parts a\na 10", "line 2: a stroke is a part, a width and points, e.g. a 10 336,186 330,262", nil, 0},
		{"ParseStrokes_bad_width", "parts a\na 1,2 3,4", `line 2: bad width "1,2": 1 to 1000 pixels`, nil, 0},
		{"ParseStrokes_width_not_a_number", "parts a\na NaN 3,4", `line 2: bad width "NaN": 1 to 1000 pixels`, nil, 0},
		{"ParseStrokes_bad_point", "parts a\na 1 3,4 5", `line 2: bad point "5": x,y`, nil, 0},
		{"ParseStrokes_point_too_far", "parts a\na 1 inf,4", `line 2: bad point "inf,4": x,y`, nil, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, err := ParseStrokes(tt.in)
			if tt.fail != "" {
				var bad *SyntaxError
				if !errors.As(err, &bad) || bad.Error() != tt.fail {
					t.Errorf("got %v, want %s", err, tt.fail)
				}
				return
			}
			if err != nil || !slices.Equal(s.Parts, tt.parts) || len(s.List) != tt.strokes {
				t.Errorf("got %+v, %v", s, err)
			}
		})
	}
}

func FuzzParseStrokes(f *testing.F) {
	f.Add("parts tail head\nhead 10 336,186 330,262 # nose\n")
	f.Add("parts a\na 1 1e6,-1e6 0x1p3,.5")
	f.Fuzz(func(t *testing.T, in string) {
		s, err := ParseStrokes(in)
		if err != nil {
			return
		}
		for _, st := range s.List {
			if st.Part == 0 || int(st.Part) > len(s.Parts) || !(st.Width >= 1 && st.Width <= maxWidth) || len(st.Points) == 0 {
				t.Fatalf("%q: %+v", in, st)
			}
			for _, p := range st.Points {
				if !(math.Abs(p.X) <= maxCoord && math.Abs(p.Y) <= maxCoord) {
					t.Fatalf("%q: %+v", in, p)
				}
			}
			bounds := image.Rect(0, 0, 8, 8)
			if err := st.Each(t.Context(), bounds, func(x, y int) {
				if !image.Pt(x, y).In(bounds) {
					t.Fatalf("%q: outside at %d,%d", in, x, y)
				}
			}); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// A stroke has no gaps, however long it is, and is as wide as it says.
func TestStrokeEach(t *testing.T) {
	t.Parallel()
	count := func(s Stroke) int {
		seen := map[image.Point]bool{}
		if err := s.Each(t.Context(), image.Rect(0, 0, 5000, 50), func(x, y int) { seen[image.Pt(x, y)] = true }); err != nil {
			t.Fatal(err)
		}
		return len(seen)
	}
	for _, tt := range []struct {
		name string
		s    Stroke
		want int
	}{
		{"Each_width_1_is_one_row", Stroke{Width: 1, Points: []Point{{0, 20}, {4999, 20}}}, 5000},
		{"Each_width_3_is_three_rows", Stroke{Width: 3, Points: []Point{{0, 20}, {4999, 20}}}, 15000},
		{"Each_one_point_is_a_dot", Stroke{Width: 1, Points: []Point{{7, 7}}}, 1},
		{"Each_outside_is_nothing", Stroke{Width: 9, Points: []Point{{-900, 7}, {-20, 7}}}, 0},
	} {
		if got := count(tt.s); got != tt.want {
			t.Errorf("%s: %d pixels, want %d", tt.name, got, tt.want)
		}
	}
}
