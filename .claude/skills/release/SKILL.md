---
name: release
description: Prepare and run a dun release cascade — check dependencies and in-flight work, ask each owner session, pin the new versions, test, and (only when Carl asks in this conversation) tag, sign and publish. Use for "/release", "prepare a release", "cut vX.Y.Z", "release cascade".
---

# /release — the dun release cascade

dun builds on Go modules and spawns tools; each lives in its own repo with its
own owner session. A dun release is the last step of a cascade: dependencies
first, then dun. The rules for each pin are in `docs/dependencies.md`; read it
first. This skill is the procedure.

**Hard rule.** Nothing in another repo is tagged, pushed or edited by this
session: its owner does it, with Carl's OK for that repo. dun itself is tagged,
pushed, signed and published only when Carl asks for it in this conversation
(an earlier "go" does not carry over).

## 0. Branches (USER 2026-11-09: "pick a system and keep it")

- **`main` is the development line.** Work we have committed to goes on
  `main`, merged once its checks pass. There is no `next`, `dev`, `final` or
  staging branch.
- **Work not yet committed to** goes on one short-lived topic branch per
  piece, named for the work (`ragcore`, `fix-dead-server`), never for a
  stage (`next`, `final`, `-v2`). It is either merged into `main` or deleted.
  Delete a branch (and its worktree) once it is merged.
- **A release is an annotated tag on `main`** (`vX.Y.Z`). Tags are
  branchable: a patch for a past release goes on `release/vX.Y`, cut from
  its tag only when a patch is needed, with fixes cherry-picked from `main`,
  and tagged `vX.Y.Z+1` from there.

## 1. What dun depends on

| dependency | kind | pinned in | owner session (check `ListAgents`) |
|---|---|---|---|
| agentkit | Go module (engine) | `go.mod` | agentkit-f2 |
| openai-claude-api-shim | Go module (dun imports it directly; also under agentkit) | `go.mod` | agentkit-f2 |
| gwag | Go module | `go.mod` | — (ask Carl) |
| poly-lsp-mcp | spawned binary (shared daemon) | same | poly-lsp-mcp-1c |
| raglit | spawned binary (bundled extension) | same | raglit-a4 |
| corrallm | the LLM gateway (runtime, not pinned) | — | corrallm-2c |

Session names change: list them with `ListAgents` and match by repo. A repo
with no live owner session: ask Carl.

## 2. Check in-flight work yourself first

For each repo under `~/local/src/iodesystems/<repo>`, so the question to its
owner is specific:

```sh
t=$(git -C $d describe --tags --abbrev=0)
git -C $d rev-list --count $t..HEAD          # commits since the last tag
git -C $d rev-list --count $t..@{u}          # of them pushed
git -C $d status --short                      # dirty?
git -C $d log --oneline $t..HEAD | grep -E '!:|BREAKING'   # breaking changes
(cd $d && gh run list -L 3)                   # CI (it runs on push only)
```

And dun's own: `git log --oneline <last dun tag>..main`, the branches not yet on
main, and whether main builds against its pinned versions **without** a local
`go.work` (`GOWORK=off go build ./...`): a branch built against an untagged
agentkit cannot land until that agentkit is tagged.

## 3. Ask each owner (one message each)

Send each owner session one message (`SendMessage`), with what you found:

- what is in flight or not done, and whether it goes in this release;
- the release it plans: version and commit (a `!` commit means a breaking
  bump, a minor one in 0.x);
- anything that breaks dun's use (name how dun uses it: the flags it passes,
  the API it imports).

Say the order and that nothing is tagged without Carl's OK. Wait for every
answer; record them (versions, commits, breaking notes) before going on.

## 4. The cascade order

1. **shim**, then **agentkit** (agentkit pins the shim). The owner tags after
   Carl's OK. Then in dun: `go get github.com/iodesystems/agentkit@vX.Y.Z` and
   the shim if dun imports it directly; `go mod tidy`.
