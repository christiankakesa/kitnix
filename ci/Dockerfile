# SPDX-License-Identifier: Apache-2.0
# The kx development image: the CI checks (`make dev-ci-run`) and any make
# target on request (`make <target> DOCKER=1`) run in it, so a developer
# needs only Docker. Tool versions are pinned to the ones the committed
# files were made with; keep them in step with README.md (Development) and
# ci/dev-tools.sh. Keep Go in step with go.mod, the lint version with CI.

# resvg: the reference renderer for the SVG corpus comparison
# (KX_SVG_CORPUS). Debian has 0.45; the measurements used 0.48.1.
FROM rust:1.95-slim-trixie AS resvg
RUN cargo install resvg --version 0.48.1 --locked --root /out

# libwebp's command-line tools for `make webp-fixtures`: 1.3.2 made the
# committed fixtures (Debian trixie has 1.5.0, whose encoder writes other
# bytes). The official release tarball; its digest also matches Ubuntu's
# libwebp_1.3.2.orig.tar.gz.
FROM debian:trixie-slim AS libwebp
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl cmake make gcc libc6-dev libpng-dev libgif-dev \
 && rm -rf /var/lib/apt/lists/*
RUN curl -fsSLO https://storage.googleapis.com/downloads.webmproject.org/releases/webp/libwebp-1.3.2.tar.gz \
 && echo "2a499607df669e40258e53d0ade8035ba4ec0175244869d1025d460562aa09b4  libwebp-1.3.2.tar.gz" | sha256sum -c - \
 && tar xzf libwebp-1.3.2.tar.gz \
 && cmake -S libwebp-1.3.2 -B build -DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=OFF \
      -DWEBP_BUILD_CWEBP=ON -DWEBP_BUILD_DWEBP=ON -DWEBP_BUILD_IMG2WEBP=ON -DWEBP_BUILD_WEBPMUX=ON \
      -DWEBP_BUILD_ANIM_UTILS=ON -DWEBP_BUILD_GIF2WEBP=OFF -DWEBP_BUILD_VWEBP=OFF \
      -DWEBP_BUILD_WEBPINFO=ON -DWEBP_BUILD_EXTRAS=OFF \
 && cmake --build build -j"$(nproc)" \
 && mkdir -p /out/bin \
 && cp build/cwebp build/dwebp build/img2webp build/webpmux build/anim_dump build/webpinfo /out/bin/

# Liberation Fonts 2.1.5 for `make fonts`: the exact files the embedded
# fonts were made from are Ubuntu 24.04's fonts-liberation 1:2.1.5-3
# (Debian builds the fonts from source, so its 1:2.1.5-3 has other bytes).
# The digest is the one in Ubuntu's signed package index; gen.sh checks the
# six files themselves.
FROM debian:trixie-slim AS fonts
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl \
 && rm -rf /var/lib/apt/lists/*
RUN curl -fsSLO http://archive.ubuntu.com/ubuntu/pool/main/f/fonts-liberation/fonts-liberation_2.1.5-3_all.deb \
 && echo "065c2ab1abc9108b17d401016dc594b79750904390f095845c93bb06e1153acc  fonts-liberation_2.1.5-3_all.deb" | sha256sum -c - \
 && dpkg-deb -x fonts-liberation_2.1.5-3_all.deb /x \
 && mkdir -p /out && cp /x/usr/share/fonts/truetype/liberation/*.ttf /out/

FROM golang:1.27.5-trixie

ARG GOLANGCI_VERSION=v2.16.0
# Built from source with this Go: golangci-lint must be built with a Go at
# least as new as the code it checks.
RUN CGO_ENABLED=0 go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@${GOLANGCI_VERSION} \
 && golangci-lint version

# ffmpeg and ffprobe for the kx video and audio tests, which fail here
# instead of skipping (KX_REQUIRE_FFMPEG): a green run means they ran.
# fonttools for internal/svg/fonts/gen.sh.
# libpng and giflib are what the libwebp tools link to.
RUN apt-get update && apt-get install -y --no-install-recommends \
      ffmpeg python3-fonttools libpng16-16t64 libgif7 \
 && rm -rf /var/lib/apt/lists/*
ENV KX_REQUIRE_FFMPEG=1

COPY --from=resvg /out/bin/resvg /usr/local/bin/
COPY --from=libwebp /out/bin/ /usr/local/bin/
COPY --from=fonts /out/ /usr/share/fonts/truetype/liberation/

# `make <target> DOCKER=1` runs as the developer's uid, so files it writes
# in the checkout belong to them. Its caches live in the kx-dev-cache
# volume mounted here; a new volume copies this world-writable directory.
RUN mkdir -m 1777 /devcache

COPY run.sh /usr/local/bin/kx-ci
ENTRYPOINT ["/usr/local/bin/kx-ci"]
