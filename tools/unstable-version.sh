#!/usr/bin/env bash
# The unstable build's version (docs/relay.md "Channels"), for make
# dist-unstable:
#
#   tools/unstable-version.sh RUN SHA [LINES]
#
# dev carries the newest release line (Carl 2026-12-17: "dev should always
# match the latest release branch"): the line is the highest vX.Y among the
# release branches (vX.Y.x) and tags (vX.Y.Z, vX.Y.Z-rc.N), and the patch is
# the next after that line's newest final (0 when it has none yet):
# v<X>.<Y>.<P>-dev.<RUN>.g<SHA's first 7>. With v0.26.x cut and only rcs,
# v0.26.0-dev.N; after v0.26.0, v0.26.1-dev.N. A dev build sorts below the
# line's next rc and final (dev < rc by semver's words), so moving from the
# beta or release channel to unstable is a channel move (it installs even
# if lower), never an ordinary update. RUN is ci.yml's run number, which
# only grows (dev.9 < dev.10 as numbers). The old dev builds were -beta.N:
# "beta" < "dev", so a -dev.N of a version is newer than every -beta.N of it.
#
# LINES (for tests) is the release branches and tags, one per line; without
# it they are read from origin (git ls-remote: works on CI's shallow clone).
set -euo pipefail
run=${1:-} sha=${2:-}
[[ $run =~ ^[1-9][0-9]*$ ]] || { echo "unstable-version: RUN is a run number, not '$run'" >&2; exit 2; }
[[ $sha =~ ^[0-9a-f]{7,40}$ ]] || { echo "unstable-version: SHA is a commit, not '$sha'" >&2; exit 2; }
if [ $# -ge 3 ]; then
	lines=$3
else
	lines=$(git ls-remote --heads --tags origin 'v*' | sed 's|.*refs/[a-z]*/||; s|\^{}$||')
fi
best_major=-1 best_minor=-1
while read -r ref; do
	[[ $ref =~ ^v([0-9]+)\.([0-9]+)\.(x|[0-9]+(-rc\.[1-9][0-9]*)?)$ ]] || continue
	ma=${BASH_REMATCH[1]} mi=${BASH_REMATCH[2]}
	if ((ma > best_major || (ma == best_major && mi > best_minor))); then
		best_major=$ma best_minor=$mi
	fi
done <<<"$lines"
((best_major >= 0)) || { echo "unstable-version: no release branch or tag (vX.Y.x, vX.Y.Z) found" >&2; exit 1; }
patch=0
while read -r ref; do
	[[ $ref =~ ^v${best_major}\.${best_minor}\.([0-9]+)$ ]] || continue
	((BASH_REMATCH[1] + 1 > patch)) && patch=$((BASH_REMATCH[1] + 1))
done <<<"$lines"
echo "v${best_major}.${best_minor}.${patch}-dev.${run}.g${sha:0:7}"
