#!/usr/bin/env bash
# The unstable build's version (docs/relay.md "Channels"), for make
# dist-unstable:
#
#   tools/unstable-version.sh RUN SHA [LINES]
#
# A dev build is the newest tag plus a dev suffix (Carl 2026-12-17), so it
# always sorts above the tag it was built after. The newest tag is the
# highest by semver among the vX.Y.Z and vX.Y.Z-rc.N tags (beta, unstable,
# beta-channel and other names are not versions):
#
#   - an rc vX.Y.Z-rc.N: vX.Y.Z-rc.N.dev.<RUN>.g<SHA's first 7>. By semver
#     rc.N < rc.N.dev.RUN (more identifiers sort above their prefix) <
#     rc.(N+1) < vX.Y.Z (numbers compare as numbers, before words);
#   - a final vX.Y.Z: vX.Y.(Z+1)-dev.<RUN>.g<sha7> (a final takes no
#     suffix: vX.Y.Z-dev sorts below it);
#   - a release branch vX.Y.x above every tag's line (just cut, no rc yet):
#     vX.Y.0-dev.<RUN>.g<sha7>, above every tag, below its own rc.1.
#
# RUN is ci.yml's run number, which only grows, and comes before g<sha> so
# it decides between two builds after the same tag (dev.9 < dev.10 as
# numbers; g<sha> is a word, compared only when RUN ties). The old dev
# builds were -beta.N: "beta" < "dev" < "rc", so every form here is newer
# than the -beta.N of its X.Y.Z. tools/unstable-version-check.sh checks the
# result in CI.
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
# The newest tag: (major, minor, patch, rc), a final's rc above every rc's.
final=999999999
t_ma=-1 t_mi=-1 t_pa=-1 t_rc=-1
b_ma=-1 b_mi=-1
while read -r ref; do
	if [[ $ref =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.x$ ]]; then
		ma=${BASH_REMATCH[1]} mi=${BASH_REMATCH[2]}
		if ((ma > b_ma || (ma == b_ma && mi > b_mi))); then b_ma=$ma b_mi=$mi; fi
		continue
	fi
	[[ $ref =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.([1-9][0-9]*))?$ ]] || continue
	ma=${BASH_REMATCH[1]} mi=${BASH_REMATCH[2]} pa=${BASH_REMATCH[3]} rc=${BASH_REMATCH[5]:-$final}
	if ((ma > t_ma || (ma == t_ma && (mi > t_mi || (mi == t_mi && (pa > t_pa || (pa == t_pa && rc > t_rc))))))); then
		t_ma=$ma t_mi=$mi t_pa=$pa t_rc=$rc
	fi
done <<<"$lines"
suffix="dev.${run}.g${sha:0:7}"
if ((b_ma > t_ma || (b_ma == t_ma && b_mi > t_mi))); then
	echo "v${b_ma}.${b_mi}.0-${suffix}"
elif ((t_ma < 0)); then
	echo "unstable-version: no release tag (vX.Y.Z, vX.Y.Z-rc.N) or branch (vX.Y.x) found" >&2
	exit 1
elif ((t_rc == final)); then
	echo "v${t_ma}.${t_mi}.$((t_pa + 1))-${suffix}"
else
	echo "v${t_ma}.${t_mi}.${t_pa}-rc.${t_rc}.${suffix}"
fi
