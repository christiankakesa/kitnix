// SPDX-License-Identifier: Apache-2.0

package read_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

const guide = "---\ntitle: x\n# not a heading\n---\n# Guide\n\nIntro\n\n" +
	"## Step 3: build ##\n\n```sh\n# Step 3 in code\nmake\n```\n\n### Details\n\nmore\n\n" +
	"## Step 30\n\nthirty\n\nOld style\n---------\n\n- item\n---\n\n## Notes\n\none\n\n# Other\n\n## Notes\n\ntwo\n"

func TestSection(t *testing.T) {
	dir := testutil.Sample(t)
	if err := os.WriteFile(filepath.Join(dir, "guide.md"), []byte(guide), 0o644); err != nil {
		t.Fatal(err)
	}
	sec := func(s string, more ...string) []string {
		return append([]string{"read", "guide.md", "--section", s}, more...)
	}
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "section", Args: sec("step 3")},
		{Name: "section_level", Args: sec("### Details")},
		{Name: "section_underlined", Args: sec("old style")},
		{Name: "section_limit", Args: sec("Guide", "--limit", "4")},
		{Name: "section_last", Args: sec("Other")},
		{Name: "section_ambiguous", Args: sec("Notes")},
		{Name: "section_none", Args: sec("Step 4")},
		{Name: "section_none_json", Args: sec("Step 4", "--limit", "2", "--json")},
		{Name: "section_not_markdown", Args: []string{"read", "main.go", "--section", "x"}},
		{Name: "section_lines", Args: sec("Notes", "--lines", "1:2")},
		{Name: "section_two_files", Args: []string{"read", "guide.md", "main.go", "--section", "x"}},
		{Name: "section_missing_file", Args: []string{"read", "nope.md", "--section", "x"}},
	}, nil)
}
