// SPDX-License-Identifier: Apache-2.0

package query

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
)

// The limit is for all files of a query together.
func TestLoadWithLimit(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"a.json", "b.json"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("[1,2]"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	in, err := core.ParseArgs(JSONCommand(), []string{"x.json", ".", "--with", "a=a.json", "--with", "b=b.json"})
	if err != nil {
		t.Fatal(err)
	}
	in.Dir = dir
	if w, err := loadWith(in, 10); err != nil || len(w.vars) != 2 {
		t.Errorf("10 bytes: %+v, error %v", w, err)
	}
	var e *core.Error
	if _, err := loadWith(in, 9); !errors.As(err, &e) || e.Code != core.ExitLimit {
		t.Errorf("9 bytes: error %v, want exit code %d", err, core.ExitLimit)
	}
}
