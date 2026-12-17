# Test plan: st_1ma1wgdaz4v4ggyks93e28

The spec-3 proof, run five times under -race: `TestOutbox_ApprovalToldCycle` (acpgw — an approval wakes the owner with the item's id, is pending while the answer is on its way, usable once the host took it, dropped when it did not), `TestStore_Told` (outbox — the same cycle at the store) and `TestAnswerWords_OutboxDraft` (plansvc — the owner's words for a draft item). The block exits with the test's own code; the log is in `$OUT/told-cycle.log`.

```sh produces=told-cycle.log
set +e
LOG="$OUT/told-cycle.log"
RUN='TestStore_Told|TestAnswerWords_OutboxDraft|TestOutbox_ApprovalToldCycle'
{
  echo "=== START $(date -u +%FT%TZ) ==="
  echo "cmd: go test -race -count=5 -run '$RUN' ./internal/outbox/ ./internal/plansvc/ ./internal/acpgw/"
} > "$LOG"
go test -race -count=5 -run "$RUN" ./internal/outbox/ ./internal/plansvc/ ./internal/acpgw/ >> "$LOG" 2>&1
RC=$?
{
  echo "----"
  echo "go test exit code: $RC"
  echo "=== END $(date -u +%FT%TZ) ==="
} >> "$LOG"
echo "go test exit code: $RC"
grep -E '^(--- (FAIL|PASS)|ok  |FAIL|panic)' "$LOG" || true
exit $RC
```
