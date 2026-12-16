#!/bin/sh
# service-restart.sh UNIT: restarts the separate user's gateway.
set -eu
fail() { echo "service-restart: $*" >&2; exit 2; }
[ $# -eq 1 ] || fail "usage: service-restart.sh UNIT"
unit=$1
case $unit in '' | *[!A-Za-z0-9._-]*) fail "$unit is not a unit name" ;; esac
case $(uname -s) in
  # In 10 s, once trust exec has reported this run over the gateway's link.
  Linux) systemd-run --no-block --on-active=10 --unit="$unit-restart-$$" systemctl restart "$unit.service" ;;
  Darwin) launchctl kickstart -k "system/com.iodesystems.$unit" ;;
  *) fail "not on $(uname -s)" ;;
esac
echo "restarted $unit"
