---
question: What do the fixture-building tests need, and can real downloaded old releases replace the in-test builds?
source: research 2026-12-12; issue i_1m9mbtvhx48d412sn4v60e
---

The four groups that build binaries inside tests today, what each actually
needs from the fixture, and what replaces it. Verified against main@b4c465397.

## Release artifact layout (what a download helper would fetch)

`make dist` (Makefile:181-199) builds per platform (linux/amd64, linux/arm64,
darwin/amd64, darwin/arm64) from a `vX.Y.Z` tag:

- `dun_<os>_<arch>.tar.gz` — contains `dun`, `LICENSE`, `THIRD_PARTY_NOTICES.md`;
  ditto `dun-acp_<os>_<arch>.tar.gz` for `dun-acp`.
- `dun-manifest.json`, unsigned at dist time; `make release` signs the
  manifest with minisign (key in 1Password, `tools/opsign.sh`) and publishes.
- URL pattern `https://github.com/IodeSystems/dun/releases/download/<version>/…`
  (Makefile:156).
- Release binaries are built `-trimpath -tags release -ldflags "-s -w
  -X main.version=<v> -X main.channel=release"` (Makefile:157,189-192), so
  `update.FromBuildInfo` reads them as `Kind=Release, Version=<v>`
  (internal/update/origin.go:41-73: the `-tags release` or
  `main.channel=release` mark is the release test).

The tag list itself is not enumerable from this checkout (`v0.22.0` does not
resolve as a ref here); the issue names v0.21.0 (takes no pidfile lock) and
v0.22.0 (first that takes one). Pinning follows the existing pattern:
`release/deps.json` is "filled by hand from poly-lsp-mcp's and raglit's own
releases … the sha256 and size of each tool's … tar.gz as published"
(Makefile:144-149); the dun releases get the same treatment — real URLs,
sha256, size — and the download helper mirrors `tools/pinned-tools.sh`
(shasum-verified cache in `${XDG_CACHE_HOME:-~/.cache}/dun/pinned`, no
download when the cache matches).

## adopt (cmd/dun/adopt_integration_test.go, v9.9.1/v9.9.2 via -ldflags)

Needs: two `dun` binaries with different `main.version`, old one a dund that
streams a slow turn and re-execs on upgrade; new side must be current.
Replacement: old side = one downloaded release binary (its `main.version` is
already stamped by the release build, no fake needed); new side = this
tree's `dun`, which the build step makes anyway — not an in-test build. Per
the issue, the "older build, no lock" path is covered by a real v0.21.0
(v0.22.0 is the first with the pidfile lock). Where two old builds are
needed, use the two newest releases. Open risk the rework must check: an old
release's adopt/handover behaviour against today's tree — a real cross-version
run may expose behaviour the stamped fakes never did.

## crossbuild (cmd/dun/acp_crossbuild_test.go, v9.8.1/v9.8.2)

Needs: two binaries whose `proto.Version` differs by one, to exercise the
handshake refusal. This is the one group a downloaded release cannot serve
alone: `proto.Version` is 1 in this tree (proto/proto.go:34) and every
published release carries v1, so old release vs this build yields no mismatch
and the refusal cases never fire. The current test's comment already argues
the point in reverse (the old commit's source is unavailable in shallow
clones), and its "-proto version one higher" side exists only because no two
real versions differ. Three ways out, for the dev subtask to pick:

1. Keep ONE stamped build for the bumped side (one in-test build remains —
   against the no-build rule, but the smallest possible violation).
2. Make the version injectable (`var Version` set via `-X`), build the +1
   binary once in the build/CI step next to `dun` itself, test uses the
   download for the old side.
3. Rework the test to old-release-vs-this-build: assert sessions open across
   them at equal protocol, and keep the refusal cases only as long as a
   genuine mismatch exists (option 1 or 2 supplies it when the wire changes).

Old side for all cases: the pinned old release. Note the issue's constraint
"old real dund → today's dun" is satisfiable here because the handshake
compares only the `v` on the hello reply.

## toolver (cmd/dun/toolver_test.go, example.com/faketool via file:// GOPROXY)

Self-exec CANNOT supply these fixtures: `toolOrigin` reads the fixture
binary's own build info with `update.OfFile(r.Path)` (cmd/dun/toolver.go:105-109,
internal/update/origin.go:122), and build info is baked at compile time — a
re-executed test binary reports dun's module, never
`example.com/faketool@v0.1.0/v0.2.5/v0.3.0`. What the group actually tests:

- the decision logic — already table-driven with injected `Origin`
  (TestPlanTool, TestToolWarning); no binary involved;
- the reading side — already unit-tested in internal/update
  (TestFromBuildInfo, TestLdflagX in update_test.go);
- one real conformance point: a real on-disk binary reads the right origin.
  Replace the go-install fixture with a seam (package var around `update.OfFile`
  the test swaps), plus the shared conformance check below.

## stamps (internal/update/update_test.go, six ldflag variants in a temp module)

TestOfFile_RealBinaries exists to prove real `go build -ldflags` output parses.
The parsing is unit-tested (TestFromBuildInfo, TestLdflagX already cover the
spaces-in-value case). One conformance check covers the rest, with no build:
`update.OfFile(os.Executable())` — the test binary `go test` built from this
checkout — reads `Kind=Checkout` (a source build), and `update.OfFile` on the
pinned release download reads `Kind=Release` with the pinned version. Both
need no compile; the download is the same cached artifact the adopt/cross
helper uses.

## Times baseline for docs/notes/test-times.md

Current go test step: 108 s total; cmd/dun 14.6 s; TestAdoptAcrossDundReexec
was 86.79 s before the 2026-11-18 parallelism pass, 8.14 s after. The
fixture builds this change removes are inside cmd/dun's 14.6 s.