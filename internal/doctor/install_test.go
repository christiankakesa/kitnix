// SPDX-License-Identifier: Apache-2.0

package doctor

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
)

func gz(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write(b)
	_ = w.Close()
	return buf.Bytes()
}

func zipped(files map[string][]byte) []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, b := range files {
		f, _ := w.Create(name)
		_, _ = f.Write(b)
	}
	_ = w.Close()
	return buf.Bytes()
}

func pin(url string, b []byte, kind, bin string) asset {
	sum := sha256.Sum256(b)
	return asset{URL: url, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(b)), Kind: kind, Bin: bin}
}

// fakeTool is an executable that prints a version banner.
func fakeTool(name string) []byte {
	return []byte("#!/bin/sh\necho '" + name + " version 6.1.1-test Copyright'\n")
}

// setup serves files over HTTP, points HOME at a temp dir and empties PATH,
// so nothing touches the real ~/.kx/bin or the network.
func setup(t *testing.T, files map[string][]byte) (url, bin string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as fake tools")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")
	t.Setenv("KX_FFMPEG", "")
	t.Setenv("KX_FFPROBE", "")
	old := sources
	t.Cleanup(func() { sources = old })
	return srv.URL + "/", filepath.Join(home, ".kx", "bin")
}

func runInstall(t *testing.T, args ...string) core.Outcome {
	t.Helper()
	reg := core.NewRegistry(Command())
	return core.Exec(context.Background(), reg, append([]string{"doctor", "--install", "ffmpeg"}, args...), core.Env{Mode: core.ModeCLI, Stdin: strings.NewReader("")})
}

func leftovers(t *testing.T, bin string) {
	t.Helper()
	tmp, _ := filepath.Glob(filepath.Join(bin, ".kx-*"))
	if len(tmp) > 0 {
		t.Errorf("temporary files left: %v", tmp)
	}
}

