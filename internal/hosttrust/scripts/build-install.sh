#!/bin/sh
# build-install.sh USER HOME VERSION SHA256 ARCHIVE: installs a dun-acp
# build USER downloaded into its home as its gateway. The gateway checked
# the release manifest's signature with dun's release key and put the
# archive's sha256 from that signed manifest in this run's arguments, which
# the person approved; this checks the archive against it, so a file
# swapped after the approval installs nothing. The restart path unit moves
# the gateway onto it.
set -eu
R=${DUN_ROOT:-}
fail() { echo "build-install: $*" >&2; exit 2; }
[ $# -eq 5 ] || fail "usage: build-install.sh USER HOME VERSION SHA256 ARCHIVE"
user=$1 home=$2 version=$3 want=$4 a=$5
case $user in '' | [!a-z_]* | *[!a-z0-9_-]* | root) fail "$user is not the separate user" ;; esac
case $version in v[0-9]*) ;; *) fail "$version is not a version" ;; esac
case $version in *[!A-Za-z0-9.+-]*) fail "$version is not a version" ;; esac
case $want in *[!0-9a-f]* | '') fail "SHA256 is hex" ;; esac
[ ${#want} -eq 64 ] || fail "SHA256 is 64 hex"
for x in "$home" "$a"; do
  case $x in /?*) ;; *) fail "$x is not an absolute path" ;; esac
  case $x in *[!A-Za-z0-9._/-]* | */../* | */.. | *//*) fail "$x: plain path characters only" ;; esac
done
case $a in "$home"/*) ;; *) fail "the archive is handed over from $home" ;; esac
cur=
rest=${a#/}
while [ -n "$rest" ]; do
  part=${rest%%/*}
  case $rest in */*) rest=${rest#*/} ;; *) rest= ;; esac
  cur=$cur/$part
  [ ! -L "$R$cur" ] || fail "$cur is a symbolic link"
done
[ -f "$R$a" ] || fail "$a is not a file"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp "$R$a" "$tmp/a.tar.gz"
if command -v sha256sum >/dev/null 2>&1; then got=$(sha256sum "$tmp/a.tar.gz" | cut -d' ' -f1); else got=$(shasum -a 256 "$tmp/a.tar.gz" | cut -d' ' -f1); fi
[ "$got" = "$want" ] || fail "the archive's sha256 is $got, the approved build's $want: nothing was installed"
tar -xzf "$tmp/a.tar.gz" -C "$tmp" dun-acp
install -d -o "$user" -g "$user" -m 0755 "$R$home/.local/bin"
install -o "$user" -g "$user" -m 0755 "$tmp/dun-acp" "$R$home/.local/bin/dun-acp.new"
mv -f "$R$home/.local/bin/dun-acp.new" "$R$home/.local/bin/dun-acp"
echo "installed dun-acp $version for $user"
