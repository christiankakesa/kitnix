// SPDX-License-Identifier: Apache-2.0

package audio

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

var levels = []rune("▁▂▃▄▅▆▇█")

// waveText draws the envelope as rows of level blocks: one character per
// bucket, from -60 dBFS (▁) to 0 dBFS (█); · is quieter than -60 dBFS.
func waveText(env []float32, cols int, from, seconds float64) []string {
	var lines []string
	rows := (len(env) + cols - 1) / cols
	tw := len(clock(from + seconds))
	for r := range rows {
		var b strings.Builder
		t := from + seconds*float64(r*cols)/float64(len(env))
		fmt.Fprintf(&b, "%*s ", tw, clock(t))
		for _, v := range env[r*cols : min(len(env), (r+1)*cols)] {
			d := dB(float64(v))
			if d < -60 {
				b.WriteRune('·')
				continue
			}
			i := int((d + 60) / 60 * float64(len(levels)))
			b.WriteRune(levels[min(max(i, 0), len(levels)-1)])
		}
		lines = append(lines, b.String())
	}
	return lines
}

var (
	bg     = color.RGBA{24, 24, 28, 255}
	grid   = color.RGBA{60, 60, 68, 255}
	ink    = color.RGBA{200, 200, 210, 255}
	waveC  = color.RGBA{90, 170, 255, 255}
	margin = struct{ left, bottom, top, right int }{48, 18, 10, 8}
)

// waveImage draws min/max of the mono mix per column.
func waveImage(a *Analysis, w, h int, from, seconds float64) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(m, m.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)
	plot := image.Rect(margin.left, margin.top, w-margin.right, h-margin.bottom)
	mid := (plot.Min.Y + plot.Max.Y) / 2
	half := float64(plot.Dy()) / 2
	for _, lv := range []float64{1, 0.5, 0, -0.5, -1} {
		y := mid - int(lv*half)
		hline(m, plot.Min.X, plot.Max.X, min(y, plot.Max.Y-1), grid)
		label(m, 4, min(y, plot.Max.Y-1)+4, fmt.Sprintf("%+.1f", lv))
	}
	timeAxis(m, plot, from, seconds)
	n := len(a.Min)
	for x := plot.Min.X; x < plot.Max.X; x++ {
		b := (x - plot.Min.X) * n / plot.Dx()
		lo, hi := float64(a.Min[b]), float64(a.Max[b])
		y0, y1 := mid-int(hi*half), mid-int(lo*half)
		for y := max(y0, plot.Min.Y); y <= min(y1, plot.Max.Y-1); y++ {
			m.SetRGBA(x, y, waveC)
		}
	}
	return m
}

// magma-like color map, dark to bright.
var cmap = []color.RGBA{{0, 0, 4, 255}, {40, 11, 84, 255}, {101, 21, 110, 255}, {159, 42, 99, 255},
	{212, 72, 66, 255}, {245, 125, 21, 255}, {250, 193, 39, 255}, {252, 255, 164, 255}}

func colorAt(t float64) color.RGBA {
	t = math.Min(math.Max(t, 0), 1) * float64(len(cmap)-1)
	i := int(t)
	if i >= len(cmap)-1 {
		return cmap[len(cmap)-1]
	}
	f := t - float64(i)
	a, b := cmap[i], cmap[i+1]
	mix := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*f) }
	return color.RGBA{mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B), 255}
}

// specImage draws the spectrogram: time left to right, log frequency
// bottom to top, 90 dB of range below the loudest cell.
func specImage(s *spectrogram, from, seconds float64, w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(m, m.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)
	plot := image.Rect(margin.left, margin.top, w-margin.right, h-margin.bottom)
	d := s.dB()
	for x := range plot.Dx() {
		for y := range plot.Dy() {
			v := d[x*s.height+(plot.Dy()-1-y)]
			m.SetRGBA(plot.Min.X+x, plot.Min.Y+y, colorAt((v+90)/90))
		}
	}
	for _, f := range []float64{50, 100, 200, 500, 1000, 2000, 5000, 10000, 20000} {
		if f < s.fmin || f > s.fmax {
			continue
		}
		r := math.Log(f/s.fmin) / math.Log(s.fmax/s.fmin) * float64(s.height-1)
		y := plot.Max.Y - 1 - int(r)
		for x := plot.Min.X - 4; x < plot.Min.X; x++ {
			m.SetRGBA(x, y, ink)
		}
		txt := fmt.Sprintf("%g", f)
		if f >= 1000 {
			txt = fmt.Sprintf("%gk", f/1000)
		}
		label(m, 4, y+4, txt)
	}
	timeAxis(m, plot, from, seconds)
	return m
}

func hline(m *image.RGBA, x0, x1, y int, c color.RGBA) {
	for x := x0; x < x1; x++ {
		m.SetRGBA(x, y, c)
	}
}

func label(m draw.Image, x, y int, s string) {
	d := font.Drawer{Dst: m, Src: image.NewUniform(ink), Face: basicfont.Face7x13, Dot: fixed.P(x, y)}
	d.DrawString(s)
}

// timeAxis puts about one tick per 100 px under the plot, on round times.
func timeAxis(m *image.RGBA, plot image.Rectangle, from, seconds float64) {
	if seconds <= 0 {
		return
	}
	want := seconds / math.Max(1, float64(plot.Dx())/110)
	step := 0.001
	for _, s := range []float64{0.001, 0.002, 0.005, 0.01, 0.02, 0.05, 0.1, 0.2, 0.5, 1, 2, 5, 10, 15, 30, 60, 120, 300, 600, 900, 1800, 3600} {
		step = s
		if s >= want {
			break
		}
	}
	for t := math.Ceil(from/step) * step; t <= from+seconds; t += step {
		x := plot.Min.X + int((t-from)/seconds*float64(plot.Dx()))
		if x >= plot.Max.X {
			break
		}
		for y := plot.Max.Y; y < plot.Max.Y+3; y++ {
			m.SetRGBA(x, y, ink)
		}
		txt := shortClock(t, step)
		label(m, min(x+2, plot.Max.X-7*len(txt)), plot.Max.Y+13, txt)
	}
}

// shortClock formats a tick: 1:30, 0:01.5, 0.25.
func shortClock(t, step float64) string {
	switch {
	case step >= 1:
		return fmt.Sprintf("%d:%02d", int(t)/60, int(t)%60)
	case step >= 0.1:
		return fmt.Sprintf("%d:%04.1f", int(t)/60, math.Mod(t, 60))
	}
	return fmt.Sprintf("%.3f", t)
}

// clock formats seconds as m:ss.mmm (h:mm:ss.mmm from an hour).
func clock(sec float64) string {
	ms := int64(math.Round(sec * 1000))
	h, m := ms/3600000, ms/60000%60
	s := float64(ms%60000) / 1000
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%06.3f", h, m, s)
	}
	return fmt.Sprintf("%d:%06.3f", m, s)
}
