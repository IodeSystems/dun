# dun — build/install with a version + source stamp.
#
# `make install` builds the stamped binary into ~/.local/bin/dun (override with
# BINDIR=…). It self-updates from this tree (cmd/dun/selfupdate.go).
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
# --match: only a release tag names a version, never the rolling tags
# (unstable, which ci.yml moves to each dev it publishes; beta-channel;
# the old beta: docs/relay.md "Channels").
VERSION := $(shell git -C $(SRCDIR) describe --tags --match 'v[0-9]*' --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION) -X main.srcDir=$(SRCDIR)
# The toolchains `make doctor FIX=1` installs come first, ahead of a distro
# node built without TypeScript support (tools/doctor.sh).
# (foreach leaves a space between and before its words: " b:" is not the
# directory b, so go was found only when it was on PATH already.)
# On CI, actions/setup-go has put go.mod's go first: /usr/local/go (the
# self-hosted runner's, older) must not come ahead of it under
# GOTOOLCHAIN=local (2026-12-14: "requires go >= 1.27.5, running 1.26.11").
TOOLCHAIN_DIRS := /usr/local/node/bin $(if $(GITHUB_ACTIONS),,/usr/local/go/bin)
export PATH := $(subst : ,:,$(strip $(foreach d,$(TOOLCHAIN_DIRS),$(if $(wildcard $(d)),$(d):))))$(PATH)

GOBIN   := $(shell go env GOBIN 2>/dev/null)
ifeq ($(GOBIN),)
GOBIN   := $(shell go env GOPATH 2>/dev/null)/bin
endif
# Where `make install` puts the binary.
BINDIR  := $(HOME)/.local/bin
# Where the launcher keeps the binary it builds. Must match tools/dun.sh.
DUN_BIN := $(if $(XDG_CACHE_HOME),$(XDG_CACHE_HOME),$(HOME)/.cache)/dun/dun

.PHONY: doctor setup fresh-build build install install-launcher run test test-build test-vet test-go test-fixtures test-clients test-desk e2e-systems test-pinned test-pinned-all test-changed test-pkg test-list clean ux desk dun-acp notices dist dist-unstable rc-branch tag stage release sign-release site site-push

doctor: ## check the toolchain to build and test, each tool run, not just found; FIX=1 installs it (apt or brew); RELEASE=1 adds the release and site tools (tools/doctor.sh)
	@tools/doctor.sh $(if $(FIX),--fix) $(if $(RELEASE),--release)

fresh-build: ## build this tree on a fresh ubuntu:24.04 container from the README steps alone (TEST=1 adds make test; docker)
	@tools/fresh-build.sh

setup: ## make this checkout offline-ready: vendor every dependency from the local module cache (GOPROXY=off; docs/dependencies.md)
	@GOPROXY=off go mod vendor
	@echo "vendor/ ready — dependency sources readable at vendor/ (docs/dependencies.md, Session offline readiness)"

build: ## build ./dun (version + source stamped)
	go build -ldflags "$(LDFLAGS)" -o dun ./cmd/dun

install: ## build the stamped binary into ~/.local/bin/dun (BINDIR=… to change)
	@mkdir -p $(BINDIR)
	go build -ldflags "$(LDFLAGS)" -o $(BINDIR)/dun.tmp ./cmd/dun
	@mv -f $(BINDIR)/dun.tmp $(BINDIR)/dun
	@echo "installed $(BINDIR)/dun @ $(VERSION)"
	@case ":$$PATH:" in *":$(BINDIR):"*) ;; *) echo "note: $(BINDIR) is not on PATH";; esac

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
# test (docs/notes/two-worktree-suite-guard.md). tools/tag-release-test.sh
# checks make tag's and make rc-branch's refusals in a throwaway repository;
# tools/sign-release-test.sh make release's publishing (the beta channel's
# upload), with a fake gh; tools/publish-unstable-test.sh ci.yml's unstable
# publishing (the unstable tag and, for the transition, the old beta tag).
test: ## build + vet (Linux and macOS, CLI-14) + test, and the recorder (its own module), the two-worktree guard, make tag's checks
	@$(FIXTURES_MARK)
	tools/parallel.sh '$(FIXTURES_BUILD)' 'go build ./...' 'go vet ./...' 'GOOS=darwin go vet ./...' \
	  tools/gotest.sh 'cd tools/ttyrec && go vet ./... && go test ./...' tools/two-worktrees.sh tools/tag-release-test.sh tools/sign-release-test.sh tools/publish-unstable-test.sh tools/unstable-version-test.sh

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

