// SPDX-License-Identifier: Apache-2.0

package run

import (
	"bytes"
	"io"
	"math/rand"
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
		{"Chinese, bytes like newlines", toUTF16("一个的上不\r\n的上\r\n上海 Linux\r\n"), "一个的上不\r\n的上\r\n上海 Linux\r\n"},
		{"the same after a plain line", "ok\n" + toUTF16("上海 Linux\r\n请联机上网\r\n"), "ok\n上海 Linux\r\n请联机上网\r\n"},
		{"Russian", toUTF16("Дистрибутив не найден.\r\nОшибка\r\n"), "Дистрибутив не найден.\r\nОшибка\r\n"},
		{"Japanese", toUTF16("この Linux は\r\nこのは\r\n"), "この Linux は\r\nこのは\r\n"},
		{"Korean, Arabic, Thai", toUTF16("배포판이 없습니다.\r\nلا يوجد توزيع\r\nไม่พบ\r\n"), "배포판이 없습니다.\r\nلا يوجد توزيع\r\nไม่พบ\r\n"},
		{"table", toUTF16("a ─ b\r\n─────\r\n10%\b\b\b20%\r\n"), "a ─ b\r\n─────\r\n10%\b\b\b20%\r\n"},
		{"apostrophe, no newline", toUTF16("Don’t stop"), "Don’t stop"},
		{"double line", toUTF16(strings.Repeat("═", 40) + "\r\n"), strings.Repeat("═", 40) + "\r\n"},
		{"U+FEFF in a line", toUTF16("one\ufefftwo\r\n"), "one\ufefftwo\r\n"},
		{"half a newline before", "\x00" + toUTF16(wsl), wsl},
		{"short Chinese word first", toUTF16("中字 Linux\r\n"), "中字 Linux\r\n"},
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
		{"plain in the same line", toUTF16("wsl: a proxy") + "FAIL: test 3\nok\n", "wsl: a proxyFAIL: test 3\nok\n"},
		{"plain in the same line, odd", toUTF16("wsl: a proxy") + "FAIL: test 13\nok\n", "wsl: a proxyFAIL: test 13\nok\n"},
		{"plain in the same line, short", toUTF16("wsl: a proxy") + "ok\n", "wsl: a proxyok\n"},
		{"plain in the same line, short, even", toUTF16("wsl: a proxy") + "yes\n", "wsl: a proxyyes\n"},
		{"plain in the same line, CRLF", toUTF16("wsl: a proxy") + "ok\r\nno\r\n", "wsl: a proxyok\r\nno\r\n"},
		{"plain in the same line, long", toUTF16("wsl: a proxy") + plain, "wsl: a proxy" + plain},
		{"plain in the same line, long, CRLF", toUTF16("wsl: a proxy") + strings.ReplaceAll(plain, "\n", "\r\n"), "wsl: a proxy" + strings.ReplaceAll(plain, "\n", "\r\n")},
		{"plain in the same line, UTF-8", toUTF16("wsl: a proxy") + "échec: 3\n✗ сборка\n", "wsl: a proxyéchec: 3\n✗ сборка\n"},
		{"plain in a long line", toUTF16(strings.TrimSuffix(long, "\n")) + plain, strings.TrimSuffix(long, "\n") + plain},
		{"plain in the same line, more UTF-16", toUTF16("wsl: a proxy") + "FAIL: test 3\n" + toUTF16(wsl) + "ok\n", "wsl: a proxyFAIL: test 3\n" + wsl + "ok\n"},
		{"plain after Chinese", toUTF16("没有 Linux 的分发版。") + "FAIL: test 3\nok\n", "没有 Linux 的分发版。FAIL: test 3\nok\n"},
		{"Chinese like ASCII at the end", toUTF16("Linux 中字"), "Linux 中字"},
		{"Punjabi", toUTF16("Linux ਵੰਡ ਨਹੀਂ ਮਿਲੀ ਸਰਕਾਰ\r\nWindows ਪਰ ਕਮਰਾ\r\n"), "Linux ਵੰਡ ਨਹੀਂ ਮਿਲੀ ਸਰਕਾਰ\r\nWindows ਪਰ ਕਮਰਾ\r\n"},
		{"Punjabi, no newline", toUTF16("Linux ਵੰਡ ਨਹੀਂ ਮਿਲੀ ਸਰਕਾਰ"), "Linux ਵੰਡ ਨਹੀਂ ਮਿਲੀ ਸਰਕਾਰ"},
		{"Gujarati", toUTF16("Linux વિતરણ મળ્યું નથી\r\nWindows માટે"), "Linux વિતરણ મળ્યું નથી\r\nWindows માટે"},
		{"Gujarati, one letter at the end", toUTF16("Error: આ"), "Error: આ"},
		{"plain lines of one character", toUTF16("wsl: a proxy") + "}\n}\nok\n}\n", "wsl: a proxy}\n}\nok\n}\n"},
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
		"git grep -z, short":   "a\x003\x001\x00some text here\nb\x007\x002\x00more of it\n",
		"git config -z":        "core.bare\nfalse\x00filter.lfs.clean\ngit-lfs clean -- %f\x00a.b\ntrue\x00user.name\nx\x00",
		"git log -z":           "foo\x00barr\n\x00fix: x\n\nbody\n\x00second\n\n\x00third\n",
		"git status -z":        "M  a.go\x00A  b.txt\x00?? c\x00",
		"git diff -z":          "M\x00foo\x00A\x00b.c\x00D\x00a.c\x00M\x00main.go\x00",
		"git diff -z, short":   "M\x00lib\x00A\x00x\x00",
		"git check-ignore -z":  "a/.gitignore\x001\x00*\x00a/x\x00",
		"git grep -z --column": "main.go\x003\x001\x00}\nmain.go\x007\x002\x00}\n",
		"Latin-1 names":        "README\x00Makefile\x00caf\xe9.txt\x00src/a.c\x00",
		"Latin-1, diff -z":     "M\x00caf\xe9.txt\x00A\x00b.txt\x00",
		"NUL after blank line": "a\n\n\x00b\n",
		"NUL after Latin-1":    "R\xe9pertoire\n\x00next\n",
		"Russian log -z":       "Исправлено\n\x00Добавлено\n\x00",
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

// A message is found wherever it starts, and the plain lines around it stay.
func TestUTF16ReaderEveryOffset(t *testing.T) {
	for _, line := range []string{"plain outpu\n", "x\n", "\n", "caf\xe9 au lait\r\n", "сборка\n"} {
		for _, msg := range []string{"There is no distribution.\r\nError code: 1\r\n", "上海 的 Linux\r\n没有不上\r\n", "Дистрибутив не найден\r\n"} {
			for n := 3400; n < 4300; n++ {
				before := strings.Repeat("y", n%len(line)) + "\n" + strings.Repeat(line, n/len(line))
				after := strings.Repeat(line, 6000/len(line))
				want := before + msg + after
				if got := readAll(t, before+toUTF16(msg)+after); got != want {
					i := 0
					for i < min(len(got), len(want)) && got[i] == want[i] {
						i++
					}
					t.Fatalf("%q, then %q at %d: from byte %d %.60q, want %.60q", line, msg, len(before), i, got[i:], want[i:])
				}
			}
		}
	}
}

// Random outputs, put together from lines as real programs print them.
func TestUTF16ReaderMixed(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	pick := func(list []string) string { return list[rng.Intn(len(list))] }
	letters := map[string][]string{
		"English": strings.Split("The distribution with supplied name isn’t there: 12 %", " "),
		"French":  strings.Split("Le système à été mis à jour, où l’hôte n’a pas répondu.", " "),
		"Russian": strings.Split("Дистрибутив не найден Ошибка кода Ubuntu для Windows", " "),
		"Chinese": strings.Split("适用于 上海 的 一个 不上 没有 分发版。 Linux 请联机 上网 中文", " "),
		"Hindi":   strings.Split("वितरण नहीं मिला Linux", " "),
	}
	plainLines := []string{"ok", "", "héllo wörld", "exit 0 in 59ms", "R\x82pertoire C:\\\r", "сборка завершена", "构建完成", "\x1b[31mred\x1b[0m", "a\tb", "100%\r"}
	for i := range 20_000 {
		for name, words := range letters {
			var in, want strings.Builder
			for range 1 + rng.Intn(6) {
				if rng.Intn(2) == 0 {
					l := pick(plainLines) + "\n"
					in.WriteString(l)
					want.WriteString(l)
					continue
				}
				l := pick(words)
				for range rng.Intn(8) {
					l += " " + pick(words)
				}
				in.WriteString(toUTF16(l + "\r\n"))
				want.WriteString(l + "\r\n")
			}
			if got := readAll(t, in.String()); got != want.String() {
				t.Fatalf("%s, %d: got %q\nwant %q", name, i, got, want.String())
			}
		}
	}
}

// Where UTF-16 ends without a newline, the first letters of the plain text can
// be read wrongly, but never a line after the first.
func TestUTF16ReaderNoNewline(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	pick := func(list []string) string { return list[rng.Intn(len(list))] }
	messages := []string{"wsl: a proxy", "The end.", "Le système est à jour", "没有已安装的分发版。", "适用于 上海 的 中文", "Дистрибутив не найден", "この Linux は", "Error — ‘x’:"}
	lines := []string{"ok", "", "a", "exit status 1", "FAIL: test 3", "--- FAIL: TestX (0.00s)", "undefined", "héllo wörld", "R\x82pertoire C:\\", "сборка завершена", "构建完成", "\x1b[31mred\x1b[0m", "a\tb", "{", "}", "100%"}
	for i := range 100_000 {
		newline := pick([]string{"\n", "\r\n"})
		first, rest := pick(lines)+newline, ""
		for range rng.Intn(6) {
			rest += pick(lines) + newline
		}
		msg := pick(messages)
		if got := readAll(t, toUTF16(msg)+first+rest); !strings.HasSuffix(got, "\n"+rest) {
			t.Fatalf("%d: after %q, %q and %q became %q", i, msg, first, rest, got)
		}
	}
}

// Chinese text, of which a third has ASCII bytes, is not taken for plain text.
func TestUTF16ReaderKeepsChinese(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	common := []rune("的一是不了人我在有他这中大来上国个到说们为子和你地出道也时年得就那要下以生会自着去之过家学对可她里后小么心多天而能好都然没日于起还发成事只作当想看文无开手十用主行方又如前所本见经头面公同三已老从动两长知民样现分将外但身些与高意进把法此实回二理美点月明其种声全工己话儿者向情部正名定女问力机给等几很业最间新什打便位因重被走电四第门相次东政海口使教西再平真听世气信北少关并内加化由却代军产入先山五太水万市眼体别处总才场师书比住员九笑性通目华报立马命张活难神数件安表原车白应路期叫死常提感金何更反合放做系计或司利受光王果亲界及今京务制解各任至清物台象记边共风战干接它许八特觉望直服毛林题建南度统色字请交爱让认算论百吃义科怎元社术结六功指思非流每青管夫连远资队跟带花快条院变联言权往展该领传近留红治决周保达办运武半候七必城父强步完革深区即求品士转量空甚众技轻程告江语英基派满式李息写呢识极令黄德收脸钱党倒未持取设始版双历越史商千片容研像找友孩站广改议形委早房音火际则首单据导影失拿网香似斯专石若兵弟谁校读志飞观争究包组造落视济喜离虽坏兴切")
	for i := range 20_000 {
		words := []string{"Linux ", "", ""}
		for w := range words[1:] {
			for range 1 + rng.Intn(40) {
				words[w+1] += string(common[rng.Intn(len(common))])
			}
		}
		in := strings.Join(words, "") + []string{"", " wsl.exe ", "\r\n"}[rng.Intn(3)]
		if got := readAll(t, toUTF16(in)); got != in {
			t.Fatalf("%d: %q became %q", i, in, got)
		}
	}
}

// Random lists of names and texts with a NUL after each are not changed.
func TestUTF16ReaderKeepsLists(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	parts := []string{"a.go", "main.go", "M", "caf\xe9.txt", "été", "dir/x y.txt", "true", "core.bare\nfalse", "fix: x\n\nbody\n", "сборка", "构建.md", "ab\n", "\nx.go", "17", "R100", "上.txt", "1", "}", "*", "}\nmain.go", "lib"}
	for i := range 100_000 {
		var in strings.Builder
		one := 0
		for range 1 + rng.Intn(12) {
			p := parts[rng.Intn(len(parts))]
			if one++; len(p) > 1 {
				one = 0
			}
			if one > 2 {
				break // three names of one character are the accepted limit
			}
			in.WriteString(p + "\x00")
		}
		if got := readAll(t, in.String()); got != in.String() {
			t.Fatalf("%d: %q became %q", i, in.String(), got)
		}
	}
}

func readAll(t *testing.T, in string) string {
	t.Helper()
	b, err := io.ReadAll(newUTF16Reader(strings.NewReader(in)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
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
	f.Add("wsl: a proxy", "FAIL: test 3\nok\n")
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

func BenchmarkUTF16Reader(b *testing.B) {
	for name, in := range map[string]string{
		"plain":   strings.Repeat("a line of usual output from some program\n", 100_000),
		"names":   strings.Repeat("internal/run/run.go\x00", 200_000),
		"NULs":    strings.Repeat("a\x00b\n", 1_000_000),
		"log-z":   strings.Repeat("fix: x\n\nbody\n\x00", 300_000),
		"utf16":   toUTF16(strings.Repeat("a line of usual output from wsl.exe\r\n", 50_000)),
		"tails":   strings.Repeat(toUTF16("wsl: a proxy")+"FAIL: test 3\nok\n", 50_000),
		"chinese": toUTF16(strings.Repeat("适用于 Linux 的上海子系统\r\n", 100_000)),
		"latin1":  strings.Repeat("a\x00a\x00\n\n"+strings.Repeat("\xe9\xe9\n", 6), 10_000),
	} {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(in)))
			for b.Loop() {
				_, _ = io.Copy(io.Discard, newUTF16Reader(strings.NewReader(in)))
			}
		})
	}
}
