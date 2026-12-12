# Test plan: st_1m7s61x3hbbjyd1d06q9gk

The spec "budget stop": a per-model spend budget set in /context config stops the run when the model's spend reaches it, and the budget is reported as the reason. `gateUsage` notes usage on the meter, and on the first crossing of a configured budget reports+interrupts once with "model X reached its spend budget: $spent of $limit"; an unbudgeted model never stops.

```sh
set -o pipefail
go test ./cmd/dun/ -run 'TestBudgetStop' -count=1 -v 2>&1 | tail -8
```
