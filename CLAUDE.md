# dun

Work items are aw4 issues in project dun. This repo has no plan/ directory;
this overrides the global Planning rule.

- File a finding or a next step as an issue, run from
  ~/local/src/iodesystems/aw4 (its --home is relative):
  `aw4 issue ask "<one line>" --body "$(cat <file>)" --project dun --by <you>`.
  Write the body to a file with a quoted heredoc: a backtick in an inline
  --body is command-substituted.
- **docs/product.md is what dun is for** (Carl 2026-12-23): read it first;
  every brief names the flow and principle it serves, and a change of
  direction changes it before any code.
- Design reasoning (why the code is the way it is) lives in docs/:
  docs/design.md, docs/decisions.md and the topic files beside them;
  docs/notes/ holds short answered questions.
- Testing: while working, run `make test-changed` (the packages changed
  vs origin/dev, BASE=… for another base, e.g. BASE=origin/v0.26.x on a
  release branch, and the packages that import them;
  then the new or changed tests again with -count=5) or
  `make test-pkg P=./internal/tui/...`. The local gate before a merge is
  `make test-changed` and `make test-pinned` (the packages that reach
  release/deps.json's tools, against those pins); the full suite is CI's
  run on the release branch's commit before a tag (`make test` locally only when a change is
  wide). A plain `go test` needs nothing built first: a test that runs dun
  or dunctl runs its own test binary as it, and fetches the pinned old
  releases it runs itself (internal/testfixture, the user cache). No time.Sleep
  and no go tool in a test, and no wall-clock deadline but the test's own
  (tools/testlint fails on each; wait with github.com/iodesystems/std/testwait, which ends
  at go test's -timeout: busy boxes are allowed to be sluggish). Timings:
  docs/notes/test-times.md.
- Branches (Carl 2026-12-17; AGENTS.md has them for any agent): development lands on `dev` (never on main).
  A release is cut as the branch `vX.Y.x` from dev (`make rc-branch
  VERSION=vX.Y`); hardening fixes go there and are merged back into dev at
  once. A release: CI clean, then tag, then release from CI's commit. On
  vX.Y.x, let ci.yml pass on the commit, then `make tag
  VERSION=vX.Y.Z-rc.N` (a GitHub prerelease, never "latest"); when the rc
  holds up, `make tag VERSION=vX.Y.Z` on that same commit, which also
  fast-forwards main to it (main = the latest release). make tag waits for
  and checks ci.yml, tags, starts release.yml, which builds from that
  commit and runs no tests. Never tag a commit CI has not passed. A patch
  to a past release goes on its vX.Y.x, rc first, merged back to dev. The
  release skill (.claude/skills/release) has the rest;
  docs/decisions.md "Branches: dev, vN.x release branches, RC tags".
- Code comments that say "item N" or "plan item N" refer to the removed plan:
  `git show cb0e5bd:plan/plan.md` (and `plan/done.md`) has the text.
