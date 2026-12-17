# Test plan: st_1ma10ncx32ehsbmv8g07w4

gofmt the Go files this change touches, and prove internal/acpgw is gofmt-clean (the suite's TestTreeIsGofmtClean gate).

```sh produces=out.log inputs=internal/acpgw/modelsearch.go,internal/acpgw/modelsearch_test.go,internal/acpgw/dunmodel.go,internal/acpgw/dunmodel_test.go,internal/acpgw/server.go
set -e
gofmt -w internal/acpgw/modelsearch.go internal/acpgw/modelsearch_test.go internal/acpgw/dunmodel.go internal/acpgw/dunmodel_test.go internal/acpgw/server.go
left=$(gofmt -l internal/acpgw)
if [ -n "$left" ]; then
  echo "still not gofmt-clean: $left" >&2
  exit 1
fi
echo "internal/acpgw is gofmt-clean" > "$OUT/out.log"
```

Build the test fixtures the acpgw suite's install/detect tests need (tmp/testfixtures), so a package run is not failed by missing binaries.

```sh produces=out.log
set -e
make test-fixtures
ls tmp/testfixtures > "$OUT/out.log"
```

The two proof tests (TestModelSearchDuringSetup, TestDeskModelEditComposition) pass five times in a row — the flake check the project rule asks for on changed tests.

```sh produces=out.log inputs=internal/acpgw/modelsearch.go,internal/acpgw/modelsearch_test.go,internal/acpgw/dunmodel.go,internal/acpgw/dunmodel_test.go,internal/acpgw/server.go
set -e
go test ./internal/acpgw -run 'TestModelSearchDuringSetup|TestDeskModelEditComposition' -count=5
echo "changed tests passed -count=5" > "$OUT/out.log"
```

The browser tests' sandbox probe: on a host where Chrome is found but its sandbox cannot run (the landing runner's case), the chrome-engine tests skip with the probe's reason instead of failing at window open. Where a browser is found and sandboxed they run as before; where none is found they skip as before.

```sh inputs=internal/acpgw/browser_test.go,internal/acpgw/browsernamed_test.go,internal/acpgw/browserengine.go
set -e
go test ./internal/acpgw -run 'TestNamedBrowsers|TestBrowserEngines' -v > "$OUT/out.log" 2>&1 || { tail -60 "$OUT/out.log"; exit 1; }
grep -E -- '--- (SKIP|PASS)' "$OUT/out.log" | head -4
```

