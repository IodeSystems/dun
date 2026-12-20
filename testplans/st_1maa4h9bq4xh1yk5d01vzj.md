# Test plan: st_1maa4h9bq4xh1yk5d01vzj

The desk half of pending-request arrival, which no Go test can prove: the two pending-run cases in desk/src/tiles/hostsec.test.tsx. "refuses a pending run and takes a folder back" seeds a pending run, renders HostSecurity from the mocked GET /h/box/host/trust, and drives Refuse to deny; "asks for a folder, says a refusal, and approves a pending run at that host…" drives ask to pending, the "A privileged change waits" Approve/Refuse window, then approve.

```sh produces=out.log inputs=desk/src/tiles/hostsec.test.tsx,desk/src/tiles/HostSecurity.tsx,desk/src/tiles/hostsec.ts
set -o pipefail
(cd desk && pnpm install --frozen-lockfile) 2>&1 | tee "$OUT/out.log"
desk/node_modules/.bin/vitest run --root . --config desk/vite.config.ts desk/src/tiles/hostsec.test.tsx -t 'refuses a pending run and takes a folder back|asks for a folder, says a refusal' 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | tee -a "$OUT/out.log"
grep -qE 'Tests +2 passed' "$OUT/out.log"
```
