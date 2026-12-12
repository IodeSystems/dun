#!/bin/sh
# Install dun: curl -fsSL https://dun.iodesystems.com/install.sh | sh
#
# Downloads the latest release for this OS and CPU from GitHub, verifies the
# release manifest's minisign signature (and the archive's sha256 within it),
# and puts dun in ~/.local/bin (DUN_INSTALL_DIR overrides). Runs nothing else.
set -eu

dir=${DUN_INSTALL_DIR:-$HOME/.local/bin}
base=${DUN_BASE_URL:-https://github.com/IodeSystems/dun/releases/latest/download}
# The key dun's releases are signed with (release/minisign.pub), pinned here so
# a swapped manifest cannot bring its own key. DUN_MINISIGN_PUB names a key
# file to verify against instead. DUN_BASE_URL overrides the download base
# (test hook: tools/mkmanifest/main_test.go serves a fixture release).
publine=RWQJ1mGF5mmOC94stLcEvKns/xohz8+6F/OGBfU8dYCwTJFaaq4WsqTU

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

if ! command -v minisign >/dev/null 2>&1; then
  fail "needs minisign to verify the release's signature; install it (brew install minisign, apt install minisign, cargo install minisign-cli) and re-run"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

get "$base/dun-manifest.json" "$tmp/manifest.json" || fail "could not download the release manifest"
# The whole manifest is signed (tools/sign-release.sh signs it with the
# release key); verify that signature before trusting anything in it, and
# refuse to install when the signature is absent or does not verify.
get "$base/dun-manifest.json.minisig" "$tmp/manifest.json.minisig" || fail "the release carries no signature (dun-manifest.json.minisig); refusing to install"
if [ -n "${DUN_MINISIGN_PUB:-}" ]; then
  cp "$DUN_MINISIGN_PUB" "$tmp/key.pub" || fail "cannot read the key at DUN_MINISIGN_PUB"
else
  printf 'untrusted comment: minisign public key\n%s\n' "$publine" > "$tmp/key.pub"
fi
version=$(sed -n 's/^  "version": *"\([^"]*\)".*/\1/p' "$tmp/manifest.json" | head -1)
grep -q "^trusted comment: dun $version manifest$" "$tmp/manifest.json.minisig" || fail "the signature is not for 'dun $version manifest'"
minisign -V -m "$tmp/manifest.json" -x "$tmp/manifest.json.minisig" -p "$tmp/key.pub" >/dev/null 2>&1 || fail "the manifest's signature does not verify; refusing to install"
# The manifest is written by tools/mkmanifest: one platform per block, its
# sha256 a few lines below the platform's name. The dun artifact comes first
# in the JSON (keys are sorted, "dun" before "dun-acp"), so head -1 is dun's.
want=$(grep -A3 "\"$plat\": {" "$tmp/manifest.json" | sed -n 's/.*"sha256": *"\([0-9a-f]*\)".*/\1/p' | head -1)
[ -n "$want" ] || fail "the manifest lists no $plat build"

echo "dun $version for $plat"
get "$base/dun_$plat.tar.gz" "$tmp/dun.tar.gz" || fail "could not download dun_$plat.tar.gz"
got=$(sum "$tmp/dun.tar.gz")
[ "$got" = "$want" ] || fail "sha256 mismatch for dun_$plat.tar.gz: got $got, the manifest says $want"

tar -xzf "$tmp/dun.tar.gz" -C "$tmp" dun
mkdir -p "$dir"
install -m 755 "$tmp/dun" "$dir/dun"
echo "installed $dir/dun"

case ":$PATH:" in
  *":$dir:"*) ;;
  *) echo "note: $dir is not on PATH; add it, e.g. export PATH=\"$dir:\$PATH\"" ;;
esac
cat <<EOF

next:
  dun doctor --fix    # fetches poly-lsp-mcp and raglit now (a session fetches one when it first needs it)
  dun --setup         # log in to a model: an address, and a key if it needs one
  cd your-project && dun
EOF
