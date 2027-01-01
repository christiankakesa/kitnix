// SPDX-License-Identifier: Apache-2.0

package kap_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/testutil"
	"github.com/christiankakesa/kitnix/kap"
	"github.com/christiankakesa/kitnix/kap/files"
	"github.com/christiankakesa/kitnix/kap/media"
)

// mediaBox has the tools for media, and those for files.
func mediaBox(t testing.TB, o kap.Options) *kap.Box {
	t.Helper()
	b, err := kap.New(o, media.All(), files.All())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fakes are programs in the place of ffmpeg, ffprobe and whisper.cpp, in an environment that has them.
// Each one adds its name and the folder that it starts in to the file ran, and has text as its output.
func fakes(t testing.TB, root, text string) (env []string, ran string) {
	t.Helper()
	ran = filepath.Join(root, "ran")
	env = []string{"HOME=" + root, "USERPROFILE=" + root, "KAP_TEST_RAN=" + ran, "KAP_TEST_TEXT=" + text}
	for _, name := range []string{"ffmpeg", "ffprobe", "whisper"} {
		p, script := filepath.Join(root, "programs", name), "#!/bin/sh\necho \""+name+" in $(pwd -P)\" >> \"$KAP_TEST_RAN\"\necho \"$KAP_TEST_TEXT\"\n"
		if runtime.GOOS == "windows" {
			p = testutil.SelfAs(t, p)
		} else if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(script), 0o755)); err != nil { //nolint:gosec // it has to be started
			t.Fatal(err)
		}
		env = append(env, "KX_"+strings.ToUpper(name)+"="+p)
	}
	return env, ran
}

