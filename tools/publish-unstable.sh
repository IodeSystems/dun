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
# deleted after. Nothing is signed: no key is in CI. For the transition
# from two channels to three, the same build also goes to the old
# prerelease tagged beta (below; tools/publish-unstable-test.sh checks
# both).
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

# publish TAG TITLE NOTES MANIFEST: TAG moved to SHA (made the first time,
# a prerelease, never latest), the archives up first, MANIFEST last, and
# assets the run did not make deleted.
# upload TAG FILE...: gh release upload --clobber, tried up to 3 times.
# --clobber deletes the old asset before it uploads the new one, so a
# failed try (on 2027-01-01 a GitHub 500) leaves the tag without it until
# a later try lands; the manifest goes up only after every archive has.
upload() {
	local tag=$1 i
	shift
	for i in 1 2 3; do
		gh release upload "$tag" -R "$repo" --clobber "$@" && return 0
		echo "publish-unstable: upload to $tag failed (try $i of 3)" >&2
		[ "$i" = 3 ] || sleep $((i * ${PUBLISH_UNSTABLE_RETRY_WAIT:-10})) # GitHub's 5xx: a short back-off (tests: 0), then again
	done
	return 1
}
publish() {
	local tag=$1 title=$2 notes=$3 manifest=$4 files=() f a keep
	if gh release view "$tag" -R "$repo" --json tagName >/dev/null 2>&1; then
		gh api -X PATCH "repos/$repo/git/refs/tags/$tag" -f sha="$sha" -F force=true >/dev/null
		gh release edit "$tag" -R "$repo" --prerelease --latest=false --title "$title" --notes "$notes"
	else
		gh release create "$tag" -R "$repo" --prerelease --latest=false --target "$sha" --title "$title" --notes "$notes"
	fi
	for f in "$dir"/*; do
		[ "$f" = "$dir/dun-unstable-manifest.json" ] || files+=("$f")
	done
	upload "$tag" "${files[@]}"
	upload "$tag" "$manifest"
	keep=" $(for f in "${files[@]}" "$manifest"; do printf '%s ' "$(basename "$f")"; done)"
	if [ -z "${DRY_RUN:-}" ]; then
		for a in $(command gh release view "$tag" -R "$repo" --json assets --jq '.assets[].name'); do
			case "$keep" in *" $a "*) ;; *) gh release delete-asset "$tag" "$a" -R "$repo" -y ;; esac
		done
	fi
}

publish "$tag" "dun unstable (rolling: dev)" \
	"The unstable channel: CI's build of dev at $sha, $version. UNSIGNED; not a release. A release client never reads it. docs/relay.md \"Channels\"." \
	"$manifest"
echo "published $version ($sha) to the $tag prerelease: https://github.com/$repo/releases/download/$tag/dun-unstable-manifest.json"

# The transition (docs/relay.md "Channels", "From two channels to three"):
# the same build also goes to the old prerelease tagged beta, with the old
# dun-beta-manifest.json, so installs on v0.25/v0.26 code that follow the
# old "beta" (dev) channel get it; the new binary then reads their
# update.json "beta" as unstable and follows the unstable tag. Those
# clients take only a "channel": "beta" manifest whose versions are
# vX.Y.Z-beta.N and whose archives sit beside it, so the old manifest names
# the same archives (same bytes: same sha256 and size), uploaded to the
# beta release, at the same run's -beta.N of the same X.Y.Z
# (vX.Y.Z-dev.N.g<sha> and vX.Y.Z-rc.M.dev.N.g<sha> → vX.Y.Z-beta.N.g<sha>:
# the old code's IsBeta takes only a pre-release that begins "beta"; the
# binary inside says -dev.N or -rc.M.dev.N, both above every -beta.N of its
# X.Y.Z, so once installed it never sees the old manifest as newer). RUN
# only grows, so every old -beta.N client sees the next as newer. An rc
# (v0.26.0-rc.1) on the old "beta" cannot take it: below rc.1 by semver,
# its downgrade refusal stands, and no -beta.N of v0.26.0 is above rc.1 (one
# of v0.26.1 would be, but its beta_version becomes the new code's unstable
# replay floor and would hold every client below the v0.26.0-rc.N.dev
# builds until v0.26.1). Drop this after v0.27.0 has been out a while.
legacy_dir=$(mktemp -d)
trap 'rm -rf "$legacy_dir"' EXIT
legacy=$legacy_dir/dun-beta-manifest.json
from="https://github.com/$repo/releases/download/$tag/"
to="https://github.com/$repo/releases/download/beta/"
jq --arg from "$from" --arg to "$to" '
	.channel = "beta"
	| .version |= sub("-(rc\\.[0-9]+\\.)?dev\\."; "-beta.")
	| .artifacts |= with_entries(
		if .key == "dun" or .key == "dun-acp" then
			.value.version |= sub("-(rc\\.[0-9]+\\.)?dev\\."; "-beta.")
			| .value.files |= with_entries(.value.url |= (if startswith($from) then $to + ltrimstr($from) else . end))
		else . end)' "$manifest" >"$legacy"
legacy_version=$(jq -r .version "$legacy")
[[ $legacy_version =~ ^v[0-9]+\.[0-9]+\.[0-9]+-beta\.[0-9]+ ]] || { echo "publish-unstable: the old manifest's version $legacy_version is not a -beta.N (from $version)" >&2; exit 1; }
publish beta "dun beta (old dev channel, transition)" \
	"The dev builds for installs from before three channels (v0.25, v0.26), which read this tag: $legacy_version is the unstable channel's $version ($sha), the same archives. UNSIGNED; not a release. To be removed after v0.27.0. docs/relay.md \"Channels\"." \
	"$legacy"
echo "published $legacy_version ($sha) to the old beta prerelease, for the transition"
