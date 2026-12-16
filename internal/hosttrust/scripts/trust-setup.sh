#!/bin/sh
# trust-setup.sh: the one elevation of a separate-user install
# (docs/dun-acp.md "Trust: the one elevation"). install.sh --user runs it
# once as root (sudo, doas or pkexec; an admin prompt on a Mac); every
# later privileged step is a trust run of one of the scripts beside it,
# approved by the person, run by `trust exec`.
#
#   trust-setup.sh --person P --user U --trust BIN --dun-acp BIN --scripts DIR
#                  [--unit dun-acp] [--updates 0|1] [--every SECONDS]
#                  [--pair CODE --relay URL [--name NAME]] -- serve ARGS...
#   trust-setup.sh --link-only --person P --user U [--unit dun-acp]
#
# It installs `trust` (/usr/local/bin/trust) and the drain, creates U, puts
# dun-acp in U's home, pairs it as U, links trust (/etc/trust/exec-link.json:
# the gateway's trust link, the person's device key pinned for root runs on
# this host only, 15 minutes at most; then `trust exec --init` for the
# host's own key), installs the hardened service, the drain's path unit,
# and the sudoers line for the person (`trust exec ID` only: what runs is
# what the grant names, whoever calls it).
set -eu
R=${DUN_ROOT:-}
fail() { echo "trust-setup: $*" >&2; exit 2; }
person= user= trustbin= dunacp= dir= unit=dun-acp updates=1 every=3600 code= relay= name= linkonly=0
while [ $# -gt 0 ]; do
  case $1 in
    --person) person=$2; shift 2 ;;
    --user) user=$2; shift 2 ;;
    --trust) trustbin=$2; shift 2 ;;
    --dun-acp) dunacp=$2; shift 2 ;;
    --scripts) dir=$2; shift 2 ;;
    --unit) unit=$2; shift 2 ;;
    --updates) updates=$2; shift 2 ;;
    --every) every=$2; shift 2 ;;
    --pair) code=$2; shift 2 ;;
    --relay) relay=$2; shift 2 ;;
    --name) name=$2; shift 2 ;;
    --link-only) linkonly=1; shift ;;
    --) shift; break ;;
    *) fail "unknown option $1" ;;
  esac
done
[ "$(id -u)" = 0 ] || fail "run it as root (install.sh does, once)"
case $person in '' | [!a-z_]* | *[!a-z0-9_-]* | root) fail "--person: the account installing (not root)" ;; esac
case $user in '' | [!a-z_]* | *[!a-z0-9_-]* | root) fail "--user: the separate user's name" ;; esac
[ "$person" != "$user" ] || fail "--user is another account than yours"
case $unit in '' | *[!A-Za-z0-9._-]*) fail "--unit: letters, digits, . _ -" ;; esac

os=$(uname -s)
case $os in
  Linux) home=/var/lib/$user queue=/var/lib/dun-acp-trust/queue ;;
  Darwin) home=/var/$user queue=/var/db/dun-acp-trust/queue ;;
  *) fail "not on $os" ;;
esac
gateway=$home/.config/dun-acp
exe=$home/.local/bin/dun-acp
host=$(hostname -s 2>/dev/null || hostname)

as_user() {
  case $os in
    Linux) runuser -u "$user" -- env HOME="$home" DUN_ACP_HOME="$gateway" "$exe" "$@" ;;
    Darwin) sudo -u "$user" env HOME="$home" DUN_ACP_HOME="$gateway" "$exe" "$@" ;;
  esac
}

link() {
  mkdir -p "$R/etc/trust"
  chmod 0700 "$R/etc/trust"
  as_user trust link --host "$host" --queue "$queue" --person "$person" --unit "$unit" > "$R/etc/trust/exec-link.json.new" || {
    rm -f "$R/etc/trust/exec-link.json.new"
    echo "trust-setup: not linked yet: pair this host into your system, then run trust-setup.sh --link-only --person $person --user $user" >&2
    return 0
  }
  chmod 0600 "$R/etc/trust/exec-link.json.new"
  mv -f "$R/etc/trust/exec-link.json.new" "$R/etc/trust/exec-link.json"
  key=$(trust exec --init | sed -n 's/.*link key \([0-9a-f]\{64\}\).*/\1/p')
  [ -n "$key" ] || fail "trust exec --init printed no link key"
  as_user trust host-key "$key"
  echo "linked trust: root runs on $host need the person's approval"
}

