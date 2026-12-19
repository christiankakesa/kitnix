// SPDX-License-Identifier: Apache-2.0

package tree_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kx/internal/app"
	"github.com/christiankakesa/kx/internal/testutil"
)

func TestGolden(t *testing.T) {
	dir := testutil.Sample(t)
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "default", Args: []string{"tree"}},
		{Name: "depth1", Args: []string{"tree", "--depth", "1"}},
		{Name: "deep", Args: []string{"tree", "-d", "5"}},
		{Name: "dirs", Args: []string{"tree", "--dirs", "-d", "5"}},
		{Name: "subdir", Args: []string{"tree", "util"}},
		{Name: "max_entries", Args: []string{"tree", "--max-entries", "3", "-d", "1"}},
		{Name: "hidden_noignore", Args: []string{"tree", "--hidden", "--no-ignore", "-d", "1"}},
		{Name: "paged", Args: []string{"tree", "--limit", "4"}},
		{Name: "file", Args: []string{"tree", "main.go"}},
		{Name: "missing", Args: []string{"tree", "nope"}},
		{Name: "json", Args: []string{"tree", "util", "--json", "-d", "1"}},
	}, nil)
}

// Version control directories are never walked, and the output must say so,
// with --hidden too.
func TestVCSReported(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{".svn", "src/.svn", "src/.git"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"tree"}, {"tree", "--hidden"}, {"tree", "--limit", "1"}} {
		out := testutil.Exec(t, app.Registry(), dir, args...)
		if want := "not shown: .git, .svn (in 2 directories)\n"; !strings.Contains(out.Stdout, want) {
			t.Errorf("%v: no %q in:\n%s", args, want, out.Stdout)
		}
	}
	if out := testutil.Exec(t, app.Registry(), dir, "tree", "--json"); !strings.Contains(out.Stdout, `"vcs_skipped":{".git":1,".svn":2}`) {
		t.Errorf("--json does not report them: %s", out.Stdout)
	}
}
