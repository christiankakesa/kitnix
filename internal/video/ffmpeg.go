// SPDX-License-Identifier: Apache-2.0

package video

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// findTool returns a tool's path, or exit 5 with how to get it.
func findTool(t exttool.Tool) (string, error) {
	p, err := exttool.Find(t)
	if err == nil {
		return p, nil
	}
	if errors.Is(err, exttool.ErrNotFound) {
		return "", core.Errf(core.ExitToolMissing, "kx doctor --install ffmpeg (a pinned build of ffmpeg and ffprobe into ~/.kx/bin), or your package manager",
			"%s not found; kx video needs it", t.Name)
	}
	return "", core.Errf(core.ExitToolMissing, exttool.Next(t, err), "%v", err)
}

// fileArg turns a path into an input or output argument ffmpeg reads as a
// plain file: the file: protocol stops a name starting with '-' or
// containing ':' from being taken as an option or a protocol. ffmpeg does not
// expand '%' patterns for single-file inputs and outputs written this way.
func fileArg(p string) string { return "file:" + fsx.Whole(p) }

// inputArgs are the arguments for an input file. ffmpeg takes a%d.png for the
// name of a numbered series, unless it is told not to.
func inputArgs(p string) []string {
	if strings.Contains(fsx.Whole(p), "%") {
		switch strings.ToLower(filepath.Ext(p)) {
		case ".png", ".jpg", ".jpeg", ".jpe", ".webp", ".bmp", ".tif", ".tiff", ".ppm", ".pgm", ".pbm", ".pnm", ".pam", ".pfm",
			".tga", ".dpx", ".exr", ".hdr", ".jp2", ".j2k", ".j2c", ".jls", ".ljpg", ".jxl", ".qoi", ".pcx", ".sgi", ".ras", ".sun", ".xbm", ".xpm", ".xwd", ".dds":
			return []string{"-pattern_type", "none", "-i", fileArg(p)}
		}
	}
	return []string{"-i", fileArg(p)}
}

// runTool runs ffmpeg or ffprobe with a timeout. Failures carry the tool's own message.
func runTool(ctx context.Context, g *gate.Gate, path string, timeout time.Duration, args ...string) ([]byte, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var stdout, stderr bytes.Buffer
	cmd, err := g.Tool(ctx, path, args...)
	if err != nil {
		return nil, core.PathErr(filepath.Base(path), err)
	}
	exttool.InOwnFolder(exttool.FFmpeg, cmd)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 2 * time.Second // for a wrapper script that leaves its child behind
	if err = cmd.Run(); err == nil {
		return stdout.Bytes(), nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, core.Errf(core.ExitTimeout, "raise --timeout", "%s did not finish in %s", filepath.Base(path), timeout)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	msg := strings.TrimSpace(stderr.String())
	if i := strings.LastIndex(msg, "\n"); i >= 0 && len(msg) > 300 {
		msg = msg[i+1:] // the last line says what failed
	}
	return nil, core.Errf(core.ExitFailed, "", "%s failed: %s", filepath.Base(path), core.ClipLine(msg, 300))
}

// encoders caches `ffmpeg -encoders` per executable: a long-lived kx mcp
// sees a newly installed ffmpeg, which has a new path.
var encoders sync.Map // path -> string

// hasEncoder reports whether ffmpeg was built with an encoder.
func hasEncoder(ctx context.Context, in *core.Input, name string) (bool, error) {
	p, err := findTool(exttool.FFmpeg)
	if err != nil {
		return false, err
	}
	list, ok := encoders.Load(p)
	if !ok {
		limit := 30 * time.Second
		if t := in.Duration("timeout"); t > 0 {
			limit = min(limit, t)
		}
		out, err := runTool(ctx, in.Gate, p, limit, "-hide_banner", "-encoders")
		if err != nil {
			return false, err
		}
		list, _ = encoders.LoadOrStore(p, string(out))
	}
	return strings.Contains(list.(string), " "+name+" "), nil
}

var clockRe = regexp.MustCompile(`^(?:(\d+):)?(\d+):(\d+(?:\.\d+)?)$`)

// ParseTime reads 90, 90.5, 1:30, 1:02:03.5, or a Go duration (2s, 1m30s,
// 500ms) as seconds.
func ParseTime(s string) (float64, error) {
	s = strings.TrimSpace(s)
	const most = 1e9 // 30 years: no sum or product overflows
	if f, err := strconv.ParseFloat(s, 64); err == nil && f >= 0 && f <= most {
		return f, nil
	}
	if m := clockRe.FindStringSubmatch(s); m != nil {
		h, _ := strconv.ParseFloat("0"+m[1], 64)
		mi, _ := strconv.ParseFloat(m[2], 64)
		sec, _ := strconv.ParseFloat(m[3], 64)
		if f := h*3600 + mi*60 + sec; f <= most {
			return f, nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil && d >= 0 {
		return d.Seconds(), nil
	}
	return 0, fmt.Errorf("bad time %q: use 90, 1:30, 1:02:03.5 or 2s, 1m30s", s)
}

// clock formats seconds as m:ss.mmm, or h:mm:ss.mmm from an hour.
func clock(sec float64) string {
	ms := int64(math.Round(sec * 1000))
	h, m := ms/3600000, ms/60000%60
	s := float64(ms%60000) / 1000
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%06.3f", h, m, s)
	}
	return fmt.Sprintf("%d:%06.3f", m, s)
}

// secArg formats seconds for ffmpeg's -ss/-to.
func secArg(sec float64) string { return strconv.FormatFloat(sec, 'f', 3, 64) }
