#!/usr/bin/env bash
# How a release tag is made (docs/notes/build-once-promote.md "Promotion"):
# built from source, or promoted from its rc's signed release. One answer
# for both askers: tools/tag-release.sh says it before it tags, and
# release.yml's route job follows it.
#
#   tools/release-route.sh VERSION [COMMIT [HOW]]
#
# COMMIT is the tag's commit (default VERSION's). HOW is auto (the default)
# or build: build is the way back, release.yml's input how=build (gh
# workflow run release.yml --ref vX.Y.x -f version=vX.Y.Z -f how=build):
# the final is built from source, nothing of the rc read. Prints, as
# GITHUB_OUTPUT lines:
#   how=build|promote
#   rc=<the rc>      a final only: the newest rc of VERSION on COMMIT
#   build=<tag>      the build tag the archives carry: VERSION, or the rc's
# An rc is built. A final is promoted when its rc's published manifest
# names a commit for dun and dun-acp (built since increment 1), and built
# when it names none (built before: a promotion has no commit to check).
# Refused (exit 1): a final on a commit with no rc of it; an rc release
# that is a draft or has no manifest or signature (sign and publish the
# rc first: make release VERSION=<rc>); a manifest naming a commit for one
# product only, or another commit. A route is a choice, not a check: the
# promote job checks the signature and every sha256 (mkmanifest -promote).
set -euo pipefail
v=${1:?usage: tools/release-route.sh VERSION [COMMIT [auto|build]]}
how=${3:-auto}
case $how in auto | build) ;; *) echo "release-route: how is auto or build, not $how" >&2; exit 1 ;; esac
if [ "$how" = build ] || echo "$v" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+-rc\.[1-9][0-9]*$'; then
	[ "$how" = auto ] || echo "release-route: how=build: $v is built from source" >&2
	printf 'how=build\nbuild=%s\n' "$v"
	exit 0
fi
echo "$v" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || { echo "release-route: not vX.Y.Z-rc.N or vX.Y.Z: $v" >&2; exit 1; }
sha=${2:-$(git rev-parse "$v^{commit}")}
repo=${GH_REPO:-IodeSystems/dun}
rc=$(git tag --points-at "$sha" | grep -E "^$(echo "$v" | sed 's/\./\\./g')-rc\.[0-9]+\$" | sort -V | tail -n1 || true)
[ -n "$rc" ] || { echo "release-route: $sha carries no rc of $v: tag $v-rc.N here first, and tag $v only on the rc that held up" >&2; exit 1; }
draft=$(gh release view "$rc" -R "$repo" --json isDraft -q .isDraft) || { echo "release-route: no published release $rc (a draft, or missing): sign and publish it first (make release VERSION=$rc)" >&2; exit 1; }
[ "$draft" = false ] || { echo "release-route: $rc is a draft: sign and publish it first (make release VERSION=$rc)" >&2; exit 1; }
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
gh release download "$rc" -R "$repo" -D "$t" --pattern dun-manifest.json --pattern dun-manifest.json.minisig >/dev/null \
	&& [ -s "$t/dun-manifest.json" ] && [ -s "$t/dun-manifest.json.minisig" ] \
	|| { echo "release-route: $rc's release has no dun-manifest.json and .minisig" >&2; exit 1; }
commits=$(jq -r '[.artifacts.dun.commit, .artifacts["dun-acp"].commit] | map(. // "") | join(" ")' "$t/dun-manifest.json")
case "$commits" in
" ")
	echo "release-route: $rc was built before increment 1 (its manifest names no commit): $v is built from source" >&2
	printf 'how=build\nrc=%s\nbuild=%s\n' "$rc" "$v"
	;;
"$sha $sha")
	echo "release-route: $v promotes $rc's bytes (commit $sha)" >&2
	printf 'how=promote\nrc=%s\nbuild=%s\n' "$rc" "$rc"
	;;
*)
	echo "release-route: $rc's manifest names dun and dun-acp at commits \"$commits\", not $sha" >&2
	exit 1
	;;
esac
