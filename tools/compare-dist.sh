#!/usr/bin/env bash
# tools/compare-dist.sh FIRST SECOND: two builds of one commit
# (docs/notes/build-once-promote.md "Reproducible"). Every *.tar.gz in FIRST
# must exist in SECOND with the same sha256, and SECOND must have no other.
# Exit 0: the same bytes. Exit 1: for each archive that differs, the members
# whose sha256 or header (mode, owner, size, mtime) differ, so the log names
# the one file. release.yml's reproduced job, ci.yml's cross-architecture
# report and make dist-check run it. make test runs tools/compare-dist-test.sh.
set -euo pipefail
[ $# -eq 2 ] || { echo "usage: tools/compare-dist.sh FIRST SECOND" >&2; exit 2; }
a=$1 b=$2
sums() { (cd "$1" && find . -maxdepth 1 -name '*.tar.gz' -type f | LC_ALL=C sort | xargs -r sha256sum); }
sa=$(sums "$a") sb=$(sums "$b")
[ -n "$sa" ] || { echo "compare-dist: no archives in $a" >&2; exit 2; }
if [ "$sa" = "$sb" ]; then
	echo "compare-dist: $(wc -l <<<"$sa") archives, the same sha256 in both builds"
	exit 0
fi
echo "compare-dist: not reproducible: the builds differ"
diff <(echo "$sa") <(echo "$sb") || true
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
members() { # ARCHIVE: one line per member, its header and its sha256
	local d=$t/x; rm -rf "$d"; mkdir -p "$d"
	tar -tvzf "$1" | LC_ALL=C sort -k6 | sed 's/^/header /'
	tar -xzf "$1" -C "$d"
	(cd "$d" && find . -type f | LC_ALL=C sort | xargs -r sha256sum | sed 's/^/sha256 /')
}
while read -r _ f; do
	if [ ! -f "$b/$f" ]; then echo "$f: only in $a"; continue; fi
	[ "$(sha256sum <"$a/$f")" = "$(sha256sum <"$b/$f")" ] && continue
	echo "$f: members that differ (- $a, + $b):"
	members "$a/$f" >"$t/1"
	members "$b/$f" >"$t/2"
	d=$(diff "$t/1" "$t/2" | sed -n 's/^< /- /p; s/^> /+ /p' || true)
	if [ -n "$d" ]; then echo "$d"; else echo "  (no member differs: the tar or gzip framing does)"; fi
done <<<"$sa"
while read -r _ f; do [ -f "$a/$f" ] || echo "$f: only in $b"; done <<<"$sb"
exit 1
