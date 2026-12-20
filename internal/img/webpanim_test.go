// SPDX-License-Identifier: Apache-2.0

package img

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/christiankakesa/kitnix/internal/testutil"
)

// The animations in testdata/libwebp were written by libwebp 1.3.2's
// tools (img2webp, and webpmux for alpha_blend), and ref_<name>.png holds
// libwebp's own decoded frames (anim_dump, dwebp) stacked top to bottom.
// Together they cover sub-rectangle frames, lossy frames with an ALPH
// chunk, lossless frames, blending, no blending and dispose to background;
// alpha_blend blends partially transparent frames, which libwebp's
// encoder never does by itself. still_lossy is a still lossy picture with
// alpha. kx must match libwebp exactly. `make webp-fixtures`
// (ci/webpfixtures) regenerates them all.
func TestAgainstLibwebp(t *testing.T) {
	dir := filepath.Join(testutil.RepoRoot(), "testdata", "libwebp")
	for _, c := range []struct {
		name string
		tol  int // per channel
	}{
		{"blend_lossless", 0},
		{"blend_lossy", 0},
		{"lossy_alpha", 0},
		{"still_lossy", 0},
		{"alpha_blend", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(dir, c.name+".webp"))
			if err != nil {
				t.Fatal(err)
			}
			rf, err := os.ReadFile(filepath.Join(dir, "ref_"+c.name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			ref, err := png.Decode(bytes.NewReader(rf))
			if err != nil {
				t.Fatal(err)
			}
			info, err := Probe(data, c.name+".webp")
			if err != nil {
				t.Fatal(err)
			}
			p, err := load(data, info)
			if err != nil {
				t.Fatal(err)
			}
			w, h := p.size()
			if n := p.count(); n*h != ref.Bounds().Dy() || w != ref.Bounds().Dx() {
				t.Fatalf("%d frames of %dx%d, reference is %v", n, w, h, ref.Bounds())
			}
			worst := 0
			err = p.each(func(i int, m image.Image) error {
				for y := 0; y < h; y++ {
					for x := 0; x < w; x++ {
						a := nrgba(m.At(x, y))
						b := nrgba(ref.At(x, i*h+y))
						// Fully transparent pixels have no color.
						if a[3] == 0 && b[3] == 0 {
							continue
						}
						for k := range 4 {
							if d := abs(int(a[k]) - int(b[k])); d > worst {
								worst = d
								if d > c.tol {
									t.Errorf("frame %d (%d,%d): kx %v, libwebp %v", i+1, x, y, a, b)
									return errStop
								}
							}
						}
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("largest channel difference from libwebp: %d", worst)
		})
	}
}

func nrgba(c color.Color) [4]uint8 {
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	return [4]uint8{n.R, n.G, n.B, n.A}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// Animated WebP parsing and composing must fail cleanly on any input.
func FuzzWebPAnim(f *testing.F) {
	for _, n := range []string{"lossy_alpha", "blend_lossy", "blend_lossless"} {
		if b, err := os.ReadFile(filepath.Join(testutil.RepoRoot(), "testdata", "libwebp", n+".webp")); err == nil {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		a, err := parseWebPAnim(data)
		if err != nil {
			return
		}
		if int64(a.w)*int64(a.h) > 1<<20 || a.area > 1<<22 {
			return // load refuses what MaxPixels and maxGIFBytes bound; keep fuzzing fast
		}
		_ = a.compose(func(*image.NRGBA) bool { return true })
	})
}
