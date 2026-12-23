// SPDX-License-Identifier: Apache-2.0

package symbols

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// Parsing ends at the file's time limit and when the call is cancelled, and
// broken code does not keep the outline busy.
func TestParseStops(t *testing.T) {
	src := []byte("x = [" + strings.Repeat("1, ", 300_000) + "]\n")
	limit := parseTime
	defer func() { parseTime = limit }()
	parseTime = time.Microsecond
	start := time.Now()
	if _, err := tsFor("python")(context.Background(), src); err == nil || !strings.Contains(err.Error(), "not parsed in 1µs") {
		t.Errorf("time limit: error %v", err)
	}
	parseTime = limit
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := tsFor("python")(ctx, src); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: error %v", err)
	}
	// What is parsed in time but broken all over is not outlined.
	for _, n := range []int{60_000, 1000} {
		_, err := tsFor("python")(context.Background(), append([]byte("def f():\n  pass\n"), bytes.Repeat([]byte("(\n"), n)...))
		if err == nil || strings.Contains(err.Error(), "no outline: too much unparsed code") != (n > 20_000) {
			t.Errorf("%d brackets: error %v", n, err)
		}
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("took %s", d)
	}
	if syms, err := tsFor("python")(context.Background(), []byte("def f():\n    pass\n")); err != nil || len(syms) != 1 {
		t.Errorf("plain file: %v, %v", syms, err)
	}
}
