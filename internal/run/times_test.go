// SPDX-License-Identifier: Apache-2.0

package run_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func TestTimes(t *testing.T) {
	reg := app.Registry()
	for _, c := range []struct {
		name, mode string
		args       []string
		code       int
	}{
		{"times", "count:0", []string{"--times", "5"}, 0},
		{"times_failure", "count:2", []string{"--times", "4", "--limit", "8"}, 7},
		{"times_ok_codes", "count:2", []string{"--times", "4", "--ok-codes", "5", "--head", "1", "--tail", "1"}, 0},
		{"times_timeout", "sleep:20", []string{"--times", "3", "--timeout", "300ms"}, 6},
		{"times_json", "silent", []string{"--times", "2", "--json"}, 0},
		{"times_save", "silent", []string{"--times", "2", "--save", "x.log"}, 2},
		{"times_zero", "silent", []string{"--times", "0"}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("KX_TEST_HELPER", c.mode)
			dir, tmp := t.TempDir(), t.TempDir()
			t.Setenv("TMPDIR", tmp) // TMP is what Windows reads
			t.Setenv("TMP", tmp)
			args := append(append([]string{"run"}, c.args...), "--", os.Args[0])
			o := testutil.Exec(t, reg, dir, args...)
			if o.Code != c.code {
				t.Errorf("exit %d, want %d", o.Code, c.code)
			}
			out := mask(testutil.Transcript(args, o))
			out = regexp.MustCompile(`(median|fastest|slowest) [\d.]+m?s`).ReplaceAllString(out, "$1 $$DUR")
			out = regexp.MustCompile(`"(\w+_ms)":(\[[^]]*\]|[\d.]+)`).ReplaceAllString(out, `"$1":T`)
			testutil.Golden(t, c.name, out)
			logs, _ := filepath.Glob(filepath.Join(tmp, "kx-runs", "*"))
			if want := strings.Count(out, "$LOG"); len(logs) != want {
				t.Errorf("%d logs left, %d named in the output", len(logs), want)
			}
		})
	}
}
