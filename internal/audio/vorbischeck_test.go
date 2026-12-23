// SPDX-License-Identifier: Apache-2.0

package audio

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"testing"
)

// oggPackets puts packets on pages of at most size segments each.
func oggPackets(size int, packets ...[]byte) []byte {
	var segments, body []byte
	for _, p := range packets {
		for n := len(p); ; n -= 255 {
			segments = append(segments, byte(min(n, 255)))
			if n < 255 {
				break
			}
		}
		body = append(body, p...)
	}
	var out []byte
	for len(segments) > 0 {
		s := segments[:min(size, len(segments))]
		segments = segments[len(s):]
		n := 0
		for _, v := range s {
			n += int(v)
		}
		h := append([]byte("OggS"), make([]byte, 23)...)
		h[26] = byte(len(s))
		out = append(append(append(out, h...), s...), body[:n]...)
		body = body[n:]
	}
	return out
}

// bitPairs packs value, width pairs from the low bit up.
func bitPairs(pairs ...uint64) []byte {
	var out []byte
	at := 0
	for i := 0; i < len(pairs); i += 2 {
		for b := range pairs[i+1] {
			if at%8 == 0 {
				out = append(out, 0)
			}
			out[at/8] |= byte(pairs[i]>>b&1) << (at % 8)
			at++
		}
	}
	return out
}

func vorbisHeader(kind byte, b []byte) []byte {
	return append([]byte{kind, 'v', 'o', 'r', 'b', 'i', 's'}, b...)
}

func TestCheckVorbis(t *testing.T) {
	le := binary.LittleEndian
	comments := func(count uint32, texts ...string) []byte {
		b := le.AppendUint32(le.AppendUint32(nil, 2), 0)[:4]
		b = le.AppendUint32(append(b, "kx"...), count)
		for _, s := range texts {
			b = append(le.AppendUint32(b, uint32(len(s))), s...)
		}
		return vorbisHeader(3, b)
	}
	const sync = 0x564342
	setup := func(p ...uint64) []byte { return vorbisHeader(5, append(bitPairs(p...), 0, 0)) }
	id := vorbisHeader(1, make([]byte, 23))
	good := setup(0, 8, sync, 24, 1, 16, 2, 24, 0, 1, 0, 1, 0, 5, 0, 5, 0, 4)
	picture := string(bytes.Repeat([]byte("p"), 70000)) // over several pages
	for _, c := range []struct {
		name     string
		comments []byte
		setup    []byte
		ok       bool
	}{
		{"plain", comments(1, "a=b"), good, true},
		{"large comment", comments(2, picture, "a=b"), good, true},
		{"lookup", comments(0), setup(0, 8, sync, 24, 2, 16, 4, 24, 1, 1, 1, 5, 4, 3, 1, 4, 0, 32, 0, 32, 3, 4, 0, 1, 7, 8), true},
		{"4 billion comments", comments(1<<32-1, "a=b"), good, false},
		{"one comment too many", comments(3, "", ""), good, false},
		{"long vendor", vorbisHeader(3, []byte{255, 255, 255, 255, 0, 0, 0, 0}), good, false},
		{"huge codebook", comments(0), setup(0, 8, sync, 24, 1, 16, 1<<24-1, 24, 1, 1, 0, 5, 1<<24-1, 24, 0, 4), false},
		{"many dimensions", comments(0), setup(0, 8, sync, 24, 1<<16-1, 16, 1<<20, 24, 1, 1, 0, 5, 1<<20, 21, 0, 4), false},
		{"entries that are not there", comments(0), setup(0, 8, sync, 24, 1, 16, 1<<22, 24, 0, 1, 0, 1), false},
		{"values that are not there", comments(0), setup(0, 8, sync, 24, 8, 16, 1<<18, 24, 1, 1, 0, 5, 1<<18, 19, 2, 4, 0, 32, 0, 32, 15, 4, 0, 1), false},
		{"no codebooks", comments(0), vorbisHeader(5, nil), false},
	} {
		for _, size := range []int{255, 7, 1} {
			if err := checkVorbis(bytes.NewReader(oggPackets(size, id, c.comments, c.setup))); (err == nil) != c.ok {
				t.Errorf("%s, %d segments a page: error %v, want ok %v", c.name, size, err, c.ok)
			}
		}
	}
}

// Damaged headers never crash it.
func TestCheckVorbisDamaged(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		b := make([]byte, rng.IntN(60))
		for i := range b {
			b[i] = byte(rng.Uint32())
		}
		_ = checkVorbisCodebooks(append([]byte{byte(rng.IntN(3)), 0x42, 0x43, 0x56}, b...))
		_ = checkVorbisComments(b)
		_ = checkVorbis(bytes.NewReader(append([]byte("OggS"), b...)))
	}
}
