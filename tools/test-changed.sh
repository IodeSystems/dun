#!/usr/bin/env bash
# make test-changed: test the packages a change touches, not the whole module.
#
# A package is picked when a file changed in its directory (or below it, in a
# directory with no Go package of its own: testdata/, embedded files), or when
# it imports such a package, directly or not, in its code or its tests. A
# change to go.mod or go.sum picks every package. "Changed" is everything that
# differs from the merge base with $BASE (default origin/dev: development
# lands on dev, docs/decisions.md "Branches: dev, vN.x release branches, RC
# tags"; on a release branch BASE=origin/vN.x): commits, staged and
# unstaged edits, and untracked files.
#
# The flags are make test's: none. Extra arguments go to go test
# (tools/test-changed.sh -run TestFoo -v); LIST=1 prints the packages and
# runs nothing.
#
# Then the tests the change adds or edits (a top-level Test func in a changed
# _test.go file whose lines the diff touches, or any in a new file) run again
# with -count=$REPEAT (default 5; REPEAT=0 skips it): a flake is met here,
# before dev, and not on CI's run of the tagged commit, the last check now
# that the local gate does not run the whole suite (docs/notes/test-times.md).
#
# SMOKE=1 is the commit's smoke (bin/pre-commit.sh, Carl 2026-12-28: "a bit
# of smoke tests for commits"; docs/notes/test-times.md "Three tiers"): the
# packages a file changed in, not their importers, under -short, through
# tools/gotest.sh (its shards and its time report); then the tests the change
# adds or edits, without -short, -count=$REPEAT (default 1 here): a slow
# test of your own runs at commit, the -count=5 flake hunt is this script's
# without SMOKE and the nightly's. A change under desk/, docs/graphs/ or ux/
# picks tools/graphview and tools/ux in either mode.
set -euo pipefail

# A stale FMTCHECK_FILES from the caller's environment must not scope
# (or empty) this run's fmtcheck: it is set below from $changed only.
unset FMTCHECK_FILES

cd "$(git rev-parse --show-toplevel)"
BASE="${BASE:-origin/dev}"
base=$(git merge-base "$BASE" HEAD)

changed=$({
	git diff --name-only "$base"
	git ls-files --others --exclude-standard
} | sort -u)

if [ -z "$changed" ]; then
	echo "test-changed: nothing differs from $BASE"
	exit 0
fi

# The module path from go.mod, not `go list -m`: under a go.work (GOWORK set,
# or one above the repo) `go list -m` prints every module in the workspace, one
# per line, and no package matched that multi-line "module", so the script
# reported "no Go package changed" and exited 0 (i_1m8amyr4edkcp5z1n66534,
# 2026-12-07).
mod=$(go mod edit -json | sed -n 's/^[[:space:]]*"Path": "\(.*\)"$/\1/p' | head -n1)
if [ -z "$mod" ]; then
	echo "test-changed: no module path in go.mod" >&2
	exit 1
fi
# A go.work that does not use this module (GOWORK pointing at another tree)
# makes every `go list ./...` here fail: test the module on its own.
if [ -n "$(go env GOWORK)" ] && ! go list -m 2>/dev/null | grep -qxF "$mod"; then
	echo "test-changed: $(go env GOWORK) does not use $mod; running with GOWORK=off"
	export GOWORK=off
fi
# The go list runs are captured first, so a failure stops the script (set -e)
# instead of reading as "no package" from inside a process substitution.
listed=$(go list -f '{{.Dir}}' ./...)
# Every package dir of the main module, relative to the root ("." for the root).
mapfile -t dirs < <(sed "s|^$PWD/\{0,1\}||; s|^$|.|" <<<"$listed")
declare -A isdir=()
for d in "${dirs[@]}"; do isdir[$d]=1; done

