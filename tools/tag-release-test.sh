#!/usr/bin/env bash
# The checks of tools/tag-release.sh (make tag) and tools/rc-branch.sh
# (make rc-branch), in a throwaway repository with a bare origin, under
# DRY_RUN=1: nothing is tagged, pushed or started, and ci.yml's answer is
# CI_STATUS. make test runs it. The branch model: docs/decisions.md
# "Branches: dev, vN.x release branches, RC tags".
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tag=$here/tag-release.sh
rcb=$here/rc-branch.sh
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t
export DRY_RUN=1
g() { git -C "$t/w" "$@"; }
fail=0
# expect OK|NO NEEDLE CMD...: the command passes (OK) or fails (NO), and its
# output says NEEDLE.
expect() {
	local want=$1 needle=$2 out rc=0
	shift 2
	out=$(cd "$t/w" && "$@" 2>&1) || rc=$?
	if { [ "$want" = OK ] && [ $rc -ne 0 ]; } || { [ "$want" = NO ] && [ $rc -eq 0 ]; } || ! grep -qF -- "$needle" <<<"$out"; then
		echo "FAIL: $* (want $want, \"$needle\"; exit $rc):"; sed 's/^/  /' <<<"$out"; fail=1
	fi
}

git init -q --bare -b main "$t/origin.git"
git clone -q "$t/origin.git" "$t/w" 2>/dev/null
g commit -q --allow-empty -m v0.25.0
g tag -a v0.25.0 -m v0.25.0
g push -q origin main v0.25.0
g branch -q v0.25.x && g push -q origin v0.25.x
g checkout -q -b dev && g commit -q --allow-empty -m feature && g push -q origin dev

# rc-branch: cut from origin/dev.
expect OK "dry run: git push origin $(g rev-parse origin/dev):refs/heads/v0.26.x" "$rcb" v0.26
expect NO "not vMAJOR.MINOR" "$rcb" v0.26.0
expect NO "exists already" "$rcb" v0.25
g branch -q v0.26.x origin/dev && g push -q origin v0.26.x

expect NO "not vX.Y.Z-rc.N or vX.Y.Z" "$tag" v0.26.0-beta.1
expect NO "not vX.Y.Z-rc.N or vX.Y.Z" "$tag" v0.26
expect NO "HEAD is on dev" env CI_STATUS=success "$tag" v0.26.0-rc.1
g checkout -q v0.25.x
expect NO "is tagged on v0.26.x" env CI_STATUS=success "$tag" v0.26.0-rc.1
g checkout -q v0.26.x
expect NO "ci.yml failed" env CI_STATUS=failed "$tag" v0.26.0-rc.1
expect NO "no full run" env CI_STATUS=none "$tag" v0.26.0-rc.1
expect NO "is running" env CI_STATUS=running "$tag" v0.26.0-rc.1
# A dev push's run is the smoke: its pass is not the full suite's.
smoke='{"event":"push","head_branch":"dev","status":"completed","conclusion":"success"}'
expect NO "no full run" env CI_RUNS="{\"workflow_runs\":[$smoke]}" "$tag" v0.26.0-rc.1
expect NO "is running" env CI_RUNS="{\"workflow_runs\":[$smoke,{\"event\":\"push\",\"head_branch\":\"v0.26.x\",\"status\":\"in_progress\",\"conclusion\":null}]}" "$tag" v0.26.0-rc.1
expect NO "ci.yml failed" env CI_RUNS="{\"workflow_runs\":[$smoke,{\"event\":\"push\",\"head_branch\":\"v0.26.x\",\"status\":\"completed\",\"conclusion\":\"failure\"}]}" "$tag" v0.26.0-rc.1
expect OK "ci.yml passed" env CI_RUNS="{\"workflow_runs\":[{\"event\":\"workflow_dispatch\",\"head_branch\":\"v0.26.x\",\"status\":\"completed\",\"conclusion\":\"success\"}]}" "$tag" v0.26.0-rc.1
expect NO "carries no rc" env CI_STATUS=success "$tag" v0.26.0
out=$(cd "$t/w" && CI_STATUS=success "$tag" v0.26.0-rc.1 2>&1)
grep -qF "dry run: git push origin refs/tags/v0.26.0-rc.1" <<<"$out" || { echo "FAIL: rc tag: $out"; fail=1; }
grep -qF "dry run: gh workflow run release.yml --ref v0.26.x -f version=v0.26.0-rc.1" <<<"$out" || { echo "FAIL: rc release.yml: $out"; fail=1; }
! grep -q ":refs/heads/main" <<<"$out" || { echo "FAIL: an rc moved main: $out"; fail=1; }

