// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"bufio"
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// resvgArgs points resvg at the fonts kx embeds, so text compares fairly.
func resvgArgs(width int, in, out string) []string {
	dir, _ := filepath.Abs("fonts")
	args := []string{"--skip-system-fonts"}
	for _, f := range []string{"serif-regular", "serif-bold", "sans-regular", "sans-bold", "mono-regular", "mono-bold"} {
		args = append(args, "--use-font-file", filepath.Join(dir, f+".ttf"))
	}
	return append(args, "--font-family", "KX Serif", "--serif-family", "KX Serif", "--sans-serif-family", "KX Sans",
		"--monospace-family", "KX Mono", "--font-size", "16", "-w", fmt.Sprint(width), in, out)
}

// diffShare is the share of pixels (on white) that differ by more than
// 40 in some channel from every reference pixel within one pixel: sub-pixel
// offsets (renderers round sizes differently) do not count, missing or
// wrongly colored shapes do.
func diffShare(ref, got image.Image) float64 {
	ab, bb := ref.Bounds(), got.Bounds()
	if ab.Dx() != bb.Dx() || ab.Dy() != bb.Dy() {
		return 1
	}
	w, h := ab.Dx(), ab.Dy()
	flat := func(m image.Image) []int {
		b := m.Bounds()
		out := make([]int, 3*w*h)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				r, g, bl, a := m.At(b.Min.X+x, b.Min.Y+y).RGBA()
				on := func(c uint32) int { return int((c + (65535 - a)) >> 8) } // over white
				i := 3 * (y*w + x)
				out[i], out[i+1], out[i+2] = on(r), on(g), on(bl)
			}
		}
		return out
	}
	rp, gp := flat(ref), flat(got)
	near := func(i, j int) bool {
		for c := 0; c < 3; c++ {
			if d := rp[j+c] - gp[i+c]; d > 40 || d < -40 {
				return false
			}
		}
		return true
	}
	bad := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := 3 * (y*w + x)
			ok := false
			for dy := -1; dy <= 1 && !ok; dy++ {
				for dx := -1; dx <= 1 && !ok; dx++ {
					if xx, yy := x+dx, y+dy; xx >= 0 && yy >= 0 && xx < w && yy < h {
						ok = near(i, 3*(yy*w+xx))
					}
				}
			}
			if !ok {
				bad++
			}
		}
	}
	return float64(bad) / float64(w*h)
}

// TestCorpus compares kx with resvg on a list of SVG files, one path per
// line, named by $KX_SVG_CORPUS. Development only: needs resvg.
func TestCorpus(t *testing.T) {
	list := os.Getenv("KX_SVG_CORPUS")
	if list == "" {
		t.Skip("set KX_SVG_CORPUS to a file listing SVG paths")
	}
	if _, err := exec.LookPath("resvg"); err != nil {
		t.Skip("resvg not installed")
	}
	f, err := os.Open(list)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	width := 160
	tmp := t.TempDir()
	type res struct {
		d    float64
		path string
	}
	var all []res
	var b1, b5, bad, refFail, errs int
	var spent time.Duration
	sc := bufio.NewScanner(f)
	for i := 0; sc.Scan(); i++ {
		p := strings.TrimSpace(sc.Text())
		if p == "" {
			continue
		}
		refPath := filepath.Join(tmp, fmt.Sprintf("%d.png", i))
		if out, err := exec.Command("resvg", resvgArgs(width, p, refPath)...).CombinedOutput(); err != nil {
			refFail++
			_ = out
			continue
		}
		rf, err := os.Open(refPath)
		if err != nil {
			t.Fatal(err)
		}
		ref, err := png.Decode(rf)
		rf.Close()
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		m, _, err := Render(context.Background(), data, Options{Width: ref.Bounds().Dx(), Height: ref.Bounds().Dy()})
		spent += time.Since(start)
		if err != nil {
			errs++
			all = append(all, res{1, p + " (" + err.Error() + ")"})
			continue
		}
		d := diffShare(ref, m)
		switch {
		case d < 0.01:
			b1++
		case d < 0.05:
			b5++
		default:
			bad++
		}
		all = append(all, res{d, p})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].d > all[j].d })
	t.Logf("n=%d  <1%%: %d  1-5%%: %d  >5%%: %d  errors: %d  (resvg failed on %d)  render time %s",
		len(all), b1, b5, bad, errs, refFail, spent.Round(time.Millisecond))
	for _, r := range all[:min(len(all), 25)] {
		t.Logf("  %.3f %s", r.d, r.path)
	}
}
