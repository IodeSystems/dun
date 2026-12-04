#!/usr/bin/env bash
# Sign one file with a minisign key that lives in 1Password, on this machine.
# Every signature dun publishes goes through here (make sign-release, make
# site): the key is not in CI and never written to disk.
#
#   tools/opsign.sh FILE "TRUSTED COMMENT"      → FILE.minisig
#
# The key: MINISIGN_OP, a 1Password secret reference (op read), default
# op://Release/dun-minisign/secret-key. The field holds the secret key file
# whole, or only its base64 line (a one-line field: the comment line is
# added back). A passwordless key (minisign -G -W) is the usual one, since
# 1Password guards it; a key with a password is asked for it here.
# MINISIGN_KEY, a secret key FILE, is used instead when set (no 1Password).
#
# MINISIGN_VIA=websign signs through websign (~/local/src/iodesystems/websign)
# instead: the request goes to the websign service on this machine, which
# prints a link; Carl opens it on his phone or laptop, 1Password fills the
# key into the page, and the page signs in his browser. Nothing here holds
# or reads the key, so this is the way to sign from a session he is not
# sitting at. WEBSIGN_KEY names the key in websign's config (default
# dun-minisign). websign runs on hz: WEBSIGN_SSH (default 192.168.1.160) is
# the host to ask over ssh, the file going on stdin and the signature coming
# back on stdout; WEBSIGN_SSH=local asks a websign on this machine. Needs ssh
# (or websign on PATH), not minisign or op.
#
# The trusted comment is what binds a signature to what it is for: dun's
# clients refuse a manifest whose comment is not "dun <version> manifest",
# and the registry's is "dun registry". Every kind of signed thing needs its
# own, so one cannot be passed off as another.
#
# Needs minisign, and op (the 1Password CLI, with the desktop app's CLI
# integration on for the approval prompt) unless MINISIGN_KEY is set.
set -euo pipefail

[ $# -eq 2 ] || { echo "usage: tools/opsign.sh FILE \"TRUSTED COMMENT\"" >&2; exit 2; }
file=$1 comment=$2
[ -f "$file" ] || { echo "opsign: no file $file" >&2; exit 1; }
[ -n "$comment" ] || { echo "opsign: the trusted comment is empty" >&2; exit 1; }
if [ "${MINISIGN_VIA:-}" = websign ]; then
	wkey=${WEBSIGN_KEY:-dun-minisign} host=${WEBSIGN_SSH:-192.168.1.160}
	if [ "$host" = local ]; then
		command -v websign >/dev/null || { echo "opsign: websign is not installed (~/local/src/iodesystems/websign)" >&2; exit 1; }
		exec websign sign -key "$wkey" -comment "$comment" -o "$file.minisig" "$file"
	fi
	# ssh joins its arguments into one remote shell line: each is quoted.
	tmp=$(mktemp "$file.minisig.XXXXXX")
	if ssh -o BatchMode=yes "$host" "websign sign -key $(printf %q "$wkey") -comment $(printf %q "$comment") -name $(printf %q "$(basename "$file")") -o - -" <"$file" >"$tmp"; then
		mv "$tmp" "$file.minisig"
		exit 0
	fi
	rm -f "$tmp"
	echo "opsign: websign on $host did not sign" >&2
	exit 1
fi
command -v minisign >/dev/null || { echo "opsign: minisign is not installed" >&2; exit 1; }

if [ -n "${MINISIGN_KEY:-}" ]; then
	exec minisign -S -s "$MINISIGN_KEY" -m "$file" -x "$file.minisig" -t "$comment"
fi

ref=${MINISIGN_OP:-op://Release/dun-minisign/secret-key}
command -v op >/dev/null || { echo "opsign: op (the 1Password CLI) is not installed; or set MINISIGN_KEY to a key file" >&2; exit 1; }
# Read once first: a failed read inside the pipe below would reach
# minisign as an empty key, with its error and not op's.
op read --no-newline "$ref" >/dev/null || { echo "opsign: op read $ref failed (MINISIGN_OP names the key's field)" >&2; exit 1; }
echo "opsign: signing $file (\"$comment\") with $ref" >&2
# The key goes from op to minisign through a pipe. A one-line field is the
# base64 line only: the file's comment line goes back in front of it.
minisign -S -m "$file" -x "$file.minisig" -t "$comment" \
	-s <(op read --no-newline "$ref" | awk 'NR == 1 && !/^untrusted comment:/ { print "untrusted comment: minisign secret key" } { print }')
