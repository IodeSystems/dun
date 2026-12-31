# Dependencies and the release cascade

dun builds on Go modules and runs one tool. Each has its own repo and its
own Claude session that owns it. dun asks the owner; it does not tag, push or
edit another repo unless the owner (Carl) says so. The procedure is the
`/release` skill (`.claude/skills/release/SKILL.md`).

| | kind | how dun pins it | owner session | aw4 project |
|---|---|---|---|---|
| agentkit | Go module (engine) | `go.mod` | agentkit-f2 (changes go through it, not committed by dun) | — |
| openai-claude-api-shim | Go module (dun imports it directly) | `go.mod` | agentkit-f2 | — |
| std | Go module (the house stdlib: `std/testwait` in tests, `std/testlint` in tools/testlint) | `go.mod` | the std repo (IodeSystems/std; changes go there, then a tag) | — |
| poly-lsp-mcp | Go module only: its `segment` package (dund's code segmenter, `internal/structdoc`); no binary | `go.mod` | poly-lsp-mcp-1c | poly-lsp-mcp |
| raglit | binary, spawned | `release/supported.go` + `release/deps.json` | raglit-a4 | raglit |
| corrallm | the gateway, not pinned | — | corrallm-2c | — |

Session names are as of 2026-11-08; `ListAgents` shows the current ones.
mcpshell was a dependency until 2026-11-30 (decisions.md, "mcpshell and eval
removed"). poly-lsp-mcp's binary was spawned and pinned until 2026-12-28
(decisions.md, "poly-lsp-mcp removed"); the module stays for `segment`.

## What each pin means

- `go.mod`: the agentkit version dun compiles against. A `replace` to
  `../agentkit` is never committed (worktrees cannot resolve it, `decisions.md`).
  The same for std (`github.com/iodesystems/std`, public: no GOPRIVATE or
  token; the local proxy and proxy.golang.org serve its tags). testwait
  lives there now (decisions.md "testwait and testlint live in std").
- `supported.go` `Min`: the oldest tool version dun works with. Raise it only
  when dun starts depending on a flag or behaviour. The comment beside it
  names that dependency.
- `supported.go` `Recommended`: the version dun was tested with. `dun doctor
  --fix` installs it into `$DUN_HOME/tools/<tool>/<version>/<goos>-<goarch>/` (go install on a
  build that is not a release). It must be a tag or a pushed pseudo-version, never
  `latest`.
- `deps.json`: each tool's release tarballs (url, sha256, size) at its
  `Recommended`. Release builds embed it, and download from it on `doctor --fix`
  and when a session first needs a tool (`internal/mcpserver/tools.go`);
  `supported_test.go` checks the two
  agree. It is filled by hand (Makefile, `release:` comment).

dun also probes raglit at run time (`--help` markers,
`internal/harness/raglitcaps.go`), so a newer feature can be used before the
pin moves.

## The cascade

Order: agentkit, then the tools (independent of each other), then dun.

1. **Ask.** Send each owner session one message: pending or active work, a
   release planned, breaks for dun's use. Read `git log <last tag>..origin/main`
   and `gh run list` yourself first so the question is specific.
2. **agentkit.** If dun needs unreleased agentkit commits: Carl approves, push,
   tag `vX.Y.Z`, then `go get github.com/iodesystems/agentkit@vX.Y.Z` in dun.
3. **Tools.** The owner tags and uploads the tarballs. Then in dun:
   set `Recommended` (and `Min` if needed) with a comment saying what the
   version brings, fill `deps.json` from the published tarballs, run
   `go test ./release/` and `make test`.
4. **dun.** Commit the pins (`chore(release): …`). Tagging dun is Carl's call.
   Then `make stage VERSION=vX.Y.Z` builds and uploads a draft release with
   an unsigned manifest, and `make release VERSION=vX.Y.Z` has it signed
   through websign (Carl approves in his browser, 1Password filling the key)
   and publishes it; it checks the draft against the tag before signing, and
   the signature after.
   v0.1.1 (2026-10-25) was the first signed release; v0.1.0 is a tag with no
   release (its run failed in tests).

dun-acp (the gateway and the hostless app, `cmd/dun-acp`) is part of dun's
release, not a release of its own (Carl 2026-12-11): `make dist` builds its
archives beside dun's, the one manifest lists both, and the one signature
covers both. Every installed dun-acp (the hz box, each host install.sh set
up) installs a published release by itself within the hour, so publishing a
dun release deploys it (docs/relay.md "Updating"). Its desk's npm packages
are in the release's notices and license check (`make notices`).

The desk's npm packages are pinned in `desk/package.json` and
`desk/pnpm-lock.yaml`. One chosen for a single job:

| package | version | licence | why |
|---|---|---|---|
| jsqr | 1.4.0, exact | Apache-2.0 | Add a device, Scan its code: the QR decoder where the browser has no `BarcodeDetector` (`desk/src/relay/scan.ts`, loaded only for a scan). The smallest maintained pure-JS decoder, no dependencies; uqr encodes and does not decode |

Go modules chosen for a single job, pinned in `go.mod`:

| module | version | licence | why |
|---|---|---|---|
| github.com/skip2/go-qrcode | v0.0.0-20200617195104-da1b6568686e | MIT | `dun-acp pair --relay URL` with no code: the QR of the slot's link in the terminal: its modules only; pairshow.go draws them in half blocks, black on white (`cmd/dun-acp/pairshow.go`). No dependencies; the last commit, the module has no tags |

Nothing in the cascade pushes or tags without Carl saying so for that repo.

## Session offline readiness

A session must not need the network to read or add a dependency it was handed.
`make setup` is that command: it vendors every dependency of this module from
the local Go module cache with `GOPROXY=off` — no network, no sumdb lookups —
and makes the checkout ready. Run it once in a fresh checkout.

- **What it does.** `GOPROXY=off go mod vendor` writes `vendor/` (~300 MB,
  ~6000 files) from the cache. `go mod download` first would be redundant.
- **What is and is not committed.** `vendor/` is generated, never committed
  (it is in `.gitignore`); a checkout regenerates it with `make setup`.
- **What a session may read.** Vendored sources at relative paths under
  `vendor/` are readable by the session file tools. The module cache itself
  (GOMODCACHE, e.g. `~/.cache/aw4-sandbox/gomod`) is outside what session file
  tools may read by absolute path; `dep.read` covers modules declared in
  `go.mod`, and `vendor/` is the fallback for undeclared code.
- **Warmth is a property of the machine, not the repo.** The cache is warm on
  the aw4 host's shared GOMODCACHE (measured: vendoring takes ~3 s). A session
  on a cold cache or another machine needs the network for the first
  `make setup` / `go get`.
- **Adding a new SDK offline.** `GOPROXY=off go get <module>@<version>` writes
  `go.mod` and `go.sum` from cached `.mod`/`.zip` files — proven with
  pion/webrtc v4.2.29 — but it resolves ONLY versions already in the cache.
  A version bump is a networked act. Pre-warm the cache with the versions a
  task needs before dispatching it (`tools/pinned-tools.sh` warms the tools'
  binaries; the Go module cache is warmed by hand, `go mod download <mod>@<ver>`
  on the host). After an offline `go get`, re-run `make setup`: `go get`
  touches `go.mod`/`go.sum` only, so `vendor/` and `vendor/modules.txt` go
  stale and the next build fails ("inconsistent vendoring") until
  `go mod vendor` — which `make setup` runs — syncs them. (Measured on
  go1.26.11, 2026-12-12, not guessed: the `go get` itself succeeds with
  `vendor/` present.) With `vendor/` there, every `go build` in the checkout
  reads it (`-mod=vendor` is the default then); delete `vendor/` to go back
  to the module cache.
