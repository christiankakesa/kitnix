// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"strings"
	"testing"
)

func TestGlyphListTerms(t *testing.T) {
	list, err := os.ReadFile("../../internal/pdf/pdffile/glyphs/glyphlist.txt")
	if err != nil {
		t.Fatal(err)
	}
	terms, err := glyphListTerms(list)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Copyright 2002-2019 Adobe", "\nRedistributions in binary form", "POSSIBILITY OF SUCH DAMAGE.\n"} {
		if !strings.Contains(terms, want) {
			t.Errorf("no %q in\n%s", want, terms)
		}
	}
	if strings.Contains(terms, "#") || strings.Contains(terms, "Format:") {
		t.Errorf("more than the terms:\n%s", terms)
	}
	// The notice has them once for both lists.
	list, err = os.ReadFile("../../internal/pdf/pdffile/glyphs/zapfdingbats.txt")
	if err != nil {
		t.Fatal(err)
	}
	if other, err := glyphListTerms(list); err != nil || other != terms {
		t.Errorf("the terms of the other list are not the same (%v):\n%s", err, other)
	}
	if _, err := glyphListTerms([]byte("# ---\n# Copyright\nA;0041\n")); err == nil {
		t.Error("a list without the end of its license is accepted")
	}
}
