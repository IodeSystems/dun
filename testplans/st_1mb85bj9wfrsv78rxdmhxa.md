# Test plan: st_1mb85bj9wfrsv78rxdmhxa

Run the flaky upgrade-hold test 20 times under -race on base 0184ef043 to see if it still flakes.

```sh inputs=internal/dund/upgradehold_test.go,internal/dund/upgrade.go,internal/dund/pull.go,internal/dund/server.go
set -o pipefail; go test -race -count=20 -run '^TestUpgradeQueuesAutomaticMessagesAndNotTheHumans$' ./internal/dund/ 2>&1 | tail -20
```
