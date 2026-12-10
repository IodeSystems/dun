#!/usr/bin/env bash
# make doctor: is this machine's toolchain able to run each make target?
# Each tool is RUN, not only found on PATH: a Homebrew node whose dylib was
# upgraded away (dyld: Library not loaded) is on PATH and still dead.
#
# Usage: tools/doctor.sh [--fix] [--release] [target...]
#   No targets checks everything; with targets, only the tools they need, and
#   the exit code says whether they can run (make web/webapp call it so).
#   --release (make doctor RELEASE=1) checks the release and site tools too
#   (gh, minisign, websign, hz-client): a full check without it notes them
#   and does not fail on them, since building and testing need none.
#   --fix (make doctor FIX=1) installs what is missing or broken, then checks
#   again: apt on Debian/Ubuntu (sudo when not root), brew on macOS. Go and
#   node come from go.dev and nodejs.org, sha256-checked, into /usr/local:
#   the distro's are too old. websign and hz-client (release and site-push,
#   the owner's tools) are never installed; they are only reported.
set -u
cd "$(dirname "$0")/.."

fix=0
release=0
targets=()
for a in "$@"; do
	case "$a" in
	--fix) fix=1 ;;
	--release) release=1 ;;
	*) targets+=("$a") ;;
	esac
done
want=" ${targets[*]:-} "
all=$([ ${#targets[@]} -eq 0 ] && echo 1 || echo 0)
os=$(uname -s)
# The toolchain line when there is one: go would download it anyway.
gover=$(awk '/^toolchain go/{sub("go","",$2); print $2; exit}' go.mod)
gomin=$(awk '/^go /{print $2; exit}' go.mod) # older than this go cannot build at all
[ -n "$gover" ] || gover=$gomin
NODE_MAJOR=22 # mobile/ (expo) builds on node 22 LTS
PNPM_MAJOR=10 # mobile/pnpm-lock.yaml is lockfileVersion 9.0

# Installed toolchains are found even before the shell's profile has them,
# and again after --fix installs them.
ORIG_PATH=$PATH
addpaths() {
	local d
	# What --fix installed goes FIRST: an apt node built without TypeScript
	# support in /usr/bin must not shadow the one installed to replace it.
	for d in /usr/local/go/bin /usr/local/node/bin; do
		[ -d "$d" ] && PATH="$d:$(printf %s ":$PATH:" | sed "s#:$d:#:#g; s#^:##; s#:\$##")"
	done
	case ":$PATH:" in *":$HOME/go/bin:"*) ;; *) [ -d "$HOME/go/bin" ] && PATH="$PATH:$HOME/go/bin" ;; esac
	export PATH
}
addpaths

if [ -t 1 ]; then G=$'\033[32m✓\033[0m' R=$'\033[31m✗\033[0m'; else G='✓' R='✗'; fi

needed() { # needed <targets...>: does any requested target use this tool?
	[ "$all" = 1 ] && return 0
	for t in "$@"; do case "$want" in *" $t "*) return 0 ;; esac; done
	return 1
}

# brewfix <formula> <linux hint>: the per-line fix, FIX=1 first on every OS.
brewfix() { [ "$os" = Darwin ] && echo "make doctor FIX=1 (brew reinstall $1)" || echo "$2"; }

fail=0
broken=() # the tools a --fix installs
ok() { printf '  %s %-10s %s\n' "$G" "$1" "$2"; }
bad() {
	printf '  %s %-10s %s\n' "$R" "$1" "$2"
	[ -n "${3:-}" ] && printf '               fix: %s\n' "$3"
	fail=1
	broken+=("$1")
}

info() { printf '  · %-10s %s\n' "$1" "$2"; }

# owner <name> <used by> <hint> <cmd...>: the owner's tools (release,
# site-push). Asked for by target, they are checked; in a full check one
# that is missing is noted, not a failure: a fresh machine cannot have them.
owner() {
	if [ "$all" = 1 ] && ! command -v "$1" >/dev/null 2>&1; then
		info "$1" "not installed (only for: $2)"
		return
	fi
	check "$@"
}

# reltool <name> <used by> <hint> <cmd...>: a release or site tool (gh,
# minisign). A full check without --release only notes it; --release, or a
# release target named, checks it, and --fix then installs it.
reltool() {
	if [ "$all" = 1 ] && [ "$release" = 0 ]; then
		if command -v "$1" >/dev/null 2>&1; then
			info "$1" "on PATH (only for: $2; make doctor RELEASE=1 checks it)"
		else
			info "$1" "not installed (only for: $2; make doctor RELEASE=1 FIX=1 installs it)"
		fi
		return
	fi
	check "$@"
}

