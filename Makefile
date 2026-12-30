# SPDX-License-Identifier: Apache-2.0
.DEFAULT_GOAL := help

# Target naming: <where>-<what>-<verb>.
#   dev-*    act on your local machine outside the repo (install into GOBIN,
#            the local CI container and its Docker volumes)
#   prod-*   reserved: kx has no server; releases are static binaries
#   image-*  reserved: kx ships no container image
#   bare     environment-neutral (build, test, lint, dist, bench)
# Nothing here destroys data except `clean` and `dev-ci-clean`, which say so.
#
# Tools: every target runs on this machine. One whose tool is missing stops
# and names both fixes: install it, or rerun the same command with DOCKER=1,
# which runs the targets in the development image (ci/Dockerfile, the tool
# versions the committed files were made with). Nothing switches to Docker
# by itself: results depend on tool versions. `make dev-tools` lists them.

# No .env: kx needs no configuration to build.

BINARY   := kx
CMD_PATH := ./cmd/kx
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
# Commit time, for reproducible archive timestamps (ci/release).
SOURCE_DATE_EPOCH ?= $(shell git log -1 --format=%ct 2>/dev/null)
# -s -w strips symbols (smaller binary); -X stamps the version shown by `kx help`.
LDFLAGS  := -s -w -X github.com/christiankakesa/kitnix/internal/core.Version=$(VERSION)
# The six release targets. CGO is off for all of them: a hard project rule.
TARGETS  := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64
GOLANGCI ?= golangci-lint

# Every go command below runs with cgo disabled, so a cgo dependency fails the
# build instead of silently producing a dynamically linked binary.
export CGO_ENABLED := 0

# gotreesitter compiles support code for ~200 languages unless told otherwise.
# These tags keep only the grammars kx symbols uses (Python, Ruby, Rust,
# TypeScript, TSX, JavaScript, Java, C#, PHP, C, C++, Zig): smaller and faster to start.
# Blood and Rattle need no tag: their grammars are in internal/symbols.
# Keep the list in step with internal/symbols/treesitter.go, the CI env and
# .golangci.yml. A build without the tags still works, only bigger.
GRAMMAR_TAGS := grammar_subset,grammar_subset_python,grammar_subset_ruby,grammar_subset_rust,grammar_subset_typescript,grammar_subset_tsx,grammar_subset_javascript,grammar_subset_java,grammar_subset_c_sharp,grammar_subset_php,grammar_subset_c,grammar_subset_cpp,grammar_subset_zig
export GOFLAGS := -tags=$(GRAMMAR_TAGS)

CI_IMAGE := kx-ci:local

ifeq ($(DOCKER),1)
## --- DOCKER=1: the targets run in the development image ---------------------
# Only the forwarding rule below exists in this mode. The checkout is mounted
# read-write and make runs as your uid, so generated files are yours; caches
# live in the kx-dev-cache volume. Command-line variables are passed on,
# except GOLANGCI (a path on this machine).
NATIVE_ONLY := help bench clean dev-ci-run dev-ci-clean dev-install dev-tools
GOALS := $(MAKECMDGOALS)
ifeq ($(GOALS),)
$(error name the targets to run in Docker, e.g. make check DOCKER=1)
endif
ifneq ($(filter $(NATIVE_ONLY),$(GOALS)),)
$(error $(filter $(NATIVE_ONLY),$(GOALS)) runs on this machine only: drop DOCKER=1)
endif
.PHONY: $(GOALS)
$(firstword $(GOALS)):
	docker build -q -t $(CI_IMAGE) ci >/dev/null
	docker run --rm --user "$$(id -u):$$(id -g)" -v "$(CURDIR)":/repo -w /repo \
	  -v kx-dev-cache:/devcache -e HOME=/devcache -e GOCACHE=/devcache/go-build \
	  -e GOMODCACHE=/devcache/mod -e GOLANGCI_LINT_CACHE=/devcache/golangci-lint \
	  --entrypoint make $(CI_IMAGE) $(GOALS) $(filter-out DOCKER=% GOLANGCI=%,$(MAKEOVERRIDES))
$(wordlist 2,$(words $(GOALS)),$(GOALS)):
	@:
else

# need: stop with both fixes when the tool $(1) is missing; $(2) says how to
# install it (no commas: they split call arguments).
need = @command -v $(1) >/dev/null 2>&1 || { echo "$@: $(1) not found: $(2); or run: make $@ DOCKER=1" >&2; exit 1; }
# Tests needing ffmpeg skip without it (CI forces them), so say so up front.
ffmpeg_note = @command -v ffmpeg >/dev/null 2>&1 && command -v ffprobe >/dev/null 2>&1 || \
	echo "note: ffmpeg or ffprobe not found: the video and audio tests that need them will skip (install ffmpeg; or run: make $@ DOCKER=1)" >&2

