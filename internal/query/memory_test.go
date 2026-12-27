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

// So is an expression of kx ws --rawfile.
func TestTextMemoryLimit(t *testing.T) {
	defer func(n uint64) { maxMemory = n }(maxMemory)
	maxMemory = 200 << 20
	_, err := Text(context.Background(), "[range(1e9)] | length", nil, "")
	var e *core.Error
	if !errors.As(err, &e) || e.Code != core.ExitLimit {
		t.Errorf("error %v", err)
	}
}

func TestMemorySetting(t *testing.T) {
	for v, good := range map[string]bool{"8": true, "8GB": true, "0.5": true, "": true, "lots": false, "0": false, "NaN": false} {
		t.Setenv("KX_MAX_MEMORY", v)
		if _, err := Run(context.Background(), []any{nil}, Options{Query: "1"}); (err == nil) != good {
			t.Errorf("KX_MAX_MEMORY=%q: error %v", v, err)
		}
	}
}
