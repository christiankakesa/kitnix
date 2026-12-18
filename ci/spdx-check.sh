#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
# Fails if a source file (Go, shell, PowerShell, Python, YAML, Makefile,
# Dockerfile) lacks the SPDX tag in its first three lines. Exempt: test
# fixtures (testdata/) and generated Go files ("Code generated ... DO NOT
# EDIT."), whose generator would drop the tag.
# Works without .git, so it runs in the read-only CI copy too.
set -eu
missing=$(find . \( -path ./.git -o -path ./dist -o -name testdata \) -prune -o -type f \
	\( -name '*.go' -o -name '*.py' -o -name '*.sh' -o -name '*.ps1' -o -name '*.yml' -o -name Makefile -o -name Dockerfile \) -print |
	sort | while read -r f; do
		head -n 3 "$f" | grep -q 'SPDX-License-Identifier: Apache-2.0' && continue
		grep -q '^// Code generated .* DO NOT EDIT\.$' "$f" && continue
		echo "$f"
	done)
if [ -n "$missing" ]; then
	echo "missing '// SPDX-License-Identifier: Apache-2.0' (or '#' for scripts) in its first lines:"
	echo "$missing" | sed 's/^/  /'
	exit 1
fi
