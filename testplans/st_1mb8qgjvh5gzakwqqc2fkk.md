# Test plan: st_1mb8qgjvh5gzakwqqc2fkk

## Long TMPDIR / GOTMPDIR (residual gap at base 67 for HeadlessContinueRefusesALiveSession)

`TMPDIR=/tmp/` + 62 chars (len 67), `GOTMPDIR` the same. `shortDir`
(`os.MkdirTemp("", "hd")`, used for DUN_HOME/HOME/XDG_RUNTIME_DIR in
the test) makes home 67+13=80 chars, so `ctl.sock` is 80+29=109 bytes:
over `maxLinkSock=103` in cmd/dun/enginelink.go (reported by
`ctl.Listen` as over `MaxSockPath=104`). The engine ends before the
turn's end. This block passes only if the test FAILS with that stderr:
a green block proves the residual gap. A fix that makes the engine
home independent of `TMPDIR` turns this block red.

```sh produces=out.log inputs=cmd/dun/sessionlock_test.go,cmd/dun/headless_dund_test.go
set -e
set -o pipefail
LONG="/tmp/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
mkdir -p "$LONG"
echo "TMPDIR=$LONG len=${#LONG} home=$(( ${#LONG} + 13 )) ctl=$(( ${#LONG} + 13 + 29 ))" | tee "$OUT/out.log"
export TMPDIR="$LONG" GOTMPDIR="$LONG"
if go test -count=1 -run '^TestHeadlessContinueRefusesALiveSession$' ./cmd/dun/ -v >> "$OUT/out.log" 2>&1; then
  echo "expected the test to fail at TMPDIR len ${#LONG}, got PASS" | tee -a "$OUT/out.log"
  exit 1
fi
grep -q '^--- FAIL: TestHeadlessContinueRefusesALiveSession' "$OUT/out.log"
grep -q 'the engine ended before the turn' "$OUT/out.log"
grep -q 'ctl\.sock: 109 bytes, over 104' "$OUT/out.log"
grep -q 'run/.*\.sock: 105 bytes, over 104' "$OUT/out.log"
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

`TMPDIR=/tmp/` + 50 chars (len 55): `shortDir` home is 55+13=68, `ctl.sock` 68+29=97 <= 103, while a `t.TempDir()` home would be ~110 and fail. Pass here plus fail at base 67 (block 1) brackets the fix: it covers a long TMPDIR up to a 61-char base, not an arbitrarily long one.

```sh produces=out.log inputs=cmd/dun/sessionlock_test.go,cmd/dun/headless_dund_test.go
set -e
set -o pipefail
LONG="/tmp/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
mkdir -p "$LONG"
echo "len=${#LONG} home=$(( ${#LONG} + 13 )) ctl=$(( ${#LONG} + 13 + 29 ))" | tee "$OUT/out.log"
export TMPDIR="$LONG"
unset GOTMPDIR
go test -count=1 -run '^TestHeadlessContinueRefusesALiveSession$' ./cmd/dun/ -v >> "$OUT/out.log" 2>&1
grep -q '^--- PASS: TestHeadlessContinueRefusesALiveSession' "$OUT/out.log"
```
