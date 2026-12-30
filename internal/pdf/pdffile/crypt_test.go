// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // see crypt.go
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/pdf/pdftest"
)

// The files in testdata/encrypted are one small document, encrypted by qpdf
// 11.9 in all the ways it has, so that kx is not tested against its own idea of
// the format. The name has the revision; in those with "packed", the objects are
// in object streams. For example:
//
//	qpdf --static-id --static-aes-iv --encrypt "" own 256 --extract=n -- sample.pdf r6.pdf
func encrypted(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "encrypted", name+".pdf"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// seen is what can be read of a file, in one line.
func seen(ctx context.Context, data []byte) string {
	f, err := Open(ctx, data)
	if err != nil {
		return err.Error()
	}
	about, err := f.About(ctx)
	if err != nil {
		return err.Error()
	}
	s := fmt.Sprintf("%q %q", about.Title, about.Author)
	for _, p := range f.Pages {
		text, err := f.PageText(ctx, p)
		if err != nil {
			return err.Error()
		}
		s += fmt.Sprintf(" %q", text.Lines)
		if text.Broken {
			s += "?"
		}
	}
	for _, v := range []struct {
		is   bool
		word string
	}{{f.Encrypted, "encrypted"}, {!f.MayCopy(), "no copy"}, {f.Rebuilt, "rebuilt"}, {f.Damaged, "damaged"}, {!f.PagesKnown(), "pages unknown"}} {
		if v.is {
			s += ", " + v.word
		}
	}
	if f.Locked != nil {
		s += ": " + f.Locked.Error()
	}
	return s
}

const sealed = `"Sealed (draft)" "Ada" ["Loudness is (nearly) constant" "" "Ada"] []`

func TestEncrypted(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"r2":          sealed + ", encrypted",
		"r3":          sealed + ", encrypted",
		"r3-packed":   sealed + ", encrypted",
		"r4-rc4":      sealed + ", encrypted",
		"r4-aes":      sealed + ", encrypted, no copy",
		"r5":          sealed + ", encrypted",
		"r6":          sealed + ", encrypted, no copy",
		"r6-packed":   sealed + ", encrypted",
		"r6-owner":    sealed + ", encrypted", // only the password of the owner is empty
		"password-r3": `"" "" []? []?, encrypted: it needs a password`,
		"password-r6": `"" "", encrypted, pages unknown: it needs a password`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := encrypted(t, name)
			if got := seen(t.Context(), data); got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
			// The table is lost, and what the key is made of must be found.
			first, rest, _ := strings.Cut(want, ", encrypted")
			want := first + ", encrypted" + strings.Replace(rest, ", pages", ", rebuilt, pages", 1)
			if !strings.Contains(want, "rebuilt") {
				a, b, found := strings.Cut(want, ": ")
				if want = a + ", rebuilt"; found {
					want += ": " + b
				}
			}
			if got := seen(t.Context(), bytes.ReplaceAll(data, []byte("startxref"), []byte("startxxxx"))); got != want {
				t.Errorf("without a table: got  %s\nwant %s", got, want)
			}
		})
	}
}

// settings are the dictionary that says how a file is encrypted, and its ID.
func settings(t *testing.T, name string) (dictionary, id string) {
	t.Helper()
	data := string(encrypted(t, name))
	at := strings.Index(data, "/Filter /Standard")
	from := strings.LastIndex(data[:at], " 0 obj") + len(" 0 obj")
	dictionary, _, _ = strings.Cut(data[from:], "endobj")
	_, id, _ = strings.Cut(data, "/ID ")
	id, _, _ = strings.Cut(id, "]")
	return strings.TrimSpace(dictionary), "/ID " + id + "]"
}

