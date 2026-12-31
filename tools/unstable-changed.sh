#!/usr/bin/env bash
# Does this dev commit need an unstable build? ci.yml's unstable-changed
# job asks before the unstable job builds (about 5 min on the one
# self-hosted runner) and publishes:
#
#   tools/unstable-changed.sh SHA      prints publish=true or publish=false
#                                      (for $GITHUB_OUTPUT), the reason on stderr
#   tools/unstable-changed.sh --ships  reads file names on stdin; exit 0 and
#                                      print the first that ships, exit 1 if none
#
# publish=false only when every file changed between the published build's
# commit and SHA is one no archive carries:
#   - docs/**, ux/walks/**, *.md, *_test.go, desk/**/*.test.ts(x);
#   - and no //go:embed in a .go file of the file's directory or one above
#     it names the file (clients/js embeds its README.md,
#     internal/acpgw review_harness.md): such a file ships.
#
# The published build's commit is the "commit" of the
# dun-unstable-manifest.json on the unstable release: tools/publish-unstable.sh
# uploads it last, so it names the last build whose upload finished (the
# tag moves first, and can name a run that failed halfway). Not the push
# event's before sha: runs batch (ci.yml's concurrency waits, never
# cancels), so one run can cover several pushes.
#
# Fail open: publish=true when the manifest cannot be read, its commit
# cannot be fetched, is SHA itself (a rerun), or the diff fails, and when
# the published version no longer sorts above every release tag
# (tools/unstable-version-check.sh: a tag since the last build).
#
# For tests: PUBLISHED_COMMIT and PUBLISHED_VERSION stand in for the
# manifest, TAG_LINES for origin's tags.
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)

# skippable F: F is a kind of file no archive carries (by its name).
skippable() {
	case "$1" in
	docs/* | ux/walks/* | *.md | *_test.go) return 0 ;;
	desk/*.test.ts | desk/*.test.tsx) return 0 ;;
	esac
	return 1
}

# embedded F: a //go:embed in F's directory or one above it names F.
# Patterns are relative to their package's directory; "all:" and quotes
# are dropped; a pattern naming a directory takes every file under it.
embedded() {
	local f=$1 d=${1%/*} p rel
	[ "$d" = "$f" ] && d=.
	while :; do
		if [ "$d" = . ]; then rel=$f; else rel=${f#"$d"/}; fi
		while read -r p; do
			[ -n "$p" ] || continue
			p=${p#all:} p=${p//\"/}
			# shellcheck disable=SC2053 # p is a glob
			[[ $rel == $p || $rel == "$p"/* ]] && return 0
		done < <(grep -hs --exclude='*_test.go' '^//go:embed ' "$d"/*.go | sed 's|^//go:embed ||' | tr ' ' '\n')
		[ "$d" = . ] && return 1
		case "$d" in */*) d=${d%/*} ;; *) d=. ;; esac
	done
}

# ships: the first file on stdin an archive can carry.
ships() {
	local f
	while IFS= read -r f; do
		[ -n "$f" ] || continue
		if ! skippable "$f" || embedded "$f"; then
			printf '%s\n' "$f"
			return 0
		fi
	done
	return 1
}

if [ "${1:-}" = --ships ]; then
	ships
	exit
fi

sha=${1:?usage: unstable-changed.sh SHA | --ships}
repo=${GITHUB_REPOSITORY:-IodeSystems/dun}
publish() { echo "unstable-changed: publish: $*" >&2; echo publish=true; exit 0; }

if [ -z "${PUBLISHED_COMMIT:-}" ]; then
	m=$(gh release download unstable -R "$repo" -p dun-unstable-manifest.json -O - 2>/dev/null) || publish "no published manifest"
	PUBLISHED_COMMIT=$(jq -r '.commit // empty' <<<"$m" 2>/dev/null)
	PUBLISHED_VERSION=$(jq -r '.version // empty' <<<"$m" 2>/dev/null)
fi
prev=${PUBLISHED_COMMIT:-}
[[ $prev =~ ^[0-9a-f]{40}$ ]] || publish "the manifest names no commit ('$prev')"
[ "$prev" != "$sha" ] || publish "$sha is the published build's commit (a rerun)"
if [ -n "${TAG_LINES+x}" ]; then
	"$here/unstable-version-check.sh" "${PUBLISHED_VERSION:-}" "$TAG_LINES" >/dev/null 2>&1 ||
		publish "the published ${PUBLISHED_VERSION:-version} does not sort above every tag"
else
	"$here/unstable-version-check.sh" "${PUBLISHED_VERSION:-}" >/dev/null 2>&1 ||
		publish "the published ${PUBLISHED_VERSION:-version} does not sort above every tag"
fi
git cat-file -e "$prev^{commit}" 2>/dev/null || git fetch -q --depth=1 origin "$prev" 2>/dev/null ||
	publish "cannot fetch the published commit $prev"
files=$(git diff --name-only "$prev" "$sha" 2>/dev/null) || publish "no diff $prev..$sha"
if f=$(ships <<<"$files"); then
	publish "$f changed since $prev"
fi
echo "unstable-changed: skip: $(wc -l <<<"$files") files changed since $prev, none ships" >&2
echo publish=false
