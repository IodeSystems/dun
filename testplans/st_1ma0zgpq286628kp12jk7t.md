# Test plan: st_1ma0zgpq286628kp12jk7t

The tee prices a round before Done reaches the reader, and the spend promise still holds.

`TestReasoningTee_CostPricedBeforeDone` streams a round whose Done chunk is followed only by the stream's close, with the usage hook held open until the test releases it: if the reader sees Done while the hook has not run — the ordering at fault, where the reader's turn-end snapshots the run's cost before the tee's `track.noteCost` — the test fails on the spot. With the fix it passes: the hook runs before the held chunk is delivered, exactly once, carrying the round's reported usage. The pre-fix ordering was verified to fail this test (Done received at the reader before pricing).

`Test_StepRunCost` (reported / estimate / unreported) is unchanged and passes: a completed run reports its cost.

The block also checks the two changed files are gofmt-clean.

```sh inputs=internal/harness/reasoning.go,internal/harness/reasoning_test.go,internal/harness/cost_test.go
set -e
out=$(gofmt -l internal/harness/reasoning.go internal/harness/reasoning_test.go)
if [ -n "$out" ]; then echo "not gofmt-clean: $out"; exit 1; fi
go test ./internal/harness/ -count=1 -v -run 'TestReasoningTee_CostPricedBeforeDone|Test_StepRunCost'
```
