#!/usr/bin/env bash
# The publish check (docs/decisions.md "Channels dev, rc, release", step 1):
# before a build is published, the last published updater of each channel
# is asked whether it would take it, and nothing is published when one
# would not. On 2026-12-18 the unstable channel's v0.26.0-dev.487 refused
# v0.26.0-rc.2.dev.N ("not an unstable build's") and the installs that ran
# it were stranded.
#
#   tools/check-accepts.sh MANIFEST|VERSION [CHANNEL]
#
# MANIFEST is the manifest about to be published (make dist-unstable's
# dist/unstable/dun-unstable-manifest.json; MANIFEST.minisig beside it is
# its signature, when it has one), or VERSION a bare version name to check
# by its name only. CHANNEL is the channel it goes to (unstable, the
# default; dev, rc, beta, release). For each channel's newest published
# dun-acp (release, beta-channel and unstable: what the manifests at
# release/key.go's URLs name), for this platform, it downloads the archive
# (sha256 checked against that manifest), and runs
#
#   dun-acp update --check-accepts VERSION [--manifest MANIFEST] --channel CHANNEL
#
# with an empty home and nothing else in its environment (no GH_TOKEN):
# an updater following CHANNEL, or switching to it, would take the build.
# An updater from before --check-accepts (it says "flag provided but not
# defined") cannot be asked: that is said, and is not a refusal, since
# otherwise no updater with the check could ever be published.
#
# A channel whose manifest names an archive that is gone (a 404: on
# 2027-01-01 a GitHub 500 during publish-unstable.sh's --clobber upload
# left the unstable manifest naming deleted archives) cannot be asked:
# that is said, and is not a failure. Else that channel could never be
# published to again. No client can install the gone build; one already on
# it runs the same updater the build before it was asked as.
#
# Exit: 0 every updater asked would take it; 1 one refuses; 2 usage or a
# download failed. Local: make check-accepts CHECK=MANIFEST|VERSION.
# CHECK_ACCEPTS_BASE (tests) replaces https://github.com/IodeSystems/dun.
set -euo pipefail
what=${1:?usage: check-accepts.sh MANIFEST|VERSION [CHANNEL]}
channel=${2:-unstable}
base=${CHECK_ACCEPTS_BASE:-https://github.com/IodeSystems/dun}
case "$(uname -s)_$(uname -m)" in
Linux_x86_64) plat=linux_amd64 ;;
Darwin_arm64) plat=darwin_arm64 ;;
*) echo "check-accepts: no published dun-acp for $(uname -s) $(uname -m)" >&2; exit 2 ;;
esac
if [ -f "$what" ]; then
	manifest=$(cd "$(dirname "$what")" && pwd)/$(basename "$what")
	version=$(jq -r .version "$manifest")
	args=(--manifest "$manifest")
else
	version=$what
	args=()
fi

# gone URL: whether the archive a manifest names is not there (HTTP 404; a
# missing file for a file:// URL), as against a fetch that failed.
gone() {
	case $1 in
	file://*) [ ! -e "${1#file://}" ] ;;
	*) [ "$(curl -sL --retry 3 -o /dev/null -w '%{http_code}' "$1")" = 404 ] ;;
	esac
}

t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
fail=0
# The channels' manifests, as release/key.go names them.
for pair in \
	"release releases/latest/download/dun-manifest.json" \
	"rc releases/download/beta-channel/dun-manifest.json" \
	"unstable releases/download/unstable/dun-unstable-manifest.json"; do
	ch=${pair%% *} path=${pair#* }
	d=$t/$ch
	mkdir -p "$d/home" "$d/x"
	if ! curl -fsSL --retry 3 -o "$d/m.json" "$base/$path"; then
		echo "check-accepts: the $ch manifest ($base/$path) could not be fetched" >&2
		exit 2
	fi
	url=$(jq -r --arg p "$plat" '.artifacts["dun-acp"].files[$p].url // empty' "$d/m.json")
	sum=$(jq -r --arg p "$plat" '.artifacts["dun-acp"].files[$p].sha256 // empty' "$d/m.json")
	from=$(jq -r '.artifacts["dun-acp"].version // .version' "$d/m.json")
	if [ -z "$url" ]; then
		echo "check-accepts: $ch's $from has no dun-acp for $plat: not asked"
		continue
	fi
	if [ -n "${CHECK_ACCEPTS_BASE:-}" ]; then url=$base/${url#https://github.com/IodeSystems/dun/}; fi
	if ! curl -fsSL --retry 3 -o "$d/a.tar.gz" "$url"; then
		if gone "$url"; then
			echo "check-accepts: $ch's $from archive is gone ($url): not asked"
			continue
		fi
		echo "check-accepts: $url could not be fetched" >&2
		exit 2
	fi
	got=$(sha256sum "$d/a.tar.gz" | cut -d' ' -f1)
	[ "$got" = "$sum" ] || { echo "check-accepts: $url is $got, not the manifest's $sum" >&2; exit 2; }
	tar -xzf "$d/a.tar.gz" -C "$d/x"
	bin=$(find "$d/x" -type f -name dun-acp | head -n1)
	[ -n "$bin" ] || { echo "check-accepts: no dun-acp in $url" >&2; exit 2; }
	set +e
	out=$(env -i PATH=/usr/bin:/bin HOME="$d/home" DUN_ACP_HOME="$d/home" \
		"$bin" update --check-accepts "$version" "${args[@]}" --channel "$channel" 2>&1)
	rc=$?
	set -e
	if [ $rc = 0 ]; then
		echo "check-accepts: $ch's dun-acp $from takes $version on $channel"
	elif [[ $out == *"flag provided but not defined"* ]]; then
		echo "check-accepts: $ch's dun-acp $from predates --check-accepts: not asked"
	else
		echo "check-accepts: $ch's dun-acp $from REFUSES $version on $channel: $out" >&2
		fail=1
	fi
done
[ $fail = 0 ] || { echo "check-accepts: not publishing $version: an installed updater would refuse it" >&2; exit 1; }
