// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// What it costs to hold a call to the files it named, which kx itself does not do:
// compare free and held. KX_BENCH_DIR names a folder of your own to search.
func BenchmarkGate(b *testing.B) {
	dir := os.Getenv("KX_BENCH_DIR")
	if dir == "" {
		dir = b.TempDir()
		text := []byte(strings.Repeat("some text that is not what we look for\n", 200))
		for i := range 5000 {
			sub := filepath.Join(dir, fmt.Sprintf("a%d", i%10), fmt.Sprintf("b%d", i%100))
			if err := os.MkdirAll(sub, 0o755); err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(sub, fmt.Sprintf("f%d.txt", i)), text, 0o600); err != nil {
				b.Fatal(err)
			}
		}
	}
	reg := app.Registry()
	for _, args := range [][]string{{"search", "-F", "func Goexit("}, {"tree"}} {
		for _, held := range []bool{false, true} {
			name, env := args[0]+"/free", core.Env{Dir: dir}
			if held {
				name = args[0] + "/held"
				env.Check = func(context.Context, *gate.Gate) error { return nil }
			}
			b.Run(name, func(b *testing.B) {
				for b.Loop() {
					if o := core.Exec(b.Context(), reg, args, env); o.Code > core.ExitNoMatch {
						b.Fatal(o.Stderr)
					}
				}
			})
		}
	}
}
