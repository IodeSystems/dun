#!/bin/sh
# Run tools/hz/app-dun.sh on hz from a dev machine. status needs no sudo;
# every other step asks for Carl's sysadmin TOTP code (read here, sent to
# sudo on hz on stdin, never stored), and sudo is cleared after.
#   tools/hz/run.sh status|pause|resume|rollback
#   tools/hz/run.sh hotfix ./dun-acp      (copied to hz first)
# hz's own config (its service entry, DNS, public exposure) is the hz CLI's,
# with an hz-admin TOTP code; never the hz admin token.
set -eu
host=${HZ_HOST:-nthalk@192.168.1.160}
here=$(dirname "$0")
cmd=${1:-status}
tmp=/tmp/app-dun-$$
ssh -o BatchMode=yes "$host" "mkdir -m 700 $tmp"
trap 'ssh -o BatchMode=yes "$host" "rm -rf $tmp" 2>/dev/null || true' EXIT
scp -q "$here/app-dun.sh" "$host:$tmp/app-dun.sh"
arg=
if [ "$cmd" = hotfix ]; then
	scp -q "${2:?usage: run.sh hotfix FILE}" "$host:$tmp/dun-acp"
	arg=$tmp/dun-acp
fi
if [ "$cmd" = status ]; then
	ssh -o BatchMode=yes "$host" "sh $tmp/app-dun.sh status"
	exit
fi
printf 'sysadmin TOTP code for sudo on hz: ' >&2
read -r code
printf '%s\n' "$code" | ssh -o BatchMode=yes "$host" "sudo -S -p '' sh $tmp/app-dun.sh $cmd $arg; s=\$?; sudo -k; exit \$s"
