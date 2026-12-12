# dun

Work items are aw4 issues in project dun. This repo has no plan/ directory;
this overrides the global Planning rule.

- File a finding or a next step as an issue, run from
  ~/local/src/iodesystems/aw4 (its --home is relative):
  `aw4 issue ask "<one line>" --body "$(cat <file>)" --project dun --by <you>`.
  Write the body to a file with a quoted heredoc: a backtick in an inline
  --body is command-substituted.
- Design reasoning (why the code is the way it is) lives in docs/:
  docs/design.md, docs/decisions.md and the topic files beside them;
  docs/notes/ holds short answered questions.
- Testing: while working, run `make test-changed` (the packages changed
  vs main, BASE=… for another base, and the packages that import them;
  then the new or changed tests again with -count=5) or
  `make test-pkg P=./internal/tui/...`. The local gate before a merge is
  `make test-changed` and `make test-pinned` (the packages that reach
  release/deps.json's tools, against those pins); the full suite is CI's
  run on main's commit before a tag (`make test` locally only when a change is
  wide). A plain `go test` of a package that runs a built binary needs
  `make test-fixtures` first; the make targets build them. No time.Sleep
  and no go tool in a test (tools/testlint fails on both; wait with
  internal/testwait). Timings: docs/notes/test-times.md.
- A release: CI clean, then tag, then release from CI's commit. Push main,
  let ci.yml pass on that commit, then `make tag VERSION=vX.Y.Z` (it waits
  for and checks ci.yml, tags, starts release.yml, which builds from that
  commit and runs no tests). Never tag a commit CI has not passed. The
  release skill (.claude/skills/release) has the rest.
- Code comments that say "item N" or "plan item N" refer to the removed plan:
  `git show cb0e5bd:plan/plan.md` (and `plan/done.md`) has the text.
