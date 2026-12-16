#!/bin/sh
# service-install.sh USER HOME GATEWAY UNIT UPDATES EVERY QUEUE -- SERVE ARGS...
#
# The separate user's gateway as a system service (docs/dun-acp.md "Trust:
# the one elevation"). On Linux, systemd units in /etc/systemd/system:
#
#   UNIT.service          the gateway as USER, sandboxed (below)
#   UNIT-restart.path     restarts it when its binary changes (dun-acp
#   UNIT-restart.service  update, as USER, replaces it; USER cannot restart
#                         a system unit and needs no trust run to)
#   UNIT-update.service   with UPDATES 1: dun-acp update as USER, sandboxed
#   UNIT-update.timer     every EVERY seconds
#
# The sandbox: NoNewPrivileges (nothing it starts gains a privilege: no
# sudo, no setuid), ProtectSystem=strict (the system read-only but its home
# and the trust queue), ProtectHome=tmpfs (every home hidden; the granted
# folders come back with BindPaths= in UNIT.service.d/grants.conf, written
# by folder-grant.sh), PrivateTmp, and the kernel's knobs out of reach.
#
# On a Mac, a launchd daemon with UserName: launchd has no sandbox like
# this, so there the separate user and the folders' ACLs are the isolation.
set -eu
R=${DUN_ROOT:-}
fail() { echo "service-install: $*" >&2; exit 2; }
[ $# -ge 8 ] || fail "usage: service-install.sh USER HOME GATEWAY UNIT UPDATES EVERY QUEUE -- serve ARGS..."
user=$1 home=$2 gateway=$3 unit=$4 updates=$5 every=$6 queue=$7
shift 7
[ "$1" = -- ] || fail "the gateway's arguments follow --"
shift
[ "${1:-}" = serve ] || fail "the gateway's command is serve"
case $user in '' | [!a-z_]* | *[!a-z0-9_-]* | root) fail "$user is not the separate user" ;; esac
case $unit in '' | *[!A-Za-z0-9._-]*) fail "$unit is not a unit name" ;; esac
case $updates in 0 | 1) ;; *) fail "UPDATES is 0 or 1" ;; esac
case $every in '' | *[!0-9]*) fail "EVERY is seconds" ;; esac
[ "$every" -ge 60 ] || fail "EVERY is a minute or more"
for p in "$home" "$gateway" "$queue"; do
  case $p in /?*) ;; *) fail "$p is not an absolute path" ;; esac
  case $p in *[!A-Za-z0-9._/-]* | */../* | */.. | *//*) fail "$p: plain path characters only" ;; esac
done
for w in "$@"; do
  case $w in '' | *[!A-Za-z0-9._:/=@+,-]*) fail "the gateway's argument $w: plain characters only" ;; esac
done
exe=$home/.local/bin/dun-acp
[ -x "$R$exe" ] || fail "$exe is not installed (build-install.sh, or the setup)"

# hardening is the [Service] sandbox, the same for the gateway and its
# update (what the host's security overview lists).
hardening() {
  cat <<HARD
User=$user
Group=$user
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=tmpfs
ReadWritePaths=$home $queue
PrivateTmp=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
LockPersonality=yes
UMask=0077
HARD
}

env_lines() {
  printf 'Environment=HOME=%s\nEnvironment=DUN_ACP_HOME=%s\nWorkingDirectory=%s\n' "$home" "$gateway" "$home"
}

linux() {
  d=$R/etc/systemd/system
  mkdir -p "$d/$unit.service.d"
  {
    printf '[Unit]\nDescription=dun-acp as %s\nAfter=network-online.target\nWants=network-online.target\n\n[Service]\n' "$user"
    env_lines
    printf 'ExecStart=%s %s\nRestart=always\nRestartSec=5\n' "$exe" "$*"
    hardening
    printf '\n[Install]\nWantedBy=multi-user.target\n'
  } > "$d/$unit.service"
  [ -e "$d/$unit.service.d/grants.conf" ] || printf '# The folders granted to %s (folder-grant.sh).\n[Service]\n' "$user" > "$d/$unit.service.d/grants.conf"
  printf '[Unit]\nDescription=Restart %s.service when its binary changes\n\n[Path]\nPathChanged=%s\nUnit=%s-restart.service\n\n[Install]\nWantedBy=multi-user.target\n' "$unit" "$exe" "$unit" > "$d/$unit-restart.path"
  printf '[Unit]\nDescription=Restart %s.service onto its new binary\n\n[Service]\nType=oneshot\nExecStartPre=sleep 10\nExecStart=systemctl try-restart %s.service\n' "$unit" "$unit" > "$d/$unit-restart.service"
  if [ "$updates" = 1 ]; then
    {
      printf '[Unit]\nDescription=Install the newest signed dun-acp release for %s\nAfter=network-online.target\nWants=network-online.target\n\n[Service]\nType=oneshot\n' "$user"
      env_lines
      printf 'ExecStart=%s update --restart none\n' "$exe"
      hardening
    } > "$d/$unit-update.service"
    printf '[Unit]\nDescription=Check for a new signed dun-acp release\n\n[Timer]\nOnBootSec=5min\nOnUnitActiveSec=%ss\nRandomizedDelaySec=5min\nPersistent=true\n\n[Install]\nWantedBy=timers.target\n' "$every" > "$d/$unit-update.timer"
  fi
  chmod 0644 "$d/$unit.service" "$d/$unit-restart.path" "$d/$unit-restart.service" "$d/$unit.service.d/grants.conf"
  systemctl daemon-reload
  systemctl enable "$unit.service" "$unit-restart.path"
  systemctl restart "$unit.service"
  systemctl start "$unit-restart.path"
  if [ "$updates" = 1 ]; then systemctl enable --now "$unit-update.timer"; fi
}

xml() { printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }

darwin() {
  d=$R/Library/LaunchDaemons
  label=com.iodesystems.$unit
  mkdir -p "$d"
  {
    printf '<?xml version="1.0" encoding="UTF-8"?>\n<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">\n<plist version="1.0"><dict>\n'
    printf '<key>Label</key><string>%s</string>\n<key>UserName</key><string>%s</string>\n<key>ProgramArguments</key><array>\n' "$label" "$user"
    printf '<string>%s</string>\n' "$(xml "$exe")"
    for w in "$@"; do printf '<string>%s</string>\n' "$(xml "$w")"; done
    printf '</array>\n<key>EnvironmentVariables</key><dict><key>DUN_ACP_HOME</key><string>%s</string><key>HOME</key><string>%s</string></dict>\n' "$(xml "$gateway")" "$(xml "$home")"
    printf '<key>WorkingDirectory</key><string>%s</string>\n<key>Umask</key><integer>63</integer>\n<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>\n</dict></plist>\n' "$(xml "$home")"
  } > "$d/$label.plist"
  chmod 0644 "$d/$label.plist"
  launchctl bootout "system/$label" 2>/dev/null || true
  launchctl bootstrap system "$d/$label.plist"
}

case $(uname -s) in
  Linux) linux "$@" ;;
  Darwin) darwin "$@" ;;
  *) fail "not on $(uname -s)" ;;
esac
echo "installed $unit as $user"
