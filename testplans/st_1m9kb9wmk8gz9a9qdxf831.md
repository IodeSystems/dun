# Test plan: st_1m9kb9wmk8gz9a9qdxf831

## The desk offers and drives "Set up a model" for an unconfigured dun agent

`desk/` typechecks and its vitest suite passes, including the new
listing-to-action mapping tests in `src/hosts.test.ts`: the action is
offered for a dun agent whose `/agents` row says `dun.setup` and no
model is configured, and is NOT offered for a configured dun agent, a
non-dun agent, or a contradictory row; the submit path is the
host-routed `/h/<host>/setup-model`, so a relay-only host works.
`store.setupModel` sends the key in the request only — never into the
store or localStorage — and `HostsTile` keeps the form in component
state, dropping the key on save, cancel, or failure.

```sh produces=out.log inputs=desk/src/hosts.ts,desk/src/store.ts,desk/src/tiles/HostsTile.tsx,desk/src/hosts.test.ts,desk/src/styles.css
set -euo pipefail
ls desk/src/hosts.ts desk/src/store.ts desk/src/tiles/HostsTile.tsx desk/src/hosts.test.ts desk/src/styles.css
pnpm --dir desk install --frozen-lockfile
pnpm --dir desk run typecheck
pnpm --dir desk run test 2>&1 | tee "$OUT/out.log"
```

## The action completes setup from the desk: gateway route test

`TestDeskModelSetupComposition` (internal/acpgw/dunmodel_test.go, on
base from the gateway node) walks the whole desk-driven path: a dun
agent on a host with no model shows `dun.setup` in `/agents`, the desk
can POST `/h/<host>/setup-model` with url/key/model, the save lands in
dun's own config through dunconfig.SaveConfig, the key never reaches a
log line, and the next listing shows the agent configured — so the
desk's action completes setup without a terminal on the host.

```sh produces=composition.log inputs=internal/acpgw/dunmodel.go,internal/acpgw/dunmodel_test.go
set -euo pipefail
ls internal/acpgw/dunmodel.go internal/acpgw/dunmodel_test.go
go test ./internal/acpgw/ -run TestDeskModelSetupComposition -count=1 -v 2>&1 | tee "$OUT/composition.log"
```
