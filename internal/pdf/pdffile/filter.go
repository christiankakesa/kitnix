// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/ascii85"
	"errors"
	"fmt"
	"io"
)

const (
	maxDecoded = 256 << 20 // bytes of one stream
	maxFilters = 8
	chunk      = 1 << 16
)

// shortNames are the names of filters as inline images may have them.
var shortNames = map[name]name{"Fl": "FlateDecode", "LZW": "LZWDecode", "A85": "ASCII85Decode", "AHx": "ASCIIHexDecode", "RL": "RunLengthDecode"}

// decode gives the data of a stream. A stream that is cut off or damaged gives
// what comes before that; then whole is false, as it is with an error.
func (f *File) decode(ctx context.Context, s *stream) (data []byte, whole bool, err error) {
	var filters []name
	switch v := f.resolve(ctx, s.dict["Filter"]).(type) {
	case name:
		filters = []name{v}
	case array:
		if len(v) > maxFilters {
			return nil, false, fmt.Errorf("%w: %d filters on one stream", ErrLimit, len(v))
		}
		for _, o := range v {
			n, ok := f.resolve(ctx, o).(name)
			if !ok {
				return nil, false, damaged("a filter without a name")
			}
			filters = append(filters, n)
		}
	}
	params := f.resolve(ctx, s.dict["DecodeParms"])
	paramsOf := func(i int) dict {
		p, _ := params.(dict)
		if a, ok := params.(array); ok && i < len(a) {
			p, _ = f.resolve(ctx, a[i]).(dict)
		}
		return p
	}
	data, whole = s.data, true
	done := 0 // filters
	if s.sealed {
		m := f.keys.streams
		if len(filters) > 0 && filters[0] == "Crypt" { // this one says how
			n, _ := f.resolve(ctx, paramsOf(0)["Name"]).(name)
			known := n == ""
			if m = plain; !known {
				m, known = f.keys.named[n]
			}
			if !known {
				return nil, false, unsupported("encryption method %s", short(n))
			}
			done = 1
		}
		data, whole = decrypt(m, f.keys.key(m, s.id), data)
	}
	for i, n := range filters {
		if i < done {
			continue
		}
		if full := shortNames[n]; full != "" {
			n = full
		}
		p := paramsOf(i)
		number := func(key name, otherwise int) int {
			if v, ok := f.resolve(ctx, p[key]).(int64); ok && v >= 0 && v <= maxNumber {
				return int(v)
			}
			return otherwise
		}
		ok := true
		switch n {
		case "FlateDecode":
			data, ok, err = inflate(ctx, data, maxDecoded)
		case "LZWDecode":
			data, ok, err = unLZW(ctx, data, number("EarlyChange", 1) != 0, maxDecoded)
		case "ASCII85Decode":
			data, ok, err = un85(data, maxDecoded)
		case "ASCIIHexDecode":
			data, _, ok = bytes.Cut(data, []byte(">"))
			data = unhex(data)
		case "RunLengthDecode":
			data, ok, err = unRunLength(ctx, data, maxDecoded)
		case "Crypt":
			if t, _ := f.resolve(ctx, p["Name"]).(name); t != "" && t != "Identity" {
				return nil, false, unsupported("encrypted data")
			}
		default:
			return nil, false, unsupported("the filter %q", string(n))
		}
		whole = whole && ok
		if err == nil && (n == "FlateDecode" || n == "LZWDecode") {
			data, err = unpredict(ctx, data, number("Predictor", 1), number("Colors", 1), number("BitsPerComponent", 8), number("Columns", 1))
		}
		switch {
		case errors.Is(err, ErrLimit) && i == len(filters)-1:
			return data, false, err // the start of it
		case err != nil:
			return nil, false, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	return data, whole, nil
}

func tooLong(most int) error {
	return fmt.Errorf("%w: a stream of over %d MB", ErrLimit, most>>20)
}

func inflate(ctx context.Context, data []byte, most int) (out []byte, whole bool, err error) {
	data = bytes.TrimLeft(data, "\r\n")
	if len(data) == 0 {
		return nil, true, nil
	}
	r, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, false, fmt.Errorf("%w: compressed data: %w", ErrDamaged, err)
	}
	buf := make([]byte, chunk)
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		n, err := r.Read(buf)
		if len(out)+n > most {
			return append(out, buf[:most-len(out)]...), false, tooLong(most)
		}
		out = append(out, buf[:n]...)
		if err != nil {
			return out, errors.Is(err, io.EOF), nil
		}
	}
}

