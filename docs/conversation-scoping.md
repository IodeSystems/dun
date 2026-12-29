# Conversation scoping: what is keyed on the session id today

Enumeration for the conversation-id work. There is **no conversation id
today**: a grep for `conversation.?[Ii]d|ConversationID|conversation-scop`
over the tree at `main@36e3821e` returns 0 matches. Everything below is
keyed on the **session id** — the timestamp id of the session file
(`internal/harness/session.go: NewSessionFile`, `RootDir`) — or on
something derived from it. `/clear` starts a new conversation *in place*:
it resets in-memory state and archives the transcript, but the session id,
and every sidecar named from it, stays the same. A conversation-scoped
piece therefore has to introduce the id, bump it on `/clear`, and re-key
or partition the rows below; nothing re-keys itself.

## 1. What `/clear` does today

- `cmd/dun/clear.go: clearNow` → `harness.Harness.Reset()`
  (`internal/harness/harness.go:1554`): `settleCancel()`,
  `untilClearReset()`, `store.Reset()`, `clearAsk()`. Then
  `h.ClearKept(jobs, items)` (harness/clearwork.go) tells the *new*
  conversation what was kept, as an aside on its first turn.
- `sessionStore.Reset()` (`internal/harness/store.go:683`): renames the
  transcript to `<id>.cleared.<20060102T150405>.jsonl` (a sidecar, so
  `scanIDsIn` does not list it as a session), removes the file-edits
  sidecar (`editsPath`), and starts a fresh log **under the same path /
  same id**. Blobs are content-addressed and never collected.
- In-memory conversation state that *is* reset: the store entries,
  the open ask (`fold.go: clearAsk`), the until conditions/run
  (`until.go: untilClearReset`), a pending settle (`settle.go:
  settleCancel`), and a running turn is interrupted first
  (`clearing.begin/take`, `proto.Clearing`, then `proto.ResetEvent`
  — neither event carries any conversation field; `proto/events.go:970`).
- Explicitly **kept across the clear, still under the same session id**:
  background jobs (unless `jobs=stop` → `StopJobsForClear`, which also
  mutes their completion notices so they do not land in the new
  conversation) and the plan (unless `plan=drop` → `DropOpenWork`).
  `clearwork.go` states the choice: "background jobs run on, and the
  asks and the plan are sidecars kept under the same session id."

## 2. Session-keyed state (all of it, as found)

| State | Keying | Where |
|---|---|---|
| Transcript | `<root>/<id>.jsonl`; `sessionFileName(id)` | `internal/harness/session.go`, `store.go` |
| Cleared transcripts | `<id>.cleared.<time>.jsonl` | `store.go: clearedPath` |
| Recap / rehead archives | `<id>.recapN.jsonl`, `<id>.reheadN.jsonl` (excluded from session listing by `scanIDsIn`) | `session.go` |
| Record (full history, append-only) | `<id>.record.jsonl`, older segments `<id>.record.N.jsonl`; a cleared line at each /clear, same id | `internal/harness/record.go` |
| Plan sidecar | `<session>.plan.json` (`plansvc.SessionFile`) — graph, mode, archived ids, `by` | `internal/plansvc/data.go:140`, `internal/harness/plan.go: planNow/savePlan` |
| Plan file / session directory | `~/.dun/acp/dun-<sid>/plan.md` (`DunSessionDir`), `.store` pointer to the plan sidecar | `internal/plansvc/sessdir.go` |
| Living artifacts & watches | files in that session directory, named by the plan (`artifact: <file>`); run outputs under `.runs/<Key>/` | `internal/planfile/living.go` |
| Child report files | `<step>.report.md` in the plan dir; step `Result` set to its absolute path | `internal/harness/agents.go: saveReport` |
| Journal | `<session>.journal.jsonl`, text under `<session>.journal/<n>.md`; folds under `<session>.folds/<key>.md` | `internal/harness/journal.go: JournalFile/JournalDir` |
| Stats / tally | `<id>.stats.json` (cumulative usage, request-fold state, meter counts) | `cmd/dun/tally.go: statsPath`, seeded in `cmd/dun/main.go:1395` |
| Spend ledger | machine-wide monthly files; each line carries `session` = session id and `turn` | `internal/spendmeter/ledger.go: Entry`, `SessionEntries(id)` |
| Sub-agent transcripts | child id `<parent>.<n>`, file `<parent>.sub<n>.jsonl` beside the parent's | `proto/address.go: ChildSession, ParseChildSession`; `internal/harness/childid.go: sessionFileName` |
| Context figure | in-memory `reqMeter.cur.Ctx` (`internal/harness/reqstats.go`); **not** reset by `Reset()` — the next request's `begin()` recomputes it from the (now empty) prompt estimate | `reqstats.go: begin/chunk/end`, `adjustCtx` only moves it on recap/compaction |
| Asks | in-memory on the harness, cleared by `clearAsk`; the ask's plan node is dropped by the fold's reset | `fold.go: clearAsk`, `clearwork.go: ClearItems` |

