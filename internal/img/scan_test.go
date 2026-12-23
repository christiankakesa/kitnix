// SPDX-License-Identifier: Apache-2.0

package img

import (
	"bytes"
	"context"
	"crypto/sha256"
	"image"
	"image/gif"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "img", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTruncationChecks(t *testing.T) {
	jpg := fixture(t, "photo.jpg")
	gf := fixture(t, "anim.gif")
	cases := []struct {
		name string
		data []byte
		ok   bool
	}{
		{"jpeg", jpg, true},
		{"jpeg with trailing data", append(append([]byte{}, jpg...), bytes.Repeat([]byte("TRAILER"), 100)...), true},
		{"jpeg cut", jpg[:len(jpg)-40], false},
		{"gif", gf, true},
		{"gif without trailer", gf[:len(gf)-1], true},
		{"gif cut mid-frame", gf[:len(gf)/2], false},
		{"gif header only", gf[:20], false},
	}
	for _, c := range cases {
		_, err := Probe(c.data, c.name)
		if (err == nil) != c.ok {
			t.Errorf("%s: err %v, want ok=%v", c.name, err, c.ok)
		}
	}
}

// KX_IMG_CORPUS=file-with-paths go test -run Corpus ./internal/img checks
// Probe against the full decoders on real files.
func TestCorpus(t *testing.T) {
	list := os.Getenv("KX_IMG_CORPUS")
	if list == "" {
		t.Skip("set KX_IMG_CORPUS to a file listing image paths")
	}
	b, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, p := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		inf, perr := Probe(data, p)
		if Sniff(data) == "GIF" {
			if perr != nil {
				if _, derr := gif.DecodeAll(bytes.NewReader(data)); derr == nil {
					t.Errorf("%s: probe says %v but it decodes", p, perr)
				}
				continue
			}
			pic, lerr := load(data, inf)
			if lerr != nil {
				t.Errorf("%s: probe ok, load %v", p, lerr)
				continue
			}
			frames, ms := 0, 0
			if pic.count() > 1 {
				frames = pic.count()
				for _, d := range pic.delaysMs {
					ms += d
				}
			}
			if inf.Frames != frames || inf.DurationMs != ms {
				t.Errorf("%s: probe %d frames %d ms, load %d frames %d ms", p, inf.Frames, inf.DurationMs, frames, ms)
			}
			// GIF → GIF without resampling must show the same pixels.
			out, _, _, err := encode(context.Background(), pic, "GIF", encodeOptions{})
			if err != nil {
				t.Errorf("%s: encode: %v", p, err)
				continue
			}
			back, err := load(out, &Info{Path: p, Format: "GIF", Width: inf.Width, Height: inf.Height})
			if err != nil {
				t.Errorf("%s: reload: %v", p, err)
				continue
			}
			a, b := frameHashes(pic), frameHashes(back)
			if !slices.Equal(a, b) {
				t.Errorf("%s: round trip differs (%d vs %d distinct frames)", p, len(a), len(b))
			}
		} else if perr != nil {
			if _, lerr := load(data, &Info{Path: p, Format: Sniff(data), Width: 1, Height: 1}); lerr == nil {
				t.Errorf("%s: probe says %v but it decodes", p, perr)
			}
		}
		n++
	}
	t.Logf("%d files checked", n)
}

// FuzzProbe: the hand-written parsers (EXIF, RIFF chunks, GIF blocks, JPEG
// markers) must never panic or hang, and what Probe accepts must load or
// fail cleanly.
func FuzzProbe(f *testing.F) {
	for _, name := range []string{"photo.jpg", "anim.gif", "ghost.gif", "anim.webp", "lossy.webp", "lossless.webp", "alpha.png"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "img", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		inf, err := Probe(data, "fuzz")
		if err != nil || int64(inf.Width)*int64(inf.Height)*int64(max(inf.Frames, 1)) > 1<<20 {
			return
		}
		if p, err := load(data, inf); err == nil {
			_, _ = p.first()
		}
	})
}

// frameHashes hashes each frame's pixels, collapsing identical neighbors
// (the encoder merges them). Fully transparent pixels hash alike.
func frameHashes(p *picture) [][32]byte {
	var out [][32]byte
	_ = p.each(func(_ int, m image.Image) error {
		n := toNRGBA(m)
		pix := append([]byte{}, n.Pix...)
		for i := 0; i < len(pix); i += 4 {
			if pix[i+3] == 0 {
				pix[i], pix[i+1], pix[i+2] = 0, 0, 0
			}
		}
		h := sha256.Sum256(pix)
		if len(out) == 0 || out[len(out)-1] != h {
			out = append(out, h)
		}
		return nil
	})
	return out
}
