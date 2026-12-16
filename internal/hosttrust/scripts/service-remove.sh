#!/bin/sh
# service-remove.sh UNIT: stops the separate user's gateway and removes
# its units (the gateway, its update timer, its restart and trust paths).
set -eu
R=${DUN_ROOT:-}
fail() { echo "service-remove: $*" >&2; exit 2; }
[ $# -eq 1 ] || fail "usage: service-remove.sh UNIT"
unit=$1
case $unit in '' | *[!A-Za-z0-9._-]*) fail "$unit is not a unit name" ;; esac
case $(uname -s) in
  Linux)
    d=$R/etc/systemd/system
    systemctl disable --now "$unit.service" "$unit-restart.path" "$unit-trust.path" || true
    [ ! -e "$d/$unit-update.timer" ] || systemctl disable --now "$unit-update.timer" || true
    for f in "$unit.service" "$unit-restart.path" "$unit-restart.service" "$unit-update.service" "$unit-update.timer" "$unit-trust.path" "$unit-trust.service"; do
      rm -f "$d/$f"
    done
    rm -rf "$d/$unit.service.d"
    systemctl daemon-reload
    ;;
  Darwin)
    p=$R/Library/LaunchDaemons/com.iodesystems.$unit.plist
    launchctl bootout "system/com.iodesystems.$unit" || true
    rm -f "$p"
    ;;
  *) fail "not on $(uname -s)" ;;
esac
echo "removed $unit"
