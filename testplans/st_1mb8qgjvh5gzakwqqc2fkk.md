# Test plan: st_1mb8qgjvh5gzakwqqc2fkk

## Long TMPDIR / GOTMPDIR (nightly condition for HeadlessContinueRefusesALiveSession)

A TMPDIR long enough that a `t.TempDir()` home would push an engine control socket (`<dir>/<pid>.sock`, `maxLinkSock=103` in cmd/dun/enginelink.go) over the limit, while `shortDir` (`os.MkdirTemp("", "hd")`, used for DUN_HOME/HOME/XDG_RUNTIME_DIR in the test) stays under it. The test must pass: the engine must not exit before its first turn ends, and `--continue -p` must still refuse the live session.

```sh produces=out.log inputs=cmd/dun/sessionlock_test.go,cmd/dun/headless_dund_test.go
set -e
set -o pipefail
LONG="/tmp/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
mkdir -p "$LONG"
echo "TMPDIR=$LONG len=${#LONG}  shortDir sock len=$(( ${#LONG} + 1 + 12 + 13 ))  t.TempDir sock len=$(( ${#LONG} + 1 + 43 + 1 + 3 + 13 ))" | tee "$OUT/out.log"
export TMPDIR="$LONG" GOTMPDIR="$LONG"
go test -count=1 -run '^TestHeadlessContinueRefusesALiveSession$' ./cmd/dun/ -v >> "$OUT/out.log" 2>&1
grep -q '^--- PASS: TestHeadlessContinueRefusesALiveSession' "$OUT/out.log"
```

## GOTMPDIR only (mechanism check for HeadlessContinue)

Only `GOTMPDIR` set to the same 67-char path, `TMPDIR` unset. The test's `shortDir`/`t.TempDir` read `$TMPDIR`, not `$GOTMPDIR`, so a pass here shows a long `GOTMPDIR` alone does not reproduce the nightly failure; a long `TMPDIR` does (block 1).

```sh produces=out.log inputs=cmd/dun/sessionlock_test.go,cmd/dun/headless_dund_test.go
set -e
set -o pipefail
# Only GOTMPDIR long, TMPDIR short (/tmp): if the comment's mechanism were
# right, the engine home would follow GOTMPDIR and fail. It does not:
# t.TempDir/shortDir read $TMPDIR only.
LONG="/tmp/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
mkdir -p "$LONG"
export GOTMPDIR="$LONG"
unset TMPDIR
go test -count=1 -run '^TestHeadlessContinueRefusesALiveSession$' ./cmd/dun/ -v > "$OUT/out.log" 2>&1
grep -q '^--- PASS: TestHeadlessContinueRefusesALiveSession' "$OUT/out.log"
```

## TMPDIR base 50 (threshold check for HeadlessContinue)

`TMPDIR=/tmp/` + 50 chars (len 55): `shortDir` home is 55+13=68, `ctl.sock` 68+29=97 <= 104, while a `t.TempDir()` home would be ~110 and fail. Pass here plus fail at base 67 (block 1) brackets the fix: it covers a long TMPDIR up to a 62-char base, not an arbitrarily long one.

```sh produces=out.log inputs=cmd/dun/sessionlock_test.go,cmd/dun/headless_dund_test.go
set -e
set -o pipefail
LONG="/tmp/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
mkdir -p "$LONG"
echo "len=${#LONG} home=$(( ${#LONG} + 13 )) ctl=$(( ${#LONG} + 13 + 30 ))" | tee "$OUT/out.log"
export TMPDIR="$LONG"
unset GOTMPDIR
go test -count=1 -run '^TestHeadlessContinueRefusesALiveSession$' ./cmd/dun/ -v >> "$OUT/out.log" 2>&1
grep -q '^--- PASS: TestHeadlessContinueRefusesALiveSession' "$OUT/out.log"
```
