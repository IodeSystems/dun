# Test plan: st_1ma11frz3074b9twjqa37b

The desk's history of trusted commands and its signed items, end to end: a
finished run's row carries its script sha, host, run user and result; the
signed-items listing shows a product, a release and a grant; a host with
neither answers empty lists, no error.

The composition test drives GET /host/trust through the gateway (the run is
asked, approved, claimed and reported; a product, a release and a grant are
signed and approved), then asserts the rows. With the run's host/run-as
dropped from the view, or the signed listing left off, it fails.

```sh inputs=internal/hosttrust/service.go,internal/acpgw/trust.go,internal/acpgw/trust_test.go
set -o pipefail
go test ./internal/acpgw -run 'TestTrust_HistoryShowsRunsAndSignedItems|TestHostTrust' -count=1
go test ./internal/hosttrust -count=1
```

The desk window renders the rows (hostsec.ts data + HostSecurity.tsx) and its
unit tests cover the run detail and the signed-item words:

```sh inputs=desk/src/tiles/hostsec.ts,desk/src/tiles/HostSecurity.tsx,desk/src/tiles/hostsec.test.tsx
set -o pipefail
make test-desk 2>&1 | tail -5
```
