# Test plan: st_1m9bqnfj48vhxasb50nkm1

The two specs are proven by their named tests, driven through the real chain with OnToolEnd installed:

- `TestToolResultEventKeepsAppendedDiagnostics` writes a broken file via `leanCall` (full dispatch incl. `withToolEvents`) and asserts the recorded `ToolEnd.Result` ends with the same diagnostics block the model saw.
- `TestCleanWriteResultUnchangedInRecord` writes a clean file; the recorded `ToolEnd.Result` equals the model's result bytes exactly, with no diagnostics content and no stray trailing whitespace.

```sh produces=out.log inputs=internal/harness/leantools.go,internal/harness/nearloop.go,internal/harness/toolevents.go,internal/harness/postwrite_test.go
set -e
cd "$(git rev-parse --show-toplevel)"
go test ./internal/harness/ -run 'TestToolResultEventKeepsAppendedDiagnostics|TestCleanWriteResultUnchangedInRecord' -v 2>&1 | tee "$OUT/out.log"
grep -q -- '--- PASS: TestToolResultEventKeepsAppendedDiagnostics' "$OUT/out.log"
grep -q -- '--- PASS: TestCleanWriteResultUnchangedInRecord' "$OUT/out.log"
```
