#!/usr/bin/env bash
# Sign and publish a staged dun release (make release; make stage made the
# draft). Any machine with gh, go and this repo will do: only the manifest is
# signed, and it names every archive by its sha256.
#
#   make release VERSION=vX.Y.Z | vX.Y.Z-rc.N      (YES=1: publish without asking)
#
# An rc is published as a prerelease and never "latest": releases/latest,
# which every release client reads (release.ManifestURL), skips it, so only
# someone who installs from its own tag's URL gets it. A final release is
# published as latest. (The branch model: docs/decisions.md "Branches: dev,
# vN.x release branches, RC tags".)
#
# 1. The release must be a draft (clients never see drafts: releases/latest
#    skips them).
# 2. Its assets are downloaded and checked (tools/checkrelease) against the
#    tag's own release/deps.json and release/minisign.pub: the manifest is
#    for this version, names exactly the draft's dun archives with their
#    sha256 and size (dun_* and dun-acp_*), carries the tag's tool pins, and
#    a key_next is endorsed.
# 3. The manifest is signed (tools/opsign.sh: websign, so Carl approves in
#    his browser, 1Password filling the key), and the signature checked the
#    way a client checks it. A draft that already carries a signature which
#    verifies with the tag's key is not signed again.
# 4. After a yes, the signature is uploaded and the draft published.
set -euo pipefail

version=${1:-}
echo "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[1-9][0-9]*)?$' || { echo "usage: make release VERSION=vX.Y.Z|vX.Y.Z-rc.N" >&2; exit 2; }

repo=IodeSystems/dun
for c in gh go git; do command -v "$c" >/dev/null || { echo "release: $c is not installed" >&2; exit 1; }; done
cd "$(git rev-parse --show-toplevel)"

draft=$(gh release view "$version" -R "$repo" --json isDraft -q .isDraft)
[ "$draft" = true ] || { echo "release: $version is not a draft release (published already, or not staged: make stage VERSION=$version)" >&2; exit 1; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
git fetch -q origin "refs/tags/$version:refs/tags/$version" 2>/dev/null || true
git show "$version:release/deps.json" > "$work/deps.json"
git show "$version:release/minisign.pub" > "$work/minisign.pub"

echo "downloading the draft's assets…"
gh release download "$version" -R "$repo" -D "$work/assets" --pattern 'dun-manifest.json' --pattern 'dun_*.tar.gz' --pattern 'dun-acp_*.tar.gz'
go run ./tools/checkrelease -version "$version" -dir "$work/assets" -deps "$work/deps.json" \
	-keys "$work/minisign.pub" -url "https://github.com/$repo/releases/download/$version"

# Signed already (and still good: staging again deletes the signature)?
if gh release download "$version" -R "$repo" -D "$work/assets" --pattern 'dun-manifest.json.minisig' 2>/dev/null \
	&& go run ./tools/checkrelease -version "$version" -dir "$work/assets" -keys "$work/minisign.pub" \
		-sig "$work/assets/dun-manifest.json.minisig" >/dev/null 2>&1; then
	echo "the draft is signed already; the signature verifies with the tag's release/minisign.pub"
else
	rm -f "$work/assets/dun-manifest.json.minisig"
	tools/opsign.sh "$work/assets/dun-manifest.json" "dun $version manifest"
fi
go run ./tools/checkrelease -version "$version" -dir "$work/assets" -keys "$work/minisign.pub" \
	-sig "$work/assets/dun-manifest.json.minisig"
echo "signed; the signature verifies with the tag's release/minisign.pub"

# Latest: a final release that is the newest final. An rc, or a patch to an
# older vN.x line (v0.25.1 after v0.26.0), is not: releases/latest stays on
# the newest line.
# --force: the rolling beta tag moves with every dev beta (ci.yml), and a
# plain fetch refuses to move a local copy of it ("would clobber").
git fetch -q --tags --force origin
newest=$( (git tag -l 'v*' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' || true; echo "${version%-rc.*}") | sort -V | tail -n1)
case "$version" in
*-rc.*) latest=(--prerelease --latest=false); as="a prerelease (not latest)" ;;
"$newest") latest=(--prerelease=false --latest); as="the latest release" ;;
*) latest=(--prerelease=false --latest=false); as="a release, not latest ($newest is newer)" ;;
esac
echo "$version is published as $as"

if [ "${YES:-}" != 1 ]; then
	read -r -p "publish dun $version? [y/N] " ok
	case "$ok" in y|Y|yes) ;; *) echo "not published: the draft is as it was"; exit 1;; esac
fi
gh release upload "$version" -R "$repo" --clobber "$work/assets/dun-manifest.json.minisig"
gh release edit "$version" -R "$repo" --draft=false "${latest[@]}"
echo "published https://github.com/$repo/releases/tag/$version"
