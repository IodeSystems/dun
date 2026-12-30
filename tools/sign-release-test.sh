#!/usr/bin/env bash
# The publishing of tools/sign-release.sh (make release), with fakes: gh,
# go (tools/checkrelease) and tools/opsign.sh are stubs in a throwaway
# repository, so nothing is signed, uploaded or published; gh's calls are
# logged and checked. What it checks: an rc is published as a prerelease
# and becomes the beta channel's (its signed manifest uploaded to the
# rolling prerelease tagged beta-channel, made the first time); a final
# newer than every rc is published as latest and becomes the beta's too;
# an rc of an older line, or a patch older than an rc, leaves the beta
# where it is. A promoted final is checked against its rc's own signed
# release (checkrelease -rc); a rerun on a published release whose
# signature verifies does the beta step only. make test runs it (beside
# tools/tag-release-test.sh).
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t
export YES=1
fail=0

# The fakes. gh: "release view X --json isDraft" says true; "release view
# beta-channel" fails until "release create beta-channel"; "release
# download" writes the patterns asked for; everything is logged.
mkdir -p "$t/bin"
cat >"$t/bin/gh" <<'EOF'
#!/usr/bin/env bash
echo "gh $*" >>"$GH_LOG"
case "$1 $2" in
"release view")
	if [ "$3" = beta-channel ]; then [ -f "$GH_STATE/beta-channel" ]; exit; fi
	[ -z "${GH_NOT_STAGED:-}" ] || { echo "release not found" >&2; exit 1; }
	if [ -f "$GH_STATE/published-$3" ]; then echo false; else echo true; fi ;;
"release create") [ "$3" = beta-channel ] && touch "$GH_STATE/beta-channel" ;;
"release download")
	dir="" pats=() tag=$3
	shift 3
	while [ $# -gt 0 ]; do
		case "$1" in -D) dir=$2; shift ;; --pattern) pats+=("$2"); shift ;; esac
		shift
	done
	mkdir -p "$dir"
	for p in "${pats[@]}"; do
		case "$p" in
		dun-manifest.json)
			if [ -f "$GH_STATE/manifest-$tag" ]; then cp "$GH_STATE/manifest-$tag" "$dir/dun-manifest.json"
			else echo '{"version":"fake"}' >"$dir/dun-manifest.json"; fi ;;
		*.minisig) [ -f "$GH_STATE/published-$tag" ] || [ -f "$GH_STATE/manifest-$tag" ] || exit 1 # not signed yet
			echo sig >"$dir/$p" ;;
		*) touch "$dir/${p//\*/linux_amd64}" ;;
		esac
	done ;;
esac
exit 0
EOF
# go (checkrelease): logs its arguments; GO_SIG_FAILS=1 fails a -sig check.
cat >"$t/bin/go" <<'EOF'
#!/usr/bin/env bash
echo "go $*" >>"$GO_LOG"
if [ "${GO_SIG_FAILS:-}" = 1 ] && [[ " $* " == *" -sig "* ]]; then exit 1; fi
exit 0
EOF
chmod +x "$t/bin/gh" "$t/bin/go"
export PATH="$t/bin:$PATH" GH_LOG="$t/gh.log" GO_LOG="$t/go.log" GH_STATE="$t"

git init -q --bare -b main "$t/origin.git"
git clone -q "$t/origin.git" "$t/w" 2>/dev/null
mkdir -p "$t/w/release" "$t/w/tools"
echo '{}' >"$t/w/release/deps.json"
echo 'untrusted comment: k' >"$t/w/release/minisign.pub"
printf '#!/bin/sh\necho "opsign $*" >>"$GH_LOG"\necho sig >"$1.minisig"\n' >"$t/w/tools/opsign.sh"
chmod +x "$t/w/tools/opsign.sh"
cp "$here/sign-release.sh" "$t/w/tools/sign-release.sh"
git -C "$t/w" add -A && git -C "$t/w" commit -q -m v0.25.0
git -C "$t/w" push -q origin main

# release VERSION [TAG...]: tag them (and VERSION), sign VERSION; the log
# is the run's gh calls.
release() {
	local v=$1
	shift
	for tg in "$@" "$v"; do
		git -C "$t/w" tag -l "$tg" | grep -q . || git -C "$t/w" tag -a "$tg" -m "$tg"
	done
	git -C "$t/w" push -q origin --tags
	: >"$GH_LOG"
	: >"$GO_LOG"
	out=$(cd "$t/w" && tools/sign-release.sh "$v" 2>&1) || { echo "FAIL: sign-release $v: $out"; fail=1; }
}
has() { grep -qF -- "$1" "$GH_LOG" || { echo "FAIL: $2: no \"$1\" in:"; sed 's/^/  /' "$GH_LOG"; fail=1; }; }
hasnt() { ! grep -qF -- "$1" "$GH_LOG" || { echo "FAIL: $2: \"$1\" in:"; sed 's/^/  /' "$GH_LOG"; fail=1; }; }
up="release upload beta-channel -R IodeSystems/dun --clobber"

