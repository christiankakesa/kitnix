#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
# Regenerates ref/*.png, the reference renders kx is compared with
# (internal/svg TestReferences), using resvg (tested with 0.48.1) and the
# fonts kx embeds, at 240 px wide. Run from the repository root after
# adding or changing a fixture; check the new reference by eye.
set -eu
fonts=internal/svg/fonts
dir=testdata/svg
for f in "$dir"/*.svg; do
	name=$(basename "$f" .svg)
	resvg --skip-system-fonts \
		--use-font-file $fonts/serif-regular.ttf --use-font-file $fonts/serif-bold.ttf \
		--use-font-file $fonts/sans-regular.ttf --use-font-file $fonts/sans-bold.ttf \
		--use-font-file $fonts/mono-regular.ttf --use-font-file $fonts/mono-bold.ttf \
		--font-family "KX Serif" --serif-family "KX Serif" --sans-serif-family "KX Sans" \
		--monospace-family "KX Mono" --font-size 16 -w 240 "$f" "$dir/ref/$name.png"
done
