# dun — build/install with a version + source stamp.
#
# `make install` builds the stamped binary into ~/.local/bin/dun (override with
# BINDIR=…). It self-updates from this tree (cmd/dun/selfupdate.go). It also
# runs `make web` when the installed web client is stale (missing, or a file
# under mobile/ is newer than $(WEB_ROOT)/index.html) so dund finds it
# without --web-root; when node or pnpm cannot run (make doctor) it prints a
# note and skips that.
#
# `make doctor` checks the toolchain each target needs, running every tool
# (a Homebrew node whose dylib was upgraded away is on PATH and still dead).
#
# `make install-launcher` puts a LAUNCHER SCRIPT on your PATH instead
# (tools/dun.sh): it rebuilds from this tree when anything changed and execs
# the result. The binary it manages lives in ~/.cache/dun (override with
# DUN_BIN); skip the check with DUN_NO_AUTOBUILD=1.
#
# `make build` produces ./dun the same way, stamped. A plain
# `go install ./cmd/dun` leaves srcDir empty and never updates itself.
#
# `make dist` builds the release builds (-tags release, -X main.channel=
# release): they carry the manifest URL and the minisign key, install tools
# from the pinned release/deps.json, and update from signed releases. See
# the dist target below and plan item 47. Releasing is two steps:
# `make stage VERSION=vX.Y.Z` builds and uploads a draft release, and
# `make release VERSION=vX.Y.Z` has it signed (websign: Carl approves in his
# browser) and publishes it. Every build carries the
# manifest URL; a source build reads it only on /upgrade --channel=release,
# which installs the newest release over it (docs/decisions.md).

SRCDIR  := $(abspath $(dir $(lastword $(MAKEFILE_LIST))))
# --match: only a release tag names a version, never the rolling "beta" tag
# ci.yml moves to each main it publishes (docs/relay.md "The beta channel").
VERSION := $(shell git -C $(SRCDIR) describe --tags --match 'v[0-9]*' --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION) -X main.srcDir=$(SRCDIR)
# The toolchains `make doctor FIX=1` installs come first, ahead of a distro
# node built without TypeScript support (tools/doctor.sh).
# (foreach leaves a space between and before its words: " b:" is not the
# directory b, so go was found only when it was on PATH already.)
export PATH := $(subst : ,:,$(strip $(foreach d,/usr/local/node/bin /usr/local/go/bin,$(if $(wildcard $(d)),$(d):))))$(PATH)

GOBIN   := $(shell go env GOBIN 2>/dev/null)
ifeq ($(GOBIN),)
GOBIN   := $(shell go env GOPATH 2>/dev/null)/bin
endif
# Where `make install` puts the binary.
BINDIR  := $(HOME)/.local/bin
# Where the launcher keeps the binary it builds. Must match tools/dun.sh.
DUN_BIN := $(if $(XDG_CACHE_HOME),$(XDG_CACHE_HOME),$(HOME)/.cache)/dun/dun

# Where `make web` installs the built client that dund serves (--web-root).
WEB_ROOT := $(if $(XDG_DATA_HOME),$(XDG_DATA_HOME),$(HOME)/.local/share)/dun/web

.PHONY: doctor fresh-build build install install-launcher run test test-build test-vet test-go test-fixtures test-clients test-desk test-pinned test-pinned-all test-changed test-pkg test-list clean schema web ux webapp desk dun-acp notices dist dist-beta tag stage release sign-release site site-push

doctor: ## check the toolchain to build and test, each tool run, not just found; FIX=1 installs it (apt or brew); RELEASE=1 adds the release and site tools (tools/doctor.sh)
	@tools/doctor.sh $(if $(FIX),--fix) $(if $(RELEASE),--release)

fresh-build: ## build this tree on a fresh ubuntu:24.04 container from the README steps alone (TEST=1 adds make test; docker)
	@tools/fresh-build.sh

build: ## build ./dun (version + source stamped)
	go build -ldflags "$(LDFLAGS)" -o dun ./cmd/dun

