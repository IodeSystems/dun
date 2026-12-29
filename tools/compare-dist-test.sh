#!/usr/bin/env bash
# tools/compare-dist.sh on made-up archives: the same bytes pass; a changed
# member fails and is named; an archive missing from one side fails. make
# test runs it.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
fail=0
no() { echo "compare-dist-test: $*" >&2; fail=1; }
flags=(--sort=name --mtime=@1700000000 --owner=0 --group=0 --numeric-owner --mode=go-w,a+rX --format=gnu)
pack() { # DIR NAME FILES...: DIR/NAME.tar.gz from $t/src
	local d=$1 n=$2; shift 2; mkdir -p "$d"
	tar -C "$t/src" "${flags[@]}" -cf - "$@" | gzip -n -9 >"$d/$n.tar.gz"
}
mkdir -p "$t/src"
echo one >"$t/src/dun"; echo lic >"$t/src/LICENSE"
pack "$t/a" dun_linux_amd64 dun LICENSE
pack "$t/b" dun_linux_amd64 dun LICENSE
out=$("$here/compare-dist.sh" "$t/a" "$t/b") || no "the same bytes failed: $out"
grep -q "1 archives, the same sha256" <<<"$out" || no "same: $out"
echo two >"$t/src/dun"
pack "$t/b" dun_linux_amd64 dun LICENSE
if out=$("$here/compare-dist.sh" "$t/a" "$t/b"); then no "a changed member passed"; fi
grep -q '^- sha256 [0-9a-f]*  \./dun$' <<<"$out" || no "the changed member not named: $out"
grep -q 'LICENSE' <<<"$(grep '^[-+] ' <<<"$out")" && no "an equal member named: $out"
grep -q 'framing' <<<"$out" && no "framing named beside a member: $out"
cp "$t/a/dun_linux_amd64.tar.gz" "$t/b/"
pack "$t/b" dun-acp_linux_amd64 LICENSE
if out=$("$here/compare-dist.sh" "$t/a" "$t/b"); then no "an extra archive passed"; fi
grep -q 'dun-acp_linux_amd64.tar.gz: only in' <<<"$out" || no "the extra archive not named: $out"
[ $fail -eq 0 ] || exit 1
echo "compare-dist-test: ok"
