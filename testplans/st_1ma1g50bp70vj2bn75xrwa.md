# Test plan: st_1ma1g50bp70vj2bn75xrwa

The project's local gate (`make test-changed`, which builds the test fixtures first): the changed package internal/harness — the package whose `waitIdle` helper was rewritten as a bounded testwait poll with a 90 s named limit — plus its importers, then the changed test file's tests again with `-count=5` per the project's flake discipline. Everything passes.

```sh produces=test-changed.log inputs=internal/harness/subisolation_test.go
set -euo pipefail
make test-changed BASE=main 2>&1 | tee "$OUT/test-changed.log" | tail -60
```