install: ## build the stamped binary into ~/.local/bin/dun (BINDIR=… to change)
	@mkdir -p $(BINDIR)
	go build -ldflags "$(LDFLAGS)" -o $(BINDIR)/dun.tmp ./cmd/dun
	@mv -f $(BINDIR)/dun.tmp $(BINDIR)/dun
	@echo "installed $(BINDIR)/dun @ $(VERSION)"
	@case ":$$PATH:" in *":$(BINDIR):"*) ;; *) echo "note: $(BINDIR) is not on PATH";; esac
	@if [ ! -f $(WEB_ROOT)/index.html ] || [ -n "$$(find mobile \( -path mobile/node_modules -o -path mobile/dist -o -path mobile/.expo \) -prune -o -type f -newer $(WEB_ROOT)/index.html -print -quit)" ]; then \
	  if tools/doctor.sh web >/dev/null 2>&1; then $(MAKE) web; else echo "note: web client is stale but node or pnpm cannot run (make doctor); skipped (make web)"; fi; \
	fi

install-launcher: ## put the self-rebuilding launcher on PATH (dun is always the latest)
	@mkdir -p $(dir $(DUN_BIN)) $(GOBIN)
	go build -ldflags "$(LDFLAGS)" -o $(DUN_BIN) ./cmd/dun
	@sed 's|__SRCDIR__|$(SRCDIR)|' tools/dun.sh > $(GOBIN)/dun.tmp
	@chmod +x $(GOBIN)/dun.tmp && mv -f $(GOBIN)/dun.tmp $(GOBIN)/dun
	@echo "installed $(GOBIN)/dun (launcher) → $(DUN_BIN) @ $(VERSION)"

run: ## build + launch the TUI
	go run -ldflags "$(LDFLAGS)" ./cmd/dun -tui

# The binaries the tests run. A test does not build one (Carl, 2026-12-11:
# "We should NOT build binaries in test. Running a binary for artifact
# conformance seems normal."): tools/testfixtures makes them in
# DUN_TEST_FIXTURES, and a test waits there for the one it runs
# (internal/testfixture). They are this tree's dun, built (one link), and
# the real releases tools/testfixtures/releases.json pins, the old side of
# the upgrade tests: downloaded once for this os/arch into
# $(XDG_CACHE_HOME or ~/.cache)/dun/releases, the signed manifest checked
# against release/minisign.pub and every file's sha256 against the pins, and
# no network once cached (DUN_TEST_OFFLINE=1: none at all; a test whose
# release is not cached then skips). Every other program a test runs is the
# test binary playing it (docs/decisions.md). Every target below that runs
# go test makes them AT THE SAME TIME as go test, not before it: a package
# that runs none never waits for them; one that does waits only for its
# own. The dir is marked "being built" (.building) first, so a test that
# starts before the build does and finds its fixture stale waits instead
# of failing; if the build cannot even start, the mark goes and the tests
# fail at once. The dir is NOT cleared: a rebuild that comes out the same
# leaves the fixture and its .ok as they were, mtimes too, and a test that
# finds its fixture fresh (its .ok newer than the Go source, the same
# toolchain) reads only those, so go test's cache, which keys a result on
# the files a test read, keeps it: a second make test with no change shows
# those packages (cached).
# make test-fixtures alone is for a plain go test.
export DUN_TEST_FIXTURES ?= $(SRCDIR)/tmp/testfixtures
FIXTURES_MARK := mkdir -p "$(DUN_TEST_FIXTURES)" && echo starting > "$(DUN_TEST_FIXTURES)/.building"
FIXTURES_BUILD := go run ./tools/testfixtures -dir "$(DUN_TEST_FIXTURES)" || { rm -f "$(DUN_TEST_FIXTURES)/.building"; false; }

test-fixtures: ## make the binaries the tests run in DUN_TEST_FIXTURES (default tmp/testfixtures): this tree's dun, and the pinned releases (cached)
	@$(FIXTURES_MARK)
	$(FIXTURES_BUILD)

# make test: the steps run side by side (tools/parallel.sh), and go test
# runs the packages whose serial tests are the long pole in shards
# (tools/gotest.sh: SHARDS=… to change, SHARDS= for plain go test ./...).
# docs/notes/test-times.md has the timings and the reasons.
# tools/two-worktrees.sh is the D4 guard (two worktrees run a package's
# tests at once and both pass): it runs go test, so it is a step here, not a
# test (docs/notes/two-worktree-suite-guard.md).
test: ## build + vet (Linux and macOS, CLI-14) + test, and the recorder (its own module), and the two-worktree guard
	@$(FIXTURES_MARK)
	tools/parallel.sh '$(FIXTURES_BUILD)' 'go build ./...' 'go vet ./...' 'GOOS=darwin go vet ./...' \
	  tools/gotest.sh 'cd tools/ttyrec && go vet ./... && go test ./...' tools/two-worktrees.sh

