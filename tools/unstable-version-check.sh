#!/usr/bin/env bash
# ci.yml's unstable job, before it builds: the computed version must be an
# unstable build's and sort, by semver, above every release tag (vX.Y.Z,
# vX.Y.Z-rc.N), so that a dev build is always newer than the tag it was
# built after (Carl 2026-12-17; tools/unstable-version.sh):
#
#   tools/unstable-version-check.sh VERSION [LINES]
#
# LINES (for tests) is the tags, one per line; without it they are read
# from origin (git ls-remote). The comparison is semver's, as
# internal/update's Version.Compare does it: the core numbers, then a
# pre-release below its release, identifiers one by one (numbers as
# numbers and before words, words as strings), a shorter list before a
# longer one it begins.
set -euo pipefail
export LC_ALL=C # words compare byte by byte
v=${1:-}
[[ $v =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)-((rc\.[1-9][0-9]*\.)?dev\.[1-9][0-9]*\.g[0-9a-f]{7})$ ]] ||
	{ echo "unstable-version-check: '$v' is not vX.Y.Z-dev.N.g<sha> or vX.Y.Z-rc.N.dev.M.g<sha>" >&2; exit 2; }
if [ $# -ge 2 ]; then
	lines=$2
else
	lines=$(git ls-remote --tags origin 'v*' | sed 's|.*refs/tags/||; s|\^{}$||')
fi

# semver_cmp A B: prints -1, 0 or 1 (A and B are vX.Y.Z[-pre]).
semver_cmp() {
	local a=${1#v} b=${2#v} ac bc ap= bp= i x y
	ac=${a%%-*} bc=${b%%-*}
	[ "$ac" = "$a" ] || ap=${a#*-}
	[ "$bc" = "$b" ] || bp=${b#*-}
	local -a an bn
	IFS=. read -ra an <<<"$ac"
	IFS=. read -ra bn <<<"$bc"
	for i in 0 1 2; do
		if ((an[i] != bn[i])); then ((an[i] < bn[i])) && echo -1 || echo 1; return; fi
	done
	if [ "$ap" = "$bp" ]; then echo 0; return; fi
	[ -n "$ap" ] || { echo 1; return; }
	[ -n "$bp" ] || { echo -1; return; }
	local -a as bs
	IFS=. read -ra as <<<"$ap"
	IFS=. read -ra bs <<<"$bp"
	for ((i = 0; i < ${#as[@]} && i < ${#bs[@]}; i++)); do
		x=${as[i]} y=${bs[i]}
		if [[ $x =~ ^[0-9]+$ && $y =~ ^[0-9]+$ ]]; then
			if ((10#$x != 10#$y)); then ((10#$x < 10#$y)) && echo -1 || echo 1; return; fi
		elif [[ $x =~ ^[0-9]+$ ]]; then
			echo -1; return
		elif [[ $y =~ ^[0-9]+$ ]]; then
			echo 1; return
		elif [ "$x" != "$y" ]; then
			[[ $x < $y ]] && echo -1 || echo 1; return
		fi
	done
	if ((${#as[@]} < ${#bs[@]})); then echo -1; elif ((${#as[@]} > ${#bs[@]})); then echo 1; else echo 0; fi
}

newest=
while read -r ref; do
	[[ $ref =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.[1-9][0-9]*)?$ ]] || continue
	if [ -z "$newest" ] || [ "$(semver_cmp "$ref" "$newest")" = 1 ]; then newest=$ref; fi
done <<<"$lines"
if [ -z "$newest" ]; then
	echo "unstable-version-check: $v (no release tag yet)"
	exit 0
fi
if [ "$(semver_cmp "$v" "$newest")" != 1 ]; then
	echo "unstable-version-check: $v does not sort above the newest tag $newest" >&2
	exit 1
fi
echo "unstable-version-check: $v > $newest"
