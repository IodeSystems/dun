# Test plan: st_1m7s61x3hbbjyd1d06q9gk

The spec "budget stop": a per-model spend budget set in /context config stops the run when the model's spend reaches it, and the budget is reported as the reason. `gateUsage` notes usage on the meter; at a configured budget it reports "model X reached its spend budget: $spent of $limit" once per budget (a changed budget re-arms it) and interrupts on every note while the budget is reached. Every turn on a model at its budget is refused before its first request (harness `budgetRefusal`); an unbudgeted model never stops.

```sh
set -o pipefail
go test ./cmd/dun/ -run 'TestBudgetStop' -count=1 -v 2>&1 | tail -8
go test ./internal/harness/ -run 'TestBudgetRefusal' -count=1 -v 2>&1 | tail -4
```