test-go: ## make test's tests: go test (sharded), the recorder's, the two-worktree guard, make tag's checks (after make test-build)
	tools/parallel.sh tools/gotest.sh 'cd tools/ttyrec && go test ./...' tools/two-worktrees.sh tools/tag-release-test.sh tools/sign-release-test.sh tools/publish-unstable-test.sh tools/unstable-version-test.sh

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

# Several systems in one browser, end to end (tools/e2e-systems.mjs): its own
# hostless relay on 127.0.0.1:27800, a host per system, one headless Chrome
# (CHROME=… to pick it), never the live desk. Under a memory cap where
# systemd-run is there. Screenshots and logs → $(E2E_SYSTEMS)/.
E2E_SYSTEMS ?= tmp/e2e-systems
E2E_CAP := $(shell command -v systemd-run >/dev/null 2>&1 && echo "systemd-run --user --scope -p MemoryMax=8G -q")
e2e-systems: ## several systems, one origin each, in one browser: switch, lock, Prove isolation, the canary check (tools/e2e-systems.mjs)
	cd desk && pnpm install --frozen-lockfile && pnpm run build
	go build -o $(E2E_SYSTEMS)/dun-acp ./cmd/dun-acp
	$(E2E_CAP) node tools/e2e-systems.mjs $(E2E_SYSTEMS)/dun-acp desk/dist $(E2E_SYSTEMS)/work $(E2E_SYSTEMS)/shots

# While working, and as the local gate before a merge (with make test-pinned):
# test only what a change touches (tools/test-changed.sh), then the tests the
# change adds or edits again with -count=5, to meet a flake before dev does.
# The full make test is CI's, on the tagged commit (docs/notes/test-times.md).
# tools/statelint (no package-level state in the relay and a system's code,
# docs/relay.md "Isolation") runs whenever a Go file changed; make test runs
# it with the rest, like tools/testlint.
# BASE is dev, where development lands (docs/decisions.md "Branches: dev,
# vN.x release branches, RC tags"); on a vN.x release branch, BASE=origin/vN.x.
BASE ?= origin/dev
test-changed: ## test the packages changed vs BASE (default origin/dev) and the packages that import them; new or changed tests -count=5
	@$(FIXTURES_MARK)
	tools/parallel.sh '$(FIXTURES_BUILD)' 'BASE=$(BASE) tools/test-changed.sh'

P ?= ./...
test-pkg: ## test the packages P names (P=./internal/tui/...), make test's flags
	@$(FIXTURES_MARK)
	tools/parallel.sh '$(FIXTURES_BUILD)' 'go test $(P)'

test-list: ## list every test in the corpus: Go, and Python under examples/ (tools/testlist)
	@go run ./tools/testlist

# A UX walk: hermetic dun + stub LLM, recorded at each of the walk's sizes;
# writes tmp/ux-run-<walk>-<stamp>-<cols>x<rows>/ per size
# for the lenny / george / ives agents. Not part of `test` (about a minute a size).
WALK ?= onboarding
ux: ## walk dun as a new user (WALK=onboarding) → tmp/ux-run-*/
	bin/ux $(WALK)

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
RELEASE_COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null)
RELEASE_LDFLAGS := -s -w -X main.version=$(RELEASE_VERSION) -X main.channel=release -X main.commit=$(RELEASE_COMMIT)
RELEASE_SUMMARY ?=

desk: ## dun-acp's desk (desk/) → internal/acpgw/deskdist, which dun-acp's release build embeds (pnpm, node)
	cd desk && pnpm install --frozen-lockfile && pnpm run build
	rm -rf internal/acpgw/deskdist && cp -r desk/dist internal/acpgw/deskdist

# A local dun-acp has the desk built in but is not a release (no
# main.channel=release): it says "development build" in the desk and does not
# update itself. make dist builds the release ones (docs/relay.md "Updating").
dun-acp: desk ## ./dun-acp with the desk built in (docs/dun-acp.md); a development build
	go build -tags release -ldflags "-X main.version=$(VERSION)" -o dun-acp ./cmd/dun-acp

# make notices: the license check over every dependency a release ships (Go
# modules linked into cmd/dun and cmd/dun-acp, desk/'s production npm
# packages) and THIRD_PARTY_NOTICES.md. It fails on an unknown or
# non-allowed license (tools/notices). Needs desk/node_modules (make desk
# installs it). make release runs it and puts the file in dist/<version>/
# and every tarball.
notices: ## check dependency licenses; write THIRD_PARTY_NOTICES.md (needs pnpm install in desk/)
	GOWORK=off go run ./tools/notices -o THIRD_PARTY_NOTICES.md

