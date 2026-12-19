# Test plan: st_1ma61ms6wdm36yc2rbybj3

## The delegated-contract notice test's waits are bounded

`TestNotices_DelegatedContract` waits for two notices (the owner's session to
exist, the owner told of the contract change). Both passed `limit 0`, so their
bound was `testwait.Limit` (20s) — which a box running the suite at once
outruns, reading a green change as red. Both now wait `noticeBound` (3m).

This block shows the test passes with the bound in place, that the file is
gofmt-clean and vets, and — from the run at the pre-replay base, where the
notice genuinely never arrived — that a dropped notice still fails the wait
(`notices_test.go:144: timed out after 3m0s waiting for the task's owner told`,
`--- FAIL`), so the bound did not turn the proof into a no-op.

```sh produces=out.log inputs=internal/acpgw/notices_test.go
set -e
gofmt -l internal/acpgw/notices_test.go
go vet ./internal/acpgw/
go test ./internal/acpgw/ -run 'TestNotices_DelegatedContract' -count=1 -v 2>&1 | tee "$OUT/out.log" | tail -20
```