# check <name> <used by> <fix> <cmd...>: run cmd; its first output line is the version.
check() {
	local name=$1 used=$2 hint=$3
	shift 3
	if ! command -v "$name" >/dev/null 2>&1; then
		bad "$name" "not on PATH (for: $used)" "$hint"
		return
	fi
	local out
	if out=$("$@" 2>&1); then
		ok "$name" "$(printf '%s' "$out" | head -n1) (for: $used)"
	else
		bad "$name" "on PATH but not usable (for: $used): $(printf '%s' "$out" | grep -m1 -E 'Library not loaded|error|Error|not found' || printf '%s' "$out" | head -n1)" "$hint"
	fi
}

run_checks() {
	fail=0
	broken=()
	echo "make doctor ($os $(uname -m))"
	if needed build install test test-pinned test-changed test-pkg dist stage; then
		check git "build (version stamp), test" "$(brewfix git 'make doctor FIX=1 (apt-get install git)')" git --version
		check go "build, test (go.mod: go $gomin, toolchain $gover)" "$(brewfix go "make doctor FIX=1 (go$gover from go.dev into /usr/local/go)")" env GOTOOLCHAIN=local go version
		if command -v go >/dev/null 2>&1; then
			local have
			have=$(GOTOOLCHAIN=local go env GOVERSION 2>/dev/null | sed 's/^go//')
			if [ -n "$have" ] && [ "$(printf '%s\n%s\n' "$gomin" "$have" | sort -V | head -n1)" != "$gomin" ]; then
				bad go "go $have is older than go.mod's go $gomin" "make doctor FIX=1"
			fi
		fi
	fi
	if needed web webapp dist install notices; then
		# node -e runs the binary: a broken dylib fails here, as it would under
		# expo. Expo reads app.config.ts with node's own type stripping, which
		# a distro node may be built without (Ubuntu's apt node is): no
		# process.features.typescript, and expo export fails at its config.
		check node "web, webapp, dist (expo export)" "$(brewfix node "make doctor FIX=1 (node $NODE_MAJOR from nodejs.org into /usr/local/node)")" \
			node -e 'if(!process.features.typescript){console.log(process.version+" is built without TypeScript support (expo reads app.config.ts with it)");process.exit(1)}process.stdout.write(process.version)'
		check pnpm "web, webapp, dist" "make doctor FIX=1 (npm i -g pnpm@$PNPM_MAJOR)" pnpm --version
	fi
	if needed stage release; then
		reltool gh "stage, release" "$(brewfix gh 'make doctor FIX=1 (apt-get install gh)')" gh --version
	fi
	if needed release; then
		# websign has no version flag; bare, it prints its usage and exits 2.
		owner websign "release (the owner signs in a browser)" "the owner's tool: not installed by --fix; dun's .env.local holds its proposer token (websign enroll)" \
			bash -c 'websign 2>&1 | grep -q "websign sign" && echo "runs"'
	fi
	if needed site site-push; then
		reltool minisign "site (signed registry)" "$(brewfix minisign 'make doctor FIX=1 (apt-get install minisign)')" minisign -v
	fi
	if needed site-push; then
		owner hz-client "site-push" "the owner's tool: not installed by --fix; HZ_URL and HZ_TOKEN are the site service's" hz-client --version
	fi
	if needed test-clients; then
		check python3 "test-clients (Python runtime)" "$(brewfix python 'make doctor FIX=1 (apt-get install python3)')" python3 --version
	fi
}

# --- --fix -------------------------------------------------------------------

SUDO=""
[ "$(id -u)" != 0 ] && SUDO="sudo"
say() { printf '  → %s\n' "$*"; }
arch() { case "$(uname -m)" in x86_64 | amd64) echo amd64 ;; aarch64 | arm64) echo arm64 ;; *) uname -m ;; esac; }

apt_install() {
	say "apt-get install $*"
	$SUDO env DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends "$@" >/dev/null
}

