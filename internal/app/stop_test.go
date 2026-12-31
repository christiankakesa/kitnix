// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
)

// A call that is stopped, or whose time is over, does not go on through the folders, and
// says so. Part of a folder must not look like all of it.
func TestStoppedInAFolder(t *testing.T) {
	root := linkedFolders(t)
	stopped, stop := context.WithCancel(t.Context())
	stop()
	late, end := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer end()
	codes := map[context.Context][]int{t.Context(): {core.ExitOK, core.ExitNoMatch}, stopped: {core.ExitFailed}, late: {core.ExitTimeout}}
	for _, args := range [][]string{
		{"search", "word"}, {"search", "word", ".", "../b"}, {"search", "word", "-g", "*.none"},
		{"tree"}, {"tree", ".", "../b"}, {"tree", "-g", "*"}, {"tree", "-g", "*", ".", "../b"},
		{"symbols"}, {"symbols", ".", "../b"}, {"diff", ".", "../b"},
		{"img", "info", "."}, {"img", "info", ".", "../b"}, {"img", "info", "in.png"},
		{"audio", "info", "."}, {"audio", "info", ".", "../b"},
	} {
		for ctx, want := range codes {
			o := core.Exec(ctx, app.Registry(), args, core.Env{Dir: filepath.Join(root, "ws"), Stdin: strings.NewReader("")})
			if !slices.Contains(want, o.Code) || o.Stdout != "" && ctx.Err() != nil {
				t.Errorf("%q, ended by %v: exit %d, want one of %v: %s%s", args, ctx.Err(), o.Code, want, o.Stdout, o.Stderr)
			}
		}
	}
}
