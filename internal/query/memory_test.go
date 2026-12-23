// SPDX-License-Identifier: Apache-2.0

package query

import (
	"context"
	"errors"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
)

// A query that collects without end is stopped before the memory runs out.
func TestMemoryLimit(t *testing.T) {
	defer func(n uint64) { maxMemory = n }(maxMemory)
	maxMemory = 200 << 20
	_, err := Run(context.Background(), []any{nil}, Options{Query: "[range(1e9)] | length"})
	var e *core.Error
	if !errors.As(err, &e) || e.Code != core.ExitLimit {
		t.Errorf("error %v", err)
	}
	if out, err := Run(context.Background(), []any{nil}, Options{Query: "[range(1e5)] | length"}); err != nil || out.Count != 1 {
		t.Errorf("%+v, error %v", out, err)
	}
}
