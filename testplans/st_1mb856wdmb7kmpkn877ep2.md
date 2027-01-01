# Test plan: st_1mb856wdmb7kmpkn877ep2

The named cap test, the starting-reads-queued summary test, and the upgrade-hold test (package-level hook swap while an upgrade is in flight) run under -race with no data race reported, as do the plansvc queue tests, including TestQueue_StartingHeldUntilStartReturns, which admits a waiter into held+starting and checks a root starting holds no slot.

```sh inputs=internal/dund/briefchild_test.go,internal/dund/session.go,internal/plansvc/queue.go,internal/plansvc/owners_test.go
set -o pipefail
go test -race -count=1 -run '^(TestBriefChild_FiveAtAgentsMaxFour|TestBriefChild_StartingReadsQueued|TestUpgradeRecordFailureAborts)$' ./internal/dund/
go test -race -count=1 -run '^TestQueue_' ./internal/plansvc/
```
