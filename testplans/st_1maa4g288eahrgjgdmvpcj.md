# Test plan: st_1maa4g288eahrgjgdmvpcj

Gateway half: before any ask GET /host/trust lists no pending run; after an ask, the ask returns the run pending with its draft and both GET /host/trust and GET /host/trust?device= list exactly that pending run with its draft. TestHostTrust exercises the same surface end to end (ask, approve/deny, second device).

```sh produces=go.log inputs=internal/acpgw/trust_test.go
set -o pipefail
go test ./internal/acpgw -run 'TestHostTrust|TestTrust_PendingRequestArrivesInTrustWindow' -count=1 -v 2>&1 | tee "$OUT/go.log"
```

Desk half: HostSecurity renders a pending run from the polled /host/trust listing as a waiting approval ("A privileged change waits", Refuse/Approve), approves it with the pinned device's signature, and refuses it; runWords gives the waiting wording.

```sh produces=hostsec.log inputs=desk/src/tiles/hostsec.test.tsx
set -o pipefail
TEST=desk/src/tiles/hostsec.test.tsx
if [ ! -d desk/node_modules ]; then (cd desk && pnpm install --frozen-lockfile); fi
cd desk && TZ=UTC npx vitest run "${TEST#desk/}" 2>&1 | tee "$OUT/hostsec.log"
```
