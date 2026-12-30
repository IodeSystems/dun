#!/bin/sh
# make tag VERSION=vX.Y.Z-rc.N | vX.Y.Z: tag HEAD on its release branch,
# only once ci.yml has passed on it (Carl 2026-12-11: "ci clean => tag =>
# release off of ci commit"; the branch model, Carl 2026-12-17,
# docs/decisions.md "Branches: dev, vN.x release branches, RC tags").
#
#   - HEAD is the branch vMAJOR.MINOR.x of the version (v0.26.0-rc.1 and
#     v0.26.0 on v0.26.x), pushed: HEAD is on origin/vMAJOR.MINOR.x; the
#     tree is clean; the tag does not exist yet.
#   - vX.Y.Z-rc.N: a release candidate, built by release.yml as a GitHub
#     prerelease (never "latest", so no release client reads it). Refused
#     once vX.Y.Z exists.
#   - vX.Y.Z: the final release, on the commit an rc of the same version
#     already carries (the tested commit; nothing else is tagged final),
#     whose release is signed and published. release.yml promotes that
#     rc's bytes, or builds when the rc predates increment 1
#     (tools/release-route.sh says which, here and there;
#     docs/notes/build-once-promote.md "Promotion").
#     After the tag, main is fast-forwarded to it when it is the newest
#     release (git push origin SHA:main, refused if not a fast-forward); a
#     patch to an older vN.x leaves main where it is.
#   - ci.yml's full suite passed on the commit: waits for a run still
#     going, refuses a failed one. A push to dev runs only the smoke there
#     (Carl 2026-12-28, docs/decisions.md "Three test tiers: smoke, CI,
#     nightly"), so such a run never counts: only the others (the push to
#     vX.Y.x, a run by hand) are full runs.
# Then pushes the tag and starts release.yml, which builds the draft from
# this commit, or for a promoted final copies its rc's checked archives (it
# checks ci again, runs no tests of its own, and starts each platform's
# archives before the draft: tools/smoke-release.sh). Signing
# and publishing are make release's.
#
# DRY_RUN=1 checks everything and prints the pushes, the tag and the
# workflow start instead of doing them; with DRY_RUN=1 only, CI_STATUS=
# success|failed|running|none stands in for ci.yml's answer, and CI_RUNS=
# for the runs GitHub lists, as JSON (the tests in tools/tag-release-test.sh;
# never honoured outside a dry run).
set -eu
v=${1:?usage: tools/tag-release.sh vX.Y.Z-rc.N | vX.Y.Z}
dry=${DRY_RUN:-}
run() {
	if [ -n "$dry" ]; then echo "dry run: $*"; else "$@"; fi
}

if echo "$v" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+-rc\.[1-9][0-9]*$'; then
	kind=rc
	final=${v%-rc.*}
elif echo "$v" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$'; then
	kind=final
	final=$v
else
	echo "not vX.Y.Z-rc.N or vX.Y.Z: $v" >&2; exit 1
fi
branch=$(echo "$final" | sed 's/^\(v[0-9]*\.[0-9]*\)\.[0-9]*$/\1.x/')

[ -z "$(git status --porcelain --untracked-files=no)" ] || { echo "the tree has changes: commit or stash them" >&2; exit 1; }
cur=$(git symbolic-ref -q --short HEAD || echo "(detached)")
[ "$cur" = "$branch" ] || { echo "$v is tagged on $branch, and HEAD is on $cur (git checkout $branch)" >&2; exit 1; }
# --force: the rolling tags move (unstable with every dev ci.yml publishes,
# beta-channel with each rc), and a plain fetch refuses to move a local copy
# of one ("would clobber").
git fetch -q --tags --force origin
sha=$(git rev-parse HEAD)
git rev-parse -q --verify "refs/remotes/origin/$branch" >/dev/null || { echo "origin has no $branch: push it first (make rc-branch VERSION=${branch%.x})" >&2; exit 1; }
git merge-base --is-ancestor "$sha" "origin/$branch" || { echo "$sha is not on origin/$branch: push it first" >&2; exit 1; }
if git rev-parse -q --verify "refs/tags/$v" >/dev/null; then echo "$v exists already" >&2; exit 1; fi
if [ "$kind" = rc ]; then
	if git rev-parse -q --verify "refs/tags/$final" >/dev/null; then echo "$final is released already: an rc of it is too late (the next patch's rc instead)" >&2; exit 1; fi
