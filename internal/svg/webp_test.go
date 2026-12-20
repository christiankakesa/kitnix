// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"context"
	"encoding/base64"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/christiankakesa/kitnix/internal/testutil"
)

// A WebP in a data: URI is decoded with libwebp's colors (img.DecodeWebP):
// x/image/webp, still registered for DecodeConfig, is up to 21 levels off.
func TestEmbeddedWebPColors(t *testing.T) {
	dir := filepath.Join(testutil.RepoRoot(), "testdata", "libwebp")
	data, err := os.ReadFile(filepath.Join(dir, "still_lossy.webp"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(dir, "ref_still_lossy.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ref, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	w, h := ref.Bounds().Dx(), ref.Bounds().Dy()
	doc := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d"><image width="%d" height="%d" href="data:image/webp;base64,%s"/></svg>`,
		w, h, w, h, base64.StdEncoding.EncodeToString(data))
	m, _, err := Render(context.Background(), []byte(doc), Options{Width: w, Height: h})
	if err != nil {
		t.Fatal(err)
	}
	worst, n := 0, 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r0, g0, b0, a0 := ref.At(x, y).RGBA()
			if a0 != 0xffff {
				continue // compare opaque pixels: no premultiplication rounding
			}
			r1, g1, b1, _ := m.At(x, y).RGBA()
			for _, d := range []int{int(r0>>8) - int(r1>>8), int(g0>>8) - int(g1>>8), int(b0>>8) - int(b1>>8)} {
				worst = max(worst, d, -d)
			}
			n++
		}
	}
	if n == 0 {
		t.Fatal("no opaque pixels in the reference")
	}
	if worst > 2 {
		t.Fatalf("embedded WebP is up to %d levels off libwebp", worst)
	}
}
