#!/bin/sh
# folder-revoke.sh USER FOLDER UNIT: takes a granted folder back: its ACL
# entries for USER (on it and inside it) and its BindPaths= line, then a
# restart of the gateway. The --x on the folders above stays (it lets USER
# pass through, nothing more).
set -eu
R=${DUN_ROOT:-}
fail() { echo "folder-revoke: $*" >&2; exit 2; }
[ $# -eq 3 ] || fail "usage: folder-revoke.sh USER FOLDER UNIT"
user=$1 p=$2 unit=$3
case $user in '' | [!a-z_]* | *[!a-z0-9_-]* | root) fail "$user is not the separate user" ;; esac
case $unit in '' | *[!A-Za-z0-9._-]*) fail "$unit is not a unit name" ;; esac
case $p in /?*) ;; *) fail "a folder is an absolute path" ;; esac
case $p in *[!A-Za-z0-9._/-]* | */../* | */.. | */./* | *//* | */) fail "$p: plain path characters only" ;; esac
case $(uname -s) in
  Linux)
    g=$R/etc/systemd/system/$unit.service.d/grants.conf
    grep -qxF "BindPaths=$p" "$g" 2>/dev/null || fail "$p is not granted"
    if [ -d "$R$p" ] && [ ! -L "$R$p" ]; then
      setfacl -R -P -x "u:$user" "$R$p"
      setfacl -R -P -x "d:u:$user" "$R$p"
    fi
    grep -vxF "BindPaths=$p" "$g" > "$g.new" || true
    mv -f "$g.new" "$g"
    chmod 0644 "$g"
    systemctl daemon-reload
    # In 10 s, once trust exec has reported this run over the gateway's link.
    systemd-run --no-block --on-active=10 --unit="$unit-regrant-$$" systemctl try-restart "$unit.service"
    ;;
  Darwin)
    if [ -d "$R$p" ] && [ ! -L "$R$p" ]; then
      chmod -R -a "$user allow list,add_file,search,add_subdirectory,delete_child,readattr,writeattr,readextattr,writeextattr,readsecurity,file_inherit,directory_inherit" "$R$p"
    fi
    launchctl kickstart -k "system/com.iodesystems.$unit" || true
    ;;
  *) fail "not on $(uname -s)" ;;
esac
echo "revoked $p from $user"
