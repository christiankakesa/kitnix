// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	"bytes"
	"context"
	"errors"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/pdf/pdftest"
)

func TestObjects(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]object{
		"17": int64(17), "+17": int64(17), "-98": int64(-98), "--5": int64(-5), "4.": 4.0, "-.5": -0.5, "0.25": 0.25, "100000000000000000000": 1e20,
		"true": true, "false": false, "null": nil, "obj": word("obj"), "1.2.3": word("1.2.3"), "-": word("-"),
		"/Name": name("Name"), "/A#20B": name("A B"), "/A#2": name("A#2"), "/": name(""),
		"(a (b) c)": text("a (b) c"), `(\101\7\1234\)\\\n)`: text("A\x07S4)\\\n"), "(a\\\r\nb\rc\r\nd)": text("ab\nc\nd"),
		"<48 65 6>": text("He`"), "<>": text(""),
		"[1 2 R 3 0 R /A[(x)]]":         array{ref{1, 2}, ref{3, 0}, name("A"), array{text("x")}},
		"[3 0 R 4 0 Rx]":                nil,
		"[3 0 R 1 0 2]":                 array{ref{3, 0}, int64(1), int64(0), int64(2)},
		"<< /A 1 /B << /C [ ] >> >>":    dict{"A": int64(1), "B": dict{"C": array{}}},
		"<</A/B/C 1 0 R/D(x)>>":         dict{"A": name("B"), "C": ref{1, 0}, "D": text("x")},
		"% a comment\n 5":               int64(5),
		"<< /A >>":                      dict{},
		"12 0 obj":                      int64(12),
		"<< /A 1 % ) >>\n /B 2 >> next": dict{"A": int64(1), "B": int64(2)},
	} {
		got, err := (&lexer{ctx: t.Context(), b: []byte(in), refs: true}).next()
		if strings.Contains(in, "Rx") { // a word in an array makes no sense
			if !errors.Is(err, errSyntax) {
				t.Errorf("%q: %#v, %v", in, got, err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %#v, %v, want %#v", in, got, err, want)
		}
	}
	for _, in := range []string{"(open", "<41", "[1", "<< /A 1", "<< 1 2 >>", "[ >>", "(a\\"} {
		if got, err := (&lexer{ctx: t.Context(), b: []byte(in), refs: true}).next(); !errors.Is(err, errSyntax) {
			t.Errorf("%q: %#v, %v", in, got, err)
		}
	}
	if _, err := (&lexer{ctx: t.Context(), b: []byte(strings.Repeat("[", 1e6))}).next(); !errors.Is(err, ErrLimit) {
		t.Errorf("nested: %v", err)
	}
}

// packLZW is a plain encoder, for the test only.
func packLZW(data []byte, early bool) []byte {
	var out []byte
	var bits uint64
	have := 0
	put := func(code, width int) {
		bits, have = bits<<width|uint64(code), have+width
		for have >= 8 {
			out = append(out, uint8(bits>>(have-8)))
			have -= 8
		}
	}
	shift := 0
	if early {
		shift = 1
	}
	table, width := map[string]int{}, 9
	code := func(s string) int {
		if len(s) == 1 {
			return int(s[0])
		}
		return table[s]
	}
	put(256, width)
	now := ""
	for _, c := range data {
		longer := now + string([]byte{c})
		if _, ok := table[longer]; ok || len(longer) == 1 {
			now = longer
			continue
		}
		put(code(now), width)
		table[longer] = 258 + len(table)
		// The reader is one entry behind.
		if last := 257 + len(table); last+shift >= 1<<width && width < 12 {
			width++
		}
		if len(table) == 4096-258-1 {
			put(256, width)
			table, width = map[string]int{}, 9
		}
		now = string([]byte{c})
	}
	if now != "" {
		put(code(now), width)
		if last := 258 + len(table); last+shift >= 1<<width && width < 12 {
			width++
		}
	}
	put(257, width)
	put(0, 7)
	return out
}

// samples are data with and without repetitions, of many lengths.
func samples() [][]byte {
	rng := rand.New(rand.NewSource(1))
	all := [][]byte{{}, {0}, []byte("-----A---B"), bytes.Repeat([]byte("ab"), 40000)}
	for range 60 {
		b := make([]byte, rng.Intn(9000))
		most := 1 + rng.Intn(256)
		for i := range b {
			b[i] = uint8(rng.Intn(most))
		}
		all = append(all, b)
	}
	return all
}

func TestFilters(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	for _, want := range samples() {
		for _, early := range []bool{true, false} {
			if got, whole, err := unLZW(ctx, packLZW(want, early), early, maxDecoded); err != nil || !whole || !bytes.Equal(got, want) {
				t.Errorf("LZW, early %v: %d bytes of %d, %v, %v", early, len(got), len(want), whole, err)
			}
		}
		if got, whole, err := inflate(ctx, []byte(pdftest.Deflate(string(want))), maxDecoded); err != nil || !whole || !bytes.Equal(got, want) {
			t.Errorf("Flate: %d bytes of %d, %v, %v", len(got), len(want), whole, err)
		}
	}
	flate := pdftest.Deflate(strings.Repeat("abcdefg", 9))
	// The examples of the specification, and what is easy to get wrong.
	for _, tt := range []struct {
		name      string
		got       func() ([]byte, bool, error)
		want      string
		whole     bool
		errorKind error
	}{
		{"LZW_specification", func() ([]byte, bool, error) {
			return unLZW(ctx, []byte{0x80, 0x0b, 0x60, 0x50, 0x22, 0x0c, 0x0c, 0x85, 0x01}, true, 100)
		}, "-----A---B", true, nil},
		{"LZW_too_long", func() ([]byte, bool, error) { return unLZW(ctx, packLZW(make([]byte, 5000), true), true, 4000) }, "", false, ErrLimit},
		{"85_with_z_and_end", func() ([]byte, bool, error) { return un85([]byte("<~87cUR\nz~>junk"), 100) }, "Hell\x00\x00\x00\x00", true, nil},
		{"85_short_end", func() ([]byte, bool, error) { return un85([]byte("87cURDZ~>"), 100) }, "Hello", true, nil},
		{"85_bad", func() ([]byte, bool, error) { return un85([]byte("{{{{{~>"), 100) }, "", false, ErrDamaged},
		{"85_too_long", func() ([]byte, bool, error) { return un85([]byte("zzzzz"), 19) }, "", false, ErrLimit},
		{"run_length", func() ([]byte, bool, error) {
			return unRunLength(ctx, []byte{2, 'a', 'b', 'c', 254, 'x', 128, 9, 9}, 100)
		}, "abcxxx", true, nil},
		{"run_length_cut_off", func() ([]byte, bool, error) { return unRunLength(ctx, []byte{9, 'a', 'b'}, 100) }, "ab", false, nil},
		{"run_length_too_long", func() ([]byte, bool, error) { return unRunLength(ctx, bytes.Repeat([]byte{129, 1}, 50), 1000) }, "", false, ErrLimit},
		{"flate_cut_off", func() ([]byte, bool, error) {
			return inflate(ctx, []byte(flate[:len(flate)-6]), 100)
		}, strings.Repeat("abcdefg", 9), false, nil},
		{"flate_bad", func() ([]byte, bool, error) { return inflate(ctx, []byte("nothing"), 100) }, "", false, ErrDamaged},
		{"flate_too_long", func() ([]byte, bool, error) {
			return inflate(ctx, []byte(pdftest.Deflate(strings.Repeat("a", 1e6))), 1e5)
		}, strings.Repeat("a", 1e5), false, ErrLimit},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, whole, err := tt.got()
			if !errors.Is(err, tt.errorKind) || string(got) != tt.want || whole != tt.whole {
				t.Errorf("%q, %v, %v", got, whole, err)
			}
		})
	}
}

