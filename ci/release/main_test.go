// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Every relative link and image of a packed page must be in the archive.
func TestArchiveLinks(t *testing.T) {
	root := filepath.Join("..", "..")
	docs, err := archiveDocs(root)
	if err != nil {
		t.Fatal(err)
	}
	link := regexp.MustCompile(`(?:\]\(|src="|srcset=")([^)\s#"]+)`)
	code := regexp.MustCompile("(?ms)^```.*?^```$") // Go has ]( too
	checked := 0
	for _, d := range docs {
		if !strings.HasSuffix(d, ".md") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(d)))
		if err != nil {
			t.Fatal(err)
		}
		page := strings.ReplaceAll(string(b), "\r\n", "\n")
		for _, m := range link.FindAllStringSubmatch(code.ReplaceAllString(page, ""), -1) {
			if strings.Contains(m[1], "://") || strings.HasPrefix(m[1], "mailto:") {
				continue
			}
			target := path.Join(path.Dir(d), m[1])
			inDir := func(n string) bool { return strings.HasPrefix(n, target+"/") }
			if !slices.Contains(docs, target) && !slices.ContainsFunc(docs, inDir) {
				t.Errorf("%s: %s is not in the archive", d, m[1])
			}
			checked++
		}
	}
	if checked < 20 {
		t.Errorf("only %d links checked", checked)
	}
}
