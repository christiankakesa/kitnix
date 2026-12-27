// SPDX-License-Identifier: Apache-2.0

package img

import (
	"errors"
	"image"
	"image/color"
	"image/gif"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
)

func TestTooBig(t *testing.T) {
	for _, c := range []struct {
		w, h int
		want bool
	}{
		{10000, 10000, false}, {10001, 10000, true}, {1, MaxPixels, false}, {1, MaxPixels + 1, true}, {0, 5, false},
		{1 << 32, 1 << 32, true}, {math.MaxInt, math.MaxInt, true}, {1 << 33, 1 << 31, true},
	} {
		if got := TooBig(c.w, c.h); got != c.want {
			t.Errorf("TooBig(%d, %d) = %v", c.w, c.h, got)
		}
	}
}

// twoFrames is an animation of two frames.
func twoFrames() *picture {
	g := &gif.GIF{Config: image.Config{Width: 4, Height: 4}, Delay: []int{1, 1}, Disposal: []byte{0, 0}}
	for range 2 {
		g.Image = append(g.Image, image.NewPaletted(image.Rect(0, 0, 4, 4), color.Palette{color.Black, color.White}))
	}
	return &picture{anim: g, w: 4, h: 4, canvasW: 4, canvasH: 4}
}

// A panic while frames are composed or resampled is an error: it happens on
// other goroutines, where it would end the process or leave each waiting.
func TestEachPanics(t *testing.T) {
	resampling := twoFrames()
	resampling.setOp(func(image.Image) image.Image { panic("boom") }, 4, 4)
	composing := twoFrames()
	// Not a nil image: on Windows, a memory fault that is recovered crashes Go
	// 1.27.5 on some processors (golang.org/issue/81238).
	composing.anim.Image[1].Pix = nil
	for name, p := range map[string]*picture{"resampling": resampling, "composing": composing} {
		done := make(chan error, 1)
		go func() { done <- p.each(func(int, image.Image) error { return nil }) }()
		select {
		case err := <-done:
			var e *core.Error
			if !errors.As(err, &e) || e.Code != core.ExitInternal || !strings.Contains(e.Msg, name) {
				t.Errorf("%s: error %v", name, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: each does not return", name)
		}
	}
	if _, err := resampling.first(); err == nil {
		t.Error("first: no error")
	}
}

// Small frames on a large canvas are as much work as large ones.
func TestComposeLimit(t *testing.T) {
	p := twoFrames()
	p.canvasW, p.canvasH = MaxPixels/1000, 1000
	for p.count() <= maxComposed/MaxPixels {
		p.anim.Image = append(p.anim.Image, p.anim.Image[0])
	}
	var e *core.Error
	if err := p.each(func(int, image.Image) error { return nil }); !errors.As(err, &e) || e.Code != core.ExitLimit {
		t.Errorf("error %v", err)
	}
	if m, err := p.first(); err != nil || m == nil {
		t.Errorf("the first frame: %v, error %v", m, err)
	}
}
