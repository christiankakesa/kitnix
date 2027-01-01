// SPDX-License-Identifier: Apache-2.0

package kap_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/kap"
	"github.com/christiankakesa/kitnix/kap/files"
)

// Windows logs in to a server to look at a file there. So no tool goes there by a link that it
// finds, and none before the host has been asked. There is no computer at these addresses for
// examples, and Windows takes 20 seconds to find out; the second time it is quick, so each call
// has an address of its own.
func TestNoServerIsAsked(t *testing.T) {
	address := rand.IntN(200)
	next := func() string {
		address++
		return fmt.Sprintf(`\\198.51.100.%d\share`, 1+address)
	}
	for _, tt := range []struct{ tool, args, to string }{ // to: what a link in the folder leads to
		{"read", `{"file": "SERVER/a.txt"}`, ""},
		{"read", `{"file": "SERVER/a.txt", "lines": "1:2"}`, ""},
		{"search", `{"pattern": "x", "path": ["SERVER"]}`, ""},
		{"tree", `{"path": "SERVER/sub"}`, ""},
		{"diff", `{"a": "a.go", "b": "SERVER/a.go"}`, ""},
		{"symbols", `{"path": "SERVER/a.go"}`, ""},
		{"edit", `{"file": "SERVER/a.go", "old": "a", "new": "b"}`, ""},
		{"edit", `{"file": "SERVER/a.go", "create": true, "new": "b"}`, ""},
		{"read", `{"file": "link.go"}`, "link.go"},
		{"edit", `{"file": "link.go", "old": "a", "new": "b"}`, "link.go"},
		{"search", `{"pattern": "TODO"}`, "link.go"},
		{"tree", "", "link.go"},
		{"symbols", "", "link.go"},
		{"diff", `{"a": ".", "b": "sub"}`, "link.go"},
		{"search", `{"pattern": "TODO"}`, ".gitignore"},
		{"tree", "", ".ignore"},
	} {
		_, ws := workspace(t)
		if err := os.Mkdir(filepath.Join(ws, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		server := next()
		if tt.to != "" {
			// os.Symlink would look for the target.
			if out, err := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", filepath.Join(ws, tt.to), server+`\a.go`).CombinedOutput(); err != nil {
				t.Logf("without links: %v: %s", err, out)
				continue
			}
			server = next() // not the address that mklink may have asked
			if out, err := exec.CommandContext(t.Context(), "cmd", "/c", "del", filepath.Join(ws, tt.to), "&&", "mklink", filepath.Join(ws, tt.to), server+`\a.go`).CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
		}
		var asked []kap.Access
		b := box(t, ws, func(_ context.Context, c kap.Call) error {
			asked = c.Access
			for _, a := range c.Access {
				if strings.HasPrefix(a.Target, `\\`) {
					return errors.New("not there")
				}
			}
			return nil
		})
		start := time.Now()
		res := b.Do(t.Context(), tt.tool, []byte(strings.ReplaceAll(tt.args, "SERVER", filepath.ToSlash(server))))
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("%s %s, link %q: the server was asked, for %v", tt.tool, tt.args, tt.to, took)
		}
		if named := tt.to == "" || strings.Contains(tt.args, tt.to); len(asked) == 0 || named != (res.Exit == 4) {
			t.Errorf("%s %s, link %q: exit %d, %s; asked for %+v", tt.tool, tt.args, tt.to, res.Exit, res.Text, asked)
		}
	}
}

// The user of a host can have the folder behind a junction, which Go does not call a folder.
func TestFolderBehindAJunction(t *testing.T) {
	root, ws := workspace(t)
	for link, to := range map[string]string{"is": ws, "above": root} {
		if out, err := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", filepath.Join(root, link), to).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	for _, dir := range []string{`is`, `above\ws`, `above\is`, `is\sub\..`} {
		b, err := kap.New(kap.Options{Dir: root + `\` + dir}, files.All())
		if err != nil {
			t.Errorf("%s: %v", dir, err)
			continue
		}
		for file, want := range map[string]int{"a.go": 0, "../out/secret.txt": 4} {
			if res := b.Do(t.Context(), "read", []byte(`{"file": "`+file+`"}`)); res.Exit != want {
				t.Errorf("%s, %s: exit %d, want %d: %s", dir, file, res.Exit, want, res.Text)
			}
		}
	}
}
