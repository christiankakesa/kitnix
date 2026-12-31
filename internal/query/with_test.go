// SPDX-License-Identifier: Apache-2.0

package query

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// The limit is for the main file and those of --with together.
func TestWithLimit(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"main.json", "a.json", "b.json"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("[1,2]"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	defer func(n int64) { maxInput = n }(maxInput)
	for _, tt := range []struct {
		name  string
		limit int64
		code  int // 0: no error
	}{
		{"with_limit_of_all_three_files_returns_result", 15, 0},
		{"with_limit_one_byte_less_returns_limit_error", 14, core.ExitLimit},
	} {
		t.Run(tt.name, func(t *testing.T) {
			maxInput = tt.limit
			cmd := JSONCommand()
			in, err := core.ParseArgs(cmd, []string{"main.json", "$a[0]", "--with", "a=a.json", "--with", "b=b.json"})
			if err != nil {
				t.Fatal(err)
			}
			in.Dir, in.Gate = dir, gate.Free(false)
			_, err = cmd.Run(context.Background(), in)
			var e *core.Error
			switch {
			case tt.code == 0 && err != nil:
				t.Errorf("error %v", err)
			case tt.code != 0 && (!errors.As(err, &e) || e.Code != tt.code):
				t.Errorf("error %v, want exit code %d", err, tt.code)
			}
		})
	}
}
