// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// tools puts programs that leave a file behind in the place of ffmpeg, ffprobe and whisper.cpp.
func tools(t *testing.T, root string) (ran string) {
	t.Helper()
	ran = filepath.Join(root, "ran")
	if err := errors.Join(os.MkdirAll(filepath.Join(root, "tools"), 0o755), os.MkdirAll(ran, 0o755)); err != nil {
		t.Fatal(err)
	}
	for name, env := range map[string]string{"ffmpeg": "KX_FFMPEG", "ffprobe": "KX_FFPROBE", "whisper": "KX_WHISPER"} {
		p := filepath.Join(root, "tools", name)
		if runtime.GOOS == "windows" {
			p += ".exe"
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+note("$0", ran)), 0o755); err != nil { //nolint:gosec // it has to be started
			t.Fatal(err)
		}
		t.Setenv(env, p)
	}
	return ran
}

// note is the line of a shell script that writes down its name and its arguments in ran. The file gets its
// name when it is complete: kx ends a program that it does not need any more, also while it is writing.
func note(name, ran string) string {
	return "echo \"" + name + " $*\" > '" + ran + "'/$$.part && mv '" + ran + "'/$$.part '" + ran + "'/$$\n"
}

// Whoever is asked sees the programs, too, and before one of them has looked at the files.
func TestCheckOfMedia(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ran := tools(t, root)
	ws := filepath.Join(root, "ws")
	if err := os.MkdirAll(filepath.Join(ws, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"ws/a.mp4", "ws/sub/b.wav", "ws/m.bin", "out.mp3"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("not a film"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("KX_WHISPER_MODEL", filepath.Join(root, "out.mp3"))
	both := []string{"x ffmpeg", "x ffprobe"}
	for _, tt := range []struct {
		name string
		args []string
		want []string // as in TestCheckSeesAndRefuses; x: start
	}{
		{"probe", []string{"video", "probe", "a.mp4", "../out.mp3"}, []string{"r ws/a.mp4", "r out.mp3", "x ffprobe"}},
		{"frames", []string{"video", "frames", "a.mp4", "-o", "../parts"}, append([]string{"r ws/a.mp4", "w parts/"}, both...)},
		{"sheet", []string{"video", "sheet", "a.mp4", "-o", "s.jpg"}, append([]string{"r ws/a.mp4", "w ws/s.jpg"}, both...)},
		{"sample", []string{"video", "sample", "a.mp4", "--rect", "0,0,1,1"}, append([]string{"r ws/a.mp4"}, both...)},
		{"sample_out", []string{"video", "sample", "a.mp4", "--rect", "0,0,1,1", "-o", "s.csv"}, append([]string{"r ws/a.mp4", "w ws/s.csv"}, both...)},
		{"cut", []string{"video", "cut", "a.mp4", "--from", "1", "-o", "../b.mp4"}, append([]string{"r ws/a.mp4", "w b.mp4"}, both...)},
		{"convert", []string{"video", "convert", "../out.mp3", "-o", "b.wav"}, append([]string{"r out.mp3", "w ws/b.wav"}, both...)},
		{"extract", []string{"video", "audio-extract", "../out.mp3", "-o", "b.wav"}, append([]string{"r out.mp3", "w ws/b.wav"}, both...)},
		{"extract_next_to_it", []string{"video", "audio-extract", "a.mp4"},
			append([]string{"r ws/a.mp4", "w ws/a.m4a", "w ws/a.mp3", "w ws/a.opus", "w ws/a.ogg", "w ws/a.flac", "w ws/a.wav", "w ws/a.mka"}, both...)},
		{"audio_info", []string{"audio", "info", "sub", "../out.mp3"}, append([]string{"r ws/sub/", "r out.mp3"}, both...)},
		{"audio_silence", []string{"audio", "silence", "sub/b.wav"}, append([]string{"r ws/sub/b.wav"}, both...)},
		{"audio_wave", []string{"audio", "wave", "sub/b.wav", "-o", "../w.png"}, append([]string{"r ws/sub/b.wav", "w w.png"}, both...)},
		{"audio_spectro", []string{"audio", "spectro", "sub/b.wav", "-o", "s.png"}, append([]string{"r ws/sub/b.wav", "w ws/s.png"}, both...)},
		{"transcribe", []string{"audio", "transcribe", "sub/b.wav", "--model", "m.bin"}, append(append([]string{"r ws/sub/b.wav"}, both...), "r ws/m.bin", "x whisper")},
		{"transcribe_model_of_the_environment", []string{"audio", "transcribe", "sub/b.wav"}, append(append([]string{"r ws/sub/b.wav"}, both...), "r out.mp3", "x whisper")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			check := func(_ context.Context, g *gate.Gate) error {
				for _, a := range g.Accesses() {
					if a.Kind == gate.Run {
						name, _, _ := strings.Cut(filepath.Base(a.Target), ".")
						if got = append(got, "x "+name); !a.Tool || a.Args != nil || filepath.Dir(a.Target) != filepath.Join(root, "tools") {
							t.Errorf("%+v", a)
						}
						continue
					}
					rel, err := filepath.Rel(root, a.Target)
					if err != nil {
						t.Error(err)
					}
					s := map[gate.Kind]string{gate.Read: "r ", gate.Write: "w "}[a.Kind] + filepath.ToSlash(rel)
					if a.Tree {
						s += "/"
					}
					got = append(got, s)
				}
				return errors.New("the user said no")
			}
			before := below(t, root)
			o := core.Exec(t.Context(), app.Registry(), tt.args, core.Env{Dir: ws, Check: check})
			if !slices.Equal(got, tt.want) {
				t.Errorf("asked for %q; want %q", got, tt.want)
			}
			if o.Code != core.ExitPrecondition || o.Stderr != "error: the user said no\n" || o.Stdout != "" {
				t.Errorf("exit %d, %q, %q", o.Code, o.Stdout, o.Stderr)
			}
			if after := below(t, root); !slices.Equal(before, after) {
				t.Errorf("the folder has now %q", after)
			}
		})
	}
	if s := calls(t, ran); s != "" {
		t.Errorf("started:\n%s", s)
	}
}

// calls returns the lines that the programs of tools have left, and removes them. Each one has written a file of
// its own, since two of them can run at the same time, and their lines are long.
func calls(t *testing.T, ran string) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(ran, "*[0-9]"))
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}
	return all.String()
}

