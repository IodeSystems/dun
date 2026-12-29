#!/bin/sh
# Install dun-acp as a host of your system and pair it (docs/relay.md "The
# app, hostless, and adding hosts"). The app shows the line to run:
#
#   curl -fsSL https://<app>/install.sh | sh -s -- --pair 7-guitar-orbit-velvet --relay https://<app>
#
# It downloads the release manifest (dun-manifest.json) and its minisign
# signature, checks the signature with dun's release key (below: the key the
# serving dun-acp pins), then downloads dun-acp for this OS and CPU and checks
# its sha256 and size against the signed manifest. Only then does anything
# run: it installs to ~/.local/bin (DUN_INSTALL_DIR overrides), with
# dun-acp.release.json beside it (the install record dun-acp's own update
# writes: the release, the build and commit the manifest names, the
# archive's sha256; with --user, dun-acp's first update check writes it),
# pairs with
# the waiting app (dun-acp pair), and starts it as a user service (systemd
# --user with linger, or launchd on a Mac) that dials the relay, with a timer
# that installs each new signed release (dun-acp update). No root, no open
# port.
#
# The signature is checked by minisign when it is on PATH, else by openssl
# (Ed25519 and BLAKE2b-512: OpenSSL 1.1.1 or later). The downloaded dun-acp
# never checks itself: a binary that is not yet verified proves nothing. With
# neither tool it stops and says how to get minisign. (docs/relay.md
# "Updating", install.sh's check.)
#
# Options:
#   --pair CODE         the code the app shows (required)
#   --relay URL         the relay (the app's address) (required)
#   --name NAME         this host's name in the system (default: the host's)
#   --release-url URL   where dun-manifest.json(.minisig) and
#                       dun-acp_<os>_<arch>.tar.gz are (default: the latest
#                       GitHub release; file:// works). The signature, not
#                       the URL, is what is trusted.
#   --binary PATH       install this dun-acp instead of downloading one (a
#                       local build, for testing: nothing is verified)
#   --no-service        install and pair, but start no service; print how
#   --no-update         a service, but no update timer
#   --user NAME         run dun-acp as NAME, a separate user of its own (the
#                       recommended install: "dun"). It asks for root ONCE
#                       (sudo, doas or pkexec; your password on a Mac): that
#                       one elevation creates NAME, installs dun-acp in its
#                       home as a hardened system service, and sets up trust
#                       (agentkit's trust exec, pinned to your device), so
#                       every later privileged step (a folder granted to
#                       NAME, a restart) is a run you approve in the desk.
#                       Without --user, dun-acp runs as you, with no root at
#                       all: simpler, and less isolated (its agents reach
#                       everything your account can). docs/dun-acp.md
#                       "Trust: the one elevation".
#   --trust PATH        with --binary: the trust binary to install
#   --move-home DIR     with --user: move a host that is already paired
#                       and runs as you, in place, to the separate user:
#                       DIR (your DUN_ACP_HOME, default ~/.config/dun-acp)
#                       is moved to the user's home and chowned to it, the
#                       system keys go with it, and nothing pairs again
#                       (--pair is left out). The host keeps its name and
#                       label. docs/dun-acp.md "Trust: the one elevation".
#
# DUN_ACP_HOME sets the gateway's home (default ~/.config/dun-acp).
set -eu

dir=${DUN_INSTALL_DIR:-$HOME/.local/bin}
release=https://github.com/IodeSystems/dun/releases/latest/download
code= relay= name= binary= service=1 updates=1 user= trustbin= movehome=
# dun's release keys (minisign public keys, base64), filled in by the
# dun-acp that serves this script; more than one while a key rotates.
keys='__DUN_RELEASE_KEYS__'

