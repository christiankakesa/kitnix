// SPDX-License-Identifier: Apache-2.0

package symbols

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/testutil"
)

// grammarTags is the build tag of each tree-sitter language that is not named
// like the language.
var grammarTags = map[string]string{"csharp": "c_sharp"}

// ownGrammars are kept in this package, so no build tag selects them.
var ownGrammars = map[string]bool{"blood": true, "rattle": true}

// docNames is what the documentation calls each language.
var docNames = map[string]string{
	"blood": "Blood",
	"c":     "C", "cpp": "C++", "csharp": "C#", "go": "Go", "java": "Java", "javascript": "JavaScript", "php": "PHP",
	"python": "Python", "rattle": "Rattle", "ruby": "Ruby", "rust": "Rust", "tsx": "TypeScript", "typescript": "TypeScript", "zig": "Zig",
}

func readRepo(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(testutil.RepoRoot(), filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// The build tags are written once for make, once for CI and once for the
// linter: each list must be the languages in the code.
func TestGrammarTagLists(t *testing.T) {
	var want []string
	for lang := range tsLangs {
		if ownGrammars[lang] {
			continue
		}
		tag := grammarTags[lang]
		if tag == "" {
			tag = lang
		}
		want = append(want, tag)
	}
	slices.Sort(want)
	tag := regexp.MustCompile(`\bgrammar_subset_(\w+)`)
	for _, file := range []string{"Makefile", ".github/workflows/ci.yml", ".golangci.yml"} {
		var got []string
		for _, m := range tag.FindAllStringSubmatch(readRepo(t, file), -1) {
			got = append(got, m[1])
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s has the tags\n%v, want\n%v", file, got, want)
		}
	}
}

// The languages in docs/commands/files.md are those kx symbols reads.
func TestDocumentedLanguages(t *testing.T) {
	var want []string
	for _, lang := range languages() {
		name := docNames[lang]
		if name == "" {
			t.Fatalf("give %q a name in docNames, and add it to docs/commands/files.md", lang)
		}
		want = append(want, name)
	}
	slices.Sort(want)
	want = slices.Compact(want)

	m := regexp.MustCompile(`Languages: ([^.]+)\.`).FindStringSubmatch(readRepo(t, "docs/commands/files.md"))
	if m == nil {
		t.Fatal("no list of languages in docs/commands/files.md")
	}
	got := regexp.MustCompile(`,\s+|\s+and\s+`).Split(m[1], -1)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("docs/commands/files.md names\n%v, want\n%v", got, want)
	}
}
