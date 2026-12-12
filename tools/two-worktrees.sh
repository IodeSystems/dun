#!/usr/bin/env bash
# The D4 guard: two worktrees of this project can run the suite at once and
# both pass (docs/notes/two-worktree-suite-guard.md). make test runs it as
# one of its parallel steps.
#
# It was a Go test in cmd/dun (TestTwoWorktreesRunTheSuiteAtOnceAndBothPass)
# until 2026-12-11; it runs `go test` by its nature, and a test does not
# build binaries (Carl: "We should NOT build binaries in test"), so it is
# this script now, with the same fixture, subset and checks.
#
# The suite is hermetic per worktree (each TestMain moves HOME/DUN_HOME and
# the tool daemons to per-process temp dirs, DUN_REGISTRY=off, every HTTP
# server is httptest), so the property that can break is cross-contamination
# between two independent checkouts of the same commit, not a shared
# database or port.
#
# The repository the two worktrees come from is a FIXTURE: this checkout's
# files (tracked, and untracked but not ignored, so the guard tests the tree
# under test, edits included) copied into a temp dir, git init'd and
# committed there. The real repository is only read (git ls-files,
# GIT_OPTIONAL_LOCKS=0): aw4's sandbox mounts its common gitdir read-only
# (i_1m9b53va88dee2bdmczjms, i_1m9bxn96ackf6m3me1zqs3). .git is never copied:
# in a linked worktree it is a FILE naming the real gitdir (fleet-ops
# 3a32161).
#
# Each worktree runs a bounded subset (./internal/dund/...) and both run AT
# ONCE; both must exit 0, have run internal/dund, and their runs must
# overlap. It checks pass/fail and overlap only, never wall-clock: a
# scheduling-jitter timeout would flake the guard itself. 4m bounds each run.
#
# Skipped when CI is set (two concurrent suite runs do not belong in CI) or
# SHORT=1.
set -uo pipefail

if [ -n "${CI:-}" ] || [ -n "${SHORT:-}" ]; then
	echo "two-worktrees: skipped (${CI:+CI}${SHORT:+SHORT})"
	exit 0
fi

root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/dun-d4-XXXXXX")
repo=$tmp/repo
wt1=$tmp/wt1
wt2=$tmp/wt2

fail() {
	echo "two-worktrees: $*" >&2
	exit 1
}

# The fixture's git: no GIT_* variable from the caller (a hook's GIT_DIR
# would aim git at the real repository), no system or user config (signing,
# hooks, templates), and a fixed identity for the commit.
for v in $(env | sed -n 's/^\(GIT_[A-Za-z0-9_]*\)=.*/\1/p'); do unset "$v"; done
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
export GIT_AUTHOR_NAME=d4 GIT_AUTHOR_EMAIL=d4@localhost GIT_COMMITTER_NAME=d4 GIT_COMMITTER_EMAIL=d4@localhost

cleanup() {
	git -C "$repo" worktree remove --force "$wt1" >/dev/null 2>&1
	git -C "$repo" worktree remove --force "$wt2" >/dev/null 2>&1
	chmod -R u+w "$tmp" 2>/dev/null
	rm -rf "$tmp"
}
trap cleanup EXIT

# The copy of the checkout.
mkdir -p "$repo"
(cd "$root" && GIT_OPTIONAL_LOCKS=0 git ls-files -z --cached --others --exclude-standard) >"$tmp/list" ||
	fail "git ls-files in $root failed"
