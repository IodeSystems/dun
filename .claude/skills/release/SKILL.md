---
name: release
description: Prepare and run a dun release cascade — check dependencies and in-flight work, ask each owner session, pin the new versions, test, and (only when Carl asks in this conversation) tag, sign and publish. Use for "/release", "prepare a release", "cut vX.Y.Z", "release cascade".
---

# /release — the dun release cascade

Dependencies release first, then dun. Each has its own repo and owner session. Pin rules: `docs/dependencies.md`; read it first.

**Hard rule.** Never tag, push or edit another repo: its owner session does, with Carl's OK for that repo. dun is tagged, pushed, signed and published only when Carl asks in this conversation; an earlier "go" does not carry over.

## 0. Branches (Carl 2026-12-17: "responsible sdlc")

Supersedes 2026-11-09 (main the development line, no dev). Why: docs/decisions.md "Branches: dev, vN.x release branches, RC tags".

- **`dev`**: all work lands here (builders, aw4, the lead's merges); aw4 never pushes main. ci.yml runs the smoke on every push (`bin/pre-commit.sh`), and nightly.yml the full suite on dev's HEAD each night; a dev whose smoke passed is the unstable channel's newest (docs/decisions.md "Three test tiers: smoke, CI, nightly"). The beta channel is the rcs: `make release` of an rc, or of a final newer than every rc, also uploads the signed manifest to the rolling `beta-channel` prerelease (docs/relay.md "Channels").
- **Topic branches**: one short-lived branch per piece, named for the work (`ragcore`, `fix-dead-server`), never for a stage. Merged into dev or deleted; delete a merged branch and its worktree.
- **`vX.Y.x`**: the release branch, cut from dev. Rcs `vX.Y.Z-rc.N` are tagged there as GitHub prereleases (installable from their tag, never "latest", so no release client reads them). Fixes go here and merge back into dev at once.
- **Final `vX.Y.Z`**: on the commit of the rc Carl accepted after testing; `main` fast-forwards to it. main is the latest release, never a development line; nothing else is pushed to it.
- **Patch to a past release**: on its `vX.Y.x`, rc first, tagged `vX.Y.Z+1`, merged back into dev.
- v0.25.0 was the last release cut from main (58f12751, where dev was created).

## 1. What dun depends on

| dependency | kind | pinned in | owner session |
|---|---|---|---|
| agentkit | Go module (engine), plus submodules `agentkit/adapt`, `agentkit/trust/keypart` (own tags) | `go.mod` | agentkit-f2 |
| openai-claude-api-shim | Go module, imported directly; agentkit pins it too | `go.mod` | agentkit-f2 |
| std | Go module (`std/testwait`, `std/testlint`) | `go.mod` | IodeSystems/std repo |
| bubbleteandmd | Go module (Markdown rendering) | `go.mod` | ask Carl |
| poly-lsp-mcp | Go module only (`segment`); no binary since 2026-12-28 | `go.mod` | poly-lsp-mcp-1c |
| raglit | spawned binary (bundled extension); some packages imported | `release/supported.go` + `release/deps.json`; `go.mod` | raglit-a4 |
| corrallm | the LLM gateway, runtime, not pinned | — | corrallm-2c |

Session names change: match them to repos with `ListAgents`. No live owner: ask Carl.

## 2. Check in-flight work yourself first

So each owner gets a specific question. Per repo, `d=~/local/src/iodesystems/<repo>`:

```sh
t=$(git -C $d describe --tags --abbrev=0)
git -C $d rev-list --count $t..HEAD          # commits since the last tag
git -C $d rev-list --count $t..@{u}          # of them pushed
git -C $d status --short                      # dirty?
git -C $d log --oneline $t..HEAD | grep -E '!:|BREAKING'   # breaking changes
(cd $d && gh run list -L 3)                   # CI (it runs on push only)
```

dun: `git log --oneline <last dun tag>..origin/dev`, branches not yet on dev, and `GOWORK=off go build ./...` (dev builds against its pins with no local `go.work`). A branch built against an untagged agentkit cannot land until that agentkit is tagged.

## 3. Ask each owner (one message each)

One `SendMessage` per owner, with what you found:

- what is in flight or unfinished, and whether it goes in this release;
- the planned release: version and commit (a `!` commit is a breaking bump, minor in 0.x);
- anything that breaks dun's use (name it: the flags dun passes, the API it imports).

State the order, and that nothing is tagged without Carl's OK. Wait for every answer; record versions, commits and breaking notes.

## 4. The cascade order

1. **shim, then agentkit** (agentkit pins the shim); **std** and **bubbleteandmd** are independent. The owner tags after Carl's OK. Then in dun: `go get github.com/iodesystems/agentkit@vX.Y.Z` (and the submodules, shim, std as needed); `go mod tidy`.
2. **The tool** (raglit). The owner tags and uploads tarballs. Then in dun:
   - `release/supported.go`: `Recommended`, with a comment on what the version brings and any break. Raise `Min` only if dun now depends on a flag or behaviour.
   - `release/deps.json`: url, sha256, size of each published tarball. Download and hash them yourself (`sha256sum`, `stat -c %s`); never copy a hash you did not compute.
   - `site/registry/v1/tools/<tool>/*.json`: `recommended`.
   - dun's notes on the tool's surface if it changed (raglit's flags and markers in `internal/harness/raglitcaps.go`).
3. **dun.** Commit all pins as `chore(release): …`. Then:
   - `GOWORK=off go build ./... && GOWORK=off go vet ./...`;
   - `bin/pre-commit.sh` (the smoke), `make test-changed`, `make test-pinned`, `go test ./release/`. Check exit codes; never pipe a test run through `tail`. The full suite is CI's, on the release branch's commit (and the nightly's on dev); `make test` locally only for a wide change;
   - release.yml starts every platform's build before the draft (`tools/smoke-release.sh`, step 5.6); run it here on a `make dist` of this machine's platform: `tools/smoke-release.sh dist/vX.Y.Z linux_amd64 vX.Y.Z`;
   - optional smoke: a few Terminal-Bench tasks on a build of the pinned set (`examples/harbor`), within Carl's budget.

corrallm's release is its own. Ask only what changes reach dun's use of the gateway.

## 5. Cut, rc, tag, sign, publish — only when Carl asks

Each step that tags or pushes is Carl's call in this conversation; an rc's "go" does not carry over to the final. `DRY_RUN=1` on `make rc-branch` or `make tag` runs every check and pushes nothing.

1. **Version.** Minor for features or breaking changes in 0.x, patch for fixes only. Last tags: `git tag --sort=-creatordate | head`. Never rebase or force a pushed branch.
2. **Cut the branch** (new minor; a patch uses its existing `vX.Y.x`, step 8):

   ```sh
   git fetch origin
   make rc-branch VERSION=v0.26          # pushes origin/dev's commit as v0.26.x
   git checkout v0.26.x
   ```

   Refuses if `v0.26.x` exists here or on origin. ci.yml runs the full suite on the push (a dev push runs only the smoke). Read the night's nightly.yml run on that commit first: its failures and regressions are what the rc would ship.
3. **Rc: CI clean, then tag, then release from CI's commit** (Carl 2026-12-11). On `v0.26.x`, once ci.yml's full run passed on HEAD:

   ```sh
   make tag VERSION=v0.26.0-rc.1
   ```

   Refuses unless: HEAD on `v0.26.x` and pushed there; tree clean; tag new; `v0.26.0` not tagged; ci.yml's full suite passed on the commit (waits for a running one; a dev push's smoke run never counts). Then pushes the tag and starts release.yml, which drafts a **prerelease** from that commit (no tests of its own; refuses a commit ci.yml's full suite has not passed; no draft unless every platform's build starts, step 6). `make release VERSION=v0.26.0-rc.1` (step 6) publishes it `--prerelease --latest=false`: installable from `https://github.com/IodeSystems/dun/releases/download/v0.26.0-rc.1/…`, never read by a release client (releases/latest).
4. **Harden.** A fix goes on the release branch and into dev at once:

   ```sh
   git checkout v0.26.x && git merge --no-ff <fix-branch>   # or commit there
   git push origin v0.26.x                                  # ci.yml runs the full suite
   git checkout dev && git pull --ff-only && git merge --no-ff v0.26.x && git push origin dev
   make tag VERSION=v0.26.0-rc.2                            # on v0.26.x, after ci passes
   ```

   Every fix after an rc means a new rc; the final goes only on an rc's commit. Locally the smoke (`BASE=origin/v0.26.x bin/pre-commit.sh`) and `make test-changed BASE=origin/v0.26.x` are enough: the full suite's authority is CI's run on the tagged commit.
5. **Final, when Carl accepts an rc after testing.** HEAD at that rc's commit:

   ```sh
   git checkout v0.26.x && git pull --ff-only
   make tag VERSION=v0.26.0
   ```

   Refuses unless the commit carries a `v0.26.0-rc.N` tag whose release is signed and published, and ci.yml's full suite passed on it. It prints the route (`tools/release-route.sh`): "release.yml promotes v0.26.0-rc.N" (the rc's manifest names this commit) or "builds v0.26.0 from source" (the rc predates increment 1). For the newest final it refuses before tagging if origin/main is not an ancestor; then pushes the tag, fast-forwards main (`git push origin <sha>:refs/heads/main`, no force), starts release.yml. A patch to an older line (v0.25.1 after v0.26.0) leaves main alone.
   **A promoted final** (docs/notes/build-once-promote.md "Promotion"): release.yml's promote job downloads the rc's signed release, checks the signature and every archive's sha256 (`mkmanifest -promote`), copies the archives, writes the final's manifest (the final's version, the rc's builds), asks the published updaters (`tools/check-accepts.sh`, release and rc), then the smoke starts those bytes on the 4 runners (they say the rc's tag) and the draft uploads them. No build, rebuild or compare: the rc's run did those. The rc's release is not touched. Carl then signs as for any release (step 6); `make release` checks the draft against the rc's own signed release (every archive's sha256 and size, the notices) before asking him, and the same run uploads the final's signed manifest to beta-channel.
   **The way back** (a promotion that fails or is in doubt): `gh workflow run release.yml --ref v0.26.x -f version=v0.26.0 -f how=build` builds the final from source, the old way; or locally `make stage VERSION=v0.26.0`, then `make release` as usual. Delete a bad draft first (`gh release delete v0.26.0 --yes`, only a draft, only when Carl says).
6. **Stage, sign, publish.** release.yml builds the DRAFT from the tagged commit (`make dist`: dun and dun-acp per platform, with the desk), or for a promoted final copies the rc's archives (step 5); unsigned manifest; clients never see drafts. Before the draft, each platform's archives start on a runner of that platform (linux amd64 and arm64, darwin arm64 and amd64): `tools/smoke-release.sh` runs `--version`, `dun dund wake --help` (names `--start`), `trust --help`, and `dun-acp serve --hostless` on loopback in a temp home until `/healthz` and the desk answer, then stops it. A failure names the platform and step, and no draft is made: fix on the release branch, new rc. `make stage VERSION=…` does the same build and upload here (gh, go, git, pnpm; tag pushed and on HEAD; clean tree).
   **Carl approves signing and publishing.** `make release VERSION=…` checks the draft against the tag (versions, each archive's sha256 and size, tool pins, key_next), has the manifest signed, checks the signature as a client does, and publishes: an rc as prerelease, never latest; a final as latest when it is the newest final. The key is in 1Password, never on this machine; dun's `.env.local` stores a websign proposer token (`websign enroll`), and the request shows on websign's home page (https://websign.iodesystems.com).
   A rerun on a release published already (a run stopped before the beta-channel upload) checks its signature and does that upload only.
   When Carl says publish: run `YES=1 make release VERSION=…` in the background, give him the version and the manifest sha256 it prints. He opens the page, 1Password fills dun's key, his browser signs. YES=1 because his signing IS the yes; never sign any other way on his behalf. Report the release URL once published.
   **Two names** (docs/notes/build-once-promote.md): the manifest's top `version` is the release, each artifact's `version` the tag its binary was built as and `commit` its commit; installs write `<binary>.release.json`. A promoted final's artifacts say the rc's tag; checkrelease accepts them only when they name the tag's commit and match the rc's own signed release (sign-release.sh passes `-commit` and `-rc`). Increment 4 is for review before its first real tag.

   **Reproducible and attested** (increment 3): release.yml's rebuild job builds the commit again on ubuntu-24.04-arm with no caches, beside build; the reproduced job compares (`tools/compare-dist.sh`), and a different sha256 for any archive stops the run before a draft. The log names each member that differs; `dist` and `dist-rebuild` stay 3 days (`gh run download`). Before the first real tag, check that ci.yml's unstable-reproduced job is green on recent dev pushes (the same compare across architectures, every push). The draft job attests every archive and the manifest. Check one before signing: `gh attestation verify dist/vX.Y.Z/dun_linux_amd64.tar.gz -R IodeSystems/dun --signer-workflow IodeSystems/dun/.github/workflows/release.yml`. To reproduce locally: `make dist-check RELEASE_VERSION=vX.Y.Z` (two full builds; needs GNU tar and GNU gzip).
7. **dun-acp deploys itself** (finals only). Publishing is the deploy (Carl 2026-12-11): every installed dun-acp, hz included, runs `dun-acp update` from its timer within the hour and restarts onto the release (docs/relay.md "Updating"). Check hz took it: the app's System dialog shows `dun-acp vX.Y.Z`, or `journalctl --user -u dun-acp-update` on hz. Nothing is copied to hz by hand.
8. **Patch to a past release:** `git checkout v0.25.x`, the fix there (into dev at once, step 4), `make tag VERSION=v0.25.1-rc.1`, then `make tag VERSION=v0.25.1` on that rc's commit; sign and publish as above.

## 6. Report

A table per repo: last tag → new tag (or "no change"), commit, what it brings, breaking notes for dun, who tagged. Then dun's pins, test results, the published release and its verification, or which step is waiting and on whom.
