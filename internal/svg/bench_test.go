// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"context"
	"os"
	"testing"
)

// BenchmarkRender renders $KX_SVG_BENCH at 4000 px wide (development).
func BenchmarkRender(b *testing.B) {
	p := os.Getenv("KX_SVG_BENCH")
	if p == "" {
		b.Skip("set KX_SVG_BENCH to an SVG file")
	}
	data, err := os.ReadFile(p)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < b.N; i++ {
		if _, _, err := Render(context.Background(), data, Options{Width: 4000}); err != nil {
			b.Fatal(err)
		}
	}
}
