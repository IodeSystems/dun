#!/usr/bin/env bash
# dun's smoke: what a commit must pass before it goes to review or to dev
# (Carl 2026-12-28: "a bit of smoke tests for commits, ci tests for
# releases, and periodic sim tests for ideas, coverage, perf and
# confirming"; docs/notes/test-times.md "Three tiers"). aw4 runs it in the
# dev's worktree, a person can too, and ci.yml runs it on every push to dev.
# Non-zero sends the work back with this output.
#
#   gofmt          the changed .go files: rewritten here (commit them with
#                  the change); on CI (CI set) a file gofmt would change fails
#   build, vet,    side by side (tools/parallel.sh): go build ./...; go vet
#   go tests       of the packages a .go file changed in (an importer's vet
#                  is CI's: build already type-checks it); and
#                  SMOKE=1 tools/test-changed.sh: the changed packages under
#                  -short (no importers) and -vet=off (the go vet beside
#                  it vets the same packages; go test's own vet of
#                  harness's test binary was an 8.6 s step at load 210),
#                  the packages whose tests read a changed file by its
#                  path, the tree checks (statelint, fmtcheck, testlint,
#                  composition, srclint, graphview) on any Go change,
#                  graphview and tools/ux on a desk/, docs/graphs/ or ux/
#                  change, then the tests the change adds or edits, once
#                  without -short, and the 5 slowest packages and tests
#   desk           on a desk/ change: tsc -b, and vitest on the changed files
#                  and what imports them (vitest related), with the tests
#                  that read the whole tree (a readdirSync: csslint's
#                  ratchets, net's bare fetches, gql's generated code)
#                  always, and those that name a changed .css, .svg or
#                  public/ file by its name; all of vitest when a file that
#                  is not a source file changed
#
# The budget: SMOKE_BUDGET seconds (120) for the whole run, on this box
# under load. It is reported with each step's time and the load average,
# never enforced: a busy box is slow, not failed (test-times.md "Busy boxes
# are allowed to be sluggish"). Over it, the line says so and names the
# slowest step.
#
# BASE (default origin/dev, fetched first) is what "changed" is measured
# against (docs/decisions.md "Branches"); ci.yml sets it to the push's
# previous commit. The full suite is not here: it is CI's on a release
# branch (ci.yml), and the nightly's on dev (nightly.yml).
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
if [ -z "${BASE:-}" ]; then
	base=origin/dev
	git fetch -q origin dev 2>/dev/null || true
else
	base=$BASE
fi
mb=$(git merge-base HEAD "$base") || { echo "pre-commit: no merge base of HEAD and $base (a shallow clone? fetch the history)" >&2; exit 1; }
budget=${SMOKE_BUDGET:-120}
load_start=$(cut -d' ' -f1-3 /proc/loadavg 2>/dev/null || echo "?")
t0=$(date +%s)

# Changed files: committed since the base, plus the working tree's.
changed=$( { git diff --name-only "$mb" HEAD; git diff --name-only HEAD; git ls-files --others --exclude-standard; } | sort -u)
gofiles=$(grep -E '\.go$' <<<"$changed" | while read -r f; do [ -f "$f" ] && echo "$f"; done || true)
deskfiles=$(grep -E '^desk/' <<<"$changed" || true)

times=()
slowest="" slowest_s=-1
# step NAME CMD...: run CMD, keep its time for the report.
step() {
	local name=$1 s rc=0
	shift
	echo "== $name"
	s=$(date +%s)
	"$@" || rc=$?
	s=$(($(date +%s) - s))
	times+=("$name ${s}s")
	if [ "$s" -gt "$slowest_s" ]; then slowest=$name slowest_s=$s; fi
	return $rc
}

gofmt_check() {
	if [ -n "${CI:-}" ]; then
		local bad
		bad=$(gofmt -l $gofiles)
		[ -z "$bad" ] || { echo "gofmt would change:"; echo "$bad"; return 1; }
	else
		gofmt -w $gofiles
	fi
}

# desk_check: tsc, then vitest on what the change reaches. vitest related
# follows imports from source files; a test that reads files by path is
# not reached that way, so the tree's readers (a readdirSync) always run,
# and a changed .css, .svg or public/ file runs the tests that name it. A
# changed config, lockfile or deleted file runs it all.
desk_check() {
	(
		cd desk
		[ -d node_modules ] || pnpm install --frozen-lockfile
		npx tsc -b
		local src=() all=0 f t
		local tests
		tests=$(grep -rlE --include='*.test.ts' --include='*.test.tsx' 'readdirSync' src || true)
		while IFS= read -r f; do
			f=${f#desk/}
			case "$f" in
			src/*.ts | src/*.tsx) if [ -f "$f" ]; then src+=("$f"); else all=1; fi ;;
			src/*.css | src/*.svg | public/* | index.html)
				[ -f "$f" ] || { all=1; continue; }
				tests+=$'\n'$(grep -rlF --include='*.test.ts' --include='*.test.tsx' "${f##*/}" src || true)
				;;
			*) all=1 ;;
			esac
		done <<<"$deskfiles"
		while IFS= read -r t; do [ -z "$t" ] || src+=("$t"); done < <(sort -u <<<"$tests")
		if [ "$all" = 1 ]; then
			TZ=UTC npx vitest run
		else
			TZ=UTC npx vitest related --run --passWithNoTests "${src[@]}"
		fi
	)
}

report() {
	local wall=$(($(date +%s) - t0))
	echo "smoke: ${wall}s (budget ${budget}s; load ${load_start} -> $(cut -d' ' -f1-3 /proc/loadavg 2>/dev/null || echo "?"))"
	printf '  %s\n' "${times[@]}"
	if [ "$wall" -gt "$budget" ]; then
		echo "smoke: over its ${budget}s budget; the slowest step: $slowest (${slowest_s}s)"
	fi
}
trap report EXIT

# The packages a .go file changed in, of this module (the recorder's are
# its own module: test-changed vets them).
vetpkgs=""
if [ -n "$gofiles" ]; then
	dirs=$(grep -vE '^tools/(ttyrec|ttydrive)/' <<<"$gofiles" | sed 's|/[^/]*$||; t; s|.*|.|' | sort -u | sed 's|^|./|; s|^\./\.$|.|')
	[ -z "$dirs" ] || vetpkgs=$(GOWORK=off go list -e -f '{{if and (not .Error) (or .GoFiles .TestGoFiles .XTestGoFiles)}}{{.ImportPath}}{{end}}' $dirs 2>/dev/null | tr '\n' ' ')
fi

[ -z "$gofiles" ] || step gofmt gofmt_check
step "build, vet, go tests" tools/parallel.sh 'GOWORK=off go build ./...' \
	${vetpkgs:+"GOWORK=off go vet $vetpkgs"} \
	"SMOKE=1 BASE=$base tools/test-changed.sh -vet=off"
[ -z "$deskfiles" ] || step desk desk_check
echo "pre-commit: ok"