// On Windows, copies of this test are the fakes.
func TestMain(m *testing.M) {
	name := testutil.Name()
	if name != "ffmpeg" && name != "ffprobe" && name != "whisper" {
		os.Exit(m.Run())
	}
	dir, err := os.Getwd()
	f, err2 := os.OpenFile(os.Getenv("KAP_TEST_RAN"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if errors.Join(err, err2) != nil {
		os.Exit(1)
	}
	fmt.Fprintln(f, name, "in", dir)
	f.Close()
	fmt.Println(os.Getenv("KAP_TEST_TEXT"))
}

// A program can load code from the folder that it starts in, as whisper.cpp does. So none starts in the
// folder of the calls, nor in that of the process.
func TestMediaStartsElsewhere(t *testing.T) {
	t.Parallel()
	root, ws := workspace(t)
	env, ran := fakes(t, root, `{"format": {"format_name": "x", "format_long_name": "x"}, "streams": [{"codec_type": "video", "width": 4, "height": 2}]}`)
	if err := errors.Join(os.WriteFile(filepath.Join(ws, "a.mp4"), []byte("no film"), 0o600), os.WriteFile(filepath.Join(ws, "a.wav"), wav(), 0o600), os.WriteFile(filepath.Join(ws, "m.bin"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	b := mediaBox(t, kap.Options{Dir: ws, Env: env, Check: all})
	b.Do(t.Context(), "video", []byte(`{"action": "probe", "path": "a.mp4"}`))
	b.Do(t.Context(), "video", []byte(`{"action": "cut", "path": "a.mp4", "out": "b.mp4"}`))
	b.Do(t.Context(), "audio", []byte(`{"action": "transcribe", "path": ["a.wav"], "model": "m.bin"}`))
	media.Programs(t.Context(), env)
	text, err := os.ReadFile(ran)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for line := range strings.Lines(strings.ReplaceAll(string(text), "\r\n", "\n")) {
		name, dir, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " in ")
		if got[name]++; dir != filepath.Join(root, "programs") {
			t.Errorf("%s starts in %s", name, dir)
		}
	}
	if got["ffmpeg"] < 2 || got["ffprobe"] < 3 || got["whisper"] < 2 {
		t.Errorf("not all have run: %v", got)
	}
}

// wav is a second of silence.
func wav() []byte {
	return append([]byte("RIFF\x64\x1f\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data\x40\x1f\x00\x00"), bytes.Repeat([]byte{128}, 8000)...)
}

// The host is told of each program that kap may start, and none of them runs if it does not agree.
func TestMediaCheck(t *testing.T) {
	t.Parallel()
	root, ws := workspace(t)
	env, ran := fakes(t, root, "version 7")
	for name, text := range map[string]string{"a.mp4": "no film", "a.wav": string(wav()), "m.bin": "a model", "a.svg": `<svg xmlns="http://www.w3.org/2000/svg" width="4" height="2"/>`} {
		if err := os.WriteFile(filepath.Join(ws, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for call, want := range map[[2]string]string{
		{"video", `{"action": "probe", "path": "a.mp4"}`}:                                 "read a.mp4; tool ffprobe",
		{"video", `{"action": "cut", "path": "a.mp4", "out": "b.mp4"}`}:                   "read a.mp4; write b.mp4; tool ffmpeg; tool ffprobe",
		{"audio", `{"action": "info", "path": ["a.wav"]}`}:                                "read a.wav; tool ffmpeg; tool ffprobe",
		{"audio", `{"action": "transcribe", "path": ["a.wav"], "model": "m.bin"}`}:        "read a.wav; tool ffmpeg; tool ffprobe; read m.bin; tool whisper.cpp",
		{"svg", `{"action": "render", "path": "a.svg", "out": "a.png"}`}:                  "read a.svg; write a.png",
		{"img", `{"action": "info", "path": ["../out/secret.txt"]}`}:                      "read ../out/secret.txt",
		{"psd", `{"action": "export", "path": "../out/secret.txt", "out": "../out/new"}`}: "read ../out/secret.txt; write ../out/new",
	} {
		var told []string
		b := mediaBox(t, kap.Options{Dir: ws, Env: env, Check: func(_ context.Context, c kap.Call) error {
			for _, a := range c.Access {
				s := string(a.Kind) + " " + filepath.ToSlash(a.Given)
				if a.Kind == kap.Run {
					s = "tool " + a.Given
					if want := filepath.Join(root, "programs"); !a.Tool || len(a.Args) > 0 || a.Inside || filepath.Dir(a.Target) != want {
						t.Errorf("%s: told %+v, want one in %s", call, a, want)
					}
				} else if a.Tool || a.Inside == strings.HasPrefix(a.Given, "..") {
					t.Errorf("%s: told %+v", call, a)
				}
				told = append(told, s)
			}
			return errors.New("no")
		}})
		res := b.Do(t.Context(), call[0], []byte(call[1]))
		if got := strings.Join(told, "; "); res.Exit != 4 || got != want {
			t.Errorf("%s: exit %d, told %q, want %q; %s", call, res.Exit, got, want, res.Text)
		}
	}
	if b, err := os.ReadFile(ran); err == nil {
		t.Errorf("started without an agreement: %s", b)
	}

	// Without a check, files are read, and no program is started.
	b := mediaBox(t, kap.Options{Dir: ws, Env: env})
	for call, want := range map[[2]string]string{
		{"img", `{"action": "info", "path": ["."]}`}:                     "",
		{"video", `{"action": "probe", "path": "a.mp4"}`}:                "does not allow video to start programs: ffprobe",
		{"svg", `{"action": "render", "path": "a.svg", "out": "a.png"}`}: "does not allow svg to change files: a.png",
	} {
		if res := b.Do(t.Context(), call[0], []byte(call[1])); want == "" && res.Exit > 1 || want != "" && (res.Exit != 4 || !strings.Contains(res.Text, want)) {
			t.Errorf("%s: exit %d, %q, want %q", call, res.Exit, res.Text, want)
		}
	}
	// What kap reads by itself needs no program.
	if res := mediaBox(t, kap.Options{Dir: ws, Env: []string{}}).Do(t.Context(), "audio", []byte(`{"action": "info", "path": ["a.wav"]}`)); res.Exit != 0 || !strings.Contains(res.Text, "1.00 s") && !strings.Contains(res.Text, "0:01") {
		t.Errorf("exit %d, %s", res.Exit, res.Text)
	}
	if b, err := os.ReadFile(ran); err == nil {
		t.Errorf("started without a check: %s", b)
	}
}

// A tool that is not there, or whose path is wrong, is the same for a model as in kx.
func TestMediaWithoutPrograms(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	if err := os.WriteFile(filepath.Join(ws, "a.mp4"), []byte("no film"), 0o600); err != nil {
		t.Fatal(err)
	}
	for want, env := range map[string][]string{
		"ffprobe not found":         {},
		"is not an executable file": {"KX_FFPROBE=" + ws},
		"is not an absolute path":   {"KX_FFPROBE=bin/ffprobe"},
	} {
		told := 0
		b := mediaBox(t, kap.Options{Dir: ws, Env: env, Check: func(_ context.Context, c kap.Call) error { told = len(c.Access); return nil }})
		if res := b.Do(t.Context(), "video", []byte(`{"action": "probe", "path": "a.mp4"}`)); res.Exit != 5 || !strings.Contains(res.Text, want) || told != 1 {
			t.Errorf("exit %d, told of %d, want %q: %s", res.Exit, told, want, res.Text)
		}
	}
}

// film makes a short film with the ffmpeg of this computer, and returns an environment that has it.
func film(t testing.TB, path string) (env []string) {
	t.Helper()
	env = kap.DefaultEnv()
	for _, p := range media.Programs(t.Context(), env) {
		if p.Name == "whisper.cpp" {
			continue
		}
		if p.Err != nil {
			t.Skip(p.Name, p.Err)
		}
		if p.Name == "ffmpeg" {
			cmd := exec.CommandContext(t.Context(), p.Path, "-v", "error", "-f", "lavfi", "-i", "testsrc=d=1:s=64x48:r=5", "-f", "lavfi", "-i", "sine=d=0.5", "-c:v", "mpeg2video", "-c:a", "mp2", "-f", "mpegts", path)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
		}
	}
	return env
}

// ffmpeg goes by what is in a file. A list of other files would take it to places that nobody was told
// of: to files outside, and to servers.
func TestPlaylists(t *testing.T) {
	t.Parallel()
	root, ws := workspace(t)
	env := film(t, filepath.Join(root, "out", "film.ts"))
	server := newSite(t, goesTo("the server"))
	data, err := os.ReadFile(filepath.Join(root, "out", "film.ts"))
	if err != nil {
		t.Fatal(err)
	}
	hls := "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:2\n#EXTINF:1.0,\n%s\n#EXT-X-ENDLIST\n"
	dash := `<?xml version="1.0"?><MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT1S" minBufferTime="PT1S" profiles="urn:mpeg:dash:profile:isoff-on-demand:2011"><Period><AdaptationSet mimeType="video/mp4"><Representation id="1" bandwidth="1000" codecs="avc1" width="64" height="48"><BaseURL>%s</BaseURL></Representation></AdaptationSet></Period></MPD>`
	sdp := "v=0\no=- 0 0 IN IP4 127.0.0.1\ns=x\nc=IN IP4 127.0.0.1\nt=0 0\nm=video 18998 RTP/AVP 96\na=rtpmap:96 H264/90000\n"
	lists := map[string]string{
		"a.m3u8": fmt.Sprintf(hls, "../out/film.ts"), "b.m3u8": fmt.Sprintf(hls, server.URL+"/a.ts"), "c.m3u8": fmt.Sprintf(hls, "film.ts"),
		"d.mp4": fmt.Sprintf(dash, "../out/film.ts"), "e.mpd": fmt.Sprintf(dash, server.URL+"/a.mp4"),
		"f.mp4": "ffconcat version 1.0\nfile film.ts\n", "g.txt": "ffconcat version 1.0\nfile film.ts\n",
		"h.sdp": sdp, "i.mp4": sdp, "j.y": "a plane", "k%d.Y": "a plane", "l.idx": "# VobSub index file, v7\n",
	}
	b := mediaBox(t, kap.Options{Dir: ws, Env: env, Check: all})
	if err := errors.Join(os.WriteFile(filepath.Join(ws, "film.ts"), data, 0o600), os.WriteFile(filepath.Join(ws, "l.sub"), data, 0o600)); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for name, text := range lists {
		if err := os.WriteFile(filepath.Join(ws, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, call := range [][2]string{
			{"video", `{"action": "probe", "path": "%s"}`}, {"video", `{"action": "sheet", "path": "%s", "out": "%s.jpg"}`},
			{"audio", `{"action": "wave", "path": ["%s"]}`}, {"video", `{"action": "convert", "path": "%s", "out": "%s.mp4"}`},
		} {
			wg.Go(func() {
				res := b.Do(t.Context(), call[0], []byte(strings.ReplaceAll(call[1], "%s", name)))
				if res.Exit != 4 || !strings.Contains(res.Text, "open more files") && !strings.Contains(res.Text, "open other files") {
					t.Errorf("%s %s: exit %d, %s", call, name, res.Exit, res.Text)
				}
			})
		}
	}
	wg.Wait()
	if n := server.connections.Load(); n > 0 {
		t.Errorf("%d connections", n)
	}
	// The film itself is read, by each of them.
	for call, want := range map[[2]string]string{
		{"video", `{"action": "probe", "path": "film.ts"}`}: "64x48", {"video", `{"action": "probe", "path": "../out/film.ts"}`}: "64x48",
		{"video", `{"action": "sheet", "path": "film.ts", "out": "film.jpg"}`}: "ok film.jpg", {"audio", `{"action": "info", "path": ["film.ts"]}`}: "mono",
		{"video", `{"action": "cut", "path": "film.ts", "from": "0", "to": "0.5", "out": "half.ts"}`}: "ok half.ts",
	} {
		if res := b.Do(t.Context(), call[0], []byte(call[1])); res.Exit != 0 || !strings.Contains(res.Text, want) {
			t.Errorf("%s: exit %d, %s", call, res.Exit, res.Text)
		}
	}
}

// ffprobe and ffmpeg can be of two versions, and then only the second may refuse a file.
func TestOnlyFFmpegRefuses(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as programs")
	}
	root, ws := workspace(t)
	probe, mpeg := filepath.Join(root, "ffprobe"), filepath.Join(root, "ffmpeg")
	info := `{"format": {"format_name": "x", "format_long_name": "x", "duration": "1"}, "streams": [{"codec_type": "video", "width": 4, "height": 2, "avg_frame_rate": "5/1"}, {"codec_type": "audio", "sample_rate": "8000", "channels": 1}]}`
	refuses := "#!/bin/sh\nwhile [ $# -gt 0 ]; do\n\tif [ \"$1\" = -format_whitelist ]; then echo \"[in @ 0x1] Format not on whitelist '$2'\" >&2; exit 1; fi\n\tshift\ndone\necho ' V..... libx264 '\n"
	if err := errors.Join(os.WriteFile(probe, []byte("#!/bin/sh\necho '"+info+"'\n"), 0o755), os.WriteFile(mpeg, []byte(refuses), 0o755), //nolint:gosec // they have to be started
		os.WriteFile(filepath.Join(ws, "a.mp4"), []byte("no film"), 0o600)); err != nil {
		t.Fatal(err)
	}
	b := mediaBox(t, kap.Options{Dir: ws, Check: all, Env: append(kap.DefaultEnv(), "KX_FFMPEG="+mpeg, "KX_FFPROBE="+probe)})
	for _, call := range [][2]string{
		{"video", `{"action": "convert", "path": "a.mp4", "out": "b.mp4"}`}, {"video", `{"action": "sheet", "path": "a.mp4", "out": "b.jpg"}`},
		{"video", `{"action": "frames", "path": "a.mp4", "out": "c"}`}, {"audio", `{"action": "wave", "path": ["a.mp4"]}`},
		{"video", `{"action": "sample", "path": "a.mp4", "rect": ["0,0,2,2"]}`},
	} {
		if res := b.Do(t.Context(), call[0], []byte(call[1])); res.Exit != 4 || !strings.Contains(res.Text, "open more files\nnext: name the media files themselves") || len(res.Text) > 300 {
			t.Errorf("%s: exit %d, %s", call, res.Exit, res.Text)
		}
	}
}

// On Windows, a part of a file name can be a command for a batch file. So none is started, and the text says why.
func TestToolsThatAreBatchFiles(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "windows" {
		t.Skip("there are batch files on Windows only")
	}
	root, ws := workspace(t)
	if err := errors.Join(os.WriteFile(filepath.Join(ws, "a.mp4"), []byte("no film"), 0o600), os.WriteFile(filepath.Join(ws, "a.wav"), wav(), 0o600), os.WriteFile(filepath.Join(ws, "m.bin"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	env, inPath := []string{"HOME=" + root, "USERPROFILE=" + root}, []string{"HOME=" + root, "USERPROFILE=" + root, "PATH=" + root, "PATHEXT=.EXE;.CMD"}
	for name, file := range map[string]string{"ffmpeg": "ffmpeg", "ffprobe": "ffprobe", "whisper": "whisper-cli"} {
		p, text := filepath.Join(root, file), []byte("@echo x > \""+filepath.Join(root, "ran")+"\"\r\n")
		if err := errors.Join(os.WriteFile(p, nil, 0o600), os.WriteFile(p+".bat", text, 0o600), os.WriteFile(p+".cmd", text, 0o600)); err != nil {
			t.Fatal(err)
		}
		env = append(env, "KX_"+strings.ToUpper(name)+"="+p) // to which Windows adds .bat
	}
	for _, env := range [][]string{env, inPath} {
		b := mediaBox(t, kap.Options{Dir: ws, Check: all, Env: env})
		for _, tt := range [][3]string{
			{"video", `{"action": "probe", "path": "a.mp4"}`, "KX_FFPROBE"},
			{"audio", `{"action": "wave", "path": ["a.mp4"]}`, "KX_FFMPEG"},
			{"audio", `{"action": "transcribe", "path": ["a.wav"], "model": "m.bin"}`, "KX_WHISPER"},
		} {
			if res := b.Do(t.Context(), tt[0], []byte(tt[1])); res.Exit != 5 || !strings.Contains(res.Text, "is a batch file, to which kx cannot give every file name\nnext: set "+tt[2]+" to the program itself, which is an .exe") {
				t.Errorf("%s: exit %d, %s", tt, res.Exit, res.Text)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(root, "ran")); err == nil {
		t.Error("a batch file was started")
	}
}

// Programs says what is there, and what is wrong with the rest.
func TestPrograms(t *testing.T) {
	root := t.TempDir()
	env, _ := fakes(t, root, "version 7.1")
	t.Setenv("KX_FFMPEG", "nothing") // that of the process does not count
	t.Setenv("PATH", filepath.Join(root, "programs")+string(os.PathListSeparator)+os.Getenv("PATH"))
	list := media.Programs(t.Context(), append(env, "KX_FFPROBE="+root))
	if len(list) != 3 || list[0].Name != "ffmpeg" || list[1].Name != "ffprobe" || list[2].Name != "whisper.cpp" {
		t.Fatalf("%+v", list)
	}
	for i, p := range list {
		if found := i != 1; (p.Err == nil) != found || (p.Path != "") != found || found && p.Version != "7.1" {
			t.Errorf("%+v", p)
		}
	}
	for _, p := range media.Programs(t.Context(), []string{}) {
		if p.Err == nil || p.Path != "" {
			t.Errorf("in an empty environment: %+v", p)
		}
	}
	// That of the process does not count for a ctx that has ended, either.
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	for _, p := range media.Programs(ended, []string{}) {
		if !errors.Is(p.Err, context.Canceled) || p.Path != "" || p.Name == "" {
			t.Errorf("too late: %+v", p)
		}
	}
	// nil is for DefaultEnv, which has KX_FFMPEG.
	if p := media.Programs(t.Context(), nil)[0]; p.Err == nil || !strings.Contains(p.Err.Error(), "KX_FFMPEG=nothing is not an absolute path") {
		t.Errorf("without an environment: %+v", p)
	}
}

// A program that hangs does not hold up the host, and nothing of it is left. It gets Env, and no more.
func TestProgramsHang(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as programs")
	}
	root := t.TempDir()
	t.Setenv("HOST_KEY", "hidden")
	left, hangs, tells := filepath.Join(root, "left"), filepath.Join(root, "hangs"), filepath.Join(root, "tells")
	if err := errors.Join(os.WriteFile(hangs, []byte("#!/bin/sh\n(sleep 2; echo x > '"+left+"') &\nsleep 30\n"), 0o755), //nolint:gosec // it has to be started
		os.WriteFile(tells, []byte("#!/bin/sh\necho \"version [$HOST_KEY]\"\n"), 0o755)); err != nil { //nolint:gosec // it has to be started
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	list := media.Programs(ctx, append(kap.DefaultEnv(), "KX_FFMPEG="+hangs, "KX_WHISPER="+tells))
	if took := time.Since(start); took > 3*time.Second || list[0].Err != nil || list[0].Version != "unknown" || list[2].Version != "[]" {
		t.Errorf("after %v: %+v", took, list)
	}
	time.Sleep(time.Until(start.Add(2500 * time.Millisecond)))
	if _, err := os.Stat(left); err == nil {
		t.Error("what the program has started went on")
	}
}

// The end of ctx ends a call with what it has started, and the text does not ask for more time.
func TestMediaStops(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as programs")
	}
	root, ws := workspace(t)
	hangs := filepath.Join(root, "hangs")
	if err := errors.Join(os.WriteFile(hangs, []byte("#!/bin/sh\nsleep 30 &\nsleep 30\n"), 0o755), //nolint:gosec // it has to be started
		os.WriteFile(filepath.Join(ws, "a.mp4"), []byte("no film"), 0o600), os.WriteFile(filepath.Join(ws, "a.wav"), wav(), 0o600), os.WriteFile(filepath.Join(ws, "m.bin"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	b := mediaBox(t, kap.Options{Dir: ws, Check: all, Env: append(kap.DefaultEnv(), "KX_FFMPEG="+hangs, "KX_FFPROBE="+hangs, "KX_WHISPER="+hangs)})
	for call, args := range map[string]string{"video": `{"action": "probe", "path": "a.mp4"}`, "audio": `{"action": "transcribe", "path": ["a.wav"], "model": "m.bin"}`} {
		for name, end := range map[string]func() (context.Context, context.CancelFunc){
			"canceled": func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(t.Context())
				time.AfterFunc(300*time.Millisecond, cancel)
				return ctx, cancel
			},
			"out of time": func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(t.Context(), 300*time.Millisecond)
			},
		} {
			ctx, cancel := end()
			start, want := time.Now(), 6
			if name == "canceled" {
				want = 7
			}
			res := b.Do(ctx, call, []byte(args))
			cancel()
			if took := time.Since(start); took > 4*time.Second || res.Exit != want || !strings.Contains(res.Text, "stopped before the end") || strings.Contains(res.Text, "timeout") {
				t.Errorf("%s, %s: exit %d after %v, %s", call, name, res.Exit, took, res.Text)
			}
		}
	}
}

// What is there already is shown, also if the host ends the call.
func TestMediaStopsInPart(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as programs")
	}
	root, ws := workspace(t)
	hangs := filepath.Join(root, "hangs")
	if err := errors.Join(os.WriteFile(hangs, []byte("#!/bin/sh\nsleep 30\n"), 0o755), //nolint:gosec // it has to be started
		os.WriteFile(filepath.Join(ws, "a.wav"), wav(), 0o600), os.WriteFile(filepath.Join(ws, "b.wma"), []byte("?"), 0o600)); err != nil {
		t.Fatal(err)
	}
	b := mediaBox(t, kap.Options{Dir: ws, Check: all, Env: append(kap.DefaultEnv(), "KX_FFMPEG="+hangs, "KX_FFPROBE="+hangs)})
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	res := b.Do(ctx, "audio", []byte(`{"action": "info", "path": ["a.wav", "b.wma"]}`))
	if res.Exit != 6 || !strings.Contains(res.Text, "a.wav: ") || !strings.Contains(res.Text, "b.wma: stopped before the end") || !strings.Contains(res.Text, "next: give fewer files") || strings.Contains(res.Text, "timeout") {
		t.Errorf("exit %d, %s", res.Exit, res.Text)
	}
}

// Many calls at the same time give what each of them gives alone.
func TestMediaAtOnce(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	if err := os.WriteFile(filepath.Join(ws, "a.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="9" height="9"/></svg>`), 0o600); err != nil {
		t.Fatal(err)
	}
	b := mediaBox(t, kap.Options{Dir: ws, Check: all, Env: []string{}})
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			for _, call := range [][2]string{{"svg", `{"action": "render", "path": "a.svg", "out": "%d.png"}`}, {"img", `{"action": "resize", "path": ["%d.png"], "max": 10, "out": "%d-small.webp"}`}, {"img", `{"action": "info", "path": ["%d-small.webp"]}`}} {
				if res := b.Do(t.Context(), call[0], []byte(strings.ReplaceAll(call[1], "%d", fmt.Sprint(i)))); res.Exit != 0 || !strings.Contains(res.Text, "x") {
					t.Errorf("%s, %d: exit %d, %s", call, i, res.Exit, res.Text)
				}
			}
			if res, err := os.ReadFile(filepath.Join(ws, fmt.Sprintf("%d-small.webp", i))); err != nil || !bytes.HasPrefix(res, []byte("RIFF")) {
				t.Errorf("%d: %v", i, err)
			}
		})
	}
	wg.Wait()
}

// The import teaches the package image some formats. The documentation names them.
func TestImageFormats(t *testing.T) {
	for want, text := range map[string]string{
		"gif":  "R0lGODlhAQABAIAAAAAAAP///yH5BAAAAAAALAAAAAABAAEAAAICRAEAOw==",
		"png":  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
		"webp": "UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==",
	} {
		b, err := base64.StdEncoding.DecodeString(text)
		if err != nil {
			t.Fatal(err)
		}
		if _, got, err := image.DecodeConfig(bytes.NewReader(b)); err != nil || got != want {
			t.Errorf("%s: %q, %v", want, got, err)
		}
	}
	if _, _, err := image.DecodeConfig(strings.NewReader("BM" + strings.Repeat("\x00", 60))); !errors.Is(err, image.ErrFormat) {
		t.Errorf("another format: %v", err)
	}
}
