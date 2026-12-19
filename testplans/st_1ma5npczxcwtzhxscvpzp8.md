# Test plan: st_1ma5npczxcwtzhxscvpzp8

The move line names the folder the person's gateway actually reads. The desk
cannot see the machine's environment, so `moveLine` emits the folder as the
shell expands it — `${DUN_ACP_HOME:-$HOME/.config/dun-acp}` — and the test
runs that text through a shell: the set home when `DUN_ACP_HOME` is set,
`$HOME/.config/dun-acp` when it is not. The whole desk suite runs with it, so
the Security window's "no `--move-home` offered yet" and the new-host steps
are judged too. The suite runs under `TZ=UTC`, the zone bin/pre-commit.sh
gives it: one of the tests reads a wall-clock hour out of a UTC instant.

```sh produces=out.log
set -e
cd desk
pnpm run typecheck
TZ=UTC pnpm vitest run > "$OUT/out.log" 2>&1
tail -12 "$OUT/out.log"
```