func TestEncryptionSettings(t *testing.T) {
	t.Parallel()
	const hello = `["Hello"]`
	for _, tt := range []struct {
		name, from string // the file with the settings
		old, now   string // a change to them
		stream     string // more for the dictionary of the content, which is not encrypted
		want       string
	}{
		{"content_that_says_it_is_not_encrypted", "r4-aes", "", "", "/Filter /Crypt", hello},
		{"the_same_by_name", "r6", "", "", "/Filter [/Crypt] /DecodeParms [<< /Name /Identity >>]", hello},
		{"a_way_that_is_not_there", "r6", "", "", "/Filter /Crypt /DecodeParms << /Name /Other >>", "[]?"},
		{"only_attached_files", "password-r6", "/StmF /StdCF /StrF /StdCF", "/EFF /StdCF", "", hello},
		{"content_with_a_key_that_nobody_has", "password-r6", "/StmF /StdCF /StrF /StdCF", "/EFF /StdCF", "/Filter /Crypt /DecodeParms << /Name /StdCF >>", "[]?"},
		{"content_that_is_not_encrypted_after_all", "r4-aes", "", "", "", "[]?"},
		{"certificate", "r3", "/Standard", "/Adobe.PubSec", "", `[]?: encryption by "Adobe.PubSec" is not supported`},
		{"old_unknown_version", "r3", "/V 2", "/V 3", "", "[]?: encryption version 3 is not supported"},
		{"new_revision", "r6", "/R 6", "/R 7", "", "[]?: encryption version 5, revision 7 is not supported"},
		{"new_method", "r6", "/AESV3", "/AESV4", "", `[]?: encryption method "AESV4" is not supported`},
		{"method_of_another_version", "r6", "/AESV3", "/V2", "", `[]?: encryption method "V2" is not supported`},
		{"no_methods", "r6", "/CF ", "/XX ", "", `[]?: encryption method "" is not supported`},
		{"short_check", "r3", "/U <", "/U <00> /X <", "", "[]?: it needs a password"},
		{"short_check_of_a_new_file", "r6", "/U <", "/U <00> /X <", "", "[]?: it needs a password"},
		{"short_key", "r6", "/UE <", "/UE <00> /X <", "", "[]?: it needs a password"},
		// The key fits all the same.
		{"length_in_bytes", "r3", "/Length 128", "/Length 16", "/Filter /Crypt", hello},
		{"wrong_length", "r3", "/Length 128", "/Length 64", "/Filter /Crypt", hello},
		{"impossible_length", "r3", "/Length 128", "/Length -7", "/Filter /Crypt", hello},
		{"no_length", "r4-rc4", "/Length 128", "", "/Filter /Crypt", hello},
		{"long_name", "r3", "/Standard", "/" + strings.Repeat("a", 5000), "", `[]?: encryption by "` + strings.Repeat("a", 40) + `…" is not supported`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d, id := settings(t, tt.from)
			if tt.old != "" {
				changed := strings.Replace(d, tt.old, tt.now, 1)
				if changed == d {
					t.Fatalf("no %q in %s", tt.old, d)
				}
				d = changed
			}
			b := &pdftest.Builder{}
			b.Add("<< /Type /Catalog /Pages 2 0 R >>")
			b.Add("<< /Type /Pages /Count 1 /Kids [3 0 R] /MediaBox [0 0 595 842] >>")
			b.Add("<< /Type /Page /Contents 4 0 R /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >> >>")
			b.Stream(tt.stream, pdftest.Text("Hello"))
			got := seen(t.Context(), b.Classic("/Root 1 0 R "+id+" /Encrypt "+d))
			if tt.want != hello && !strings.Contains(tt.want, ":") {
				got = strings.TrimSuffix(got, ", damaged")
			}
			got = strings.Replace(strings.Replace(got, ", no copy", "", 1), ", encrypted", "", 1)
			if want := `"" "" ` + tt.want; got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

// Damaged content never gives another text without a word about it.
func TestDamagedEncryptedContent(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"r3", "r4-aes", "r6"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := encrypted(t, name)
			good, noticed := seen(t.Context(), data), 0
			i := bytes.Index(data, []byte("/FlateDecode"))
			from := i + bytes.Index(data[i:], []byte("stream\n")) + len("stream\n")
			end := from + bytes.Index(data[from:], []byte("endstream"))
			for i := from; i < end; i++ {
				c := bytes.Clone(data)
				c[i] ^= 0x55
				got := seen(t.Context(), c)
				if got != good && !strings.Contains(got, "?") && !strings.Contains(got, "damaged") {
					t.Errorf("byte %d: %s", i-from, got)
				}
				if got != good {
					noticed++
				}
			}
			if noticed == 0 {
				t.Error("no byte makes a difference")
			}
		})
	}
}

