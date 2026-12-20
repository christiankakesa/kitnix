#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
#
# Installs kx from a GitHub release on Linux and macOS:
#
#   curl -fsSL https://github.com/christiankakesa/kitnix/releases/latest/download/install.sh | sh
#
# It downloads the archive for this OS and CPU, checks it against the
# release's SHA256SUMS, and puts the kx binary in ~/.local/bin. Nothing
# else is written, and it never asks for root.
#
# Options, as environment variables or arguments (sh -s -- --version v1.0.0):
#   KX_VERSION      --version V   release tag to install (default: the latest)
#   KX_INSTALL_DIR  --dir D       where to put kx (default: ~/.local/bin)
#   KX_BASE_URL                   download from here instead of GitHub (tests)
#
# On Windows use install.ps1 instead.
set -eu

repo=christiankakesa/kitnix
version=${KX_VERSION:-}
dir=${KX_INSTALL_DIR:-${HOME:?HOME is not set}/.local/bin}
base=${KX_BASE_URL:-}

die() {
	echo "kx install: $*" >&2
	exit 1
}

while [ $# -gt 0 ]; do
	case $1 in
	--version) [ $# -ge 2 ] || die "--version needs a tag, e.g. v1.0.0"; version=$2; shift 2 ;;
	--version=*) version=${1#*=}; shift ;;
	--dir) [ $# -ge 2 ] || die "--dir needs a directory"; dir=$2; shift 2 ;;
	--dir=*) dir=${1#*=}; shift ;;
	-h | --help) sed -n '3,17s/^# \{0,1\}//p' "$0" 2>/dev/null || true; exit 0 ;;
	*) die "unknown argument: $1 (try --version V or --dir D)" ;;
	esac
done

# fetch URL FILE: one try with curl or wget, failing on HTTP errors. It gives
# up on a connection that takes over 15 s, or a download that stalls for
# 30 s (curl: under 1 KB/s; wget: no data), instead of hanging.
if command -v curl >/dev/null 2>&1; then
	fetch() { # sets $status to the HTTP status
		status=$(curl -fsSL --proto '=https,http' --connect-timeout 15 \
			--speed-limit 1024 --speed-time 30 -w '%{http_code}' -o "$2" "$1")
	}
elif command -v wget >/dev/null 2>&1; then
	fetch() { # exit 8: the server answered with an HTTP error
		if wget -q -T 30 -O "$2" "$1"; then status=200; else rc=$?; [ "$rc" != 8 ] || status=4xx; return "$rc"; fi
	}
else
	die "needs curl or wget"
fi

# download URL FILE: fetch, with up to 3 tries, 2 then 4 seconds apart. An
# HTTP 4xx answer, such as 404, is not retried.
download() {
	try=1
	while status=; ! fetch "$1" "$2"; do
		case $status in 4??) return 1 ;; esac
		[ "$try" -lt 3 ] || return 1
		echo "kx install: download failed, retrying in $((try * 2)) s ($1)" >&2
		sleep $((try * 2))
		try=$((try + 1))
	done
}

if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$1" | cut -d ' ' -f 1; }
elif command -v shasum >/dev/null 2>&1; then
	sha256() { shasum -a 256 "$1" | cut -d ' ' -f 1; }
else
	die "needs sha256sum or shasum to check the download"
fi

case $(uname -s) in
Linux) os=linux ;;
Darwin) os=darwin ;;
MINGW* | MSYS* | CYGWIN*) die "on Windows, run install.ps1 in PowerShell (see the README)" ;;
*) die "no kx build for $(uname -s); build from source: go install github.com/$repo/cmd/kx@latest" ;;
esac
case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) die "no kx build for $(uname -m); build from source: go install github.com/$repo/cmd/kx@latest" ;;
esac
# A shell running under Rosetta reports x86_64 on Apple silicon.
if [ "$os" = darwin ] && [ "$arch" = amd64 ] &&
	[ "$(sysctl -n sysctl.proc_translated 2>/dev/null || echo 0)" = 1 ]; then
	arch=arm64
fi

if [ -z "$version" ]; then
	[ -z "$base" ] || die "KX_BASE_URL needs KX_VERSION"
	# The latest release page redirects to .../releases/tag/<tag>.
	if command -v curl >/dev/null 2>&1; then
		url=$(curl -fsSLI --connect-timeout 15 --max-time 60 -o /dev/null -w '%{url_effective}' \
			"https://github.com/$repo/releases/latest")
	else
		url=$(wget -q -T 30 -S -O /dev/null "https://github.com/$repo/releases/latest" 2>&1 |
			sed -n 's/^ *[Ll]ocation: *//p' | tail -n 1 | tr -d '\r')
	fi
	version=${url##*/tag/}
	case $version in
	v[0-9]*) ;;
	*) die "could not find the latest release at https://github.com/$repo/releases" ;;
	esac
fi
base=${base:-https://github.com/$repo/releases/download/$version}

name=kx-$version-$os-$arch
tmp=$(mktemp -d 2>/dev/null || mktemp -d -t kx)
trap 'rm -rf "$tmp"' EXIT INT TERM

echo "kx install: downloading $name.tar.gz"
download "$base/$name.tar.gz" "$tmp/$name.tar.gz" || die "download failed: $base/$name.tar.gz"
download "$base/SHA256SUMS" "$tmp/SHA256SUMS" || die "download failed: $base/SHA256SUMS"

want=$(awk -v f="$name.tar.gz" '$2 == f { print $1 }' "$tmp/SHA256SUMS")
[ -n "$want" ] || die "$name.tar.gz is not listed in SHA256SUMS"
got=$(sha256 "$tmp/$name.tar.gz")
[ "$got" = "$want" ] || die "checksum mismatch for $name.tar.gz: got $got, want $want"

tar -xzf "$tmp/$name.tar.gz" -C "$tmp"
mkdir -p "$dir"
# Copy next to the target, then rename: a running kx is never half written.
cp "$tmp/$name/kx" "$dir/.kx.new"
chmod 755 "$dir/.kx.new"
mv -f "$dir/.kx.new" "$dir/kx"

installed=$("$dir/kx" help 2>/dev/null | head -n 1 | cut -d : -f 1)
[ -n "$installed" ] || die "$dir/kx was installed but does not run"
echo "kx install: installed $installed at $dir/kx"
case :$PATH: in
*:"$dir":*) ;;
*) echo "kx install: $dir is not on your PATH; add it, e.g. in ~/.profile:"
   echo "  export PATH=\"$dir:\$PATH\"" ;;
esac
# Another kx earlier on the PATH (e.g. from go install) would run instead.
found=$(command -v kx 2>/dev/null || true)
case $found in
/*) found_dir=$(cd "$(dirname "$found")" && pwd -P) ;;
*) found_dir= ;; # an alias or function, not a file
esac
if [ -n "$found_dir" ] && [ "$found_dir" != "$(cd "$dir" && pwd -P)" ]; then
	other=$("$found" help 2>/dev/null | head -n 1 | cut -d : -f 1)
	echo "kx install: warning: \`kx\` on your PATH is $found (${other:-unknown version}), not this one;"
	echo "  remove it, or put $dir before $(dirname "$found") in PATH"
fi
echo "kx install: connect it to your coding agent: https://github.com/$repo/blob/main/docs/agents/README.md"