fail() { echo "install.sh: $*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case $1 in
    --pair) [ $# -ge 2 ] || fail "--pair needs the code"; code=$2; shift 2 ;;
    --relay) [ $# -ge 2 ] || fail "--relay needs a URL"; relay=$2; shift 2 ;;
    --name) [ $# -ge 2 ] || fail "--name needs a name"; name=$2; shift 2 ;;
    --release-url) [ $# -ge 2 ] || fail "--release-url needs a URL"; release=$2; shift 2 ;;
    --binary) [ $# -ge 2 ] || fail "--binary needs a path"; binary=$2; shift 2 ;;
    --no-service) service=0; shift ;;
    --no-update) updates=0; shift ;;
    --user) [ $# -ge 2 ] || fail "--user needs a name"; user=$2; shift 2 ;;
    --trust) [ $# -ge 2 ] || fail "--trust needs a path"; trustbin=$2; shift 2 ;;
    --move-home) [ $# -ge 2 ] || fail "--move-home needs the folder"; movehome=$2; shift 2 ;;
    *) fail "unknown option $1 (see the top of this script)" ;;
  esac
done
if [ -n "$movehome" ]; then
  [ -n "$user" ] || fail "--move-home needs --user NAME: it moves the host to the separate user"
  [ -z "$code" ] || fail "--move-home pairs nothing: the host keeps its pairing (leave --pair out)"
  case $movehome in
    *[!A-Za-z0-9._/-]* | */ | */.. | */../* | */./* | *//* | [!/]*) fail "--move-home: an absolute plain path (DIR, the person's DUN_ACP_HOME)" ;;
  esac
else
  [ -n "$code" ] || fail "--pair CODE is required: the app shows it under Add a host"
fi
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
case $user in
  "") ;;
  [!a-z_]* | *[!a-z0-9_-]*) fail "--user: a user name (lowercase letters, digits, '_' and '-'), e.g. dun" ;;
  "$(id -un)") fail "--user is a user of dun-acp's own, not you (leave --user out to run it as you)" ;;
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

# verify_minisign KEY FILE SIG: prints the trusted comment when the signature
# (and the trusted comment's own signature) verify with KEY.
verify_minisign() {
  minisign -V -m "$2" -x "$3" -P "$1" -Q 2>/dev/null
}

# verify_openssl KEY FILE SIG: the same check as minisign's, with openssl:
# the key id, the Ed25519 signature over FILE's BLAKE2b-512 ("ED") or over
# FILE ("Ed"), and the global signature over the signature and the trusted
# comment. Prints the trusted comment.
verify_openssl() {
  w=$tmp/verify
  rm -rf "$w" && mkdir "$w"
  b64d() { openssl base64 -d -A; }
  hex() { od -An -tx1 | tr -d ' \n'; }
  slice() { dd if="$1" bs=1 skip="$2" count="$3" 2>/dev/null; }
  printf %s "$1" | b64d > "$w/key" 2>/dev/null || return 1
  [ "$(wc -c < "$w/key" | tr -d ' ')" = 42 ] || return 1
  sigline=$(sed -n 2p "$3" | tr -d '\r')
  trusted=$(sed -n 3p "$3" | tr -d '\r')
  global=$(sed -n 4p "$3" | tr -d '\r')
  case $trusted in
    "trusted comment: "*) trusted=${trusted#trusted comment: } ;;
    *) return 1 ;;
  esac
  printf %s "$sigline" | b64d > "$w/sig" 2>/dev/null || return 1
  [ "$(wc -c < "$w/sig" | tr -d ' ')" = 74 ] || return 1
  [ "$(slice "$w/key" 2 8 | hex)" = "$(slice "$w/sig" 2 8 | hex)" ] || return 1
  # An Ed25519 SubjectPublicKeyInfo: a fixed 12-byte prefix (base64
  # MCowBQYDK2VwAyEA, no padding) and the 32-byte key.
  {
    echo "-----BEGIN PUBLIC KEY-----"
    printf 'MCowBQYDK2VwAyEA%s\n' "$(slice "$w/key" 10 32 | openssl base64 -A)"
    echo "-----END PUBLIC KEY-----"
  } > "$w/pub.pem"
  slice "$w/sig" 10 64 > "$w/sig.bin"
  case $(slice "$w/sig" 0 2) in
    ED) openssl dgst -blake2b512 -binary "$2" > "$w/msg" 2>/dev/null || return 1 ;;
    Ed) cp "$2" "$w/msg" ;;
    *) return 1 ;;
  esac
  openssl pkeyutl -verify -pubin -inkey "$w/pub.pem" -rawin -in "$w/msg" -sigfile "$w/sig.bin" >/dev/null 2>&1 || return 1
  { cat "$w/sig.bin"; printf %s "$trusted"; } > "$w/gmsg"
  printf %s "$global" | b64d > "$w/gsig" 2>/dev/null || return 1
  openssl pkeyutl -verify -pubin -inkey "$w/pub.pem" -rawin -in "$w/gmsg" -sigfile "$w/gsig" >/dev/null 2>&1 || return 1
  printf '%s\n' "$trusted"
}

# openssl_ok: this openssl can do the check (Ed25519 with -rawin, BLAKE2b):
# it verifies a known signature of minisign's own test vector.
openssl_ok() {
  command -v openssl >/dev/null 2>&1 || return 1
  printf test > "$tmp/vec"
  printf '%s\n' "untrusted comment: signature from minisign secret key" \
    "RUQf6LRCGA9i559r3g7V1qNyJDApGip8MfqcadIgT9CuhV3EMhHoN1mGTkUidF/z7SrlQgXdy8ofjb7bNJJylDOocrCo8KLzZwo=" \
    "trusted comment: timestamp:1635443258	file:test	hashed" \
    "/cj37GK60vryibFn+ftOgbCvW9NKhKYgjVpFFQUcWPAnjO23wrvVDTt7cloNC06maoBli9q6qwZDXXoaxweICQ==" > "$tmp/vec.minisig"
  verify_openssl RWQf6LRCGA9i53mlYecO4IzT51TGPpvWucNSCh1CBM0QTaLn73Y7GFO3 "$tmp/vec" "$tmp/vec.minisig" >/dev/null
}

# artfield FILE ENTRY KEY: the manifest FILE's artifacts.ENTRY.KEY, a
# string (tools/mkmanifest, Go's indented JSON): the line one indent inside
# the entry. "version" is the tag its binary was built as (an rc's, when a
# final ships the rc's bytes); "commit" is absent before 2026-12-29.
artfield() {
  awk -v entry="\"$2\"" -v key="\"$3\"" '
    !inart && index($0, entry ":") && /^ *"[^"]*": *\{/ { inart = 1; match($0, /^ */); ind = RLENGTH; next }
    inart { match($0, /^ */); if (RLENGTH <= ind) exit }
    inart && RLENGTH == ind + 2 && index($0, key ":") { v = $0; sub(/^ *"[^"]*": *"/, "", v); sub(/".*/, "", v); print v; exit }
  ' "$1"
}

