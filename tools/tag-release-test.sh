#!/usr/bin/env bash
# The checks of tools/tag-release.sh (make tag) and tools/rc-branch.sh
# (make rc-branch), in a throwaway repository with a bare origin, under
# DRY_RUN=1: nothing is tagged, pushed or started, and ci.yml's answer is
# CI_STATUS; gh is a stand-in serving fake rc releases, so a final's route
# (tools/release-route.sh: promote, or build an rc from before increment 1)
# is checked without GitHub. make test runs it. The branch model: docs/decisions.md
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

# gh, a stand-in on PATH for the whole run (nothing reaches GitHub): the
# releases are folders in $GH_RELEASES/<tag> (a file "draft" marks a draft);
# release view says isDraft, release download copies the patterns asked.
# Anything else fails, saying "gh stub".
mkdir "$t/bin" "$t/releases"
cat >"$t/bin/gh" <<'EOF2'
#!/usr/bin/env bash
case "$1 $2" in
"release view")
	d=$GH_RELEASES/$3; [ -d "$d" ] || { echo "release not found" >&2; exit 1; }
	if [ -f "$d/draft" ]; then echo true; else echo false; fi ;;
"release download")
	src=$GH_RELEASES/$3 dir=. pats=(); shift 3
	while [ $# -gt 0 ]; do case "$1" in -D) dir=$2; shift ;; --pattern) pats+=("$2"); shift ;; esac; shift; done
	[ -d "$src" ] || exit 1
	mkdir -p "$dir"; n=0
	for p in "${pats[@]}"; do [ -f "$src/$p" ] && cp "$src/$p" "$dir/" && n=$((n + 1)); done
	[ $n -gt 0 ] ;;
*) echo "gh stub: $*" >&2; exit 1 ;;
esac
EOF2
chmod +x "$t/bin/gh"
export PATH="$t/bin:$PATH" GH_RELEASES="$t/releases"
# rcrel TAG COMMIT [draft|nosig]: TAG's release, signed and published; its
# manifest names COMMIT for dun and dun-acp ("" names none: built before
# increment 1).
rcrel() {
	local d=$t/releases/$1
	rm -rf "$d" && mkdir -p "$d"
	if [ -n "$2" ]; then
		printf '{"version":"%s","artifacts":{"dun":{"version":"%s","commit":"%s"},"dun-acp":{"version":"%s","commit":"%s"}}}\n' "$1" "$1" "$2" "$1" "$2" >"$d/dun-manifest.json"
	else
		printf '{"version":"%s","artifacts":{"dun":{"version":"%s"},"dun-acp":{"version":"%s"}}}\n' "$1" "$1" "$1" >"$d/dun-manifest.json"
	fi
	echo sig >"$d/dun-manifest.json.minisig"
	case ${3:-} in draft) touch "$d/draft" ;; nosig) rm "$d/dun-manifest.json.minisig" ;; esac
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
# Its release first: none, a draft, no signature, or another commit's
# builds refuse the final before anything is tagged.
expect NO "no published release v0.26.0-rc.1 (a draft, or missing)" env CI_STATUS=success "$tag" v0.26.0
rcrel v0.26.0-rc.1 "$(g rev-parse HEAD)" draft
expect NO "v0.26.0-rc.1 is a draft" env CI_STATUS=success "$tag" v0.26.0
rcrel v0.26.0-rc.1 "$(g rev-parse HEAD)" nosig
expect NO "has no dun-manifest.json and .minisig" env CI_STATUS=success "$tag" v0.26.0
rcrel v0.26.0-rc.1 "$(g rev-parse HEAD~1)"
expect NO "not $(g rev-parse HEAD)" env CI_STATUS=success "$tag" v0.26.0
# The way back (release.yml's how=build): built, nothing of the rc read.
out=$(cd "$t/w" && "$here/release-route.sh" v0.26.0 "$(g rev-parse HEAD)" build 2>&1) || { echo "FAIL: how=build: $out"; fail=1; }
grep -qx "how=build" <<<"$out" && grep -qx "build=v0.26.0" <<<"$out" || { echo "FAIL: how=build does not build: $out"; fail=1; }
expect NO "how is auto or build" "$here/release-route.sh" v0.26.0 "$(g rev-parse HEAD)" fast
# Built before increment 1 (no commit in its manifest): the final is built.
rcrel v0.26.0-rc.1 ""
expect OK "release.yml builds v0.26.0 from source" env CI_STATUS=success "$tag" v0.26.0
# Built since: the final promotes the rc's bytes.
rcrel v0.26.0-rc.1 "$(g rev-parse HEAD)"
out=$(cd "$t/w" && CI_STATUS=success "$tag" v0.26.0 2>&1) || { echo "FAIL: final: $out"; fail=1; }
grep -qF "v0.26.0 goes on v0.26.0-rc.1's commit" <<<"$out" || { echo "FAIL: final names its rc: $out"; fail=1; }
grep -qF "release.yml promotes v0.26.0-rc.1" <<<"$out" || { echo "FAIL: final does not promote: $out"; fail=1; }
grep -qF "dry run: gh workflow run release.yml --ref v0.26.x -f version=v0.26.0" <<<"$out" || { echo "FAIL: final release.yml: $out"; fail=1; }
grep -qF "dry run: git push origin $(g rev-parse HEAD):refs/heads/main" <<<"$out" || { echo "FAIL: final does not move main: $out"; fail=1; }
# A fix after the rc: the new commit carries no rc.
g commit -q --allow-empty -m fix2 && g push -q origin v0.26.x
expect NO "carries no rc of v0.26.0" env CI_STATUS=success "$tag" v0.26.0
expect OK "dry run: git push origin refs/tags/v0.26.0-rc.2" env CI_STATUS=success "$tag" v0.26.0-rc.2
g tag -a v0.26.0-rc.2 -m rc && g push -q origin v0.26.0-rc.2
rcrel v0.26.0-rc.2 "$(g rev-parse HEAD)"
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
rcrel v0.25.1-rc.1 "$(g rev-parse HEAD)"
expect OK "main stays" env CI_STATUS=success "$tag" v0.25.1
out=$(cd "$t/w" && CI_STATUS=success "$tag" v0.25.1 2>&1)
! grep -q ":refs/heads/main" <<<"$out" || { echo "FAIL: a patch to an older line moved main: $out"; fail=1; }

# CI_STATUS is a dry run's only.
# gh's stub answers no CI question, so the real check refuses before anything is tagged.
expect NO "gh stub" env DRY_RUN= CI_STATUS=success "$tag" v0.25.1
[ "$(git -C "$t/origin.git" tag -l v0.25.1)" = "" ] || { echo "FAIL: CI_STATUS outside a dry run tagged"; fail=1; }

[ $fail = 0 ] && echo "tag-release-test: ok"
exit $fail
