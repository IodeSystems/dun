#!/usr/bin/env bash
# tools/publish-unstable.sh (ci.yml's unstable job) with a fake gh: nothing
# is uploaded; gh's calls are logged and checked. What it checks: the build
# goes to the rolling prerelease tagged unstable (made the first time) with
# dun-unstable-manifest.json, and, for the transition from two channels to
# three, to the old prerelease tagged beta with dun-beta-manifest.json, the
# manifest an install on v0.25/v0.26 code takes ("channel": "beta",
# vX.Y.Z-beta.N versions, archives beside it), naming the same archives
# (same sha256 and size); assets a run did not make are deleted. make test
# runs it (beside tools/sign-release-test.sh).
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
fail=0
no() { echo "publish-unstable-test: $*" >&2; fail=1; }

# one V WANT: publish an unstable build of version V; the old manifest
# must carry WANT.
one() {
local v=$1 want=$2
# The fake gh: "release view beta" succeeds (the old release is there),
# "release view unstable" fails (made by this run); "--json assets" lists
# what was uploaded to the tag plus one stale asset; every upload is copied
# to $t/up/TAG/.
rm -rf "$t/bin" "$t/up" "$t/dist" "$t/gh.log"
mkdir -p "$t/bin" "$t/up/unstable" "$t/up/beta"
cat >"$t/bin/gh" <<'EOF'
#!/usr/bin/env bash
echo "gh $*" >>"$GH_LOG"
case "$1 ${2:-}" in
"release view")
	case " $* " in
	*" assets "*) ls "$GH_UP/$3"; echo stale.tar.gz ;;
	*) [ "$3" = beta ] ;;
	esac ;;
