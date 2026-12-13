#!/usr/bin/env bash
# Publish make dist-beta's dist/beta to the rolling prerelease tagged beta
# (ci.yml's beta job; docs/relay.md "The beta channel"):
#
#   tools/publish-beta.sh DIR SHA          (DRY_RUN=1: print the gh calls)
#
# The tag beta is moved to SHA (made, with the release, the first time). The
# release stays a prerelease and never "latest": releases/latest, which every
# release client reads, never names it, and its manifest has its own name
# (dun-beta-manifest.json), so no release client can read a beta. The
# archives go up first and the manifest last, so a client never reads a
# manifest whose archives are not there yet; a client that reads one while
# the next run replaces its archives meets a sha256 mismatch, refuses, and
# tries again at its next check. Assets the new run does not have are
# deleted after. Nothing is signed: no key is in CI.
set -euo pipefail
dir=${1:?usage: publish-beta.sh DIR SHA} sha=${2:?usage: publish-beta.sh DIR SHA}
repo=${GITHUB_REPOSITORY:-IodeSystems/dun}
tag=beta
manifest=$dir/dun-beta-manifest.json
[[ $sha =~ ^[0-9a-f]{40}$ ]] || { echo "publish-beta: SHA is a full commit id, not '$sha'" >&2; exit 2; }
[ -f "$manifest" ] || { echo "publish-beta: no $manifest (make dist-beta)" >&2; exit 1; }
version=$(jq -r .version "$manifest")
[ "$(jq -r .channel "$manifest")" = beta ] || { echo "publish-beta: $manifest is not a beta manifest" >&2; exit 1; }
[ "$(jq -r .commit "$manifest")" = "$sha" ] || { echo "publish-beta: $manifest is of $(jq -r .commit "$manifest"), not $sha" >&2; exit 1; }

gh() {
	if [ -n "${DRY_RUN:-}" ]; then
		printf 'gh'; printf ' %q' "$@"; printf '\n'
		case "$1 ${2:-}" in "release view") return 1 ;; esac
		return 0
	fi
	command gh "$@"
}

title="dun beta (rolling: main)"
notes="The beta channel: CI's build of main at $sha, $version. UNSIGNED, for the staging box (beta.dun); not a release. A release client never reads it. docs/relay.md \"The beta channel\"."

if gh release view "$tag" -R "$repo" --json tagName >/dev/null 2>&1; then
	gh api -X PATCH "repos/$repo/git/refs/tags/$tag" -f sha="$sha" -F force=true >/dev/null
	gh release edit "$tag" -R "$repo" --prerelease --latest=false --title "$title" --notes "$notes"
else
	gh release create "$tag" -R "$repo" --prerelease --latest=false --target "$sha" --title "$title" --notes "$notes"
fi

files=()
for f in "$dir"/*; do
	[ "$f" = "$manifest" ] || files+=("$f")
done
gh release upload "$tag" -R "$repo" --clobber "${files[@]}"
gh release upload "$tag" -R "$repo" --clobber "$manifest"

keep=" $(for f in "$dir"/*; do printf '%s ' "$(basename "$f")"; done)"
if [ -z "${DRY_RUN:-}" ]; then
	for a in $(command gh release view "$tag" -R "$repo" --json assets --jq '.assets[].name'); do
		case "$keep" in *" $a "*) ;; *) gh release delete-asset "$tag" "$a" -R "$repo" -y ;; esac
	done
fi
echo "published $version ($sha) to the $tag prerelease: https://github.com/$repo/releases/download/$tag/dun-beta-manifest.json"
