#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
# Runs the CI checks on a copy of the working tree mounted read-only at
# /repo (tracked and untracked files, minus .gitignore'd ones), so nothing
# in the checkout is written. Every step runs; the exit status is 1 if any
# failed, like the GitHub jobs with fail-fast off.
set -u
git config --global --add safe.directory /repo
mkdir -p /src
cd /repo && git ls-files -co --exclude-standard -z | tar --null -T - -cf - | tar -C /src -xf - || exit 1
cd /src

failed=""
step() {
	name=$1
	shift
	start=$(date +%s)
	if "$@" >/tmp/step.log 2>&1; then
		echo "ok   $name ($(($(date +%s) - start)) s)"
	else
		echo "FAIL $name ($(($(date +%s) - start)) s)"
		tail -n 40 /tmp/step.log | sed 's/^/     /'
		failed="$failed $name"
	fi
}

tidy_check() {
	cp go.mod /tmp/go.mod.orig && cp go.sum /tmp/go.sum.orig &&
		go mod tidy && cmp go.mod /tmp/go.mod.orig && cmp go.sum /tmp/go.sum.orig
}

step "vet" make vet
step "test (linux/amd64)" make test
step "test -race" make test-race
step "lint" make lint
step "go.mod is tidy" tidy_check
step "no cgo (6 targets)" make cgo-check
step "vet + compile tests (darwin, windows)" make cross-check
step "THIRD_PARTY_NOTICES up to date" make notices-check
step "SPDX tags" make spdx-check
step "dist (6 targets)" make dist

if [ -n "$failed" ]; then
	echo "failed:$failed"
	exit 1
fi
echo "all checks passed"