"release upload")
	tag=$3; shift 3
	# GH_FAIL_ONCE: the first archive upload fails as GitHub's 500 did on
	# 2027-01-01, after --clobber took the old asset away.
	if [ -n "${GH_FAIL_ONCE:-}" ] && [ ! -e "$GH_FAIL_ONCE" ]; then
		touch "$GH_FAIL_ONCE"
		echo "HTTP 500 (https://api.github.com/repos/IodeSystems/dun/releases/assets/1)" >&2
		exit 1
	fi
	for f in "$@"; do case "$f" in -*|IodeSystems/*) ;; *) cp "$f" "$GH_UP/$tag/" ;; esac; done ;;
esac
EOF
chmod +x "$t/bin/gh"
export PATH="$t/bin:$PATH" GH_LOG="$t/gh.log" GH_UP="$t/up" GITHUB_REPOSITORY=IodeSystems/dun
unset DRY_RUN

# A dist/unstable as make dist-unstable makes it.
sha=0123456789abcdef0123456789abcdef01234567
d=$t/dist
u=https://github.com/IodeSystems/dun/releases/download/unstable
mkdir -p "$d"
for a in dun_linux_amd64 dun_darwin_arm64 dun-acp_linux_amd64 dun-acp_darwin_arm64; do echo "$a" >"$d/$a.tar.gz"; done
entry() { printf '"%s": {"url": "%s/%s.tar.gz", "sha256": "%s", "size": %s}' "$1" "$u" "$2" "$(sha256sum "$d/$2.tar.gz" | cut -d' ' -f1)" "$(stat -c %s "$d/$2.tar.gz")"; }
cat >"$d/dun-unstable-manifest.json" <<EOF
{
  "schema": 1,
  "version": "$v",
  "published": "2026-12-17T10:00:00Z",
  "channel": "unstable",
  "commit": "$sha",
  "artifacts": {
    "dun": {"version": "$v", "files": {$(entry linux_amd64 dun_linux_amd64), $(entry darwin_arm64 dun_darwin_arm64)}},
    "dun-acp": {"version": "$v", "files": {$(entry linux_amd64 dun-acp_linux_amd64), $(entry darwin_arm64 dun-acp_darwin_arm64)}}
  }
}
EOF

out=$("$here/publish-unstable.sh" "$d" "$sha" 2>&1) || { echo "$out" >&2; no "publish-unstable.sh failed ($v)"; }

grep -q "^gh release create unstable .*--prerelease --latest=false --target $sha" "$t/gh.log" || no "the unstable release is not made at $sha"
grep -q "^gh api -X PATCH repos/IodeSystems/dun/git/refs/tags/beta -f sha=$sha" "$t/gh.log" || no "the beta tag is not moved to $sha"
grep -q "^gh release edit beta .*--prerelease --latest=false" "$t/gh.log" || no "the beta release is not kept a prerelease"
for tag in unstable beta; do
	for a in dun_linux_amd64 dun_darwin_arm64 dun-acp_linux_amd64 dun-acp_darwin_arm64; do
		cmp -s "$d/$a.tar.gz" "$t/up/$tag/$a.tar.gz" || no "$a.tar.gz is not on $tag"
	done
	grep -q "^gh release delete-asset $tag stale.tar.gz" "$t/gh.log" || no "the stale asset stays on $tag"
	if grep -q "^gh release delete-asset $tag dun" "$t/gh.log"; then no "an asset of this run is deleted from $tag"; fi
done
# The manifest goes up after the archives, on each tag.
for tag in unstable beta; do
	last=$(grep "^gh release upload $tag " "$t/gh.log" | tail -1)
	case "$last" in *-manifest.json) ;; *) no "the last upload to $tag is not its manifest: $last" ;; esac
done
cmp -s "$d/dun-unstable-manifest.json" "$t/up/unstable/dun-unstable-manifest.json" || no "the unstable manifest is not on unstable"
[ ! -e "$t/up/beta/dun-unstable-manifest.json" ] || no "the unstable manifest is on beta"
[ ! -e "$t/up/unstable/dun-beta-manifest.json" ] || no "the old manifest is on unstable"

# The old manifest: what an install on v0.25/v0.26 code takes (its
# ParseBeta), naming the same archives.
m=$t/up/beta/dun-beta-manifest.json
if [ ! -f "$m" ]; then
	no "no dun-beta-manifest.json on beta"
else
	b=https://github.com/IodeSystems/dun/releases/download/beta/
	[ "$(jq -r .channel "$m")" = beta ] || no "the old manifest's channel is $(jq -r .channel "$m"), not beta"
	[ "$(jq -r .version "$m")" = $want ] || no "the old manifest's version is $(jq -r .version "$m")"
	[ "$(jq -r .commit "$m")" = "$sha" ] || no "the old manifest's commit is $(jq -r .commit "$m")"
	[ "$(jq -r .published "$m")" = 2026-12-17T10:00:00Z ] || no "the old manifest's publication time is $(jq -r .published "$m")"
	for n in dun dun-acp; do
		[ "$(jq -r --arg n "$n" '.artifacts[$n].version' "$m")" = $want ] || no "the old manifest's $n is not a -beta.N"
		for p in linux_amd64 darwin_arm64; do
			url=$(jq -r --arg n "$n" --arg p "$p" '.artifacts[$n].files[$p].url' "$m")
			[ "$url" = "$b${n}_$p.tar.gz" ] || no "the old manifest's $n $p is at $url, not beside it"
			for k in sha256 size; do
				[ "$(jq -r --arg n "$n" --arg p "$p" --arg k "$k" '.artifacts[$n].files[$p][$k]' "$m")" = "$(jq -r --arg n "$n" --arg p "$p" --arg k "$k" '.artifacts[$n].files[$p][$k]' "$d/dun-unstable-manifest.json")" ] || no "the old manifest's $n $p $k is not the build's"
			done
		done
	done
	# v0.25's tools/hz/staging/first-install.sh reads it with grep.
	grep -q '"channel": "beta"' "$m" || no "the old first-install.sh does not find \"channel\": \"beta\""
	grep -A3 "\"url\": \"${b}dun-acp_linux_amd64.tar.gz\"" "$m" | grep -q '"size": [0-9]*$' || no "the old first-install.sh does not find the size line"
fi

}

# After a final, and after an rc (Carl 2026-12-17: the newest tag plus a
# dev suffix): the old manifest is the same X.Y.Z's -beta.RUN either way,
# what the old code's IsBeta takes.
one v0.27.1-dev.512.g0123456 v0.27.1-beta.512.g0123456
one v0.26.0-rc.2.dev.513.g0123456 v0.26.0-beta.513.g0123456

# A failed upload is tried again, and every archive and the manifest land.
GH_FAIL_ONCE=$t/failed-once PUBLISH_UNSTABLE_RETRY_WAIT=0 one v0.26.0-rc.2.dev.514.g0123456 v0.26.0-beta.514.g0123456
[ -e "$t/failed-once" ] || no "the failing upload never ran"

if [ "$fail" -ne 0 ]; then
	sed 's/^/  /' "$t/gh.log" >&2
	exit 1
fi
echo "publish-unstable-test: ok"