# make test in three parts, one after another, for CI: each is a step of its
# own there, with its own time and log, and the build fills the cache the
# vets and tests then read (side by side on CI's 4 cores, five cold compiles
# of the same packages took 16.5 min on 2026-12-12). make test-build;
# make test-vet; make test-go is make test.
test-build: ## make test's builds: the test fixtures (this tree's dun, the pinned releases) and go build ./...
	@$(FIXTURES_MARK)
	tools/parallel.sh '$(FIXTURES_BUILD)' 'go build ./...'

test-vet: ## make test's vets: Linux, macOS (CLI-14) and the recorder
	tools/parallel.sh 'go vet ./...' 'GOOS=darwin go vet ./...' 'cd tools/ttyrec && go vet ./...'

test-go: ## make test's tests: go test (sharded), the recorder's, the two-worktree guard (after make test-build)
	tools/parallel.sh tools/gotest.sh 'cd tools/ttyrec && go test ./...' tools/two-worktrees.sh

# make test-pinned: the tests that can reach the tools release/deps.json pins,
# against those pins, not the ones on this box. tools/pinned-tools.sh downloads
# them for this os/arch into $(XDG_CACHE_HOME or ~/.cache)/dun/pinned
# (sha256-checked, cached) and exports DUN_POLY_LSP_MCP and DUN_RAGLIT; not
# PATH (--no-path): dun finds its tools by those two, and a changed PATH would
# be a new test-cache key for every test that runs a command.
# Only the packages whose tests import the code that resolves or runs the tools
# are tested (tools/pinned-pkgs.sh); the build, the vets and the other packages
# do not change with the pins, and make test ran them. make test-pinned-all is
# the whole of make test under the pins, as CI runs it.
# The local gate before a merge is make test-changed and make test-pinned;
# CI's full run on the tagged commit is the last check (docs/notes/test-times.md).
# Needs jq, curl, sha256sum, tar.
test-pinned: ## the packages that reach the pinned tools, against the release/deps.json pins (before a merge or release)
	@$(FIXTURES_MARK)
	eval "$$(tools/pinned-tools.sh --no-path)" && tools/parallel.sh '$(FIXTURES_BUILD)' 'PKGS="$$(tools/pinned-pkgs.sh)" tools/gotest.sh'

test-pinned-all: ## make test, all of it, against the release/deps.json pins (what CI runs)
	eval "$$(tools/pinned-tools.sh)" && $(MAKE) test

# make test-clients: mcpx conformance. Go replays the call fixtures and the
# cross-check (generated Python and TS modules of every tool snapshot through
# both runtimes against one fake server); then each runtime's own suite.
test-clients: ## mcpx conformance: fixtures, Python + JS runtimes, generated-module cross-check
	go test -count=1 ./internal/mcpx/protocol/... ./internal/mcpx/crosscheck/...
	cd clients/python && python3 -I -B -m unittest discover -s tests -t .
	cd clients/js && node --test test/*.test.js

test-desk: ## dun-acp's desk (desk/): type check and unit tests (pnpm, node)
	cd desk && pnpm install --frozen-lockfile && pnpm run typecheck && pnpm run test

# While working, and as the local gate before a merge (with make test-pinned):
# test only what a change touches (tools/test-changed.sh), then the tests the
# change adds or edits again with -count=5, to meet a flake before main does.
# The full make test is CI's, on the tagged commit (docs/notes/test-times.md).
BASE ?= main
test-changed: ## test the packages changed vs BASE (default main) and the packages that import them; new or changed tests -count=5
	@$(FIXTURES_MARK)
	tools/parallel.sh '$(FIXTURES_BUILD)' 'BASE=$(BASE) tools/test-changed.sh'

P ?= ./...
test-pkg: ## test the packages P names (P=./internal/tui/...), make test's flags
	@$(FIXTURES_MARK)
	tools/parallel.sh '$(FIXTURES_BUILD)' 'go test $(P)'

test-list: ## list every test in the corpus: Go, Python under examples/, jest under mobile/ (tools/testlist)
	@go run ./tools/testlist

# A UX walk: hermetic dun + stub LLM, recorded at each of the walk's sizes;
# writes tmp/ux-run-<walk>-<stamp>-<cols>x<rows>/ per size
# for the lenny / george / ives agents. Not part of `test` (about a minute a size).
WALK ?= onboarding
ux: ## walk dun as a new user (WALK=onboarding) → tmp/ux-run-*/
	bin/ux $(WALK)

