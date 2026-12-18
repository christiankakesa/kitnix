// Command gen writes the audio fixtures in testdata/audio with ffmpeg
// (libmp3lame, libvorbis, libopus, flac). Run it from the repository root:
// go run ./internal/audio/testdata/gen
// Every file holds the same signal: a 440 Hz tone at -6 dBFS from 0 to
// 0.25 s, silence to 0.6 s, the tone to 0.9 s, silence to 1.0 s. The files
// are encoded once and committed, so decoder tests need no ffmpeg.
package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
)

const dir = "testdata/audio"

func gen(out, rate, layout string, enc ...string) {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-f", "lavfi",
		"-i", "aevalsrc='0.5*sin(2*PI*440*t)*(lt(t,0.25)+between(t,0.6,0.9))':s=" + rate + ":d=1:c=" + layout}
	args = append(args, enc...)
	args = append(args, "-bitexact", "-map_metadata", "-1", filepath.Join(dir, out))
	cmd := exec.Command("ffmpeg", args...)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		log.Fatalf("%s: %v", out, err)
	}
}

func main() {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Fatal(err)
	}
	gen("tone.wav", "16000", "mono", "-c:a", "pcm_s16le")
	gen("tone_u8.wav", "8000", "mono", "-c:a", "pcm_u8")
	gen("tone_s24.wav", "8000", "stereo", "-c:a", "pcm_s24le")
	gen("tone_f32.wav", "8000", "mono", "-c:a", "pcm_f32le")
	gen("tone_ext.wav", "8000", "5.1", "-c:a", "pcm_s16le") // more than 2 channels: WAVE_FORMAT_EXTENSIBLE
	gen("tone.mp3", "22050", "mono", "-c:a", "libmp3lame", "-b:a", "32k")
	gen("tone.flac", "16000", "stereo", "-c:a", "flac")
	gen("tone.ogg", "16000", "mono", "-c:a", "libvorbis", "-q:a", "0")
	gen("tone.opus", "48000", "mono", "-c:a", "libopus", "-b:a", "16k")
	gen("tone51.opus", "48000", "5.1", "-c:a", "libopus", "-b:a", "64k", "-mapping_family", "1")
}
