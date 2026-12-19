# Test plan: st_1ma5np3n96ha4b27a6zdms

The in-place move stops and disables the person's own gateway units before the home moves, on both arms, and completes best-effort when a host has none. `TestTheMoveStopsAndDisablesThePersonsUserUnits` drives `trust-setup.sh --move-home` through the rig (shimmed `systemctl`/`launchctl`/`mv`, never the real ones) and asserts, from the recorded call order, that the person's `dun-acp.service`/`dun-acp-update.timer` (Linux) or `com.iodesystems.dun-acp*` agents (Mac) are stopped and disabled before the `mv`, and that a host installed with `--no-service` still completes the move.

```sh produces=out.log inputs=internal/hosttrust/scripts/trust-setup.sh,internal/hosttrust/scripts_test.go
set -eu
go test ./internal/hosttrust/ -run 'TestTheMoveStopsAndDisablesThePersonsUserUnits' -v 2>&1 | tee "$OUT/out.log"
grep -q -- '--- PASS: TestTheMoveStopsAndDisablesThePersonsUserUnits/linux' "$OUT/out.log"
grep -q -- '--- PASS: TestTheMoveStopsAndDisablesThePersonsUserUnits/mac' "$OUT/out.log"
grep -q -- '--- PASS: TestTheMoveStopsAndDisablesThePersonsUserUnits/no_units_to_stop' "$OUT/out.log"
echo "all three subtests passed"
```
