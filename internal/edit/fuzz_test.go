// SPDX-License-Identifier: Apache-2.0

package edit

import (
	"strings"
	"testing"
)

func FuzzParsePatch(f *testing.F) {
	f.Add("@@@ file a\n@@@ old all\nx\n@@@ new\ny\n@@@ create b\nz\n", "")
	f.Add("\ufeff@@@ old\r\nx\r\n@@@ new\r\n", "a.txt")
	f.Fuzz(func(t *testing.T, raw, file string) {
		if !isPatch(raw) {
			return
		}
		sections, err := parsePatch(raw, file)
		if err == nil && len(sections) == 0 {
			t.Error("neither a section nor an error")
		}
	})
}

// An edit that is accepted changes that text and nothing else.
func FuzzApply(f *testing.F) {
	f.Add("a\nb\nc\n", "b", "x\ny")
	f.Add("a\r\nb\r\n", "a\nb", "c")
	f.Fuzz(func(t *testing.T, content, old, repl string) {
		out, changes, err := Apply("f", content, []Edit{{Old: old, New: repl}})
		if err != nil {
			return
		}
		if len(changes) != 1 || changes[0].Count != 1 {
			t.Fatalf("changes: %+v", changes)
		}
		if strings.Contains(old+repl, "\r") || strings.HasPrefix(old, "\n") || !strings.Contains(content, old) {
			return
		}
		if allCRLF(content) { // the new lines end like the others
			content, out = strings.ReplaceAll(content, "\r\n", "\n"), strings.ReplaceAll(out, "\r\n", "\n")
		}
		if want := strings.Replace(content, old, repl, 1); out != want {
			t.Errorf("%q, want %q", out, want)
		}
	})
}