// Each kind of row of the PNG predictor, against the plain rule for it.
func TestPredictors(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(1))
	for turn := range 300 {
		colours, bits, columns, rows := 1+rng.Intn(4), []int{1, 2, 4, 8, 16}[rng.Intn(5)], 1+rng.Intn(20), rng.Intn(9)
		row, step := (columns*colours*bits+7)/8, max(1, colours*bits/8)
		want := make([]byte, rows*row)
		rng.Read(want)
		var in []byte
		for y := range rows {
			kind := rng.Intn(5)
			in = append(in, uint8(kind))
			for x := range row {
				at := func(x, y int) int {
					if x < 0 || y < 0 {
						return 0
					}
					return int(want[y*row+x])
				}
				a, b, c := at(x-step, y), at(x, y-1), at(x-step, y-1)
				guess := []int{0, a, b, (a + b) / 2, paeth(a, b, c)}[kind]
				in = append(in, uint8(int(want[y*row+x])-guess))
			}
		}
		got, err := unpredict(t.Context(), in, 10+rng.Intn(6), colours, bits, columns)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("turn %d: %v, want %v, %v", turn, got, want, err)
		}
	}
	if got, err := unpredict(t.Context(), []byte{1, 2, 3, 4, 5, 6, 1, 1}, 2, 2, 8, 3); err != nil || !bytes.Equal(got, []byte{1, 2, 4, 6, 9, 12, 1, 1}) {
		t.Errorf("TIFF: %v, %v", got, err)
	}
	// Rows far longer than the data; with 32 bits their length does not fit.
	for _, p := range [][4]int{{2, 64, 8, 67108864}, {12, 7, 8, 40000000}, {12, 64, 16, maxNumber}} {
		if got, err := unpredict(t.Context(), []byte{0, 2, 3}, p[0], p[1], p[2], p[3]); err != nil || len(got) < 2 {
			t.Errorf("%v: %v, %v", p, got, err)
		}
	}
	for _, p := range [][4]int{{12, 0, 8, 1}, {12, 1, 0, 1}, {12, 1, 8, 0}, {12, 1, 99, 1}} {
		if _, err := unpredict(t.Context(), []byte{1, 2}, p[0], p[1], p[2], p[3]); !errors.Is(err, ErrDamaged) {
			t.Errorf("%v: %v", p, err)
		}
	}
}

