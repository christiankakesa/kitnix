// SPDX-License-Identifier: Apache-2.0

package audio

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// wavReader streams PCM from a RIFF/WAVE file: integer PCM of 8 (unsigned),
// 16, 24 or 32 bits, and IEEE float of 32 or 64 bits, plain or in a
// WAVE_FORMAT_EXTENSIBLE header.
type wavReader struct {
	r        *bufio.Reader
	rate     int
	channels int
	bits     int
	float    bool
	left     int64 // bytes of sample data still to read; -1: to the end
	frames   int64 // total frames, -1 if the data size is unknown
	buf      []byte
}

const (
	wavPCM        = 1
	wavFloat      = 3
	wavExtensible = 0xFFFE
)

func newWAV(r io.Reader, size int64) (*wavReader, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	var hdr [12]byte
	if _, err := io.ReadFull(br, hdr[:]); err != nil || string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		return nil, errors.New("not a RIFF/WAVE file")
	}
	w := &wavReader{r: br}
	gotFmt := false
	pos := int64(12)
	for {
		var ch [8]byte
		if _, err := io.ReadFull(br, ch[:]); err != nil {
			return nil, errors.New("no data chunk")
		}
		pos += 8
		id, n := string(ch[0:4]), int64(binary.LittleEndian.Uint32(ch[4:8]))
		switch id {
		case "fmt ":
			if n < 16 || n > 1<<16 {
				return nil, fmt.Errorf("bad fmt chunk size %d", n)
			}
			b := make([]byte, n+n%2)
			if _, err := io.ReadFull(br, b); err != nil {
				return nil, errors.New("truncated fmt chunk")
			}
			pos += int64(len(b))
			tag := binary.LittleEndian.Uint16(b[0:2])
			w.channels = int(binary.LittleEndian.Uint16(b[2:4]))
			w.rate = int(binary.LittleEndian.Uint32(b[4:8]))
			w.bits = int(binary.LittleEndian.Uint16(b[14:16]))
			if tag == wavExtensible {
				if n < 40 {
					return nil, errors.New("short WAVE_FORMAT_EXTENSIBLE header")
				}
				if vb := int(binary.LittleEndian.Uint16(b[18:20])); vb > 0 && vb < w.bits {
					// Valid bits fewer than the container: samples are
					// left-aligned, so reading the container is right.
					_ = vb
				}
				tag = binary.LittleEndian.Uint16(b[24:26]) // first two bytes of the sub-format GUID
			}
			switch {
			case tag == wavPCM && (w.bits == 8 || w.bits == 16 || w.bits == 24 || w.bits == 32):
			case tag == wavFloat && (w.bits == 32 || w.bits == 64):
				w.float = true
			default:
				return nil, fmt.Errorf("unsupported WAV encoding (format tag %d, %d bits)", tag, w.bits)
			}
			if w.channels < 1 || w.channels > 64 || w.rate < 1 || w.rate > 1_000_000 {
				return nil, fmt.Errorf("bad WAV header: %d channels, %d Hz", w.channels, w.rate)
			}
			gotFmt = true
		case "data":
			if !gotFmt {
				return nil, errors.New("data chunk before fmt chunk")
			}
			frame := int64(w.channels * w.bits / 8)
			w.left = n
			// 0 and 0xFFFFFFFF are written by streaming recorders that never
			// came back to fill in the size: read to the end of the file.
			if n == 0 || n == 0xFFFFFFFF || (size > 0 && pos+n > size) {
				w.left = -1
				if size > 0 {
					w.left = size - pos
				}
			}
			w.frames = -1
			if w.left >= 0 {
				w.frames = w.left / frame
			}
			return w, nil
		default:
			if _, err := br.Discard(int(n + n%2)); err != nil {
				return nil, errors.New("no data chunk")
			}
			pos += n + n%2
		}
	}
}

// Read fills p with interleaved samples and returns the frames read.
func (w *wavReader) Read(p []float32) (int, error) {
	bps := w.bits / 8
	frames := len(p) / w.channels
	want := int64(frames * w.channels * bps)
	if w.left >= 0 && want > w.left {
		want = w.left - w.left%int64(w.channels*bps)
	}
	if want <= 0 {
		return 0, io.EOF
	}
	if cap(w.buf) < int(want) {
		w.buf = make([]byte, want)
	}
	b := w.buf[:want]
	n, err := io.ReadFull(w.r, b)
	n -= n % (w.channels * bps)
	if w.left >= 0 {
		w.left -= int64(n)
	}
	for i := 0; i < n/bps; i++ {
		s := b[i*bps:]
		switch {
		case w.float && bps == 4:
			p[i] = math.Float32frombits(binary.LittleEndian.Uint32(s))
		case w.float:
			p[i] = float32(math.Float64frombits(binary.LittleEndian.Uint64(s)))
		case bps == 1:
			p[i] = (float32(s[0]) - 128) / 128
		case bps == 2:
			p[i] = float32(int16(binary.LittleEndian.Uint16(s))) / (1 << 15)
		case bps == 3:
			v := int32(uint32(s[0])<<8|uint32(s[1])<<16|uint32(s[2])<<24) >> 8
			p[i] = float32(v) / (1 << 23)
		default:
			p[i] = float32(int32(binary.LittleEndian.Uint32(s))) / (1 << 31)
		}
	}
	got := n / (bps * w.channels)
	if got == 0 && err != nil {
		return 0, io.EOF
	}
	return got, nil
}
