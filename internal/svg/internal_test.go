// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/testutil"
)

// refLimits are the allowed shares of differing pixels against resvg,
// above the 2% default, with the reason.
var refLimits = map[string]float64{
	// What kx does not draw (or draws straight): resvg does.
	"unsupported": 0.4,
	// resvg rounds the document size to whole pixels first, which leaves
	// a background column and shifts thin lines.
	"graphviz_cluster": 0.03,
}

// TestReferences renders every fixture and compares it with resvg's
// render (testdata/svg/ref, made by gen-ref.sh).
func TestReferences(t *testing.T) {
	dir := filepath.Join(testutil.RepoRoot(), "testdata", "svg")
	files, err := filepath.Glob(filepath.Join(dir, "*.svg"))
	if err != nil || len(files) == 0 {
		t.Fatal("no fixtures", err)
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".svg")
		t.Run(name, func(t *testing.T) {
			rf, err := os.Open(filepath.Join(dir, "ref", name+".png"))
			if err != nil {
				t.Fatalf("no reference: run testdata/svg/gen-ref.sh (%v)", err)
			}
			ref, err := png.Decode(rf)
			rf.Close()
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			m, _, err := Render(context.Background(), data, Options{Width: ref.Bounds().Dx(), Height: ref.Bounds().Dy()})
			if err != nil {
				t.Fatal(err)
			}
			limit := 0.02
			if l, ok := refLimits[name]; ok {
				limit = l
			}
			if d := diffShare(ref, m); d > limit {
				out := filepath.Join(t.TempDir(), name+".png")
				if w, err := os.Create(out); err == nil {
					_ = png.Encode(w, m)
					w.Close()
				}
				t.Errorf("%.1f%% of pixels differ from resvg (limit %.1f%%); kx render: %s", d*100, limit*100, out)
			}
		})
	}
}

func TestPathData(t *testing.T) {
	for _, c := range []struct {
		d    string
		ops  string
		last point
	}{
		{"M10 20L30 40", "ML", point{30, 40}},
		{"M10,20 30,40 50,60", "MLL", point{50, 60}},     // implicit lineto after M
		{"m10 20 10 10", "ML", point{20, 30}},            // relative implicit lineto
		{"M0 0h10v10H0z", "MLLLZ", point{0, 10}},         // last point before Z
		{"M1.5.5l-1-1", "ML", point{0.5, -0.5}},          // compact numbers
		{"M0 0a5 5 0 1 0 10 0", "MCC", point{10, 0}},     // half circle: two quarter curves
		{"M0 0a5 5 0 0010 0", "MCC", point{10, 0}},       // compact flags
		{"M0 0C1 1 2 2 3 3S5 5 6 6", "MCC", point{6, 6}}, // smooth cubic
		{"M0 0Q1 1 2 0T4 0", "MQQ", point{4, 0}},
		{"M0 0L10 10 L", "ML", point{10, 10}}, // error: keep what came before
		{"L10 10", "", point{}},               // no moveto first
		{"M0 0z l5 5", "MZML", point{5, 5}},   // after Z, relative to the start
	} {
		p := parsePathData(c.d)
		var ops strings.Builder
		for _, op := range p.ops {
			ops.WriteByte("MLQCZ"[op])
		}
		if ops.String() != c.ops {
			t.Errorf("%q: ops %s, want %s", c.d, ops.String(), c.ops)
			continue
		}
		if len(p.pts) > 0 {
			if got := p.pts[len(p.pts)-1]; math.Abs(got.x-c.last.x) > 1e-9 || math.Abs(got.y-c.last.y) > 1e-9 {
				t.Errorf("%q: ends at %v, want %v", c.d, got, c.last)
			}
		}
	}
}

func TestColors(t *testing.T) {
	for _, c := range []struct {
		s    string
		want rgba
		ok   bool
	}{
		{"#f00", rgba{1, 0, 0, 1}, true},
		{"#ff000080", rgba{1, 0, 0, 128.0 / 255}, true},
		{"rgb(255, 128, 0)", rgba{1, 128.0 / 255, 0, 1}, true},
		{"rgb(100%, 0%, 0%)", rgba{1, 0, 0, 1}, true},
		{"rgb(255 0 0 / 50%)", rgba{1, 0, 0, 0.5}, true},
		{"rgba(0,0,255,.25)", rgba{0, 0, 1, 0.25}, true},
		{"hsl(120, 100%, 50%)", rgba{0, 1, 0, 1}, true},
		{"RebeccaPurple", rgba{0x66 / 255.0, 0x33 / 255.0, 0x99 / 255.0, 1}, true},
		{"transparent", rgba{}, true},
		{"#12", rgba{}, false},
		{"nonsense", rgba{}, false},
	} {
		got, ok := parseColor(c.s)
		if ok != c.ok {
			t.Errorf("%q: ok %v", c.s, ok)
			continue
		}
		if ok && (math.Abs(got.r-c.want.r) > 1e-3 || math.Abs(got.g-c.want.g) > 1e-3 || math.Abs(got.b-c.want.b) > 1e-3 || math.Abs(got.a-c.want.a) > 1e-3) {
			t.Errorf("%q: %v, want %v", c.s, got, c.want)
		}
	}
}

