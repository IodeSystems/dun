#!/bin/sh
# trust-drain.sh QUEUE: runs, as root, `trust exec ID` for each approved
# run the separate user's gateway queued (an empty file named by the
# request's id in QUEUE, root:USER mode 1730: USER adds names and sees
# none). The gateway is sandboxed with NoNewPrivileges and has no sudo;
# this path unit is its one way to a privileged step, and it hands over
# nothing but an id: trust exec checks the grant's signature by the
# person's pinned key, the script's sha256, the host, the window and
# run_as, and records the id as used before the script runs.
set -eu
R=${DUN_ROOT:-}
q=$1
[ -d "$R$q" ] && [ ! -L "$R$q" ] || exit 0
for f in "$R$q"/*; do
  [ -e "$f" ] || [ -L "$f" ] || continue
  id=${f##*/}
  rm -f -- "$f"
  case $id in '' | -* | *[!A-Za-z0-9_-]*) continue ;; esac  # never an option to trust exec
  [ ${#id} -le 64 ] || continue
  trust exec "$id" || echo "trust-drain: trust exec $id failed" >&2
done
