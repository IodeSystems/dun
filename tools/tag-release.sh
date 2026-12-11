#!/bin/sh
# make tag VERSION=vX.Y.Z: tag HEAD as a release, only once ci.yml has
# passed on it (Carl 2026-12-11: "ci clean => tag => release off of ci
# commit"). HEAD must be pushed to origin/main and the tree clean. Waits
# for a ci run still going; refuses a failed one. Then pushes the tag and
# starts release.yml, which builds the draft from this commit (it checks
# ci again and runs no tests of its own). Signing is make release's.
set -eu
v=${1:?usage: tools/tag-release.sh vX.Y.Z}
echo "$v" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || { echo "not vX.Y.Z: $v" >&2; exit 1; }
[ -z "$(git status --porcelain --untracked-files=no)" ] || { echo "the tree has changes: commit or stash them" >&2; exit 1; }
git fetch -q origin
sha=$(git rev-parse HEAD)
git merge-base --is-ancestor "$sha" origin/main || { echo "$sha is not on origin/main: push it first" >&2; exit 1; }
if git rev-parse -q --verify "refs/tags/$v" >/dev/null; then echo "$v exists already" >&2; exit 1; fi
repo=$(gh repo view --json nameWithOwner --jq .nameWithOwner)
echo "waiting for ci.yml on $sha…"
while :; do
	st=$(gh api "repos/$repo/actions/workflows/ci.yml/runs?head_sha=$sha" --jq '[.workflow_runs[] | {status, conclusion}] | (map(select(.conclusion == "success")) | length) as $ok | (map(select(.status != "completed")) | length) as $going | if $ok > 0 then "success" elif $going > 0 then "running" elif length > 0 then "failed" else "none" end')
	case $st in
	success) break ;;
	failed) echo "ci.yml failed on $sha: fix, push, and tag the commit it passes on" >&2; exit 1 ;;
	none) echo "ci.yml has no run on $sha (was it pushed to main?)" >&2; exit 1 ;;
	esac
	sleep 20
done
echo "ci.yml passed on $sha"
git tag -a "$v" -m "dun $v" "$sha"
git push origin "$v"
gh workflow run release.yml -f version="$v"
echo "tagged $v at $sha; release.yml is building the draft (gh run list --workflow release.yml)"