func TestTransform(t *testing.T) {
	m, ok := parseTransform("translate(10,20) rotate(90) scale(2)")
	if !ok {
		t.Fatal("not parsed")
	}
	if p := m.apply(point{1, 0}); math.Abs(p.x-10) > 1e-9 || math.Abs(p.y-22) > 1e-9 {
		t.Errorf("got %v, want (10, 22)", p)
	}
	if _, ok := parseTransform("rotate(10"); ok {
		t.Error("a syntax error must make the transform ignored")
	}
	if m, ok := parseTransform("rotate(90 10 10)"); !ok || m.apply(point{20, 10}).sub(point{10, 20}).len() > 1e-9 {
		t.Error("rotate about a point")
	}
}

func TestCascade(t *testing.T) {
	doc, err := parseDocument(context.Background(), []byte(`<svg xmlns="http://www.w3.org/2000/svg"><style>
		rect{fill:red} .c{fill:green} #i{fill:blue} g > .k{fill:navy} .imp{fill:gold!important}</style>
		<g><rect id="a"/><rect id="b" class="c"/><rect id="i" class="c"/><rect id="d" class="k c"/>
		<rect id="e" class="imp" style="fill:pink"/><rect id="f" class="c" style="fill:pink"/><rect id="g" fill="teal"/></g></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a": "red", "b": "green", "i": "blue", "d": "navy", "e": "gold", "f": "pink", "g": "red"}
	for id, w := range want {
		if got := doc.ids[id].decls["fill"].value; got != w {
			t.Errorf("#%s: fill %s, want %s", id, got, w)
		}
	}
}

// coverage sums a mask: the painted area in pixels.
func coverage(m *mask) float64 {
	s := 0.0
	if m == nil {
		return 0
	}
	m.rows(func(_, _, _ int, cov []float32) {
		for _, v := range cov {
			s += float64(v)
		}
	})
	return s
}

func TestRasterArea(t *testing.T) {
	clip := imageRect(100, 100)
	// A rectangle at fractional coordinates.
	r := [][]point{{{10.3, 10.6}, {50.8, 10.6}, {50.8, 40.1}, {10.3, 40.1}}}
	if got, want := coverage(rasterize(r, ruleNonZero, clip)), 40.5*29.5; math.Abs(got-want) > 0.01 {
		t.Errorf("rect area %.3f, want %.3f", got, want)
	}
	// A circle, flattened.
	p := &path{}
	p.moveTo(point{80, 50})
	p.arcTo(point{80, 50}, 30, 30, 0, false, true, point{20, 50})
	p.arcTo(point{20, 50}, 30, 30, 0, false, true, point{80, 50})
	if got, want := coverage(rasterize(fillPolys(p, identity, nil), ruleNonZero, clip)), math.Pi*900; math.Abs(got-want)/want > 0.005 { // chords lie inside the curve
		t.Errorf("circle area %.1f, want %.1f", got, want)
	}
	// Even-odd: a square with a square hole, both wound the same way.
	sq := func(a, b float64) []point { return []point{{a, a}, {b, a}, {b, b}, {a, b}} }
	if got := coverage(rasterize([][]point{sq(10, 90), sq(30, 70)}, ruleEvenOdd, clip)); math.Abs(got-(6400-1600)) > 0.01 {
		t.Errorf("evenodd area %.1f, want 4800", got)
	}
	if got := coverage(rasterize([][]point{sq(10, 90), sq(30, 70)}, ruleNonZero, clip)); math.Abs(got-6400) > 0.01 {
		t.Errorf("nonzero area %.1f, want 6400", got)
	}
	// Shapes partly outside the canvas are clipped exactly.
	if got := coverage(rasterize([][]point{sq(-50, 50)}, ruleNonZero, clip)); math.Abs(got-2500) > 0.01 {
		t.Errorf("clipped area %.1f, want 2500", got)
	}
}

func TestStrokeArea(t *testing.T) {
	clip := imageRect(200, 200)
	line := []polyline{{pts: []point{{20, 50}, {120, 50}}, corner: []bool{true, true}}}
	for _, c := range []struct {
		cap  int
		want float64
	}{
		{capButt, 100 * 10},
		{capSquare, 110 * 10},
		{capRound, 100*10 + math.Pi*25},
	} {
		got := coverage(rasterize(strokePolys(line, strokeOpts{width: 10, cap: c.cap, tol: 0.05}), ruleNonZero, clip))
		if math.Abs(got-c.want)/c.want > 0.003 {
			t.Errorf("cap %d: area %.1f, want %.1f", c.cap, got, c.want)
		}
	}
	// Dashes: 10 on, 10 off over 100 px is half the line.
	got := coverage(rasterize(strokePolys(line, strokeOpts{width: 4, dash: []float64{10, 10}, tol: 0.05}), ruleNonZero, clip))
	if math.Abs(got-200) > 0.5 {
		t.Errorf("dashed area %.1f, want 200", got)
	}
	// A closed square outline: (outer - inner) area, mitered corners.
	sq := []polyline{{pts: []point{{50, 50}, {150, 50}, {150, 150}, {50, 150}}, corner: []bool{true, true, true, true}, closed: true}}
	got = coverage(rasterize(strokePolys(sq, strokeOpts{width: 10, join: joinMiter, miterLimit: 4, tol: 0.05}), ruleNonZero, clip))
	if want := 110.0*110 - 90*90; math.Abs(got-want) > 0.5 {
		t.Errorf("square outline %.1f, want %.1f", got, want)
	}
}

func TestTextLayout(t *testing.T) {
	doc, err := parseDocument(context.Background(), []byte(`<svg xmlns="http://www.w3.org/2000/svg">
		<text id="t" x="100" y="50" text-anchor="middle" font-family="sans-serif" font-size="20">  a   b
		c </text></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	r := &renderer{doc: doc, styles: map[*node]*style{}, active: map[*node]bool{}, ctx: context.Background()}
	r.rootStyle = computeStyle(doc.root, initialStyle(300, 150))
	n := doc.ids["t"]
	tl := r.layoutText(n, computeStyle(n, r.rootStyle))
	if len(tl.glyphs) != 5 { // "a b c" after collapsing
		t.Fatalf("%d glyphs, want 5", len(tl.glyphs))
	}
	mid := (tl.box.x0 + tl.box.x1) / 2
	if math.Abs(mid-100) > 0.5 {
		t.Errorf("middle-anchored text centered at %.2f, want 100", mid)
	}
	// Arial metrics: "a b c" at 20 px is 5 advances.
	if w := tl.box.x1 - tl.box.x0; w < 40 || w > 50 {
		t.Errorf("width %.1f, want about 44 (Arial metrics)", w)
	}
}

func imageRect(w, h int) image.Rectangle { return image.Rect(0, 0, w, h) }

// Hostile and degenerate input must fail fast with a limit or render.
func TestHostile(t *testing.T) {
	// Each level uses the previous one ten times: 10^9 shapes.
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><defs><rect id="l0" width="1" height="1"/>`)
	for i := 1; i <= 9; i++ {
		fmt.Fprintf(&b, `<g id="l%d">`, i)
		for k := 0; k < 10; k++ {
			fmt.Fprintf(&b, `<use href="#l%d"/>`, i-1)
		}
		b.WriteString(`</g>`)
	}
	b.WriteString(`</defs><use href="#l9"/></svg>`)
	// Patterns nested 30 deep, each a canvas-sized tile of the next.
	var pc strings.Builder
	pc.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="1000" height="1000"><defs>`)
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&pc, `<pattern id="p%d" width="1000" height="1000" patternUnits="userSpaceOnUse"><rect width="1000" height="1000" fill="url(#p%d)"/></pattern>`, i, i+1)
	}
	pc.WriteString(`<pattern id="p30" width="10" height="10" patternUnits="userSpaceOnUse"><circle cx="5" cy="5" r="4"/></pattern></defs><rect width="1000" height="1000" fill="url(#p0)"/></svg>`)
	// Each pattern draws the next one 10 times, each at its own scale:
	// no tile can be shared.
	var pf strings.Builder
	pf.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="1000" height="1000"><defs><pattern id="f0" width="1000" height="1000" patternUnits="userSpaceOnUse"><rect width="1000" height="1000" fill="red"/></pattern>`)
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&pf, `<pattern id="f%d" width="1000" height="1000" patternUnits="userSpaceOnUse">`, i)
		for k := 1; k <= 10; k++ {
			fmt.Fprintf(&pf, `<rect width="1000" height="1000" transform="scale(%d)" fill="url(#f%d)"/>`, k, i-1)
		}
		pf.WriteString(`</pattern>`)
	}
	pf.WriteString(`</defs><rect width="1000" height="1000" fill="url(#f8)"/></svg>`)
	deep := `<svg xmlns="http://www.w3.org/2000/svg">` + strings.Repeat("<g>", 600) + strings.Repeat("</g>", 600) + `</svg>`
	entities := `<?xml version="1.0"?><!DOCTYPE svg [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;&a;&a;"><!ENTITY c "&b;&b;&b;&b;&b;&b;&b;&b;&b;&b;">]>` +
		`<svg xmlns="http://www.w3.org/2000/svg"><text y="10">&c;&c;&c;</text></svg>`
	for _, c := range []struct {
		name, svg string
		opt       Options
		limit     bool
		fails     bool
	}{
		{"use explosion", b.String(), Options{}, true, true},
		{"deep nesting", deep, Options{}, true, true},
		{"pattern chain", pc.String(), Options{}, false, false},
		{"pattern fan-out", pf.String(), Options{}, true, true},
		{"huge size", `<svg xmlns="http://www.w3.org/2000/svg" width="100000" height="100000"/>`, Options{}, true, true},
		{"entities stay literal", entities, Options{Width: 50}, false, false},
		{"use cycle", `<svg xmlns="http://www.w3.org/2000/svg"><g id="a"><use href="#b"/></g><g id="b"><use href="#a"/></g><use href="#a"/></svg>`, Options{}, false, false},
		{"gradient cycle", `<svg xmlns="http://www.w3.org/2000/svg"><linearGradient id="a" href="#b"/><linearGradient id="b" href="#a"/><rect width="10" height="10" fill="url(#a)"/></svg>`, Options{}, false, false},
		{"clip cycle", `<svg xmlns="http://www.w3.org/2000/svg"><clipPath id="a" clip-path="url(#a)"><rect width="5" height="5"/></clipPath><rect width="10" height="10" clip-path="url(#a)"/></svg>`, Options{}, false, false},
		{"marker in marker", `<svg xmlns="http://www.w3.org/2000/svg"><marker id="m"><path d="M0 0L2 2" marker-end="url(#m)" stroke="red"/></marker><path d="M0 0L10 10" marker-end="url(#m)" stroke="red"/></svg>`, Options{}, false, false},
		{"NaN and huge numbers", `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20"><path d="M1e308 1e308L-1e308 5Z"/><rect width="1e400" height="5"/><circle r="NaN"/><path d="M0 0" transform="scale(0)"/></svg>`, Options{}, false, false},
		{"absurd dash", `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20"><path d="M0 0L1e7 0" stroke="red" stroke-dasharray="0.0001"/></svg>`, Options{}, false, false},
		{"not svg", `<html/>`, Options{}, false, true},
		{"broken xml", `<svg xmlns="http://www.w3.org/2000/svg"><g></svg>`, Options{}, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			start := time.Now()
			_, _, err := Render(context.Background(), []byte(c.svg), c.opt)
			// Half a second at most on a desktop, 5.3 s once on a busy CI runner.
			// Without its limit, a hostile file takes far longer than this.
			if took := time.Since(start); took > 20*raceSlowdown*time.Second {
				t.Errorf("took %s", took)
			}
			if (err != nil) != c.fails {
				t.Fatalf("err = %v", err)
			}
			if c.limit && !errors.Is(err, errLimit) {
				t.Errorf("want a limit error, got %v", err)
			}
		})
	}
}

