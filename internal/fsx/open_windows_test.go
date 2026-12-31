// SPDX-License-Identifier: Apache-2.0

//go:build windows

package fsx

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenDevices(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pipe")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for path, special := range map[string]bool{
		`\\.\pipe\kx-none`: true, `//./PIPE/kx-none`: true, `\\localhost\pipe\kx-none`: true, `CON`: true, `CONIN$`: true,
		`NUL`: false, file: false, `\\?\` + file: false,
	} {
		f, err := Open(path, false)
		if err == nil {
			f.Close()
		}
		if errors.Is(err, ErrSpecial) != special || !special && err != nil {
			t.Errorf("%s: error %v, want it refused: %v", path, err, special)
		}
	}
}
