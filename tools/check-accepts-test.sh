#!/usr/bin/env bash
# tools/check-accepts.sh (ci.yml's publish check) against a fake GitHub
# (CHECK_ACCEPTS_BASE, a file:// folder): each channel's manifest names a
# fake dun-acp that takes, refuses, or predates --check-accepts. What it
# checks: every channel's updater is asked, with the version, the
# manifest and the channel; a refusal fails the check (exit 1); one that
# predates the flag is said and not a refusal; a gone archive is said and
# not asked; a wrong sha256 is a failure
# (exit 2); the updater runs with nothing of the caller's environment.
# make test runs it.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
fail=0
no() { echo "check-accepts-test: $*" >&2; fail=1; }
case "$(uname -s)_$(uname -m)" in
Linux_x86_64) plat=linux_amd64 ;;
Darwin_arm64) plat=darwin_arm64 ;;
*) echo "check-accepts-test: skipped on $(uname -s) $(uname -m)"; exit 0 ;;
esac
gh=$t/gh
# updater CH VERSION BEHAVIOUR: a fake dun-acp at gh's CH folder, named
# by CH's manifest. BEHAVIOUR: take, refuse, old.
updater() {
	local ch=$1 v=$2 how=$3 dir path
	case $ch in
	release) dir=releases/latest/download path=$dir/dun-manifest.json ;;
	rc) dir=releases/download/beta-channel path=$dir/dun-manifest.json ;;
	unstable) dir=releases/download/unstable path=$dir/dun-unstable-manifest.json ;;
	esac
	mkdir -p "$gh/$dir" "$t/src/$ch"
	cat >"$t/src/$ch/dun-acp" <<SH
#!/bin/sh
echo "\$*" >"$t/args.$ch"
env >"$t/env.$ch"
case $how in
take) echo "dun-acp $v on channel unstable accepts \$3"; exit 0 ;;
refuse) echo "dun-acp: dun-acp $v on channel unstable refuses \$3: not an unstable build's" >&2; exit 1 ;;
old) echo "flag provided but not defined: -check-accepts" >&2; exit 2 ;;
esac
SH
	chmod +x "$t/src/$ch/dun-acp"
	tar -czf "$gh/$dir/dun-acp_$plat.tar.gz" -C "$t/src/$ch" dun-acp
	printf '{"version":"%s","artifacts":{"dun-acp":{"version":"%s","files":{"%s":{"url":"https://github.com/IodeSystems/dun/%s/dun-acp_%s.tar.gz","sha256":"%s"}}}}}\n' \
		"$v" "$v" "$plat" "$dir" "$plat" "$(sha256sum "$gh/$dir/dun-acp_$plat.tar.gz" | cut -d' ' -f1)" >"$gh/$path"
}
next=v0.26.0-rc.2.dev.566.gabcdef0
printf '{"version":"%s","channel":"unstable"}\n' "$next" >"$t/next.json"
run() { GH_TOKEN=secret CHECK_ACCEPTS_BASE="file://$gh" "$here/check-accepts.sh" "$@" >"$t/out" 2>&1; }

updater release v0.25.0 old
updater rc v0.26.0-rc.2 take
updater unstable v0.26.0-rc.2.dev.565.g0245469 take
if ! run "$t/next.json"; then no "all take: $(cat "$t/out")"; fi
grep -q "release's dun-acp v0.25.0 predates --check-accepts" "$t/out" || no "the old updater not said: $(cat "$t/out")"
grep -q "unstable's dun-acp v0.26.0-rc.2.dev.565.g0245469 takes $next on unstable" "$t/out" || no "unstable's take not said: $(cat "$t/out")"
[ "$(cat "$t/args.unstable")" = "update --check-accepts $next --manifest $t/next.json --channel unstable" ] || no "asked: $(cat "$t/args.unstable")"
grep -q GH_TOKEN "$t/env.unstable" && no "the updater saw GH_TOKEN"
grep -q "^DUN_ACP_HOME=" "$t/env.unstable" || no "no home of its own"

# By name only, on another channel.
run "$next" dev || no "by name: $(cat "$t/out")"
[ "$(cat "$t/args.rc")" = "update --check-accepts $next --channel dev" ] || no "by name, asked: $(cat "$t/args.rc")"

# dev.487 against rc.2.dev.N: refused, nothing to publish.
updater unstable v0.26.0-dev.487.g0f26ef1 refuse
if run "$t/next.json"; then no "a refusal passed: $(cat "$t/out")"; else
	[ $? = 1 ] || no "a refusal's exit"
fi
grep -q "unstable's dun-acp v0.26.0-dev.487.g0f26ef1 REFUSES $next" "$t/out" || no "the refusal not said: $(cat "$t/out")"

# A tampered archive is a failure, not a pass.
updater unstable v0.26.0-rc.2.dev.565.g0245469 take
echo x >>"$gh/releases/download/unstable/dun-acp_$plat.tar.gz"
set +e
run "$t/next.json"
rc=$?
set -e
[ $rc = 2 ] || no "a wrong sha256: exit $rc: $(cat "$t/out")"

# An archive the manifest names that is gone (2027-01-01: a failed
# publish's --clobber deleted it) is said and not asked, not a failure.
updater unstable v0.26.0-rc.2.dev.1005.g5e7b82b take
rm "$gh/releases/download/unstable/dun-acp_$plat.tar.gz"
run "$t/next.json" || no "a gone archive failed the check: $(cat "$t/out")"
grep -q "unstable's v0.26.0-rc.2.dev.1005.g5e7b82b archive is gone" "$t/out" || no "the gone archive not said: $(cat "$t/out")"

[ $fail = 0 ] && echo "check-accepts-test: ok"
exit $fail