func TestTextString(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"Plain": "Plain", "caf\xe9 \x80 \xa0": "café • €", "\xfe\xff\x00H\x27\x64\xd8\x3e\xdd\x8a": "H❤🦊", "\xff\xfeH\x00i\x00": "Hi",
		"\xef\xbb\xbf日本": "日本", "\xfe\xff\x00H\x00": "H", "x\x00\x00": "x", "": "",
	} {
		if got := textString(text(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Whatever the bytes, there is an end, and no panic.
func FuzzFilters(f *testing.F) {
	f.Add([]byte{0x80, 0x0b, 0x60, 0x50, 0x22, 0x0c, 0x0c, 0x85, 0x01}, 12, 1, 8, 3)
	f.Add([]byte(pdftest.Deflate("abcabc")), 2, 3, 8, 1)
	f.Add([]byte("87cURDZ~>"), 1, 1, 8, 1)
	f.Fuzz(func(t *testing.T, data []byte, predictor, colours, bits, columns int) {
		ctx, most := t.Context(), 1<<20
		for _, fn := range []func() ([]byte, bool, error){
			func() ([]byte, bool, error) { return unLZW(ctx, data, true, most) },
			func() ([]byte, bool, error) { return unLZW(ctx, data, false, most) },
			func() ([]byte, bool, error) { return inflate(ctx, data, most) },
			func() ([]byte, bool, error) { return un85(data, most) },
			func() ([]byte, bool, error) { return unRunLength(ctx, data, most) },
			func() ([]byte, bool, error) {
				out, err := unpredict(ctx, bytes.Clone(data), predictor, colours, bits, min(columns, maxNumber))
				return out, true, err
			},
		} {
			if out, _, err := fn(); len(out) > most && err == nil {
				t.Errorf("%d bytes", len(out))
			}
		}
	})
}

// FuzzOpen: any file gives an error, or pages that can be looked at.
func FuzzOpen(f *testing.F) {
	b, trailer := pdftest.Document([]pdftest.Page{{Content: pdftest.Text("a")}, {Content: "0 0 9 9 re f", Extra: "/Rotate 90"}}, "<< /Title (T) >>")
	for _, data := range [][]byte{b.Classic(trailer), b.Packed(trailer), b.Classic(trailer)[:900], b.Classic(trailer + " /Encrypt 1 0 R"),
		encrypted(f, "r3"), encrypted(f, "r4-aes"), encrypted(f, "r6-packed")} {
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := Open(t.Context(), data)
		if err != nil {
			return
		}
		if _, err := file.About(t.Context()); err != nil {
			return
		}
		for _, p := range file.Pages[:min(len(file.Pages), 50)] {
			if _, err := file.Text(t.Context(), p); err != nil {
				return
			}
		}
	})
}

func TestStops(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b, trailer := pdftest.Document([]pdftest.Page{{Content: pdftest.Text("a")}}, "")
	for _, data := range [][]byte{b.Classic(trailer), b.Packed(trailer), b.Classic("")} {
		if _, err := Open(ctx, data); !errors.Is(err, context.Canceled) {
			t.Errorf("went on: %v", err)
		}
	}
}
