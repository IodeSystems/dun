#!/usr/bin/env bash
# Sign and publish a dun release that CI left as a draft (release.yml), on
# this machine, with the key in 1Password (tools/opsign.sh). Any machine with
# gh, op, minisign, go and this repo will do: only the manifest is signed,
# and it names every archive by its sha256.
#
#   make sign-release VERSION=vX.Y.Z      (YES=1: publish without asking)
#   MINISIGN_VIA=websign make sign-release VERSION=vX.Y.Z YES=1
#                                         (signed in Carl's browser: opsign.sh)
#
# 1. The release must be a draft (clients never see drafts: releases/latest
#    skips them).
# 2. Its assets are downloaded and checked (tools/checkrelease) against the
#    tag's own release/deps.json and release/minisign.pub: the manifest is
#    for this version, names exactly the draft's dun archives with their
#    sha256 and size, carries the tag's tool pins, and a key_next is endorsed.
# 3. The manifest is signed (1Password asks), and the signature checked the
#    way a client checks it.
# 4. After a yes, the signature is uploaded and the draft published.
set -euo pipefail

version=${1:-}
echo "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || { echo "usage: make sign-release VERSION=vX.Y.Z" >&2; exit 2; }
repo=IodeSystems/dun
for c in gh go git; do command -v "$c" >/dev/null || { echo "sign-release: $c is not installed" >&2; exit 1; }; done
cd "$(git rev-parse --show-toplevel)"

draft=$(gh release view "$version" -R "$repo" --json isDraft -q .isDraft)
[ "$draft" = true ] || { echo "sign-release: $version is not a draft release (published already, or not built: gh workflow run release.yml -f version=$version)" >&2; exit 1; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
git fetch -q origin "refs/tags/$version:refs/tags/$version" 2>/dev/null || true
git show "$version:release/deps.json" > "$work/deps.json"
git show "$version:release/minisign.pub" > "$work/minisign.pub"

echo "downloading the draft's assets…"
gh release download "$version" -R "$repo" -D "$work/assets" --pattern 'dun-manifest.json' --pattern 'dun_*.tar.gz'
go run ./tools/checkrelease -version "$version" -dir "$work/assets" -deps "$work/deps.json" \
	-keys "$work/minisign.pub" -url "https://github.com/$repo/releases/download/$version"

tools/opsign.sh "$work/assets/dun-manifest.json" "dun $version manifest"
go run ./tools/checkrelease -version "$version" -dir "$work/assets" -keys "$work/minisign.pub" \
	-sig "$work/assets/dun-manifest.json.minisig"
echo "signed; the signature verifies with the tag's release/minisign.pub"

if [ "${YES:-}" != 1 ]; then
	read -r -p "publish dun $version? [y/N] " ok
	case "$ok" in y|Y|yes) ;; *) echo "not published: the draft is as it was"; exit 1;; esac
fi
gh release upload "$version" -R "$repo" --clobber "$work/assets/dun-manifest.json.minisig"
gh release edit "$version" -R "$repo" --draft=false --latest
echo "published https://github.com/$repo/releases/tag/$version"
