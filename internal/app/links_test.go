// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// linkedFolders makes the folder ws, with links to files in it and to files in
// the folder out beside it. The file out/o.go has the word OUTSIDE. The files of
// b are plain, but a has links to out with the same names.
func linkedFolders(t *testing.T) (root string) {
	t.Helper()
	root = t.TempDir()
	png, errPNG := os.ReadFile(filepath.Join(testutil.RepoRoot(), "testdata", "img", "plain.png"))
	wav, errWAV := os.ReadFile(filepath.Join(testutil.RepoRoot(), "testdata", "audio", "tone.wav"))
	if err := errors.Join(errPNG, errWAV); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"ws/sub", "out", "pics", "a", "b/below", "home", "far/ws", "far/other", "gone"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string][]byte{
		"ws/in.go":  []byte("package x // word\n\nfunc Inside() {}\n"),
		"ws/in.png": png, "ws/in.wav": wav,
		"out/o.go":  []byte("package x // word OUTSIDE\n\nfunc OUTSIDE() {}\n"),
		"out/o.png": png, "out/o.wav": wav,
		"pics/bad.png": []byte("no picture"),
		"b/f.go":       []byte("package b // word\n\nfunc Beside() {}\n"),
		"b/f.png":      []byte("no picture"), "b/f.wav": []byte("no sound"),
		"far/other/in.go": []byte("package other // word\n\nfunc Far() {}\n"),
	} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{
		"ws/leads.go": "../out/o.go", "ws/leads.wav": "../out/o.wav", "ws/away": "../out",
		"ws/leads.png": filepath.Join(root, "out", "o.png"),
		"ws/same.go":   "in.go", "ws/sub/up.go": "../in.go", "ws/sub/up.png": "../in.png", "ws/sub/up.wav": "../in.wav",
		"to-ws": "ws", "ws/-": "..", "pics/leads.png": "../out/o.png", "to-below": "b/below",
		"a/to-below": "../b/below", "a/f.go": "../out/o.go", "a/f.png": "../out/o.png", "a/f.wav": "../out/o.wav",
		"home/proj": "../far/ws", "far/other/same.go": "in.go", "far/other/leads.go": "../../out/o.go",
		"gone/out": "../out/nothing", "gone/in": "nothing",
	} {
		if err := os.Symlink(filepath.FromSlash(to), filepath.Join(root, filepath.FromSlash(link))); err != nil {
			t.Skip("no symbolic links here:", err)
		}
	}
	return root
}

