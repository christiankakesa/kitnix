#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
# Regenerates the fonts kx embeds for SVG text, from Liberation Fonts 2.1.5
# (SIL OFL 1.1; https://github.com/liberationfonts/liberation-fonts).
#
# The files are subsets (Latin, Greek, Cyrillic, punctuation, arrows, math,
# box drawing, shapes) without hinting or OpenType layout tables; the legacy
# kern table is kept. A subset is a Modified Version under the OFL, which may
# not use the Reserved Font Name "Liberation", so the faces are renamed
# "KX Serif", "KX Sans" and "KX Mono". Needs python3 with fonttools and the
# Liberation 2.1.5 files (Debian/Ubuntu: python3-fonttools, fonts-liberation);
# `make fonts DOCKER=1` has both.
#
# usage: internal/svg/fonts/gen.sh [dir with LiberationSans-Regular.ttf ...]
set -eu
src=${1:-/usr/share/fonts/truetype/liberation}
out=$(dirname "$0")
# fonttools stamps head.modified with the current time unless this is set:
# the committed files' time, so a rerun gives the same bytes.
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-1797545538}"
# The exact source files (fonts-liberation 1:2.1.5-3); another version
# would change the fonts kx embeds.
(cd "$src" && sha256sum -c --quiet) <<'SUMS' || { echo "gen.sh: $src does not hold Liberation 2.1.5 (fonts-liberation 1:2.1.5-3)" >&2; exit 1; }
705903ae1382f0150f115d6f10a30f5b2f3d6ade649c474afe6366c39174fb65  LiberationSerif-Regular.ttf
9e66c25e20868756bf12eb24a520a4552727c9cd108f577f7ae33e3c0110e39c  LiberationSerif-Bold.ttf
4659bc0c58c5028dd488ec928d41d9265db43d9b669fc14ca8b0832daca7b144  LiberationSans-Regular.ttf
3973aa5054fb467dd5627245d3dc82e37bf16fe075756156a570455871351582  LiberationSans-Bold.ttf
395fa5ab8d40c8eba390ced528744ea75a7f69aabf3e68b6f925ca0e39a27370  LiberationMono-Regular.ttf
626655e94dd82f3f42549daf995c921b0915fa8ab1f4b839559e8892ea41d240  LiberationMono-Bold.ttf
SUMS
python3 -c 'import fontTools' 2>/dev/null || { echo "gen.sh: python3 with fonttools not found (install python3-fonttools, or run: make fonts DOCKER=1)" >&2; exit 1; }
uni='U+0020-007E,U+00A0-024F,U+0370-03FF,U+0400-04FF,U+2000-206F,U+20A0-20CF,U+2100-214F,U+2190-21FF,U+2200-22FF,U+2300-23FF,U+2500-257F,U+25A0-25FF,U+2600-26FF,U+2700-27BF'
for pair in Serif-Regular:serif-regular Serif-Bold:serif-bold Sans-Regular:sans-regular Sans-Bold:sans-bold Mono-Regular:mono-regular Mono-Bold:mono-bold; do
	from=${pair%%:*}
	to=${pair#*:}
	python3 -m fontTools.subset "$src/Liberation$from.ttf" --unicodes="$uni" \
		--no-hinting --layout-features='' --drop-tables+=GSUB,GPOS,GDEF,FFTM --drop-tables-=kern --legacy-kern \
		--name-IDs='*' --output-file="$out/$to.ttf"
	python3 - "$out/$to.ttf" "$from" <<'PY'
import sys
from fontTools.ttLib import TTFont
path, face = sys.argv[1], sys.argv[2]
family, style = face.split("-")
f = TTFont(path)
name = f["name"]
new = {1: "KX " + family, 4: "KX " + family + " " + style, 6: "KX" + family + "-" + style,
       3: "KX " + family + " " + style + " (subset of Liberation " + family + " 2.1.5)", 16: "KX " + family}
for rec in list(name.names):
    if rec.nameID in new:
        rec.string = new[rec.nameID]
    elif "Liberation" in rec.toUnicode() and rec.nameID not in (0, 7, 13, 14):
        rec.string = rec.toUnicode().replace("Liberation", "KX")
f.save(path)
PY
done