// Programs get the places that were checked, not the links that were given.
func TestMediaToolsGetTheTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as programs")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ran := tools(t, root)
	ws := filepath.Join(root, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	// A film to ffprobe, so that ffmpeg is started, too.
	const film = `{"format": {"format_long_name": "Film", "duration": "2", "size": "9"}, "streams": [
{"index": 0, "codec_type": "video", "codec_name": "h264", "width": 8, "height": 8, "avg_frame_rate": "5/1"},
{"index": 1, "codec_type": "audio", "codec_name": "aac", "sample_rate": "8000", "channels": 1}]}`
	probe := "#!/bin/sh\n" + note("ffprobe", ran) + "cat <<'X'\n" + film + "\nX\n"
	sound := append([]byte("RIFF\x24\x20\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x00\x20\x00\x00"), make([]byte, 8192)...)
	if err := errors.Join(os.WriteFile(os.Getenv("KX_FFPROBE"), []byte(probe), 0o755), //nolint:gosec // it has to be started
		os.WriteFile(filepath.Join(root, "film.mp4"), []byte("not a film"), 0o600), os.WriteFile(filepath.Join(ws, "a.wav"), sound, 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Symlink("../film.mp4", filepath.Join(ws, "link.mp4")), os.Symlink("../new", filepath.Join(ws, "o.mp4"))); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	for _, tt := range []struct {
		args    []string
		started string // in the order of the alphabet
	}{
		{[]string{"video", "probe", "link.mp4"}, "ffprobe"},
		{[]string{"video", "frames", "link.mp4", "-o", "parts"}, "ffmpeg ffprobe"},
		{[]string{"video", "sheet", "link.mp4", "-o", "s.jpg"}, "ffmpeg ffprobe"},
		{[]string{"video", "sample", "link.mp4", "--rect", "0,0,1,1"}, "ffmpeg ffprobe"},
		{[]string{"video", "cut", "link.mp4", "-o", "o.mp4"}, "ffmpeg ffprobe"},
		{[]string{"audio", "silence", "link.mp4"}, "ffmpeg ffprobe"},
		{[]string{"audio", "transcribe", "a.wav", "--model", "link.mp4"}, "whisper"},
	} {
		core.Exec(t.Context(), app.Registry(), tt.args, core.Env{Dir: ws, Check: func(context.Context, *gate.Gate) error { return nil }})
		var started []string
		for line := range strings.Lines(calls(t, ran)) {
			name, given, _ := strings.Cut(line, " ")
			started = append(started, filepath.Base(name))
			if named := filepath.Join(root, "film.mp4"); !strings.Contains(given, named) && !strings.HasSuffix(given, "file:"+filepath.Join(root, "new")+"\n") || strings.Contains(given, ws+"/") {
				t.Errorf("%q: %s", tt.args, line) // new is read back, by where the link o.mp4 leads
			}
		}
		slices.Sort(started)
		if got := strings.Join(slices.Compact(started), " "); got != tt.started {
			t.Errorf("%q: started %s, want %s", tt.args, got, tt.started)
		}
	}
}
