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
#    skips them). One published already (a run stopped after the publish)
#    goes to step 5 only, once its signature verifies with the tag's key.
# 2. Its assets are downloaded and checked (tools/checkrelease) against the
#    tag's own release/deps.json and release/minisign.pub: the manifest is
#    for this version, names exactly the draft's dun archives with their
#    sha256 and size (dun_* and dun-acp_*), carries the tag's tool pins, and
#    a key_next is endorsed. A promoted final's (release.yml's promote job,
#    docs/notes/build-once-promote.md "Promotion") names the rc's builds,
#    each at the tag's commit: checkrelease -commit -rc accepts those only
#    when the rc's own signed release (downloaded, verified with the tag's
#    key) names the same sha256 and size for every archive, and the
#    notices equal the rc release's copy.
# 3. The manifest is signed (tools/opsign.sh: websign, so Carl approves in
#    his browser, 1Password filling the key), and the signature checked the
#    way a client checks it. A draft that already carries a signature which
#    verifies with the tag's key is not signed again.
# 4. After a yes, the signature is uploaded and the draft published.
# 5. The beta channel (docs/relay.md "Channels"): when this release is the
#    newest of every rc and final (an rc newer than every release, or a
#    final newer than every rc), the signed manifest and its signature are
#    also uploaded to the rolling prerelease tagged beta-channel (made the
#    first time, never latest), where beta clients read it
#    (release.RCManifestURL: .../releases/download/beta-channel/
#    dun-manifest.json). Its archives stay in this release's own folder,
#    named by URL and sha256 in the manifest, so the beta never lags the
#    release and never goes back (an rc of an older line is not uploaded).
set -euo pipefail

version=${1:-}
echo "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[1-9][0-9]*)?$' || { echo "usage: make release VERSION=vX.Y.Z|vX.Y.Z-rc.N" >&2; exit 2; }

repo=IodeSystems/dun
for c in gh go git jq; do command -v "$c" >/dev/null || { echo "release: $c is not installed" >&2; exit 1; }; done
cd "$(git rev-parse --show-toplevel)"

draft=$(gh release view "$version" -R "$repo" --json isDraft -q .isDraft 2>/dev/null || echo none)
case $draft in
true) published= ;;
false) published=1 ;; # a rerun after the publish: the beta step only (below)
*) echo "release: $version is not staged (make stage VERSION=$version)" >&2; exit 1 ;;
esac

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
git fetch -q origin "refs/tags/$version:refs/tags/$version" 2>/dev/null || true
git show "$version:release/deps.json" > "$work/deps.json"
git show "$version:release/minisign.pub" > "$work/minisign.pub"

if [ -n "$published" ]; then
	# Published already, the beta step perhaps not done (a run stopped
	# between the two): its manifest and signature, which must verify with
	# the tag's key, then the beta step. Nothing is signed or edited.
	gh release download "$version" -R "$repo" -D "$work/assets" --pattern 'dun-manifest.json' --pattern 'dun-manifest.json.minisig'
	go run ./tools/checkrelease -version "$version" -dir "$work/assets" -keys "$work/minisign.pub" \
		-sig "$work/assets/dun-manifest.json.minisig" || { echo "release: $version is published, and its signature does not verify with the tag's release/minisign.pub: nothing done" >&2; exit 1; }
	echo "$version is published already; its signature verifies: the beta channel step only"
	git fetch -q --tags --force origin
