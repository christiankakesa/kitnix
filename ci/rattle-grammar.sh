#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
# Rebuilds internal/symbols/rattle from tree-sitter-rattle at the commit below,
# with the ts2go of the gotreesitter version in go.mod. To move the pin, set
# commit and sums, then run it. kx reads Rattle with gotreesitter's scanner for
# Rust: when src/scanner.c is no longer that of tree-sitter-rust (with
# "rattle" for "rust" in its names), it needs a port, as Blood has.
set -eu
repo=https://raw.githubusercontent.com/fakhrul62/tree-sitter-rattle
commit=c1c87bfe826f9f6d242028bce6e6a68f31dcd6e8
out=internal/symbols/rattle
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

mkdir -p "$tmp/src/tree_sitter" "$tmp/rust" "$tmp/out"
for f in LICENSE NOTICE rust/LICENSE src/parser.c src/scanner.c; do
	curl -sSfL -o "$tmp/$f" "$repo/$commit/$f"
done
(cd "$tmp" && sha256sum -c -) <<'SUMS'
a60eea817514531668d7e00765731449fe14d059d3249e0bc93b36de45f759f2  LICENSE
2ffab0a8381ed13bf1f4c9ec4c88d30daf24c897fe1e74cc4718028a78c1facc  NOTICE
31d5b6f4243d5c7c6e1c4ebbbb9f6407bd1457a08bcc4f706521710341acba36  rust/LICENSE
1e1f62084127010d72603ee461a752aeadc202e691e997efbf71942e11310b17  src/parser.c
7634c32bbee7c8691275c72dafb7876ed126442d4fd02738a3ecc5d054fd6210  src/scanner.c
SUMS

go run github.com/odvcencio/gotreesitter/cmd/ts2go -input "$tmp/src/parser.c" -output "$tmp/out/rattle.go" -name rattle
mkdir -p "$out"
cp "$tmp/out/grammar_blobs/rattle.bin" "$out/rattle.bin"
cp "$tmp/LICENSE" "$out/LICENSE"
cp "$tmp/NOTICE" "$out/NOTICE"
cp "$tmp/rust/LICENSE" "$out/LICENSE.rust"
# The table of the external scanner's states is written for gotreesitter's own
# grammars package: keep the table, drop the build tag and the registration.
sed -e '/^\/\/go:build/d' -e 's/^package grammars$/package rattle/' \
	-e 's/rattleExternalLexStates/externalLexStates/g' -e '/^func /,$d' \
	"$tmp/out/rattle_external_lex_states_gen.go" | gofmt >"$out/lexstates_gen.go"