## --- Getting started ---------------------------------------------------------

.PHONY: help
help: ## Show this help, grouped by section
	@# Each section's name column is as wide as its longest name.
	@awk 'BEGIN { FS = ":.*## " } \
	     /^## --- / { s = $$0; sub(/^## --- /, "", s); sub(/ *-+$$/, "", s); next } \
	     /^[a-zA-Z0-9_ -]+:.*## / { \
	         name = $$1; \
	         n++; sec[n] = s; nm[n] = name; desc[n] = $$2; \
	         if (length(name) > w[s]) w[s] = length(name) \
	     } \
	     END { \
	         for (i = 1; i <= n; i++) { \
	             if (sec[i] != "" && sec[i] != last) { printf "\n\033[1m%s\033[0m\n", sec[i]; last = sec[i] } \
	             printf "  \033[36m%-" w[sec[i]] "s\033[0m  %s\n", nm[i], desc[i] \
	         } \
	     }' $(firstword $(MAKEFILE_LIST))

## --- Build & test ------------------------------------------------------------

.PHONY: build
build: ## Build ./kx for this machine
	go build -trimpath -ldflags '$(LDFLAGS)' -o $(BINARY) $(CMD_PATH)

.PHONY: test
test: ## Run all tests (-count=1: golden tests read files, never trust the cache)
	$(ffmpeg_note)
	go test -count=1 ./...

FUZZTIME ?= 30s
.PHONY: fuzz
fuzz: ## Run every fuzz target for FUZZTIME (30s) each, one after the other
	@# -fuzzminimizetime 1x: making a large input smaller can take all the time.
	@set -e; for f in $$(grep -rl '^func Fuzz' internal --include='*_test.go'); do \
	  for t in $$(sed -n 's/^func \(Fuzz[A-Za-z0-9_]*\)(.*/\1/p' $$f); do \
	    echo "== $$(dirname $$f) $$t"; \
	    go test ./$$(dirname $$f) -run '^$$' -fuzz "^$$t\$$" -fuzztime $(FUZZTIME) -fuzzminimizetime 1x; \
	  done; \
	done

TESTUTIL := github.com/christiankakesa/kitnix/internal/testutil

.PHONY: golden-update
golden-update: ## Rewrite golden files from current output; review the git diff after
	@# Only tests that import testutil know -update: the others would fail on it.
	pkgs=$$(go list -f '{{range .TestImports}}{{if eq . "$(TESTUTIL)"}}{{$$.ImportPath}} {{end}}{{end}}{{range .XTestImports}}{{if eq . "$(TESTUTIL)"}}{{$$.ImportPath}} {{end}}{{end}}' ./...) && \
	  go test -count=1 $$pkgs -update

.PHONY: vet
vet: ## Run go vet
	go vet ./...

.PHONY: lint
lint: ## Run golangci-lint v2.16.0 (built with Go 1.27 or newer; GOLANGCI=path to pick one)
	$(call need,$(GOLANGCI),install it with go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0)
	$(GOLANGCI) run ./...

.PHONY: cgo-check
cgo-check: ## Fail if any non-stdlib package in the build uses cgo, on all 6 targets
	@# With CGO_ENABLED=0 cgo files are silently excluded, so we must list with
	@# cgo ON to see them. Standard-library cgo (net, os/user) is fine: it has
	@# pure-Go fallbacks that the release build uses.
	@set -e; for t in $(TARGETS); do \
	  out=$$(CGO_ENABLED=1 GOOS=$${t%/*} GOARCH=$${t#*/} go list -deps \
	    -f '{{if and .CgoFiles (not .Standard)}}{{.ImportPath}}{{end}}' $(CMD_PATH)); \
	  if [ -n "$$out" ]; then echo "cgo found for $$t: $$out"; exit 1; fi; \
	done; echo "no cgo outside the standard library ($(words $(TARGETS)) targets)"

.PHONY: test-race
test-race: ## Run the tests with the race detector (cgo on for the test binary only)
	@# The race detector needs cgo. Release builds never use it: this only
	@# instruments the test binaries.
	$(call need,$$(go env CC),install a C compiler (gcc or clang))
	$(ffmpeg_note)
	CGO_ENABLED=1 go test -race -count=1 ./...

# darwin and windows cannot run here: vet their code paths and compile their
# tests (-exec /bin/true builds each test binary without running it).
CROSS_TARGETS := darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

.PHONY: cross-check
cross-check: ## Vet and compile the tests for darwin and windows (amd64, arm64)
	@set -e; for t in $(CROSS_TARGETS); do \
	  GOOS=$${t%/*} GOARCH=$${t#*/} go vet ./...; \
	  GOOS=$${t%/*} GOARCH=$${t#*/} go test -count=1 -run '^$$' -exec /bin/true ./... >/dev/null; \
	  echo "$$t: vet ok, tests compile"; \
	done

