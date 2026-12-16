#!/bin/sh
# user-remove.sh USER UNIT: removes the separate user once its service is
# gone (service-remove.sh first). Its home is kept: its sessions and logs
# are the person's to look through or delete.
set -eu
R=${DUN_ROOT:-}
fail() { echo "user-remove: $*" >&2; exit 2; }
[ $# -eq 2 ] || fail "usage: user-remove.sh USER UNIT"
user=$1 unit=$2
case $user in '' | [!a-z_]* | *[!a-z0-9_-]* | root) fail "$user is not a user to remove" ;; esac
case $unit in '' | *[!A-Za-z0-9._-]*) fail "$unit is not a unit name" ;; esac
[ ! -e "$R/etc/systemd/system/$unit.service" ] || fail "$unit.service is still installed: remove the service first"
[ ! -e "$R/Library/LaunchDaemons/com.iodesystems.$unit.plist" ] || fail "the $unit daemon is still installed: remove the service first"
id -u "$user" >/dev/null 2>&1 || { echo "no user $user"; exit 0; }
case $(uname -s) in
  Linux) userdel "$user" ;;
  Darwin)
    dscl . -delete "/Users/$user"
    dscl . -delete "/Groups/$user"
    ;;
  *) fail "not on $(uname -s)" ;;
esac
echo "removed $user (its home is kept)"
