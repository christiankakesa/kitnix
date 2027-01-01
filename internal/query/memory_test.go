// SPDX-License-Identifier: Apache-2.0

package query

import (
	"context"
	"errors"
	"strings"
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
	_, err := Text(context.Background(), nil, "[range(1e9)] | length", nil, "")
	var e *core.Error
	if !errors.As(err, &e) || e.Code != core.ExitLimit {
		t.Errorf("error %v", err)
	}
}

// Another program sets the limit for its calls. Its own memory counts, and what
// KX_MAX_MEMORY says is not for it.
func TestMemoryOfTheProgram(t *testing.T) {
	t.Setenv("KX_MAX_MEMORY", "lots")
	call := &core.Command{Name: "ask", Args: []core.Arg{{Name: "query"}}, Run: func(ctx context.Context, in *core.Input) (*core.Result, error) {
		out, err := Run(ctx, []any{nil}, Options{Query: in.Arg(0)})
		if err != nil {
			return nil, err
		}
		return &core.Result{Lines: out.Lines}, nil
	}}
	ask := func(q string) core.Outcome {
		return core.Exec(context.Background(), core.NewRegistry(call), []string{"ask", q}, core.Env{MaxMemory: 200 << 20})
	}
	if o := ask("1+1"); o.Code != core.ExitOK || o.Stdout != "2\n" {
		t.Errorf("small query: exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
	o := ask("[range(1e9)] | length")
	if o.Code != core.ExitLimit || !strings.Contains(o.Stderr, "more than 200.0 MB") || strings.Contains(o.Stderr, "KX_MAX_MEMORY") {
		t.Errorf("large query: exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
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
