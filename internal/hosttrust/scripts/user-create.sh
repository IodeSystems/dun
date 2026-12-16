#!/bin/sh
# user-create.sh USER HOME: the separate user dun-acp runs as, a system
# user with its own home and no login shell (docs/dun-acp.md "Trust: the
# one elevation"). Run as root by `trust exec`, its sha256 pinned in the
# grant; nothing else on the machine changes. DUN_ROOT is for the tests
# only (trust exec's environment is clean: it is never set there).
set -eu
R=${DUN_ROOT:-}
fail() { echo "user-create: $*" >&2; exit 2; }
[ $# -eq 2 ] || fail "usage: user-create.sh USER HOME"
user=$1 home=$2
case $user in '' | [!a-z_]* | *[!a-z0-9_-]*) fail "$user is not a user name" ;; esac
[ ${#user} -le 32 ] || fail "$user is not a user name"
case $home in /?*) ;; *) fail "$home is not an absolute path" ;; esac
case $home in *[!A-Za-z0-9._/-]* | */../* | */.. | */./* | *//*) fail "$home: plain path characters only" ;; esac
if id -u "$user" >/dev/null 2>&1; then
  echo "$user exists already"
  exit 0
fi
case $(uname -s) in
  Linux)
    useradd --system --create-home --home-dir "$R$home" --shell /usr/sbin/nologin --user-group --comment dun-acp "$user"
    chmod 0750 "$R$home"
    ;;
  Darwin)
    # A hidden service user in 400..499, its own group of the same id.
    last=$(dscl . -list /Users UniqueID | awk '$2 >= 400 && $2 < 500 { print $2 }' | sort -n | tail -1)
    uid=$(( ${last:-399} + 1 ))
    [ "$uid" -lt 500 ] || fail "no free id in 400..499"
    dscl . -create "/Groups/$user" PrimaryGroupID "$uid"
    dscl . -create "/Users/$user"
    dscl . -create "/Users/$user" UniqueID "$uid"
    dscl . -create "/Users/$user" PrimaryGroupID "$uid"
    dscl . -create "/Users/$user" UserShell /usr/bin/false
    dscl . -create "/Users/$user" NFSHomeDirectory "$home"
    dscl . -create "/Users/$user" IsHidden 1
    mkdir -p "$R$home"
    chown "$user:$user" "$R$home"
    chmod 0750 "$R$home"
    ;;
  *) fail "not on $(uname -s)" ;;
esac
echo "created $user, home $home"