# $(call archives,DIR,TARGETS,LDFLAGS): dun_<os>_<arch>.tar.gz and
# dun-acp_<os>_<arch>.tar.gz in DIR for each os/arch of TARGETS, built with
# -tags release and LDFLAGS, with LICENSE and DIR/THIRD_PARTY_NOTICES.md.
# dun-acp's carries agentkit's trust (cmd/trust, at go.mod's agentkit): a
# separate-user install's `trust exec` (docs/dun-acp.md "Trust: the one
# elevation"), covered by the same signed manifest's sha256.
define archives
	@for t in $(2); do \
		os=$${t%/*}; arch=$${t#*/}; d=$(1)/dun_$${os}_$${arch}; \
		echo "build $$os/$$arch"; mkdir -p $$d || exit 1; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -tags release -ldflags "$(3)" -o $$d/dun ./cmd/dun || exit 1; \
		cp LICENSE $$d/LICENSE && cp $(1)/THIRD_PARTY_NOTICES.md $$d/ || exit 1; \
		tar -C $$d -czf $(1)/dun_$${os}_$${arch}.tar.gz dun LICENSE THIRD_PARTY_NOTICES.md || exit 1; rm -rf $$d; \
		d=$(1)/dun-acp_$${os}_$${arch}; mkdir -p $$d || exit 1; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -tags release -ldflags "$(3)" -o $$d/dun-acp ./cmd/dun-acp || exit 1; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "-s -w" -o $$d/trust github.com/iodesystems/agentkit/cmd/trust || exit 1; \
		cp LICENSE $$d/LICENSE && cp $(1)/THIRD_PARTY_NOTICES.md $$d/ || exit 1; \
		tar -C $$d -czf $(1)/dun-acp_$${os}_$${arch}.tar.gz dun-acp trust LICENSE THIRD_PARTY_NOTICES.md || exit 1; rm -rf $$d; \
	done
endef

dist: desk ## release builds (dun, dun-acp) + unsigned dun-manifest.json → dist/<version>/ (RELEASE_VERSION=vX.Y.Z or vX.Y.Z-rc.N)
	@case "$(RELEASE_VERSION)" in *-dirty|*-g*|*-rc.*[!0-9]*) echo "make dist: $(RELEASE_VERSION) is not vX.Y.Z or vX.Y.Z-rc.N (tag a clean commit, or RELEASE_VERSION=…)"; exit 1;; v[0-9]*.[0-9]*.[0-9]*-rc.[1-9]*) ;; v[0-9]*.[0-9]*.[0-9]*-*) echo "make dist: $(RELEASE_VERSION) is not vX.Y.Z or vX.Y.Z-rc.N (tag a clean commit, or RELEASE_VERSION=…)"; exit 1;; v[0-9]*.[0-9]*.[0-9]*) ;; *) echo "make dist: $(RELEASE_VERSION) is not vX.Y.Z or vX.Y.Z-rc.N (tag a clean commit, or RELEASE_VERSION=…)"; exit 1;; esac
	@if grep -q PLACEHOLDER release/minisign.pub; then echo; echo "WARNING: release/minisign.pub is the PLACEHOLDER: these builds can never update (aw4 issue i_1m5r9bx5a53x000taq6xar)"; echo; fi
	rm -rf $(RELEASE_DIR) && mkdir -p $(RELEASE_DIR)
	GOWORK=off go run ./tools/notices -o $(RELEASE_DIR)/THIRD_PARTY_NOTICES.md
	$(call archives,$(RELEASE_DIR),$(RELEASE_TARGETS),$(RELEASE_LDFLAGS))
	go run ./tools/mkmanifest -version $(RELEASE_VERSION) -dist $(RELEASE_DIR) -url $(RELEASE_URL) \
		-summary "$(RELEASE_SUMMARY)" -o $(RELEASE_DIR)/dun-manifest.json
	@ls -l $(RELEASE_DIR)

