// SPDX-License-Identifier: Apache-2.0

package doctor

import (
	"archive/zip"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// asset is one pinned download. Kind "gz" is a single gzipped executable
// named Bin; "zip" is an archive holding ffmpeg and ffprobe (taken by base
// name, wherever they sit in it).
type asset struct {
	URL    string
	SHA256 string
	Size   int64
	Kind   string
	Bin    string
}

// source is the build kx installs on one platform.
type source struct {
	Version string
	Origin  string // who builds it, for the plan shown before downloading
	Assets  []asset
}

// Pinned builds, checked 2026-12-18: every asset downloaded through fetch
// (TestPinsDownload) and its type checked (ELF, Mach-O, PE32+ for the right
// CPU). The release tag b6.1.1 is a name, not the version; versions and
// encoders were read from the binaries. All have libx264, libopus,
// libvorbis and libmp3lame; all but windows/arm64 have libvpx.
// These are GPL builds: kx downloads them for the user, it does not ship
// them. Release assets under a tag do not change; if one is removed the
// download fails (HTTP 404) and nothing is installed.
const (
	eugene       = "https://github.com/eugeneware/ffmpeg-static/releases/download/b6.1.1/"
	eugeneOrigin = "github.com/eugeneware/ffmpeg-static b6.1.1 (static builds by johnvansickle.com, evermeet.cx, osxexperts.net, gyan.dev)"
)

var sources = map[string]source{
	"linux/amd64": {"7.0.2", eugeneOrigin, []asset{
		{eugene + "ffmpeg-linux-x64.gz", "bfe8a8fc511530457b528c48d77b5737527b504a3797a9bc4866aeca69c2dffa", 29354986, "gz", "ffmpeg"},
		{eugene + "ffprobe-linux-x64.gz", "25d9b6ccb05e3d9de9e04e31e2506d8dd7f9f0418981965ac6df12e8d3afd067", 29276839, "gz", "ffprobe"},
	}},
	"linux/arm64": {"7.0.2", eugeneOrigin, []asset{
		{eugene + "ffmpeg-linux-arm64.gz", "754a678672298bc68156adff58aa7385a592c2b30b1d0ae8750c45c915c4bac0", 25568691, "gz", "ffmpeg"},
		{eugene + "ffprobe-linux-arm64.gz", "2ab6aba60ee84412dff9188720703376cb4e7aaf7e0b5e43aa8249f2acae5bf8", 25493573, "gz", "ffprobe"},
	}},
	"darwin/amd64": {"6.1.1", eugeneOrigin, []asset{
		{eugene + "ffmpeg-darwin-x64.gz", "929b375c1182d956c51f7ac25e0b2b0411fb01f6f407aa15c9758efeb4242106", 25296431, "gz", "ffmpeg"},
		{eugene + "ffprobe-darwin-x64.gz", "d4da574d6e2e197bd259b47d69cf262df9e312af24ad960444f6d806d3d4c186", 25239438, "gz", "ffprobe"},
	}},
	"darwin/arm64": {"6.0", eugeneOrigin, []asset{
		{eugene + "ffmpeg-darwin-arm64.gz", "8923876afa8db5585022d7860ec7e589af192f441c56793971276d450ed3bbfa", 19246198, "gz", "ffmpeg"},
		{eugene + "ffprobe-darwin-arm64.gz", "d986a8ec7b030899fe66a8a288ed809a3543338705a3ce178cfb85869c5d80be", 19207077, "gz", "ffprobe"},
	}},
	"windows/amd64": {"6.1.1", eugeneOrigin, []asset{
		{eugene + "ffmpeg-win32-x64.gz", "8883a3dffbd0a16cf4ef95206ea05283f78908dbfb118f73c83f4951dcc06d77", 29581307, "gz", "ffmpeg"},
		{eugene + "ffprobe-win32-x64.gz", "f309e6223ad89d2fe54bccd420a7709b66fd27540674e92309578ed491a43c8d", 29521644, "gz", "ffprobe"},
	}},
	// ffmpeg-static has no Windows arm64 build. BtbN keeps the last
	// autobuild of each month; this is November 2026's.
	"windows/arm64": {"n8.1.3", "github.com/BtbN/FFmpeg-Builds autobuild-2026-11-30-12-45", []asset{
		{"https://github.com/BtbN/FFmpeg-Builds/releases/download/autobuild-2026-11-30-12-45/ffmpeg-n8.1.3-1018-g945159fc5b-winarm64-gpl-8.1.zip",
			"2c33782b84f6f6693a6a850a0905cfe570cc49016514c72c4c20b71ae52bfdd8", 137950684, "zip", ""},
	}},
}

// maxBinary bounds one unpacked executable (the real ones are under 200 MB).
const maxBinary = 512 << 20

var httpClient = http.DefaultClient

func platform() string { return runtime.GOOS + "/" + runtime.GOARCH }

// installHint is the next step shown for a missing tool: kx's own pinned
// build of ffmpeg when this platform has one, else the tool's generic hint.
// It names the dry run, not --yes, so the user sees the download first.
func installHint(t exttool.Tool) string {
	if t.Name == exttool.FFmpeg.Name || t.Name == exttool.FFprobe.Name {
		if _, ok := sources[platform()]; ok {
			return "kx doctor --install ffmpeg (a pinned build of ffmpeg and ffprobe into ~/.kx/bin), or your package manager"
		}
	}
	return t.Install
}

func install(ctx context.Context, in *core.Input) (*core.Result, error) {
	if name := strings.ToLower(in.String("install")); name != "ffmpeg" && name != "ffprobe" {
		return nil, core.UsageErr("kx doctor --install ffmpeg (installs ffmpeg and ffprobe); whisper.cpp: see kx doctor whisper",
			"kx installs only ffmpeg, not %q", in.String("install"))
	}
	src, ok := sources[platform()]
	if !ok {
		return nil, core.Errf(core.ExitPrecondition, "install ffmpeg with your package manager", "no pinned ffmpeg build for %s", platform())
	}
	dir := exttool.BinDir(nil)
	if dir == "" {
		return nil, core.Errf(core.ExitPrecondition, "set HOME", "no home directory for ~/.kx/bin")
	}
	var total int64
	for _, a := range src.Assets {
		total += a.Size
	}
	plan := []string{
		fmt.Sprintf("ffmpeg %s for %s, a GPL build from %s", cmp.Or(src.Version, "(version not stated by the source)"), platform(), src.Origin),
		fmt.Sprintf("into %s (searched before PATH; $KX_FFMPEG overrides)", dir),
	}
	for _, a := range src.Assets {
		plan = append(plan, fmt.Sprintf("  %s  %s  sha256 %s", a.URL, fsx.HumanSize(a.Size), a.SHA256[:16]+"…"))
	}
	for _, t := range []exttool.Tool{exttool.FFmpeg, exttool.FFprobe} {
		if p, err := exttool.Find(gate.Free(false), t); err == nil && !strings.HasPrefix(p, dir) {
			plan = append(plan, fmt.Sprintf("note: kx now uses %s %s; after this it uses the %s in %s", p, exttool.Version(ctx, gate.Free(false), t, p), src.Version, dir))
		}
	}
	if !in.Bool("yes") {
		res := &core.Result{Lines: append([]string{"would download " + fsx.HumanSize(total) + ":"}, plan...),
			Footer: []string{"nothing downloaded. next: kx doctor --install ffmpeg --yes"},
			Data:   map[string]any{"downloaded": false, "version": src.Version, "platform": platform(), "bin_dir": dir, "assets": src.Assets}}
		return res, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, core.PathErr(dir, err)
	}
	// All downloads are checked before the first program is put in place.
	files := make([]*os.File, 0, len(src.Assets))
	defer func() {
		for _, f := range files {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	for _, a := range src.Assets {
		f, err := fetch(ctx, a, dir)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	// So are the programs in them.
	var programs []staged
	defer func() {
		for _, p := range programs {
			_ = os.Remove(p.tmp)
		}
	}()
	for i, a := range src.Assets {
		ps, err := unpack(files[i], a, dir)
		programs = append(programs, ps...)
		if err != nil {
			return nil, err
		}
	}
	var written []string
	for _, p := range programs {
		if err := fsx.Rename(p.tmp, p.dst); err != nil {
			next := ""
			if len(written) > 0 {
				next = "run it again; already installed: " + strings.Join(written, ", ")
			}
			return nil, core.Errf(core.ExitFailed, next, "installing %s: %v", p.dst, err)
		}
		written = append(written, p.dst)
	}
	res := &core.Result{Lines: append([]string{"downloaded " + fsx.HumanSize(total) + ", sha256 verified:"}, plan...)}
	for _, s := range Check(ctx, []exttool.Tool{exttool.FFmpeg, exttool.FFprobe}) {
		if !s.Found || !strings.HasPrefix(s.Path, dir) {
			res.Lines = append(res.Lines, fmt.Sprintf("warning: %s resolves to %q, not the one installed (is $KX_%s set?)", s.Name, s.Path, strings.ToUpper(s.Name)))
			continue
		}
		res.Lines = append(res.Lines, fmt.Sprintf("ok       %-7s  %s  %s", s.Name, s.Version, s.Path))
	}
	res.Data = map[string]any{"downloaded": true, "version": src.Version, "platform": platform(), "bin_dir": dir, "files": written}
	return res, nil
}

// stallTime is how long a download may stand still. The whole may take long.
var stallTime = time.Minute

// fetch downloads one asset into a temporary file in dir and checks its size
// and hash. The caller closes and removes the file.
func fetch(ctx context.Context, a asset, dir string) (file *os.File, err error) {
	tmp, err := os.CreateTemp(dir, ".kx-download-*")
	if err != nil {
		return nil, core.PathErr(dir, err)
	}
	defer func() {
		if file == nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := time.AfterFunc(stallTime, func() { // no guard: it only cancels
		cancel(fmt.Errorf("nothing arrived for %s", stallTime))
	})
	defer stalled.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return nil, core.Errf(core.ExitInternal, "", "%v", err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, core.Errf(core.ExitFailed, "check the network, or install ffmpeg with your package manager", "download failed: %v", cmp.Or(context.Cause(ctx), err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, core.Errf(core.ExitFailed, "the pinned build may be gone: install ffmpeg with your package manager, and report it",
			"download %s: HTTP %d", path.Base(a.URL), resp.StatusCode)
	}
	h := sha256.New()
	body := readerFunc(func(p []byte) (int, error) {
		n, err := resp.Body.Read(p)
		stalled.Reset(stallTime)
		return n, err
	})
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(body, a.Size+1))
	if err != nil {
		return nil, core.Errf(core.ExitFailed, "retry", "download %s: %v", path.Base(a.URL), cmp.Or(context.Cause(ctx), err))
	}
	if got := hex.EncodeToString(h.Sum(nil)); n != a.Size || got != a.SHA256 {
		return nil, core.Errf(core.ExitFailed, "nothing was installed; report this: the file at the pinned URL changed",
			"%s does not match its pinned size and sha256 (got %d bytes, sha256 %s)", path.Base(a.URL), n, got)
	}
	return tmp, nil
}

type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// staged is an unpacked program that is not in its place yet.
type staged struct{ tmp, dst string }

// unpack writes the programs of a downloaded asset to temporary files in dir.
// The caller removes them, also those that come with an error.
func unpack(tmp *os.File, a asset, dir string) ([]staged, error) {
	switch a.Kind {
	case "gz":
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return nil, core.Errf(core.ExitInternal, "", "%v", err)
		}
		zr, err := gzip.NewReader(tmp)
		if err != nil {
			return nil, core.Errf(core.ExitFailed, "", "%s: %v", path.Base(a.URL), err)
		}
		p, err := stage(zr, dir, a.Bin)
		if err != nil {
			return nil, err
		}
		return []staged{p}, nil
	case "zip":
		zr, err := zip.NewReader(tmp, a.Size)
		if err != nil {
			return nil, core.Errf(core.ExitFailed, "", "%s: %v", path.Base(a.URL), err)
		}
		var out []staged
		for _, want := range []string{"ffmpeg", "ffprobe"} {
			var f *zip.File
			for _, zf := range zr.File {
				if strings.EqualFold(path.Base(zf.Name), want+".exe") || path.Base(zf.Name) == want {
					f = zf
					break
				}
			}
			if f == nil {
				return out, core.Errf(core.ExitFailed, "", "%s has no %s", path.Base(a.URL), want)
			}
			rc, err := f.Open()
			if err != nil {
				return out, core.Errf(core.ExitFailed, "", "%s: %v", f.Name, err)
			}
			p, err := stage(rc, dir, want)
			_ = rc.Close()
			if err != nil {
				return out, err
			}
			out = append(out, p)
		}
		return out, nil
	}
	return nil, core.Errf(core.ExitInternal, "", "unknown asset kind %q", a.Kind)
}

// stage writes an executable for dir/name(.exe) to a temporary file, so a
// failed install never leaves half a binary behind.
func stage(r io.Reader, dir, name string) (staged, error) {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dst := filepath.Join(dir, name)
	tmp, err := os.CreateTemp(dir, ".kx-"+name+"-*")
	if err != nil {
		return staged{}, core.PathErr(dir, err)
	}
	n, err := io.Copy(tmp, io.LimitReader(r, maxBinary+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxBinary {
		err = errors.New("larger than 512 MB unpacked")
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o755)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return staged{}, core.Errf(core.ExitFailed, "", "installing %s: %v", dst, err)
	}
	return staged{tmp.Name(), dst}, nil
}
