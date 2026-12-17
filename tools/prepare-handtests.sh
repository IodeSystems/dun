#!/usr/bin/env bash
# Make this machine able to RUN the hand-test checklists in internal/handtest:
# the tools each driver needs, fetched where release/deps.json pins them,
# reported by name where it does not. The checklists are the other half — a
# check whose tool is absent skips naming that tool and stays green; this is
# the command that puts the tools here instead.
#
#   tools/prepare-handtests.sh [--check] [CACHE_DIR]
#
# CACHE_DIR defaults to ${XDG_CACHE_HOME:-~/.cache}/dun/handtests. A tool
# already on PATH or in CACHE_DIR/bin is not fetched again; anything fetched
# is sha256-checked against its pin and a mismatch fails loudly. CACHE_DIR/bin
# holds a symlink per fetched tool.
#
# Pins are read from release/deps.json — the file tools/pinned-tools.sh reads —
# so a tool deps.json pins is fetched for THIS os/arch exactly as the release
# ships it. A tool deps.json does not pin is reported, never fetched: every
# byte this script downloads is checked against a pin, and a checksum written
# here by hand would check nothing. vhs and asciinema are the recording tools
# (the capture is the evidence when the run, not the code, is the deliverable);
# deps.json pins neither today, so they are noted and the run goes on without
# them. adb and the emulator belong to the device checklist's own node.
#
# Output (stdout): shell lines to eval, which export DUN_HANDTEST_CACHE and
# PATH (so a fetched tool is found). With --check nothing is downloaded and the
# exit code is 0 even when a required tool is missing: it reports.
# Needs jq only when a pinned tool has to be fetched: with it, curl, tar and
# sha256sum (or shasum -a 256). Without jq nothing is downloaded and every tool
# is reported by name — which is the whole job where deps.json pins nothing the
# checklists need, so the report does not fail on a host that lacks jq.
set -euo pipefail

check_only=0
if [ "${1:-}" = "--check" ]; then check_only=1; shift; fi
cache=${1:-${XDG_CACHE_HOME:-$HOME/.cache}/dun/handtests}
root=$(cd "$(dirname "$0")/.." && pwd)
deps=$root/release/deps.json

# required: a checklist that needs it skips, and this script says so loudly.
# optional: noted, and the run goes on without it.
required="tmux"
optional="vhs asciinema"

have_jq=0
if command -v jq >/dev/null 2>&1; then have_jq=1; fi
if [ ! -f "$deps" ]; then
	echo "prepare-handtests: $deps is missing; no pins to read, so nothing is fetched" >&2
	have_jq=0
fi

# deps.json names the platforms GOOS_GOARCH; uname is the fallback without go.
if command -v go >/dev/null; then plat=$(go env GOOS)_$(go env GOARCH)
else
	os=$(uname -s | tr A-Z a-z); arch=$(uname -m)
	case $arch in x86_64) arch=amd64 ;; aarch64) arch=arm64 ;; esac
	plat=${os}_$arch
fi

mkdir -p "$cache/bin"
missing=()

# pin <tool>: the deps.json url/sha256 for this platform, or nothing.
pin() { [ "$have_jq" = 1 ] || return 0; jq -r --arg t "$1" --arg p "$plat" '.artifacts[$t].files[$p].url // empty' "$deps" 2>/dev/null || true; }
sha_of() { [ "$have_jq" = 1 ] || return 0; jq -r --arg t "$1" --arg p "$plat" '.artifacts[$t].files[$p].sha256 // empty' "$deps" 2>/dev/null || true; }
ver_of() { [ "$have_jq" = 1 ] || return 0; jq -r --arg t "$1" '.artifacts[$t].version // empty' "$deps" 2>/dev/null || true; }

