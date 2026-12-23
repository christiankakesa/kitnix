// SPDX-License-Identifier: Apache-2.0

package audio

import "encoding/binary"

// mp3Gapless reads the Xing/Info and LAME headers of the first MP3 frame:
// the total frame count, the encoder delay and padding. ok is false when
// there is no such header (the duration is then estimated).
type mp3Gapless struct {
	frames   int // MPEG frames in the stream, the Info frame excluded
	delay    int // encoder delay in samples
	padding  int // padding at the end in samples
	infoSize int // bytes of the Info frame, which holds no audio
	lame     bool
}

// side info lengths (bytes) by [mpeg1][mono]
func sideInfoLen(mpeg1, mono bool) int {
	switch {
	case mpeg1 && mono:
		return 17
	case mpeg1:
		return 32
	case mono:
		return 9
	}
	return 17
}

var mp3Rates = [4][3]int{{11025, 12000, 8000}, {0, 0, 0}, {22050, 24000, 16000}, {44100, 48000, 32000}}
var mp3Kbps = [2][16]int{
	{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},     // MPEG-2/2.5 Layer III
	{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}, // MPEG-1 Layer III
}

// mp3Header parses a Layer III frame header at b.
type mp3Hdr struct {
	mpeg1, mono bool
	rate, kbps  int
	size        int // frame bytes
	samples     int // per channel
}

func parseMP3Header(b []byte) (mp3Hdr, bool) {
	if len(b) < 4 || b[0] != 0xFF || b[1]&0xE0 != 0xE0 {
		return mp3Hdr{}, false
	}
	ver := int(b[1]>>3) & 3 // 0: 2.5, 2: 2, 3: 1
	layer := int(b[1]>>1) & 3
	br, sr := int(b[2]>>4), int(b[2]>>2)&3
	if ver == 1 || layer != 1 || br == 0 || br == 15 || sr == 3 {
		return mp3Hdr{}, false
	}
	h := mp3Hdr{mpeg1: ver == 3, mono: b[3]>>6 == 3, rate: mp3Rates[ver][sr]}
	pad := int(b[2]>>1) & 1
	if h.mpeg1 {
		h.kbps, h.samples = mp3Kbps[1][br], 1152
		h.size = 144000*h.kbps/h.rate + pad
	} else {
		h.kbps, h.samples = mp3Kbps[0][br], 576
		h.size = 72000*h.kbps/h.rate + pad
	}
	return h, true
}

// mp3Samples is the length per channel of the frames in data, the first of
// which has the header h. Only a walk over all of them tells: each frame of a
// file with a variable bit rate has its own size.
func mp3Samples(data []byte, h mp3Hdr) int64 {
	n := int64(0)
	for pos := 0; pos+4 <= len(data); {
		f, ok := parseMP3Header(data[pos:])
		if !ok || f.size < 4 || f.mpeg1 != h.mpeg1 || f.rate != h.rate {
			pos++ // a tag, or damage
			continue
		}
		if pos += f.size; pos <= len(data) {
			n += int64(f.samples)
		}
	}
	return n
}

// readGapless looks for a Xing/Info header in the frame at b.
func readGapless(b []byte) (mp3Gapless, bool) {
	h, ok := parseMP3Header(b)
	if !ok || h.size > len(b) {
		return mp3Gapless{}, false
	}
	off := 4 + sideInfoLen(h.mpeg1, h.mono)
	if b[1]&1 == 0 {
		off += 2 // CRC
	}
	x := b[off:h.size]
	if len(x) < 8 || (string(x[:4]) != "Xing" && string(x[:4]) != "Info") {
		return mp3Gapless{}, false
	}
	g := mp3Gapless{infoSize: h.size}
	flags := binary.BigEndian.Uint32(x[4:8])
	p := 8
	if flags&1 != 0 && len(x) >= p+4 {
		g.frames = int(binary.BigEndian.Uint32(x[p:]))
		p += 4
	}
	if flags&2 != 0 {
		p += 4
	}
	if flags&4 != 0 {
		p += 100
	}
	if flags&8 != 0 {
		p += 4
	}
	// LAME extension: 9-byte encoder string, then fixed fields; the
	// delay and padding are 12 bits each at offset 21.
	if len(x) >= p+24 {
		l := x[p:]
		d := int(l[21])<<4 | int(l[22])>>4
		pd := int(l[22]&0x0F)<<8 | int(l[23])
		if d <= 4096 && pd <= 4096 && (string(l[:4]) == "LAME" || string(l[:4]) == "Lavc" || string(l[:4]) == "Lavf" || string(l[:4]) == "GOGO") {
			g.delay, g.padding, g.lame = d, pd, true
		}
	}
	return g, g.frames > 0
}
