# Test plan: st_1mb856wdmb7kmpkn877ep2

The named cap test and the upgrade-hold test (package-level hook swap while an upgrade is in flight) run under -race with no data race reported, as do the plansvc queue tests covering the new Starting report.

```sh inputs=internal/dund/briefchild_test.go,internal/dund/session.go,internal/plansvc/queue.go
set -o pipefail
go test -race -count=1 -run '^(TestBriefChild_FiveAtAgentsMaxFour|TestUpgradeRecordFailureAborts)$' ./internal/dund/
go test -race -count=1 -run '^TestQueue_' ./internal/plansvc/
```
