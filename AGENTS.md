# dun: for agents working in this repository

## Branches (Carl 2026-12-17)

- **All development lands on `dev`.** Cut a work branch from `origin/dev`,
  and merge or rebase it back onto `dev`. Never commit or push to `main`.
- **Release branches are only for releasing.** `vX.Y.x` is cut from `dev`
  when a release is prepared (`make rc-branch VERSION=vX.Y`). Work on it
  only to prepare, harden or release that version: an rc's fixes, a patch
  to that release. Merge every fix made there back into `dev` at once.
- **Tags come from the release branch.** `make tag VERSION=vX.Y.Z-rc.N`
  on `vX.Y.x` (a prerelease); when an rc holds up, `make tag
  VERSION=vX.Y.Z` on that rc's commit. Never tag a commit CI has not
  passed, and tag only when the person asks.
- **`main` is the latest release.** It moves only when the latest
  release does: the final tag fast-forwards `main` to it (`make tag`
  does this). Nothing else updates `main`.

## Before handing work back

Run `bin/pre-commit.sh` (gofmt on the changed Go files, build, vet,
`make test-changed` against `origin/dev`, and the desk's checks when
`desk/` changed). It must exit 0. Heavy test runs need a memory cap
(e.g. `systemd-run --user --scope -p MemoryMax=16G`), one at a time.
A plain `go test ./...` in a fresh clone is the whole suite: no
fixture step, nothing built first (docs/decisions.md "Tests need no
prebuilt fixtures").

## More

CLAUDE.md has the testing rules and where design reasoning lives
(docs/design.md, docs/decisions.md); work items are aw4 issues in
project dun. Before any release work, read `.claude/skills/release` —
it is the procedure; these files hold only the rules.
