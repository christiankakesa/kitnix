// SPDX-License-Identifier: Apache-2.0

package audio_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// TestRealWhisper runs the real whisper.cpp (opt-in, development): set
// KX_WHISPER_MODEL to a model file and KX_WHISPER_JFK to whisper.cpp's
// samples/jfk.wav. Other tests use a fake whisper-cli.
func TestRealWhisper(t *testing.T) {
	model, sample := os.Getenv("KX_WHISPER_MODEL"), os.Getenv("KX_WHISPER_JFK")
	if model == "" || sample == "" {
		t.Skip("set KX_WHISPER_MODEL and KX_WHISPER_JFK to run whisper.cpp")
	}
	data, err := os.ReadFile(sample)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "jfk.wav"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	o := testutil.Exec(t, app.Registry(), dir, "audio", "transcribe", "jfk.wav", "--model", model)
	if o.Code != 0 {
		t.Fatalf("exit %d: %s%s", o.Code, o.Stdout, o.Stderr)
	}
	text := strings.ToLower(o.Stdout)
	for _, want := range []string{"ask not what your country can do for you", "language en", "0:11.000 of audio"} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, o.Stdout)
		}
	}
}
