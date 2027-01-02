// SPDX-License-Identifier: Apache-2.0

package search_test

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/search"
)

// What is found only with --hidden is in a place that the call without it names as left out.
func TestNothingIsLeftOutInSilence(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"a.md", ".env", ".ci/a.md", ".ci/x/a.md", ".ci/.more/b.md", "sub/a.md", "sub/.b.md", "sub/.ci/a.md", "sub/.ci/x/b.md"} {
		f = filepath.Join(dir, filepath.FromSlash(f))
		if err := errors.Join(os.MkdirAll(filepath.Dir(f), 0o755), os.WriteFile(f, []byte("word"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	whole := func(p string) string {
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		return filepath.ToSlash(filepath.Clean(p))
	}
	top, only := whole(""), 0
	for _, glob := range []string{"", "*.md", "!*.md", ".env", ".ci", "!.ci", ".ci/*.md", ".ci/**", "!.ci/*", "!.ci/**", "**/.ci/*", "x/*", "!**/x/**", "sub/**", "!sub/**", "sub/.ci/*", "!sub/.ci/**",
		top + "/.ci/*", "!" + top + "/.ci/**", "!" + top + "/sub/**"} {
		for _, first := range []string{".", "sub", dir} {
			for _, second := range []string{"", ".ci", dir + "/.ci", "sub/.ci", dir + "/sub/.ci", ".env", dir + "/sub/.b.md", ".ci/x"} {
				call := search.Options{Pattern: regexp.MustCompile("word"), Gate: gate.Free(false), MaxPerFile: 5, Width: 100, Paths: []string{first}}
				if second != "" {
					call.Paths = append(call.Paths, second)
				}
				if glob != "" {
					call.Globs = []string{glob}
				}
				some, err := search.Search(t.Context(), call)
				call.Walk.Hidden = true
				all, err2 := search.Search(t.Context(), call)
				if err := errors.Join(err, err2); err != nil {
					t.Fatal(err)
				}
				found := map[string]bool{}
				for _, f := range some.Files {
					found[whole(f.Path)] = true
				}
				for _, f := range all.Files {
					at := whole(f.Path)
					if found[at] {
						continue
					}
					only++
					if !slices.ContainsFunc(some.Hidden, func(h string) bool {
						return whole(h) == at || strings.HasSuffix(h, "/") && strings.HasPrefix(at, whole(h)+"/")
					}) {
						t.Errorf("kx search word %q -g %q does not tell of %s: %q", call.Paths, glob, f.Path, some.Hidden)
					}
				}
			}
		}
	}
	if only < 500 {
		t.Errorf("only %d files were left out: too few to tell", only)
	}
}
