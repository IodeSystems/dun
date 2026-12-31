#!/usr/bin/env bash
# tools/unstable-changed.sh: which changes skip the unstable build, on
# fixture file lists, and that it fails open. Runs from the repo root (the
# go:embed check reads this tree).
set -uo pipefail
cd "$(dirname "$0")/.."
s=tools/unstable-changed.sh fail=0

# ships WANT LIST: --ships on LIST exits 0 (yes) or 1 (no).
ships() {
	local want=$1 got=no
	printf '%s\n' "${@:2}" | "$s" --ships >/dev/null && got=yes
	[ "$got" = "$want" ] || { echo "FAIL: [${*:2}] ships=$got, want $want"; fail=1; }
}
ships no docs/product.md
ships no docs/graphs/desk.json docs/notes/test-times.md
ships no internal/dund/rag_test.go README.md ux/walks/f1.yaml
ships no desk/src/keys.test.ts desk/src/sandbox.test.tsx
ships no AGENTS.md internal/acpgw/NOTES.md
ships no
ships yes internal/dund/rag.go
ships yes docs/product.md internal/dund/rag.go
ships yes desk/src/App.tsx
ships yes desk/src/keys.ts
ships yes Makefile
ships yes go.sum
ships yes .github/workflows/ci.yml
ships yes ux/run.go
# Embedded by a //go:embed: these ship.
ships yes clients/js/README.md
ships yes internal/acpgw/review_harness.md
ships yes internal/webterm/static/x.md
ships yes clients/python/dun_mcp/x.py

# run PREV WANT [TAGS]: the full run against this repo's commits.
head=$(git rev-parse HEAD)
run() {
	local got
	got=$(PUBLISHED_COMMIT=$1 PUBLISHED_VERSION=${PV:-v9.9.9-dev.1.g0000000} TAG_LINES=${3-v0.1.0} "$s" "$head" 2>/dev/null)
	[ "$got" = "publish=$2" ] || { echo "FAIL: published $1 → $got, want publish=$2"; fail=1; }
}
# A repo of its own: a docs-only commit, then a code commit.
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
git init -q "$t/r" && cd "$t/r" || exit 1
git -c user.name=t -c user.email=t@t commit -q --allow-empty -m base
base=$(git rev-parse HEAD)
mkdir docs && echo a >docs/a.md && git add . && git -c user.name=t -c user.email=t@t commit -q -m docs
docs=$(git rev-parse HEAD)
echo 'package x' >x.go && git add . && git -c user.name=t -c user.email=t@t commit -q -m code
code=$(git rev-parse HEAD)
s=$OLDPWD/$s
head=$docs run "$base" false
head=$code run "$base" true
head=$code run "$docs" true
# Fail open.
head=$docs run "$docs" true                                   # a rerun of the published commit
head=$docs run "" true                                        # no commit in the manifest
head=$docs run 0123456789abcdef0123456789abcdef01234567 true  # not fetchable
PV=v0.1.0-dev.1.g0000000 head=$docs run "$base" true v0.2.0   # a tag since the build
PV=garbage head=$docs run "$base" true                        # a version not an unstable build's
[ "$fail" = 0 ] && echo "unstable-changed-test: ok"
exit "$fail"