fix_go() { # go.mod's version, from go.dev, checked against its published sha256
	local f="go$gover.linux-$(arch).tar.gz" tmp sum
	tmp=$(mktemp -d)
	say "go $gover: https://go.dev/dl/$f → /usr/local/go"
	sum=$(curl -fsSL "https://go.dev/dl/?mode=json&include=all" | python3 -c '
import json,sys
f=sys.argv[1]
for r in json.load(sys.stdin):
    for x in r["files"]:
        if x["filename"]==f: print(x["sha256"]); sys.exit()
' "$f") || { echo "  go: could not read go.dev's checksums" >&2; return 1; }
	[ -n "$sum" ] || { echo "  go: $f is not published on go.dev" >&2; return 1; }
	curl -fsSL -o "$tmp/$f" "https://go.dev/dl/$f" || return 1
	echo "$sum  $tmp/$f" | sha256sum -c --quiet - || { echo "  go: sha256 mismatch" >&2; return 1; }
	$SUDO rm -rf /usr/local/go && $SUDO tar -C /usr/local -xzf "$tmp/$f"
	rm -rf "$tmp"
}

fix_node() { # node NODE_MAJOR's latest, from nodejs.org, checked against SHASUMS256.txt
	local base="https://nodejs.org/dist/latest-v$NODE_MAJOR.x" a f tmp
	a=$(arch)
	[ "$a" = amd64 ] && a=x64
	tmp=$(mktemp -d)
	curl -fsSL -o "$tmp/SHASUMS256.txt" "$base/SHASUMS256.txt" || return 1
	f=$(awk -v a="linux-$a.tar.xz" '$2 ~ a"$" {print $2; exit}' "$tmp/SHASUMS256.txt")
	[ -n "$f" ] || { echo "  node: no linux-$a tarball listed" >&2; return 1; }
	say "node: $base/$f → /usr/local/node"
	curl -fsSL -o "$tmp/$f" "$base/$f" || return 1
	(cd "$tmp" && grep " $f\$" SHASUMS256.txt | sha256sum -c --quiet -) || { echo "  node: sha256 mismatch" >&2; return 1; }
	$SUDO rm -rf /usr/local/node && $SUDO mkdir -p /usr/local/node &&
		$SUDO tar -C /usr/local/node --strip-components=1 -xJf "$tmp/$f"
	rm -rf "$tmp"
}

fix_pnpm() {
	say "npm install -g pnpm@$PNPM_MAJOR"
	$SUDO env PATH="$PATH" npm install -g --silent "pnpm@$PNPM_MAJOR" >/dev/null
}

fix_linux() {
	command -v apt-get >/dev/null 2>&1 || { echo "make doctor: --fix knows apt (Debian/Ubuntu) and brew (macOS); install the ✗ tools by hand" >&2; return 1; }
	[ -n "$SUDO" ] && echo "make doctor: --fix runs apt-get and writes /usr/local with sudo"
	say "apt-get update"
	$SUDO env DEBIAN_FRONTEND=noninteractive apt-get update -q >/dev/null || return 1
	# What the downloads below need, whatever is broken.
	apt_install ca-certificates curl xz-utils python3 || return 1
	local t pkgs=()
	for t in "${broken[@]}"; do
		case "$t" in
		git | gh | minisign | python3) pkgs+=("$t") ;;
		esac
	done
	[ ${#pkgs[@]} -gt 0 ] && { apt_install "${pkgs[@]}" || return 1; }
	for t in "${broken[@]}"; do
		case "$t" in
		go) fix_go || return 1 ;;
		node) fix_node || return 1 ;;
		esac
	done
	addpaths
	# pnpm last: it needs a node that runs.
	for t in "${broken[@]}"; do [ "$t" = pnpm ] && { fix_pnpm || return 1; }; done
	return 0
}

fix_mac() {
	command -v brew >/dev/null 2>&1 || { echo "make doctor: --fix on macOS needs Homebrew (https://brew.sh)" >&2; return 1; }
	say "brew update"
	brew update >/dev/null || return 1
	local t
	for t in "${broken[@]}"; do
		case "$t" in
		go | node | git | gh | minisign | python3)
			local f=$t
			[ "$t" = python3 ] && f=python
			# reinstall, not install: a formula on PATH but dead (a dylib
			# upgraded away) is "installed" to brew.
			if brew list --formula "$f" >/dev/null 2>&1; then say "brew upgrade $f; brew reinstall $f"; brew upgrade "$f" >/dev/null 2>&1; brew reinstall "$f" >/dev/null || return 1
			else say "brew install $f"; brew install "$f" >/dev/null || return 1; fi
			;;
		esac
	done
	for t in "${broken[@]}"; do [ "$t" = pnpm ] && { fix_pnpm || return 1; }; done
	return 0
}

run_checks
if [ "$fail" = 1 ] && [ "$fix" = 1 ]; then
	echo
	echo "make doctor: fixing: ${broken[*]}"
	if [ "$os" = Darwin ]; then fix_mac; else fix_linux; fi || { echo "make doctor: --fix stopped; see above" >&2; exit 1; }
	echo
	run_checks
	for d in /usr/local/go/bin /usr/local/node/bin; do
		[ -d "$d" ] && case ":$ORIG_PATH:" in ":$d:"*) ;; *) echo "note: put $d FIRST on PATH in your shell profile (make puts it first itself)" ;; esac
	done
fi

if [ "$fail" = 0 ]; then echo "all good"; else echo "make doctor: fix the ✗ lines above$([ "$fix" = 0 ] && echo ' (make doctor FIX=1 installs most)')"; fi
exit $fail
