#!/usr/bin/env bash
# dun's pre-commit check: what a change must pass before it goes to review
# (aw4 runs it in the dev's worktree; a person can too). Non-zero sends the
# work back with this output. Files it rewrites (gofmt) are committed with
# the change. Base: origin/dev (docs/decisions.md, "Branches").
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
base=${BASE:-origin/dev}
git fetch -q origin dev 2>/dev/null || true
mb=$(git merge-base HEAD "$base")

# Changed files: committed since the base, plus the working tree's.
changed=$( { git diff --name-only "$mb" HEAD; git diff --name-only HEAD; git ls-files --others --exclude-standard; } | sort -u)
gofiles=$(grep -E '\.go$' <<<"$changed" | while read -r f; do [ -f "$f" ] && echo "$f"; done || true)
deskfiles=$(grep -E '^desk/' <<<"$changed" || true)

if [ -n "$gofiles" ]; then
	echo "== gofmt"
	gofmt -w $gofiles
fi

echo "== build and vet"
GOWORK=off go build ./...
GOWORK=off go vet ./...

echo "== make test-changed BASE=$base"
make test-changed BASE="$base"

if [ -n "$deskfiles" ]; then
	echo "== desk"
	(cd desk && { [ -d node_modules ] || pnpm install --frozen-lockfile; } && npx tsc --noEmit -p . && TZ=UTC npx vitest run)
fi
echo "pre-commit: ok"