// The key of an object is made of its number and its generation, which is not 0
// in some files that were changed.
func TestGeneration(t *testing.T) {
	t.Parallel()
	data := encrypted(t, "r3")
	f, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := f.Pages[0].dict["Contents"].(ref)
	s, _ := f.resolve(t.Context(), c).(*stream)
	if s == nil || !s.sealed {
		t.Fatalf("no encrypted content: %v", c)
	}
	open, _ := decrypt(rc4Each, f.keys.key(rc4Each, c), s.data)
	again, _ := decrypt(rc4Each, f.keys.key(rc4Each, ref{c.num, 258}), open) // RC4 is its own reverse
	data = bytes.Replace(data, s.data, again, 1)
	header := fmt.Sprintf("\n%d 0 obj", c.num)
	data = bytes.Replace(data, []byte(header), fmt.Appendf(nil, "\n%d 258 obj", c.num), 1)
	if got, want := seen(t.Context(), data), sealed+", encrypted, rebuilt"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestDecryptAES(t *testing.T) {
	t.Parallel()
	for n := range 70 {
		out, whole := decrypt(aesWhole, make([]byte, 32), make([]byte, n))
		if empty := n == 0 || n == 16; whole != empty || len(out) > n { // 16 bytes are a start value alone
			t.Errorf("%d bytes: %d, %v", n, len(out), whole)
		}
	}
}

// Around the dictionary that says how a file is encrypted.
func TestEncryptionDictionary(t *testing.T) {
	t.Parallel()
	page := []pdftest.Page{{Content: pdftest.Text("Hello")}}
	b, trailer := pdftest.Document(page, "")
	loop, loopTrailer := pdftest.Document(page, "")
	n := loop.Reserve()
	loop.Set(n, fmt.Sprintf("%d 0 R", n))
	null, nullTrailer := pdftest.Document(page, "")
	n0 := null.Reserve()
	cut := func(name string) []byte { // without what comes after the objects
		data := encrypted(t, name)
		return data[:bytes.LastIndex(data, []byte("endobj"))+len("endobj")]
	}
	for _, tt := range []struct {
		name string
		data []byte
		want string
		kind error
	}{
		{"not_there", b.Classic(trailer + " /Encrypt 99 0 R"), `"" "" ["Hello"]`, nil},
		{"null", null.Classic(fmt.Sprintf("%s /Encrypt %d 0 R", nullTrailer, n0)), `"" "" ["Hello"]`, nil},
		{"loop", loop.Classic(fmt.Sprintf("%s /Encrypt %d 0 R", loopTrailer, n)), `"" "" []?, encrypted: the part that says how cannot be read`, ErrDamaged},
		{"number", b.Classic(trailer + " /Encrypt 7"), `"" "" []?, encrypted: the part that says how cannot be read`, ErrDamaged},
		{"cut_off", cut("r3"), `"" "" []? []?, encrypted, rebuilt: it needs a password, or a part of it is missing`, ErrDamaged},
		{"cut_off_and_packed", cut("password-r6"), `"" "", encrypted, rebuilt, pages unknown: it needs a password`, ErrPassword},
		{"cut_off_but_the_key_is_there", cut("r6"), `"" "" ["Loudness is (nearly) constant" "" "Ada"] [], encrypted, no copy, rebuilt`, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := seen(t.Context(), tt.data); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
			if f, err := Open(t.Context(), tt.data); err != nil || !errors.Is(f.Locked, tt.kind) {
				t.Errorf("%v, want %v", f.Locked, tt.kind)
			}
		})
	}
}

