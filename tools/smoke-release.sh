#!/usr/bin/env bash
# The release smoke check of one platform's archives: do the builds start?
# release.yml runs it on each platform's runner before the draft is made,
# and a failure stops the release (docs/decisions.md "A release starts on
# every platform before it is drafted"). Runnable by hand:
#
#   tools/smoke-release.sh DIST PLATFORM [VERSION]
#   tools/smoke-release.sh dist/v0.27.0 linux_amd64 v0.27.0
#
# DIST holds dun_PLATFORM.tar.gz and dun-acp_PLATFORM.tar.gz (make dist).
# PLATFORM is <os>_<arch> and must be this machine's: a build for another
# is not run. With VERSION, each binary's --version must start with it (the
# tag it was built as: a promoted final's archives say the rc's, which
# release.yml passes; docs/notes/build-once-promote.md "Promotion"), and
# not say a development build. Steps, each named on failure:
#   unpack       both archives, into a fresh temp dir
#   dun          dun --version
#   dun-wake     dun dund wake --help names --start (dun-acp's Set up runs it)
#   dun-acp      dun-acp --version
#   trust        trust --help (dun-acp's archive ships it) prints its usage
#   serve        dun-acp serve --hostless on loopback, in a temp home, says
#                where it listens
#   healthz      GET /healthz answers 200
#   desk         GET / serves the embedded desk (an HTML page)
#   stop         SIGTERM: it exits 0
# Everything runs with HOME and DUN_ACP_HOME in the temp dir, which is
# removed at the end; the gateway is this script's child, stopped by it.
set -euo pipefail

dist=${1:-}
platform=${2:-}
version=${3:-}
[ -n "$dist" ] && [ -n "$platform" ] || { echo "usage: tools/smoke-release.sh DIST PLATFORM [VERSION]" >&2; exit 2; }

step=start
fail() { echo "smoke $platform: FAILED at $step: $*" >&2; exit 1; }

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$(uname -m)" in x86_64 | amd64) arch=amd64 ;; aarch64 | arm64) arch=arm64 ;; *) arch=$(uname -m) ;; esac
# macOS on arm64 under Rosetta reports x86_64: what runs is what uname says.
[ "$platform" = "${os}_${arch}" ] || fail "this machine is ${os}_${arch}; run it on a $platform machine"

t=$(mktemp -d "${TMPDIR:-/tmp}/dun-smoke.XXXXXX")
pid=
cleanup() {
	if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then kill -KILL "$pid" 2>/dev/null || true; fi
	rm -rf "$t"
}
trap cleanup EXIT
mkdir -p "$t/home" "$t/acp-home" "$t/dun" "$t/acp"
export HOME="$t/home" DUN_ACP_HOME="$t/acp-home"
export XDG_CONFIG_HOME="$t/home/.config" XDG_CACHE_HOME="$t/home/.cache" XDG_STATE_HOME="$t/home/.local/state" XDG_DATA_HOME="$t/home/.local/share"

step=unpack
tar -xzf "$dist/dun_$platform.tar.gz" -C "$t/dun" || fail "dun_$platform.tar.gz in $dist"
tar -xzf "$dist/dun-acp_$platform.tar.gz" -C "$t/acp" || fail "dun-acp_$platform.tar.gz in $dist"
dun=$t/dun/dun
acp=$t/acp/dun-acp
for f in "$dun" "$acp" "$t/acp/trust"; do [ -x "$f" ] || fail "no executable $(basename "$f") in the archive"; done

# want BIN OUT: OUT's first line names VERSION and no other kind of build.
want() {
	local first=${2%%$'\n'*}
	echo "  $first"
	[ -z "$version" ] && return 0
	case "$first" in "$1 $version" | "$1 $version "*) ;; *) fail "the first line is not \"$1 $version …\"" ;; esac
	case "$first" in *"development build"* | *unstable*) fail "not a release build: $first" ;; esac
}

step=dun
out=$("$dun" --version 2>&1) || fail "exit $?: $out"
want dun "$out"