all=0
other=() # the other modules in this tree (tools/ttyrec, tools/ttydrive)
declare -A hit=()
while IFS= read -r f; do
	case "$f" in
	go.mod | go.sum) all=1 ;;
	tools/ttyrec/* | tools/ttydrive/*)
		m=${f#tools/}; m=tools/${m%%/*}; other+=("$m") ;;
	*)
		# Parent dirs by expansion, not $(dirname): one subprocess per file
		# took over half an hour on 54k untracked files (a removed tree's
		# leftovers, 2026-12-13).
		d=${f%/*}; [ "$d" = "$f" ] && d=.
		while [ "$d" != "." ] && [ -z "${isdir[$d]:-}" ]; do
			case "$d" in */*) d=${d%/*} ;; *) d=. ;; esac
		done
		[ -n "${isdir[$d]:-}" ] || continue # no package at or above it
		if [ "$d" = "." ]; then hit[$mod]=1; else hit[$mod/$d]=1; fi ;;
	esac
done <<<"$changed"

# The graph pages and the walks read desk/, docs/graphs/ and ux/ as data.
if grep -qE '^(desk|docs/graphs|ux)/' <<<"$changed"; then
	hit[$mod/tools/graphview]=1
	for d in "${dirs[@]}"; do
		case "$d" in tools/ux | tools/ux/*) hit[$mod/$d]=1 ;; esac
	done
fi

smoke=${SMOKE:-}
pkgs=()
if [ "$all" = 1 ]; then
	pkgs=(./...)
elif [ -n "$smoke" ]; then
	pkgs=("${!hit[@]}")
elif [ "${#hit[@]}" -gt 0 ]; then
	# -test lists each package's test variants, whose Deps hold what its tests
	# import too. "p [p.test]", "p_test [p.test]" (the external tests) and
	# "p.test" all name p.
	declare -A pick=()
	deplist=$(go list -test -f '{{.ImportPath}}	{{join .Deps " "}}' ./...)
	while read -r p deps; do
		p=${p%.test}; p=${p%_test}
		[ -n "${pick[$p]:-}" ] && continue
		for q in $p $deps; do
			q=${q%% *}
			if [ -n "${hit[$q]:-}" ]; then pick[$p]=1; break; fi
		done
	done < <(sed 's/ \[[^]]*\]//; s/	/ /' <<<"$deplist")
	for p in "${!pick[@]}"; do
		case "$p" in "$mod" | "$mod"/*) pkgs+=("$p") ;; esac
	done
fi

# tools/statelint, tools/fmtcheck, tools/testlint and internal/composition
# read the module as source and import none of it, so no change picks them:
# run them whenever a Go file changed (each takes a few seconds at most).
# Without composition here the isolation-profiles merge broke
# TestCompositionCoverage unseen (2026-12-16); without fmtcheck a gate that
# only vets let a file with no trailing newline through
# (i_1ma3dat736hw04ttedvbk4); testlint keeps sleeps and builds out of tests.
if [ "$all" = 0 ] && grep -q '\.go$' <<<"$changed"; then
	for w in tools/statelint tools/fmtcheck tools/testlint internal/composition; do
		case " ${pkgs[*]:-} " in *" $mod/$w "*) ;; *) pkgs+=("$mod/$w") ;; esac
	done
fi

status=0
# make tag's and make rc-branch's checks are a shell test of their own.
if grep -qE '^tools/(tag-release|tag-release-test|rc-branch)\.sh$' <<<"$changed"; then
	echo "test-changed: tools/tag-release-test.sh"
	[ -n "${LIST:-}" ] || tools/tag-release-test.sh || status=$?
	shellonly=1
fi
# make release's publishing (the beta channel's upload), with a fake gh.
if grep -qE '^tools/(sign-release|sign-release-test)\.sh$' <<<"$changed"; then
	echo "test-changed: tools/sign-release-test.sh"
	[ -n "${LIST:-}" ] || tools/sign-release-test.sh || status=$?
	shellonly=1
fi
# ci.yml's unstable publishing (both tags), with a fake gh.
if grep -qE '^tools/(unstable-version|unstable-version-test)\.sh$' <<<"$changed"; then
	echo "test-changed: tools/unstable-version-test.sh"
	[ -n "${LIST:-}" ] || tools/unstable-version-test.sh || status=$?
fi
if grep -qE '^tools/(publish-unstable|publish-unstable-test)\.sh$' <<<"$changed"; then
	echo "test-changed: tools/publish-unstable-test.sh"
	[ -n "${LIST:-}" ] || tools/publish-unstable-test.sh || status=$?
	shellonly=1
fi
# Scope tools/fmtcheck to the change: the .go files in $changed that
# still exist on disk (deleted files are not checkable, and fmtcheck
# skips missing entries anyway). Only fmtcheck reads FMTCHECK_FILES;
# other packages ignore it. Set it before the go test runs below so
# the repeated changed-tests run is scoped the same way.
changed_go=()
while IFS= read -r f; do
	case "$f" in
	*.go) [ -f "$f" ] && changed_go+=("$f") ;;
	esac
done <<<"$changed"
if [ "${#changed_go[@]}" -gt 0 ]; then
	export FMTCHECK_FILES="$(printf '%s\n' "${changed_go[@]}")"
fi
if [ "${#pkgs[@]}" -gt 0 ]; then
	mapfile -t pkgs < <(printf '%s\n' "${pkgs[@]}" | sort)
	echo "test-changed: ${#pkgs[@]} package(s) vs $BASE"
	printf '  %s\n' "${pkgs[@]#"$mod"/}"
	if [ -n "${LIST:-}" ]; then
		:
	elif [ -n "$smoke" ]; then
		PKGS="${pkgs[*]}" tools/gotest.sh -short "$@" || status=$?
	else
		go test "$@" "${pkgs[@]}" || status=$?
	fi
fi
for m in $(printf '%s\n' "${other[@]}" | sort -u); do
	echo "test-changed: $m (its own module)"
	[ -n "${LIST:-}" ] || (cd "$m" && go vet ./... && go test ${smoke:+-short} "$@" ./...) || status=$?
done
# changedTests FILE: the top-level Test funcs of FILE whose lines differ
# from $base (all of them in a file git does not have at $base).
changedTests() {
	local f=$1 ranges
	if git cat-file -e "$base:$f" 2>/dev/null; then
		ranges=$(git diff -U0 "$base" -- "$f" | sed -n 's/^@@ -[0-9,]* +\([0-9]*\)\(,\([0-9]*\)\)\{0,1\} @@.*/\1 \3/p')
	else
		ranges="1 1000000"
	fi
	[ -n "$ranges" ] || return 0
	awk -v ranges="$ranges" '
		BEGIN { n = split(ranges, r, "\n"); for (i = 1; i <= n; i++) { split(r[i], a, " "); lo[i] = a[1]; hi[i] = a[1] + (a[2] == "" ? 1 : a[2]) - 1; if (a[2] == "0") hi[i] = lo[i] } }
		/^func Test[A-Za-z0-9_]*\(/ { name = $2; sub(/\(.*/, "", name); start = NR }
		/^}/ && name != "" { for (i = 1; i <= n; i++) if (lo[i] <= NR && hi[i] >= start) { print name; break } name = "" }
	' "$f"
}
repeat=${REPEAT:-$([ -n "$smoke" ] && echo 1 || echo 5)}
if [ -z "${LIST:-}" ] && [ "$repeat" != 0 ]; then
	declare -A rerun=()
	while IFS= read -r f; do
		case "$f" in *_test.go) ;; *) continue ;; esac
		[ -f "$f" ] || continue
		case "$f" in tools/ttyrec/* | tools/ttydrive/*) continue ;; esac
		names=$(changedTests "$f" | sort -u | paste -sd'|' -)
		[ -n "$names" ] || continue
		d=./$(dirname "$f")
		rerun[$d]=${rerun[$d]:+${rerun[$d]}|}$names
	done <<<"$changed"
	for d in $(printf '%s\n' "${!rerun[@]}" | sort); do
		echo "test-changed: $d, the new or changed tests -count=$repeat: ${rerun[$d]}"
		go test "$@" -count="$repeat" -run "^(${rerun[$d]})\$" "$d" || status=$?
	done
fi
if [ "${#pkgs[@]}" -eq 0 ] && [ "${#other[@]}" -eq 0 ] && [ -z "${shellonly:-}" ]; then
	# A gate that runs nothing reads as green. With a .go file in the diff,
	# picking no package is the script's bug, not a pass
	# (i_1m8amyr4edkcp5z1n66534, 2026-12-07).
	if grep -q '\.go$' <<<"$changed"; then
		echo "test-changed: Go files differ from $BASE but no package was picked (module $mod); run make test-pkg" >&2
		exit 1
	fi
	echo "test-changed: no Go package changed vs $BASE"
fi
exit $status
