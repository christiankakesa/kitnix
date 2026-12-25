// SPDX-License-Identifier: Apache-2.0

package img

import (
	"image"
	"image/color"
	"image/draw"
	"math/rand"
	"testing"
)

// Every kind of image reads as the colours that its At method gives.
func TestRowReadsEveryKind(t *testing.T) {
	r := image.Rect(3, 2, 20, 15) // not at 0,0
	rng := rand.New(rand.NewSource(1))
	clear, solid := image.NewNRGBA(r), image.NewNRGBA(r)
	for i := range clear.Pix {
		clear.Pix[i], solid.Pix[i] = uint8(rng.Intn(256)), uint8(rng.Intn(256))
		if i%4 == 3 {
			solid.Pix[i] = 255
		}
	}
	ycc := image.NewYCbCr(r, image.YCbCrSubsampleRatio420)
	rng.Read(ycc.Y)
	rng.Read(ycc.Cb)
	rng.Read(ycc.Cr)
	pal := image.NewPaletted(r, color.Palette{color.NRGBA{R: 9, G: 8, B: 7, A: 100}, color.NRGBA{R: 200, A: 255}, color.Transparent})
	for i := range pal.Pix {
		pal.Pix[i] = uint8(rng.Intn(3))
	}
	kinds := map[string]image.Image{"NRGBA": clear, "opaque NRGBA": solid, "YCbCr": ycc, "Paletted": pal}
	for name, dst := range map[string]draw.Image{"RGBA": image.NewRGBA(r), "Gray": image.NewGray(r), "Gray16": image.NewGray16(r), "NRGBA64": image.NewNRGBA64(r), "CMYK": image.NewCMYK(r)} {
		src := clear
		if name == "Gray16" || name == "CMYK" {
			src = solid
		}
		draw.Draw(dst, r, src, r.Min, draw.Src)
		kinds[name] = dst
	}
	for name, m := range kinds {
		p := &pixels{m: m, min: r.Min, w: r.Dx(), h: r.Dy(), opaque: opaque(m)}
		row := make([]uint8, 4*(p.w-2))
		for y := range p.h {
			p.row(2, y, row)
			for x := 2; x < p.w; x++ {
				want := color.NRGBAModel.Convert(m.At(r.Min.X+x, r.Min.Y+y)).(color.NRGBA)
				if got := [4]uint8(row[4*(x-2):]); got != [4]uint8{want.R, want.G, want.B, want.A} {
					t.Fatalf("%s at %d,%d: %v, want %v", name, x, y, got, want)
				}
			}
		}
	}
}

func TestPercentIsNotRoundedToAllOrNothing(t *testing.T) {
	for v, want := range map[float64]string{0: "0%", 1e-9: "under 0.1%", 0.0005: "0.1%", 0.5: "50.0%", 0.9994: "99.9%", 0.99999: "over 99.9%", 1: "100%"} {
		if got := percent(v); got != want {
			t.Errorf("percent(%g) = %s, want %s", v, got, want)
		}
	}
}
