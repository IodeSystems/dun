# Build once, promote: a final ships its rc's bytes

source: Carl 2026-12-29 ("best in class, highest success"). No product flow: release infrastructure, under "Approvals are the person's" (Carl signs) and "Updates prove the connection". Graph: docs/graphs/build-once-promote.yaml. Decision: docs/decisions.md "Build once, promote (Carl 2026-12-29)".

## Two names
- **Build identity**, stamped in the binary: `main.version` (the tag it was built as: `v0.27.0-rc.2`, a dev build's `vX.Y.Z-dev.N.g<sha>`, a checkout's git describe), `main.commit`, and Go's build ID (content-derived, `go tool buildid FILE`). Reproducible builds make (tag, commit) name one set of bytes, so no further stamp is added.
- **Release name**, from the signed manifest an install came from: `v0.27.0`. The manifest's top `version` is the release name; `artifacts.<name>.version` is the build tag of that artifact's binary, `artifacts.<name>.commit` its commit. Today both versions are equal; after a promotion, `v0.27.0` names artifacts built as `v0.27.0-rc.2`.
- **The install record** `<binary>.release.json` beside the binary: release, build, commit, the archive's sha256. Every install by dun or dun-acp writes it (dun's update, `/upgrade --channel=release`, dun-acp's self-update, the managed dun, `ReplaceRelease`), and a relabel; `.prev` keeps its own, and rollback swaps both. It applies only while its build and commit match the running binary's; else the release name is the build tag.
- The release name (`update.ReleaseName`) is the record's, else the build tag. Only the default channel reads more (`update.ChannelName`): an rc's build with no record whose `update.json` says `staged` = this build and `version` = this rc's final follows release (an updater before increment 1 installed a promoted final). judge, leaving, the floor and `Accepts` never read it: an rc host whose `update.json` saw a final built at its own tag would be named that final and never install it.

## Who reads which
- Build identity: dund vs TUI and engine skew (tui/upgrade.go, buildskew.go, splash.go, `dun doctor`'s dund line), proto Hello/Ready/EngineInfo, MCP `serverInfo`, the managed dun's folder `versions/<build>`, `dun-acp` liveness (`proof.go`), the gateway's clientInfo, `/agents` and relay info `version` (the desk's "this host is on X"), `DunVersion` (`dun --version`'s first word), the desk's install state (`update.Compare` of build tags: same bytes = current). Why: they ask "the same binary?" or "has this code?", and the build tag answers both exactly.
- Release name: the channel a build follows when `update.json` names none (`BuildChannel`, by `ChannelName`), `Publishes`/leaving, the downgrade and replay floor, `Accepts`, what `/version`'s "latest" compares, the registry's dun-version filter, and every display (`dun --version` and `dun-acp version` add it, `/version`, doctor's header, the desk's Updates row).
- Updaters decide by release names (newer, older, the channel's kind) and fetch by build: a newer release whose artifact is this build relabels the record and downloads nothing.
- `--version` keeps the build tag as its first word: `dun v0.27.0-rc.2 (release v0.27.0, built from g1a2b3c4)`. A dev build prints what it prints today; semver order is unchanged.

## Older clients
- An older updater compares `artifacts.dun.version` with its own stamp: on a promoted final it installs the rc's bytes once; the next check runs the new code, which reads the record or `update.json`. No reinstall loop.
- An older manifest has equal versions and no commit: a new updater behaves as before.
- A final with no record (unpacked by hand; install.sh, which does not write one yet) follows beta (its tag is an rc) until its first check relabels it, while the final is beta's newest, or `--channel release`. install.sh writing the record is open, before increment 4.

## Promotion (increment 4)
- A final tag on an rc's commit does not build. release.yml's promote job downloads the rc release's archives, `dun-manifest.json` and `.minisig`, verifies the signature with the tag's `release/minisign.pub` and each archive's sha256 and size against it, and writes the final's manifest (`mkmanifest -promote`): `version` the final, the same artifacts (build tag, commit, sha256, size), URLs in the final's own folder, a new `published`. The smoke jobs start those bytes on the 4 runners (`smoke-release.sh` given the build tag); the draft uploads the same archives. Carl signs (`sign-release.sh`, websign); `checkrelease` accepts artifacts built as an rc of the final on the same commit. The rc release is not touched.
- Guard: an rc whose manifest lacks `artifacts.*.commit` (built before increment 1) is built as today.
- The replay floor reads the build tag when the manifest's artifact is this build, else the release name: a host relabelled v0.27.0 on beta, while beta-channel still serves rc.2, is not refused as a replay. Promotion republishes beta-channel with the final's signed manifest in the same step (sign-release.sh, when the final is newer than every rc). Built with increment 4.
- `tag-release-test.sh` runs it with stand-in releases; no real tag.

## Reproducible (increment 3)
- release.yml's rc build gets a second job on another runner (ubuntu-24.04-arm, no caches) that runs `make dist` and compares every archive's sha256 with the first; a mismatch fails the rc, and the draft needs both.
- Changes: tar with `--sort=name --mtime=@$SOURCE_DATE_EPOCH --owner=0 --group=0 --numeric-owner --mode=go-w,a+rX --format=gnu` and `gzip -n` (today's `tar -czf` stores build-time mtimes and the runner's uid; the main cause). `SOURCE_DATE_EPOCH` = the commit's time. Go: `-trimpath` (kept), `-buildvcs=true` stated, `GOFLAGS=-mod=readonly`, `GOTOOLCHAIN=local` at go.mod's exact go; a fresh module cache. Desk: node and pnpm pinned exact (today `24` and `10`), `--frozen-lockfile` (kept); the vite config stamps no time. THIRD_PARTY_NOTICES.md is sorted; trust is built at go.mod's agentkit with `-trimpath`. The manifest is not compared (`published`).
- `make dist-check` builds twice in two clean trees here and compares.

## Provenance (increment 3)
- `actions/attest-build-provenance`, pinned by sha, on every archive and the manifest of an rc's build (`id-token: write`, `attestations: write`). An attestation names a sha256, so the final's copies are covered by the rc's.
- A person: `gh attestation verify dun_linux_amd64.tar.gz -R IodeSystems/dun --signer-workflow IodeSystems/dun/.github/workflows/release.yml`.
- The updater keeps the minisign/websign signature as its trust root; provenance is extra, checked by people and `dun doctor` later, never required by an update.

## Rollout
1. The manifest carries `artifacts.*.commit`; installs write the record; `--version` reports both. Nothing else changes.
2. Readers move: channel default, `Publishes`, floors, `Accepts`, `/version`, registry filter, displays; a relabel. Tests per reader, older and newer manifests both ways. Ships in a final built the old way, so the field reads names before any promotion.
3. Reproducible-build check and provenance on rcs (release.yml; reviewed before a real tag).
4. Promotion for finals (release.yml, mkmanifest, checkrelease, smoke; reviewed before a real tag).