schema: ## regenerate mobile/schema.graphql from dund's operations
	go run ./cmd/dun dund schema > mobile/schema.graphql

web: ## build the client (mobile/, react-native-web) and install it for dund's --web-root
	@tools/doctor.sh web >/dev/null || tools/doctor.sh web
	cd mobile && pnpm install --frozen-lockfile && pnpm export:web
	@rm -rf $(WEB_ROOT).new && mkdir -p $(dir $(WEB_ROOT)) && cp -r mobile/dist $(WEB_ROOT).new
	printf '{"v":"%s"}\n' "$$(date -u +%Y%m%dT%H%M%SZ)" > $(WEB_ROOT).new/version.json
	@for b in $$(grep -oE '/_expo/[A-Za-z0-9_/.-]+\.(js|css)' $(WEB_ROOT).new/index.html | sort -u); do \
	  [ -f "$(WEB_ROOT).new$$b" ] || { echo "make web: $$b is named by index.html but missing from the export; the live root is kept"; exit 1; }; \
	done
	@if [ -d $(WEB_ROOT) ]; then mv $(WEB_ROOT) $(WEB_ROOT).old; fi
	@mv $(WEB_ROOT).new $(WEB_ROOT) && rm -rf $(WEB_ROOT).old
	@echo "installed the web client → $(WEB_ROOT)"

# Release builds: one tar.gz per binary (dun, dun-acp) and platform, and an
# UNSIGNED dun-manifest.json (tools/mkmanifest: dun's and dun-acp's entries
# from these archives, the tools' from
# release/deps.json, and key_next from release/key_next.json when it is
# there). make dist uploads nothing; make stage builds and uploads the draft;
# make release signs and publishes it. The signing key is never here: it is
# in 1Password, and the page signs in Carl's browser (tools/opsign.sh).
#
# release/deps.json is filled by hand from poly-lsp-mcp's and raglit's own
# releases: per tool {"version": "vX.Y.Z", "files": {"linux_amd64": {"url",
# "sha256", "size"}, …}}, the sha256 and size of each tool's
# <name>_<os>_<arch>.tar.gz as published (sha256sum, stat -c %s). The release
# builds embed it, so it is filled BEFORE make dist. Each version must be
# the tool's Recommended in release/supported.go (every build's table; a
# test checks the two agree), so set that first.
RELEASE_VERSION ?= $(VERSION)
RELEASE_DIR     := dist/$(RELEASE_VERSION)
RELEASE_TARGETS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64
RELEASE_URL     := https://github.com/IodeSystems/dun/releases/download/$(RELEASE_VERSION)
RELEASE_LDFLAGS := -s -w -X main.version=$(RELEASE_VERSION) -X main.channel=release
RELEASE_SUMMARY ?=

desk: ## dun-acp's desk (desk/) → internal/acpgw/deskdist, which dun-acp's release build embeds (pnpm, node)
	cd desk && pnpm install --frozen-lockfile && pnpm run build
	rm -rf internal/acpgw/deskdist && cp -r desk/dist internal/acpgw/deskdist

# A local dun-acp has the desk built in but is not a release (no
# main.channel=release): it says "development build" in the desk and does not
# update itself. make dist builds the release ones (docs/relay.md "Updating").
dun-acp: desk ## ./dun-acp with the desk built in (docs/dun-acp.md); a development build
	go build -tags release -ldflags "-X main.version=$(VERSION)" -o dun-acp ./cmd/dun-acp

webapp: ## the web app (mobile/, exported for the web) → internal/dundapi/webdist, which a release build embeds (pnpm, node)
	@tools/doctor.sh webapp >/dev/null || tools/doctor.sh webapp
	cd mobile && pnpm install --frozen-lockfile && pnpm run gen && pnpm run export:web
	rm -rf internal/dundapi/webdist && cp -r mobile/dist internal/dundapi/webdist
	printf '{"v":"%s"}\n' "$(VERSION)" > internal/dundapi/webdist/version.json
	@for b in $$(grep -oE '/_expo/[A-Za-z0-9_/.-]+\.(js|css)' internal/dundapi/webdist/index.html | sort -u); do \
	  [ -f "internal/dundapi/webdist$$b" ] || { echo "make webapp: $$b is named by index.html but missing from the export"; exit 1; }; \
	done

