# Test plan: st_1m7jnv0phfebv69rvv1te4

The prepare script runs: it parses, reports each driving tool by name on this host (tmux present; vhs and asciinema absent), and on a host with neither tmux nor jq it still reports — naming tmux and failing (rc 1) on a normal run, rc 0 under `--check`, because jq is only needed to fetch a pinned tool. Run by `bash tools/prepare-handtests.sh` directly, so the 0644 mode this session's file tools write does not matter; the block chmods +x anyway.

```sh produces=prep.log inputs=tools/prepare-handtests.sh
set -euo pipefail
: "${OUT:?OUT is not set}"
# This session's file tools write 0644; the script has to be executable.
chmod +x tools/prepare-handtests.sh
{
  echo "== bash -n =="
  bash -n tools/prepare-handtests.sh
  echo "syntax ok"

  cache=$(mktemp -d)
  echo "== report mode (--check, tmux present on this host) =="
  tools/prepare-handtests.sh --check "$cache"

  echo "== a host with no tmux on PATH =="
  bin=$(mktemp -d)
  for c in bash sh dirname mkdir mktemp cat sed grep uname tr curl tar cut; do
    p=$(command -v "$c" 2>/dev/null || true)
    if [ -n "$p" ]; then ln -sf "$p" "$bin/$c"; fi
  done
  set +e
  env -i PATH="$bin" HOME="$HOME" bash tools/prepare-handtests.sh --check
  echo "--check rc=$? (0: reporting never fails)"
  env -i PATH="$bin" HOME="$HOME" bash tools/prepare-handtests.sh
  rc=$?
  set -e
  echo "prepare rc=$rc (1: a tool the TUI checklists need is missing)"
  [ "$rc" = 1 ]
} 2>&1 | tee "$OUT/prep.log"
grep -q tmux "$OUT/prep.log"
```
