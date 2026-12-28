// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/mcpserver"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// docPages returns the text of every Markdown page of the repository's
// documentation, by path.
func docPages(t *testing.T) map[string]string {
	t.Helper()
	root := testutil.RepoRoot()
	files, err := filepath.Glob(filepath.Join(root, "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(filepath.Join(root, "docs"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, ".md") {
			files = append(files, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{}
	for _, f := range files {
		if strings.HasSuffix(f, ".local.md") {
			continue // private notes, not in git
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		pages[f] = strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	if len(pages) < 10 {
		t.Fatalf("only %d pages found", len(pages))
	}
	return pages
}

// prose returns a page without its fenced blocks, and the lines of its sh and
// console blocks.
func prose(page string) (text string, commands []string) {
	var b strings.Builder
	fence, open := "", false
	for l := range strings.Lines(page) {
		l = strings.TrimRight(l, "\n")
		if lang, ok := strings.CutPrefix(strings.TrimSpace(l), "```"); ok {
			open = !open
			fence = lang
			continue
		}
		switch {
		case !open:
			b.WriteString(l + "\n")
		case fence == "sh":
			commands = append(commands, l)
		case fence == "console":
			if c, ok := strings.CutPrefix(l, "$ "); ok {
				commands = append(commands, c)
			}
		}
	}
	return b.String(), commands
}

// anchor is the id GitHub gives a heading.
func anchor(heading string) string {
	s := strings.ToLower(strings.TrimSpace(strings.TrimLeft(heading, "#")))
	s = regexp.MustCompile(`[^\p{L}\p{N} _-]`).ReplaceAllString(s, "")
	return strings.ReplaceAll(s, " ", "-")
}

func TestDocLinks(t *testing.T) {
	pages := docPages(t)
	anchors := map[string]map[string]bool{}
	for f, page := range pages {
		anchors[f] = map[string]bool{}
		text, _ := prose(page)
		for l := range strings.Lines(text) {
			if strings.HasPrefix(l, "#") {
				anchors[f][anchor(l)] = true
			}
		}
	}
	link := regexp.MustCompile(`\]\(([^)\s]+)\)`)
	for f, page := range pages {
		text, _ := prose(page)
		for _, m := range link.FindAllStringSubmatch(text, -1) {
			if strings.Contains(m[1], "://") || strings.HasPrefix(m[1], "mailto:") {
				continue
			}
			path, frag, _ := strings.Cut(m[1], "#")
			target := f
			if path != "" {
				target = filepath.Join(filepath.Dir(f), filepath.FromSlash(path))
				if _, err := os.Stat(target); err != nil {
					t.Errorf("%s: dead link %s", f, m[1])
					continue
				}
			}
			if frag != "" && !anchors[target][frag] {
				t.Errorf("%s: no heading for %s", f, m[1])
			}
		}
	}
}

// Every kx command shown in the documentation must exist and parse. Decision
// records are left out: they name commands that are not built yet.
func TestDocCommands(t *testing.T) {
	reg := app.Registry()
	inline := regexp.MustCompile("`kx ([a-z][a-z-]*)[ `]")
	parsed := 0
	for f, page := range docPages(t) {
		if filepath.Base(filepath.Dir(f)) == "adrs" {
			continue
		}
		text, commands := prose(page)
		for _, m := range inline.FindAllStringSubmatch(text, -1) {
			if reg.Get(m[1]) == nil && m[1] != "help" && m[1] != "version" {
				t.Errorf("%s: no command kx %s", f, m[1])
			}
		}
		for _, l := range commands {
			l, _, _ = strings.Cut(l, "  #")
			l, _, _ = strings.Cut(l, " <<'EOF'")
			l = strings.TrimSpace(l)
			words := strings.Fields(l)
			if len(words) < 2 || words[0] != "kx" || words[1] == "help" || strings.HasPrefix(words[1], "-") {
				continue
			}
			c := reg.Get(words[1])
			if c == nil {
				t.Errorf("%s: no such command: %s", f, l)
				continue
			}
			if _, ok := mcpserver.ExampleCall(c, l); !ok {
				t.Errorf("%s: does not parse: %s", f, l)
			}
			parsed++
		}
	}
	if parsed < 40 {
		t.Errorf("only %d commands checked", parsed)
	}
}

// The instruction files differ only in their opening lines, which name the
// agent; a rule changed in one must change in all.
func TestAgentFilesMatch(t *testing.T) {
	const start = "This project uses **kx**"
	var want string
	for _, name := range []string{"AGENTS.md", "CLAUDE.md", "GEMINI.md"} {
		b, err := os.ReadFile(filepath.Join(testutil.RepoRoot(), "docs", "agents", name))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(b), "\r\n", "\n") // as git has it, also on Windows
		// Every session of an agent pays for this text. What an agent needs to
		// know about one command belongs in kx help.
		if len(text) > 3500 {
			t.Errorf("%s: %d bytes, want at most 3500", name, len(text))
		}
		_, body, ok := strings.Cut(text, start)
		switch {
		case !ok:
			t.Errorf("%s: no line with %q", name, start)
		case want == "":
			want = body
		case body != want:
			t.Errorf("%s: its rules differ from AGENTS.md", name)
		}
	}
}
