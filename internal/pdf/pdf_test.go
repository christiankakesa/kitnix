// SPDX-License-Identifier: Apache-2.0

package pdf_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/pdf/pdftest"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func TestGolden(t *testing.T) {
	dir := t.TempDir()
	text, drawing := pdftest.Text("Hello"), "0 0 100 100 re f"
	info := `<< /Title (Loudness \(draft\)) /Author <FEFF004100640061> /Producer (kx test\007) >>`
	b, trailer := pdftest.Document([]pdftest.Page{
		{Content: text}, {Content: drawing}, {Content: drawing}, {Content: text, Extra: "/MediaBox [0 0 842 595]"}, {Content: drawing},
	}, info)
	all, allTrailer := pdftest.Document([]pdftest.Page{{Content: text}}, "")
	scan, scanTrailer := pdftest.Document([]pdftest.Page{{Content: drawing}, {Content: drawing}}, "")
	odd, oddTrailer := pdftest.Document([]pdftest.Page{{Content: text}, {Content: text}}, "")
	odd.Set(4, strings.Replace(odd.Get(4), "/FlateDecode", "/Unheard", 1))
	// Much longer to read than a tick of a slow clock, 16 ms.
	long, longTrailer := pdftest.Document([]pdftest.Page{{Content: strings.Repeat("0 0 m\n", 5_000_000)}}, "")
	var pages []pdftest.Page
	for i := range 60 {
		pages = append(pages, pdftest.Page{Content: []string{text, drawing}[i%2]})
	}
	many, manyTrailer := pdftest.Document(pages, "")
	huge, hugeTrailer := pdftest.Document([]pdftest.Page{{Content: text, Extra: "/MediaBox [0 0 1" + strings.Repeat("0", 400) + " 9]"}}, "")
	mixed := b.Classic(trailer)
	// Only the place of the content of page 1 is wrong, which shows late.
	misplaced := bytes.Replace(mixed, fmt.Appendf(nil, "%010d 00000 n", bytes.Index(mixed, []byte("4 0 obj"))), []byte("0000000003 00000 n"), 1)
	cut, _, found := bytes.Cut(mixed, []byte("8 0 obj"))
	if !found {
		t.Fatal("no object 8")
	}
	for name, data := range map[string][]byte{
		"mixed.pdf":     mixed,
		"text.pdf":      all.Packed(allTrailer),
		"scan.pdf":      scan.Classic(scanTrailer),
		"locked.pdf":    b.Classic(trailer + " /Encrypt << /Filter /Standard >>"),
		"packed.pdf":    b.Packed(trailer + " /Encrypt << /Filter /Standard >>"),
		"odd.pdf":       odd.Classic(oddTrailer),
		"cut.pdf":       cut,
		"broken.pdf":    mixed[:40],
		"misplaced.pdf": misplaced,
		"long.pdf":      long.Classic(longTrailer),
		"many.pdf":      many.Packed(manyTrailer),
		"huge.pdf":      huge.Classic(hugeTrailer),
		"note.txt":      []byte("Dear reader\n"),
		"text-only.pdf": []byte("\n\n%PDF-1.4\n1 0 obj\n"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "help", Args: []string{"help", "pdf"}},
		{Name: "info", Args: []string{"pdf", "info", "mixed.pdf"}},
		{Name: "info_json", Args: []string{"pdf", "info", "mixed.pdf", "--json"}},
		{Name: "info_text", Args: []string{"pdf", "info", "text.pdf"}},
		{Name: "info_scan", Args: []string{"pdf", "info", "scan.pdf"}},
		{Name: "info_encrypted", Args: []string{"pdf", "info", "locked.pdf"}},
		{Name: "info_encrypted_pages", Args: []string{"pdf", "info", "packed.pdf"}},
		{Name: "info_encrypted_json", Args: []string{"pdf", "info", "packed.pdf", "--json"}},
		{Name: "info_unreadable_page", Args: []string{"pdf", "info", "odd.pdf"}},
		{Name: "info_cut_off", Args: []string{"pdf", "info", "cut.pdf"}},
		{Name: "info_cut_off_json", Args: []string{"pdf", "info", "cut.pdf", "--json"}},
		{Name: "info_many", Args: []string{"pdf", "info", "many.pdf"}},
		{Name: "info_many_json", Args: []string{"pdf", "info", "many.pdf", "--json"}},
		{Name: "info_huge", Args: []string{"pdf", "info", "huge.pdf"}},
		{Name: "info_misplaced", Args: []string{"pdf", "info", "misplaced.pdf"}},
		{Name: "info_misplaced_json", Args: []string{"pdf", "info", "misplaced.pdf", "--json"}},
		{Name: "info_broken", Args: []string{"pdf", "info", "broken.pdf"}},
		{Name: "info_not_a_pdf", Args: []string{"pdf", "info", "note.txt"}},
		{Name: "info_missing", Args: []string{"pdf", "info", "gone.pdf"}},
		{Name: "info_timeout", Args: []string{"pdf", "info", "long.pdf", "--timeout", "1ns"}},
		{Name: "bad_action", Args: []string{"pdf", "merge", "mixed.pdf"}},
		{Name: "read", Args: []string{"read", "mixed.pdf"}},
		{Name: "read_starts_as_text", Args: []string{"read", "text-only.pdf"}},
		{Name: "img", Args: []string{"img", "info", "mixed.pdf"}},
		{Name: "img_lines_before", Args: []string{"img", "info", "text-only.pdf"}},
	}, nil)
}