else
	echo "downloading the draft's assets…"
	gh release download "$version" -R "$repo" -D "$work/assets" --pattern 'dun-manifest.json' --pattern 'dun_*.tar.gz' --pattern 'dun-acp_*.tar.gz' --pattern 'THIRD_PARTY_NOTICES.md'
	# A promoted final (docs/notes/build-once-promote.md "Promotion"): its
	# dun is built as an rc. That rc's signed release is the reference: its
	# manifest and signature, verified here with the tag's key, and every
	# draft archive's sha256 and size must be the rc's (checkrelease -rc),
	# and the notices the rc's copy. The draft's own word is not trusted.
	rcargs=()
	build=$(jq -r '.artifacts.dun.version // empty' "$work/assets/dun-manifest.json")
	if [ -n "$build" ] && [ "$build" != "$version" ]; then
		echo "$version is promoted from $build: checking the draft against $build's signed release"
		gh release download "$build" -R "$repo" -D "$work/rc" --pattern 'dun-manifest.json' --pattern 'dun-manifest.json.minisig' --pattern 'THIRD_PARTY_NOTICES.md'
		rcargs=(-rc "$work/rc")
	fi
	go run ./tools/checkrelease -version "$version" -commit "$(git rev-parse "$version^{commit}")" ${rcargs[@]+"${rcargs[@]}"} -dir "$work/assets" -deps "$work/deps.json" \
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
	# --force: the rolling tags move (unstable with every dev ci.yml publishes,
	# beta-channel here), and a plain fetch refuses to move a local copy of one
	# ("would clobber").
	git fetch -q --tags --force origin
	newest=$( (git tag -l 'v*' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' || true; echo "${version%-rc.*}") | sort -V | tail -n1)
	case "$version" in
	*-rc.*) latest=(--prerelease --latest=false); as="a prerelease (not latest)" ;;
	"$newest") latest=(--prerelease=false --latest); as="the latest release" ;;
	*) latest=(--prerelease=false --latest=false); as="a release, not latest ($newest is newer)" ;;
	esac
	echo "$version is published as $as"

	if [ "${YES:-}" != 1 ]; then
		if [ ! -t 0 ]; then
			echo "no terminal to ask on: set YES=1 to publish without asking" >&2
			exit 1
		fi
		read -r -p "publish dun $version? [y/N] " ok
		case "$ok" in y|Y|yes) ;; *) echo "not published: the draft is as it was"; exit 1;; esac
	fi
	gh release upload "$version" -R "$repo" --clobber "$work/assets/dun-manifest.json.minisig"
	gh release edit "$version" -R "$repo" --draft=false "${latest[@]}"
	echo "published https://github.com/$repo/releases/tag/$version"
fi

# The beta channel's newest: the greatest of every rc and final tag (and
# this one) by semver, an rc below its final (vX.Y.Z-rc.N sorts as
# X.Y.Z.N, vX.Y.Z as X.Y.Z.<max>).
beta=$( (git tag -l 'v*'; echo "$version") | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[1-9][0-9]*)?$' \
	| sed -E 's/^v([0-9]+)\.([0-9]+)\.([0-9]+)-rc\.([0-9]+)$/\1.\2.\3.\4 &/; s/^v([0-9]+)\.([0-9]+)\.([0-9]+)$/\1.\2.\3.999999999 &/' \
	| sort -t. -k1,1n -k2,2n -k3,3n -k4,4n | tail -n1 | cut -d' ' -f2)
if [ "$beta" != "$version" ]; then
	echo "the beta channel stays on $beta (newer than $version)"
	exit 0
fi
btag=beta-channel
if ! gh release view "$btag" -R "$repo" --json tagName >/dev/null 2>&1; then
	gh release create "$btag" -R "$repo" --prerelease --latest=false --target "$(git rev-parse "$version^{commit}")" \
		--title "dun beta channel (rolling: the newest rc, or a newer final)" \
		--notes "The beta channel's manifest: the newest signed release candidate, or the newest final when it is newer than every rc. Signed as a release is; its archives are in that release's own folder. docs/relay.md \"Channels\"."
fi
gh release upload "$btag" -R "$repo" --clobber "$work/assets/dun-manifest.json" "$work/assets/dun-manifest.json.minisig"
echo "the beta channel is $version: https://github.com/$repo/releases/download/$btag/dun-manifest.json"
