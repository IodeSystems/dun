#!/usr/bin/env bash
# The beta's version (docs/relay.md "The beta channel"), for make dist-beta:
#
#   tools/beta-version.sh RUN SHA [LATEST]
#
# v<the newest release's next patch>-beta.<RUN>.g<SHA's first 7>, e.g.
# v0.20.4-beta.512.g1a2b3c4 after v0.20.3. RUN is ci.yml's run number, which
# only grows, so each beta is newer than the one before (pre-release
# identifiers compare as numbers: beta.9 < beta.10), and the next release
# (v0.20.4) is newer than every beta before it. LATEST is the newest
# published release, vX.Y.Z; without it, GitHub's releases/latest (which
# skips drafts and prereleases, so never the beta) is asked with gh.
set -euo pipefail
run=${1:-} sha=${2:-} latest=${3:-}
[[ $run =~ ^[1-9][0-9]*$ ]] || { echo "beta-version: RUN is a run number, not '$run'" >&2; exit 2; }
[[ $sha =~ ^[0-9a-f]{7,40}$ ]] || { echo "beta-version: SHA is a commit, not '$sha'" >&2; exit 2; }
if [ -z "$latest" ]; then
	latest=$(gh api "repos/${GITHUB_REPOSITORY:-IodeSystems/dun}/releases/latest" --jq .tag_name)
fi
[[ $latest =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)$ ]] || { echo "beta-version: the newest release is not vX.Y.Z: '$latest'" >&2; exit 1; }
echo "v${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.$((BASH_REMATCH[3] + 1))-beta.${run}.g${sha:0:7}"
