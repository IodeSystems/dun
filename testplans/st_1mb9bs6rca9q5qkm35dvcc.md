# Test plan: st_1mb9bs6rca9q5qkm35dvcc

Plain restored-session wording on the wire (TestReloadAfterRestart) and as a constant (TestRestoredSessionWordingPlain), with the rebuilt/reload-fallback restore paths still passing. Grep proof: no 'Reloaded by the agent' remains in internal/acpgw.

```sh inputs=internal/acpgw/restore.go,internal/acpgw/logs_test.go
go test ./internal/acpgw/ -run '^(TestRestoredSessionWordingPlain|TestReloadAfterRestart|TestReloadFailsRebuilds|TestRebuildAfterRestart)$' -count=1
if grep -rn 'Reloaded by the agent' internal/acpgw; then echo 'FAIL: Reloaded by the agent producer remains'; exit 1; fi
grep -n 'msgReloaded = "The agent replayed the earlier conversation from its own record."' internal/acpgw/restore.go
```