# make notices: the license check over every dependency a release ships (Go
# modules linked into cmd/dun and cmd/dun-acp, mobile/'s and desk/'s
# production npm packages) and THIRD_PARTY_NOTICES.md. It fails on an unknown
# or non-allowed license (tools/notices). Needs mobile/node_modules and
# desk/node_modules (make webapp and make desk install them). make
# release runs it and puts the file in dist/<version>/ and every tarball.
notices: ## check dependency licenses; write THIRD_PARTY_NOTICES.md (needs pnpm install in mobile/ and desk/)
	GOWORK=off go run ./tools/notices -o THIRD_PARTY_NOTICES.md

# $(call archives,DIR,TARGETS,LDFLAGS): dun_<os>_<arch>.tar.gz and
# dun-acp_<os>_<arch>.tar.gz in DIR for each os/arch of TARGETS, built with
# -tags release and LDFLAGS, with LICENSE and DIR/THIRD_PARTY_NOTICES.md.
define archives
	@for t in $(2); do \
		os=$${t%/*}; arch=$${t#*/}; d=$(1)/dun_$${os}_$${arch}; \
		echo "build $$os/$$arch"; mkdir -p $$d || exit 1; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -tags release -ldflags "$(3)" -o $$d/dun ./cmd/dun || exit 1; \
		cp LICENSE $$d/LICENSE && cp $(1)/THIRD_PARTY_NOTICES.md $$d/ || exit 1; \
		tar -C $$d -czf $(1)/dun_$${os}_$${arch}.tar.gz dun LICENSE THIRD_PARTY_NOTICES.md || exit 1; rm -rf $$d; \
		d=$(1)/dun-acp_$${os}_$${arch}; mkdir -p $$d || exit 1; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -tags release -ldflags "$(3)" -o $$d/dun-acp ./cmd/dun-acp || exit 1; \
		cp LICENSE $$d/LICENSE && cp $(1)/THIRD_PARTY_NOTICES.md $$d/ || exit 1; \
		tar -C $$d -czf $(1)/dun-acp_$${os}_$${arch}.tar.gz dun-acp LICENSE THIRD_PARTY_NOTICES.md || exit 1; rm -rf $$d; \
	done
endef

dist: webapp desk ## release builds (dun, dun-acp) + unsigned dun-manifest.json → dist/<version>/ (RELEASE_VERSION=vX.Y.Z)
	@case "$(RELEASE_VERSION)" in v[0-9]*.[0-9]*.[0-9]*-*|*-dirty|*-g*) echo "make dist: $(RELEASE_VERSION) is not vX.Y.Z (tag a clean commit, or RELEASE_VERSION=vX.Y.Z)"; exit 1;; v[0-9]*.[0-9]*.[0-9]*) ;; *) echo "make dist: $(RELEASE_VERSION) is not vX.Y.Z (tag a clean commit, or RELEASE_VERSION=vX.Y.Z)"; exit 1;; esac
	@if grep -q PLACEHOLDER release/minisign.pub; then echo; echo "WARNING: release/minisign.pub is the PLACEHOLDER: these builds can never update (aw4 issue i_1m5r9bx5a53x000taq6xar)"; echo; fi
	rm -rf $(RELEASE_DIR) && mkdir -p $(RELEASE_DIR)
	GOWORK=off go run ./tools/notices -o $(RELEASE_DIR)/THIRD_PARTY_NOTICES.md
	$(call archives,$(RELEASE_DIR),$(RELEASE_TARGETS),$(RELEASE_LDFLAGS))
	go run ./tools/mkmanifest -version $(RELEASE_VERSION) -dist $(RELEASE_DIR) -url $(RELEASE_URL) \
		-summary "$(RELEASE_SUMMARY)" -o $(RELEASE_DIR)/dun-manifest.json
	@ls -l $(RELEASE_DIR)