func TestTimeout(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="2000" height="2000">`)
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&b, `<circle cx="%d" cy="%d" r="900" fill-opacity="0.01"/>`, i%2000, i%1999)
	}
	b.WriteString(`</svg>`)
	for _, c := range []struct{ name, svg string }{
		{"many shapes", b.String()},
		// One shape, a million dashes: the deadline is checked inside it.
		{"one huge stroke", `<svg xmlns="http://www.w3.org/2000/svg" width="3000" height="3000"><path d="M0 0C3000 0 0 3000 3000 3000" stroke="red" stroke-width="2000" stroke-dasharray="0.01 0.01"/></svg>`},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			start := time.Now()
			_, _, err := Render(ctx, []byte(c.svg), Options{})
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("err = %v, want deadline exceeded", err)
			}
			if took := time.Since(start); took > 2*raceSlowdown*time.Second {
				t.Errorf("stopped after %s", took)
			}
		})
	}
}

func FuzzRender(f *testing.F) {
	files, _ := filepath.Glob(filepath.Join(testutil.RepoRoot(), "testdata", "svg", "*.svg"))
	for _, p := range files {
		if data, err := os.ReadFile(p); err == nil {
			f.Add(data)
		}
	}
	f.Add([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0a1 1 0 1 1 2 2"/></svg>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _, err := Render(ctx, data, Options{Width: 32, Height: 32})
		if err != nil && strings.HasPrefix(err.Error(), "internal error") {
			t.Fatal(err)
		}
	})
}