# write_record BIN RELEASE BUILD COMMIT SHA256: BIN's install record,
# BIN.release.json, the JSON update.WriteInstalled writes (internal/relay's
# tests compare the bytes): to a temp file, then renamed over the old one.
# A value that is not a plain tag, commit or hash is not written into
# JSON: no record, the old one removed, and it returns 1.
write_record() {
  plain() { case $1 in "" | *[!A-Za-z0-9._+-]*) return 1 ;; esac; }
  if plain "$2" && plain "$3" && { [ -z "$4" ] || plain "$4"; } && plain "$5" &&
    {
      printf '{\n  "release": "%s",\n  "build": "%s",\n' "$2" "$3"
      [ -z "$4" ] || printf '  "commit": "%s",\n' "$4"
      printf '  "sha256": "%s",\n  "at": "%s"\n}\n' "$5" "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    } > "$1.release.json.tmp" && chmod 644 "$1.release.json.tmp" && mv -f "$1.release.json.tmp" "$1.release.json"; then
    return 0
  fi
  rm -f "$1.release.json.tmp" "$1.release.json"
  return 1
}

# mver: the verified release, "" for --binary (no record).
mver=
if [ -n "$binary" ]; then
  [ -x "$binary" ] || fail "--binary $binary is not an executable file"
  echo "installing the local build $binary (not verified: --binary is for testing)"
  cp "$binary" "$tmp/dun-acp"
  if [ -n "$user" ]; then
    [ -x "$trustbin" ] || fail "--user with --binary needs --trust PATH (the trust binary)"
    cp "$trustbin" "$tmp/trust"
  fi
