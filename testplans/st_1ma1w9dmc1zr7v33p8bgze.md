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
