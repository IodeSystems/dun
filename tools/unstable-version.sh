#!/usr/bin/env bash
# The unstable build's version (docs/relay.md "Channels"), for make
# dist-unstable:
#
#   tools/unstable-version.sh RUN SHA [LATEST]
#
# v<the newest release's next patch>-dev.<RUN>.g<SHA's first 7>, e.g.
# v0.20.4-dev.512.g1a2b3c4 after v0.20.3. RUN is ci.yml's run number, which
# only grows, so each build is newer than the one before (pre-release
# identifiers compare as numbers: dev.9 < dev.10), and the next release
# (v0.20.4) is newer than every dev build before it; an rc of it too (dev <
# rc by semver's words). The old dev builds were -beta.N: "beta" < "dev", so
# the first -dev.N of a version is newer than every -beta.N of it. LATEST is
# the newest published release, vX.Y.Z; without it, GitHub's
# releases/latest (which skips drafts and prereleases, so never an rc or
# the rolling unstable) is asked with gh.
set -euo pipefail
run=${1:-} sha=${2:-} latest=${3:-}
[[ $run =~ ^[1-9][0-9]*$ ]] || { echo "unstable-version: RUN is a run number, not '$run'" >&2; exit 2; }
[[ $sha =~ ^[0-9a-f]{7,40}$ ]] || { echo "unstable-version: SHA is a commit, not '$sha'" >&2; exit 2; }
if [ -z "$latest" ]; then
	latest=$(gh api "repos/${GITHUB_REPOSITORY:-IodeSystems/dun}/releases/latest" --jq .tag_name)
fi
[[ $latest =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)$ ]] || { echo "unstable-version: the newest release is not vX.Y.Z: '$latest'" >&2; exit 1; }
echo "v${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.$((BASH_REMATCH[3] + 1))-dev.${run}.g${sha:0:7}"