# make dist-unstable: the unstable channel's builds (docs/relay.md
# "Channels"), what ci.yml's unstable job publishes for every dev that
# passes CI: the release builds' recipe for UNSTABLE_TARGETS (linux/amd64:
# the staging box; darwin/arm64: Carl's Mac, 2026-12-17), stamped
# main.version=$(UNSTABLE_VERSION) main.channel=unstable, and an UNSIGNED
# dun-unstable-manifest.json ("channel": "unstable", the commit) for the
# rolling prerelease tagged unstable. UNSTABLE_VERSION is the newest tag
# plus a dev suffix (tools/unstable-version.sh, Carl 2026-12-17):
# vX.Y.Z-rc.N.dev.<run>.g<sha> after an rc, vX.Y.(Z+1)-dev.<run>.g<sha>
# after a final (vX.Y.0-dev… on a just-cut vX.Y.x with no tag); ci.yml
# checks it sorts above every tag. Nothing here signs or uploads;
# tools/publish-unstable.sh does the upload, in CI. An unstable build is
# never a release: no release client reads it. (The beta channel is the
# signed rcs: make release, tools/sign-release.sh.)
UNSTABLE_VERSION ?=
UNSTABLE_COMMIT  ?= $(shell git -C $(SRCDIR) rev-parse HEAD 2>/dev/null)
UNSTABLE_TARGETS ?= linux/amd64 darwin/arm64
UNSTABLE_DIR     := dist/unstable
UNSTABLE_URL     := https://github.com/IodeSystems/dun/releases/download/unstable
UNSTABLE_LDFLAGS  = -s -w -X main.version=$(UNSTABLE_VERSION) -X main.channel=unstable

dist-unstable: desk ## the unstable channel's builds + unsigned dun-unstable-manifest.json → dist/unstable/ (UNSTABLE_VERSION=vX.Y.Z[-rc.N]-dev.N.g<sha>; ci.yml)
	@case "$(UNSTABLE_VERSION)" in v[0-9]*.[0-9]*.[0-9]*-dev.[0-9]*|v[0-9]*.[0-9]*.[0-9]*-rc.[0-9]*.dev.[0-9]*) ;; *) echo "make dist-unstable: UNSTABLE_VERSION=vX.Y.Z-dev.N.g<sha> or vX.Y.Z-rc.N.dev.M.g<sha> (tools/unstable-version.sh), not '$(UNSTABLE_VERSION)'"; exit 1;; esac
	rm -rf $(UNSTABLE_DIR) && mkdir -p $(UNSTABLE_DIR)
	GOWORK=off go run ./tools/notices -o $(UNSTABLE_DIR)/THIRD_PARTY_NOTICES.md
	$(call archives,$(UNSTABLE_DIR),$(UNSTABLE_TARGETS),$(UNSTABLE_LDFLAGS))
	go run ./tools/mkmanifest -channel unstable -commit "$(UNSTABLE_COMMIT)" -version $(UNSTABLE_VERSION) -dist $(UNSTABLE_DIR) -url $(UNSTABLE_URL) \
		-summary "dev at $(UNSTABLE_COMMIT)" -o $(UNSTABLE_DIR)/dun-unstable-manifest.json
	@ls -l $(UNSTABLE_DIR)

# The branch model (Carl 2026-12-17; docs/decisions.md "Branches: dev, vN.x
# release branches, RC tags"; .claude/skills/release): make rc-branch
# VERSION=vX.Y cuts vX.Y.x from origin/dev and pushes it; make tag, on vX.Y.x,
# tags vX.Y.Z-rc.N (a prerelease) or vX.Y.Z (on an rc's commit; main is
# fast-forwarded to it) once ci.yml passed there. DRY_RUN=1: check, push nothing.
rc-branch: ## cut the release branch vX.Y.x from origin/dev and push it (VERSION=vX.Y)
	tools/rc-branch.sh "$(VERSION)"

tag: ## on vX.Y.x, tag HEAD vX.Y.Z-rc.N or vX.Y.Z (an rc's commit; main fast-forwards) once ci.yml passed, push, start release.yml (VERSION=…)
	tools/tag-release.sh "$(VERSION)"

# make stage VERSION=vX.Y.Z[-rc.N]: the release builds, uploaded as a DRAFT
# release (clients never see a draft; an rc's is a prerelease). VERSION must
# be a pushed tag on HEAD, with a clean tree. Again for the same version
# replaces the draft's files.

stage: ## build vX.Y.Z[-rc.N] and upload it as a draft release (VERSION=vX.Y.Z[-rc.N], a pushed tag at HEAD; gh)
	tools/stage-release.sh "$(VERSION)"

# make release VERSION=vX.Y.Z: check the staged draft, have its manifest
# signed (tools/opsign.sh: websign, so Carl approves on his phone or laptop),
# and publish it (tools/sign-release.sh). YES=1 publishes without asking.
release: ## sign (Carl approves, websign) and publish the staged draft (VERSION=vX.Y.Z; gh, websign; YES=1: publish without asking)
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