func TestInstallGz(t *testing.T) {
	ffm, ffp := gz(fakeTool("ffmpeg")), gz(fakeTool("ffprobe"))
	url, bin := setup(t, map[string][]byte{"ffmpeg.gz": ffm, "ffprobe.gz": ffp})
	sources = map[string]source{platform(): {"6.1.1", "test", []asset{
		pin(url+"ffmpeg.gz", ffm, "gz", "ffmpeg"), pin(url+"ffprobe.gz", ffp, "gz", "ffprobe")}}}

	o := runInstall(t)
	if o.Code != 0 || !strings.Contains(o.Stdout, "would download") || !strings.Contains(o.Stdout, "--yes") {
		t.Fatalf("dry run: exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
	if _, err := os.Stat(bin); err == nil {
		t.Fatal("dry run created ~/.kx/bin")
	}
	o = runInstall(t, "--yes")
	if o.Code != 0 {
		t.Fatalf("install: exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		want := strings.Join([]string{"ok", name, "6.1.1-test", filepath.Join(bin, name)}, " ")
		found := false
		for _, l := range strings.Split(o.Stdout, "\n") {
			found = found || strings.Join(strings.Fields(l), " ") == want
		}
		if !found {
			t.Errorf("%s not reported as installed:\n%s", name, o.Stdout)
		}
	}
	leftovers(t, bin)
	// Idempotent: a second run replaces the files and succeeds.
	if o = runInstall(t, "--yes"); o.Code != 0 {
		t.Fatalf("second install: exit %d\n%s", o.Code, o.Stderr)
	}
}

func TestInstallZip(t *testing.T) {
	z := zipped(map[string][]byte{"ffmpeg-x/bin/ffmpeg": fakeTool("ffmpeg"), "ffmpeg-x/bin/ffprobe": fakeTool("ffprobe"), "ffmpeg-x/LICENSE.txt": []byte("GPL")})
	url, bin := setup(t, map[string][]byte{"b.zip": z})
	sources = map[string]source{platform(): {"8.1", "test", []asset{pin(url+"b.zip", z, "zip", "")}}}
	if o := runInstall(t, "--yes"); o.Code != 0 {
		t.Fatalf("exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if st, err := os.Stat(filepath.Join(bin, name)); err != nil || st.Mode()&0o100 == 0 {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(bin, "LICENSE.txt")); err == nil {
		t.Error("extracted a file that is not ffmpeg or ffprobe")
	}
	leftovers(t, bin)
}

func TestInstallRefusesBadDownloads(t *testing.T) {
	good := gz(fakeTool("ffmpeg"))
	url, bin := setup(t, map[string][]byte{"ffmpeg.gz": good, "tampered.gz": gz(fakeTool("evil"))})
	for name, a := range map[string]asset{
		"hash":    func() asset { a := pin(url+"tampered.gz", good, "gz", "ffmpeg"); return a }(),
		"missing": pin(url+"gone.gz", good, "gz", "ffmpeg"),
		"size":    func() asset { a := pin(url+"ffmpeg.gz", good, "gz", "ffmpeg"); a.Size--; return a }(),
	} {
		t.Run(name, func(t *testing.T) {
			sources = map[string]source{platform(): {"6.1.1", "test", []asset{a}}}
			o := runInstall(t, "--yes")
			if o.Code != core.ExitFailed {
				t.Fatalf("exit %d, want %d\n%s%s", o.Code, core.ExitFailed, o.Stdout, o.Stderr)
			}
			if _, err := os.Stat(filepath.Join(bin, "ffmpeg")); err == nil {
				t.Error("installed despite a bad download")
			}
			leftovers(t, bin)
		})
	}
}

func TestInstallOnlyFFmpeg(t *testing.T) {
	reg := core.NewRegistry(Command())
	for _, args := range [][]string{{"doctor", "--install", "whisper", "--yes"}, {"doctor", "--yes"}} {
		o := core.Exec(context.Background(), reg, args, core.Env{Mode: core.ModeCLI, Stdin: strings.NewReader("")})
		if o.Code != core.ExitUsage {
			t.Errorf("%v: exit %d, want 2", args, o.Code)
		}
	}
}

// The pinned table covers all six release targets with full digests.
func TestPinnedSources(t *testing.T) {
	for _, p := range []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"} {
		s, ok := sources[p]
		if !ok || len(s.Assets) == 0 {
			t.Errorf("%s: no pinned build", p)
		}
		for _, a := range s.Assets {
			if len(a.SHA256) != 64 || a.Size <= 0 || !strings.HasPrefix(a.URL, "https://") {
				t.Errorf("%s: bad pin %+v", p, a)
			}
		}
	}
}

// TestPinsDownload downloads every pinned asset through fetch (size and
// sha256 checked) into $KX_CHECK_PINS/<os>-<arch>/. Opt-in: about 250 MB.
func TestPinsDownload(t *testing.T) {
	root := os.Getenv("KX_CHECK_PINS")
	if root == "" {
		t.Skip("set KX_CHECK_PINS=<empty dir> to download all pinned ffmpeg builds")
	}
	for p, s := range sources {
		t.Run(strings.ReplaceAll(p, "/", "-"), func(t *testing.T) {
			dir := filepath.Join(root, strings.ReplaceAll(p, "/", "-"))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, a := range s.Assets {
				names, err := fetch(context.Background(), a, dir)
				if err != nil {
					t.Fatalf("%s: %v", a.URL, err)
				}
				t.Logf("%s -> %v", a.URL, names)
			}
		})
	}
}

// The hint for a missing ffmpeg or ffprobe names kx's own install (as a dry
// run, never --yes) only where a pinned build exists (issue #2).
func TestInstallHint(t *testing.T) {
	old := sources
	t.Cleanup(func() { sources = old })
	sources = map[string]source{platform(): {"6.1.1", "test", nil}}
	for _, tool := range []exttool.Tool{exttool.FFmpeg, exttool.FFprobe} {
		h := installHint(tool)
		if !strings.HasPrefix(h, "kx doctor --install ffmpeg ") || strings.Contains(h, "--yes") {
			t.Errorf("%s with a pinned build: %q", tool.Name, h)
		}
	}
	if h := installHint(exttool.Whisper); h != exttool.Whisper.Install {
		t.Errorf("whisper.cpp: %q", h)
	}
	sources = map[string]source{}
	if h := installHint(exttool.FFmpeg); h != exttool.FFmpeg.Install {
		t.Errorf("ffmpeg without a pinned build: %q", h)
	}
}

// Nothing is installed when one of the downloads is bad.
func TestInstallAllOrNothing(t *testing.T) {
	ffm, ffp := gz(fakeTool("ffmpeg")), gz(fakeTool("ffprobe"))
	url, bin := setup(t, map[string][]byte{"ffmpeg.gz": ffm, "ffprobe.gz": gz(fakeTool("evil"))})
	sources = map[string]source{platform(): {"6.1.1", "test", []asset{
		pin(url+"ffmpeg.gz", ffm, "gz", "ffmpeg"), pin(url+"ffprobe.gz", ffp, "gz", "ffprobe")}}}
	if o := runInstall(t, "--yes"); o.Code != core.ExitFailed || !strings.Contains(o.Stderr, "nothing was installed") {
		t.Fatalf("exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
	if left, err := os.ReadDir(bin); err != nil || len(left) > 0 {
		t.Errorf("in the folder: %v (%v)", left, err)
	}
}

// A download that stands still ends.
func TestInstallStalled(t *testing.T) {
	good := gz(fakeTool("ffmpeg"))
	_, bin := setup(t, nil)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(good[:10])
		w.(http.Flusher).Flush()
		<-release
	}))
	defer srv.Close()
	defer close(release)
	defer func(d time.Duration) { stallTime = d }(stallTime)
	stallTime = 200 * time.Millisecond
	sources = map[string]source{platform(): {"6.1.1", "test", []asset{pin(srv.URL+"/ffmpeg.gz", good, "gz", "ffmpeg")}}}
	if o := runInstall(t, "--yes"); o.Code != core.ExitFailed || !strings.Contains(o.Stderr, "nothing arrived for 200ms") {
		t.Fatalf("exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
	leftovers(t, bin)
}

// Nor when a good download cannot be unpacked.
func TestInstallUnpackFails(t *testing.T) {
	ffm := gz(fakeTool("ffmpeg"))
	cut := gz(fakeTool("ffprobe"))
	cut = cut[:len(cut)-6]
	url, bin := setup(t, map[string][]byte{"ffmpeg.gz": ffm, "ffprobe.gz": cut})
	sources = map[string]source{platform(): {"6.1.1", "test", []asset{
		pin(url+"ffmpeg.gz", ffm, "gz", "ffmpeg"), pin(url+"ffprobe.gz", cut, "gz", "ffprobe")}}}
	if o := runInstall(t, "--yes"); o.Code != core.ExitFailed {
		t.Fatalf("exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
	if left, err := os.ReadDir(bin); err != nil || len(left) > 0 {
		t.Errorf("in the folder: %v (%v)", left, err)
	}
}