release v0.25.0
has "release edit v0.25.0 -R IodeSystems/dun --draft=false --prerelease=false --latest" "a final is latest"
has "release create beta-channel" "the beta channel made"
has "$up" "the first final is the beta"
has "dun-manifest.json.minisig" "the signature beside it"

release v0.26.0-rc.1
has "--prerelease --latest=false" "an rc is a prerelease"
hasnt "release create beta-channel" "made once"
has "$up" "a newer rc is the beta"

release v0.26.0-rc.2
has "$up" "rc.2 after rc.1"

# A patch to the older line: below the rc, the beta stays.
release v0.25.1
hasnt "$up" "a patch older than the rc"
grep -qF "the beta channel stays on v0.26.0-rc.2" <<<"$out" || { echo "FAIL: says where the beta stays: $out"; fail=1; }
release v0.25.2-rc.1
hasnt "$up" "an rc of an older line"

# The final, newer than every rc: the beta too.
release v0.26.0
has "--prerelease=false --latest" "the final is latest"
has "$up" "the final newer than every rc"
# rc.10 sorts after rc.9 (as numbers), and above the older final.
release v0.27.0-rc.9
release v0.27.0-rc.10
has "$up" "rc.10 after rc.9"
release v0.27.0-rc.3
hasnt "$up" "rc.3 below rc.10"

# A promoted final: the draft's dun is built as v0.28.0-rc.1. The rc's own
# release (manifest, signature, notices) is downloaded and checkrelease is
# given it (-rc) with the tag's commit, before anything is signed.
printf '{"version":"v0.28.0","artifacts":{"dun":{"version":"v0.28.0-rc.1"}}}\n' >"$t/manifest-v0.28.0"
printf '{"version":"v0.28.0-rc.1","artifacts":{"dun":{"version":"v0.28.0-rc.1"}}}\n' >"$t/manifest-v0.28.0-rc.1"
release v0.28.0 v0.28.0-rc.1
has "release download v0.28.0-rc.1 -R IodeSystems/dun" "the rc's release downloaded"
grep -q -- "-commit $(git -C "$t/w" rev-parse 'v0.28.0^{commit}') -rc .*/rc -dir" "$GO_LOG" || { echo "FAIL: checkrelease not given -rc and the commit:"; cat "$GO_LOG"; fail=1; }
rm "$t/manifest-v0.28.0"
release v0.28.1
! grep -q -- " -rc " "$GO_LOG" || { echo "FAIL: -rc for a final built at its tag:"; cat "$GO_LOG"; fail=1; }

# A rerun after the publish, the beta step not done: published, its
# signature verifies, so the beta step only: nothing signed, edited or
# uploaded to the release itself.
git -C "$t/w" tag -a v0.29.0 -m v0.29.0 && git -C "$t/w" push -q origin --tags
touch "$t/published-v0.29.0"
release v0.29.0
has "$up" "the beta step of a published release"
hasnt "release edit v0.29.0" "a published release edited again"
hasnt "release upload v0.29.0" "a published release's signature uploaded again"
hasnt "opsign" "a published release signed again"
grep -q -- "-sig .*dun-manifest.json.minisig" "$GO_LOG" || { echo "FAIL: the published signature not checked:"; cat "$GO_LOG"; fail=1; }
grep -qF "the beta channel step only" <<<"$out" || { echo "FAIL: not said: $out"; fail=1; }
# Its signature does not verify: nothing done.
: >"$GH_LOG"
if out=$(cd "$t/w" && GO_SIG_FAILS=1 tools/sign-release.sh v0.29.0 2>&1); then echo "FAIL: a published release with a bad signature: $out"; fail=1; fi
grep -qF "its signature does not verify" <<<"$out" || { echo "FAIL: not said: $out"; fail=1; }
hasnt "$up" "a bad signature uploaded to the beta"
# Not staged at all: refused.
if out=$(cd "$t/w" && GH_NOT_STAGED=1 tools/sign-release.sh v0.29.1 2>&1) || ! grep -qF "is not staged" <<<"$out"; then echo "FAIL: not staged: $out"; fail=1; fi

[ $fail = 0 ] && echo "sign-release-test: ok"
exit $fail
