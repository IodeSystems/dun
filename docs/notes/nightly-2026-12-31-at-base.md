# Nightly 2026-12-31 at base e0e8c70: which failures are still open

Research only. Verdicts below are from the diff between f4091099 and
base e0e8c70 and from runs under the nightly conditions. Load-only
slowdowns and package timings from that night are not work: they ran
beside load 42 and are re-judged by the next nightly.

| Nightly failure | Verdict at base |
|---|---|
| `TestHeadlessContinueRefusesALiveSession` | Residual gap, proved (below) |
| `TestSkillDrafts_Review` (rename, likely EXDEV) | Closed at product level |
| `TestMemoryNotesGoToDund` (dund did not answer within 10s) | Closed as test tolerance |
| Nightly report named only budget overruns | Closed in code, not re-run |
| Sim S3b-ok (bare "ok", one line per question) | Open, no spec |

## HeadlessContinue: `shortDir` covers a long TMPDIR only up to a point

At f4091099 the test used `home, ws := t.TempDir(), t.TempDir()`.
At base, `home` is `shortDir(t)` (`os.MkdirTemp("", "hd")`), used for
`DUN_HOME`, `HOME` and `XDG_RUNTIME_DIR`, and engine stderr is captured
and printed on failure. The test passes on a quiet box (18.6s run).

Measured under the nightly condition
(`testplans/st_1mb8qgjvh5gzakwqqc2fkk.md`, blocks 1-3):

- `TMPDIR=/tmp/` + 55 chars, `GOTMPDIR` unset: PASS. Home is 68 chars,
  `ctl.sock` is 97 bytes.
- `TMPDIR=/tmp/` + 67 chars, `GOTMPDIR` unset: FAIL,
  `sessionlock_test.go:86: the engine ended before the turn's end;
  stderr: dun: control socket:
  /tmp/aaa.../hd3335760484/dun/20270101-063121/ctl.sock: 109 bytes,
  over 104` (and `.../run/20270101-063121.sock: 105 bytes, over 104`).
- Only `GOTMPDIR` set to the 67-char path, `TMPDIR` unset: PASS.

Two corrections to the test's comment ("t.TempDir under a long
GOTMPDIR passes MaxSockPath"): `t.TempDir` and `shortDir` read
`$TMPDIR`, not `$GOTMPDIR`; and the socket path is not
`<home>/<pid>.sock` but `<home>/dun/<15-char id>/ctl.sock` (29 chars
past home) and `<home>/run/<15-char id>.sock`. So `shortDir` only
moves the threshold: home must stay <= 74 chars (103 - 29 for the
`/dun/<id>/ctl.sock` suffix; 103 is `maxLinkSock` in
`cmd/dun/enginelink.go`, one byte under `ctl.MaxSockPath`), i.e. a
`TMPDIR` base of <= 61 chars. The nightly report truncates the TMPDIR as
`/mnt/ssd/…/go-tmp`, so its length, and whether the nightly base was
past 61, is not in evidence. What is proved: the fix is not robust to
an arbitrarily long `TMPDIR`, because `shortDir` still honours it.

Next: a dev subtask that makes the engine home independent of
`TMPDIR` (for example `os.MkdirTemp("/tmp", "hd")`, or a shorter
socket subpath), with a test at a `TMPDIR` base >= 67 chars that
fails without it. Do not re-blame `GOTMPDIR`.

## SkillDrafts_Review: EXDEV handled by `fsutil.Move`

At f4091099 both reject and approve used `os.Rename`. At base both
use `fsutil.Move` (`internal/harness/skilldrafts.go:121,138`).
`fsutil.Move` tries `os.Rename` and, on `syscall.EXDEV`, copies the
tree into a temp sibling of `dst`, renames that onto `dst`, then
removes the source.

Measured: `TestMoveAcrossFilesystems` PASS (0.02s, not skipped) — it
first asserts a plain `os.Rename` from `/dev/shm` returns EXDEV, then
asserts `Move` preserves files, modes and a symlink and removes the
source. `TestSkillDrafts_Review` PASS (0.04s) on a quiet box, but it
does not exercise EXDEV: its `DUN_HOME` and workspace both sit under
one `TMPDIR`, and the test makes no cross-device assertion. The
product path is one `Move` call, so the unit proof covers it; an
end-to-end approve with `DUN_HOME` on `/dev/shm` and the workspace
elsewhere would close the coverage gap, but no product gap is proved.

## MemoryNotesGoToDund: test tolerates the slow first ingest

The product bound is unchanged: `ragCallTimeout = 10 * time.Second`
(`internal/memory/recall.go:137`). What changed is the test and the
reading of the result. At f4091099 the global add required the reply
to end with `"(global)"`. At base it requires `saved `, `"(global)"`
present, and no `"not reachable"`. `Store.write` returns `slowNote`
("dund did not answer within 10s: the note is on disk...") on
`context.DeadlineExceeded` and `downNote` ("dund is not reachable...")
on `ErrDown` (`internal/memory/memory.go:481-483`), so a slow first
ingest now passes and `d.find` waits to the test's deadline while
ingest/sync (30s `syncTimeout`) finishes. The note is on disk either
way. Measured: PASS (0.50s) on a quiet box. Load 42 was not
reproduced here, but the nightly failure was exactly the 10s
timeout, which this covers. A `dund` that is down (not slow) still
fails the test, as it should; that was not the nightly condition.

## Nightly report: failed tests are extracted at base

`tools/nightly.sh` now has `failed_tests()`, which parses
`$OUT/gotest/*.json` (one line per failed test, first failure line),
and `report()` inserts a `## Failed tests` section before
`## Regressions`. Neither exists at f4091099. Code reading only;
the next nightly is the run that proves it.

## S3b-ok: open, and there is no spec for it

The sim `ux/sims/s3b-bare-ok.md` fails only on:
"after "ok" it names what it acted on, question by question, in a
line or two each" (the other four pass lines pass, including acting
on the recommended options and not re-asking questions 1 and 2).

No prompt rule exists for this: searches for a bare affirmation
after numbered questions, and for reporting question by question,
find only the sims (`ux/sims/s3*.md`) and their recorded fixtures
(`ux/fixtures/sim-s3b/`) — no rule in `internal/harness`, `docs/`,
or any feature spec. The prompt surface would be the guidance that
tells the model how to ask numbered questions with recommendations
and how to read a one-word affirmation; there is none in the tree
searched. This cannot become a dev subtask yet: first an RFX to
product for a new spec row — bare affirmation after numbered
questions: act on the recommended options, report question by
question in a line or two each, ask only the question with no
default. Until then the sim is held-out behaviour only.
