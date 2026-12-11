#!/bin/sh
# Install dun-acp as a host of your system and pair it (docs/relay.md "The
# app, hostless, and adding hosts"). The app shows the line to run:
#
#   curl -fsSL https://<app>/install.sh | sh -s -- --pair 7-guitar-orbit-velvet --relay https://<app>
#
# It downloads dun-acp for this OS and CPU from the release, checks its
# sha256 against the release manifest, installs it to ~/.local/bin
# (DUN_INSTALL_DIR overrides), pairs it with the waiting app (dun-acp pair),
# and starts it as a user service (systemd --user with linger, or launchd
# on a Mac) that dials the relay. No root, no open port.
#
# Options:
#   --pair CODE         the code the app shows (required)
#   --relay URL         the relay (the app's address) (required)
#   --name NAME         this host's name in the system (default: the host's)
#   --release-url URL   where dun-manifest.json and dun-acp_<os>_<arch>.tar.gz
#                       are (default: the latest GitHub release; file:// works)
#   --binary PATH       install this dun-acp instead of downloading one (a
#                       local build, for testing: nothing is verified)
#   --no-service        install and pair, but start no service; print how
#
# DUN_ACP_HOME sets the gateway's home (default ~/.config/dun-acp).
set -eu

dir=${DUN_INSTALL_DIR:-$HOME/.local/bin}
release=https://github.com/IodeSystems/dun/releases/latest/download
code= relay= name= binary= service=1

fail() { echo "install.sh: $*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case $1 in
    --pair) [ $# -ge 2 ] || fail "--pair needs the code"; code=$2; shift 2 ;;
    --relay) [ $# -ge 2 ] || fail "--relay needs a URL"; relay=$2; shift 2 ;;
    --name) [ $# -ge 2 ] || fail "--name needs a name"; name=$2; shift 2 ;;
    --release-url) [ $# -ge 2 ] || fail "--release-url needs a URL"; release=$2; shift 2 ;;
    --binary) [ $# -ge 2 ] || fail "--binary needs a path"; binary=$2; shift 2 ;;
    --no-service) service=0; shift ;;
    *) fail "unknown option $1 (see the top of this script)" ;;
  esac
done
[ -n "$code" ] || fail "--pair CODE is required: the app shows it under Add a host"
[ -n "$relay" ] || fail "--relay URL is required"
case $code in
  *[!a-z0-9-]*) fail "a code is a number and words joined by '-', e.g. 7-guitar-orbit-velvet" ;;
esac
case $relay in
  http://* | https://*) ;;
  *) fail "--relay is an http:// or https:// URL" ;;
esac
case $relay in
  *[!A-Za-z0-9.:/_~%-]*) fail "--relay $relay: unexpected characters in the URL" ;;
esac
case $name in
  *[!A-Za-z0-9._-]*) fail "--name: letters, digits, '.', '_' and '-'" ;;
esac

case $(uname -s) in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) fail "no release for $(uname -s); build from source: https://github.com/IodeSystems/dun" ;;
esac
case $(uname -m) in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) fail "no release for $(uname -m); build from source: https://github.com/IodeSystems/dun" ;;
esac
plat=${os}_${arch}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

if [ -n "$binary" ]; then
  [ -x "$binary" ] || fail "--binary $binary is not an executable file"
  echo "installing the local build $binary (not verified: --binary is for testing)"
  cp "$binary" "$tmp/dun-acp"
