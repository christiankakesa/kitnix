#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
# Runs install.sh against the archives in dist/ (from `make dist`), served on
# localhost by ci/fileserve, and checks that it installs the right kx, and
# that it refuses an archive whose checksum does not match.
# Usage: ci/install-test.sh [dist dir]   (run from the repository root)
set -eu
dist=${1:-dist}
case $(uname -s) in Darwin) os=darwin ;; *) os=linux ;; esac
case $(uname -m) in aarch64 | arm64) arch=arm64 ;; *) arch=amd64 ;; esac
version=$(sed -n "s/^[0-9a-f]*  kx-\(.*\)-$os-$arch\.tar\.gz\$/\1/p" "$dist/SHA256SUMS")
[ -n "$version" ] || { echo "install-test: no $os-$arch archive in $dist/SHA256SUMS; run make dist" >&2; exit 1; }

tmp=$(mktemp -d)
pid=
cleanup() {
	[ -z "$pid" ] || kill "$pid" 2>/dev/null || true
	rm -rf "$tmp"
}
trap cleanup EXIT INT TERM

go build -o "$tmp/fileserve" ./ci/fileserve
mkdir "$tmp/bad"
cp "$dist/SHA256SUMS" "$dist"/kx-"$version"-*.tar.gz "$tmp/bad/"
printf x >>"$tmp/bad/kx-$version-$os-$arch.tar.gz"
"$tmp/fileserve" -addr 127.0.0.1:0 "$tmp" >"$tmp/serve.log" &
pid=$!
# The server serves $tmp; dist is linked in so both sets share one port.
ln -s "$(cd "$dist" && pwd)" "$tmp/good"
i=0
until grep -q '^serving' "$tmp/serve.log" 2>/dev/null; do
	i=$((i + 1))
	[ "$i" -lt 600 ] || { echo "install-test: fileserve did not start in 60 s" >&2; exit 1; }
	sleep 0.1
done
url=$(sed -n 's/^serving .* on //p' "$tmp/serve.log")

echo "install-test: install $version for $os-$arch"
KX_VERSION=$version KX_BASE_URL=$url/good sh ./install.sh --dir "$tmp/bin"
first=$("$tmp/bin/kx" help | head -n 1)
case $first in
"kx $version:"*) ;;
*) echo "install-test: installed kx says '$first', want kx $version" >&2; exit 1 ;;
esac

echo "install-test: a tampered archive must be refused"
if KX_VERSION=$version KX_BASE_URL=$url/bad sh ./install.sh --dir "$tmp/bin2" 2>"$tmp/err"; then
	echo "install-test: install.sh accepted a tampered archive" >&2
	exit 1
fi
grep -q 'checksum mismatch' "$tmp/err" || { cat "$tmp/err" >&2; exit 1; }
[ ! -e "$tmp/bin2/kx" ] || { echo "install-test: tampered kx was installed" >&2; exit 1; }

echo "install-test: a dropped connection must be retried"
KX_VERSION=$version KX_BASE_URL=$url/flaky/good sh ./install.sh --dir "$tmp/bin3" 2>"$tmp/err" ||
	{ cat "$tmp/err" >&2; echo "install-test: install.sh did not recover from a dropped connection" >&2; exit 1; }
grep -q 'retrying' "$tmp/err" || { cat "$tmp/err" >&2; echo "install-test: no retry happened" >&2; exit 1; }
"$tmp/bin3/kx" help >/dev/null

echo "install-test: a missing release (404) must fail at once, without retrying"
if KX_VERSION=v0.0.0-missing KX_BASE_URL=$url/good sh ./install.sh --dir "$tmp/bin4" 2>"$tmp/err"; then
	echo "install-test: install.sh succeeded on a 404" >&2
	exit 1
fi
if grep -q 'retrying' "$tmp/err"; then cat "$tmp/err" >&2; echo "install-test: a 404 was retried" >&2; exit 1; fi

echo "install-test: another kx earlier on the PATH must be reported"
mkdir "$tmp/other"
cp "$tmp/bin/kx" "$tmp/other/kx"
PATH="$tmp/other:$PATH" KX_VERSION=$version KX_BASE_URL=$url/good sh ./install.sh --dir "$tmp/bin5" >"$tmp/out" 2>&1
grep -q "warning: \`kx\` on your PATH is $tmp/other/kx (kx $version)" "$tmp/out" ||
	{ cat "$tmp/out" >&2; echo "install-test: no warning about the other kx" >&2; exit 1; }
echo "install-test: no warning when the installed kx comes first"
PATH="$tmp/bin5:$tmp/other:$PATH" KX_VERSION=$version KX_BASE_URL=$url/good sh ./install.sh --dir "$tmp/bin5" >"$tmp/out" 2>&1
if grep -q warning "$tmp/out"; then cat "$tmp/out" >&2; echo "install-test: needless warning" >&2; exit 1; fi
echo "install-test: ok"
