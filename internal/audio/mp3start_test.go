// SPDX-License-Identifier: Apache-2.0

package audio

import "testing"

// The first frame comes after the whole ID3v2 tag, also when bytes that look
// like a frame header are inside it.
func TestMP3Start(t *testing.T) {
	sync := []byte{0xff, 0xfb, 0x90, 0x00}
	for _, size := range []int{0, 6, 10, 127, 128, 138, 300, 20000} {
		data := append([]byte("ID3\x04\x00\x00"), byte(size>>21&0x7f), byte(size>>14&0x7f), byte(size>>7&0x7f), byte(size&0x7f))
		for len(data) < 10+size {
			data = append(data, sync[(len(data)-10)%4])
		}
		data = append(data, sync...)
		if got := mp3Start(data); got != 10+size {
			t.Errorf("a tag of %d bytes: the first frame is at %d, want %d", size, got, 10+size)
		}
	}
}