else
  if command -v curl >/dev/null 2>&1; then
    get() { curl -fsSL -o "$2" "$1"; }
  elif command -v wget >/dev/null 2>&1; then
    get() { wget -qO "$2" "$1"; }
  else
    fail "needs curl or wget"
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    sum() { sha256sum "$1" | cut -d' ' -f1; }
  elif command -v shasum >/dev/null 2>&1; then
    sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
  else
    fail "needs sha256sum or shasum"
  fi
  get "$release/dun-manifest.json" "$tmp/manifest.json" || fail "could not download the release manifest from $release"
  # The manifest (tools/mkmanifest) lists each artifact's files by platform:
  # "artifacts": {"dun-acp": {"files": {"linux_amd64": {"sha256": …}}}}.
  want=$(awk -v plat="\"$plat\"" '
    /"dun-acp": *\{/ { inart = 1; next }
    inart && index($0, plat) && /\{/ { inplat = 1; next }
    inart && inplat && /"sha256"/ { gsub(/.*"sha256": *"|".*/, ""); print; exit }
  ' "$tmp/manifest.json")
  [ -n "$want" ] || fail "the release manifest lists no dun-acp for $plat"
  get "$release/dun-acp_$plat.tar.gz" "$tmp/dun-acp.tar.gz" || fail "could not download dun-acp_$plat.tar.gz"
  got=$(sum "$tmp/dun-acp.tar.gz")
  [ "$got" = "$want" ] || fail "sha256 mismatch for dun-acp_$plat.tar.gz: got $got, the manifest says $want"
  echo "dun-acp_$plat.tar.gz: sha256 $got matches the manifest"
  tar -xzf "$tmp/dun-acp.tar.gz" -C "$tmp" dun-acp
fi

mkdir -p "$dir"
install -m 755 "$tmp/dun-acp" "$dir/dun-acp"
echo "installed $dir/dun-acp"

echo "pairing with code $code through $relay; confirm it in the app"
if [ -n "$name" ]; then
  "$dir/dun-acp" pair "$code" --relay "$relay" --name "$name"
else
  "$dir/dun-acp" pair "$code" --relay "$relay"
fi

home_env=
if [ -n "${DUN_ACP_HOME:-}" ]; then home_env=$DUN_ACP_HOME; fi
args="serve --relay $relay"
if [ -n "$name" ]; then args="$args --name $name"; fi

if [ "$service" = 0 ]; then
  echo "paired. Start it with:"
  if [ -n "$home_env" ]; then
    echo "  DUN_ACP_HOME=$home_env $dir/dun-acp $args"
  else
    echo "  $dir/dun-acp $args"
  fi
  exit 0
fi

case $os in
  linux)
    command -v systemctl >/dev/null 2>&1 || fail "paired, but no systemctl to start the service: run $dir/dun-acp $args"
    unit=$HOME/.config/systemd/user/dun-acp.service
    mkdir -p "$(dirname "$unit")"
    {
      echo "[Unit]"
      echo "Description=dun-acp host (paired with $relay)"
      echo "After=network-online.target"
      echo
      echo "[Service]"
      if [ -n "$home_env" ]; then echo "Environment=DUN_ACP_HOME=$home_env"; fi
      echo "ExecStart=$dir/dun-acp $args"
      echo "Restart=on-failure"
      echo "RestartSec=5"
      echo
      echo "[Install]"
      echo "WantedBy=default.target"
    } > "$unit"
    systemctl --user daemon-reload
    systemctl --user enable --now dun-acp.service
    loginctl enable-linger "$(id -un)" 2>/dev/null || echo "note: loginctl enable-linger failed; the service stops when you log out"
    echo "started: systemctl --user status dun-acp"
    ;;
  darwin)
    plist=$HOME/Library/LaunchAgents/com.iodesystems.dun-acp.plist
    mkdir -p "$(dirname "$plist")"
    {
      echo '<?xml version="1.0" encoding="UTF-8"?>'
      echo '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">'
      echo '<plist version="1.0"><dict>'
      echo '<key>Label</key><string>com.iodesystems.dun-acp</string>'
      echo '<key>ProgramArguments</key><array>'
      echo "<string>$dir/dun-acp</string>"
      for a in $args; do echo "<string>$a</string>"; done
      echo '</array>'
      if [ -n "$home_env" ]; then
        echo "<key>EnvironmentVariables</key><dict><key>DUN_ACP_HOME</key><string>$home_env</string></dict>"
      fi
      echo '<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>'
      echo '</dict></plist>'
    } > "$plist"
    launchctl unload "$plist" 2>/dev/null || true
    launchctl load -w "$plist"
    echo "started: launchctl list com.iodesystems.dun-acp"
    ;;
esac
