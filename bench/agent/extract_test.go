// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"os/exec"
	"testing"
)

// The values that barCheck wants must be those in the video, whichever way an
// agent takes a picture every half second.
func TestBarFromTheVideo(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("KX_REQUIRE_FFMPEG") == "1" {
			t.Fatal("ffmpeg required here (KX_REQUIRE_FFMPEG=1)")
		}
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	if err := barSetup(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	// One line of pixels through the bar, as red, green, blue.
	const crop = "format=rgb24,crop=300:1:40:40"
	pixels := func(args ...string) []byte {
		t.Helper()
		args = append([]string{"-loglevel", "error"}, append(args, "-f", "rawvideo", "-pix_fmt", "rgb24", "-")...)
		cmd := exec.CommandContext(t.Context(), "ffmpeg", args...)
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("ffmpeg %q: %v", args, err)
		}
		return out
	}
	level := func(line []byte) float64 {
		n := 0
		for i := 0; i+2 < len(line); i += 3 {
			if line[i] > 130 && line[i+1] < 110 {
				n++
			}
		}
		return float64(n) / 3
	}
	const size = 300 * 3
	for name, get := range map[string]func() []byte{
		"fps filter": func() []byte { return pixels("-i", "recording.mp4", "-vf", "fps=2,"+crop) },
		"every nth frame": func() []byte {
			return pixels("-i", "recording.mp4", "-vf", fmt.Sprintf(`select=not(mod(n\,%d)),%s`, barFPS/2, crop), "-fps_mode", "passthrough")
		},
		"a seek for each": func() (all []byte) {
			for i := range barRows {
				all = append(all, pixels("-ss", fmt.Sprint(float64(i)/2), "-i", "recording.mp4", "-frames:v", "1", "-vf", crop)...)
			}
			return all
		},
	} {
		all := get()
		t.Run(name, func(t *testing.T) {
			if len(all) < size*barRows {
				t.Fatalf("%d pictures, want %d", len(all)/size, barRows)
			}
			at := func(row int) float64 { return level(all[row*size : (row+1)*size]) }
			for i := range barRows {
				if d := at(i) - barAt(i); d > barClose || d < -barClose {
					t.Errorf("row %d: %.1f in the video, want %g", i, at(i), barAt(i))
				}
			}
			write(t, dir, "health.csv", barCSV(at))
			if err := barCheck(t.Context(), dir); err != nil {
				t.Error(err)
			}
		})
	}
}