# A commit not pushed, and a dirty tree.
g commit -q --allow-empty -m fix
expect NO "is not on origin/v0.26.x" env CI_STATUS=success "$tag" v0.26.0-rc.1
g reset -q --hard HEAD~1
echo x >"$t/w/f" && g add f
expect NO "the tree has changes" env CI_STATUS=success "$tag" v0.26.0-rc.1
g reset -q --hard

# The rc held up: the final goes on its commit, and main moves to it.
g tag -a v0.26.0-rc.1 -m rc && g push -q origin v0.26.0-rc.1
expect NO "exists already" env CI_STATUS=success "$tag" v0.26.0-rc.1
out=$(cd "$t/w" && CI_STATUS=success "$tag" v0.26.0 2>&1) || { echo "FAIL: final: $out"; fail=1; }
grep -qF "v0.26.0 goes on v0.26.0-rc.1's commit" <<<"$out" || { echo "FAIL: final names its rc: $out"; fail=1; }
grep -qF "dry run: git push origin $(g rev-parse HEAD):refs/heads/main" <<<"$out" || { echo "FAIL: final does not move main: $out"; fail=1; }
# A fix after the rc: the new commit carries no rc.
g commit -q --allow-empty -m fix2 && g push -q origin v0.26.x
expect NO "carries no rc of v0.26.0" env CI_STATUS=success "$tag" v0.26.0
expect OK "dry run: git push origin refs/tags/v0.26.0-rc.2" env CI_STATUS=success "$tag" v0.26.0-rc.2
g tag -a v0.26.0-rc.2 -m rc && g push -q origin v0.26.0-rc.2
# main has a commit the release branch has not: no fast-forward, no tag.
g checkout -q main && g commit -q --allow-empty -m stray && g push -q origin main && g checkout -q v0.26.x
expect NO "main cannot fast-forward" env CI_STATUS=success "$tag" v0.26.0
g push -q -f origin v0.25.0^{commit}:refs/heads/main && g fetch -q origin
expect OK "refs/heads/main" env CI_STATUS=success "$tag" v0.26.0
g tag -a v0.26.0 -m final && g push -q origin v0.26.0
expect NO "is released already" env CI_STATUS=success "$tag" v0.26.0-rc.3

# A patch to the older line: tagged on v0.25.x, main stays at v0.26.0.
g checkout -q v0.25.x && g commit -q --allow-empty -m patch && g push -q origin v0.25.x
g tag -a v0.25.1-rc.1 -m rc && g push -q origin v0.25.1-rc.1
expect OK "main stays" env CI_STATUS=success "$tag" v0.25.1
out=$(cd "$t/w" && CI_STATUS=success "$tag" v0.25.1 2>&1)
! grep -q ":refs/heads/main" <<<"$out" || { echo "FAIL: a patch to an older line moved main: $out"; fail=1; }

# CI_STATUS is a dry run's only.
# gh is a stub that fails, so the real check refuses before anything is tagged.
mkdir "$t/bin" && printf '#!/bin/sh\necho "gh stub: $*" >&2\nexit 1\n' >"$t/bin/gh" && chmod +x "$t/bin/gh"
expect NO "gh stub" env DRY_RUN= CI_STATUS=success PATH="$t/bin:$PATH" "$tag" v0.25.1
[ "$(git -C "$t/origin.git" tag -l v0.25.1)" = "" ] || { echo "FAIL: CI_STATUS outside a dry run tagged"; fail=1; }

[ $fail = 0 ] && echo "tag-release-test: ok"
exit $fail