Not conversation-scoped in any sense today: the plan, the jobs, the
journal, the stats file, and the ledger all survive a `/clear` under the
unchanged session id. Only the transcript entries, the open ask, the
until state, and a pending settle are conversation-shaped.

## 3. Where a sub-agent's report enters its parent

1. Child goes idle → `subagent.go: settleReporting` → `childDone(step)`
   (`internal/harness/conduct.go:953`).
2. `childDone` records the run (tokens, cost, files, `reportText`) and
   calls `s.parent.notifyChildEnded(s.num, body+reportTail(step))`
   (no-conduct path) or, with conduct on, after the join,
   `s.parent.notifyChildEnded(s.num, body+jc.notice())`.
3. `notifyChildEnded` (`internal/harness/bgjob.go:766`) →
   `notifyEndedOf` queues the text on the **parent harness's** queue
   (`queuedNotification`/`queuedAside`), which the parent's turn loop
   lifts into the parent's `sessionStore` — i.e. into whatever
   conversation the parent is in *at delivery time*. There is no check
   that the parent's conversation is the one that spawned the child: a
   child finishing after a `/clear` reports into the new conversation.
   The full report is also saved to the plan dir (`saveReport`) and
   referenced from the plan node, so the text survives even when the
   notice does not belong.

## 4. Where the desk / server reads a session's entries and figures

- Entries are read server-side, not by the desk UI directly: the
  harness reads its own transcript through `sessionStore`, the journal
  through `Harness.Journal()` → `JournalFile(cfg.SessionFile)`, and the
  plan brief through `PlanBrief(sessionFile)` (`internal/harness/plan.go`).
  Session listing / "was this session used" goes through
  `SessionAskedIn` / `scanIDsIn` over the sessions directory
  (`internal/harness/session.go`).
- Cost / usage figures: seeded at engine start from the stats file and
  `ledger.SessionEntries(sessionID)` (`cmd/dun/main.go:1395`,
  `cmd/dun/tally.go: seedTally`), then emitted on the session's event
  stream as usage / request events (`RequestStat.Ctx`, `Window`,
  prompt/cached/generated counts — `internal/harness/reqstats.go`).
  The desk renders those events; it does not re-derive cost from files.
  A `/clear` therefore leaves the lifetime spend untouched (ledger +
  stats file are session-keyed) while the `Ctx` figure only falls when
  the next request recomputes it from the cleared prompt.

## 5. What the follow-on pieces need

- **Conversation id on the session, bumped by `/clear`, named on the
  surfaces** — the id does not exist anywhere yet (§ header); the
  natural carriers are `Harness.SessionID()` (`harnessinfo.go:69`) and
  the events in `proto/events.go` (`ResetEvent`/`Clearing`/`ClearConfirm`
  today carry no conversation field).
- **Scope the plan sidecar and artifacts** — re-key or partition
  `<session>.plan.json`, the `dun-<sid>/` session directory, and its
  artifact files (§2); `planNow()` caches by `cfg.SessionFile`, so the
  cache key needs the conversation too, or the plan will bleed across
  a clear.
- **Sub-agent report to the spawning conversation** — stamp the
  conversation at dispatch and check it in `notifyEndedOf` /
  `childDone` (§3); the saved `<step>.report.md` path is the fallback
  when the notice is dropped.
- **Clear resets the context figure, keeps lifetime spend** — reset
  `reqMeter` state in `Harness.Reset()` (today it is untouched,
  §2); do not touch the ledger or `<id>.stats.json`.

## Open verification (not traced in this pass)

The desk UI's own session-view wiring (`desk/src/store.ts`, the dund
session index) was not read line-by-line; §4 covers the server-side
reads the desk ultimately renders. If a piece needs the exact desk
entry point, trace from `SessionAskedIn` / `JournalFile` callers in
`internal/dund` and `internal/acpgw` rather than assuming a direct
file read in the UI.
