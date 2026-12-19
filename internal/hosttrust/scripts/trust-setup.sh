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
#   trust-setup.sh --move-home DIR --person P --user U --trust BIN
#                  --dun-acp BIN --scripts DIR [--unit dun-acp] -- serve ARGS...
#
# --move-home DIR moves a host that is already paired and runs as its
# person to the separate user, in place: DIR (the person's DUN_ACP_HOME)
# is moved to the user's home and chowned to it, the system keys go with
# it, and nothing pairs again (no --pair with --move-home: the host keeps
# its pairing, its name and its label).
#
# It installs `trust` (/usr/local/bin/trust), creates U, puts dun-acp in
# U's home, pairs it as U, links trust (/etc/trust/exec-link.json: the
# gateway's trust link, the system's device keys pinned for root runs on
# this host only, 15 minutes at most, and the queue; then `trust exec
# --init --json` for the host's own key), installs the hardened service,
# the queue's path unit (`trust exec --drain QUEUE`, root's claimer), and
# the sudoers line for the person (`trust exec ID` only: what runs is what
# the grant names, whoever calls it).
set -eu
R=${DUN_ROOT:-}
fail() { echo "trust-setup: $*" >&2; exit 2; }
person= user= trustbin= dunacp= dir= unit=dun-acp updates=1 every=3600 code= relay= name= linkonly=0 movehome=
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
    --move-home) [ $# -ge 2 ] || fail "--move-home needs the folder"; movehome=$2; shift 2 ;;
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

if [ -n "$movehome" ]; then
  case $movehome in
    /?*) ;;
    *) fail "--move-home: an absolute path, the person's DUN_ACP_HOME" ;;
  esac
  case $movehome in
    */ | */../* | */.. | */./* | *//*) fail "--move-home: $movehome" ;;
    *[!A-Za-z0-9._/-]*) fail "--move-home: $movehome: plain path characters only" ;;
  esac
  [ -z "$code" ] || fail "--move-home pairs nothing: the host keeps its pairing (leave --pair out)"
  [ -z "$name" ] || fail "--move-home names nothing: the host keeps its name (leave --name out)"
  [ "$linkonly" = 0 ] || fail "--move-home is the whole elevation, not --link-only"
  [ "$movehome" != "$gateway" ] || fail "--move-home is already the user's home"
  # mv onto an existing folder would nest the home inside it.
  [ ! -e "$R$gateway" ] && [ ! -L "$R$gateway" ] || fail "--move-home: $gateway already exists: the user has a gateway home (move or remove it first)"
fi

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
  init=$(trust exec --init --json) || fail "trust exec --init failed"
  [ -n "$init" ] || fail "trust exec --init --json printed nothing"
  as_user trust host-key "$init"
  echo "linked trust: root runs on $host need the person's approval"
}

if [ "$linkonly" = 1 ]; then
  link
  exit 0
fi

[ -f "$trustbin" ] || fail "--trust: the trust binary"
[ -f "$dunacp" ] || fail "--dun-acp: the dun-acp binary"
[ -f "$dir/user-create.sh" ] || fail "--scripts: the folder of trust's scripts (dun-acp trust scripts DIR)"
install -d -m 0755 "$R/usr/local/bin"
install -o root -m 0755 "$trustbin" "$R/usr/local/bin/trust"

sh "$dir/user-create.sh" "$user" "$home"
install -d -o "$user" -g "$user" -m 0755 "$R$home/.local" "$R$home/.local/bin"
install -o "$user" -g "$user" -m 0755 "$dunacp" "$R$exe"
install -d -m 0755 "$R${queue%/*}"
install -d -o root -g "$user" -m 1730 "$R$queue"

if [ -n "$movehome" ]; then
  # The in-place move: the person's gateway home — the pairing's keys,
  # the system log, the sessions — moves to the separate user's home and
  # is chowned to it. Nothing pairs again: the host keeps its identity.
  [ -d "$R$movehome" ] || fail "--move-home: $movehome is not a folder on this machine"
  # The person's own gateway units stop before the home moves: a unit
  # left running serves a home that has moved, and two gateways would
  # share one identity. All three the install writes are stopped — the
  # service, the update oneshot (an in-flight `dun-acp update` would act
  # on the home being mv'd), and the timer. Best effort — a host installed
  # with --no-service has none, and the move does not fail on it.
  # `systemctl --user -M "$person@"` reaches the person's manager: man
  # systemctl, -M user@ implies .host, "useful to connect to a specific
  # user's user bus".
  case $os in
    Linux)
      systemctl --user -M "$person@" stop "$unit.service" "$unit-update.service" "$unit-update.timer" 2>/dev/null || true
      systemctl --user -M "$person@" disable "$unit.service" "$unit-update.service" "$unit-update.timer" 2>/dev/null || true
      ;;
    Darwin)
      puid=$(id -u "$person" 2>/dev/null) || puid=
      if [ -n "$puid" ]; then
        for l in "com.iodesystems.$unit" "com.iodesystems.$unit-update"; do
          launchctl bootout "gui/$puid/$l" 2>/dev/null || true
          launchctl disable "gui/$puid/$l" 2>/dev/null || true
        done
      fi
      ;;
  esac
  install -d -o "$user" -g "$user" -m 0755 "$R$home/.config"
  mv "$R$movehome" "$R$gateway"
  chown -R "$user:$user" "$R$gateway"
elif [ -n "$code" ]; then
  if [ -n "$name" ]; then as_user pair "$code" --relay "$relay" --name "$name"; else as_user pair "$code" --relay "$relay"; fi
fi
link

sh "$dir/service-install.sh" "$user" "$home" "$gateway" "$unit" "$updates" "$every" "$queue" -- "$@"

case $os in
  Linux)
    d=$R/etc/systemd/system
    printf '[Unit]\nDescription=Run the trust runs %s queued\n\n[Path]\nDirectoryNotEmpty=%s\nUnit=%s-trust.service\n\n[Install]\nWantedBy=multi-user.target\n' "$user" "$queue" "$unit" > "$d/$unit-trust.path"
    printf '[Unit]\nDescription=trust exec for each run %s queued\n\n[Service]\nType=oneshot\nExecStart=/usr/local/bin/trust exec --drain %s\n' "$user" "$queue" > "$d/$unit-trust.service"
    chmod 0644 "$d/$unit-trust.path" "$d/$unit-trust.service"
    systemctl daemon-reload
    systemctl enable --now "$unit-trust.path"
    ;;
  Darwin)
    p=$R/Library/LaunchDaemons/com.iodesystems.$unit-trust.plist
    printf '<?xml version="1.0" encoding="UTF-8"?>\n<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">\n<plist version="1.0"><dict>\n<key>Label</key><string>com.iodesystems.%s-trust</string>\n<key>ProgramArguments</key><array><string>/usr/local/bin/trust</string><string>exec</string><string>--drain</string><string>%s</string></array>\n<key>QueueDirectories</key><array><string>%s</string></array>\n</dict></plist>\n' "$unit" "$queue" "$queue" > "$p"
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
