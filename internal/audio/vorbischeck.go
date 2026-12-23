// SPDX-License-Identifier: Apache-2.0

package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math/bits"
)

// The Vorbis library makes room for as many comments and codebook values as
// the headers of a file claim, before it looks whether they are there. A few
// kilobytes can claim 64 GB, and running out of memory cannot be recovered
// from. checkVorbis reads the headers first and refuses such claims.

var errVorbisHeader = errors.New("bad Vorbis header")

const (
	maxVorbisHeaders = 64 << 20 // bytes; comments can hold a cover picture
	maxVorbisValues  = 1 << 24  // codebook entries, and values in all codebooks
)

// checkVorbis checks the three header packets at the start of an Ogg file.
func checkVorbis(r io.Reader) error {
	packets, err := vorbisHeaders(io.LimitReader(r, maxVorbisHeaders))
	if err != nil {
		return err
	}
	for _, p := range packets {
		if len(p) < 7 || string(p[1:7]) != "vorbis" {
			return errVorbisHeader
		}
		switch p[0] { // the library goes by the type as well, in any order
		case 3:
			err = checkVorbisComments(p[7:])
		case 5:
			err = checkVorbisCodebooks(p[7:])
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// vorbisHeaders returns the first three packets, put together from Ogg pages
// as the library does it: whatever stream a page belongs to.
func vorbisHeaders(r io.Reader) ([][]byte, error) {
	var packets [][]byte
	var rest []byte // of a packet that goes on in the next page
	for first := true; ; first = false {
		var h [27]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return nil, errVorbisHeader
		}
		if !bytes.HasPrefix(h[:], []byte("OggS")) {
			return nil, errVorbisHeader
		}
		segments := make([]byte, h[26])
		if _, err := io.ReadFull(r, segments); err != nil {
			return nil, errVorbisHeader
		}
		skip := first && h[5]&1 != 0 // the end of a packet that began before
		for _, s := range segments {
			n := len(rest)
			rest = append(rest, make([]byte, s)...)
			if _, err := io.ReadFull(r, rest[n:]); err != nil {
				return nil, errVorbisHeader
			}
			if s == 255 {
				continue
			}
			if !skip {
				packets = append(packets, rest)
				if len(packets) == 3 {
					return packets, nil
				}
			}
			rest, skip = nil, false
		}
	}
}

// checkVorbisComments: each comment takes at least the 4 bytes of its length.
func checkVorbisComments(b []byte) error {
	if len(b) < 8 {
		return errVorbisHeader
	}
	vendor := uint64(binary.LittleEndian.Uint32(b))
	if vendor+8 > uint64(len(b)) {
		return errVorbisHeader
	}
	b = b[4+vendor:]
	if n := binary.LittleEndian.Uint32(b); uint64(n)*4 > uint64(len(b)-4) {
		return errVorbisHeader
	}
	return nil
}

// checkVorbisCodebooks reads the codebooks, which come first in the setup
// header. The bound for one of them is that of the reference decoder.
func checkVorbisCodebooks(b []byte) error {
	r := vorbisBits{b: b}
	total := uint64(0)
	for range r.read(8) + 1 {
		if r.read(24) != 0x564342 {
			return errVorbisHeader
		}
		dim, entries := r.read(16), r.read(24)
		if entries == 0 || bits.Len32(dim)+bits.Len32(entries) > 24 {
			return errVorbisHeader
		}
		if total += uint64(entries) * uint64(max(dim, 1)); total > maxVorbisValues {
			return errVorbisHeader
		}
		if r.read(1) == 0 { // lengths one by one
			sparse := r.read(1) == 1
			for range entries {
				if !sparse || r.read(1) == 1 {
					r.read(5)
				}
			}
		} else { // the number of entries of each length
			r.read(5)
			for n := uint32(0); n < entries; {
				k := r.read(bits.Len32(entries - n))
				if n += k; n > entries || r.short {
					return errVorbisHeader
				}
			}
		}
		kind := r.read(4)
		if kind > 2 {
			return errVorbisHeader
		}
		if kind > 0 {
			r.read(32)
			r.read(32)
			width := int(r.read(4)) + 1
			r.read(1)
			n := uint64(entries) * uint64(dim)
			if kind == 1 {
				n = lookupValues(entries, dim)
			}
			r.pos += int(n) * width
		}
		if r.pos > 8*len(b) || r.short {
			return errVorbisHeader
		}
	}
	return nil
}

// lookupValues is the greatest v with v^dim <= entries.
func lookupValues(entries, dim uint32) uint64 {
	if dim == 0 {
		return 0
	}
	fits := func(v uint64) bool {
		p := uint64(1)
		for range dim {
			if p *= v; p > uint64(entries) {
				return false
			}
			if v < 2 {
				break
			}
		}
		return true
	}
	v := uint64(1)
	for fits(v + 1) {
		v++
	}
	return v
}

// vorbisBits reads numbers from the low bit up.
type vorbisBits struct {
	b     []byte
	pos   int  // in bits
	short bool // read past the end
}

func (r *vorbisBits) read(n int) uint32 {
	var v uint32
	for i := range n {
		at := r.pos + i
		if at>>3 >= len(r.b) {
			r.short = true
			break
		}
		v |= uint32(r.b[at>>3]>>(at&7)&1) << i
	}
	r.pos += n
	return v
}