# make dist-beta: the beta channel's builds (docs/relay.md "The beta
# channel"), what ci.yml's beta job publishes for every main that passes CI:
# the release builds' recipe for BETA_TARGETS (linux/amd64: the staging
# box), stamped main.version=$(BETA_VERSION) main.channel=beta, and an
# UNSIGNED dun-beta-manifest.json ("channel": "beta", the commit) for the
# rolling prerelease tagged beta. BETA_VERSION is vX.Y.Z-beta.N.g<sha>
# (tools/beta-version.sh: the newest release's next patch, the run number,
# the commit). Nothing here signs or uploads; tools/publish-beta.sh does the
# upload, in CI. A beta is never a release: no release client reads it.
BETA_VERSION ?=
BETA_COMMIT  ?= $(shell git -C $(SRCDIR) rev-parse HEAD 2>/dev/null)
BETA_TARGETS ?= linux/amd64
BETA_DIR     := dist/beta
BETA_URL     := https://github.com/IodeSystems/dun/releases/download/beta
BETA_LDFLAGS  = -s -w -X main.version=$(BETA_VERSION) -X main.channel=beta

dist-beta: webapp desk ## the beta channel's builds + unsigned dun-beta-manifest.json → dist/beta/ (BETA_VERSION=vX.Y.Z-beta.N.g<sha>; ci.yml)
	@case "$(BETA_VERSION)" in v[0-9]*.[0-9]*.[0-9]*-beta.[0-9]*) ;; *) echo "make dist-beta: BETA_VERSION=vX.Y.Z-beta.N.g<sha> (tools/beta-version.sh), not '$(BETA_VERSION)'"; exit 1;; esac
	rm -rf $(BETA_DIR) && mkdir -p $(BETA_DIR)
	GOWORK=off go run ./tools/notices -o $(BETA_DIR)/THIRD_PARTY_NOTICES.md
	$(call archives,$(BETA_DIR),$(BETA_TARGETS),$(BETA_LDFLAGS))
	go run ./tools/mkmanifest -channel beta -commit "$(BETA_COMMIT)" -version $(BETA_VERSION) -dist $(BETA_DIR) -url $(BETA_URL) \
		-summary "main at $(BETA_COMMIT)" -o $(BETA_DIR)/dun-beta-manifest.json
	@ls -l $(BETA_DIR)

# make stage VERSION=vX.Y.Z: the release builds, uploaded as a DRAFT release
# (clients never see a draft). VERSION must be a pushed tag on HEAD, with a
# clean tree. Again for the same version replaces the draft's files.
tag: ## tag HEAD vX.Y.Z once ci.yml passed on it, push the tag, start release.yml (VERSION=vX.Y.Z)
	tools/tag-release.sh "$(VERSION)"

stage: ## build vX.Y.Z and upload it as a draft release (VERSION=vX.Y.Z, a pushed tag at HEAD; gh)
	tools/stage-release.sh "$(VERSION)"

# make release VERSION=vX.Y.Z: check the staged draft, have its manifest
# signed (tools/opsign.sh: websign, so Carl approves on his phone or laptop),
# and publish it (tools/sign-release.sh). YES=1 publishes without asking.
release: ## sign (Carl approves, websign) and publish the staged draft (VERSION=vX.Y.Z; gh, websign)
	tools/sign-release.sh "$(VERSION)"

sign-release: release

# dun.iodesystems.com (docs/registry.md), served by hz as a static service:
# the page and the registry index, signed with the release key
# (tools/opsign.sh: websign, or 1Password here). hz's API is
# on the home network, so the push runs here, not in CI. The entries'
# sources are not published, only the index.
SITE_DIR := dist/site

site: ## the site and the signed registry → dist/site (signed: tools/opsign.sh; minisign on PATH)
	rm -rf $(SITE_DIR) && mkdir -p $(SITE_DIR)
	cp -r site/. $(SITE_DIR)/
	python3 tools/promptsize/benchpage.py $(SITE_DIR)/bench
	rm -rf $(SITE_DIR)/registry/v1/extensions $(SITE_DIR)/registry/v1/presets $(SITE_DIR)/registry/v1/tools
	go run ./tools/mkregistry -src site/registry/v1 -root . -o $(SITE_DIR)/registry/v1/index.json
	tools/opsign.sh $(SITE_DIR)/registry/v1/index.json "dun registry"
	minisign -V -p release/minisign.pub -m $(SITE_DIR)/registry/v1/index.json

site-push: site ## build, sign and push dist/site to hz (HZ_URL, HZ_TOKEN: the site service's; hz-client on PATH)
	@test -n "$$HZ_URL" && test -n "$$HZ_TOKEN" || { echo "make site-push: HZ_URL and HZ_TOKEN (the site service's Integration panel in hz)"; exit 1; }
	hz-client site push $(SITE_DIR)

clean:
	rm -f ./dun