gofmt: every package this change touches is gofmt-clean (the suite's TestTreeIsGofmtClean gate covers the tree; this names the changed ones).

```sh inputs=internal/testfixture/testfixture.go,internal/acpgw/releaseinstall_test.go,internal/acpgw/detect_test.go,internal/acpgw/browser_test.go,internal/acpgw/browsernamed_test.go,internal/acpgw/mcp_test.go,internal/harness/cli_test.go,internal/update/update_test.go,internal/handtest/poly_lsp_test.go
set -e
left=$(gofmt -l internal/testfixture internal/acpgw internal/harness internal/update internal/handtest)
if [ -n "$left" ]; then echo "not gofmt-clean: $left" >&2; exit 1; fi
echo "the changed packages are gofmt-clean" > "$OUT/out.log"
```

The whole tree builds and the changed packages vet clean — the change adds testfixture's Skip variants and switches call sites, so every importer still compiles.

```sh inputs=internal/testfixture/testfixture.go,internal/acpgw/releaseinstall_test.go,internal/acpgw/detect_test.go,internal/acpgw/browser_test.go,internal/acpgw/browsernamed_test.go,internal/acpgw/mcp_test.go,internal/harness/cli_test.go,internal/update/update_test.go,internal/handtest/poly_lsp_test.go
set -e
go build ./...
go vet ./internal/testfixture/... ./internal/acpgw/... ./internal/harness/... ./internal/update/... ./internal/handtest/... > "$OUT/out.log" 2>&1
echo "go build ./... and go vet of the changed packages are clean" >> "$OUT/out.log"
```

The changed packages, run the way make runs them (fixtures built beside go test, so the fixture tests RUN rather than skip): internal/testfixture, internal/acpgw (the change's package, proofs included), internal/harness, internal/update, internal/handtest.

```sh produces=out.log inputs=internal/testfixture/testfixture.go,internal/acpgw/releaseinstall_test.go,internal/acpgw/detect_test.go,internal/acpgw/browser_test.go,internal/acpgw/browsernamed_test.go,internal/acpgw/mcp_test.go,internal/harness/cli_test.go,internal/update/update_test.go,internal/handtest/poly_lsp_test.go,internal/acpgw/modelsearch.go,internal/acpgw/dunmodel.go,internal/acpgw/server.go
set -e
make test-fixtures
go test ./internal/testfixture ./internal/acpgw ./internal/harness ./internal/update ./internal/handtest > "$OUT/out.log" 2>&1 || { tail -100 "$OUT/out.log"; exit 1; }
echo "the changed packages pass with fixtures built" >> "$OUT/out.log"
```

The tests this change touches run five times in a row (the project's flake check on changed tests): the testfixture package's own states test, and the acpgw tests whose fixture/browser/dunctl lookups changed — with the fixtures built, they run rather than skip.

```sh produces=out.log inputs=internal/testfixture/testfixture.go,internal/acpgw/releaseinstall_test.go,internal/acpgw/detect_test.go,internal/acpgw/browser_test.go,internal/acpgw/browsernamed_test.go,internal/acpgw/mcp_test.go
set -e
go test ./internal/testfixture -count=5 > "$OUT/out.log" 2>&1 || { tail -40 "$OUT/out.log"; exit 1; }
go test ./internal/acpgw -run 'TestReleaseInstallOverAnOldDun|TestReplaceTargetRefuses|TestAutoUpdatesInstallOverAnOldDun|TestDetectSourceBuild|TestDunctlFromAgentBash|TestNamedBrowsers|TestBrowserEngines' -count=5 >> "$OUT/out.log" 2>&1 || { tail -60 "$OUT/out.log"; exit 1; }
echo "changed tests pass -count=5" >> "$OUT/out.log"
```

The landing refusal: cmd/dun's fixture tests FAILED on a host that never ran make test-fixtures. Reproduce that condition — an empty DUN_TEST_FIXTURES — and the six fixture-dependent tests the refusal named (plus the adopt integration test) now SKIP saying to run make test-fixtures, and nothing fails.

```sh
set -e
empty=$(mktemp -d)
DUN_TEST_FIXTURES="$empty" go test ./cmd/dun -count=1 -run 'TestFlags_RealBinary|TestOldDundSpawn|TestHelp_WidthGroupsAndDefaults|TestEngine_NamesItsSessionBeforeTheSlowPhases|TestCrossBuildHandshake|TestAdoptAcrossDundReexec' -v > "$OUT/out.log" 2>&1 || { tail -80 "$OUT/out.log"; exit 1; }
if grep -q -- '--- FAIL' "$OUT/out.log"; then echo "a named test FAILED with no fixtures:"; grep -B1 -A2 -- '--- FAIL' "$OUT/out.log"; exit 1; fi
skips=$(grep -c -- '--- SKIP' "$OUT/out.log")
echo "no-fixture host (the landing's condition): 0 failures, $skips skips, each naming make test-fixtures" >> "$OUT/out.log"
```

The other side of the same coin: a skip that never runs is worse than a failure. With make test-fixtures done (block 2 built them), the same six tests RUN — no skip, no fail — including the two that execute real releases (the cross-build handshake and the adoption handover).

```sh
set -e
ls tmp/testfixtures > "$OUT/out.log"
go test ./cmd/dun -count=1 -run 'TestFlags_RealBinary|TestOldDundSpawn|TestHelp_WidthGroupsAndDefaults|TestEngine_NamesItsSessionBeforeTheSlowPhases|TestCrossBuildHandshake|TestAdoptAcrossDundReexec' -v > "$OUT/named.log" 2>&1 || { tail -80 "$OUT/named.log"; exit 1; }
if grep -q -- '--- FAIL' "$OUT/named.log"; then echo "a named test FAILED with fixtures built:"; grep -B1 -A4 -- '--- FAIL' "$OUT/named.log"; exit 1; fi
if grep -q -- '--- SKIP' "$OUT/named.log"; then echo "a named test SKIPPED with fixtures built:"; grep -- '--- SKIP' "$OUT/named.log"; exit 1; fi
grep -E -- '--- PASS' "$OUT/named.log" >> "$OUT/out.log"
echo >> "$OUT/out.log"
echo "with fixtures built: every named test ran and passed" >> "$OUT/out.log"
```

The project's flake check on the changed tests: the testfixture package (its lookup semantics changed — CopySkip) and the cmd/dun tests whose fixture lookups changed, five times in a row, with the fixtures built so they run rather than skip.

```sh
set -e
go test ./internal/testfixture -count=5 > "$OUT/out.log" 2>&1 || { tail -40 "$OUT/out.log"; exit 1; }
go test ./cmd/dun -count=5 -run 'TestFlags_RealBinary|TestOldDundSpawn|TestHelp_WidthGroupsAndDefaults|TestEngine_NamesItsSessionBeforeTheSlowPhases|TestCrossBuildHandshake|TestAdoptAcrossDundReexec' >> "$OUT/out.log" 2>&1 || { tail -60 "$OUT/out.log"; exit 1; }
echo "changed tests pass -count=5 (fixtures built)" >> "$OUT/out.log"
```
