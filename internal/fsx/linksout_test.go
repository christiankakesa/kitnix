// SPDX-License-Identifier: Apache-2.0

package fsx_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/fsx"
)

func TestLinksOut(t *testing.T) {
	root := t.TempDir()
	if err := errors.Join(
		os.MkdirAll(filepath.Join(root, "ws", "sub"), 0o755), os.Mkdir(filepath.Join(root, "ws-old"), 0o755),
		os.WriteFile(filepath.Join(root, "ws", "in"), nil, 0o644), os.WriteFile(filepath.Join(root, "ws-old", "out"), nil, 0o644),
	); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	abs := func(p string) string { return filepath.ToSlash(filepath.Join(real, filepath.FromSlash(p))) }
	for _, tt := range []struct {
		name, to string   // what the link ws/sub/a leads to
		dir      string   // the working folder, below root
		paths    []string // what the call names, from there
		want     string   // the target shown; empty: the link does not lead out
	}{
		{"LeadOut_file_in_the_folder_stays", "../in", "ws", []string{"."}, ""},
		{"LeadOut_absolute_link_into_the_folder_stays", filepath.Join(root, "ws", "in"), "ws", []string{"."}, ""},
		{"LeadOut_file_outside_is_shown_absolute", "../../ws-old/out", "ws", []string{"."}, abs("ws-old/out")},
		{"LeadOut_absolute_link_outside", filepath.Join(root, "ws-old", "out"), "ws", []string{"."}, abs("ws-old/out")},
		{"LeadOut_file_in_the_working_folder_is_shown_relative", "../in", "ws", []string{"sub"}, "in"},
		{"LeadOut_link_to_a_link_is_shown_with_its_end", "../b", "ws", []string{"."}, abs("ws-old/out")},
		{"LeadOut_target_below_another_path_stays", "../../ws-old/out", "", []string{"ws", "ws-old"}, ""},
		{"LeadOut_target_is_another_path_stays", "../../ws-old/out", "", []string{"ws", "ws-old/out"}, ""},
		{"LeadOut_absolute_path_of_the_call_stays", "../../ws-old/out", "ws", []string{".", filepath.Join(root, "ws-old")}, ""},
		{"LeadOut_missing_path_changes_nothing", "../in", "ws", []string{".", "gone"}, ""},
		{"LeadOut_folder_reached_by_a_link_stays", "../in", "", []string{"to-ws"}, ""},
		{"LeadOut_link_to_a_folder_is_not_followed_anyway", "../../ws-old", "ws", []string{"."}, ""},
		{"LeadOut_link_to_nothing_is_not_judged", "../gone", "ws", []string{"."}, ""},
		{"LeadOut_link_to_itself_is_not_judged", "a", "ws", []string{"."}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			link := filepath.Join(root, "ws", "sub", "a")
			for l, to := range map[string]string{link: tt.to, filepath.Join(root, "ws", "b"): "../ws-old/out", filepath.Join(root, "to-ws"): "ws"} {
				if err := os.Symlink(filepath.FromSlash(to), l); err != nil {
					t.Skip("no symbolic links here:", err)
				}
				defer os.Remove(l)
			}
			dir := filepath.Join(root, tt.dir)
			var opened []string
			for _, p := range tt.paths {
				if !filepath.IsAbs(p) {
					p = filepath.Join(dir, p)
				}
				opened = append(opened, p)
			}
			links := fsx.NewLinksOut(dir, opened)
			var kept []string
			if err := fsx.Walk(opened[0], fsx.WalkOptions{}, func(e fsx.Entry) error {
				if !e.Dir && e.D.Name() != "b" && !links.LeadOut(e, e.D.Name()) {
					kept = append(kept, e.D.Name())
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if got := slices.Contains(kept, "a"); got != (tt.want == "") {
				t.Errorf("kept %q, want the link kept: %v", kept, tt.want == "")
			}
			var want []string
			if tt.want != "" {
				want = []string{"a -> " + tt.want}
			}
			if !slices.Equal(links.Found, want) {
				t.Errorf("found %q, want %q", links.Found, want)
			}
		})
	}
}

func TestLinksOutList(t *testing.T) {
	found := strings.Split(strings.Repeat("a", 103), "")
	for _, tt := range []struct {
		name  string
		found []string
		all   bool
		n     int
		last  string
	}{
		{"List_hundred_links_are_whole", found[:100], false, 100, "a"},
		{"List_more_links_are_counted", found, false, 101, "… more links that lead out: 3"},
		{"List_all_links_for_a_script", found, true, 103, "a"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := (&fsx.LinksOut{Found: tt.found}).List(tt.all)
			if len(got) != tt.n || got[len(got)-1] != tt.last {
				t.Errorf("%d items, last %q; want %d, last %q", len(got), got[len(got)-1], tt.n, tt.last)
			}
		})
	}
}

func TestLinksOutNote(t *testing.T) {
	for _, tt := range []struct {
		name  string
		found []string
		want  string
	}{
		{"Note_no_link_is_empty", nil, ""},
		{"Note_one_link", []string{"a -> b"}, "1 link leads out, followed only if named: a -> b"},
		{"Note_three_links_are_all_named", []string{"a -> x", "b -> x", "c -> x"}, "3 links lead out, followed only if named: a -> x, b -> x, c -> x"},
		{"Note_more_links_are_counted", strings.Split("abcde", ""), "5 links lead out, followed only if named: a, b, c, …"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := (&fsx.LinksOut{Found: tt.found}).Note(); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}