else
	# How release.yml makes it: the one answer, tools/release-route.sh's.
	route=$("$(dirname "$0")/release-route.sh" "$v" "$sha") || exit 1
	rc=$(echo "$route" | sed -n 's/^rc=//p')
	how=$(echo "$route" | sed -n 's/^how=//p')
	echo "$final goes on $rc's commit $sha"
	case $how in
	promote) echo "release.yml promotes $rc: its signed archives, copied, smoke-tested, drafted as $final" ;;
	*) echo "release.yml builds $final from source ($rc predates the commit in its manifest)" ;;
	esac
fi

# The full runs' state from ci.yml's runs on the commit (GitHub's
# list-workflow-runs answer).
full='[.workflow_runs[] | select((.event == "push" and .head_branch == "dev") | not) | {status, conclusion}] | (map(select(.conclusion == "success")) | length) as $ok | (map(select(.status != "completed")) | length) as $going | if $ok > 0 then "success" elif $going > 0 then "running" elif length > 0 then "failed" else "none" end'
if [ -n "$dry" ] && [ -n "${CI_STATUS:-}" ]; then
	ci() { echo "$CI_STATUS"; }
elif [ -n "$dry" ] && [ -n "${CI_RUNS:-}" ]; then
	ci() { printf %s "$CI_RUNS" | jq -r "$full"; }
else
	repo=$(gh repo view --json nameWithOwner --jq .nameWithOwner)
	ci() {
		gh api "repos/$repo/actions/workflows/ci.yml/runs?head_sha=$sha" --jq "$full"
	}
fi
echo "waiting for ci.yml on $sha…"
while :; do
	st=$(ci)
	case $st in
	success) break ;;
	failed) echo "ci.yml failed on $sha: fix on $branch, push, and tag the commit it passes on" >&2; exit 1 ;;
	none) echo "ci.yml has no full run on $sha (was $branch pushed? a push to dev runs only the smoke)" >&2; exit 1 ;;
	esac
	[ -z "$dry" ] || { echo "dry run: ci.yml is $st on $sha" >&2; exit 1; }
	sleep 20
done
echo "ci.yml passed on $sha"

# Main is the latest release: it moves to a final tag only, and only when
# that is the newest final (a patch to an older vN.x does not move it).
ffmain=
if [ "$kind" = final ]; then
	newest=$( (git tag -l 'v*' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' || true; echo "$final") | sort -V | tail -n1)
	if [ "$newest" = "$final" ]; then
		git merge-base --is-ancestor origin/main "$sha" || { echo "main cannot fast-forward to $sha (origin/main is not its ancestor): nothing tagged" >&2; exit 1; }
		ffmain=1
	else
		echo "$final is a patch to an older line ($newest is newer): main stays"
	fi
fi

run git tag -a "$v" -m "dun $v" "$sha"
run git push origin "refs/tags/$v"
if [ -n "$ffmain" ]; then
	# No --force: the push itself refuses a non-fast-forward too.
	run git push origin "$sha:refs/heads/main"
	echo "main is at $v ($sha)"
fi
# --ref: a dispatched workflow runs the file on the ref it is started from,
# and the default is main (the last release's release.yml, which may not
# know an rc: v0.26.0-rc.1's first build ran v0.25.0's and refused it).
run gh workflow run release.yml --ref "$branch" -f version="$v"
echo "tagged $v at $sha; release.yml is building the draft (gh run list --workflow release.yml)"
