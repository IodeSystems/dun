#!/usr/bin/env bash
# make doctor: is this machine's toolchain able to run each make target?
# Each tool is RUN, not only found on PATH: a Homebrew node whose dylib was
# upgraded away (dyld: Library not loaded) is on PATH and still dead.
# Usage: tools/doctor.sh [target...] — no targets checks everything; with
# targets, only the tools they need, and the exit code says whether they can
# run (make web/webapp call it that way before they start).
set -u
cd "$(dirname "$0")/.."

want=" $* "
all=$([ $# -eq 0 ] && echo 1 || echo 0)
fail=0
os=$(uname -s)

needed() { # needed <targets...>: does any requested target use this tool?
	[ "$all" = 1 ] && return 0
	for t in "$@"; do case "$want" in *" $t "*) return 0 ;; esac; done
	return 1
}

if [ -t 1 ]; then G=$'\033[32m✓\033[0m' R=$'\033[31m✗\033[0m'; else G='✓' R='✗'; fi
ok() { printf '  %s %-10s %s\n' "$G" "$1" "$2"; }
bad() {
	printf '  %s %-10s %s\n' "$R" "$1" "$2"
	[ -n "${3:-}" ] && printf '               fix: %s\n' "$3"
	fail=1
}

# check <name> <used by> <fix> <cmd...>: run cmd; its first output line is the version.
check() {
	local name=$1 used=$2 fix=$3
	shift 3
	if ! command -v "$name" >/dev/null 2>&1; then
		bad "$name" "not on PATH (for: $used)" "$fix"
		return
	fi
	local out
	if out=$("$@" 2>&1); then
		ok "$name" "$(printf '%s' "$out" | head -n1) (for: $used)"
	else
		bad "$name" "on PATH but fails to run (for: $used): $(printf '%s' "$out" | grep -m1 -E 'Library not loaded|error|Error|not found' || printf '%s' "$out" | head -n1)" "$fix"
	fi
}

brewfix() { [ "$os" = Darwin ] && echo "brew update && brew upgrade $1 (or brew reinstall $1)" || echo "$2"; }

echo "make doctor ($os $(uname -m))"

if needed build install test test-pinned test-changed test-pkg dist stage; then
	gover=$(awk '/^go /{print $2; exit}' go.mod)
	check go "build, test (go.mod wants $gover)" "install Go $gover+ (https://go.dev/dl); on Linux it is often /usr/local/go/bin, add it to PATH" go version
	if command -v go >/dev/null 2>&1; then
		have=$(go env GOVERSION 2>/dev/null | sed 's/^go//')
		if [ -n "$have" ] && [ "$(printf '%s\n%s\n' "$gover" "$have" | sort -V | head -n1)" != "$gover" ]; then
			bad go "go $have is older than go.mod's $gover" "install Go $gover+"
		fi
	fi
fi

if needed web webapp dist install notices; then
	# node -e runs the binary: a broken dylib fails here, as it would under expo.
	check node "web, webapp, dist (expo export)" "$(brewfix node 'reinstall node 22+')" node -e 'process.stdout.write(process.version)'
	check pnpm "web, webapp, dist" "corepack enable && corepack prepare pnpm@latest --activate (or npm i -g pnpm)" pnpm --version
fi

if needed stage release; then
	check gh "stage, release" "$(brewfix gh 'https://cli.github.com')" gh --version
fi
if needed release; then
	# websign has no version flag; bare, it prints its usage and exits 2.
	check websign "release (Carl signs in his browser)" "install websign; dun's .env.local holds its proposer token (websign enroll)" \
		bash -c 'websign 2>&1 | grep -q "websign sign" && echo "runs"' 
fi
if needed site site-push; then
	check minisign "site (signed registry)" "$(brewfix minisign 'apt install minisign')" minisign -v
fi
if needed site-push; then
	check hz-client "site-push" "install hz-client; HZ_URL and HZ_TOKEN are the site service's" hz-client --version
fi
if needed test-clients; then
	check python3 "test-clients (Python runtime)" "$(brewfix python 'apt install python3')" python3 --version
fi

if [ "$fail" = 0 ]; then echo "all good"; else echo "make doctor: fix the ✗ lines above"; fi
exit $fail