// unLZW decodes codes of 9 to 12 bits. With early, as is usual in PDF, a code
// gets longer one code sooner than it needs to; compress/lzw does not know
// that.
func unLZW(ctx context.Context, data []byte, early bool, most int) (out []byte, whole bool, err error) {
	const reset, end, first = 256, 257, 258
	// What a code stands for is a piece of the output: that of the code before
	// it, and one more byte.
	type piece struct{ at, n int }
	var table [4096]piece
	next, width, last := first, 9, piece{}
	shift := 0
	if early {
		shift = 1
	}
	var bits uint32
	have := 0
	for i := 0; ; {
		for have < width {
			if i == len(data) { // without an end mark
				return out, len(data) == 0, nil
			}
			bits, have, i = bits<<8|uint32(data[i]), have+8, i+1
		}
		code := int(bits>>(have-width)) & (1<<width - 1)
		have -= width
		switch code {
		case reset:
			next, width, last = first, 9, piece{}
			continue
		case end:
			return out, true, nil
		}
		now := piece{len(out), 1}
		switch {
		case code < reset:
			out = append(out, uint8(code))
		case last.n > 0 && code < next:
			p := table[code]
			now.n = p.n
			out = append(out, out[p.at:p.at+p.n]...)
		case last.n > 0 && code == next && next < len(table): // the one that is made just now
			now.n = last.n + 1
			out = append(append(out, out[last.at:last.at+last.n]...), out[last.at])
		default:
			return out, false, nil // damaged from here on
		}
		if len(out) > most {
			return nil, false, tooLong(most)
		}
		if last.n > 0 && next < len(table) {
			table[next] = piece{last.at, last.n + 1}
			next++
		}
		if next+shift >= 1<<width && width < 12 {
			width++
		}
		if last = now; len(out)%chunk < now.n && ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
	}
}

func un85(data []byte, most int) (out []byte, whole bool, err error) {
	data = bytes.TrimPrefix(bytes.TrimLeft(data, " \r\n\t"), []byte("<~"))
	data, _, ended := bytes.Cut(data, []byte("~"))
	size := len(data) + 4*bytes.Count(data, []byte("z"))
	if size > most {
		return nil, false, tooLong(most)
	}
	out = make([]byte, size+4)
	n, _, err := ascii85.Decode(out, data, true)
	if err != nil && n == 0 {
		return nil, false, fmt.Errorf("%w: ASCII85 data: %w", ErrDamaged, err)
	}
	return out[:n], err == nil && ended, nil
}

func unRunLength(ctx context.Context, data []byte, most int) (out []byte, whole bool, err error) {
	for turn := 0; len(data) > 0 && data[0] != 128; turn++ {
		if turn%checkAt == 0 && ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		n, rest := int(data[0]), data[1:]
		if n >= len(rest) && n < 128 || len(rest) == 0 { // cut off
			return append(out, rest...), false, nil
		}
		if n < 128 {
			out, data = append(out, rest[:n+1]...), rest[n+1:]
		} else {
			out, data = append(out, bytes.Repeat(rest[:1], 257-n)...), rest[1:]
		}
		if len(out) > most {
			return nil, false, tooLong(most)
		}
	}
	return out, true, nil
}

// unpredict undoes what makes data compress better: each byte stored as its
// difference to one before it. It works in place.
func unpredict(ctx context.Context, data []byte, predictor, colours, bits, columns int) ([]byte, error) {
	if predictor < 2 {
		return data, nil
	}
	if colours < 1 || colours > 64 || bits < 1 || bits > 16 || columns < 1 {
		return nil, damaged("a predictor for %d columns of %d colours of %d bits", columns, colours, bits)
	}
	long := (int64(columns)*int64(colours)*int64(bits) + 7) / 8
	row, step := int(min(long, int64(max(len(data), 1)))), max(1, colours*bits/8)
	if predictor == 2 {
		if bits != 8 {
			return nil, unsupported("the TIFF predictor with %d bits", bits)
		}
		for i := range data {
			if i%chunk == 0 && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if i%row >= step {
				data[i] += data[i-step]
			}
		}
		return data, nil
	}
	out := data[:0]
	var above []byte
	for turn := 0; len(data) > 1; turn++ {
		if turn%checkAt == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		kind := data[0]
		n := min(row, len(data)-1)
		line := data[1 : 1+n]
		data = data[1+n:]
		at := func(b []byte, i int) int {
			if i < 0 || i >= len(b) {
				return 0
			}
			return int(b[i])
		}
		for i := range line {
			left, up := at(line, i-step), at(above, i)
			switch kind {
			case 1:
				line[i] += uint8(left)
			case 2:
				line[i] += uint8(up)
			case 3:
				line[i] += uint8((left + up) / 2)
			case 4:
				line[i] += uint8(paeth(left, up, at(above, i-step)))
			}
		}
		from := len(out)
		out = append(out, line...) // never further than line itself
		above = out[from:]
	}
	return out, nil
}

// paeth is the one of three neighbours that is nearest to a + b - c.
func paeth(a, b, c int) int {
	p := a + b - c
	da, db, dc := max(p-a, a-p), max(p-b, b-p), max(p-c, c-p)
	switch {
	case da <= db && da <= dc:
		return a
	case db <= dc:
		return b
	}
	return c
}