// What is signed is not encrypted: it has the signature, which came later.
func TestSignatureIsNotEncrypted(t *testing.T) {
	t.Parallel()
	f := &File{keys: &keys{file: make([]byte, 16), texts: aesEach}}
	signed := f.decryptTexts(t.Context(), dict{"Contents": text("sign"), "ByteRange": array{}}, ref{}).(dict)
	if string(signed["Contents"].(text)) != "sign" || f.Damaged {
		t.Errorf("%v, damaged: %v", signed, f.Damaged)
	}
	if f.decryptTexts(t.Context(), dict{"Contents": text("note")}, ref{}); !f.Damaged {
		t.Error("another text that is too short is not noticed")
	}
}

func TestDecryptionStops(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f := &File{keys: &keys{file: make([]byte, 16), texts: rc4Each}}
	many := make(array, 10*checkAt)
	for i := range many {
		many[i] = text("a")
	}
	f.decryptTexts(ctx, many, ref{})
	if last := many[len(many)-1]; f.stop == nil || last != nil && string(last.(text)) != "a" {
		t.Errorf("went on to the end: %v, %q", f.stop, last)
	}
}

// Whatever the settings say, there is an answer, and no panic.
func FuzzKeys(f *testing.F) {
	f.Add(make([]byte, 48), make([]byte, 48), make([]byte, 32), []byte("id"), uint32(4), []byte("0123456789abcdef0123456789abcdef"))
	f.Fuzz(func(t *testing.T, owner, user, sealed, id []byte, flags uint32, data []byte) {
		for revision := int64(2); revision <= 4; revision++ {
			for size := 5; size <= 16; size++ {
				oldKey(owner, user, id, flags, revision, size, flags&1 == 0)
			}
		}
		newKey(owner, user, sealed, sealed, 5)
		newKey(owner, user, sealed, sealed, 6)
		for _, size := range []int{5, 16, 32} {
			k := &keys{file: make([]byte, size)}
			ways := []method{plain, rc4Each, aesEach}
			if size == 32 {
				ways = append(ways, aesWhole)
			}
			for _, m := range ways {
				if out, _ := decrypt(m, k.key(m, ref{len(id), int(flags >> 1)}), data); len(out) > len(data) {
					t.Errorf("%d bytes of %d", len(out), len(data))
				}
			}
		}
	})
}

// A key of 5 bytes that fits, in a file that asks for AES.
func TestShortKeyForAES(t *testing.T) {
	t.Parallel()
	owner, id := make([]byte, 32), []byte("id")
	const flags = 4
	// The check of a key of that length, as findKeys makes it for revision 4.
	key := md5.Sum(slices.Concat(padding, owner, []byte{flags, 0, 0, 0}, id))
	for range 50 {
		key = md5.Sum(key[:5])
	}
	sum := md5.Sum(slices.Concat(padding, id))
	check := sum[:]
	for i := range 20 {
		turn := bytes.Clone(key[:5])
		for j := range turn {
			turn[j] ^= byte(i)
		}
		check = rc4Of(turn, check)
	}
	if oldKey(owner, append(check, make([]byte, 16)...), id, flags, 4, 5, true) == nil {
		t.Fatal("the key does not fit")
	}
	b, trailer := pdftest.Document([]pdftest.Page{{Content: pdftest.Text("Hello")}}, "<< /Title (Hello) >>")
	got := seen(t.Context(), b.Classic(fmt.Sprintf("%s /ID [<%x>] /Encrypt << /Filter /Standard /V 4 /R 4 /Length 40 /P %d /O <%x> /U <%x%032d> /CF << /A << /CFM /AESV2 >> >> /StmF /A /StrF /A >>",
		trailer, id, flags, owner, check, 0)))
	if want := `"" "" []?, encrypted, no copy, damaged`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
