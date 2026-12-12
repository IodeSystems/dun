#!/bin/sh
# app.dun on hz (192.168.1.160): the box-side steps that need root. Run on hz
# under sudo, usually through tools/hz/run.sh from a dev machine:
#
#   tools/hz/run.sh status            # read-only, no sudo
#   tools/hz/run.sh rollback          # swap dun-acp.prev back in, pause updates
#   tools/hz/run.sh pause             # stop the hourly update timer
#   tools/hz/run.sh resume            # start it again, and update now
#   tools/hz/run.sh hotfix FILE       # pause updates, put FILE in as dun-acp
#
# The layout (docs/relay.md "app.dun on hz"): dun-app.service runs
# /opt/dun-app/dun-acp as dun-app; /opt/dun-app is dun-app-upd's;
# dun-app-update.timer runs `dun-acp update --restart none` as dun-app-upd
# hourly; dun-app-restart.path restarts dun-app when the binary changes.
# A paused timer stays paused (a hotfix or a rollback is not overwritten by
# the next release) until resume.
set -eu
dir=/opt/dun-app
bin=$dir/dun-acp
own=dun-app-upd:dun-app-upd

need_root() { [ "$(id -u)" = 0 ] || { echo "app-dun.sh $1: needs root (sudo)" >&2; exit 1; }; }
show() {
	echo "binary:   $("$bin" --version 2>/dev/null | head -1) ($(stat -c '%U %y' "$bin"))"
	[ -e "$bin.prev" ] && echo "previous: $("$bin.prev" --version 2>/dev/null | head -1) ($(stat -c '%y' "$bin.prev"))" || echo "previous: none"
	echo "service:  $(systemctl is-active dun-app.service)"
	echo "updates:  timer $(systemctl is-enabled dun-app-update.timer 2>/dev/null || true), $(systemctl is-active dun-app-update.timer)"
	systemctl list-timers dun-app-update.timer --no-pager 2>/dev/null | sed -n 2p
	echo "public:   $(curl -fsS --max-time 5 https://app.dun.iodesystems.com/relay/info 2>/dev/null || echo unreachable)"
}
pause() { systemctl disable --now dun-app-update.timer; echo "updates paused (tools/hz/run.sh resume to start them again)"; }
wait_up() {
	i=0
	until systemctl is-active -q dun-app.service; do
		i=$((i + 1)); [ $i -gt 30 ] && { echo "dun-app did not come back" >&2; exit 1; }
		sleep 1
	done
}

case ${1:-status} in
status) show ;;
pause) need_root pause; pause ;;
resume)
	need_root resume
	systemctl enable --now dun-app-update.timer
	systemctl start dun-app-update.service || true
	wait_up; show ;;
rollback)
	need_root rollback
	[ -e "$bin.prev" ] || { echo "no $bin.prev to roll back to" >&2; exit 1; }
	pause
	cp -p "$bin" "$bin.rolledback"
	install -o dun-app-upd -g dun-app-upd -m 0755 "$bin.prev" "$bin.new"
	mv -f "$bin.new" "$bin"   # dun-app-restart.path restarts dun-app
	wait_up; show
	echo "the build rolled back from is kept as $bin.rolledback" ;;
hotfix)
	need_root hotfix
	f=${2:?usage: app-dun.sh hotfix FILE (a dun-acp for linux/amd64)}
	"$f" --version >/dev/null 2>&1 || { echo "$f does not run as dun-acp here" >&2; exit 1; }
	pause
	cp -p "$bin" "$bin.prev"
	install -o dun-app-upd -g dun-app-upd -m 0755 "$f" "$bin.new"
	mv -f "$bin.new" "$bin"
	wait_up; show ;;
*) echo "usage: app-dun.sh status|pause|resume|rollback|hotfix FILE" >&2; exit 2 ;;
esac
