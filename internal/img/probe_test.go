// SPDX-License-Identifier: Apache-2.0

package img

import "testing"

// The canvas size in a VP8X chunk is stored less one, in 24 bits: sizes whose
// low byte is 255 once lost a carry (1024x512 was read as 768x256).
func TestWebPCanvasSize(t *testing.T) {
	for _, c := range []struct{ w, h int }{{1, 1}, {255, 257}, {256, 512}, {512, 256}, {1024, 512}, {1920, 1080}, {65536, 131072}, {1 << 24, 1 << 24}} {
		b := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00"), 0x02, 0, 0, 0)
		for _, v := range []int{c.w - 1, c.h - 1} {
			b = append(b, byte(v), byte(v>>8), byte(v>>16))
		}
		if got := webpChunks(b); got.width != c.w || got.height != c.h {
			t.Errorf("%dx%d is read as %dx%d", c.w, c.h, got.width, got.height)
		}
	}
}
