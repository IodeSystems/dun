#!/usr/bin/env bash
# Build a dun release and upload it as a DRAFT GitHub release (make stage).
# Clients never see a draft: releases/latest skips them. make release then
# signs and publishes it (tools/sign-release.sh).
#
#   make stage VERSION=vX.Y.Z | vX.Y.Z-rc.N
#
# An rc is drafted as a prerelease: never "latest", so no release client
# (releases/latest) reads it; installable from its own tag's URL.
# VERSION must be a tag on HEAD, pushed, with a clean tree: what is built is
# what the tag names. Staging the same version again replaces the draft's
# files (a published release is never touched).
set -euo pipefail

version=${1:-}
echo "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[1-9][0-9]*)?$' || { echo "usage: make stage VERSION=vX.Y.Z|vX.Y.Z-rc.N" >&2; exit 2; }
pre=()
case "$version" in *-rc.*) pre=(--prerelease) ;; esac
repo=IodeSystems/dun
for c in gh go git pnpm; do command -v "$c" >/dev/null || { echo "stage: $c is not installed" >&2; exit 1; }; done
cd "$(git rev-parse --show-toplevel)"

[ -z "$(git status --porcelain --untracked-files=no)" ] || { echo "stage: the tree has changes: commit them, tag, push" >&2; exit 1; }
[ "$(git rev-parse "$version^{commit}" 2>/dev/null)" = "$(git rev-parse HEAD)" ] || { echo "stage: $version is not a tag on HEAD (git tag $version && git push origin $version)" >&2; exit 1; }
git ls-remote --exit-code --tags origin "refs/tags/$version" >/dev/null || { echo "stage: tag $version is not pushed (git push origin $version)" >&2; exit 1; }

state=$(gh release view "$version" -R "$repo" --json isDraft -q .isDraft 2>/dev/null || echo none)
[ "$state" != false ] || { echo "stage: $version is published already" >&2; exit 1; }

make dist RELEASE_VERSION="$version"
files=(dist/"$version"/*)
if [ "$state" = none ]; then
	gh release create "$version" -R "$repo" --draft "${pre[@]}" --verify-tag --title "dun $version" "${files[@]}"
else
	# A new build: the old manifest's signature, if any, no longer applies.
	gh release delete-asset "$version" dun-manifest.json.minisig -R "$repo" -y 2>/dev/null || true
	gh release upload "$version" -R "$repo" --clobber "${files[@]}"
fi
echo "staged: the draft $version (unsigned). Next: make release VERSION=$version"