step=dun-wake
out=$("$dun" dund wake --help 2>&1) || true # help's exit code is flag's (0 or 2); its words are the check
case "$out" in *--start*) echo "  dun dund wake --help names --start" ;; *) fail "its help does not name --start: $out" ;; esac

step=dun-acp
out=$("$acp" --version 2>&1) || fail "exit $?: $out"
want dun-acp "$out"

step=trust
out=$("$t/acp/trust" --help 2>&1) || true # it ran if it printed its usage; the exit code of help is not the check
[ -n "$out" ] || fail "trust --help printed nothing"
echo "  trust --help: ${out%%$'\n'*}"

step=serve
# A release build's first start in a home starts its update check
# (`dun-acp update --prove`, docs/relay.md "Checking an update"), which
# would outlive this script by up to 10 min. The home records this binary
# as proved, so it starts none: the smoke asks the same routes itself.
case "$os" in darwin) fid=$(stat -f '%d:%i' "$acp") ;; *) fid=$(stat -c '%d:%i' "$acp") ;; esac
printf '{"proved":{"file":"%s","version":"%s","at":"2000-01-01T00:00:00Z","routes":["/healthz"]}}\n' "$fid" "${version:-smoke}" >"$DUN_ACP_HOME/update.json"
mkfifo "$t/log"
"$acp" serve --hostless --addr 127.0.0.1:0 >"$t/log" 2>&1 &
pid=$!
exec 3<"$t/log"
url=
end=$((SECONDS + 60)) # the bound on its start: a loaded runner is slow, not failed
while [ -z "$url" ]; do
	left=$((end - SECONDS))
	[ "$left" -gt 0 ] || fail "no \"hostless at\" line within 60 s; its log: $(cat "$t/serve.log" 2>/dev/null)"
	# read blocks until the gateway writes a line (the event), or left s pass
	if IFS= read -r -t "$left" line <&3; then
		printf '%s\n' "$line" >>"$t/serve.log"
		case "$line" in *"hostless at http://"*) url=${line#*hostless at }; url=${url%%,*} ;; esac
	elif ! kill -0 "$pid" 2>/dev/null; then
		wait "$pid" && rc=0 || rc=$?
		fail "it exited ($rc) before it listened; its log: $(cat "$t/serve.log" 2>/dev/null)"
	fi
done
echo "  dun-acp serve --hostless: $url"

step=healthz
code=$(curl -sS -o "$t/healthz" -w '%{http_code}' --max-time 10 "$url/healthz") || fail "curl: no answer from $url/healthz"
[ "$code" = 200 ] || fail "$url/healthz answered $code: $(cat "$t/healthz")"
echo "  /healthz: 200"

step=desk
code=$(curl -sS -o "$t/desk" -w '%{http_code}' --max-time 10 "$url/") || fail "curl: no answer from $url/"
[ "$code" = 200 ] || fail "$url/ answered $code: $(head -c 300 "$t/desk")"
grep -qi '<html' "$t/desk" || fail "$url/ is not an HTML page: $(head -c 300 "$t/desk")"
echo "  /: the desk, 200"

step=stop
kill -TERM "$pid"
# Its log reaches end of file when it exits (the event); 20 s is the bound
# on a stop that hangs (its own shutdown gives requests 5 s).
end=$((SECONDS + 20))
while :; do
	left=$((end - SECONDS))
	[ "$left" -gt 0 ] || { kill -KILL "$pid" 2>/dev/null || true; fail "still running 20 s after SIGTERM; its log: $(cat "$t/serve.log")"; }
	if IFS= read -r -t "$left" line <&3; then
		printf '%s\n' "$line" >>"$t/serve.log"
	else
		rc=$?
		[ "$rc" -gt 128 ] && continue # read timed out: the loop's bound decides
		break # end of file: it closed its output
	fi
done
wait "$pid" && rc=0 || rc=$?
pid=
[ "$rc" = 0 ] || fail "it exited $rc on SIGTERM; its log: $(cat "$t/serve.log")"
echo "  SIGTERM: exited 0"

echo "smoke $platform: ok"