if [ "$linkonly" = 1 ]; then
  link
  exit 0
fi

[ -f "$trustbin" ] || fail "--trust: the trust binary"
[ -f "$dunacp" ] || fail "--dun-acp: the dun-acp binary"
[ -f "$dir/user-create.sh" ] || fail "--scripts: the folder of trust's scripts (dun-acp trust scripts DIR)"
install -d -m 0755 "$R/usr/local/bin" "$R/usr/local/libexec"
install -o root -m 0755 "$trustbin" "$R/usr/local/bin/trust"
install -o root -m 0755 "$dir/trust-drain.sh" "$R/usr/local/libexec/dun-acp-trust-drain"

sh "$dir/user-create.sh" "$user" "$home"
install -d -o "$user" -g "$user" -m 0755 "$R$home/.local" "$R$home/.local/bin"
install -o "$user" -g "$user" -m 0755 "$dunacp" "$R$exe"
install -d -m 0755 "$R${queue%/*}"
install -d -o root -g "$user" -m 1730 "$R$queue"

if [ -n "$code" ]; then
  if [ -n "$name" ]; then as_user pair "$code" --relay "$relay" --name "$name"; else as_user pair "$code" --relay "$relay"; fi
fi
link

sh "$dir/service-install.sh" "$user" "$home" "$gateway" "$unit" "$updates" "$every" "$queue" -- "$@"

case $os in
  Linux)
    d=$R/etc/systemd/system
    printf '[Unit]\nDescription=Run the trust runs %s queued\n\n[Path]\nDirectoryNotEmpty=%s\nUnit=%s-trust.service\n\n[Install]\nWantedBy=multi-user.target\n' "$user" "$queue" "$unit" > "$d/$unit-trust.path"
    printf '[Unit]\nDescription=trust exec for each run %s queued\n\n[Service]\nType=oneshot\nExecStart=/usr/local/libexec/dun-acp-trust-drain %s\n' "$user" "$queue" > "$d/$unit-trust.service"
    chmod 0644 "$d/$unit-trust.path" "$d/$unit-trust.service"
    systemctl daemon-reload
    systemctl enable --now "$unit-trust.path"
    ;;
  Darwin)
    p=$R/Library/LaunchDaemons/com.iodesystems.$unit-trust.plist
    printf '<?xml version="1.0" encoding="UTF-8"?>\n<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">\n<plist version="1.0"><dict>\n<key>Label</key><string>com.iodesystems.%s-trust</string>\n<key>ProgramArguments</key><array><string>/usr/local/libexec/dun-acp-trust-drain</string><string>%s</string></array>\n<key>QueueDirectories</key><array><string>%s</string></array>\n</dict></plist>\n' "$unit" "$queue" "$queue" > "$p"
    chmod 0644 "$p"
    launchctl bootout "system/com.iodesystems.$unit-trust" 2>/dev/null || true
    launchctl bootstrap system "$p"
    ;;
esac

if [ -d "$R/etc/sudoers.d" ]; then
  s=$R/etc/sudoers.d/trust-exec
  printf '# trust exec, for %s (dun-acp trust-setup.sh): it runs only what a grant the\n# person approved names, checked by the pinned key; the ID is all a caller gives.\n%s ALL=(root) NOPASSWD: /usr/local/bin/trust exec *\n' "$person" "$person" > "$s.new"
  visudo -cf "$s.new" >/dev/null || { rm -f "$s.new"; fail "visudo refused the sudoers line"; }
  chmod 0440 "$s.new"
  mv -f "$s.new" "$s"
fi
echo "dun-acp runs as $user; privileged steps are trust runs the person approves"