fetch() { # fetch <tool>: download and check the pinned tarball; echoes the binary's path in it
	local t=$1 ver url want dir tgz
	if [ "$have_jq" != 1 ]; then
		echo "prepare-handtests: fetching $t reads its pin from $deps and needs jq, which is not on PATH" >&2
		exit 1
	fi
	ver=$(ver_of "$t"); url=$(pin "$t"); want=$(sha_of "$t")
	if [ -z "$ver" ] || [ -z "$url" ] || [ -z "$want" ]; then
		echo "prepare-handtests: $deps has no $t for $plat" >&2; exit 1
	fi
	for c in curl tar; do
		command -v "$c" >/dev/null || { echo "prepare-handtests: $c is required to fetch $t and is not on PATH" >&2; exit 1; }
	done
	if command -v sha256sum >/dev/null; then sha() { sha256sum "$1" | cut -d' ' -f1; }
	elif command -v shasum >/dev/null; then sha() { shasum -a 256 "$1" | cut -d' ' -f1; }
	else echo "prepare-handtests: sha256sum (or shasum) is required to fetch $t and is not on PATH" >&2; exit 1; fi
	dir=$cache/$t-$ver
	tgz=$dir/$t.tar.gz
	mkdir -p "$dir"
	if [ -f "$tgz" ] && [ "$(sha "$tgz")" = "$want" ]; then
		echo "prepare-handtests: $t $ver cached" >&2
	else
		echo "prepare-handtests: $t $ver downloading $url" >&2
		rm -f "$dir/$t" # a binary from a tarball that is not this one
		curl -fsSL -o "$tgz.part" "$url"
		got=$(sha "$tgz.part")
		if [ "$got" != "$want" ]; then
			rm -f "$tgz.part"
			echo "prepare-handtests: $t sha256 mismatch: deps.json $want, download $got" >&2; exit 1
		fi
		mv "$tgz.part" "$tgz"
	fi
	if [ ! -x "$dir/$t" ]; then
		tar -xzf "$tgz" -C "$dir" "$t" 2>/dev/null || tar -xzf "$tgz" -C "$dir"
		chmod 0755 "$dir/$t"
	fi
	echo "$dir/$t"
}

report() { # report <tool> <required|optional>: one line on stderr (stdout is for eval), and the link when fetched
	local t=$1 kind=$2 ver
	if command -v "$t" >/dev/null 2>&1; then
		ver=$("$t" -V 2>/dev/null || "$t" --version 2>/dev/null || true)
		printf '  %s %-10s on PATH (%s)\n' '✓' "$t" "${ver:-unknown version}" >&2
		return
	fi
	if [ -x "$cache/bin/$t" ]; then
		printf '  ✓ %-10s %s\n' "$t" "$cache/bin/$t" >&2
		return
	fi
	if url=$(pin "$t") && [ -n "$url" ]; then
		if [ "$check_only" = 1 ]; then
			printf '  ✗ %-10s not on PATH; pinned in deps.json (--check downloads nothing)\n' "$t" >&2
		else
			# fetch exits only its own subshell on a failure: stop here, not
			# on an ln with an empty target.
			local target
			target=$(fetch "$t") || exit 1
			ln -sf "$target" "$cache/bin/$t"
			printf '  ✓ %-10s %s (fetched, sha256 checked)\n' "$t" "$cache/bin/$t" >&2
		fi
		return
	fi
	# Without jq the pins were never read, so say that rather than claim
	# deps.json does not name it.
	local why="not pinned in release/deps.json"
	[ "$have_jq" = 1 ] || why="not on PATH; pins not read (no jq)"
	if [ "$check_only" = 1 ]; then
		printf '  ✗ %-10s %s (--check reports)\n' "$t" "$why" >&2
	else
		printf '  ✗ %-10s %s (install it yourself; the checklists skip naming it)\n' \
			"$t" "$why" >&2
		[ "$kind" = required ] && missing+=("$t")
	fi
	return 0
}

for t in $required; do report "$t" required; done
for t in $optional; do report "$t" optional; done

printf 'export DUN_HANDTEST_CACHE=%q\n' "$cache"
printf 'export PATH=%q:$PATH\n' "$cache/bin"

if [ "$check_only" = 0 ] && [ ${#missing[@]} -gt 0 ]; then
	echo "prepare-handtests: missing (required by the TUI checklists): ${missing[*]}" >&2
	exit 1
fi
exit 0