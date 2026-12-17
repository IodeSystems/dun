#!/usr/bin/env bash
# tools/unstable-version.sh: dev carries the newest release line.
set -uo pipefail
s=$(dirname "$0")/unstable-version.sh fail=0
check() { got=$("$s" 7 1a2b3c4d "$1" 2>&1); [ "$got" = "$2" ] || { echo "FAIL: [$1] → $got, want $2"; fail=1; }; }
check $'v0.25.0\nv0.24.3' v0.25.1-dev.7.g1a2b3c4
check $'v0.25.0\nv0.26.x\nv0.26.0-rc.1' v0.26.0-dev.7.g1a2b3c4
check $'v0.26.0\nv0.26.x\nv0.25.x\nbeta\nunstable\nv0.26.0-dev.3' v0.26.1-dev.7.g1a2b3c4
check $'v0.26.2\nv0.26.0\nv0.26.1\nv0.26.x' v0.26.3-dev.7.g1a2b3c4
check $'v1.0.x\nv0.30.2' v1.0.0-dev.7.g1a2b3c4
"$s" 7 1a2b3c4 $'beta\nunstable' >/dev/null 2>&1 && { echo "FAIL: no lines accepted"; fail=1; }
"$s" x 1a2b3c4 v0.25.0 >/dev/null 2>&1 && { echo "FAIL: bad run accepted"; fail=1; }
[ $fail = 0 ] && echo "unstable-version-test: ok"
exit $fail
