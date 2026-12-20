# Test plan: st_1maa0gnrh8f7b9t505xsab

Byte-level check of the parent branch tip: extract `internal/acpgw/browserguard_test.go` read-only from `aw4/st_1ma1v539s6c1d61x8m5d3x` via `git show` into a temp dir (checkout untouched) and assert trailing newline and `gofmt -l` empty, plus absence from this checkout's HEAD. Fails (set -eu / explicit tests) if the file is dirty, lacks a newline, or is unexpectedly on base.

```sh
set -eu
command -v git
command -v gofmt
tip=$(git rev-parse --verify 'aw4/st_1ma1v539s6c1d61x8m5d3x^{commit}')
echo "parent tip: $tip"
echo "checkout HEAD: $(git rev-parse HEAD)"
d=$(mktemp -d)
trap 'rm -rf "$d"' EXIT
git show "aw4/st_1ma1v539s6c1d61x8m5d3x:internal/acpgw/browserguard_test.go" > "$d/browserguard_test.go"
echo "bytes: $(wc -c < "$d/browserguard_test.go")"
echo "-- last 20 bytes --"
tail -c 20 "$d/browserguard_test.go" | od -c
lasthex=$(tail -c 1 "$d/browserguard_test.go" | od -An -tx1 | tr -d ' ')
echo "last byte hex: $lasthex"
test "$lasthex" = "0a"
echo "TRAILING_NEWLINE: yes"
dirty=$(gofmt -l "$d/browserguard_test.go")
echo "gofmt -l output: [$dirty]"
test -z "$dirty"
echo "GOFMT: clean"
if git show HEAD:internal/acpgw/browserguard_test.go > /dev/null 2>&1; then
  echo "file unexpectedly present at checkout HEAD"
  exit 1
fi
echo "checkout HEAD: file absent"
echo "PASS: parent tip has trailing newline and is gofmt-clean; file absent from base/checkout HEAD"
```