2. **The tools** (independent of each other). The owner tags and uploads the
   tarballs. Then in dun:
   - `Recommended` in `release/supported.go`, with a comment saying what the
     version brings and any break; raise `Min` only if dun now depends on a
     flag or behaviour;
   - `release/deps.json`: url, sha256 and size of each published tarball.
     Download them and hash them yourself (`sha256sum`, `stat -c %s`); do not
     copy a hash you did not compute;
   - the tool's registry entry (`site/registry/v1/tools/<tool>/*.json`)
     `recommended`;
   - dun's notes on the tool's surface if it changed (e.g. `internal/harness/mcp.go`'s
     node_query notes for poly-lsp-mcp).
3. **dun.** All pins committed as `chore(release): …`. Then:
   - `GOWORK=off go build ./... && GOWORK=off go vet ./...`;
   - `make test` and `go test ./release/` (check exit codes; never pipe a
     test run through `tail`);
   - optional smoke: a few Terminal-Bench tasks on a build of the pinned set
     (`examples/harbor`), within the budget Carl set.

corrallm is not pinned; its release is its own. Ask it only what changes
reach dun's use of the gateway.

## 5. Land, tag, sign, publish — only when Carl asks

When Carl says to release vX.Y.Z (in this conversation):

1. The release is cut from `main` (section 0): the tested commit is on
   `main` already; a patch release is cut from `release/vX.Y`. Never rebase
   or force a pushed branch.
2. Pick the version: minor for features or breaking changes in 0.x, patch for
   fixes only. Last tags: `git tag --sort=-creatordate | head`.
3. **CI clean, then tag, then release from CI's commit** (Carl 2026-12-11:
   "ci clean => tag => release off of ci commit"). Push main
   (`git push origin main`); ci.yml runs `make test` against the pinned tools
   on that commit. Then `make tag VERSION=vX.Y.Z`: it waits for ci.yml on
   HEAD, refuses if it failed (fix, push, and tag the commit it passes on;
   never tag a commit CI has not passed), tags that commit, pushes the tag,
   and starts release.yml. Locally, `make test-changed` while working is
   enough: the full suite's authority is CI's run on the commit you tag.
4. **Stage:** release.yml builds the DRAFT from the tagged commit (`make
   dist`: dun and dun-acp per platform, with the desk) with an unsigned
   manifest; clients never see drafts. It runs no tests and refuses a tag
   whose commit ci.yml has not passed. `make stage VERSION=vX.Y.Z` does the
   same build locally when this machine can (its node must have TypeScript
   support for the web app's expo export).
5. **Sign and publish: Carl approves.** `make release VERSION=vX.Y.Z` checks
   the draft against the tag (versions, every archive's sha256 and size, the
   tool pins, key_next), has the manifest signed, checks the signature as a
   client does, and publishes. The key is in 1Password and never on this
   machine: dun's `.env.local` holds a websign proposer token
   (`websign enroll`), so the request goes to websign
   (https://websign.iodesystems.com), whose home page lists it. When Carl says
   to publish, run `YES=1 make release VERSION=vX.Y.Z` in the background and
   give him the version and the manifest's sha256 it prints; he opens the
   page, 1Password fills dun's key, and his browser signs. YES=1 because his
   signing IS the yes; never sign any other way on his behalf.
   Report the release URL once it is published.
6. **dun-acp deploys itself.** Publishing is the deploy (Carl 2026-12-11):
   every installed dun-acp, the hz box included, runs `dun-acp update` from
   its timer within the hour and restarts onto the release
   (docs/relay.md "Updating"). After publishing, check that hz took it:
   the app's System dialog shows `dun-acp vX.Y.Z`, or on hz
   `journalctl --user -u dun-acp-update`. Nothing is copied to hz by hand.

## 6. Report

A table per repo: last tag → new tag (or "no change"), commit, what it brings,
breaking notes for dun, who tagged. Then dun's pins, test results, and the
published release and its verification — or exactly which step is waiting and
on whom.
