// SPDX-License-Identifier: Apache-2.0

package core

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// maxNear bounds the suggestions for a missing path.
const maxNear = 3

// nearPaths suggests existing entries of the same directory whose name is
// close to the missing one: another case, another or a longer extension
// (Makefile, Makefile.in), or a small typo. display is the path as the user
// wrote it, osPath the one that was opened; the suggestions keep display's form.
// list gives the names in the folder.
func nearPaths(display, osPath string, list func() []string) []string {
	base := filepath.Base(osPath)
	if osPath == "" || !strings.HasSuffix(display, base) {
		return nil
	}
	type cand struct {
		name string
		rank int
	}
	var cands []cand
	for _, name := range list() {
		if rank, ok := nearRank(base, name); ok {
			cands = append(cands, cand{name, rank})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].rank < cands[j].rank })
	var out []string
	for _, c := range cands[:min(len(cands), maxNear)] {
		out = append(out, Quote(strings.TrimSuffix(display, base)+c.name))
	}
	return out
}

// namesIn lists a folder that no gate was asked for: that of a command which does
// not open its files with one yet. It goes away with the last of them (ADR 0003).
func namesIn(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names
}

// nearRank reports whether name is a likely meaning of want; lower is closer.
func nearRank(want, name string) (int, bool) {
	if want == name {
		return 0, false // it exists: a dangling link, not a wrong name
	}
	w, n := strings.ToLower(want), strings.ToLower(name)
	if w == n {
		return 0, true
	}
	if strings.HasPrefix(n, w+".") {
		return 1, true
	}
	stem := strings.TrimSuffix(w, filepath.Ext(w))
	if stem != "" && stem == strings.TrimSuffix(n, filepath.Ext(n)) {
		return 2, true
	}
	if d := editDistance(w, n); d <= min(len(stem)/4, 2) {
		return 2 + d, true
	}
	return 0, false
}
