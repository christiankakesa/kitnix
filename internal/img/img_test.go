// SPDX-License-Identifier: Apache-2.0

package img_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/img"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// Encoded sizes can differ by platform (floating point in resampling), so
// they are masked in transform transcripts; dimensions are checked exactly.
var sizeRe = regexp.MustCompile(`\d+(\.\d+)? (B|KB|MB)\b`)

func TestInfoGolden(t *testing.T) {
	dir := testutil.Copy(t, "img")
	gray, err := os.ReadFile(filepath.Join(dir, "gray.png"))
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"shots/a.png": gray, "shots/deep/b.png": gray, "shots/bad.png": []byte("not an image")} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "info_subdir", Args: []string{"img", "info", "shots/"}},
		{Name: "info_subdir_json", Args: []string{"img", "info", "shots", "nope", "--json"}},
		{Name: "info_dir", Args: []string{"img", "info", "."}},
		{Name: "info_mixed_json", Args: []string{"img", "info", "gray.png", "nope.png", "notes.txt", "--json"}},
		{Name: "info_one", Args: []string{"img", "info", "photo.jpg"}},
		{Name: "info_json", Args: []string{"img", "info", "anim.gif", "--json"}},
		{Name: "info_paged", Args: []string{"img", "info", ".", "--limit", "2", "--offset", "2"}},
		{Name: "info_not_image", Args: []string{"img", "info", "notes.txt"}},
		{Name: "info_damaged", Args: []string{"img", "info", "damaged.png"}},
		{Name: "info_missing", Args: []string{"img", "info", "nope.png"}},
		{Name: "info_mixed", Args: []string{"img", "info", "gray.png", "nope.png", "notes.txt"}},
		{Name: "bad_action", Args: []string{"img", "blur", "gray.png"}},
	}, nil)
}

// A picture is not replaced by its own smaller copy, also when -o is a link to it.
func TestOutIsTheInput(t *testing.T) {
	dir, err := filepath.EvalSymlinks(testutil.Copy(t, "img"))
	if err != nil {
		t.Fatal(err)
	}
	pic := filepath.Join(dir, "plain.png")
	before, err := os.ReadFile(pic)
	if err != nil {
		t.Fatal(err)
	}
	away := filepath.Join(t.TempDir(), "deep")
	if err := os.Mkdir(away, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Symlink("plain.png", filepath.Join(dir, "link.png")), os.Symlink(away, filepath.Join(dir, "away"))); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	var refused []string
	check := func(_ context.Context, g *gate.Gate) error {
		g.Seen = func(_ gate.Kind, target string, ok bool) {
			if !ok {
				refused = append(refused, target)
			}
		}
		return nil
	}
	for name, env := range map[string]core.Env{"free": {Dir: dir}, "held": {Dir: dir, Check: check}} {
		for _, args := range [][]string{{"plain.png", "link.png"}, {"link.png", "plain.png"}, {"link.png", pic}} {
			o := core.Exec(t.Context(), app.Registry(), []string{"img", "resize", args[0], "--max", "4", "-o", args[1]}, env)
			if o.Code != core.ExitUsage || !strings.Contains(o.Stderr, "is the input file") {
				t.Errorf("%s, %s to %s: exit %d, %s", name, args[0], args[1], o.Code, o.Stderr)
			}
		}
		if after, err := os.ReadFile(pic); err != nil || !bytes.Equal(before, after) {
			t.Fatalf("%s: the picture has changed, %v", name, err)
		}
	}
	// Up from a link is elsewhere, and only that place is looked at.
	if err := os.WriteFile(filepath.Join(filepath.Dir(away), "x.png"), before, 0o600); err != nil {
		t.Fatal(err)
	}
	up := filepath.Join(dir, "away") + "/../"
	o := core.Exec(t.Context(), app.Registry(), []string{"img", "resize", up + "x.png", "--max", "4", "-o", up + "y.png"}, core.Env{Dir: dir, Check: check})
	if o.Code != core.ExitOK && runtime.GOOS != "windows" || len(refused) > 0 {
		t.Errorf("exit %d, %s refused %q", o.Code, o.Stderr, refused)
	}
}