.PHONY: check
check: vet lint cgo-check test ## Everything CI runs: vet, lint, cgo guard, tests

.PHONY: tidy
tidy: ## go mod tidy
	go mod tidy

.PHONY: blood-grammar
blood-grammar: ## Rebuild the Blood tables of kx symbols from the pinned grammar (overwrites them)
	./ci/blood-grammar.sh

.PHONY: rattle-grammar
rattle-grammar: ## Rebuild the Rattle tables of kx symbols from the pinned grammar (overwrites them)
	./ci/rattle-grammar.sh

.PHONY: symbols
symbols: ## Regenerate the curated stdlib symbols for kx eval
	go generate ./internal/script/symbols

## --- Release -----------------------------------------------------------------

.PHONY: notices
notices: ## Regenerate THIRD_PARTY_NOTICES from what the 6 targets link (commit it)
	@# Reads `go list -deps` per target with the release tags (GOFLAGS above)
	@# and the module cache; fails if a linked module has no license file.
	go run ./ci/notices

.PHONY: spdx-check
spdx-check: ## Fail if a source file lacks its SPDX license tag (CI)
	./ci/spdx-check.sh

.PHONY: notices-check
notices-check: ## Fail if THIRD_PARTY_NOTICES is out of date (CI)
	go run ./ci/notices -check

# Generators: their output is committed and reruns are byte-identical with
# the pinned tools (DOCKER=1 has them; `make dev-tools` checks yours).
.PHONY: webp-fixtures
webp-fixtures: ## Regenerate testdata/libwebp with libwebp 1.3.2's tools (overwrites it)
	go run ./ci/webpfixtures

.PHONY: fonts
fonts: ## Regenerate the embedded SVG fonts from Liberation 2.1.5 with fonttools (overwrites them)
	sh internal/svg/fonts/gen.sh

.PHONY: dist
dist: ## Build the 6 targets into dist/, then release archives and SHA256SUMS
	@mkdir -p dist
	@set -e; for t in $(TARGETS); do \
	  os=$${t%/*}; arch=$${t#*/}; ext=; [ "$$os" = windows ] && ext=.exe; \
	  GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags '$(LDFLAGS)' \
	    -o dist/$(BINARY)-$$os-$$arch$$ext $(CMD_PATH); \
	  echo "dist/$(BINARY)-$$os-$$arch$$ext"; \
	done
	@# Each archive holds the binary with LICENSE, NOTICE (kx is Apache-2.0),
	@# THIRD_PARTY_NOTICES (its dependencies' licenses require it), README and docs.
	@# Timestamps are the commit's, so the same commit gives the same bytes.
	@# SHA256SUMS lists only this run's archives, whatever else is in dist/.
	SOURCE_DATE_EPOCH=$(SOURCE_DATE_EPOCH) go run ./ci/release -version $(VERSION) dist

.PHONY: install-test
install-test: ## Run install.sh against dist/ (make dist first), served on localhost
	./ci/install-test.sh dist

.PHONY: clean
clean: ## DESTRUCTIVE (local only): delete ./kx and dist/
	rm -f $(BINARY) $(BINARY).exe
	rm -rf dist

## --- Benchmarks --------------------------------------------------------------

.PHONY: bench
bench: build ## Startup time and kx vs Python on 5 tasks (needs python3)
	go run ./bench -kx ./$(BINARY)

## --- Local machine -----------------------------------------------------------
##     dev-ci-* need Docker. They replace GitHub Actions runs (which cost
##     minutes) with the same checks in a local container.


.PHONY: dev-ci-run
dev-ci-run: ## Run the CI checks in Docker on the working tree (read-only mount); caches in volumes kx-ci-*
	docker build -q -t $(CI_IMAGE) ci >/dev/null
	@# Module and build caches live in named volumes so reruns are fast. The
	@# checkout is mounted read-only: the run works on a copy.
	docker run --rm -v "$(CURDIR)":/repo:ro -v kx-ci-gomod:/go/pkg/mod -v kx-ci-cache:/root/.cache $(CI_IMAGE)

.PHONY: dev-ci-clean
dev-ci-clean: ## DESTRUCTIVE (local only): remove the CI/dev image and its cache volumes (rebuilt on the next run)
	-docker image rm $(CI_IMAGE)
	-docker volume rm kx-ci-gomod kx-ci-cache kx-dev-cache

.PHONY: dev-tools
dev-tools: ## List the development tools found here, their versions and what needs them
	@GOLANGCI=$(GOLANGCI) ./ci/dev-tools.sh

.PHONY: dev-install
dev-install: ## Install kx into GOBIN (go env GOBIN, else GOPATH/bin)
	go install -trimpath -ldflags '$(LDFLAGS)' $(CMD_PATH)

endif
