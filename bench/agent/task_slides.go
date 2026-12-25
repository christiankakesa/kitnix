// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"path/filepath"
	"strconv"
	"strings"
)

// Media: what a video shows, and since when.

const slidesPrompt = `slides.mp4 shows one slide after the other, each with one large shape: a circle, a square, a triangle, a cross or a star.

Write slides.csv with the header start,shape and one row for each slide, in order: the time in seconds at which it appears, to a tenth of a second, and its shape.`

const (
	slidesFPS    = 20
	slidesFrames = 45 * slidesFPS
	slidesClose  = 0.3 // seconds a right time may be off
)

type slide struct {
	frame       int // the first one
	shape       string
	x, y, r     int
	back, front color.RGBA
}

// slides have neighbours with the same shape, and some whose colours are almost
// the same.
var slides = []slide{
	{0, "circle", 200, 170, 90, color.RGBA{235, 235, 230, 255}, color.RGBA{40, 70, 150, 255}},
	{86, "triangle", 420, 180, 100, color.RGBA{230, 236, 232, 255}, color.RGBA{45, 80, 145, 255}},
	{190, "star", 300, 190, 110, color.RGBA{30, 40, 60, 255}, color.RGBA{230, 190, 70, 255}},
	{251, "star", 440, 170, 80, color.RGBA{60, 30, 45, 255}, color.RGBA{120, 200, 180, 255}},
	{377, "square", 220, 180, 85, color.RGBA{225, 215, 200, 255}, color.RGBA{160, 60, 50, 255}},
	{430, "cross", 230, 190, 90, color.RGBA{225, 218, 205, 255}, color.RGBA{155, 65, 60, 255}},
	{571, "circle", 330, 180, 100, color.RGBA{20, 80, 70, 255}, color.RGBA{240, 240, 235, 255}},
	{668, "square", 330, 180, 90, color.RGBA{25, 84, 76, 255}, color.RGBA{235, 238, 230, 255}},
	{802, "triangle", 260, 190, 95, color.RGBA{210, 220, 240, 255}, color.RGBA{90, 40, 110, 255}},
}

func (s slide) has(x, y int) bool {
	dx, dy, r := float64(x-s.x), float64(y-s.y), float64(s.r)
	switch s.shape {
	case "circle":
		return dx*dx+dy*dy <= r*r
	case "square":
		return math.Abs(dx) <= r && math.Abs(dy) <= r
	case "triangle": // from the top to a base of 2r
		return dy >= -r && dy <= r && math.Abs(dx) <= (dy+r)/2
	case "cross":
		a, b := math.Abs(dx), math.Abs(dy)
		return a <= r && b <= r && min(a, b) <= r/3
	case "star": // five points: the distance to the edge between a tip and a notch
		const inner = 0.4
		angle := math.Mod(math.Atan2(dx, -dy)+2*math.Pi, 2*math.Pi/5)
		if angle > math.Pi/5 {
			angle = 2*math.Pi/5 - angle
		}
		px, py := math.Hypot(dx, dy)*math.Cos(angle), math.Hypot(dx, dy)*math.Sin(angle)
		nx, ny := inner*r*math.Cos(math.Pi/5), inner*r*math.Sin(math.Pi/5)
		return (nx-r)*py-ny*(px-r) >= 0
	}
	panic("no shape " + s.shape)
}

func slidesFrame(m *image.RGBA, frame int) {
	s := slides[0]
	for _, next := range slides {
		if frame >= next.frame {
			s = next
		}
	}
	if frame == s.frame { // the later frames of a slide are drawn over it
		for y := range 360 {
			for x := range 640 {
				c := s.back
				if s.has(x, y) {
					c = s.front
				}
				m.SetRGBA(x, y, c)
			}
		}
	}
	// A clock hand that always moves, in the corner.
	draw.Draw(m, image.Rect(560, 295, 620, 355), image.NewUniform(s.back), image.Point{}, draw.Src)
	x := 590 + int(20*math.Cos(float64(frame)/6))
	y := 325 + int(20*math.Sin(float64(frame)/6))
	draw.Draw(m, image.Rect(x-5, y-5, x+5, y+5), image.NewUniform(s.front), image.Point{}, draw.Src)
}

func slidesCSV(ss []slide) string {
	var b strings.Builder
	b.WriteString("start,shape\n")
	for _, s := range ss {
		fmt.Fprintf(&b, "%.2f,%s\n", float64(s.frame)/slidesFPS, s.shape)
	}
	return b.String()
}

func slidesSetup(ctx context.Context, dir string) error {
	return filmed(ctx, filepath.Join(dir, "slides.mp4"), slidesFPS, slidesFrames, slidesFrame)
}

func slidesCheck(_ context.Context, dir string) error {
	rows, err := readCSV(dir, "slides.csv", "start,shape")
	if err != nil {
		return err
	}
	if len(rows) != len(slides) {
		return fmt.Errorf("%d slides, want %d", len(rows), len(slides))
	}
	for i, r := range rows {
		want := float64(slides[i].frame) / slidesFPS
		start, err := strconv.ParseFloat(strings.TrimSpace(r[0]), 64)
		if err != nil || !(math.Abs(start-want) <= slidesClose) || strings.ToLower(strings.TrimSpace(r[1])) != slides[i].shape {
			return fmt.Errorf("slide %d is %q, want %.2f,%s", i+1, r, want, slides[i].shape)
		}
	}
	return nil
}
