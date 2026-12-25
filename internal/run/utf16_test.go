// SPDX-License-Identifier: Apache-2.0

package run

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf16"
)

func toUTF16(s string) string {
	var b strings.Builder
	for _, c := range utf16.Encode([]rune(s)) {
		b.WriteByte(byte(c))
		b.WriteByte(byte(c >> 8))
	}
	return b.String()
}

func TestUTF16Reader(t *testing.T) {
	wsl := "There is no distribution with the supplied name.\r\nError code: Wsl/X\r\n"
	long := strings.Repeat("a long line, with é and 上 and 😀 ", 5000) + "\n"
	plain := strings.Repeat("plain output\n", 2000)
	for _, c := range []struct{ name, in, want string }{
		{"nothing", "", ""},
		{"message", toUTF16(wsl), wsl},
		{"byte order mark", toUTF16("\ufeff" + wsl), wsl},
		{"blank lines", toUTF16("\n\r\n" + wsl + "\r\n\n"), "\n\r\n" + wsl + "\r\n\n"},
		{"no newline", toUTF16("The end"), "The end"},
		{"cut in a character", toUTF16("The end\r\n") + "x", "The end\r\nx"},
		{"accents", toUTF16("Le système à mis à jour l’hôte\r\n"), "Le système à mis à jour l’hôte\r\n"},
		{"Chinese", toUTF16("适用于 Linux 的 Windows 子系统\r\n没有已安装的分发版。\r\n"), "适用于 Linux 的 Windows 子系统\r\n没有已安装的分发版。\r\n"},
		{"Chinese, bytes like newlines", toUTF16("一个的上不\r\n的上\n没有不\n"), "一个的上不\r\n的上\n没有不\n"},
		{"emoji", toUTF16("done 😀\r\n😀\r\n"), "done 😀\r\n😀\r\n"},
		{"half a pair, late", toUTF16(strings.Repeat("ab é ", 1000)) + "\x3d\xd8\r\x00\n\x00", strings.Repeat("ab é ", 1000) + "\ufffd\r\n"},
		{"starts like ASCII", toUTF16("中 Linux\r\n"), "中 Linux\r\n"},
		{"long line", toUTF16(long + long), long + long},
		{"UTF-16, then UTF-8", toUTF16("wsl: a proxy\r\n") + "héllo\nb\n", "wsl: a proxy\r\nhéllo\nb\n"},
		{"UTF-8, then UTF-16", "héllo\nb\n" + toUTF16(wsl), "héllo\nb\n" + wsl},
		{"UTF-8 of odd length, then UTF-16", "hello!\n\n" + toUTF16(wsl), "hello!\n\n" + wsl},
		{"no newline before UTF-16", "prompt" + toUTF16(wsl), "prompt" + wsl},
		{"no newline before UTF-16, odd", "prompt:" + toUTF16(wsl), "prompt:" + wsl},
		{"far into the output", plain + toUTF16(wsl) + plain, plain + wsl + plain},
		{"old code page, then UTF-16", "Le r\x82pertoire\r\n" + toUTF16(wsl), "Le r\x82pertoire\r\n" + wsl},
	} {
		checkReader(t, c.name, c.in, c.want)
	}
}

// What is not UTF-16 comes out byte for byte.
func TestUTF16ReaderKeepsPlain(t *testing.T) {
	x := strings.Repeat("x", 3*lookahead)
	for name, in := range map[string]string{
		"text":                 "héllo\r\nb\n\nno newline",
		"Chinese":              "适用于 Linux\n上\n",
		"long lines":           x + "\n" + x + "\nb",
		"git ls-files -z":      "go.mod\x00main.go\x00a.go\x00internal/run/run.go\x00",
		"one name":             "foo\x00",
		"find -print0":         ".\x00./a\x00",
		"find, more":           ".\x00./a\x00./b\x00./été\x00",
		"names after a line":   "2 files\na.go\x00b.go\x00",
		"many names":           strings.Repeat("dir/file.go\x00", 5000),
		"NUL in a line":        "a\x00b\nc\n",
		"NUL lines":            "abc\x00\ndef\x00\n",
		"only NUL":             strings.Repeat("\x00", 10_000),
		"PNG":                  "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x01\x00\x00\x00\x01\x00\x08\x06\x00\x00\x00",
		"old code page":        "Le volume n'a pas de nom\r\nR\x82pertoire\r\n",
		"code page, odd lines": "caf\xe9\nth\xe9s\n",
	} {
		checkReader(t, name, in, in)
	}
}

func checkReader(t *testing.T, name, in, want string) {
	t.Helper()
	for how, r := range map[string]io.Reader{
		"whole":        strings.NewReader(in),
		"byte by byte": iotest.OneByteReader(strings.NewReader(in)),
		"error at end": iotest.DataErrReader(strings.NewReader(in)),
	} {
		got, err := io.ReadAll(newUTF16Reader(r))
		if err != nil || string(got) != want {
			i := 0
			for i < min(len(got), len(want)) && got[i] == want[i] {
				i++
			}
			t.Errorf("%s, %s: %v, %d bytes, want %d; from byte %d: %.60q, want %.60q", name, how, err, len(got), len(want), i, got[i:], want[i:])
		}
	}
}

// A line of a program is one line, with no rest of a newline after the last.
func TestUTF16Lines(t *testing.T) {
	c, log := collect(toUTF16("NAME  STATE\r\n10%\r100%\r\n\x1b[31mred\x1b[0m\r\n"), 0, 5)
	if want := "NAME  STATE\n100%\nred\n"; log != want || c.n != 3 {
		t.Errorf("%d lines, log %q, want %q", c.n, log, want)
	}
}

func FuzzUTF16Reader(f *testing.F) {
	f.Add("There is no distribution.\r\n", "plain\n")
	f.Add("适用于 Linux\r\n", "a\x00b\x00\n")
	f.Fuzz(func(t *testing.T, a, b string) {
		for _, in := range []string{a, b + a, toUTF16(a) + b, b + toUTF16(a)} {
			whole, err := io.ReadAll(newUTF16Reader(strings.NewReader(in)))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(in, "\x00") && string(whole) != in {
				t.Errorf("%q became %q, but has no NUL", in, whole)
			}
			slow, err := io.ReadAll(newUTF16Reader(iotest.OneByteReader(strings.NewReader(in))))
			if err != nil || !bytes.Equal(slow, whole) {
				t.Errorf("%q: byte by byte %q, %v; whole %q", in, slow, err, whole)
			}
		}
	})
}

func BenchmarkCollect(b *testing.B) {
	in := strings.Repeat("a line of usual output from some program\n", 100_000)
	b.SetBytes(int64(len(in)))
	for b.Loop() {
		collect(in, 0, 100)
	}
}
