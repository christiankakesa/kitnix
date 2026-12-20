// SPDX-License-Identifier: Apache-2.0

package doctor_test

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func mask(s string) string {
	return regexp.MustCompile(`(?m)^kx \S+ \S+/\S+ go\S+$`).ReplaceAllString(s, "kx $$VERSION $$OS/$$ARCH $$GO")
}

func TestGolden(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake tool")
	}
	home := t.TempDir()
	bin := filepath.Join(home, ".kx", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	fake := "#!/bin/sh\necho 'ffmpeg version 7.1.1 Copyright (c) 2000-2025'\n"
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")
	t.Setenv("KX_FFPROBE", "")
	t.Setenv("KX_FFMPEG", "")
	t.Setenv("KX_WHISPER", "")
	reg := app.Registry()
	for _, c := range []testutil.Case{
		{Name: "all", Args: []string{"doctor"}},
		{Name: "one_found", Args: []string{"doctor", "ffmpeg"}},
		{Name: "one_missing", Args: []string{"doctor", "whisper"}},
		{Name: "unknown", Args: []string{"doctor", "gimp"}},
	} {
		t.Run(c.Name, func(t *testing.T) {
			out := testutil.Transcript(c.Args, testutil.Exec(t, reg, home, c.Args...))
			out = regexp.MustCompile(regexp.QuoteMeta(home)).ReplaceAllString(out, "$$HOME")
			testutil.Golden(t, c.Name, mask(out))
		})
	}
}

func TestParseVersion(t *testing.T) {
	cases := map[string]string{
		"ffmpeg version N-124093-g5134b0aceb-20260424 Copyright": "N-124093-g5134b0aceb-20260424",
		"whisper.cpp version: 1.9.6-dev":                         "1.9.6-dev",
		"\nusage: whisper-cli [options]":                         "unknown",
	}
	for in, want := range cases {
		if got := exttool.ParseVersion(in); got != want {
			t.Errorf("ParseVersion(%q) = %q, want %q", in, got, want)
		}
	}
}
