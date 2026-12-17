#!/bin/sh
# The first install of the unstable channel's dun-acp into DIR/bin
# (README.md, step 3), run on hz as dun-beta (the staging box keeps its
# name; it follows the unstable channel: docs/relay.md "Channels"). Later
# builds come from the update timers.
#
#   sh first-install.sh /home/dun-beta/app
#   sh first-install.sh /home/dun-beta/host
#
# It downloads the unstable manifest and dun-acp's linux_amd64 archive from the
# rolling prerelease (TLS to GitHub), checks the archive's sha256 and size
# against the manifest, and only then extracts dun-acp. Nothing signs an
# unstable build: check its build provenance on a machine with gh first
# (README.md, step 3).
set -eu
dest=${1:?usage: first-install.sh DIR (dun-acp goes to DIR/bin)}
base=https://github.com/IodeSystems/dun/releases/download/unstable
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL --proto '=https' -o "$tmp/m.json" "$base/dun-unstable-manifest.json"
curl -fsSL --proto '=https' -o "$tmp/a.tar.gz" "$base/dun-acp_linux_amd64.tar.gz"
grep -q '"channel": "unstable"' "$tmp/m.json" || { echo "not an unstable manifest" >&2; exit 1; }
sum=$(sha256sum "$tmp/a.tar.gz" | cut -d' ' -f1)
size=$(stat -c %s "$tmp/a.tar.gz")
# The manifest's entry for this archive: its url, sha256 and size lines.
entry=$(grep -A3 '"url": "'"$base"'/dun-acp_linux_amd64.tar.gz"' "$tmp/m.json")
echo "$entry" | grep -q '"sha256": "'"$sum"'"' || { echo "sha256 $sum is not the manifest's" >&2; exit 1; }
echo "$entry" | grep -q '"size": '"$size"'$' || { echo "size $size is not the manifest's" >&2; exit 1; }
mkdir -p "$dest/bin" "$tmp/x"
tar -C "$tmp/x" -xzf "$tmp/a.tar.gz" dun-acp
install -m 0755 "$tmp/x/dun-acp" "$dest/bin/dun-acp.new"
mv -f "$dest/bin/dun-acp.new" "$dest/bin/dun-acp"
"$dest/bin/dun-acp" version
echo "installed $dest/bin/dun-acp (sha256 $sum, $size bytes, as the unstable manifest says)"
