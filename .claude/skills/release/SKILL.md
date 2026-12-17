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

## 0. Branches (Carl 2026-12-17: "responsible sdlc")

This supersedes the 2026-11-09 rule (main the development line, no dev).
The reasons: docs/decisions.md "Branches: dev, vN.x release branches, RC
tags".

- **`dev` is the development line.** All work lands there: builders, aw4
  (which lands on origin/dev and never pushes main), the lead's merges.
  ci.yml tests every push to dev; a dev that passes is the unstable channel's newest (an rc is the beta channel's: `make release` of an rc, or of a final newer than every rc, also uploads its signed manifest to the rolling `beta-channel` prerelease; docs/relay.md "Channels").
- **Work not yet committed to** goes on one short-lived topic branch per
  piece, named for the work (`ragcore`, `fix-dead-server`), never for a
  stage. It is merged into dev or deleted; delete a merged branch and its
  worktree.
- **`vX.Y.x` is a release branch**, cut from dev when a release is due.
  Release candidates `vX.Y.Z-rc.N` are tagged there and published as
  GitHub prereleases (installable from their tag; never "latest", so no
  release client reads them). Hardening fixes go on `vX.Y.x` and are
  merged back into dev right away.
- **The final `vX.Y.Z`** is tagged on the commit of the rc that held up, on
  `vX.Y.x`, and **`main` fast-forwards to it: main is the latest release**,
  never a development line. Nothing else is pushed to main.
- **A patch to a past release** goes on its `vX.Y.x` (rc first), tagged
  `vX.Y.Z+1`, and is merged back into dev.
- v0.25.0 was the last release cut from main (tag at 58f12751, where dev
  was created).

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

And dun's own: `git log --oneline <last dun tag>..origin/dev`, the branches not yet on
dev, and whether dev builds against its pinned versions **without** a local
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

## 5. Cut, rc, tag, sign, publish — only when Carl asks

When Carl says to release vX.Y.Z (in this conversation). Each step that
tags or pushes is his call; an rc's "go" does not carry over to the final.
`DRY_RUN=1` before `make rc-branch` or `make tag` runs every check and
pushes nothing.

1. **Pick the version.** Minor for features or breaking changes in 0.x,
   patch for fixes only. Last tags: `git tag --sort=-creatordate | head`.
   Never rebase or force a pushed branch.
2. **Cut the release branch** (a new minor; a patch uses the existing
   `vX.Y.x`, step 4):

   ```sh
   git fetch origin
   make rc-branch VERSION=v0.26          # pushes origin/dev as v0.26.x
   git checkout v0.26.x
   ```

   ci.yml runs on the push (the commit has likely passed on dev already).
3. **Tag an rc: CI clean, then tag, then release from CI's commit** (Carl
   2026-12-11). On `v0.26.x`, with ci.yml passed on HEAD:

   ```sh
   make tag VERSION=v0.26.0-rc.1
   ```

   It refuses unless HEAD is on `v0.26.x` (the version's branch), pushed to
   origin/v0.26.x, the tree clean, the tag new, `v0.26.0` not tagged yet,
   and ci.yml passed on the commit (it waits for a run still going). Then it
   tags, pushes the tag, and starts release.yml, which drafts the rc as a
   **prerelease** from that commit (no tests of its own; it refuses a commit
   ci.yml has not passed). Sign and publish it as in step 6: `make release
   VERSION=v0.26.0-rc.1` publishes it `--prerelease --latest=false`, so it
   is installable from
   `https://github.com/IodeSystems/dun/releases/download/v0.26.0-rc.1/…`
   and no release client (releases/latest) ever reads it.
4. **Harden.** A fix goes on the release branch, and back into dev at once:

   ```sh
   git checkout v0.26.x && git merge --no-ff <fix-branch>   # or commit there
   git push origin v0.26.x                                  # ci.yml runs
   git checkout dev && git pull --ff-only && git merge --no-ff v0.26.x && git push origin dev
   make tag VERSION=v0.26.0-rc.2                            # on v0.26.x, after ci passes
   ```

   Every fix after an rc means a new rc: the final is tagged only on an
   rc's commit.
5. **The final, when an rc holds up** (Carl says so). On `v0.26.x`, HEAD at
   that rc's commit:

   ```sh
   git checkout v0.26.x && git pull --ff-only
   make tag VERSION=v0.26.0
   ```

   It refuses unless the commit carries a `v0.26.0-rc.N` tag (the tested
   commit) and ci.yml passed on it; it tags, pushes the tag, fast-forwards
   main to it (`git push origin <sha>:refs/heads/main`; no force, and it
   refuses before tagging if origin/main is not an ancestor), and starts
   release.yml. A patch to an older line (v0.25.1 after v0.26.0) leaves main
   where it is. Locally, `make test-changed BASE=origin/v0.26.x` while
   working is enough: the full suite's authority is CI's run on the commit
   you tag.
6. **Stage:** release.yml builds the DRAFT from the tagged commit (`make
   dist`: dun and dun-acp per platform, with the desk) with an unsigned
   manifest; clients never see drafts. `make stage VERSION=…` does the same
   build locally when this machine can (node and pnpm, for the desk).
   **Sign and publish: Carl approves.** `make release VERSION=…` checks
   the draft against the tag (versions, every archive's sha256 and size, the
   tool pins, key_next), has the manifest signed, checks the signature as a
   client does, and publishes: an rc as a prerelease, never latest; a final
   as latest when it is the newest final (an older line's patch is not
   marked latest). The key is in 1Password and never on this
   machine: dun's `.env.local` holds a websign proposer token
   (`websign enroll`), so the request goes to websign
   (https://websign.iodesystems.com), whose home page lists it. When Carl says
   to publish, run `YES=1 make release VERSION=…` in the background and
   give him the version and the manifest's sha256 it prints; he opens the
   page, 1Password fills dun's key, and his browser signs. YES=1 because his
   signing IS the yes; never sign any other way on his behalf.
   Report the release URL once it is published.
7. **dun-acp deploys itself** (finals only: an rc is never "latest").
   Publishing is the deploy (Carl 2026-12-11): every installed dun-acp, the
   hz box included, runs `dun-acp update` from its timer within the hour and
   restarts onto the release (docs/relay.md "Updating"). After publishing,
   check that hz took it: the app's System dialog shows `dun-acp vX.Y.Z`, or
   on hz `journalctl --user -u dun-acp-update`. Nothing is copied to hz by
   hand.
8. **A patch to a past release:** `git checkout v0.25.x`, the fix there
   (merged back into dev at once, as in step 4), `make tag
   VERSION=v0.25.1-rc.1`, then `make tag VERSION=v0.25.1` on that rc's
   commit, signed and published as above.

## 6. Report

A table per repo: last tag → new tag (or "no change"), commit, what it brings,
breaking notes for dun, who tagged. Then dun's pins, test results, and the
published release and its verification — or exactly which step is waiting and
on whom.