func TestTransformGolden(t *testing.T) {
	dir := testutil.Copy(t, "img")
	cases := []testutil.Case{
		{Name: "resize_max_rotated", Args: []string{"img", "resize", "photo.jpg", "--max", "30", "-o", "out/p.png"}},
		{Name: "resize_width", Args: []string{"img", "resize", "plain.png", "--width", "32", "-o", "out/w.jpg", "-q", "70"}},
		{Name: "resize_box", Args: []string{"img", "resize", "plain.png", "--width", "10", "--height", "10", "-o", "out/box.png"}},
		{Name: "resize_max_no_enlarge", Args: []string{"img", "resize", "gray.png", "--max", "500", "-o", "out/same.png"}},
		{Name: "resize_scale_gif", Args: []string{"img", "resize", "anim.gif", "--scale", "2", "-o", "out/big.gif"}},
		{Name: "resize_lossless_webp", Args: []string{"img", "resize", "lossy.webp", "--scale", "0.5", "-o", "out/s.webp", "--lossless"}},
		{Name: "convert_lossy_webp", Args: []string{"img", "convert", "photo.jpg", "-o", "out/l.webp", "-q", "70"}},
		{Name: "crop", Args: []string{"img", "crop", "photo.jpg", "--rect", "5,10,20,30", "-o", "out/c.png"}},
		{Name: "convert_alpha_jpeg", Args: []string{"img", "convert", "alpha.png", "-o", "out/a.jpg"}},
		{Name: "convert_gif_first_frame", Args: []string{"img", "convert", "anim.gif", "-o", "out/f.png"}},
		{Name: "convert_gif_webp", Args: []string{"img", "convert", "anim.gif", "-o", "out/a.webp"}},
		{Name: "convert_to_gif", Args: []string{"img", "convert", "plain.png", "-o", "out/p.gif"}},
		{Name: "crop_outside", Args: []string{"img", "crop", "photo.jpg", "--rect", "0,0,60,40", "-o", "out/x.png"}},
		{Name: "crop_no_rect", Args: []string{"img", "crop", "photo.jpg", "-o", "out/x.png"}},
		{Name: "resize_no_size", Args: []string{"img", "resize", "plain.png", "-o", "out/x.png"}},
		{Name: "resize_two_modes", Args: []string{"img", "resize", "plain.png", "--max", "9", "--scale", "2", "-o", "out/x.png"}},
		{Name: "no_out", Args: []string{"img", "convert", "plain.png"}},
		{Name: "bad_ext", Args: []string{"img", "convert", "plain.png", "-o", "out/x.bmp"}},
		{Name: "same_file", Args: []string{"img", "convert", "plain.png", "-o", "plain.png"}},
		{Name: "animated_webp_in", Args: []string{"img", "convert", "anim.webp", "-o", "out/first.png"}},
		{Name: "damaged_in", Args: []string{"img", "convert", "damaged.png", "-o", "out/x.png"}},
		{Name: "huge_canvas", Args: []string{"img", "convert", "huge.gif", "-o", "out/x.png"}},
		{Name: "size_over_limit", Args: []string{"img", "resize", "plain.png", "--width", "100000", "-o", "out/x.png"}},
		{Name: "bad_quality", Args: []string{"img", "convert", "plain.png", "-o", "out/x.jpg", "-q", "0"}},
	}
	if err := os.Mkdir(filepath.Join(dir, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	testutil.RunGolden(t, app.Registry(), dir, cases, func(s string) string {
		return sizeRe.ReplaceAllString(s, "SIZE")
	})
	want := map[string][3]int{ // width, height, frames
		"p.png": {20, 30, 0}, "w.jpg": {32, 24, 0}, "box.png": {10, 8, 0}, "same.png": {32, 32, 0},
		"big.gif": {80, 60, 3}, "s.webp": {32, 24, 0}, "c.png": {20, 30, 0}, "a.jpg": {50, 50, 0},
		"f.png": {40, 30, 0}, "l.webp": {40, 60, 0}, "a.webp": {40, 30, 3}, "p.gif": {64, 48, 0},
		"first.png": {20, 20, 0},
	}
	for name, w := range want {
		b, err := os.ReadFile(filepath.Join(dir, "out", name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		inf, err := img.Probe(b, name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if inf.Width != w[0] || inf.Height != w[1] || inf.Frames != w[2] {
			t.Errorf("%s: %dx%d %d frames, want %dx%d %d frames", name, inf.Width, inf.Height, inf.Frames, w[0], w[1], w[2])
		}
	}
	for _, name := range []string{"x.png", "x.jpg", "x.bmp"} {
		if _, err := os.Stat(filepath.Join(dir, "out", name)); err == nil {
			t.Errorf("%s written by a failing command", name)
		}
	}
}

// Animated WebP input, on files written by libwebp (testdata/libwebp).
func TestWebPAnimGolden(t *testing.T) {
	dir := testutil.Copy(t, "libwebp")
	data, err := os.ReadFile(filepath.Join(dir, "blend_lossy.webp"))
	if err != nil {
		t.Fatal(err)
	}
	lossless, err := os.ReadFile(filepath.Join(dir, "blend_lossless.webp"))
	if err != nil {
		t.Fatal(err)
	}
	// Frame 3's VP8 start code broken: frames 1 and 2 decode, then an error.
	k, n := 0, 0
	for i := 0; i+3 <= len(data); i++ {
		if data[i] == 0x9d && data[i+1] == 0x01 && data[i+2] == 0x2a {
			if n++; n == 3 {
				k = i
				break
			}
		}
	}
	if k == 0 {
		t.Fatal("no third VP8 frame in blend_lossy.webp")
	}
	bad := append([]byte{}, data...)
	bad[k] = 0
	if err := os.WriteFile(filepath.Join(dir, "bad_frame.webp"), bad, 0o644); err != nil {
		t.Fatal(err)
	}
	// The first frame moved off the 64x48 canvas (X offset 100).
	off := append([]byte{}, data...)
	i := bytes.Index(off, []byte("ANMF"))
	off[i+8] = 50 // stored halved
	if err := os.WriteFile(filepath.Join(dir, "off_canvas.webp"), off, 0o644); err != nil {
		t.Fatal(err)
	}
	// Frame 1's VP8L bitstream claims 16384x16384 inside a 64x48 frame.
	if err := os.WriteFile(filepath.Join(dir, "frame_lies.webp"), vp8lClaimsHuge(t, lossless), 0o644); err != nil {
		t.Fatal(err)
	}
	// A still: VP8X says 64x48, its VP8L bitstream claims 16384x16384.
	if err := os.WriteFile(filepath.Join(dir, "still_lies.webp"), stillClaimsHuge(t), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "webpanim_frame_lies", Args: []string{"img", "convert", "frame_lies.webp", "-o", "out/z.gif"}},
		{Name: "webp_still_lies", Args: []string{"img", "convert", "still_lies.webp", "-o", "out/z.png"}},
		{Name: "webpanim_info", Args: []string{"img", "info", "lossy_alpha.webp", "blend_lossless.webp"}},
		{Name: "webpanim_to_gif", Args: []string{"img", "convert", "lossy_alpha.webp", "-o", "out/a.gif"}},
		{Name: "webpanim_resize", Args: []string{"img", "resize", "blend_lossy.webp", "--max", "32", "-o", "out/r.webp"}},
		{Name: "webpanim_crop", Args: []string{"img", "crop", "blend_lossless.webp", "--rect", "0,10,40,20", "-o", "out/c.webp"}},
		{Name: "webpanim_bad_frame", Args: []string{"img", "convert", "bad_frame.webp", "-o", "out/x.gif"}},
		{Name: "webpanim_off_canvas", Args: []string{"img", "convert", "off_canvas.webp", "-o", "out/y.gif"}},
	}, func(s string) string { return sizeRe.ReplaceAllString(s, "SIZE") })
	want := map[string][3]int{"a.gif": {64, 48, 6}, "r.webp": {32, 24, 6}, "c.webp": {40, 20, 6}}
	for name, w := range want {
		b, err := os.ReadFile(filepath.Join(dir, "out", name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		inf, err := img.Probe(b, name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if inf.Width != w[0] || inf.Height != w[1] || inf.Frames != w[2] {
			t.Errorf("%s: %dx%d %d frames, want %dx%d %d frames", name, inf.Width, inf.Height, inf.Frames, w[0], w[1], w[2])
		}
	}
	for _, name := range []string{"x.gif", "y.gif", "z.gif", "z.png"} {
		if _, err := os.Stat(filepath.Join(dir, "out", name)); err == nil {
			t.Errorf("%s written by a failing command", name)
		}
	}
}

// vp8lClaimsHuge copies data with its first VP8L header set to 16384x16384.
func vp8lClaimsHuge(t *testing.T, data []byte) []byte {
	t.Helper()
	out := append([]byte{}, data...)
	i := bytes.Index(out, []byte("VP8L"))
	if i < 0 || out[i+8] != 0x2f {
		t.Fatal("no VP8L bitstream")
	}
	h := out[i+9 : i+13]
	v := binary.LittleEndian.Uint32(h)
	v = v&^(1<<28-1) | 16383 | 16383<<14
	binary.LittleEndian.PutUint32(h, v)
	return out
}

// stillClaimsHuge is a still WebP whose VP8X header says 64x48 while its
// VP8L bitstream claims 16384x16384.
func stillClaimsHuge(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(testutil.RepoRoot(), "testdata", "img", "lossless.webp"))
	if err != nil {
		t.Fatal(err)
	}
	b = vp8lClaimsHuge(t, b)
	bits := b[bytes.Index(b, []byte("VP8L")):] //nolint:gocritic // vp8lClaimsHuge found it
	x := []byte("VP8X\x0a\x00\x00\x00\x00\x00\x00\x00")
	x = append(x, 63, 0, 0, 47, 0, 0)
	body := append(append([]byte("WEBP"), x...), bits...)
	out := binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body)))
	return append(out, body...)
}
