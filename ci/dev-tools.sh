#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
# `make dev-tools`: which development tools this machine has, against the
# versions the committed files were made with (pinned in ci/Dockerfile),
# and what is missed without each. Anything missing can run in Docker
# instead: make <target> DOCKER=1. Always exits 0: it only reports.
set -u

row() { # tool, wanted, found ("" = missing), what it is for
	if [ -n "$3" ]; then
		mark=ok
		case "$3" in *"$2"*) ;; *) [ "$2" = any ] || mark=differs ;; esac
	else
		mark=missing
	fi
	printf '%-8s %-14s %-9s %-20.20s %s\n' "$mark" "$1" "$2" "${3:--}" "$4"
}
ver() { # first match of a version-looking word in a command's output
	"$@" 2>&1 | grep -oE '[0-9]+\.[0-9]+(\.[0-9]+)?' | head -n 1
}
has() { command -v "$1" >/dev/null 2>&1; }

want_go=$(sed -n 's/^go //p' go.mod)
printf '%-8s %-14s %-9s %-20s %s\n' status tool wanted found "needed for"
row go "$want_go" "$(has go && go env GOVERSION | sed 's/^go//')" "everything"
lint=${GOLANGCI:-golangci-lint}
row golangci-lint 2.16.0 "$(has "$lint" && ver "$lint" version)" "make lint, make check"
cc=$(has go && go env CC)
row "C compiler" any "$(has "$cc" && ver "$cc" --version)" "make test-race (the race detector needs cgo)"
row ffmpeg any "$(has ffmpeg && ffmpeg -version | awk 'NR == 1 { print $3 }')" "video and audio tests (they skip without it)"
row ffprobe any "$(has ffprobe && ffprobe -version | awk 'NR == 1 { print $3 }')" "video tests (they skip without it)"
row docker any "$(has docker && ver docker --version)" "make dev-ci-run, make <target> DOCKER=1"
row img2webp 1.3.2 "$(has img2webp && has anim_dump && has webpmux && has cwebp && has dwebp && ver img2webp -version)" "make webp-fixtures (libwebp's tools; package webp)"
ft=$(has python3 && python3 -c 'import fontTools; print(fontTools.version)' 2>/dev/null)
row fonttools any "$ft" "make fonts"
lib=/usr/share/fonts/truetype/liberation/LiberationSans-Regular.ttf
row Liberation 2.1.5 "$([ -f "$lib" ] && sha256sum "$lib" | grep -q ^4659bc0c58c5 && echo 2.1.5)" "make fonts (fonts-liberation 1:2.1.5-3)"
row resvg 0.48.1 "$(has resvg && ver resvg --version)" "SVG corpus comparison (KX_SVG_CORPUS)"
row python3 any "$(has python3 && ver python3 --version)" "make bench (the Python baseline)"
row whisper-cli any "$(has whisper-cli && echo found)" "TestRealWhisper (KX_WHISPER_MODEL, KX_WHISPER_JFK)"
echo
echo "missing or different: install it, or run the target in Docker: make <target> DOCKER=1"