else
  case $keys in
    "" | *[!A-Za-z0-9+/=\ ]*) fail "this install.sh carries no release key: nothing can be verified (use --binary PATH for a local build)" ;;
  esac
  if command -v minisign >/dev/null 2>&1; then
    verifier=minisign
  elif openssl_ok; then
    verifier=openssl
  else
    fail "needs minisign (apt install minisign, brew install minisign, https://jedisct1.github.io/minisign/) or OpenSSL 1.1.1+ to check the release's signature"
  fi
  case $release in
    file://*)
      get() { cp "${1#file://}" "$2"; } ;;
    *)
      if command -v curl >/dev/null 2>&1; then
        get() { curl -fsSL -o "$2" "$1"; }
      elif command -v wget >/dev/null 2>&1; then
        get() { wget -qO "$2" "$1"; }
      else
        fail "needs curl or wget"
      fi ;;
  esac
  if command -v sha256sum >/dev/null 2>&1; then
    sum() { sha256sum "$1" | cut -d' ' -f1; }
  elif command -v shasum >/dev/null 2>&1; then
    sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
  else
    fail "needs sha256sum or shasum"
  fi
  get "$release/dun-manifest.json" "$tmp/manifest.json" || fail "could not download the release manifest from $release"
  get "$release/dun-manifest.json.minisig" "$tmp/manifest.json.minisig" || fail "could not download the manifest's signature from $release: an unsigned release is not installed"
  trusted=
  for k in $keys; do
    if trusted=$(verify_$verifier "$k" "$tmp/manifest.json" "$tmp/manifest.json.minisig"); then
      break
    fi
    trusted=
  done
  [ -n "$trusted" ] || fail "the release manifest's signature does not verify with dun's release key ($verifier): nothing was installed"
  # The manifest (tools/mkmanifest, Go's indented JSON) is trusted from here.
  # Its version is the first "version" (the top level's), and the trusted
  # comment must name it, as dun's own update requires.
  mver=$(awk '/"version": *"/ { sub(/.*"version": *"/, ""); sub(/".*/, ""); print; exit }' "$tmp/manifest.json")
  [ "$trusted" = "dun $mver manifest" ] || fail "the signature is for \"$trusted\", not \"dun $mver manifest\": nothing was installed"
  echo "dun-manifest.json: dun $mver, signature verified ($verifier)"
  # "artifacts": {"dun-acp": {"files": {"linux_amd64": {"sha256": …, "size": …}}}}:
  # within the dun-acp entry (until the next line at its indent), the
  # platform's object.
  entry=$(awk -v plat="\"$plat\"" '
    !inart && /^ *"dun-acp": *\{/ { inart = 1; match($0, /^ */); ind = RLENGTH; next }
    inart { match($0, /^ */); if (RLENGTH <= ind) exit }
    inart && index($0, plat) && /\{/ { inplat = 1; next }
    inart && inplat && /"sha256"/ { s = $0; sub(/.*"sha256": *"/, "", s); sub(/".*/, "", s) }
    inart && inplat && /"size"/ { z = $0; sub(/.*"size": */, "", z); sub(/[^0-9].*/, "", z) }
    inart && inplat && /\}/ { print s, z; exit }
  ' "$tmp/manifest.json")
  want=${entry% *}
  size=${entry#* }
  [ -n "$entry" ] && [ -n "$want" ] && [ -n "$size" ] || fail "release $mver lists no dun-acp for $plat"
  get "$release/dun-acp_$plat.tar.gz" "$tmp/dun-acp.tar.gz" || fail "could not download dun-acp_$plat.tar.gz"
  have=$(wc -c < "$tmp/dun-acp.tar.gz" | tr -d ' ')
  [ "$have" = "$size" ] || fail "dun-acp_$plat.tar.gz is $have bytes, the signed manifest says $size: nothing was installed"
  got=$(sum "$tmp/dun-acp.tar.gz")
  [ "$got" = "$want" ] || fail "sha256 mismatch for dun-acp_$plat.tar.gz: got $got, the signed manifest says $want: nothing was installed"
  echo "dun-acp_$plat.tar.gz: sha256 $got matches the signed manifest"
  build=$(artfield "$tmp/manifest.json" dun-acp version)
  commit=$(artfield "$tmp/manifest.json" dun-acp commit)
  if [ -n "$user" ]; then
    tar -xzf "$tmp/dun-acp.tar.gz" -C "$tmp" dun-acp trust || fail "release $mver has no trust in dun-acp_$plat.tar.gz: install without --user, or a newer release"
  else
    tar -xzf "$tmp/dun-acp.tar.gz" -C "$tmp" dun-acp
  fi
fi

if [ -n "$user" ]; then
  # The one elevation (docs/dun-acp.md "Trust: the one elevation"). Every
  # step after it is a trust run the person approves.
  if [ "$(id -u)" = 0 ]; then
    elev=
  elif command -v sudo >/dev/null 2>&1; then
    elev=sudo
  elif command -v doas >/dev/null 2>&1; then
    elev=doas
  elif command -v pkexec >/dev/null 2>&1; then
    elev=pkexec
  else
    fail "--user needs root once (sudo, doas or pkexec), and none is here: run this as root, or leave --user out"
  fi
  chmod 755 "$tmp/dun-acp" "$tmp/trust"
  # No install record is handed over: root reads no file the person or
  # the user can write. dun-acp's first update check, as the user, writes
  # it (a relabel: nothing downloaded).
  "$tmp/dun-acp" trust scripts "$tmp/scripts"
  set -- --person "$(id -un)" --user "$user" --trust "$tmp/trust" --dun-acp "$tmp/dun-acp" --scripts "$tmp/scripts"
  if [ -n "$movehome" ]; then
    # The in-place move: no --pair, no --name — the host keeps its pairing.
    set -- "$@" --move-home "$movehome"
  else
    set -- "$@" --pair "$code" --relay "$relay"
    if [ -n "$name" ]; then set -- "$@" --name "$name"; fi
  fi
  if [ "$updates" = 0 ]; then set -- "$@" --updates 0; fi
  set -- "$@" -- serve --relay "$relay"
  if [ -n "$name" ] && [ -z "$movehome" ]; then set -- "$@" --name "$name"; fi
  echo "dun-acp will run as $user: asking for root once ($elev), to create $user and set up trust"
  # shellcheck disable=SC2086 # elev is one word or none
  $elev sh "$tmp/scripts/trust-setup.sh" "$@"
  exit 0
fi

mkdir -p "$dir"
install -m 755 "$tmp/dun-acp" "$dir/dun-acp.new"
mv -f "$dir/dun-acp.new" "$dir/dun-acp"
echo "installed $dir/dun-acp ($("$dir/dun-acp" version 2>/dev/null || echo "an older build"))"
# The install record, once dun-acp is in place: without it dun-acp's
# release name is its build tag until its first update check relabels it.
# A --binary build has none, and an older one names another build.
if [ -z "$mver" ]; then
  rm -f "$dir/dun-acp.release.json"
elif write_record "$dir/dun-acp" "$mver" "$build" "$commit" "$got"; then
  echo "recorded $dir/dun-acp.release.json: release $mver, built as $build"
else
  echo "note: no install record; dun-acp names itself by its build until its first update check"
fi

echo "pairing with code $code through $relay; confirm it in the app"
if [ -n "$name" ]; then
  "$dir/dun-acp" pair "$code" --relay "$relay" --name "$name"
else
  "$dir/dun-acp" pair "$code" --relay "$relay"
fi

set -- serve --relay "$relay"
if [ -n "$name" ]; then set -- "$@" --name "$name"; fi

if [ "$service" = 0 ]; then
  echo "paired. Start it with:"
  if [ -n "${DUN_ACP_HOME:-}" ]; then
    echo "  DUN_ACP_HOME=$DUN_ACP_HOME $dir/dun-acp $*"
  else
    echo "  $dir/dun-acp $*"
  fi
  echo "and keep it on the newest signed release with: $dir/dun-acp service install --update-timer -- $*"
  exit 0
fi

# The service (and its update timer) is written by dun-acp itself, now
# verified: a systemd user unit, or a launchd agent on a Mac.
if [ "$updates" = 1 ]; then
  "$dir/dun-acp" service install --update-timer -- "$@"
else
  "$dir/dun-acp" service install -- "$@"
fi
