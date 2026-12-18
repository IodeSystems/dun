#!/usr/bin/env bash
# tools/unstable-version.sh: a dev build is the newest tag plus a dev
# suffix; tools/unstable-version-check.sh: it sorts above every tag.
set -uo pipefail
here=$(dirname "$0")
s=$here/unstable-version.sh c=$here/unstable-version-check.sh fail=0
check() {
	got=$("$s" 7 1a2b3c4d "$1" 2>&1)
	[ "$got" = "$2" ] || { echo "FAIL: [$1] → $got, want $2"; fail=1; return; }
	# What it computes passes the CI check against the same refs.
	"$c" "$got" "$1" >/dev/null 2>&1 || { echo "FAIL: [$1] → $got fails the check"; fail=1; }
}
# After a final: the next patch, -dev.
check $'v0.25.0\nv0.24.3' v0.25.1-dev.7.g1a2b3c4
check $'v0.26.0\nv0.26.x\nv0.25.x\nbeta\nunstable\nbeta-channel\nv0.26.0-dev.3' v0.26.1-dev.7.g1a2b3c4
check $'v0.26.2\nv0.26.0\nv0.26.1\nv0.26.x' v0.26.3-dev.7.g1a2b3c4
check $'v0.26.0\nv0.26.0-rc.1\nv0.26.0-rc.2' v0.26.1-dev.7.g1a2b3c4
# After an rc: the rc plus .dev (rc.2 < rc.2.dev.7 < rc.3).
check $'v0.25.0\nv0.26.x\nv0.26.0-rc.1' v0.26.0-rc.1.dev.7.g1a2b3c4
check $'v0.26.0-rc.2\nv0.26.0-rc.10\nv0.26.0-rc.9\nv0.26.x\nv0.25.1' v0.26.0-rc.10.dev.7.g1a2b3c4
check $'v0.26.0\nv0.26.1-rc.1\nv0.26.x' v0.26.1-rc.1.dev.7.g1a2b3c4
check $'v0.26.0-rc.1\nv0.26.0-rc.1.beta.4\nv0.26.0-beta.3\nv0.27.0-dev.1' v0.26.0-rc.1.dev.7.g1a2b3c4
# A release branch cut above every tag, no rc yet: its .0-dev (below its rc.1).
check $'v0.26.0\nv0.26.x\nv0.27.x' v0.27.0-dev.7.g1a2b3c4
check $'v1.0.x\nv0.30.2' v1.0.0-dev.7.g1a2b3c4
check $'v0.26.0-rc.2\nv0.26.x\nv0.27.x' v0.27.0-dev.7.g1a2b3c4
check $'v0.27.x' v0.27.0-dev.7.g1a2b3c4
"$s" 7 1a2b3c4 $'beta\nunstable' >/dev/null 2>&1 && { echo "FAIL: no lines accepted"; fail=1; }
"$s" x 1a2b3c4 v0.25.0 >/dev/null 2>&1 && { echo "FAIL: bad run accepted"; fail=1; }

# The CI check: semver's order, above the newest tag or a failure.
above() { "$c" "$1" "$2" >/dev/null 2>&1 || { echo "FAIL: check $1 over [$2] failed"; fail=1; }; }
below() { "$c" "$1" "$2" >/dev/null 2>&1 && { echo "FAIL: check $1 over [$2] passed"; fail=1; }; }
above v0.26.0-rc.1.dev.3.g1a2b3c4 v0.26.0-rc.1
above v0.26.0-rc.1.dev.3.g1a2b3c4 $'v0.26.0-rc.1\nv0.25.9\nv0.26.0-beta.900'
below v0.26.0-rc.1.dev.3.g1a2b3c4 $'v0.26.0-rc.1\nv0.26.0-rc.2'
below v0.26.0-rc.9.dev.3.g1a2b3c4 v0.26.0-rc.10
below v0.26.0-rc.2.dev.3.g1a2b3c4 v0.26.0
below v0.26.0-dev.3.g1a2b3c4 v0.26.0-rc.1 # today's old rule's result
below v0.26.0-dev.3.g1a2b3c4 v0.26.0
above v0.26.1-dev.3.g1a2b3c4 $'v0.26.0\nv0.26.0-rc.4'
below v0.26.1-dev.3.g1a2b3c4 v0.26.1-rc.1
above v0.27.0-dev.3.g1a2b3c4 $'v0.26.3\nv0.26.4-rc.1'
above v0.10.0-dev.3.g1a2b3c4 v0.9.0 # numbers as numbers
below v0.9.1-dev.3.g1a2b3c4 v0.10.0
above v0.26.0-rc.1.dev.3.g1a2b3c4 $'beta\nunstable\nbeta-channel\nv0.26.x'
# Not an unstable build's version: refused whatever the tags.
for v in v0.26.0 v0.26.0-rc.2 v0.26.1-beta.3.g1a2b3c4 v0.26.0-rc.2.dev.0.g1a2b3c4 v0.26.0-rc.2.dev.3 dev; do
	"$c" "$v" v0.1.0 >/dev/null 2>&1 && { echo "FAIL: check accepted $v"; fail=1; }
done
[ $fail = 0 ] && echo "unstable-version-test: ok"
exit $fail
