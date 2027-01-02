// SPDX-License-Identifier: Apache-2.0

//go:build unix

package search_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// Up from a link is another folder than the text says: what is there is not what the call names here.
func TestHiddenUpFromALink(t *testing.T) {
	top := t.TempDir()
	for _, f := range []string{"far/deep/a", "far/.ci/a", "far/.env", "here/.ci/a", "here/.env"} {
		f = filepath.Join(top, f)
		if err := errors.Join(os.MkdirAll(filepath.Dir(f), 0o755), os.WriteFile(f, []byte("word"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../far/deep", filepath.Join(top, "here", "link")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(top, "here"))
	for _, c := range []struct{ one, two, want string }{
		{".", "link/../.ci", "1 match in 1 file (1 file scanned, 2 skipped without --hidden: .ci/, .env)\n"},
		{".", "link/../.env", "1 match in 1 file (1 file scanned, 2 skipped without --hidden: .ci/, .env)\n"},
		{"link/..", ".ci", "2 matches in 2 files (2 files scanned, 2 skipped without --hidden: link/../.ci/, link/../.env)\n"},
		{"link/..", "link/../.ci", "2 matches in 2 files (2 files scanned, 1 skipped without --hidden: link/../.env)\n"},
		{".", "link/../../here/.ci", "1 match in 1 file (1 file scanned, 1 skipped without --hidden: .env)\n"},
	} {
		if o := testutil.Exec(t, app.Registry(), "", "search", "word", c.one, c.two); !strings.Contains(o.Stdout, c.want) {
			t.Errorf("kx search word %s %s: want %s%s%s", c.one, c.two, c.want, o.Stdout, o.Stderr)
		}
	}
}

// What is no file is not searched with --hidden either, so it is not named.
func TestHiddenThatIsNoFile(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	if err := errors.Join(os.Mkdir(at("sub"), 0o755), syscall.Mkfifo(at(".pipe"), 0o600), os.Symlink("sub", at(".folder")),
		os.Symlink("nothing", at(".gone")), os.WriteFile(at("a"), []byte("word"), 0o600), os.Symlink("a", at(".file"))); err != nil {
		t.Fatal(err)
	}
	const want = "1 match in 1 file (1 file scanned, 1 skipped without --hidden: .file)\n"
	if o := testutil.Exec(t, app.Registry(), dir, "search", "word"); !strings.Contains(o.Stdout, want) {
		t.Errorf("want %s%s%s", want, o.Stdout, o.Stderr)
	}
}
