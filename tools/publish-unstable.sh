#!/usr/bin/env bash
# Publish make dist-unstable's dist/unstable to the rolling prerelease
# tagged unstable (ci.yml's unstable job; docs/relay.md "Channels"):
#
#   tools/publish-unstable.sh DIR SHA      (DRY_RUN=1: print the gh calls)
#
# The tag unstable is moved to SHA (made, with the release, the first time). The
# release stays a prerelease and never "latest": releases/latest, which every
# release client reads, never names it, and its manifest has its own name
# (dun-unstable-manifest.json), so no release client can read one. The
# archives go up first and the manifest last, so a client never reads a
# manifest whose archives are not there yet; a client that reads one while
# the next run replaces its archives meets a sha256 mismatch, refuses, and
# tries again at its next check. Assets the new run does not have are
# deleted after. Nothing is signed: no key is in CI.
set -euo pipefail
dir=${1:?usage: publish-unstable.sh DIR SHA} sha=${2:?usage: publish-unstable.sh DIR SHA}
repo=${GITHUB_REPOSITORY:-IodeSystems/dun}
tag=unstable
manifest=$dir/dun-unstable-manifest.json
[[ $sha =~ ^[0-9a-f]{40}$ ]] || { echo "publish-unstable: SHA is a full commit id, not '$sha'" >&2; exit 2; }
[ -f "$manifest" ] || { echo "publish-unstable: no $manifest (make dist-unstable)" >&2; exit 1; }
version=$(jq -r .version "$manifest")
[ "$(jq -r .channel "$manifest")" = unstable ] || { echo "publish-unstable: $manifest is not an unstable manifest" >&2; exit 1; }
[ "$(jq -r .commit "$manifest")" = "$sha" ] || { echo "publish-unstable: $manifest is of $(jq -r .commit "$manifest"), not $sha" >&2; exit 1; }

gh() {
	if [ -n "${DRY_RUN:-}" ]; then
		printf 'gh'; printf ' %q' "$@"; printf '\n'
		case "$1 ${2:-}" in "release view") return 1 ;; esac
		return 0
	fi
	command gh "$@"
}

title="dun unstable (rolling: dev)"
notes="The unstable channel: CI's build of dev at $sha, $version. UNSIGNED; not a release. A release client never reads it. docs/relay.md \"Channels\"."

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
echo "published $version ($sha) to the $tag prerelease: https://github.com/$repo/releases/download/$tag/dun-unstable-manifest.json"
