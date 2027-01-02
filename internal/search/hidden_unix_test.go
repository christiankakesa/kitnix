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