// A command that is given a folder does not read a file outside of it because of
// a link that it finds there, and says so. It still reads what the call names.
func TestLinksOut(t *testing.T) {
	root := linkedFolders(t)
	type call struct {
		name, dir string
		args      []string
		has, not  []string
	}
	check := func(t *testing.T, c call, o core.Outcome) {
		t.Helper()
		if o.Code != core.ExitOK && o.Code != core.ExitNoMatch {
			t.Fatalf("exit %d:\n%s%s", o.Code, o.Stdout, o.Stderr)
		}
		for _, s := range c.has {
			if !strings.Contains(o.Stdout, s) {
				t.Errorf("no %q in\n%s", s, o.Stdout)
			}
		}
		for _, s := range c.not {
			if strings.Contains(o.Stdout, s) {
				t.Errorf("%q in\n%s", s, o.Stdout)
			}
		}
	}
	// here runs a call as the command line and the MCP server do: without a
	// folder, which is then that of the process.
	here := func(t *testing.T, c call) {
		t.Helper()
		t.Chdir(filepath.Join(root, c.dir))
		check(t, c, core.Exec(context.Background(), app.Registry(), c.args, core.Env{Stdin: strings.NewReader("")}))
		check(t, c, testutil.Held(t, app.Registry(), c.args, core.Env{Stdin: strings.NewReader("")}))
	}
	for _, c := range []call{
		{"Search_link_out_is_named_and_not_read", "ws", []string{"search", "word", "-g", "*.go"},
			[]string{"in.go\n", "same.go\n", "sub/up.go\n", "3 files scanned, 1 link leads out, followed only if named: leads.go -> ", "/out/o.go"}, []string{"OUTSIDE"}},
		{"Search_without_a_match_names_the_link", "ws", []string{"search", "OUTSIDE", "-g", "*.go"},
			[]string{"no matches (3 files scanned, 1 link leads out", "leads.go -> "}, nil},
		{"Search_files_names_the_link", "ws", []string{"search", "word", "-l", "-g", "*.go"}, []string{"1 link leads out"}, []string{"leads.go\n"}},
		{"Search_count_names_the_link", "ws", []string{"search", "word", "-c", "-g", "*.go"}, []string{"1 link leads out"}, []string{"leads.go 1"}},
		{"Search_link_to_a_folder_is_passed_over", "ws", []string{"search", "word"}, []string{"leads.go -> "}, []string{"OUTSIDE", "not readable", "away"}},
		{"Search_link_to_a_folder_counts_by_its_name", "ws", []string{"search", "away"}, []string{"the pattern does match 1 file name: away"}, nil},
		{"Search_link_to_nothing_is_passed_over", "gone", []string{"search", "word"}, []string{"no matches (0 files scanned)"}, []string{"not readable"}},
		{"Search_glob_for_the_link_only", "ws", []string{"search", "word", "-g", "leads.go"},
			[]string{"0 files scanned, 1 link leads out"}, []string{"no file passes"}},
		{"Search_glob_leaves_the_link_out", "ws", []string{"search", "word", "-g", "in.go"}, []string{"(1 file scanned)"}, []string{"leads"}},
		{"Search_json_has_the_link_in_skipped", "ws", []string{"search", "word", "--json", "-g", "*.go"},
			[]string{`"skipped":{"links":["leads.go -> `}, []string{"OUTSIDE"}},
		{"Search_link_named_is_read", "ws", []string{"search", "word", "leads.go"}, []string{"OUTSIDE", "(1 file scanned)"}, nil},
		{"Search_link_to_a_folder_named_is_read", "ws", []string{"search", "word", "away"}, []string{"away/o.go\n", "OUTSIDE"}, nil},
		{"Search_link_into_another_folder_of_the_call", "", []string{"search", "word", "ws", "out", "-g", "*.go"},
			[]string{"ws/leads.go\n", "out/o.go\n", "(5 files scanned)"}, nil},
		{"Search_link_to_a_file_of_the_call", "", []string{"search", "word", "ws", "out/o.go", "-g", "*.go"},
			[]string{"ws/leads.go\n", "(5 files scanned)"}, nil},
		{"Search_link_out_of_a_subfolder", "ws", []string{"search", "word", "sub", "-g", "*.go"},
			[]string{"no matches (0 files scanned, 1 link leads out, followed only if named: sub/up.go -> in.go)"}, nil},
		{"Search_folder_reached_by_a_link", "", []string{"search", "word", "to-ws", "-g", "*.go"},
			[]string{"to-ws/sub/up.go\n", "(3 files scanned, 1 link"}, []string{"OUTSIDE"}},
		{"Search_working_folder_is_a_link", "to-ws", []string{"search", "word", "-g", "*.go"},
			[]string{"sub/up.go\n", "(3 files scanned, 1 link"}, []string{"OUTSIDE"}},
		// The - is the piped text, not the link of that name, which leads above ws.
		{"Search_piped_text_names_no_file", "ws", []string{"search", "word", "-", ".", "-g", "*.go"}, []string{"1 link leads out"}, []string{"OUTSIDE"}},

		{"Symbols_link_out_is_named_and_not_read", "ws", []string{"symbols"},
			[]string{"3 symbols in 3 files\n", "skipped: 1 link leads out, followed only if named: leads.go -> "}, []string{"OUTSIDE"}},
		{"Symbols_empty_path_is_the_folder", "ws", []string{"symbols", ""}, []string{"3 symbols in 3 files\n", "1 link leads out"}, []string{"OUTSIDE"}},
		{"Symbols_json_has_the_link_in_skipped", "ws", []string{"symbols", "--json"}, []string{`"skipped":["leads.go -> `}, []string{"OUTSIDE"}},
		{"Symbols_link_named_is_read", "ws", []string{"symbols", "leads.go"}, []string{"OUTSIDE"}, []string{"skipped"}},

		{"Img_link_out_is_named_and_not_read", "ws", []string{"img", "info", "."},
			[]string{"in.png: ", "sub/up.png: ", "skipped: 1 link leads out, followed only if named: leads.png -> "}, []string{"leads.png: "}},
		{"Img_one_bad_picture_does_not_hide_the_link", "", []string{"img", "info", "pics"}, []string{"bad.png: ", "1 link leads out"}, nil},
		{"Img_json_has_the_link_in_skipped", "ws", []string{"img", "info", ".", "--json"}, []string{`"skipped":["leads.png -> `}, []string{`"path":"leads.png"`}},
		{"Img_link_named_is_read", "ws", []string{"img", "info", "leads.png"}, []string{"leads.png: PNG"}, []string{"skipped"}},

		{"Audio_link_out_is_named_and_not_read", "ws", []string{"audio", "info", "."},
			[]string{"in.wav: ", "sub/up.wav: ", "skipped: 1 link leads out, followed only if named: leads.wav -> "}, []string{"leads.wav: "}},
		{"Audio_json_has_the_link_in_skipped", "ws", []string{"audio", "info", ".", "--json"}, []string{`"skipped":["leads.wav -> `}, []string{`"path":"leads.wav"`}},
		{"Audio_link_named_is_read", "ws", []string{"audio", "info", "leads.wav"}, []string{"leads.wav: WAV"}, []string{"skipped"}},

		// These two never read behind a link, and still show it.
		{"Tree_shows_the_link", "ws", []string{"tree"}, []string{"leads.go@", "away@"}, []string{"leads out"}},
		{"Tree_glob_shows_the_link", "ws", []string{"tree", "-g", "*.go"}, []string{"leads.go@"}, []string{"leads out"}},
		{"Diff_does_not_read_the_link", "", []string{"diff", "ws", "out"}, []string{"leads.go"}, []string{"OUTSIDE", "leads out"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			check(t, c, testutil.Exec(t, app.Registry(), filepath.Join(root, c.dir), c.args...))
			here(t, c)
		})
	}

	// The folder a/to-below/.. is b, though its text says a. So a name such as
	// a/f.go would be that of another file.
	for _, c := range []call{
		{"Search_folder_above_a_link", "", []string{"search", "word", "a/to-below/..", "-g", "*.go"},
			[]string{"a/to-below/../f.go\n1: package b // word", "(1 file scanned)"}, []string{"OUTSIDE"}},
		{"Search_folder_beside_the_linked_working_folder", "home/proj", []string{"search", "word", "../other"},
			[]string{"../other/in.go\n", "../other/same.go\n", "(2 files scanned, 1 link leads out, followed only if named: ../other/leads.go -> "}, []string{"OUTSIDE"}},
		{"Search_target_named_through_a_link", "", []string{"search", "word", "a", "to-below/../../out/o.go", "-g", "*.go"},
			[]string{"a/f.go\n", "(2 files scanned)"}, nil},
		{"Symbols_folder_above_a_link", "", []string{"symbols", "a/to-below/.."}, []string{"a/to-below/../f.go go", "Beside"}, []string{"OUTSIDE"}},
		{"Img_folder_above_a_link", "", []string{"img", "info", "a/to-below/..", "pics/bad.png"}, []string{"a/to-below/../f.png: "}, []string{"PNG 64x48"}},
		{"Audio_folder_above_a_link", "", []string{"audio", "info", "a/to-below/..", "ws/in.wav"},
			[]string{"a/to-below/../f.wav: ", "ws/in.wav: WAV", "1 of 2 files could not be read"}, []string{"f.wav: WAV"}},
		{"Tree_folder_above_a_link", "", []string{"tree", "a/to-below/..", "-g", "*.go"}, []string{"a/to-below/../f.go "}, nil},
		{"Diff_folder_above_a_link", "", []string{"diff", "a/to-below/..", "b"}, []string{"identical: a/to-below/.. and b (3 files)"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("Windows goes by the text of a path, too")
			}
			here(t, c)
		})
	}
}
