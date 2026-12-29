#!/bin/sh
# Install dun: curl -fsSL https://dun.iodesystems.com/install.sh | sh
#
# Downloads the latest release's manifest (dun-manifest.json) and its
# minisign signature, checks the signature with dun's release key (below:
# release/minisign.pub, pinned here), then downloads dun for this OS and CPU
# and checks its sha256 and size against the signed manifest. Only then does
# it put dun in ~/.local/bin (DUN_INSTALL_DIR overrides), and beside it
# dun.release.json, the install record dun's own update writes
# (update.Installed: the release, the build and commit the manifest names
# for it, the archive's sha256). Runs nothing else.
#
# The signature is checked by minisign when it is on PATH, else by openssl
# (Ed25519 and BLAKE2b-512: OpenSSL 1.1.1 or later), exactly as the relay's
# install.sh for dun-acp does (internal/relay/install.sh; a test keeps the
# two checks the same). With neither tool it stops and says how to get
# minisign. DUN_RELEASE_URL names another release folder (file:// works);
# the signature, not the URL, is what is trusted. (docs/relay.md
# "Updating", install.sh's check.)
set -eu

dir=${DUN_INSTALL_DIR:-$HOME/.local/bin}
release=${DUN_RELEASE_URL:-https://github.com/IodeSystems/dun/releases/latest/download}
# dun's release keys (minisign public keys, base64): release/minisign.pub's,
# more than one while a key rotates. internal/relay's TestSiteInstallScript
# fails when they differ from release/minisign.pub.
keys='RWQJ1mGF5mmOC94stLcEvKns/xohz8+6F/OGBfU8dYCwTJFaaq4WsqTU'

fail() { echo "install.sh: $*" >&2; exit 1; }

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

case $keys in
  "" | *[!A-Za-z0-9+/=\ ]*) fail "this install.sh carries no release key: nothing can be verified" ;;
esac
if command -v minisign >/dev/null 2>&1; then
  verifier=minisign
elif openssl_ok; then
  verifier=openssl
else
  fail "needs minisign (apt install minisign, brew install minisign, https://jedisct1.github.io/minisign/) or OpenSSL 1.1.1+ to check the release's signature"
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
version=$(awk '/"version": *"/ { sub(/.*"version": *"/, ""); sub(/".*/, ""); print; exit }' "$tmp/manifest.json")
[ "$trusted" = "dun $version manifest" ] || fail "the signature is for \"$trusted\", not \"dun $version manifest\": nothing was installed"
echo "dun-manifest.json: dun $version, signature verified ($verifier)"
# "artifacts": {"dun": {"files": {"linux_amd64": {"sha256": …, "size": …}}}}:
# within the dun entry (until the next line at its indent; "dun-acp" is
# another entry), the platform's object.
entry=$(awk -v plat="\"$plat\"" '
  !inart && /^ *"dun": *\{/ { inart = 1; match($0, /^ */); ind = RLENGTH; next }
  inart { match($0, /^ */); if (RLENGTH <= ind) exit }
  inart && index($0, plat) && /\{/ { inplat = 1; next }
  inart && inplat && /"sha256"/ { s = $0; sub(/.*"sha256": *"/, "", s); sub(/".*/, "", s) }
  inart && inplat && /"size"/ { z = $0; sub(/.*"size": */, "", z); sub(/[^0-9].*/, "", z) }
  inart && inplat && /\}/ { print s, z; exit }
' "$tmp/manifest.json")
want=${entry% *}
size=${entry#* }
[ -n "$entry" ] && [ -n "$want" ] && [ -n "$size" ] || fail "release $version lists no dun for $plat"
build=$(artfield "$tmp/manifest.json" dun version)
commit=$(artfield "$tmp/manifest.json" dun commit)

echo "dun $version for $plat"
get "$release/dun_$plat.tar.gz" "$tmp/dun.tar.gz" || fail "could not download dun_$plat.tar.gz"
have=$(wc -c < "$tmp/dun.tar.gz" | tr -d ' ')
[ "$have" = "$size" ] || fail "dun_$plat.tar.gz is $have bytes, the signed manifest says $size: nothing was installed"
got=$(sum "$tmp/dun.tar.gz")
[ "$got" = "$want" ] || fail "sha256 mismatch for dun_$plat.tar.gz: got $got, the signed manifest says $want: nothing was installed"
echo "dun_$plat.tar.gz: sha256 $got matches the signed manifest"

tar -xzf "$tmp/dun.tar.gz" -C "$tmp" dun
mkdir -p "$dir"
install -m 755 "$tmp/dun" "$dir/dun.new"
mv -f "$dir/dun.new" "$dir/dun"
echo "installed $dir/dun"

# The install record, once dun is in place. Without it dun's release name
# is its build tag until its first update check relabels it.
if write_record "$dir/dun" "$version" "$build" "$commit" "$got"; then
  echo "recorded $dir/dun.release.json: release $version, built as $build"
else
  echo "note: no install record; dun names itself by its build until its first update check"
fi

case ":$PATH:" in
  *":$dir:"*) ;;
  *) echo "note: $dir is not on PATH; add it, e.g. export PATH=\"$dir:\$PATH\"" ;;
esac
cat <<EOF

next:
  dun doctor --fix    # fetches raglit now (a session fetches it when it first needs it)
  dun --setup         # log in to a model: an address, and a key if it needs one
  cd your-project && dun
EOF
