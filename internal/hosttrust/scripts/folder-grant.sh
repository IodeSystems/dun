#!/bin/sh
# folder-grant.sh USER PERSON FOLDER UNIT: lets the separate user USER work
# in FOLDER, one of PERSON's (docs/dun-acp.md "Trust: the one elevation").
#
# FOLDER is confined before anything changes:
#   - absolute and plain (letters, digits, . _ - /; no .., no //), so it is
#     one word for an ACL and for systemd's BindPaths=;
#   - inside PERSON's home (not the home itself), or outside it a folder
#     PERSON owns that is not under a system folder;
#   - no symbolic link anywhere on it, from / down: a link could lead the
#     grant anywhere (give the folder itself);
#   - a folder, owned by PERSON;
#   - never where credentials live (~/.ssh, ~/.gnupg, ~/.aws, …) or
#     dun-acp's own config.
# Then: an ACL giving USER rwX on it (and by default on what is made in
# it), --x on the folders above it that PERSON owns (to reach it), its
# BindPaths= line in UNIT.service.d/grants.conf, and a restart of the
# gateway (running turns stop; sessions come back from their logs).
set -eu
R=${DUN_ROOT:-}
fail() { echo "folder-grant: $*" >&2; exit 2; }
[ $# -eq 4 ] || fail "usage: folder-grant.sh USER PERSON FOLDER UNIT"
user=$1 person=$2 p=$3 unit=$4
case $user in '' | [!a-z_]* | *[!a-z0-9_-]* | root) fail "$user is not the separate user" ;; esac
case $person in '' | [!a-z_]* | *[!a-z0-9_-]* | root) fail "$person is not a person's account" ;; esac
case $unit in '' | *[!A-Za-z0-9._-]*) fail "$unit is not a unit name" ;; esac
case $p in /?*) ;; *) fail "a folder is an absolute path" ;; esac
case $p in *[!A-Za-z0-9._/-]* | */../* | */.. | */./* | */. | *//* | */) fail "$p: plain path characters only (no spaces, no .., no trailing /)" ;; esac

os=$(uname -s)
case $os in
  Linux) home=$(getent passwd "$person" | cut -d: -f6) ;;
  Darwin) home=$(dscl . -read "/Users/$person" NFSHomeDirectory | awk '{ print $2 }') ;;
  *) fail "not on $os" ;;
esac
[ -n "$home" ] || fail "no account $person"
uid=$(id -u "$person")
owner() {
  case $os in
    Linux) stat -c %u "$R$1" ;;
    Darwin) stat -f %u "$R$1" ;;
  esac
}

case $p in
  "$home") fail "not the whole home: pick a folder in it" ;;
  "$home"/*)
    rel=${p#"$home"/}
    for d in .ssh .gnupg .aws .azure .kube .docker .password-store .pki .mozilla .thunderbird .netrc .git-credentials \
      .config/gcloud .config/gh .config/google-chrome .config/chromium .config/BraveSoftware .config/dun-acp .config/dun .config/op \
      .local/share/keyrings .local/share/dun-acp Library; do
      case $rel in "$d" | "$d"/*) fail "$p holds credentials or dun-acp's own config: it is never granted" ;; esac
    done
    ;;
  *)
    for d in /bin /boot /dev /etc /lib /lib32 /lib64 /libx32 /opt /proc /root /run /sbin /sys /usr /var /home /Users \
      /System /Library /Applications /private /cores /Volumes; do
      case $p in "$d" | "$d"/*) fail "only a folder in your home, or one you own outside the system's folders, can be granted" ;; esac
    done
    ;;
esac

# No link on the way down; a folder at the end.
cur=
rest=${p#/}
while [ -n "$rest" ]; do
  part=${rest%%/*}
  case $rest in */*) rest=${rest#*/} ;; *) rest= ;; esac
  cur=$cur/$part
  [ ! -L "$R$cur" ] || fail "$cur is a symbolic link: give the folder itself"
  [ -e "$R$cur" ] || fail "$cur does not exist"
done
[ -d "$R$p" ] || fail "$p is not a folder"
[ "$(owner "$p")" = "$uid" ] || fail "$p is not $person's"

# The folders above it that are the person's, to pass through.
ups=
d=${p%/*}
while [ -n "$d" ] && [ "$(owner "$d")" = "$uid" ]; do
  ups="$d $ups"
  [ "$d" != "$home" ] || break
  d=${d%/*}
done

case $os in
  Linux)
    setfacl -R -P -m "u:$user:rwX" "$R$p"
    setfacl -R -P -d -m "u:$user:rwX" "$R$p"
    for d in $ups; do setfacl -m "u:$user:--x" "$R$d"; done
    g=$R/etc/systemd/system/$unit.service.d/grants.conf
    [ -e "$g" ] || fail "$unit.service is not installed"
    grep -qxF "BindPaths=$p" "$g" || printf 'BindPaths=%s\n' "$p" >> "$g"
    systemctl daemon-reload
    # In 10 s, once trust exec has reported this run over the gateway's link.
    systemd-run --no-block --on-active=10 --unit="$unit-regrant-$$" systemctl try-restart "$unit.service"
    ;;
  Darwin)
    chmod -R +a "$user allow list,add_file,search,add_subdirectory,delete_child,readattr,writeattr,readextattr,writeextattr,readsecurity,file_inherit,directory_inherit" "$R$p"
    for d in $ups; do chmod +a "$user allow search" "$R$d"; done
    launchctl kickstart -k "system/com.iodesystems.$unit" || true
    ;;
esac
echo "granted $p to $user"
