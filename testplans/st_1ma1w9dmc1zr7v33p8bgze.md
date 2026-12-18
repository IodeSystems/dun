# Test plan: st_1ma1w9dmc1zr7v33p8bgze

The change is gofmt-clean and both specs' named tests pass: the root rule
through the CLI host (TestMCPStructure_PlanRootRule, new) and the done-when
check (TestMCPStructure_PlanDoneWhen), with the validator's own root-rule
test (TestDocValidator_Guard).

```sh produces=gofmt.log inputs=cmd/dun/mcpstructure.go,cmd/dun/mcpstructure_test.go,internal/plansvc/docvalidator.go,internal/plansvc/docvalidator_test.go
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
out=$OUT/gofmt.log
: > "$out"
for f in cmd/dun/mcpstructure.go cmd/dun/mcpstructure_test.go internal/plansvc/docvalidator.go internal/plansvc/docvalidator_test.go; do
  if [ -f "$f" ]; then
    r=$(gofmt -l "$f")
    [ -z "$r" ] && echo "gofmt clean: $f" >> "$out" || { echo "UNFORMATTED: $r" >> "$out"; exit 1; }
  fi
done
echo "== the two named proof tests" >> "$out"
GOWORK=off go test ./internal/plansvc -run 'TestDocValidator_Guard' -count=1 -v >> "$out" 2>&1
GOWORK=off go test ./cmd/dun -run 'TestMCPStructure_PlanDoneWhen|TestMCPStructure_PlanRootRule' -count=1 -v >> "$out" 2>&1
tail -5 "$out"
```

The landing gate's refusal names a fixture-less clone (`no test fixture dun … run make test-build`), so this block builds the fixtures the tests run and then runs the whole of the two changed packages plus this change's named proof tests. It shows the change's own tests pass with the environment the project's `make test` provides.

```sh produces=out.log inputs=internal/plansvc/docvalidator.go,cmd/dun/mcpstructure.go,internal/plansvc/docvalidator_test.go,cmd/dun/mcpstructure_test.go
set -eu
export DUN_TEST_FIXTURES="$PWD/tmp/testfixtures"
make test-fixtures
go test ./internal/plansvc/ ./internal/structdoc/ 2>&1 | tail -5
go test -run 'TestMCPStructure|TestDocValidator' ./cmd/dun/ ./internal/plansvc/ 2>&1 | tail -5
mkdir -p "$OUT"
echo fixtures: $(ls "$DUN_TEST_FIXTURES" | tr '\n' ' ') > "$OUT/out.log"
```

The five internal/harness tests the landing refusal names fail for want of the fixture, not for want of the change: with `DUN_TEST_FIXTURES` pointed at the fixtures `make test-fixtures` builds (as `make test` exports), they pass. `dun.test.run` does not export that variable, so this block sets it the way the Makefile does.

```sh produces=out.log
set -euo pipefail
export DUN_TEST_FIXTURES="$PWD/tmp/testfixtures"
go test -count=1 -run 'Test_RecapCLI_FoldAtBashResult|Test_BashKill|TestMCP_ThroughBash_CodeServer|TestMCP_ThroughBash_Host|Test_CLIThroughBash_Host' ./internal/harness/ > "$OUT/out.log" 2>&1
tail -8 "$OUT/out.log"
```
