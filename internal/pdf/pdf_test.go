// SPDX-License-Identifier: Apache-2.0

package pdf_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/pdf/pdftest"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// reportPages has text, a page without any, letters that nobody knows, and text
// outside of the page.
func reportPages() []pdftest.Page {
	const start = "BT /F1 12 Tf 14 TL 72 720 Td "
	return []pdftest.Page{
		{Content: start + "(Loudness of a radio pro-) Tj T* (gramme) Tj 0 -28 Td (The loudness was measured) Tj T* (twice, on two days.) Tj ET"},
		{Content: "0 0 100 100 re f"},
		{Content: start + `(Results) Tj 0 -28 Td (Day 1) Tj 100 0 Td (-23.1 LUFS) Tj -100 -14 Td (Day 2) Tj 100 0 Td (-22.8 LUFS) Tj -100 -14 Td [(It) 0 (\220s) -280 (louder.)] TJ ET`,
			Extra: "/Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding << /Differences [144 /quoteright] >> >> >> >>"},
		{Content: start + "(Formula: ) Tj <0102> Tj 700 0 Td (far away) Tj ET"},
		{Content: start + "(End) Tj ET"},
	}
}

// Another program sets how much memory the work on one file may take.
func TestMemoryOfTheProgram(t *testing.T) {
	doc, trailer := pdftest.Document([]pdftest.Page{{Content: strings.Repeat("0 0 m\n", 5_000_000)}}, "")
	file := filepath.Join(t.TempDir(), "long.pdf")
	if err := os.WriteFile(file, doc.Classic(trailer), 0o600); err != nil {
		t.Fatal(err)
	}
	runtime.GC() // what the test left counts until then
	o := core.Exec(t.Context(), app.Registry(), []string{"pdf", "info", file}, core.Env{MaxMemory: 1 << 20})
	if o.Code != core.ExitLimit || !strings.Contains(o.Stderr, "takes over 1.0 MB of memory") {
		t.Errorf("exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
}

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
	report, reportTrailer := pdftest.Document(reportPages(), "")
	form, formTrailer := pdftest.Document([]pdftest.Page{{
		Content: "BT /F1 12 Tf 72 720 Td (Name:) Tj /F2 12 Tf 0 -20 Td (ab) Tj ET",
		Extra: `/Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> /F2 << /Type /Font /Subtype /Type1 /BaseFont /Odd /FontDescriptor << /Flags 4 >> >> >> >>
			/Annots [<< /Subtype /Widget /FT /Tx /V (Ada) /Rect [120 700 300 730] >> << /Subtype /Text /Contents (Why?) /Rect [9 9 20 20] >>]`,
	}}, "")
	crowd, crowdTrailer := pdftest.Document([]pdftest.Page{{Content: "BT /F1 12 Tf 72 720 Td 0 Tz (" + strings.Repeat("a", 2_100_000) + ") Tj ET"}}, "")
	mixed := b.Classic(trailer)
	// Only the place of the content of page 1 is wrong, which shows late.
	misplaced := bytes.Replace(mixed, fmt.Appendf(nil, "%010d 00000 n", bytes.Index(mixed, []byte("4 0 obj"))), []byte("0000000003 00000 n"), 1)
	cut, _, found := bytes.Cut(mixed, []byte("8 0 obj"))
	if !found {
		t.Fatal("no object 8")
	}
	encrypted := func(name string) []byte { // see TestEncrypted
		data, err := os.ReadFile(filepath.Join("pdffile", "testdata", "encrypted", name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for name, data := range map[string][]byte{
		"sealed.pdf":    encrypted("r6.pdf"),
		"password.pdf":  encrypted("password-r6.pdf"),
		"mixed.pdf":     mixed,
		"report.pdf":    report.Packed(reportTrailer),
		"form.pdf":      form.Classic(formTrailer),
		"crowd.pdf":     crowd.Classic(crowdTrailer),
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
		{Name: "info_no_password", Args: []string{"pdf", "info", "sealed.pdf"}},
		{Name: "info_no_password_json", Args: []string{"pdf", "info", "sealed.pdf", "--json"}},
		{Name: "info_password", Args: []string{"pdf", "info", "password.pdf"}},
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
		{Name: "text", Args: []string{"pdf", "text", "report.pdf"}},
		{Name: "text_json", Args: []string{"pdf", "text", "report.pdf", "--json"}},
		{Name: "text_pages", Args: []string{"pdf", "text", "report.pdf", "--pages", "2,4:"}},
		{Name: "text_last_page", Args: []string{"pdf", "text", "report.pdf", "--pages", "-1:"}},
		{Name: "text_first_part", Args: []string{"pdf", "text", "report.pdf", "--limit", "5"}},
		{Name: "text_next_part", Args: []string{"pdf", "text", "report.pdf", "--limit", "5", "--offset", "5"}},
		{Name: "text_last_part", Args: []string{"pdf", "text", "report.pdf", "--offset", "10"}},
		{Name: "text_find", Args: []string{"pdf", "text", "report.pdf", "--find", "(?i)loudness"}},
		{Name: "text_find_over_a_line_end", Args: []string{"pdf", "text", "report.pdf", "--find", "measured twice|programme", "-C", "0"}},
		{Name: "text_find_on_a_page", Args: []string{"pdf", "text", "report.pdf", "--pages", "1", "--find", "measured twice", "-C", "0"}},
		{Name: "text_find_json", Args: []string{"pdf", "text", "report.pdf", "--find", "twice", "-C", "1", "--json"}},
		{Name: "text_find_none", Args: []string{"pdf", "text", "report.pdf", "--find", "quiet"}},
		{Name: "text_find_over_more_lines", Args: []string{"pdf", "text", "report.pdf", "--find", "gramme.*twice"}},
		{Name: "text_form", Args: []string{"pdf", "text", "form.pdf"}},
		{Name: "text_form_json", Args: []string{"pdf", "text", "form.pdf", "--json"}},
		{Name: "text_too_much", Args: []string{"pdf", "text", "crowd.pdf"}},
		{Name: "text_find_typeset", Args: []string{"pdf", "text", "report.pdf", "--find", "It's"}},
		{Name: "text_none", Args: []string{"pdf", "text", "scan.pdf"}},
		{Name: "text_none_json", Args: []string{"pdf", "text", "scan.pdf", "--json"}},
		{Name: "text_encrypted", Args: []string{"pdf", "text", "locked.pdf"}},
		{Name: "text_no_password", Args: []string{"pdf", "text", "sealed.pdf"}},
		{Name: "text_password", Args: []string{"pdf", "text", "password.pdf"}},
		{Name: "text_unreadable_page", Args: []string{"pdf", "text", "odd.pdf"}},
		{Name: "text_cut_off", Args: []string{"pdf", "text", "cut.pdf"}},
		{Name: "text_not_a_pdf", Args: []string{"pdf", "text", "note.txt"}},
		{Name: "text_timeout", Args: []string{"pdf", "text", "long.pdf", "--timeout", "1ns"}},
		{Name: "text_no_such_page", Args: []string{"pdf", "text", "report.pdf", "--pages", "9:12"}},
		{Name: "text_bad_pages", Args: []string{"pdf", "text", "report.pdf", "--pages", "3-5"}},
		{Name: "text_bad_find", Args: []string{"pdf", "text", "report.pdf", "--find", "("}},
		{Name: "text_context_alone", Args: []string{"pdf", "text", "report.pdf", "-C", "1"}},
		{Name: "info_with_a_flag_of_text", Args: []string{"pdf", "info", "report.pdf", "--find", "x"}},
		{Name: "bad_action", Args: []string{"pdf", "merge", "mixed.pdf"}},
		{Name: "read", Args: []string{"read", "mixed.pdf"}},
		{Name: "read_starts_as_text", Args: []string{"read", "text-only.pdf"}},
		{Name: "img", Args: []string{"img", "info", "mixed.pdf"}},
		{Name: "img_lines_before", Args: []string{"img", "info", "text-only.pdf"}},
	}, nil)
}
