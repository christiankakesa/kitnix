// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/testutil/links"
)

// A path leads where Windows says. It takes the dots out of the text of a link before it looks at
// anything, and behind a junction they start from that one, not from where it leads.
func TestLinksLikeWindows(t *testing.T) {
	t.Parallel()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	there, real, wrong := 0, 0, 0
	for seed := range uint64(6) {
		for _, path := range links.Tree(t, filepath.Join(top, fmt.Sprint(seed)), rand.New(rand.NewPCG(seed, 0))) {
			st, want := os.Stat(path)
			at, err := evalSymlinks(path, func(string) bool { return true })
			var found os.FileInfo
			if err == nil {
				found, err = os.Stat(at)
			}
			if want == nil && at != path {
				there++
			}
			if (want == nil) != (err == nil) || err == nil && !os.SameFile(st, found) {
				if wrong++; wrong < 5 {
					t.Errorf("tree %d, %s: %s, %v; Windows: %v", seed, path[len(top):], at, err, want)
				}
			}
			// Without follow it does not go through junctions, but it gives no other file.
			if at, err := EvalSymlinks(path); err == nil && want == nil && at != path {
				real++
				if found, err := os.Stat(at); err != nil || !os.SameFile(st, found) {
					t.Errorf("tree %d, EvalSymlinks of %s: %s, %v", seed, path[len(top):], at, err)
				}
			}
		}
	}
	if there < 30 || real < 15 || wrong > 0 {
		t.Errorf("%d paths through links that lead somewhere, %d wrong; %d by EvalSymlinks", there, wrong, real)
	}
}

// A link to "near." leads to the file with this name, and a program that asks for it gets near.
func TestOddNames(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	raw := `\\?\` + dir + `\` // names are taken as they are behind this
	for _, name := range []string{"near", "near.", "near "} {
		if err := os.WriteFile(raw+name, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(raw + name) //nolint:errcheck // t.TempDir cannot remove some of them
	}
	for link, to := range map[string]string{"l-near": "near", "l-dot": "near.", "l-space": "near ", "l-stream": "near::$DATA"} {
		link = filepath.Join(dir, link)
		if err := os.Symlink(to, link); err != nil {
			t.Skip("no links here:", err)
		}
		odd := to != "near"
		if b, err := os.ReadFile(link); err != nil || string(b) != strings.TrimSuffix(to, "::$DATA") {
			t.Errorf("Windows opens %q by a link to %s, %v: the rule is another one", b, to, err)
		}
		if to, yes := toOther(link); to != "" || yes != odd {
			t.Errorf("%s: %q, %v", link, to, yes)
		}
		if at, err := EvalSymlinks(link); errors.Is(err, ErrOddName) != odd {
			t.Errorf("%s: %s, %v", link, at, err)
		}
	}
	if at, err := EvalSymlinks(dir + `\near.`); err != nil { // that a person gave
		t.Errorf("near.: %s, %v", at, err)
	}
}

// These are paths of the kernel, and not folders on the same disk.
func TestInKernel(t *testing.T) {
	for text, other := range map[string]bool{
		`\Device\Mup\server\share\a.txt`: true, `\DosDevices\UNC\server\share`: true, `\GLOBAL??\UNC\server\share`: true, `\??\UNC\server\share`: true,
		`\device\mup\server`: true, `\Devices\a.txt`: false, `\a.txt`: false, `..\a.txt`: false, `C:\Device\a.txt`: false,
	} {
		if got := OtherComputer(filepath.VolumeName(inKernel(text))); got != other {
			t.Errorf("%s: %v", text, got)
		}
	}
}

// Windows follows a junction like a link, and os.Lstat does not call it one. A link can go
// through it to another computer, and be one that begins with \.
func TestToOtherBehindAJunction(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// No computer is at this address. Windows takes 20 seconds to find out, but only the first time.
	server := fmt.Sprintf(`\\198.51.100.%d\share`, 1+rand.IntN(254))
	make := func(args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(t.Context(), "cmd", append([]string{"/c", "mklink"}, args...)...).CombinedOutput(); err != nil {
			t.Skipf("no links here: %v: %s", err, out)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "real", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "real", "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	make("/j", filepath.Join(dir, "junction"), filepath.Join(dir, "real"))
	make(filepath.Join(dir, "real", "far"), server)
	make(filepath.Join(dir, "by-junction"), `junction\far\b.txt`)
	make(filepath.Join(dir, "from-root"), strings.TrimPrefix(dir, filepath.VolumeName(dir))+`\junction\far`)
	make(filepath.Join(dir, "near"), `junction\a.txt`)
	make(filepath.Join(dir, "nothing"), `junction\none`)
	start := time.Now()
	for name, want := range map[string]string{"by-junction": server + `\b.txt`, "from-root": server, "near": "", "nothing": "", "junction": "", "real": ""} {
		if to, yes := toOther(filepath.Join(dir, name)); to != want || yes != (want != "") {
			t.Errorf("%s: %q, %v; want %q", name, to, yes, want)
		}
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("the other computer was asked, for %v", took)
	}
}