n=0
while IFS= read -r -d '' rel; do
	case "/$rel/" in */.git/*) continue ;; esac
	src=$root/$rel
	# A path listed but gone (deleted, not yet staged) or a directory (a
	# nested repository) is skipped.
	if [ -L "$src" ] || [ -f "$src" ]; then
		mkdir -p "$repo/$(dirname "$rel")"
		cp -P -p "$src" "$repo/$rel" || fail "copying $rel"
		n=$((n + 1))
	fi
done <"$tmp/list"
[ -f "$repo/go.mod" ] && [ "$n" -ge 100 ] || fail "the copy of the checkout has $n files and go.mod: $(ls "$repo/go.mod" 2>&1)"

git -C "$repo" init -q || fail "git init"
# The fixture is its own repository, not one found above it.
gd=$(git -C "$repo" rev-parse --absolute-git-dir) || fail "git rev-parse in the fixture"
[ "$gd" = "$repo/.git" ] || fail "git in the fixture resolves to $gd, not $repo/.git"
git -C "$repo" add -A || fail "git add"
git -C "$repo" commit -q --no-verify -m "d4 fixture" || fail "git commit"
head=$(git -C "$repo" rev-parse HEAD) || fail "git rev-parse HEAD"

for wt in "$wt1" "$wt2"; do
	git -C "$repo" worktree add -q --detach "$wt" "$head" || fail "git worktree add $wt"
done
# Two trees, not two names for one: a file written in one is not in the
# other, and each names its own gitdir inside the fixture.
echo wt1 >"$wt1/d4-probe"
[ ! -e "$wt2/d4-probe" ] || fail "a file written in $wt1 is visible in $wt2: one tree"
rm -f "$wt1/d4-probe"
for wt in "$wt1" "$wt2"; do
	gd=$(git -C "$wt" rev-parse --absolute-git-dir) || fail "git rev-parse in $wt"
	case "$gd" in "$repo"/*) ;; *) fail "worktree $wt's gitdir $gd is not in the fixture $repo" ;; esac
done

# The bounded subset, in both at once. internal/dund is ~6s wall, touches
# worktree and registry code, and is hermetic. -trimpath: without it a
# package's build is keyed by its directory, and the worktrees are new temp
# dirs every run; trimmed, the two share one build, and the next run finds
# it. -p 4: two suites do not stack 2x the cores.
subset=./internal/dund/...
# timeout(1) bounds the whole run, compile included, where there is one
# (not on a stock Mac: there go test's -timeout bounds the tests).
bound=()
if command -v timeout >/dev/null; then bound=(timeout 4m); fi
run() { # run i dir
	local i=$1 dir=$2
	date +%s >"$tmp/start$i"
	(cd "$dir" && ${bound[@]+"${bound[@]}"} go test -trimpath -p 4 -count=1 -timeout 4m "$subset") >"$tmp/out$i" 2>&1
	echo $? >"$tmp/code$i"
	date +%s >"$tmp/end$i"
}
run 1 "$wt1" &
p1=$!
run 2 "$wt2" &
p2=$!
wait "$p1" "$p2"

status=0
for i in 1 2; do
	code=$(cat "$tmp/code$i")
	if [ "$code" = 124 ]; then
		echo "two-worktrees: worktree $i timed out after 4m:" >&2
		cat "$tmp/out$i" >&2
		status=1
	elif [ "$code" != 0 ]; then
		echo "two-worktrees: worktree $i failed (exit $code):" >&2
		cat "$tmp/out$i" >&2
		status=1
	elif ! grep -q "^ok  	github.com/iodesystems/dun/internal/dund" "$tmp/out$i"; then
		echo "two-worktrees: worktree $i did not run internal/dund:" >&2
		cat "$tmp/out$i" >&2
		status=1
	fi
done
s1=$(cat "$tmp/start1") e1=$(cat "$tmp/end1") s2=$(cat "$tmp/start2") e2=$(cat "$tmp/end2")
# Whole seconds (date +%N is not on a Mac): a run that ends in the second
# the other starts counts as overlapping; each run takes seconds.
if ! [ "$s1" -le "$e2" ] || ! [ "$s2" -le "$e1" ]; then
	echo "two-worktrees: the two suites did not overlap: wt1 $s1..$e1, wt2 $s2..$e2 (s)" >&2
	status=1
fi
[ "$status" = 0 ] && echo "two-worktrees: ok (both worktrees passed $subset at once)"
exit $status
