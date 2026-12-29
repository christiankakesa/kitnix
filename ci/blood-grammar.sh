#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
# Rebuilds internal/symbols/blood from tree-sitter-blood at the commit below,
# with the ts2go of the gotreesitter version in go.mod. To move the pin, set
# commit and sums, port any change of src/scanner.c to scanner.go, then run it.
set -eu
repo=https://raw.githubusercontent.com/anomalyco/tree-sitter-blood
commit=53868306130cb4039580b2d12bf9d57684f93ab8
out=internal/symbols/blood
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

mkdir -p "$tmp/src/tree_sitter" "$tmp/out"
for f in LICENSE src/parser.c src/scanner.c; do
	curl -sSfL -o "$tmp/$f" "$repo/$commit/$f"
done
(cd "$tmp" && sha256sum -c -) <<'SUMS'
b1fe69afe2f6fe0884efc8936dab69bbdf3a319b3828a965ee1304fbd6a60021  LICENSE
c334a62616b50f25513569ee4f4c17a46d62a5b19cec4b4b37934076c1586382  src/parser.c
5a9f8a20f6c41bb36380d03a175ca1c5d92e6e1a74e4da47ddfd1d2a3eb5c054  src/scanner.c
SUMS

go run github.com/odvcencio/gotreesitter/cmd/ts2go -input "$tmp/src/parser.c" -output "$tmp/out/blood.go" -name blood
cp "$tmp/out/grammar_blobs/blood.bin" "$out/blood.bin"
cp "$tmp/LICENSE" "$out/LICENSE"
# The table of the external scanner's states is written for gotreesitter's own
# grammars package: keep the table, drop the build tag and the registration.
sed -e '/^\/\/go:build/d' -e 's/^package grammars$/package blood/' \
	-e 's/bloodExternalLexStates/externalLexStates/g' -e '/^func /,$d' \
	"$tmp/out/blood_external_lex_states_gen.go" | gofmt >"$out/lexstates_gen.go"
