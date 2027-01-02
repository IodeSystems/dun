# Decisions

Why the code is the way it is. Each entry is a rule plus the reason, usually a
measured failure. Entries marked (USER, date) are the owner's call; do not
reverse them without asking. Code paths are relative to the repo root.
UI rules are in `ui-decisions.md`, retrieval in `surfacing.md`.

## Working rules

- **Work that is not committed does not exist.** `git stash` skips untracked
  files and `git clean` deletes them; in a repo where other agents work, either
  can happen at any time. On 2026-08-01 a cherry-pick run from outside the
  session did both and destroyed ~3000 lines (sub-agent and background-job
  code, tests and the sub-agent spec). It was never in any branch or dangling
  object. Commit a new file when it compiles, before it is finished.
- **Design reasoning must live somewhere other than the code.** The sub-agent
  code was rewritten from its written decisions. The spec file itself was lost
  and could not be rewritten. Whether a feature survives a loss depends on
  whether its reasoning was written down. This file is that record.
- **Verify in the state that will ship.** Bugs below were found only by a live
  run (`ps --forest`, `/proc`, a counting stub, a pty capture), not by unit
  tests. Add the live check, and a test that fails without the fix. A guard
  test — anything asserting absence or non-regression — must be run with the
  offending state still present and shown to fail, because setup that consumes
  the state (a drain loop, a flush) leaves it passing vacuously (Sprint 176's
  `TestNoSystemPromptUnchanged` asserted absence after the rig's drain loop had
  consumed the offending commands, and could not fail).
- **A cause-analysis spike's failing set is one run at the tip it scopes
  against, fully attributed, with environment-gated packages named as such.**
  A spike whose answer is a list of failures a fix will be judged against
  measures that list in a single run of the declared suite at the commit the
  fix is scoped against, and names that commit in the record: a list carried
  across a base move is re-taken, not patched. Every failure in that run has
  its cause in the same record, or is named unattributed and counted — the
  counts add up to the run's own failure total. A package whose tests are
  gated on what is installed is reported environment-dependent — the gate
  named, the number of tests that skipped — never clean: clean means the
  tests ran and passed (`internal/handtest`'s
  `TestTmuxDrivesAProgramOverRealTmux` skips without tmux; `cmd/dun`'s
  poly-lsp hand test skips without tmux, git and the pinned poly-lsp-mcp;
  `clients/js` skips without node — gates enumerated at main@a6aefa756).
  In sprint_dun_226 (2026-12-18) the cause-analysis spike reported 16
  failures where the suite produced 22 at current main and called
  `internal/handtest` clean, off a list taken before a base move landed
  mid-run; a reviewer re-ran the whole suite to disprove it, review round 1
  worked 30 active min against its 10-min fixed budget (`task_overrun_factor`
  2, the sprint's only overrun, rfx x_1ma4qa13gfyqj6tmdbvbee), and the
  sprint's first-pass rate halved to 0.5.

## Bounding what the model reads

- **Bound what enters the window before managing what is in it.** One `cat`
  put 255,720 characters (~64k tokens) in the window to answer a question
  whose answer was "30", and every later turn paid again. An exec result over
  `execInlineMax` (20k characters, `internal/harness/exec.go`) is clipped to its start and its
  end; the whole output is spilled to a file whose path is in the gap. Both
  ends survive: a failure is at the bottom, a listing is useful from the top.
  Cuts land on line boundaries, or on rune boundaries when there are no
  newlines (invalid UTF-8 can break the transport). The clip runs after
  `Render`, so the `[exit: ...]` verdict stays in the tail. Measured on one
  task: 456,772 tokens became 32,916. Recap removes churn that already cost;
  the cap stops it being charged.
  2026-11-18 (USER): `file_read`'s `whole` parameter is dropped; a read with
  no range returns the whole file when it fits the context left, and is
  refused with the numbers when it does not (`docs/reading.md`, section 2).
  A model sent `whole` with a range and got an error for it.
- **What the human sees must be what the model saw.** Tools report the call
  from inside their own wrapper, before the outer cap runs, so the TUI showed
  a quarter-megabyte the model never read. `cappedReporter` (`internal/harness/recap.go`) forces
  the clip to apply to the UI report too, and `capOnce` memoizes by content.
  Two clips would spill twice under two refs, and the human would be told to
  read a copy the model has never heard of.
- **A read that finds the answer must not clip the answer away.** Grep on a
  98,894-character single line returned the whole line, the cap took the
  middle, and the match was in the middle. A match inside a long line comes
  back as a window around it with its offset. The cap must hold through
  `recap`'s own door (`tail:100` once returned a whole blob).
- **Line-based readers are useless on output with no lines.** Minified
  documents defeat grep, head and tail. `file_read({path, at:N})` pages by byte
  offset and each page says where the next begins (agentkit v0.25.0; this was
  `read_saved({ref, at:N})` until 2026-11-06). "Unlined" means the longest
  line, not the line count.
- **Saved output is a file, named by path, not a ref** (USER 2026-11-06). A
  clipped result or a job log is written to the session's bg dir and to its
  isolation tmp, `$TMPDIR/dun-<session>` (`internal/harness/isotmp.go`), the same path on the
  host and under `--docker` (mounted read-only there). `file_read` and
  `exec` both open it, so `read_saved` was retired: one tool fewer on every
  request. A ref existed only because the host path did not exist inside the
  container. A wiped `/tmp` is refilled from the bg dir at start, resume and
  rehoist.
- **An unset budget is unbudgeted, not a budget of zero.** agentkit's Shaper
  read `BudgetTokens: 0` as a zero-token ceiling, so the default
  (`DUN_CONTEXT_TOKENS` unset) compacted every turn: 45 folds in 29 minutes in
  one session, 5 of 50 entries surviving. A regression test pins it
  (`internal/harness/compaction_test.go`, `internal/harness/policy_test.go`). A shaping policy must set its own
  fields; setting only `BudgetTokens` skips the cheap rungs.
- **Compaction is always reported.** It is the only operation that destroys
  conversation, and it once ran unreported for three days. `OnCompaction`
  produces a TUI line, stderr and an `--engine` event, with a per-turn counter so
  thrashing names itself. A fold in progress is reported too: the summary call
  takes seconds, and the turn looked stalled. `compacting` (start) goes out when
  a fold begins, and every start ends with the `compaction` or a `compacting`
  end (failed, cancelled, nothing folded), so a client's "Compacting…" row
  always stops (`internal/harness/compaction.go` foldBegin/foldEnd).
- **The model may rewrite its own recent history (`recap`, `internal/harness/recap.go`),
  under four constraints.** It replaces a span with the account the
  conversation should have had: cheaper than compaction (no summarizer call),
  more accurate (the whole span is in view), and it fixes the record, so a
  misunderstanding stops misleading later turns.
  1. It is visible, not confirmed (USER, 2026-08-03). A prompt to approve a
     rewrite of a span the human would have to re-read is a delay, not a
     safeguard; the answer is always yes. Every recap applies and reports: a
     `▸` line that opens onto counts, what was kept and the replacement text.
     It never re-renders the removed content.
  2. Nothing is destroyed (USER). The span moves to `<session>.recapN.jsonl`,
     because churn is the evidence for fixing the tool that produced it. If
     the sidecar cannot be written, the recap aborts.
  3. Tool pairs stay whole. A call without its result is the one shape a
     provider rejects, so the span is planned before it is applied, and the
     live recap call is never inside its own span.
  4. It stays inside the current turn (USER, 2026-10-28). The span starts at
     or after the latest user message and never crosses one; `from` is
     optional and only starts it later. A correction typed between turns is a
     user message, so it cannot become the model's paraphrase. Words typed
     mid-turn ride a tool result (`liftQueued`); when that result is
     recapped, they are copied into the summary verbatim. The `user` field,
     which let the model reword the user's message, is gone for the same
     reason. Earlier turns are finished work: making them smaller is
     compaction's and LOD's job, by policy. The churn stays visible to the
     human (scrollback line, sidecar) without the model paying for it.
- **A `keep` term must mean what the model meant.** `keep:["exec"]` kept every
  exec call, including the 255k `cat` the recap existed to remove, because the
  model gives the tool name it knows. A bare tool name keeps only that tool's
  most recent call. A `from` prefers the user message; an assistant turn that
  echoes the phrase collapsed a span to 85 characters.
- **A removed call stays listed (stub), by default** (USER, 2026-11-08;
  `internal/harness/recapstub.go`). The summary lost which commands ran and how each ended,
  and in long Terminal-Bench trials cheap models ran them again. Each removed
  call that `keep` and `drop` do not name becomes one line in the
  replacement: tool, arguments cut to 80 characters, outcome (an exec's from
  its recorded ExecResult, its exit line after a resume), result size, and a
  file with the result in the isolation tmp. `file_read` on that path is the
  one recall route. Past 40 lines the earliest become one count line. `drop`
  (matched as `keep`) leaves no stub, for noise. The stubs are text in the
  replacement entry, so no tool pair is split. The recapN.jsonl sidecar
  stays: it is the audit trail of the whole span, with the prose and the
  dropped calls the result files do not hold.
- **A context-management nudge must name what to remove and arrive when the
  churn happens.** A prompt line describing `recap` got zero uses. A
  window-size nudge was read and ignored: a threshold says "you spend a lot",
  not what to do. Firing on the shape of the churn worked first try (USER's
  idea): the same tool 3+ times in a row, or a result of 20k+ characters that
  the model has since called past. Each cue fires once; a repeated signal is
  one a model learns to skip. Measured, unprompted: 9 entries and 258,256
  characters removed, active context 65,056 to 1,057 tokens.
- **The system prompt must not describe a tool that is not there.** The prompt
  described `exec` with no backend, and quoted no deadline. Values (the exec
  grace) are interpolated from the constant, so the promise cannot drift from
  the code.
- **The system prompt teaches bubbleteandmd's directive forms (Carl,
  2026-11-11).** `prompt.Format(prompt.Options{})` (Math and Diagrams off: the
  TUI shows math and mermaid as code) follows `replyFormatSystem`
  (`internal/harness/replyformat.go`): 2,000 characters, about 500 tokens by chars/4, fixed text
  so it keeps the cache. On by default; off with `DUN_FORMAT_PROMPT=0`
  (`Config.NoFormatPrompt`, env only, like `DUN_USER_RULES`). Absent in a
  sub-agent (its reply goes to the parent model) and under `--non-interactive`
  (no one reads along), so the Harbor adapter, which uses both, never has it;
  it also sets `DUN_FORMAT_PROMPT=0` itself. Present in `--no-tools` chat.
- **A reply's forms take keys from the conversation, not the composer
  (2026-11-12, `docfocus.go`).** Each reply renders through a bubbleteandmd
  `Doc` (layer 3) at height 0: dun keeps its own scroll. tab is already the
  composer's completion and the zone cycle, so focus enters where the
  composer is not the key target: the selected answer in convo focus. enter
  gives its forms the keys; → does too when no block is cut at the edge (→
  descends into a wide block first, so its sideways scroll is unchanged). The
  answer selected gets the keys, not the last one with forms: the selection
  is what the person is on. Inside: tab/shift+tab form, enter/space toggle,
  ←/→ tab or tree cursor; ↑/↓ stay dun's scroll and the forms keep the keys
  while the answer stays selected. Leaving (tab past the last form,
  shift+tab before the first, esc, ← on a form that does not take ←) is one
  level out to the answer and is consumed, as ← at a wide block's left edge:
  an extra tab does not change the zone. A fold or tab switch is the
  person's action, so the answer may shrink (its held height starts over).
  A finished reply keeps its Doc; a width change makes a new Doc with a copy
  of the State (folds, tabs, focus).
- **Tool docs prescribe only the habit that bites.** `toolDocs["node_query"]`
  (`internal/harness/mcp.go`) was written from a corpus of 39 distinct failing selectors: 25 were
  a bare file path where an id belongs, 8 a grep pattern quoted twice. Those
  two get the first lines of the cheat sheet. The corpus is a test in
  poly-lsp-mcp (`TestSelectorCorpus_*`, outside this repo, not checked here).
- **A tool must not index its own state.** Per-session worktrees live in
  `.dun/worktrees`, so indexing the workspace root indexed 16 copies of the
  repo, and workspace-wide queries returned stale duplicates. Both ends were
  fixed (poly-lsp-mcp skips `.dun`; raglit ingest skips the worktree dirs,
  `internal/harness/rag_ingest.go`). Watch for this whenever session state moves inside the tree.

## Delivering news to the model

- **News reaches the model inside a tool result, never as a new turn.**
  Background completions and mid-turn user messages share one buffer
  (`Harness.Say` / `Notify`, lifted by `withLiftedQueue`; see
  `mid-turn-messages.md`). A tool result the model is already reading is the
  only free slot, and an assistant message appended after another is what
  providers reject.
- **Three tiers, split by what a turn is worth.** `Say` (user) and `Notify`
  (background job) are news: if nothing picks them up, the driver runs a turn.
  `Aside` (tool set changed, reminders) is context: it rides a tool result or
  joins the next turn, is appended with `store.appendSilent`, and waits
  indefinitely otherwise. A turn whose only output is "ok, noted" is not worth
  buying.
- **A heartbeat reports the absence of news and must not buy a turn (USER,
  2026-08-03).** It went through `notifyAndWake`, so each reminder cost a full
  model call (and a suggestion call) to say nothing happened, starting at one
  minute. Reminders use `notifyQuietly` (`internal/harness/bgjob.go`): `Aside` plus the
  `onNotify` ping so the human still sees the line. (The one exception, a
  child blocked on `ask_parent`, is gone: a child asks by ending its turn.)
- **A request nobody asked for must be visible before it is defensible (USER,
  2026-08-03).** One user message cost two LLM calls. The second was
  `Suggestions()`, fired at the end of every turn. It used the default context
  builder instead of the session's `Build`, so it was never shaped (no stubs,
  no compaction) and never logged; every `built prompt` log line undercounted
  traffic. Now it goes through `h.Session.Build`, the engine no longer
  volunteers it, and the UI decides when to ask. `emitSuggestions`
  (`cmd/dun/main.go`) runs only for the `suggest` control command.
- **The suggestion trigger is an idle debounce, not a turn hook (USER,
  2026-08-03).** It fires only after `done`, after 3 s with no keystroke
  (`idleSuggestDelay`, `cmd/dun/tui.go`), with an empty input, at most once per
  idle. `len(suggestions) == 0` makes "once" hold although a keystroke
  restarts the clock. It is armed from `tuiModel.Update`, the funnel every key
  passes through, and never armed when it could not fire.
- **A control command that asks must not run on the reader goroutine.** That
  goroutine is the only reader of `answer` events; blocking it on a question
  means the answer can never arrive. `ctrlCmdAsks()` names the asking commands
  and `setCtrlCmd` detaches them (`cmd/dun/servers.go`). Slow round-trips
  (`suggest`, `remember`) are detached for the same reason. Peer requests in
  dund are answered on their own goroutine: delivery writes to another
  engine's stdin, and two readers waiting on each other's engines would
  deadlock.
- **A message typed during an exec wait frees the model (USER, 2026-10-23).**
  The owner sat behind a giant analysis and wanted the model to inspect it and
  do something else. `Say` closes `userWaitCh`; the exec grace wait, and
  `agent`/`agent_monitor` `wait:true`, also wait on it. On wake the job is
  promoted and the message rides the handoff. The handoff reports the time
  actually waited.
- **Soft turn budget: tell the model, then cut (USER, 2026-10-23).** Quote:
  "shouldn't we note this to the agent? instead of killing the flow." At
  `--timeout` the model is told (on its next call, after a tool result, never
  between a call and its result) to checkpoint and end the turn. After a grace
  (`--timeout-grace`, default 20% of the budget, 2m to 10m) the turn is cut
  through the interrupt path and the next turn gets one line naming what was
  running. Known: `dun.CompactionPause` is global, so a child's compaction
  pauses the parent's clock.
- **The turn budget is a pausable clock, not a context deadline.** Time a
  human spends in `ask_user` is not dun working (`cmd/dun/turnclock.go`,
  `withoutClock`). A deadline context cannot express that.
- **`--timeout` bounds a turn interactively, the whole run one-shot.** A wall
  clock on a session a human sits in front of killed the session context at
  30 minutes; every later turn failed instantly while the UI advised "send a
  message to retry". The engine now exits only on ctrl-C, an explicit stop or
  stdin EOF, and announces which (`exit` event). Auto-continue after a failed
  turn is disarmed until something new arrives, so a down provider cannot spin
  the loop.
- **A failed turn is recoverable, not terminal.** The conversation is on disk.
  `prepareTurn` pairs off orphan tool calls and re-kinds orphan results so
  the history is valid again; the next message resumes. Providers reject a
  history with an unanswered tool call, so every later request would fail the
  same way.
- **One retry policy, two scopes.** agentkit's `llm.Client` owns schedule and
  budget (`RetryPolicy()`). dun's turn-scope retry (`internal/harness/retry.go`) reuses them.
  Request scope covers everything up to response headers; turn scope covers
  what it cannot, a stream that died mid-generation. A cancelled request
  arrives wrapped in `*url.Error`, which satisfies `net.Error` and looks
  transient, so cancellation is checked explicitly.
- **An unserved model ends the turn at once (perf 2026-12-28).** corrallm's
  503 "no backend available" is transient to agentkit, so the turn scope
  retried it to `turn_retry_budget`: 4m33s and 5m17s on 12-26, the person
  waiting. `runTurn` now ends the turn on that 503 (after the request
  scope's own retries) and on a 404 naming the model, with
  "<model> has no backend on <provider>: pick another model with /model
  (<provider> said 503: …)". The same HTTP answer (status and body) on two
  turn attempts in a row also ends retrying, unless a request in the second
  attempt got the server's Retry-After. Connection-level faults (refused,
  reset, EOF, a mid-stream death, a timeout) are not answers: they repeat
  word for word while corrallm restarts, and the turn retries them to its
  budget. A 429 with Retry-After is unchanged.
- **Hints given once are forgotten when a fold or recap drops them
  (USER 2026-11-20).** A session flag that remembers a model-facing hint was
  said kept the model from seeing it again after a fold or recap summarized
  its text away. `forgetters` (`internal/harness/forget.go`) is the one
  registry of resets: the exec cd-nudge counter, and the recap cues (except
  large-result ones, whose result and aside go or stay together). It runs
  from two call sites, one per way the history shrinks: `noteCompactionCause`
  (every fold) and `applyRecapText` (every recap). A reset means "allowed
  again": each hint fires again only when its trigger recurs. Not reset:
  what the person sees once per session (`setupSaid`, `indexAsked`), the
  learn cost cap, and `rulesDocs` (a classifier, not a said-flag).

## exec and background jobs

- **Every command starts as a job; nothing blocks the session
  (`internal/harness/exec.go`, `internal/harness/bgjob.go`).** History: a live session sat 14 minutes because the
  model ran `gh auth login` through `exec`; gh started an OAuth device flow and
  polled for a code printed into a pipe nobody read. A 5-minute kill was added,
  then replaced: a command now waits `execGrace` (30 s, the `timeout` argument
  overrides up to `execGraceMax`, 300 s) and then is promoted to a numbered background job the model is
  told about. (A second cause confirmed it: with a persistent shell, `exit 7`
  exits the shell, so the sentinel line never prints, and the session sat
  "working" ten minutes with zero LLM requests. A job that is always tracked
  cannot hang that way.) There is no automatic kill of a wedged command, because kills
  throw away expensive work. A wedged job is caught by the heartbeat, which
  notifies instead. A caller with its own deadline (ship's `checkTimeout`)
  keeps it.
- **The end of other background work ends an exec's wait (`workEnded`,
  `notifyEnded`).** A Terminal-Bench model waited beside job #1 with
  `sleep 280` execs and killed the job at 33 min. Now a job's completion or a
  sub-agent's report, arriving while an exec waits out its grace, promotes that
  exec at once (as a user message does), and the notice rides its result
  (`liftQueued`), so it is delivered once. Only an end counts: a progress
  report or a reminder does not stop a command the model chose to wait for. A
  muted job says nothing, so it releases nothing. The exec's own command does
  not count (it is provisional while waited on). A notice queued before the
  call does not release it: it rides the result anyway, and a release at once
  would make every quick command after a finish a job. Sub-agent reports are
  included: the model is told it will hear when a child finishes, the same
  promise as for a job.
- **A command's outcome is its exit code; the text is for the model.**
  Pass/fail was `strings.Contains(out, "[exit:")`: a check that printed the
  marker failed spuriously, and a lost marker read as a pass.
  `ExecBackend.Run` returns `ExecResult`; `Failed()` is the only question
  callers ask. `Render()` still emits the marker for the model; nothing parses
  it. A missing backend is `Code:-1`. The TUI renderer matches the marker by
  position (last line) for the same reason.
- **A background job is silent until asked.** Streaming every job would narrate
  a build one line at a time. But silence until exit made a job that died in
  second 2 look like one still working. Resolution: opt-in per job
  (`exec_monitor` with `buffer_bytes`/`grep`/`ignore`) plus a log file whose
  path the model gets; a 50k-line log is for grep, not for the context. Reports
  carry only complete lines. Jobs are keyed by `#id`, not pid (the pid is an
  `sh` the model never sees). An explicit `exec_monitor` read flushes the
  buffer: asking is not a scheduled report.
- **Anything unbounded must say it is still there, debounced by whatever it
  already says (`heartbeat.go`).** Background jobs and resident sub-agents are
  unkillable by policy, so they announce themselves at a fixed interval,
  every 5m by default (USER 2026-12-01; it was a backoff, 1m, 5m, 10m, 30m,
  1h, then hourly; now jobs.heartbeat / agents.heartbeat, 1m to 60m, and a
  job's own via bash heartbeat or dunctl bash monitor --heartbeat). Every
  notification the thing sends resets the clock, hooked at the one place
  notifications leave (`bgJob.notify`, `subAgent.notify`). The reminder itself
  must not go through there, or it resets the silence it reports. It carries
  state and duration, no output.
- **exec runs a non-login, non-interactive shell** (`sh -c`, `shellFlags`).
  It was `sh -lc`, which sources the operator's profile; that is how
  `EDITOR=vim` reached the agent. The agent must not inherit the operator's
  aliases, PATH edits or editor: none is reproducible on another machine and
  all can block. Cost accepted: a tool installed only via a profile is not
  found, which fails loudly.
- **Nothing dun spawns may wait for a human, and a terminal is not the only
  way it can.** `detach` set `GIT_TERMINAL_PROMPT=0` but missed the editor:
  `git rebase --continue` launched `$EDITOR`, and vim held a rebase for ten
  minutes until Go's test timeout killed the tree. `setsid` does not save you;
  an editor with nowhere to draw may block somewhere else. `GIT_EDITOR=true`
  and `GIT_SEQUENCE_EDITOR=true` (`internal/proc`). It is invisible in CI because,
  with `EDITOR` unset, git refuses with a readable error.
- **No child of dun may keep dun's controlling terminal.** `git push` to an
  https remote opens `/dev/tty` directly for credentials; stdin at `/dev/null`
  stops nothing. The Bubble Tea reader blocks on the same tty, so the kernel
  split keystrokes between the two (~40% reached the UI; a push parked 21
  minutes, prompt invisible under the alt screen). Every spawn goes through
  `detach()` (Setsid, `GIT_TERMINAL_PROMPT=0`). `killGroup()` is the other
  half: a detached child no longer dies with the terminal, so cancellation must
  signal the process group (SIGTERM, then SIGKILL after a grace). Not
  git-specific: ssh, sudo and docker login do this too.
  Not built: detecting a co-reader of dun's tty (`detach()` should make it
  impossible, and the 2026-07-31 hang was the other shape, a detached child
  that never wanted the tty). The technique, if a user reports dropped
  keystrokes again: a process whose `/proc/PID/fd` holds `/dev/tty`, whose
  `wchan` is `n_tty_read`, and whose `tty_nr` matches. Controlling tty alone
  false-positives on every child dun spawns; blocked-in-tty-read is the
  discriminator. Portable partial check: watch for termios drift from what
  Bubble Tea set (git's `disable_echo` calls `tcsetattr(TCSAFLUSH)`, which also
  discards queued input).
- **A spawned process must be stoppable by name, not just killable by pid.**
  Killing `docker run` does not stop the container; it runs to completion and
  then `--rm` removes it. Every run is `--name dun-<pid>-<n>` and the cancel
  path stops that name first. If a spawn delegates the real work to a daemon,
  killing the client is not cancellation.
- **dun does not call `gh`.** An expired token does not fail; it starts a
  device flow and waits. `pr` mode pushes and prints the `gh pr create` line
  for a human. Revertible when gh has a non-hanging call path. gh 2.45 does
  not gate the device flow on `CanPrompt()`: with no tty it prints a one-time
  code into a pipe and polls until the code expires, and no flag says "never".
  Restoring it needs all three: only non-auth subcommands; auth pre-flighted
  (`gh auth status`, non-zero means "no PR today", not something to fix); and a
  deadline on the call. Calling the GitHub API directly with a token meets all
  three and is the likelier route.

## Worktrees and ship

- **Ship was removed (USER, 2026-10-27: "remove ship").** Repos state their
  own shipping rules; a built-in ship tool and its prompt lines read as the
  blessed path. The `ship` tool, `/ship`, the `ship` section of dun.json and
  the `--ship`/`--pr`/`--no-ship` effects are gone. The flags are still
  accepted and do nothing (an older TUI or dund passes them), and a `ship`
  section in dun.json is ignored. The entries below that describe ship are
  history.

- **Isolation, not approval prompts.** The agent works in a git worktree on a
  fresh `dun/<ts>` branch (opt out with `--no-worktree`). dun never switches
  branches in the user's checkout. For paths outside the workspace this is
  reversed: see "File access asks in the turn (USER 2026-11-18)".
- **`/worktree` answers about the repo, not the isolation mode (USER,
  2026-08-03).** `status` said "none (working in place)" when isolation was
  off, which states the mode and answers nothing. It reports the porcelain
  status over a pass-through `WorktreeInPlace`, and `commit` commits in place.
  `/worktree new` passes `h.Mounts()`: a worktree lives under
  `.dun/worktrees/`, so a go.mod `replace => ../agentkit` resolves only through
  a symlink beside it. Measured: build OK with the symlink, `replacement
  directory ../agentkit does not exist` without. It reuses the session's
  resolved mount list so symlinks and Docker volumes cannot describe different
  sets.
- **`/isolate none|worktree|docker|off` replaces `/docker` and `/worktree new`
  (plan, 2026-10-27).** The sub-agents' isolation words (internal/harness/subisolation.go).
  `docker` always brings a worktree: a container on the checkout runs the
  commands elsewhere but still edits the developer's files. `off` (= `none`)
  rehoists to `Harness.Home()` (the pinned ConfigDir) and keeps the worktree,
  naming its path; the startup prune removes it only when it holds nothing.
  `/docker [on|off|status]` and `/worktree new` still route, each with one line
  naming `/isolate`, and are not in the command list. Docker missing is
  `exec.LookPath`, as for sub-agents (cmd/dun/isolate.go: dockerProbe).
- **`/isolate docker image <image | Dockerfile | dir>`: a custom image is for
  exec only (USER, aw4 i_1m603tq13c2h6bb67b3c3e).** `--docker IMAGE` re-runs
  the host dun inside the container; only the bundled image holds it (the host
  binary is not mounted and is cgo, so it cannot run on musl). Startup now
  refuses any `--docker` value but the bundled one (`checkDockerFlag`) and
  names this command. `/isolate docker image` shows the image
  (`Harness.DockerImage`, `golang:1.23` until chosen); with an image name it
  sets `Config.DockerImage` (`SetDockerImage`: a session already in Docker
  switches at once; sub-agents with isolation docker read the same field). An
  existing file or a directory holding a `Dockerfile` is built with
  `docker build`, tag `dun-iso-<12 hex of sha256(Dockerfile)>`, skipped when
  the tag exists; the tag covers the Dockerfile text, not the rest of the build
  context. The build runs off the reader goroutine (`isolateBuilds`). Not
  persisted: neither the isolation mode nor the image is stored with the
  session, so a resumed session is back to the default image.
- **A commit message is written by the model and approved by the human (USER,
  2026-08-03).** `/worktree commit` once committed with the literal string
  "/worktree commit". Now one throwaway session (`Harness.CommitMessage`,
  `internal/harness/commit.go`; never appended to the conversation) sees the porcelain status,
  the diff vs HEAD bounded to 24k with `--stat` always intact, and the last
  three user messages as intent. Untracked contents are omitted (a new file is
  the largest, least informative part). The result is shown with
  commit/regenerate/cancel, three rounds. Unlike a recap, a commit message is
  written once and read forever. Default Conventional Commits; per repo via
  `commit.format` / `commit.instruction` in dun.json.
- **A worktree may be deleted when it holds no work, which is not the same as
  a clean tree (`internal/harness/prune.go`).** Measured: 37 registered, 1.1 GB; by `git status`
  34 of 37 looked dirty, almost all from one untracked index artifact. Work =
  commits the repo's HEAD cannot reach, plus edits to tracked files, ignoring
  artifact paths (`.dun/`, `.poly-lsp-mcp/`). Merged work is not work.
  Untracked files are not work. Anything holding work is reported, never
  removed: an unpushed branch may exist nowhere else.
- **Liveness must not disturb what it measures.** The prune skips trees touched
  within an hour (`liveGrace`), because several sessions run at once. A
  directory's mtime does not change when a file three levels down is edited, so
  liveness reads the newer of the directory and git's index. A plain
  `git status` refreshes the index, which is a write: the first scan stamped
  all 30 trees as touched now. Use `--no-optional-locks` in anything that
  polls. Verified by scanning twice and asserting no age got younger.
- **Automatic cleanup may only delete what is worthless; a human deletes the
  rest.** The startup prune removes empty trees and reports the ones with work.
  `/close` is the explicit destructive counterpart (worktree, branch and
  transcript, so `/resume` cannot offer it back). No pass that runs unasked may
  decide work is worthless.
- **Metadata is written when the fact is known, not when the process ends.**
  `SaveSessionMeta` was a `defer` in main, so it never ran on the TUI killing
  its engine or ctrl-C: 57 sessions, 0 metadata files, so `--resume` could not
  reuse a worktree. Path and branch are known the moment the worktree exists.
- **Never push anything that was not verified in exactly the state it will
  land in** (bors' "not rocket science rule"). Ship's order is fetch, rebase,
  checks, push (`ship.go`). Verifying before the rebase tests a tree that
  never exists anywhere. The residual hole is origin moving between checks and
  push; ship re-fetches after the checks and goes round again, bounded at
  `maxShipRounds` = 3 so a permanently busy trunk fails loudly.
- **A ship mode is a terminal state, and `allow` is the policy surface.**
  `verify`, `push` and `pr` differ only in where they stop. A repo says
  "agents open PRs, they do not push" by listing modes; a sub-agent is
  constrained the same way (`allow:["verify"]`).
  A possible `integrate` mode (advance the local base after a push) is not
  built. If it is, it must use `git fetch . HEAD:<base>`, never `checkout` in
  the main repo; `checkout` was the bug in the old `FastForwardLocal`.
- **Ship the branch you are on, against its own upstream (USER, 2026-08-01).**
  dun never switches branches, so HEAD's branch is the one being shipped and
  there is no second base to protect. `allowBasePush` was removed: it refused
  to push when `head == base`, which in a `--no-worktree` session is true by
  construction, so ship ran the whole pipeline and then declined to do its job.
  A repo that does not want agents pushing says so with `allow`. The rebase
  target is the tracking ref; with no upstream it falls back to the base; with
  no remote either, the checks are all of ship. The `head == base` check
  survives only in `pr` mode, where a PR from a branch onto itself is a
  contradiction.
- **Checks are serial waves of parallel commands; the shape carries the
  semantics.** The array is ordered, each object is not. A wave reports every
  failure (compile and lint broken are two fixes in one turn); the next wave
  does not start if one failed. Names are sorted before reporting, or Go's map
  iteration makes identical runs read as a changed result.
- **A conflicted rebase is a state, not an argument.** Ship detects
  `rebase-merge`/`rebase-apply` and resumes; the model is not asked to pass
  `continue-rebase`. The resume must run before anything reads the branch: a
  stopped rebase leaves HEAD detached.
- **Ship must not touch the user's checkout.** The old fast-forward ran
  `git checkout <base>` in the main repo, silently changing the human's
  branch, racing other sessions, and deleting the branch it had just pushed
  without pushing base. If advancing a local branch returns, use
  `git fetch . HEAD:<base>`, which moves the ref without a checkout.

## Sub-agents (`internal/harness/subagent.go`)

- **Purpose (USER): context offloading first, parallelism second.** A child
  does the expensive thing (fetch a page, read a 30k-line log) and returns two
  sentences; the tokens that produced them die with it. Every default is the
  cheap side.
- **A sub-agent is a second `Harness`.** Store and Shaper hang off Session, so
  context isolation forces the split. It shares the parent's MCP manager (no
  second index).
- **Custom tools are built into dun, in process.** `mcpmgr` is request/response
  only (`CallTool`, no server-to-client push), so an out-of-process agents
  server could not notify the parent. In process, `tell_parent` is a direct
  `h.Notify` onto the lift path.
- **Tool sets are chosen by role, and that is the enforcement.** Root gets
  `agent` (and `jobs` with its agent params); a child gets `tell_parent` and
  no `ask_user`. Depth 1 holds because a child is never handed `agent`; a child
  cannot reach the human because `ask_user` is absent (`applyTools`).
- **Sub-agents start only on plan nodes (USER, 2026-11-10: "Subagents should
  only be launchable via plan nodes!").** `agent({node, …})` is the model's
  one way to start a child; the free `prompt` is gone, and a call with one, or
  with no node, an unknown node, a finished one, or one a live child owns, is
  refused, starts nothing and says the fix (add a node with `plan_add`, then
  `agent({node:"<id>"})`). The brief is the node's title, details and
  done_when alone, not a prompt on top: one place for the task, which the
  person and a resume can read, and one parameter fewer. One node, one child.
  Children still get no `agent` (depth 1). See docs/taskplan.md.
- **Decided (USER, 2026-07-31):** `tell_parent(status, message)`: status
  overwrites and never notifies, message is an event. `agent_monitor` also
  carries `tell`, `resume`, `quit`. Spawn is async; `wait:true` opts out. A
  child going idle fires the monitor, which is news and drives a turn.
  Children are resident until dismissed and re-askable, with no concurrency
  cap (since capped: "A cap on held sub-agents", below). Model per spawn with a config default. Session end kills children; on
  resume they report stopped and restart via `agent_monitor(resume:)`. The
  human gets a dedicated agents pane. Children do not get `ship`'s landing
  modes. Worktree: see the next bullet.
- **A child may be given its own worktree — `agent({worktree:true})` (USER,
  2026-10-26).** Default stays the parent's tree (cheap side: no new tree, no
  second index). Opted in, the child gets a fresh `dun/<ts>` tree off the
  parent's **current HEAD**, its own `HostShell` there, and its file tools
  rooted there — so its writes never reach the parent's tree and `ship` cannot
  find dirt that is not the parent's. It still shares the parent's MCP manager
  (the index answers about the same repo), and its branch and path are reported
  in `report()` so the parent can review, commit, or cherry-pick the result.
  Forking HEAD rather than the base branch is deliberate: the parent's work is
  usually the context the child is asked to build on, and a tree off the base
  would make the child re-derive it or hand back a patch that conflicts.
  A resume must REUSE the existing tree, never create a second one — the
  child's commits are in it.
- **`agent({dir})` names where a new child works (USER, 2026-11-17).** A
  parent whose workspace is a non-git overseer directory could not give a
  child a worktree of a repo below it ("isolation worktree needs a git
  repository"), and an unknown `dir` was dropped, so the child worked in the
  wrong place. `dir` is absolute, `~/` or relative to the parent's
  workspace, and any directory ("Any directory"), inside the parent's tree or
  not. With isolation none the child works in it in place (a host shell on
  it; refused when the parent's commands run in a container). With worktree
  or docker the worktree is branched from the HEAD of dir's repo (`git
  rev-parse --show-toplevel`), in that repo's project store, and the child
  works in the same subdirectory of it (`isolation.Sub`); git calls stay on
  the worktree root. A dir in a linked worktree (another child's) branches
  off that worktree's HEAD, but its repo is the main checkout
  (`--git-common-dir`): the store, the merge hint and the release use it.
  A dir not in HEAD (untracked, ignored, empty) is refused, and the tree made
  for it removed. A dir in no repo is refused, naming the repos up to two
  levels below it. A repo not the parent's gets its own mounts, and the merge
  hint says `git -C <repo> merge <branch>`. `dir` is a spawn's only: with
  `id` it is refused unless it is where that agent works. It is kept in
  `<sub>.iso.json`, so a resume goes back to the same directory.
- **Known risks:** resident children with no cap accumulated; the pane made
  it visible, nothing prevented it (fixed 2026-12-08: "A cap on held
  sub-agents", below). A shared-tree child writing freely means the
  parent's `ship` can find dirt that is not its own. Children do not use the
  turn clock. Per-spawn `worktree:"branch"` children were deferred until
  shared-tree children show how often one is needed.
- **A child's conversation is pulled, never pushed.** Child callbacks are nil
  by design (context isolation); feeding a UI would tag and forward N streams
  nobody watches. Pull also works for a stopped child, whose process is gone
  but whose transcript is not. A reply for a scope already left is dropped.
- **Lessons from the live runs:** without `wait` the parent improvised
  `exec("sleep 3")` and polled `agent_monitor` four times in a row; both now
  have `wait`. A nil-harness child would have panicked from its own goroutine;
  it now fails that one agent.
- **One `jobs` tool for both kinds of background work (USER, 2026-10-27).**
  `exec` and `agent` stay separate launchers; each hands back a numbered,
  typed job ("background job #N", "agent #N") that `jobs(job:N)` or
  `jobs(agent:N)` watches. `wait`, `tail` and `kill` are common (kill ends a
  command's process group, or dismisses an agent); `tell`/`resume` are an
  agent's, `grep`/`buffer_bytes`/`ignore` a command's, and the wrong kind is
  an error naming what applies. While a `wait` is on a command, its finish
  notice is not sent, so the outcome is not said twice. A child gets `jobs`
  for its own commands, with no agent params, and its agent list is its own
  (empty). `exec_monitor` and `agent_monitor` still dispatch, hidden, for
  resumed sessions and habit (`quit` is `kill`).
- **Sub-agents ask by ending their turn (USER, 2026-10-27).** Sub-agent
  messages go out of band, like dun↔dun ones, which arrive as notifications.
  `ask_parent` blocked the child inside a tool call on an answer channel, and
  that needed its own machinery: a BLOCKED state in the report, the pane and
  the heartbeat, a heartbeat that had to buy a turn, and a 2s poll in
  `jobs(agent:N, wait:true)` to break a parent-waits-on-child-waits-on-parent
  deadlock. None of it is needed when a question is a reply that ends a turn:
  every turn end already notifies the parent with the child's `final`, or
  else its reply, and `jobs(agent:N, tell:…)` on an idle child already starts
  its next turn with its context intact. `tell_parent` stays (status,
  message, final). `ask_parent` is unlisted; it still dispatches, as
  `tell_parent(final: question)` with a result that says to end the turn, so
  an old transcript or a model's habit gets the same out-of-band exchange
  and never blocks. Old transcripts still render `ask_parent` and a BLOCKED
  report.
- **Telling a working sub-agent (USER 2026-11-20: "why not treat it as
  standard session interaction?").** A child takes a message on the
  standard session input path: the main session's engine and a child's
  `tell` go through one gate (`harness.TurnGate`, turngate.go). While a turn
  runs, text is queued (`SayAs`) and lifted after the next tool result or
  read in a turn of its own after the last round; a message with images is
  held and starts the turn after the running one (`AskImages`, as the
  session's); with no turn running it starts one. Images are refused only
  when the child's model cannot take them (`ImagesRefused`, the session's
  check), and the message goes back to the composer (`image_refused`). The
  gate's lock covers both the queueing and a loop's decision to go idle
  (`Settle`), so no message is left between a run's last look and its
  settle; this replaced the child-only `tellMu`/`lastLook`, and closes the
  same window in the engine's router. A queued message after a failed turn
  is delivered and starts a turn, as on the session. A run still bounds the
  turns it takes for news nobody typed (`autoContinues`, 8: a child has no
  automatic-turn budget, autoturn.go), but a queued message is never counted
  and always gets its turn. The ack is `Queued for agent #N…`; the TUI shows
  it until the child's transcript takes the message. The parent's aside
  ("The user told agent #N directly") covers both cases.
- **Persist carries the sub-agents (2026-10-27).** A child has no persist
  setting of its own: it follows its root's. dund passes `--persist` at
  every engine start of a persisted session (`spawnArgs`), as it passes
  `--resume`, and a client cannot. The engine reads it only when it
  restores children (`restoreAgents`): with it, a child that was running or
  idle is restarted from its transcript and isolation, idle; without it, it
  comes back stopped, as before. So toggling persist on the root toggles it
  on its children with nothing to propagate, and no runtime command to the
  engine is needed. A child's state is kept in `<sub>.agent.json` (state,
  model, prompt), written whenever it settles, and not by the shutdown that
  cuts its run: a child running at the stop resumes as one that was running,
  and the root is told its run was cut off. A dismissed child stays
  dismissed. The root is told once, in an aside at start, which children
  came back; with persist, dund's own restart message leaves them out
  rather than call them stopped. A transcript with no sidecar comes back
  stopped. Children come back idle, not re-run: re-running a cut task
  without the parent's word could repeat its side effects. (Superseded for
  a child a dund stop cut mid-run, USER 2026-11-17: dund resumes it with
  its task; see "automatic launches wait for the new build".)
- **A watched child's entries are pushed (2026-10-27).** The TUI's view of
  a child was a pull of its history; it is now the history and then each
  entry its transcript gets (`agent_entry`), while someone watches
  (`agent view` / `agent leave`, a count, so two viewers do not end each
  other's watch). Entry, not token, granularity: the store's append hook
  already sees every entry, and a child's callbacks stay nil, so a child
  nobody watches costs nothing. A viewer that disconnects without `leave`
  leaves the count up; the cost is forwarded events, not state.
- **No `session` tool (USER, 2026-11-06; it replaced `harness` and
  `session_state` on 2026-10-27).** Harness info is a file: `$DUN_HARNESS`
  in exec's environment names `harness.json` in the isolation tmp, rewritten
  at each turn start; the system prompt says so in one line, with no session
  id (cache). What the session is doing is its plan: a fold is told the
  plan's brief, `dun_list` shows its first line, and a resumed session's
  first turn carries the `[plan]` aside. The goal/plan/todo/status store and
  its `.state.json` are gone. `dun session <id> info` and the harness file
  beside the session are unchanged.
- **Attribution is read, not typed (2026-11-16).** `dun session [<id>]
  attribution [--format git-trailer|kv|json]` prints harness, version, model
  and effort from `<session>.harness.json`; an unknown field is an error, a
  dev build's version is `dev`. A sub-agent has its own record
  (`<parent>.sub<N>.harness.json`) and its commands' `$DUN_SESSION_ID` names
  it (`withExecEnv`), so it never reads the parent's model. Commands also get
  live `$DUN_HARNESS_NAME`, `$DUN_HARNESS_VERSION`, `$DUN_MODEL_ID`,
  `$DUN_PROVIDER`, `$DUN_EFFORT` (`$DUN_HARNESS` stays the harness.json
  path), exported before each command in the persistent shell, and shell
  `eval` has a reserved `dun` var with the same facts. Long-lived children
  (MCP servers, jobs outliving a turn) have start-time values: they run
  `dun session attribution`. `/model` and `/login` change the saved default
  for the next session only; a running session's model does not change.
- **Each fact once (USER, 2026-10-27: "reduce the verbosity and
  duplication").** The system prompt no longer repeats dun's tool
  descriptions (exec, exec_monitor, ask_user, recap, the sub-agent
  paragraph); it keeps the role, containment, which tool to use for files,
  the clip rule, how to work, and lines for MCP servers whose descriptions
  dun does not write. dun writes agentkit's `{OUTPUT}` note itself, shorter
  (`OmitSlotInstructions`). First request, empty dir, no servers but the
  shell: system prompt 5,025 → 1,780 chars, tool definitions 16,182 →
  12,720 JSON bytes, 14 → 12 tools.

## Tool servers and extensions

- **A tool server failing to start is never fatal.** It costs that family and
  is reported (`ServerState.Err`, the startup hint). Losing an in-flight
  session because raglit is misconfigured would be worse.
- **Servers start in the background; the session does not wait for the
  slowest.** A blank pane lasted ~45 s while poly-lsp initialized (its
  `started` line came 54 s after raglit's). Start waits for built-ins only up to
  `serverStartGrace` (1.5 s); a late server joins at the next turn boundary.
  The TUI attaches behind the first frame, not before it. One-shot runs call
  `WaitServers` so the task keeps every tool it started with.
- **The tool set is mutable; four fields derive from it.** `Session.Tools`,
  `Dispatch`, `System` and `Preparer` are recomputed together by
  `Harness.applyTools`, never set individually, or the next `/rag` reverts
  them. A rebuild that lands while a turn holds `turnMu` is deferred to the
  turn boundary (swapping tools under a running turn is a data race).
- **A spawned server's stderr is evidence.** agentkit's `mcpmgr` keeps a
  bounded tail and appends it to start/initialize/list-tools errors; the
  protocol layer can only say "transport closed".
- **Two config files, two kinds of fact.** `dun.json` (committed) describes
  the project; `dun.local.json` (gitignored) describes this machine: binary
  paths, DSNs, secrets. Servers merge by id; omitted fields inherit, so
  overriding one binary's path does not require restating its args, and
  adding a fourth server does not re-list three. `disabled` is only ever
  turned on by a later layer (a bool cannot tell false from absent), so a local
  file cannot resurrect a server the project turned off. A parse error names
  its file. A commandless server is rejected at load.
- **MCP switches resolve session, then project, then global**
  (`internal/mcpserver/scope.go`, `internal/harness/mcpscope.go`): on/off, mode (standalone, or scripted = hosted in mcpshell
  and called through `eval`), and per-tool switches. Stored mode values stay
  `direct`/`shell` because an older dun rejects any other `via` and would fail
  to load `mcp.json`. A global standalone is stored as `direct`, never as
  absence: with `default_via` (top level of `mcp.json`, set by `/mcp default`)
  scripted, absence means scripted. Session writes go to `<session>.mcp.json` beside the
  transcript. Project and global switch files are separate so a repo can ship
  defaults and a person can override them.
- **Ids were renamed `code`/`docs` to `poly-lsp`/`raglit`.** Old ids are still
  read from config files and the session sidecar (`canonicalServerID`); new
  writes use new ids. Model-facing tool names, raglit index names and the
  `"rag"` config key were left unchanged on purpose.
- **Extensions are manifests (`internal/mcpserver/extension.go`).** An extension is an MCP server
  plus `extension.json`: its server spec, slash commands, roles (`search`,
  `index`), hooks. Special cases (proactive search, memory, skill and rules
  indexes) are lookups by role, not by server id. Bundled
  manifests are embedded (one copy, no drift). Index calls go to the MCP
  `ingest`/`forget` tools when the server has them, else a CLI fallback; when
  raglit adds both, dun switches with no code change. A slash name taken by an
  earlier extension or by dun itself is dropped from the later one.
- (Removed 2026-11-30, "mcpshell and eval removed".) **mcpshell is dun's pinned copy under DUN_HOME** (`internal/mcpserver/tools.go`;
  it was looked for on PATH, then beside dun's executable, until "dun manages
  its tools under DUN_HOME" below); absent, dun runs with one tool less and
  says how to install it (`dun doctor --fix`). Installation by `go install`
  was chosen over bundling because it builds from source and is checked by
  sum.golang.org; release builds download the pinned tarballs.
- (Removed 2026-11-30.) **Hosted-server shell options replace, not merge** (`internal/harness/shellhost.go`): a later
  layer's `shell` block replaces a lower one's. Bad globs are dropped with a log
  line, because mcpshell exits on one and would take the shell down.
- **Project rules are read like Claude Code** (`internal/harness/rules.go`): root AGENTS.md and
  CLAUDE.md, `@path` imports (relative to the importing file, depth 5, cycle
  safe, an `@token` counts only if it contains `/` or `.`). Identical content
  is included once. `/rules summary` condenses imports with one side call and
  refuses a summary that is not smaller; `/rules index` puts imports in raglit.
  One offer, once per hash, when the block exceeds ~4000 tokens.
- **User rules files are read in every session** (USER 2026-11-10: "does not
  read ~/AGENTS.md or ~/CLAUDE.md!!!!"; `internal/harness/rules.go`). `~/AGENTS.md` (or
  `~/agents.md`), `~/CLAUDE.md` and `~/.claude/CLAUDE.md`, in that order: the
  last is Claude Code's user file, the second is where some keep it instead
  (the owner does), so both are read; the same bytes go in once. They are a
  "## User rules" section before "## Project rules", each file under a
  `### ~/path` header, so the project's rules, read later, refine them. Their
  `@path` imports work as the project's (relative to the importing file) and
  are rendered in the user section in full mode. With the workspace at the
  home directory, its AGENTS.md and CLAUDE.md are the project's and are read
  once. Own budget, not a share: `rulesUserMax` (64 KiB) for the user files
  and their imports together, the per-file 64 KiB cap as before, and the
  project keeps its whole 256 KiB, so a large `~/CLAUDE.md` cannot crowd the
  project's rules out. Past the budget a file is cut with a note and an import
  is "not read: the user rules reached their 64 KiB total". `$XDG_CONFIG_HOME`
  and `$XDG_CONFIG_HOME` is not read (no doc named it a rules file);
  `~/.dun/AGENTS.md` is read as **User defaults** after the project rules,
  in the project's budget.
  Off: `DUN_USER_RULES=0` (`Config.NoUserRules`; a child inherits it with its
  Config, as it does the rules); the Harbor adapter sets it by default so a
  trial does not depend on the image's home. Each user file is also a `/rules`
  switch, so global scope off takes one out of every project.
- **`/rules add <path> [--session|--project|--global]` makes any file a root
  rules file** (USER 2026-11-17; `internal/harness/contextfiles.go`). Kept in the scope's
  `context-files.json` as `"add": [...]` (session when no scope is given, as
  `/rules on`): a session add relative to the workspace when inside it, a
  project or global add always absolute (the project's file is read from its
  worktrees and subdirectories, the global one from every project); `~/` is
  home. Loaded after its group's own roots and their imports: a global add
  counts in the user files' budget, a project or session add in the
  project's; `DUN_USER_RULES=0` leaves the global adds out with the user
  files. A file already in the block (a root, an import; for a global add,
  only the user files and their imports), or with a root's bytes, is not
  added again; a file that is not there is a root row with the note "not
  found".
  `/rules remove <path> [--scope]` takes one back; on/off switch it by name.
  A file whose `@import` was skipped because the target was already loaded
  says so on its row ("includes ~/AGENTS.md (already loaded)"), only while
  that file is read and on.
- **Shared raglit indexes** (`internal/harness/attach.go`): raglit's daemon is shared and its
  watcher keeps indexes fresh; dun only reads. `/rag attach` adds a
  qualified `proj:idx` to the search selector at session, project or global
  scope (union). Attached indexes are read-only from dun. Known risk: with a
  foreign index attached, the selector replaces raglit's default, so the
  project's `shared` namespaces are not read.
- **Images stay out of the session log.** Image parts are written to
  `blobs/<sha256>.<ext>` and the log keeps a reference (`internal/harness/store.go`). A message
  with images typed mid-turn waits for the turn; an image cannot ride a tool
  result. Vision is probed per model (`$DUN_HOME/vision.json`, key = provider
  URL + model); a refusal records `vision=false` and a configured `vision_model`
  describes images as text instead (the description becomes the entry, so a
  resume does not describe again). A describe asks for the least thinking the
  vision model allows, caps the reply at 8192 tokens and the wait at 3 min,
  and goes through the side-call guard, so a reply cut at the length limit
  is reported as cut, not as an empty description: a reasoning model with no
  cap spent 32k tokens and 7 min thinking about one screenshot and wrote
  nothing. It is interruptible, and a media note (an ACP thought) says it is
  under way. Images are scaled to 1568 px; that number
  and the 1 MiB PNG-to-JPEG cut were picked, not measured. (2026-12-06:
  1568 is now an Anthropic model's edge only; see "The image edge follows
  the model".) Image tokens are
  not in agentkit's estimate, so the prompt meter counts them as overhead.
- **Spend ledger is append-only and lock-free (`ledger.go`).** One file per
  month under `$DUN_HOME/spend/`, one line per priced response, `O_APPEND`
  with one write under PIPE_BUF so concurrent processes never interleave. The
  key is stored only as a fingerprint. A provider that reports no cost shows
  "not reported", never $0.
- **dun-to-dun messaging goes over the engine's stdio** (`proto/peer.go`,
  `internal/dund/peer.go`): no second transport. Only the owner's loaded
  sessions are reachable; self is refused; 6 messages per minute per
  (sender, target). The engine unsets `DUN_DUND` at start so a dun run inside
  exec does not inherit the link. Children get no peer tools.

## Retrieval: dund default, raglit add-on (USER 2026-11-17)

- **dund's index is the project index; raglit is an add-on.** dund
  (`internal/ragd`, raglit's engine as a Go module, reached through
  `RagLink`, `internal/harness/raglink.go`) holds a project's code, docs, memories,
  strategies and sessions indexes in every session, with no `/rag on`.
  raglit (`/rag on`) is for its own document indexes: attached ones,
  include, its UI. Reason: a feature that needs a second daemon, a login and
  `/rag on` is off in most sessions; dund already runs.
- **One `search`.** `search` is dund's (code and docs, `internal/harness/codesearch.go`).
  raglit's search tool is `docs_search` for the model (`modelToolName`,
  `internal/harness/mcp.go`); its server-side name is still `search`. Before, raglit's
  `search` took the name and dund's hits were appended to its answer
  (`withCodeInDocsSearch`, removed): two indexes behind one name, and a
  session's search changed with `/rag on`. The "model-facing names left
  unchanged" rule above holds for every other tool.
- **Folded history goes to dund's `sessions` index**
  (`internal/harness/sessionindex_dund.go`). Each span a fold or a recap removes is written to
  `<session>.folds/<key>.md` beside the log, then synced into the project's
  `sessions` index, tagged `session:<id>` and `kind:<fold|recap>`; the model
  reads it with agentkit's `session_search`, filtered to its session's tag.
  The file is the record and the only copy (a fold rewrites the log), so it
  is written before the index is asked, and each Put syncs the whole
  directory: a span written while dund was down is indexed at the next.
  A failure (dund down, a dund from before `sessions`) is said once as a
  notice, never dropped. Before, folds went to the session's raglit branch
  (`<ns>:sessions@<id>`) only with a keyed raglit and a login, so most
  sessions had none. Branches written then are left to raglit's reaper; no
  dual write.
- **Retention follows the log.** `/close` (`ForgetSession`) removes the span
  files, after `ForgetSessionFolds` removes their documents. A prune
  (`pruneTranscript`) removes only the documents: it keeps a session's
  archives, and the span files are one (the 2026-11-14 rule). `/clear` keeps
  the session id, so the spans of the cleared log stay with the session.

## /plan summary and /journal (USER 2026-11-17)

- **`/plan summary` (`s` on the /plan screen) is one side call, beside the
  turn** (`internal/harness/plansummary.go`). The session's model reads the plan
  (`Graph.List`) and the recent session (the newest entries, each cut at 800
  runes, 12,000 in all: `tailLines`) and answers in three parts, `## Done`,
  `## Doing`, `## Next`. It goes through `askOnce` (`sidecall.go`), which takes no
  turn lock: a running turn is neither interrupted nor waited for (`fork`
  takes `turnMu`, so it was not used). Counted as side call kind
  `plan_summary`; the spend meter sees it as every call. The last summary is
  in memory and rides the `plan` event (`proto.PlanSummary`: text, when made,
  tokens, cost, running), so every client shows the same and the TUI shows
  "summarizing…" while it runs; a second request while one runs is refused.
  Not kept across a restart: it is a reading of the moment.
- **`/journal` is a time-ordered list of what the agent did**
  (`internal/harness/journal.go`), kept in `<session>.journal.jsonl`,
  append-only, so it survives a resume. Three kinds: `fold` (every compaction
  fold, from the summary the fold wrote: `lateSessionIndex.Put` adds the entry
  as a reference to `<session>.folds/<key>.md`; with no dund link there is no
  file and the entry keeps the summary; the rescue fold, which writes no span,
  does the same; recaps are not entries, they are many and small), `now`
  (`/journal now`: one side call, kind `journal`, over the plan and the
  session's entries since the last journal entry, bounded like the old
  `/worklog write`; its text goes to `<session>.journal/<n>.md` and into dund's
  sessions index as `kind:journal`, so `session_search` finds it), and
  `worklog` (an account `/worklog write` wrote, by reference). No extra model
  call for folds. `/worklog` and the `worklog` kind were removed (2026-11-20).
- **Reason.** A fold deletes from the context what it summarizes; the
  summary was on disk but no view listed them in order. The plan says what
  is planned, not where the work stands; a summary on request answers that
  without a turn.

## Idle plans: the suggestion call records done work (USER 2026-11-17)

- **The idle suggestion call also returns what the last turn finished that
  the plan does not record, and those become done plan nodes**
  (`internal/harness/suggestdone.go`). One request, not two: the
  instruction gets a `"done"` part and the plan as text, after the history,
  so the turn's cached prefix holds as before. Still side call kind
  `suggest`.
- **Marked as the suggester's.** taskgraph's node has no author field and
  agentkit is not changed for this: dun keeps `by` beside the graph in the
  sidecar (`planFileData.By`, id → `suggest`), as it keeps `Archived`. It
  reaches every client as `PlanNode.by` on the `plan` event; the TUI shows
  `auto` beside the ✓, `/plan` text `[done] (auto)`. The model's own
  `plan_show` does not mark it: the agent sees these nodes as any other and
  may edit them.
- **Under the node the model names** (`under`): the new node `needs` it, the
  graph's own "under" (as a child adds under its node). An id the visible
  plan lacks puts it at the top level.
- **Only adds, and only when safe.** It never closes, edits or reorders a
  node. Nothing is added when the plan changed since the turn began
  (`planMemStore.rev`, noted in `prepareTurn`; a user edit while idle counts
  too), when the plan is empty and the turn made no tool call
  (`sessionStore.toolCalls`), when no turn ran in this process (a resumed
  session), when a turn began during the call, or when the call is off
  (`--no-suggest`: `emitSuggestions` never calls `Suggestions`). A second
  call in the same idle adds nothing: the first one's nodes moved the plan.
- **Bounded.** At most 3 nodes per call, titles cut to 60 runes, none whose
  title (case and spaces aside) the plan already has, archived nodes
  included. A malformed done part adds nothing; `parseSuggestions` reads the
  object again without it, so the suggestions still arrive.
- **Reason.** A turn that did the work without touching the plan leaves the
  plan behind what happened; the idle call already reads the whole turn, so
  recording it there costs only the extra output tokens.
- **Risk, known.** `prepareTurn` runs before each attempt of a retried
  turn, so a plan change in a failed attempt is not seen as the turn's.

## Asks and the turn ledger (USER 2026-11-17)

- **Each message the person types is an ask: a top-level plan node.**
  Reversed 2026-11-18: asks are dun's own ledger, not plan nodes or plan
  roots, and a message grows the intake instead of opening an ask ("Asks
  are acknowledged and folded" below). Not on the intake: a message that
  starts with a bracketed lowercase tag (`[automatic] …`, `[control/plan]
  …`, `[settle] …`: what dun or dund sends in the person's place; a person
  who starts a message with `[wip]` is misread, accepted), a sub-agent's, a
  `--non-interactive` run's (nobody reads the asks; the benchmarks' turns
  stay as they were), a session without the asks tool, and `Config.NoAsks`
  (embedders, and tests of other things).
- **The turn-end check raises a forgotten ask.** Changed 2026-11-18: the
  check names the intake, the touched asks not marked, and once an ask long
  untouched ("Asks are acknowledged and folded" below). The plan nudges
  count every open plan node again: no plan node is an ask.
- **The turn ledger: facts from the turn's own tool events, no model call**
  (`internal/harness/ledger.go`). `withLedger` is the outermost dispatcher
  wrapper, in the root and in each sub-agent (a child's facts carry its
  number). Files: `file_edit`'s own `+N -M`; `file_write` and `file_delete`
  diff against the file read before the call (Myers line count, exact up to
  4,000 edits); `file_move` names both paths. A file a command changed is not
  seen: a workspace diff per turn would cost a git run over the tree each
  turn, and the tool events are exact for what they cover. Commands: exec's
  first line, exit (from the `ExecResult`, `markExecLedger`), duration; one
  that outran its grace is `job #N still running`, and the job's end is
  recorded when it comes (`bgJob.finish`). Sub-agents: started
  (`spawnAgentFor`) and finished with done/failed/dismissed (`settleThen`).
  Tool errors: a failed call other than an exec that ran. Commits: each
  watched tree's HEAD (the root's and each child's own worktree) at the
  turn's start and end, `git log --first-parent` between (a merge is one
  commit; a child's tree new since the start counts from the root's start
  HEAD, which it branched from). Totals: the round stats' tokens and cost
  for the turn (sub-agents' included, as `roundstats.go` counts them), the
  rounds, the tool calls, the wall time, interrupted, and the turn's error.
  Every list stops at 50 with `… +N more`; the totals count everything.
  Events between turns (a job ending while idle) go to the next turn.
- **Facts go to the asks open during the turn** (open as it began, or
  made in it). When the turn names asks (the asks tool acted on them, or a
  plan change touched a node that serves one or descends from one: `needs`
  followed up), the facts go to those asks only; otherwise to every open
  ask, and the turn is marked shared on each. Chosen as the simplest rule
  that uses what the agent already says; a turn that touched nothing cannot
  be split honestly, so it is counted in full in each. A turn with no ask
  open and a tool call is its own `/journal` entry, kind `turn`, indexed as
  `kind:ledger`; one with no tool call gets nothing.
- **An ask's `/journal` entry** (kind `ask`, indexed as `kind:ask` so
  `session_search` finds "which ask changed X") is written at the end of the
  turn in which it is closed (the asks tool marks it done or filed; the
  turn end reads the ledger), with its text, outcome and note, the
  turns that served it (numbers, times, shared, interrupted) and the facts
  summed. Row: `ask 3 · done · "fix the flaky test" · turns 12–15 · 6 files
  (+120/−34) · 1 commit · 11 cmds (1 failed) · 9m` (the time is the turns'
  wall time summed). An open ask is listed after the kept entries as open
  with its facts so far; when the session ends (`Close`) with it open, it
  gets one entry, `open at session end`, once.
- **Kept in `<session>.asks.json`** with the session's turn counter, so a
  resumed session keeps its asks and numbers its turns on; `/close`
  (`ForgetSession`) removes it, and the journal and index entries go as the
  others do. The idle suggestion call's done nodes name the turn
  (`recorded after turn N by the idle suggestion call`): the ask or turn
  entry of turn N holds its facts.


## Asks are acknowledged and folded (USER 2026-11-18)

"There should be a single unacknowledged ask that grows as the user adds to
it." A real session listed 14 asks, all `working`: "continue", "resume",
"retry", "rety", "test" each opened one, none closed, and every open ask
spun. Then: asks are a ledger, pinned in the prompt, not plan roots.
`internal/harness/asktool.go` and `asks.go` unless named.

- **Asks are a ledger, not plan nodes.** This reverses "each message is an
  ask: a top-level plan node" (2026-11-17). `<session>.asks.json` holds the
  intake and the asks: a number, a title, the text, the person's words
  (`source`, `continued`), a state (open, blocked, done, filed) and the plan
  nodes that serve the ask (`nodes`). The plan graph has no ask nodes; a
  plan node carries its ask only as that link, shown on /plan as a tag
  `ask N` (chosen over grouping nodes under asks: one word per row, and the
  tree stays the plan's own).
- **One intake.** A message the person types goes on the intake, the one
  ask not acknowledged. No word list: "continue", a typo, a pasted list of
  four requests all grow it. Rejected: matching control words and typos by
  edit distance (USER: "kinda dumb"), and one `new` ask per message merged
  away later (14 rows again until the model acts).
- **The `asks` tool**, one call of several items, at any point in the turn
  (its schema flattened 2026-11-19: id 0 is the intake, split is a list of
  titles; see "The person's message ends the prompt"):
  on `intake`, `split` (asks with short titles, each with its part of the
  text), `merge_into` an ask (the intake's messages go to its `continued`,
  word for word; `text` is a note on them, never in their place; a closed
  ask reopens: the person carried on with it), or `state` alone (one ask in
  that state); on an ask (its number), `title` (the text stays), `nodes`
  (links), and `state` `done` (note), `filed` (nodes), `blocked` (the
  question: what ask_user's refusal tells an automatic round to do) or
  `open`. Messages that arrive during the call stay on the intake. 911
  bytes of tool def (was 1,816). Not offered to sub-agents: the tool is
  listed where `asksWanted` holds (root, interactive, not `NoAsks`), and
  `asksOn` is that plus the tool in the set, so the two cannot differ.
- **Pinned in the prompt.** The model reads the intake (its newest 5
  messages, 200 runes each, and `+N earlier`) and the open asks (up to 12,
  number and title; done and filed not listed) in one block, `Open asks:`:
  an aside keyed `asks` as each turn begins (beside the plan's line,
  `planTurnLine`), and in what a fold keeps: the fold's ask is the ask the
  turn works, with its newest 3 merged messages and the intake's newest
  (`+N earlier` past that), remembered for the note after the fold and the
  summary check (`askNow`), and the note after a fold prints the block. One
  system line (300 bytes): acknowledge the intake, mark each ask done as it
  finishes, and file one not finished this turn (deferred, waiting, a list
  of later items) as `plan_add` nodes marked filed with them, so nothing
  asked is lost (USER: "keep track of delayed user asks with the plan
  tool"). Cost per request: the 300-byte line and 911-byte tool def, against
  1,816 bytes of tool def before; per turn the block (175 bytes for one ask
  and an intake of 8 messages), against the plan board's line per ask node
  and the check's 300-rune quote of each open ask.
- **The turn-end check** (`idleAsks`, in `idlecheck.go`'s note), in a turn
  the person started only: the intake while it has messages, each ask the
  turn touched (by the tool, or a plan change to a node that serves it)
  and did not mark in the turn, and, once, an ask left open and untouched
  for 5 of the person's turns (`still open: N …` — file it, mark it, or keep
  it). Nothing when there is nothing. 123 bytes for an intake of one
  message, about 25 plus the title per ask.
- **Automatic rounds** never grow the intake (not the person's). They may
  use the tool, unprompted: acknowledging and closing only lower the open
  asks, which tightens the automatic-turn budget ("Unrequested turns").
  Only the intake and an open ask the person's last 5 turns touched hold
  the budget off; an ask left open stops counting, so an open ask never
  disables it for good. The network wait resumes the intake (one id per
  intake) and the open asks not blocked, each counted on its own.
- **Shown.** dund's plan event carries the ledger beside the rows (`asks`,
  `intake`; a row's `ask`). Only the ask the turn works (the intake until
  acknowledged, then the first open ask the call made or merged into) is
  `working`; the TUI spins it while a turn runs, other open asks show
  `open · <age>`. /plan lists the asks on top: the intake as one row,
  `▸ new · 3 messages · "the tools and stubs dir…" +2`, the open asks, and
  done and filed asks in one row, `▸ N done · M filed`, that opens. /journal
  folds done and filed ask entries the same way (the entries' `outcome`).
  Mobile renders the same; web is the TUI's pty; `dun ps` and `dun_list`
  show the newest open ask (`AskBrief`) before the plan's first line.
- **Old sessions** are moved into the ledger on first use (`asksMigrate`):
  each ask node leaves the graph, its state goes to the record, a node that
  needed it serves it, and closed ones get no second entry. Chosen over
  leaving them as plain nodes: those would stay 14 `ask:` roots nobody
  closes.
- **"Current ask: continue"** was the fold's node (`fold.go` `planAsk`): one
  plan node holding the latest user message, which a fold copies into its
  summary. Where asks are kept the fold takes the ask from the ledger and
  writes no node; an open one from before is dropped.

## dund's HTTP listener: runtime, one listener, chooser (USER 2026-11-17)

- **dund starts and stops its HTTP listener while it runs.** `dun dund
  enable web [--addr host:port]` / `disable web` reach the running dund
  over its socket (`proto.WebSet`, `internal/dundcli/web.go`); with no dund
  running the change is saved and "applies when dund next starts". Default
  address `127.0.0.1:20003`. Reason: the listener was fixed by a flag in
  the unit, so turning it on meant editing the unit and restarting every
  session.
- **The saved state wins.** `<home>/dund/web.json` (0600, atomic write:
  `{enabled, addr, tui}`) decides at every start once it exists.
  `--web-experimental` / `--http` only seed it while it does not;
  `disable web` stops a listener the flag started, and the flag does not
  bring it back. `service install` writes no such flag into a new unit
  (it seeds `web.json` instead); an old unit's flag still seeds. `serve
  --check` binds the address `web.json` names. A busy port refuses the
  change and leaves the old listener serving.
- **One listener, three ways in.** `/` is a chooser: Terminal (`/tui`) or
  Web app (`/web`, marked experimental). The choice is kept in a cookie
  whose value is only `tui` or `web`, so `/` redirects to one of two fixed
  paths (no open redirect); `/?choose=1` offers it again. `/web/*` is the
  spa with the prefix stripped; the API stays at root (`/api/*`,
  `/auth/*`, `/releases`, `/dun.apk`, `/healthz`) because the native app
  uses `baseUrl + /api/...`.
- **The TUI in the browser is a separate opt-in** (`enable tui` /
  `disable tui`) on the same listener; off, `/tui` is 404 and disabling
  closes the open tabs. Each tab runs the dund's own `dun --tui` in a pty
  (`internal/webterm`), in `$HOME`, with `DUN_HOME` set to the dund's home.
  A TUI on a non-loopback address is allowed, with a warning: it is a shell
  as this user for whoever signs in.
- **Every page needs a sign-in; the browser holds a session cookie.**
  `/auth/signin` takes a token (local, named, or a sign-in token: AUTH-2) and
  sets an HttpOnly, SameSite=Strict, Secure-over-TLS cookie whose value is a
  new sign-in token tied to that bearer by hash: a new `dund token`, a
  `token revoke` or a sign-out ends the sessions made from it. The OIDC
  callback sets it too. A redirect at the end of a cross-site chain is
  cross-site, so the browser withholds a Strict cookie: the callback lands
  with a page of its own (`hop`). Open: `/auth/*`, hello, `/healthz` and the
  releases (the app opens `/dun.apk` with `Linking.openURL`, which carries
  no credentials). A cookie request that changes state must be same-origin.
- **The cookie belongs to one host name, never a configured domain**
  (USER 2026-11-17). A cookie is sent to every port on its host, so: no
  Domain attribute; each session is bound to the host it was made on, and
  is refused under another (no replay through 127.0.0.1); `__Host-` and
  Secure over https. `X-Forwarded-Proto` is believed from loopback (hz,
  cloudflared) or `web.json`'s `trusted_proxies`; `X-Forwarded-Host` only
  from `trusted_proxies` (cloudflared passes a client's through). Origin
  checks compare scheme and host. Plain http on a shared loopback name goes
  to `dun.localhost` before sign-in (not when a proxy on the box forwarded
  it); this stops ordinary local servers, not a hostile local process
  (https + `__Host-` does). A bare LAN IP is allowed with a warning. See
  sessions-and-dund.md, "Reaching the web listener".
- **The pty WebSocket checks the cookie and the Origin.** `CheckOrigin`
  returning true (the old `--web-tui`) let any page the user visited open a
  shell. It is a second realtime endpoint beside RT-1's `/api/graphql`: a
  byte stream to a pty is not a GraphQL subscription (caveat proposed with
  this change).
- **Every exit kills the ptys first.** `http.Server.Shutdown` does not close
  hijacked connections, and `/tui`'s are hijacked: stop, re-exec and the
  service handover call `webterm.Close` before the listener stops.

## Pair a phone by QR (USER 2026-11-20)

`dun dund enable web --url https://<public host> --token` prints a QR code;
the phone scans it and is signed in. `internal/dund/pair.go`,
`internal/dundapi/pair.go`, `internal/dundcli/qr.go`.

- **`--url` is saved** in `web.json` as `public_url` (scheme://host, no
  path); later `--token` calls omit it.
- **The code**: 160 random bits, kept only as its SHA-256 in the running
  dund's memory (a restart ends every code), 10 minutes, one use,
  compared in constant time. Minted over dund's socket (`WebSet.Pair`),
  refused while the listener is off; `disable web` ends every code. 20
  wrong codes in a row end every live code. Used and expired codes get
  their own error for an hour.
- **The link** is `<public_url>/auth/pair#code=<code>`: a fragment, which
  the browser never sends, so neither the tunnel nor dund logs the code.
  The page's script moves it into a form, and the person taps Sign in:
  a link previewer that runs scripts must not spend the code. `/auth/pair`
  is a dund page, not the web app's: the web app signs in by dund's
  cookie only (AuthProvider), so the exchange lands where `/auth/signin`'s
  does.
- **What it makes**: the session cookie `/auth/signin` sets (7 days,
  bound to the host), minted from a new named API token
  `paired-<date>-via-qr-<hex>` whose secret nobody keeps. That token is
  the device's handle: `dun dund token list` shows it and `token revoke`
  ends the session. Named tokens allow no spaces, so not "paired <date>
  via QR". After 7 days the phone pairs again; the handle stays listed
  until revoked.
- **Threat model**: whoever opens the link first, within 10 minutes, is
  signed in as the owner, with the TUI too when `/tui` is on. The QR is a
  credential on screen: anyone who sees or photographs it in that time
  gets in. A quick tunnel URL (`*.trycloudflare.com`) is public and
  unauthenticated; dund's sign-in is the only gate on it. Plain-http
  public URLs are allowed with a warning: the code crosses in clear.

## Automatic token spend: guards and measurement (USER 2026-11-18)

From the 2026-11-18 inventory of model calls nobody typed for.

- **A shaper fold is side call kind `fold`** (`internal/harness/fold.go`,
  `foldRunner.call`). Each summarizer call counts: a fold stage is up to two
  (the first and its retry). The rescue fold keeps kind `rescue`. Before
  this, folds were the one automatic call /context and the usage event did
  not show. `collectText` now reads to the stream's close after the finish,
  as `askOnce` does, because the usage can arrive in its own chunk after it.
  Measurement only: what the Shaper receives is unchanged.
- **A fold shares the session's prompt cache** (agentkit v0.33.1
  `Shaper.SessionPrefix`; `internal/harness/fold.go` `sessionPrefix`, set in
  `measuredBuild`, `internal/harness/shaping.go`). A fold that fits one request
  sends the round's own system (the string agent.Session passes to Build:
  heredoc tool text and slot note included), the round's tools
  (`forkTools`: none on heredoc) and the round's PromptCacheKey, then the
  history and the summary instruction. Set at every build, so a server
  starting or `/rag on` reaches the next fold. Before, a fold read the whole
  history uncached under the compaction worker's prompt (the 85% of a
  fold's overhead in `compaction.md`). Since agentkit v0.34.0 a fold too big
  for one request is split: its first request carries the prefix over the
  longest head of the history that fits beside the session's system and
  tools, and the later stages keep the worker prompt and send no tools and
  no key. `foldRunner` knows every fold request by `agent.IsFold(ctx)`, not
  by its system (the first request's system is the session's). Limits:
  only the first request of a split fold can match the cache; pinned
  entries are left out of the fold
  request, so with `PinLatestUser` the cache matches up to the latest user
  entry; the prefix request sends the session's own effort (below; it sent
  thinking off until 2026-12-08, which basalt's template renders ahead of
  the system prompt). Proof: `TestFold_SharesTheRoundsPrefix` (a whole fold
  and a split one); measured live on basalt 2026-12-08 (below).
- **The prefix fold thinks as the session does (USER 2026-12-08, reversing
  2026-10-30's "folds run with thinking off" for this one request)**
  (`internal/harness/fold.go` `prefixFoldOpts`, `foldRunner.prefixFold`).
  Measured on basalt: the prefix fold went out with `reasoning_effort:
  "none"` while the session ran at medium. basalt's qwen4 template puts
  "Reasoning effort is set to <level>." ahead of the system prompt, so the
  fold shared no cache with the session and read 0% cached; the same fold
  replayed at medium read 95% cached. Anthropic also drops the cached
  messages when the thinking setting changes. Per 100k-token fold the
  thinking costs less than the input it saves: Sonnet ~$0.27 saved against
  ~$0.03 of thinking, DeepSeek ~$0.02 against ~$0.002. So the request whose
  system message is the Shaper's `SessionPrefix.System` copies the main
  round's `Effort`, `ReasoningBudgetTokens` and `ReasoningBudgetMessage` from
  `Session.ChatOpts` (as the last round set them, under `foldMu`); before a
  main round has set them there is no cache to match and it keeps the fold
  role's. Its `MaxTokens` is the summary's cap plus the thinking the
  session's fields allow: the round's explicit thinking budget, else the
  round's whole output allowance, else the summary cap again (at least
  4096); held to the output limit, never under the summary cap, nothing
  added at none. Thinking spends from the same cap, so the summary keeps
  its cap however much the session thinks. It fits the window: the prefix
  history is cut to the Shaper's budget, the window less `outputReserve`.
  The PromptCacheKey is agentkit's (the session's). Staged requests
  (agentkit's worker system prompt) and the rescue fold (its own system
  prompt) share no cache and stay at the fold role's effort (none, or the
  lowest the model takes); a failed fold's retries still go thinking off.
  Proof: `internal/harness/foldprefix_test.go`.
- **On basalt a fold that cuts back past the latest two turn ends reuses
  only the root** (server limit, 2026-12-08). basalt (Qwen4, a GDN hybrid)
  keeps 3 checkpoints per slot: the root (about the system prompt plus the
  tools) and the latest two turn ends. A recurrent state cannot be rolled
  back to an arbitrary token, so a fold whose prefix ends before the latest
  two turn ends reuses only from the root checkpoint, whatever the effort.
  Anthropic and OpenAI cache by prefix and reuse the whole of it.
- **A fold keeps the newest entries up to 55% of target (USER 2026-11-18:
  fold only to ~55% of target)** (agentkit v0.37.0
  `ShaperPolicy.FoldKeepPct`; `foldKeepPct` in
  `internal/harness/shaping.go`). Before, a fold kept only the pristine tail
  and left the window nearly empty, so the next fold came soon and each one
  paid a summarizer call. Now the newest entries stay verbatim as long as the
  rebuilt prompt (prefix, a summary at its cap, pinned and kept entries,
  without LOD) fits 55% of target; only the oldest are folded. The pristine
  tail is the minimum. The fold notice says what was kept: `compacted:
  oldest 237 entries → summary (6.2k), newest 198 kept (141.6k) · history
  295.0k → 147.8k tokens …` (sizes since agentkit v0.39.0); the arrow
  ends at `TokensAfter`, what the next build sends (since agentkit v0.38.0
  the count without LOD; v0.37.0's `TokensAfterFull` is gone). Proof: `internal/harness/foldkeep_test.go`
  (the simulated 434-entry session sends 51% of target; little history and
  a huge newest result fold as before).
- **A refused reasoning off is agentkit's to resend** (agentkit v0.34.0;
  `internal/harness/reasoningoff.go`). A thinking-only model refuses off
  (OpenRouter: "Reasoning is mandatory for this endpoint and cannot be
  disabled"). agentkit learns `reasoning.thinking_only` from the 400, resends
  once with every dialect's off form rewritten to the lowest effort, and
  sends that effort from then on; dun keeps its default resend on
  (`NoResendOnRefusal` unset), and stores the fact through `OnLearn`
  (`capstore.go`), so a new client starts with it. dun's own resend
  (`offGuard`) is gone: with both, a resend that failed again could cost a
  third request. dun keeps the one `/effort none` (off) note. Since
  agentkit v0.35.0 the role resolver sends the lowest level from the start
  once the record says thinking-only ("Roles and model profiles"). Proof:
  `TestReasoningOff_*` (fold, rescue fold, `/effort off`; llama.cpp named and
  detected, OpenRouter) passed with the guard disabled before it was
  removed.
- **Heartbeat escalation is bounded** (`internal/harness/asidettl.go`,
  `heartbeatOpts`). A job's or child's "still running, quiet" heartbeat is
  an aside that escalates to a wake when no turn carried it in 5 s. Before,
  that wake repeated for every heartbeat for as long as the job ran, so a
  job nobody watched bought one model call per beat (hourly at the end of
  the backoff, forever). Now: `--aside-escalate-ms 0` (or
  `DUN_ASIDE_ESCALATE_MS=0`) turns escalation off (it meant 5000 before);
  one job or one child escalates at most 3 times (counted when an aside
  actually becomes a notification, through `AsideOpts.OnEscalate`), then
  its heartbeats stay asides; an IDLE child's heartbeat never escalates,
  because it waits for the parent and is not wedged. Only a running, silent
  child's does.
- **Job progress reports have a floor and an hourly cap**
  (`internal/harness/jobs.go` `tuneJob`, `internal/harness/bgjob.go`
  `sendReport`). Each report is a notify, so a wake: `every_secs:5` on an
  hour-long build was 720 model calls. `every_secs` under 60 is raised to 60
  and the tool result says so (0 stays off). One job's reports (by bytes or
  by time) wake the agent at most 12 times in an hour; past that they are
  asides, carried by the next turn that runs anyway, until the person's next
  message (`Harness.personMsgs`, counted in `SayAs` and `AskAs`). The count
  is of reports sent as wakes, not of turns: several may share one turn, so
  the cap is the stricter reading. A job's finish is never capped. The
  settle prompt (`settle.go`) no longer tells the model to set a report
  rate when it waits on a job: the finish wakes it, and reports are for
  progress it must act on before the end.

## Unrequested turns: budget, no questions, bounded checks (USER 2026-11-18)

"Don't stop work on asks; stop senseless unrequested work; auto done
limited." `internal/harness/autoturn.go` unless named; docs/attention.md,
"Unrequested turns".

- **The automatic-turn budget.** A turn's origin is the person's, user-set
  (a `[loop …]` / `[scheduled …]` firing) or automatic (job finish or
  report, heartbeat escalation, child report, server wake, peer wake, the
  settle, the upgrade's `[automatic]` continue). While an ask node is open
  (todo or doing) automatic turns run as before. With none open, at most 3
  start per rolling hour; past that the wake's news is written into the
  conversation and claimed (`Continue` returns `ErrTurnHeld`, the engine
  sends done `held`), counted as notes, and shown `idle: N notes waiting`
  (turn_state `notes_waiting`; TUI status line, web header, `dun ps` row).
  The person's next message (`AskAs`, `SayAs`, a `dun msg` from a shell)
  resets the count; the notes are in its context. Only where asks are kept
  (root, interactive, plan tools, not `NoAsks`).
- **Loops and schedules: chosen exempt.** The person set them, so a firing is
  never held and not counted; but it is not their message now: not an ask
  (asks.go: `[loop`/`[scheduled` prefixes, which the bracket-tag rule missed
  because of the `,` and `:` in them), it arms no settle, it does not reset
  the budget, and it does not count as the person for the job-report cap
  (`personMsgs`) or the idle suggestion.
- **No ask_user in a round dun added**: after the turn-end check, the round
  right after a plan nudge or stall, and an automatic turn with no open ask.
  Refused with a tool error (block the ask with the question as the reason),
  not withheld: a tool set that changes per round re-reads the prompt. A
  blocked ask is not open for the budget nor the check; the plan views show
  its `why`.
- **Turn-end check** (idlecheck.go): skipped in an automatic turn with no
  tool call; blocked nodes not listed; the open nodes not listed while the
  plan's revision equals the last check's (any turn); the count is the
  turn's (`turnBegin`), not agentkit's per `Session.Turn` call, which a retry
  (retry.go) started again. Known effect: an interactive turn whose plan did
  not move gets no second check after a file edit.
- **Done nodes from the idle call** (suggestdone.go): at most 3 per idle, and
  one batch per set of open asks (`doneAsks`): a second idle with the same
  asks open adds none. In memory, not persisted.
- **Settle** (settle.go): armed by the person's turn only.
- **Idle suggestion** (suggest.go `IdleSuggestions`): one call per idle in the
  engine, whichever client asks (a mutex over the call; a later ask gets the
  same answer); none after a turn the person did not start until a presence
  ping.
- **Peers** (dund peer.go): 20 wakes an hour per (sender, target), as a
  server's (serverwake.go); and the reply that closes A → B → A, with no
  person's message in A or B since A's (dund counts user echoes that pass
  `harness.PersonText`), is delivered with wake false. Past either, delivered
  quiet with `PeerReply.Unwoken` saying why. Chosen literally: the reply
  itself is quiet, so A reads B's answer at its next turn.

## Continue when the network returns (USER 2026-11-18)

A laptop loses and regains network while dun works. Before, a provider
outage past the retry budget (request scope 5m, then the turn scope,
retry.go) ended the turn, and nothing ran again when the network came
back. `internal/harness/netwait.go`.

- **Only a network fault.** `NetworkDown`: refused, reset, DNS failure,
  timeout, no route, network down, the client's "of transport failures"
  give-up. Not a 4xx, a 402 budget, a 429, a 5xx or "no backend" (the
  provider answered), not the turn's own deadline, not a model error.
  Classified on the turn's final error, not on a `giveup` note: with
  `DUN_TURN_RETRY_BUDGET=0` the turn ends with no note.
- **Only with an ask open** (todo or doing), only where asks are kept
  (`asksOn`) and with `Endpoint.URL` to probe.
- **The probe** is an HTTP GET of `<base>/v1/models` (5 s timeout): any
  response, a 401 included, is the network back. No tokens. Through
  `http.DefaultClient`, so a proxy from the environment is used. Backoff
  5 s doubling to 60 s. No OS network-change hint: not portable cheaply.
- **One continue per give-up**: a notification `[automatic] the network
  was down from 14:02 to 14:19; continue: <ask title>` (asks joined by
  `; `) and a wake. It is ask work: the automatic-turn budget allows it.
  "Down from" is the first transport or interrupted retry note since the
  last success (the request's own elapsed time subtracted), else the
  give-up. A resumed turn that fails the same way waits again.
- **Cap**: 12 resumes per ask in a rolling 24 hours. With every open ask at
  the cap the wait does not start; a turn-scope `giveup` retry note says
  so ("send a message to continue").
- **Cancelled** by the person's message (`AskAs`, or a `Continue` the
  person's queued message makes theirs) and by any turn that succeeds.
- **Persisted** in `<session>.netwait.json` (waiting, since, resume
  times): a restarted engine with the flag and an ask still open waits
  again (end of `Start`). dund's restart does not touch the wait: the
  engine runs on (engine adoption).
- **Shown** as turn_state `net_wait {since, next}` (Unix ms), kept across
  the turn's edges like `notes_waiting`; TUI idle status `waiting for
  network · since 14:02 · next try 30s`, web/app header the same, `dun ps`
  row `(waiting for network since 14:02)` (ProcSession `net_wait_since`).
- `/retry` settings still apply: an unbounded budget never gives up, so
  this path is not reached.

## File access asks in the turn (USER 2026-11-18)

This reverses "Isolation, not approval prompts" (Worktrees and ship) for
paths outside the workspace. The file tools refused such a path and told the
model to ask for `/file add`; the model went to exec instead. Evidence: 17
exec edits followed an "outside the root" refusal. `internal/harness/fileaccess.go`.

- **When.** A file call (`file_read`, `file_edit`, `file_write`, and the
  opt-in tools that take a `path`) names a path outside the workspace that
  no scope opens, or one open for reading only when the call writes.
  Absolute paths, `..` escapes and symlinks whose target is outside are
  all resolved to the real path first, so a `..` reaches a grant too.
- **The question** goes through the session's Ask (the `ask` event: TUI,
  web and mobile; the clock is paused while it waits). Options: yes for
  this session, this project, everywhere, or no. Typed words read by how
  they start (changed by Carl 2026-12-09; before, anything but an exact
  option, y, yes or ok was a no, so "yes please", "sure" and "go ahead"
  refused): a yes word (y, yes, yeah, yep, sure, ok, okay, go ahead, do
  it, allow, approve, …) is this session, or the scope named after it
  ("yes for this project", "ok, everywhere"); a no word (n, no, nope,
  deny, don't, never, …) is a no. The words after either go to the model
  as the note or the reason; a lone please or thanks does not. Carl: "if
  we do not have an llm to interpret it … if it's not truthy, we ask the
  user to clarify." Words that are neither ask once more, quoting them,
  with the same options (`fileperm.Clarify`); unclear again is a no with
  the words as the reason, so the turn cannot hang on it. No model reads
  the answer: the word lists in `fileperm` are the reading. The expand
  question reads the same way: a yes or a no word is the narrowest choice,
  a typed path is a path, other words ask once more and then open the
  narrowest with the words as the note. An option with a note after it
  (the TUI's and ACP's `<option> — <note>`) is matched first.
- **A yes** opens the path the call named, the file or the directory, at
  that scope (`AddPath`), for writing when the call writes. It is not
  indexed: `/file add` indexes a directory by default, but raglit watching
  a tree is not what a file call asked for (`/file index` turns it on). A
  file open for reading only gets mode write at that scope
  (`SetPathMode`); a file under a directory open for reading only asks a
  second question (below). The
  chosen scope decides: the nearer scopes forget the path's on (and, for a
  write, its mode), else a session's read would hide a project's write
  (`clearNearer`). The call then runs once and its result is the answer;
  a note after the option (the TUI's `<option> — <note>`) rides with it.
  A move asks about its `to` as well.
- **dun's own session files are readable without a grant.** The isolation
  tmp (`dun-<id>`, job logs, clipped output), the shell's overflow dir, and
  a sub-agent's ancestors' are open to read, grep and list with no question
  (`sessionReadDirs`, files.go); writes ask as above. Another session's
  `dun-*` is not among them, and neither is the rest of the temp dir: it
  was read-open to read, grep and list since USER 2026-10-23 (scratch
  output, a test's log, a command's dump that exec just printed; commit
  4b54c0c), which let a session read other sessions' `dun-*` dirs. (USER
  2026-11-18: narrowed to the session's own dirs; other temp paths ask.)
  A path such as `/tmp/x.log` now asks like any path outside the
  workspace, and with nobody to ask is refused with `/file add`. Paths are
  resolved before the tmp check: macOS's `/var/folders` link made the job
  log dun cited "outside this workspace".
- **A file's mode is its own.** A directory's grants used to share one
  mode, so one file open for writing opened its read-only neighbours;
  each file now keeps its own (`addedSets.writable`).
- **A sub-agent asks through its root session** (changed by Carl
  2026-12-09). A sub-agent has no Ask of its own (ask_user is the
  root's), so its file call was refused and the person had to type
  `/file add` for it. Now its questions, the second ones included, go to
  the root session's Ask, each led by who asks: "Sub-agent 2.1 (step 3):
  …" (its place among the session's sub-agents, `agentPath`, and its lean
  step when it has one). The grant is applied to the sub-agent and to
  each session above it to the root, at the scope the person chose
  (`grantUp`): a session scope is each session's own paths file, so the
  root gets it too and does not ask again. The question carries no tool
  call of the root's, so the root's replay does not keep it as one of
  its own calls to ask again after a restart: a stop cuts the sub-agent's
  run anyway. The engine asks one question at a time (`askMu`), so
  sub-agents asking at once queue. A root in a round dun added still
  passes its sub-agents' questions on: `autoRound` refuses the root's own
  calls, and a sub-agent's question holds only the sub-agent.
- **Nobody to answer.** `--non-interactive` has no Ask, and a sub-agent
  of such a session none to borrow: the refusal is as before, with the
  exact `/file add <path> [--write]`.
  In a round dun added (`autoRound`: automatic turns, which include a
  peer's wake, the turn-end check, the round after a nudge) the refusal
  also says to block the ask with the command as the question: the same
  text as ask_user's refusal there (`askBlockHow`).
- **A read-only workspace keeps its edit tools.** agentkit's `ReadOnly`
  dropped `file_edit` and `file_write` from the list, and the model edited
  through exec with nothing to say why. They stay listed and refuse with
  `/file mode . write`; the list no longer changes with the mode.
- **Several edits in one call, builds apart.** 18 exec edits were the model
  making several replacements and running `go build` in one python or sed
  call. `file_edit` already takes `edits: [{old, new}, …]`; the prompt line
  says to use it and to run builds and tests in an exec call of their own.
- (Removed 2026-11-30.) **mcpshell's Files roots follow file-access (USER).** mcpshell v0.15.0
  refuses an absolute path outside its roots, so a grant the person gave
  the file tools did not reach `Files.*` in eval. dun now declares the MCP
  `roots` capability (`listChanged`) to an mcpshell whose build info says
  v0.15.0 or newer, passes `--files-client-roots`, and answers `roots/list`
  with each grant that is on and `sessionReadDirs` read only
  (`internal/harness/shellroots.go`). A write grant carries `_meta
  {"mcpshell/access":"write"}`; mcpshell reads any other root as read only.
  Every edit of a paths file sends `notifications/roots/list_changed` when
  the list differs from the one last answered. An older or unversioned
  build (`(devel)`, `v0.0.0-…`) gets no flag and no capability. Limits:
  the shell is a built-in, per session and never shared through dund, so
  roots need no per-client split; a sub-agent's shell is its root
  session's, so its roots are the root session's grants, not the child's.
  A grant changed by another session at project or global scope reaches
  this shell on its next `list_changed`, not at once. The workspace is not
  listed: `--files-dir` already makes it a read-write root, and a second
  entry showed twice in mcpshell's refusal. dun's read-only workspace mode
  does not reach mcpshell (as before).
- **A yes asks how much to open (Carl 2026-11-30).** Carl: "it keeps
  asking for specific files to be added, when perhaps a parent directory
  is better, or a git root is better." A yes opened only the path the call
  named, so each sibling asked again. After a yes a second question,
  "Expand access?", offers: just this file, its parent directory, its git
  root (the nearest directory above with a `.git`, a worktree's file
  included), each as a concrete path, and another directory typed in. The
  pick opens at the scope the first answer chose, with the same mode (a
  read opens read only, a write read and write): the two questions keep
  "how long" and "how much" apart, so the scope list does not grow by
  three. The recommendation was the git root, else the parent, else the
  file: in a repository the next call is most likely another file of it.
  Since 2026-12-10 it is the file, the narrowest ("ACP file access: two
  screens", below). It is a recommendation only; the cursor starts there
  and nothing opens wider than the pick. Not offered: `/`, `$HOME`, or a directory holding
  `$HOME` (a dotfiles repo in `$HOME` gives no git root); the parent when
  it does not exist (a new file in a new directory); the git root when it
  is the parent; the second question when only one choice is left. A
  directory the call named gets "just this directory" and the git root.
  A typed directory that does not hold the file opens with the file. A
  glob is not supported (a grant is a path, matched by prefix with a
  separator boundary, `fileperm.Covers`): it opens the file only, and the
  model reads why. A write under a directory open for reading only asks
  its own second question instead (changed by Carl 2026-12-09): "Make
  what writable?", just this file, recommended, or the whole directory.
  Before, the only choice was the whole directory, mode write, so one
  edit made every file beside it writable. Just this file adds the file
  for writing at the chosen scope (`AddPath`, its own entry under the
  directory's, `fileperm.WriteChoices`); the file tools route a file open
  in its own right to its own grant, not the directory's (`addedSets.route`).
  The whole directory sets its mode as before. No answer opens the file;
  unclear words ask once more, then open the file. A file open for
  reading only on its own asks no second question. The read-only grant is
  not expanded: there is no parent or git root to offer. A replayed call asks both again.
  A yes at every scope asks the second question, everywhere included
  (Carl 2026-12-09, reversing 2026-11-30, when everywhere asked none and
  opened only the path the call named: on ACP that left no way to widen a
  global grant). A second question with no answer (cancelled, failed)
  opens the path the call named, since the first said yes. A file under a directory already widened is covered and asks
  nothing. Reusing an earlier widening for a file outside it was not built:
  such a file is under no widened directory, so the reuse would open a
  directory the person never saw.
  The questions, options, answer parsing and coverage live in
  `internal/fileperm`; the harness asks and grants, and every surface
  renders the options as it does any ask. On ACP's
  `session/request_permission` the second question is a second request on
  the same tool call, and has no typed directory; a form has it as
  `other` (docs/acp.md, "Questions").

## Tool calls sent as text are retried (USER 2026-11-18)

A DeepSeek Flash session wrote its tool calls into the reply as DSML
(`<｜DSML｜…<invoke>…<parameter>`, U+FF5C bars) with no tool_calls: nothing
ran, the turn ended, and the TUI dropped the tags as HTML. Once the markup was
in a plan node's text. `internal/harness/textcall.go`,
`internal/textfmt/toolmarkup.go`.

- **Detect structure, not a tag.** A reply with no tool calls whose text,
  outside code (fenced, also in quotes and list items; indented; inline),
  has a DSML marker (`<｜DSML｜`, `<|DSML|`) or `<|tool▁calls▁begin|>`;
  `<invoke name=` with `<parameter name=`; `<function_calls>` with
  `<invoke`; or `<tool_call>` then `{` and `"name"`. A tag named in prose
  ("Qwen wraps calls in <tool_call> tags") is not a call.
- **Respond.** onIdle answers first with one `[automatic] your last reply had
  a tool call written as text (…)` note and the turn goes on; at most 2 a
  turn, then the turn ends as before (with its usual turn-end check). Only a
  reply written in this turn is read: the newest entry as the turn began is
  skipped, so a wake with an empty reply does not correct the last turn's.
  It runs in automatic turns too, but as a note inside the running turn,
  not a new turn: the unrequested-turn budget does not count it.
- **Plan arguments.** A plan tool call with the markup in any string argument
  is refused with the same guidance: plan text is shown to the person and in
  the turn-end check. File contents are not checked.
- **Display.** The TUI fences each markup span (its lines only, a
  parameter's value kept whole) before rendering, so it shows raw as a code
  block. In a blockquote or an indent the fence lines keep the prefix; a span
  that opens on a list marker line is left as it is. The app (mobile/web) draws HTML nodes as their text
  and was not changed.
- Not a gateway fix (Carl, 2026-11-18): the markup is malformed model
  output (mismatched tags), which no parser can repair; corrallm passes it
  through. The guard is the fix.

## Mid-turn messages are answered first (USER 2026-11-18)

A person typed "What is your goal here? what are you doing?" during a turn,
and later "IT's weird that you don't stop and respond to me?". The model
(Gemini via OpenRouter) never answered: it read the words only as
`[user] …` inside a tool result, under the plan board, and the plan force
and the turn-end check pushed it back to its tools.
`internal/harness/midreply.go`.

- **A user message, not text in a tool result.** A framed header in the
  result was tried first; Gemini ignores even framed text inside a
  functionResponse, while Qwen and others answer. Now a message typed while
  a tool runs is saved, once that result is stored, as a pending user entry
  (`deliverMidTurn`, tag `mid-turn`). agentkit (v0.36.0) claims it at the
  next round and renders it after the round's last tool result
  (assistant(tool_calls) → tool → user); the turn goes on. The words are
  verbatim, with no tag: a user message needs no explanation, and no test
  showed one is needed. No system-prompt line either. Other lifted news
  (board, background, peers) still rides the result.
- **Once.** The entry is the message's only copy: no `delivered` entry is
  written for it (that kind is now only in older logs), the queue no longer
  holds it, the intake (asks.go) records it once at `SayAs`, and
  OnDelivered names the call whose result it followed. History shows it as
  queued (typed mid-turn).
- **Fallback.** `providers[].fold_user_into_tool_result: true` sets
  agentkit's `ShaperPolicy.FoldUserIntoToolResult`: the words go at the
  end of the last tool result as `[the user wrote, while this ran] <text>`.
  Default off; for a chat template that rejects user-after-tool (some
  llama.cpp ones).
- **Missed reply.** If the round after the delivery writes no text and
  only calls tools, `[dun] The person asked you something mid-turn; reply
  to them now.` rides that round's results: once per delivered message (a
  new message arms it again). Nothing when nobody typed.
- **The plan force waits.** While a reply is due (the round after the
  delivery, and after the missed-reply aside the round after that) the
  forced plan call is not sent; it stays armed for the next request.
- **The turn-end check accepts the reply.** A text-only round right after
  a delivery ends the turn with no check (no "Open plan nodes… Finish
  each"). The simpler of the two options: asking whether to continue would
  cost a round and put the model back in charge of a turn the person is now
  in. No new turn and no wake: the unrequested-turn and spend rules are
  unchanged.
- **It starts no turn.** A mid-turn user entry is a `KindUser` like a
  turn's input, so what finds the turn's start by the newest user entry
  reads it through `turnInput`, which skips the `mid-turn` tag: recap's
  `turnStart` and its repeat cue, the fold's ask (asks off; the message is
  a later word, as a `delivered` one was) and the turn's reply
  (`lastReplyID`). A recap over it keeps the words verbatim (`Said`). It
  still counts as the person's message where `SayAs` counts it: the intake,
  settle, the automatic-turn budget, the missed reply.

## agentkit owns the empty reply (2026-11-19)

agentkit v0.38.0 detects a round with no text and no tool call, runs one
repair round (a notification tagged `empty-reply`: "Your last reply was
empty … Reply again."), and when that is empty too ends the turn with
`*agent.EmptyReplyError{FinishReason, NativeFinishReason}`. Before, the
turn ended with `Reply ""` and no error, and dun detected it
(`noteEmptyReply`, the entry below).

- **Detection and repair are agentkit's.** dun's `Reply ""` check is gone.
  The error is not transient (`llm.TransientUpstream`), so the turn-scope
  retry returns it at once: one repair, never two.
- **The notice is dun's.** `describeTurnError` (`internal/harness/turnerrors.go`)
  gives the error dun's text, `<model> returned an empty reply: the turn
  ended with no text from the model (finish_reason stop, native
  MALFORMED_FUNCTION_CALL)`; it unwraps to the agentkit error. The UI shows
  it as the turn's error, for every turn (the `OnNotify` notice and its
  person-only rule are gone: an error event already reaches every client).
  `<session>.errors.jsonl` keeps it with `finish` and `native_finish`.
- **The repair note is the model's**, like the turn-end check: no
  `OnNotify` ping, not in the history shown, still in the transcript.
- The same pass names a stall (`*llm.StallError`, agentkit's 10m first-byte
  and 2m between-chunks watchdog): `stalled: no bytes for 2m
  (between_chunks)` as the error and the turn-retry reason, `stall` in the
  record. An SSE error event's code, type and metadata (`*llm.StreamError`)
  are in the record too.

## The person's message ends the prompt (2026-11-19)

A repro with Gemini 4: every round came back empty, agentkit wrote no
assistant entry, the turn-end check ran once ("Asks (the asks tool): …
Acknowledge the intake"), the model was empty again, and the turn ended
with `Reply ""` and no error. The person saw nothing. The prompt ended on
an asks block, not on the person's message: `AskAs` ran `prepareTurn`, then
published the message, and `runTurn` ran `prepareTurn` again, whose
`planTurnLine` queued a second block that `flushSilent` wrote after the
message. Each retried attempt added one more.

- **One asks/plan block per turn, before the message.** `prepareTurn` (the
  caller, once, before the message) writes it; `runTurn` calls
  `prepareAttempt` before each attempt, which does the rest of the
  preparation but not `planTurnLine` (`internal/harness/turn.go`). The
  asides are flushed before the inbox arrivals, so a queued message of the
  person's is also the last thing before the round.
- **The block's entry is tagged `asks`** (`AsideOpts.Tag`): agentkit renders
  a notification `[<Tag or kind>] <content>`, so the model reads `[asks] Open
  asks: …`, not `[notification] [asks] …`. The history shows it the same.
- **An empty reply is said.** A person's turn that ends with no text from
  the model in any round (agentkit sets `Reply` only from a round with
  text) gets a notice, `<model> returned an empty reply: …`, through
  `OnNotify`, and a record in `<session>.errors.jsonl`, so `dun errors`
  shows it (`noteEmptyReply`, `turnerrors.go`). An automatic turn may end
  quietly: nobody waits on it. Replaced by "agentkit owns the empty reply"
  (agentkit v0.38.0).
- **The turn-end check is the model's.** agentkit tags it `idle_check`; the
  store does not ping `OnNotify` for it (no 🔔 in the TUI or the plain CLI)
  and the history shown leaves it out. The model still reads it, and the
  transcript keeps it.
- **The asks tool's schema is flat.** `id` and `merge_into` are integers,
  `id` 0 the intake; `split` is an array of the new asks' titles (each
  takes the item's state, nodes and note, and the whole intake as text),
  not an array of objects. No union-typed field and no nested object,
  which Gemini's function schemas take least well. The call still reads
  `"intake"`, `"3"`, `"#3"` and split objects, the shape before. 713 bytes
  of tool def (was 911).

## Thinking titles are bold (USER 2026-11-18)

USER: "strip out the thinking meta language and use **what** — because we A)
want to render markdown in thoughts, and B) the bold/title seems like a great
way to track what the thinking is." `internal/harness/systemprompt.go`
(`systemThinking`), `internal/tui/thinking.go`, `mobile/src/lib/thinking.ts`.

- **The prompt asks for a bold title per step**, `**<what, in a few
  words>**`, in place of `# Thinking: <what>` / `# Summary: <what>`: 245
  bytes became 106. Claude writes bold titles unasked; the line stays for
  models that do not (DeepSeek, Qwen).
- **A title is a line that is only a bold span** (`**…**` or `__…__`, a colon
  after or inside it allowed). Bold inside a sentence is not one; a span
  counts once it is closed. The folded line and the open header show the
  latest title (with time and words) where "thinking…" / "thought for" was;
  no title falls back to the first line, as before. No side call names one.
- **Old logs keep their titles.** `# Thinking:` / `# Summary:` still count,
  and a Summary wins once the thought ends. `demoteStepHeads` still turns a
  leaked heading in a reply into italics; a leaked bold title is plain bold.
- **The body is Markdown** (TUI): bubbleteandmd, like a reply, Frame while
  live, in the thought's colour (stSecondary) with no margin, a title in a
  paragraph of its own. A side effect: lines of one paragraph join, as in a
  reply. Cost, a 1,100-word live thought: render about 1ms a frame (a reply
  0.7ms); the box's wrap went from 34ms (it stripped the whole body with a
  regexp) to about 1.5ms by wrapping only rows too wide. The pager shows the
  text plain.
- **Mobile** has the same title rules; its body stays plain text, because
  `Markdown.tsx` draws only in the reply's colour and size.

## dun manages its tools under DUN_HOME (USER 2026-11-18)

dun took mcpshell, poly-lsp-mcp and raglit from the user's PATH first, then
from its own directory. What ran was whatever the shell had first: a Mac
ran a modified mcpshell checkout from `~/.local/bin`, far below Min, for
weeks; the version was checked only in `dun doctor` and `dun tools`.
`internal/mcpserver/tools.go`.

- **Managed first.** For each tool: an override, else the pinned copy at
  `$DUN_HOME/tools/<tool>/<version>/<goos>-<goarch>/<tool>`, else not installed. The user's
  PATH and dun's directory are not searched for these three. Other commands
  (git, language servers, ant) are found on PATH as before.
- **Overrides.** `$DUN_MCPSHELL`, `$DUN_POLY_LSP_MCP`, `$DUN_RAGLIT`, else
  `tools.<name>.path` in `$DUN_HOME/mcp.json`; env wins, as env does over
  every config file (standards CFG-3). A server entry whose `command` is a
  path is used as it is, before either. `tools` is read from
  `$DUN_HOME/mcp.json` only, as `default_via` is: a repo's dun.json does not
  pick a machine's binaries, and the lookup has no workspace. An env var
  reaches dund's engines only when dund was started with it; the mcp.json
  entry reaches every process. An override that is not an executable is
  "not installed" with the reason; the pinned copy does not stand in for it.
- **Version.** A pinned copy is the pinned version by construction. An
  override runs whatever its version; doctor, `dun tools` and `dun ps` call
  it "your build" with its version, and say when it is below Min. dun never
  updates an override.
- **Auto-fetch on first need, release builds only.** When a session starts
  a tool whose pinned copy is missing, `EnsureCommand` downloads the
  tarball from deps.json (or the registry's newer pin), the code doctor
  --fix runs (`FetchPinned`, `update.Fetcher.Install`: sha256 and size
  checked, temp file, rename). A lock file per tool (`tools/<tool>/.lock`,
  flock) makes concurrent sessions and dund download once. One quiet line:
  "fetching mcpshell v0.14.0 …", then "fetched …" or "… failed: <reason> —
  dun doctor says how to get it" (the server log and an OnServerSetup
  event). A failure is "not installed"; the session goes on. A build that
  is not a release does not fetch; its `doctor --fix` runs `go install`
  with GOBIN set to a temp directory under `tools/<tool>/`, then renames the
  binary into `tools/<tool>/<version>/<goos>-<goarch>/`.
- **Old versions are kept; there is no prune.** When the pin's directory is
  missing (the registry raised the pin while offline, or a build that does
  not fetch), the newest kept copy at or past Min runs, and doctor and the
  session-start hint say it is behind. A prune is not needed yet: each
  version is 15-40 MB, and a pin moves every few weeks.
- **Migration: old copies are left.** Tools doctor --fix put beside dun stay
  there, unused. doctor names each copy on PATH or in dun's directory as
  "unused (dun uses <managed path>)", with the `rm`, and `tools.<name>.path`
  to keep using it.
- **Images set the overrides.** The Dockerfile (`--docker`) sets
  `DUN_MCPSHELL`, `DUN_POLY_LSP_MCP` and `DUN_RAGLIT` to its
  `/usr/local/bin` copies; the harbor agent sets `DUN_MCPSHELL` to the copy
  it uploads; the release workflow exports all three for its tests.
- **A waiting fetch ends with its context**: the lock is a non-blocking
  flock tried again every 100 ms (`fsutil.LockFileContext`), so an engine
  closed or a server switched off while another dun downloads stops waiting.
  The per-platform directory lets one DUN_HOME on a shared disk serve Linux
  and macOS.
- **A copy on PATH is named** in the session's "not installed" line, with
  `DUN_<TOOL>` / `tools.<name>.path` to use it.
- **dund and engines** resolve through the same code in the same DUN_HOME,
  so the service's PATH no longer matters for these tools; doctor's
  service-PATH warning is kept for git only.

## Model tiers (USER 2026-11-18)

(Renamed low, medium, high on 2026-12-01: "Tiers low, medium, high; the
effort scale". The names below are the old ones.)

The `agent` tool took a raw model id per child, with no guidance on which
model fits which work, and every side call ran on the session's model.
Code: `internal/dunconfig/tiers.go` (resolution), `internal/harness/tiers.go`
(spawns and side calls), `cmd/dun/tiers.go` (wiring, doctor).

- **Three fixed tiers: fast, work, think.** `"tiers": {"fast": {"provider",
  "model", "effort", "use"}, …}` and `"default_tier"` in
  `$DUN_HOME/config.json`, beside `facets` (the file that holds the
  providers a tier names; `default_via` is in mcp.json, which holds no
  models). Shipped `use` texts: fast "mechanical work (renames, formatting,
  file operations, summarizing given text; no judgment)", work "scoped
  research, code reading, single-area fixes", think "planning, tradeoffs,
  architecture, review".
- **A repo narrows only the guidance.** A repo's dun.json layers (the
  same files as `files` and `rag`) may set `tiers.<name>.use` and
  `default_tier`. A provider, model or effort there is ignored and dun
  doctor names it: a committed file does not pick what a machine pays for.
  It does pick, with `default_tier`, which of the machine's tiers a spawn
  that names none uses.
- **Resolved at engine start.** A change to the tiers in config.json
  applies from the next engine start. The engine sends its resolved tiers
  in the settings event; `/model` shows those, not a fresh read of the
  config.
- **An unavailable tier does not stop spawns.** A tier on a provider that is
  not logged in is said at engine start and in doctor; a spawn on it (or on
  a tier whose client cannot be built) runs on the child default, and the
  tool result leads with "tier fast unavailable: <reason>; ran on <model>".
  The older silent fallback (a model on the session's provider with no
  client) gets the same note.
- **Precedence (standards CFG-3).** Field by field as facets: flag
  (`--tier-fast`/`--tier-work`/`--tier-think`, `[provider/]model`) > env
  (`DUN_TIER_FAST`…) > config. default_tier: `--default-tier` >
  `DUN_DEFAULT_TIER` > the repo's > config's > work. Like `--child-model`,
  the tier flags are not among dund's allowed engine flags.
- **Agent tool.** A `tier` enum param, and one line per tier in the
  description (its `use` and the model it resolves to). A `model` given
  overrides the tier, effort included; the tier's effort applies unless the
  call or `--child-effort` gives one (the role order, "Roles and model
  profiles"). A tier with no model runs on the child default
  (facets.child, `--child-model`, else the session's model). With no tier
  naming a model the param and the lines are left out: the tool is byte for
  byte as before, checked against main's output in
  `harness/testdata/agent_tool_notier.golden.json` (3473 bytes, 3548 since the roles enum; three tiers
  with the shipped texts add 509).
- **Side calls.** `"side_calls": {"<kind>": "<tier>|session"}` in
  config.json. Defaults: suggest, fold, remember and rescue `session`;
  plan_summary, journal, commit, rephrase and rules `fast`; learn
  and repaint `work`. A tier with no model, an unavailable one, or a client
  that cannot be built is the runner the call used before. A tier call
  refused before any reply (context too long, auth, model not found) is
  logged and asked once more on the session's runner. Side calls take the
  tier's model, not its effort: each has its role's (fold and rescue
  `lowest`, the others nothing), clamped to the model it runs on.
- **Window-sized calls default to the session's model.** fold, suggest and
  remember send the session's prompt-cache prefix and its history (fold
  since SessionPrefix; suggest and remember are forks of the turn's
  prefix); rescue sends up to half the window to recover a session that is
  over it. The cache hits only on the model that wrote it, and a smaller
  model's window may not hold the input: a rescue refused there would leave
  the session unable to recover. A `side_calls` entry that puts one of them
  on a tier is warned about at engine start and in doctor (the lost cache).
  Since roles (2026-11-18) such a call goes to the tier only when the tier
  model's profile knows a window that holds the input and the reply's cap;
  otherwise, and when no window is known, it runs on the session's model,
  logged. The retry on the session's runner still covers a refusal. The
  proposal had suggest on fast; that is one `side_calls` line for a user
  whose fast model holds the history. The other side calls are not capped
  to the tier model's window; the retry covers an input too large for it.
- **Shown.** A child a tier picked the model of carries the tier: the
  sub-agent strip (`#2 fast running · low`, the level as sent), its report and the agents pane
  (`fast: model`), the sidecar a resume reads, and `dun ps` (the session's
  label and its tree's rows). `/model` lists the engine's tiers and what each
  resolves to; `dun doctor` lists the tiers, the default, each side call's
  tier and what it runs on, and the warnings. Both also show the role table
  (below).

## Roles and model profiles (USER 2026-11-18)

Which model and thinking level a request got was decided in six places:
`/effort` for rounds, `--child-effort`/facets.child and `tiers.<t>.effort`
for children, the agent call's `effort`, a literal off in `foldOpts` (and
rescue), and agentkit's capability record on the wire. Code:
`internal/harness/roles.go` (resolver), `profile.go`, `effortclamp.go`.

- **Roles.** `main` (the session's rounds), `child:fast|work|think`, and one
  per side-call kind (`SideCallKinds`, the same list as dunconfig's). Each
  resolves to {provider, model, wanted effort} with the source of each
  field (`RoleChoice`; `RoleResolver.Resolve`). Every request path asks it:
  rounds (`sessionOpts` in the prompt builder), spawns (`spawnAgentFor`),
  side calls (`sideRunner`, `roleOpts` for fold and rescue). spawnTier, the
  literal off and the per-path effort defaulting are gone.
- **One order for every role**, field by field: the call's argument > a CLI
  flag or env var > the repo's dun.json (only `use` and `default_tier`, the
  tiers rule) > `$DUN_HOME` (config.json's tiers, facets, side_calls;
  `/effort`'s effort.json, which beats facets.main as before) > the role's
  built-in default. For a child `--child-effort` is the flag layer, so it
  now beats `tiers.<t>.effort` (it did not before); facets.child's effort
  stays under the tier's.
- **Defaults state intent.** main unset (nothing sent; the server decides),
  fast `lowest`, work unset (the child loads the saved `/effort` level, as
  before), think `high`, fold and rescue `lowest`, the other side calls
  unset (their options as built: nothing sent). A tier's default applies
  only when the tier names a model; a tier with no model is the child
  default, effort included. So with no config every request sends what it
  did: `TestRoles_NoConfigSendsAsBefore`.
- **lowest** is the lowest level the model accepts: none on a model that
  can turn thinking off (fold still sends off there, but for the prefix
  request, which sends the session's effort), else agentkit's clamp
  of none, minimal and up, with its reason ("minimal (none not supported:
  reasoning.thinking_only=true …)").
- **Model profile** per provider+model (`ModelProfile`): the effort clamp
  (agentkit's `Client.Effective`, `EffortSupport`), `thinking_only` (the
  record; a model list's `thinking_modes` with no off is recorded so, as
  declared), the window (the harness's for the session's model; the record's
  `limits.context`, else one model-list GET, cached, for another), and tool
  support (`tools.supported` in the record: dun's key, which nothing learns
  yet). The profile decides: a window-sized side call's tier (above); a
  child tier whose model is known to take no tools is the child default,
  with "tier X unavailable: <model> takes no tool calls …; ran on <model>";
  a tier's effort is clamped to the tier's model, not the session's.
- **agentkit v0.35.0's scale** (bumped with this work). `ChatOpts.Effort`
  replaces `ReasoningEffort`/`EnableThinking` and dun's `applyEffort`;
  `effortclamp.go` is the one adapter (default is `EffortUnset`, off is
  none). `/effort` offers default, none, minimal, low, medium, high, xhigh,
  max; off is read as none, so an old effort.json still works. The picker
  marks a level the session's model does not take, with the reason;
  `/status` keeps the saved level and says what is sent. The agent tool's
  effort enum is the full scale plus lowest (+75 bytes on every round:
  3473 to 3548 for the tool with no tiers; the golden changed on purpose).
  `lowest` is taken wherever a level is (flags, facets, tiers, the agent
  call, `/effort`). A value that is no level is said at engine start and in
  doctor; one from `--child-effort`/facets.child is kept, so a spawn that
  would take it is refused, as before roles, not dropped. A resumed child's
  saved off is read as none. The window-derived thinking budget is still
  not sent (as before: the level decides).
- **Tier defaults change configured tiers.** A fast or think tier with a
  model and no effort inherited `/effort` before; it now runs at lowest or
  high. The table's source says `tier default (fast→lowest)`, and the engine
  says it once at start (and doctor): "tier fast (m) has no effort set …".
- **Wire changes from dun's side with no config:** none on a model whose
  record is empty. On a record that says thinking-only, fold, rescue and
  `/effort none` rounds send minimal (agentkit's lowest) from the start
  instead of none then agentkit's rewrite.
- **Wire changes from v0.35** (intended; agentkit, USER): OpenRouter low and
  medium send `reasoning.effort` instead of max_tokens 1024/4096; an
  Anthropic-compatible high sends a 16k thinking budget (dun's high sent no
  thinking there before); llama.cpp none adds `reasoning_budget_tokens: 0`;
  a refused level clamps lower first.
- **One view.** `/model` (the roles window) and `dun doctor` show the
  table: role, model, wanted, sent, reason, sources. The settings event
  carries it in `Settings.Tiers` after the three tier rows (rows with
  `role` set; no parallel field), and the engine sends it again when a
  client learns a fact or translates an effort (`OnCapsChanged`, from
  agentkit's OnLearn and OnTranslate), only when the table changed. The
  sub-agent strip (`#2 fast running · minimal`) and `dun ps` (`#2 fast,
  effort minimal`) show each child's level as sent. Clients render what
  the engine sends.

## Release updates

- **The release key is not in CI (Carl, 2026-12-03).** `release.yml`
  builds and leaves a draft with an unsigned manifest; Carl signs and
  publishes it on his own machine with `make sign-release`
  (`tools/sign-release.sh`), the key read from 1Password at signing time
  (`tools/opsign.sh`, `op read` piped to minisign: never on disk). Before
  signing, `tools/checkrelease` checks the draft against the tag: the
  version, every dun archive's sha256 and size and URL, the tools' entries
  equal to the tag's `release/deps.json`, a `key_next` endorsed; after, the
  signature as a client verifies it. Only the manifest is signed (it names
  every archive by hash), so any machine with gh, op, minisign and go can
  sign: no files move but the draft's download. Chosen over a TOTP-gated
  signing service: with 1Password, a TOTP seed would sit in the same vault
  as the key, and 1Password's own approval is per use already. Every
  signature dun publishes goes through `tools/opsign.sh`, and each kind
  carries its own trusted comment (`dun <version> manifest`, `dun
  registry`), so one cannot pass for another. To sign from a session Carl
  is not at (this desktop, him away), `MINISIGN_VIA=websign` sends the
  request to websign (`~/local/src/iodesystems/websign`, running on the hz
  box, asked over ssh): he opens its page over hz's VPN, 1Password fills the key, his browser signs the
  manifest's BLAKE2b-512 and sends back only the signature. The key is never
  on the desktop; websign holds public keys only.

  Revised the next day (Carl, 2026-12-04): **two commands, and websign is the
  default.** `make stage VERSION=…` builds here (`make dist`) and uploads the
  draft (`tools/stage-release.sh`); `make release VERSION=…` signs through
  websign and publishes. websign is now organised by product: dun's
  `.env.local` holds a proposer token for product `dun` (`websign enroll`;
  `.env.local` is gitignored), the request goes over HTTPS, and websign's home
  page lists it. Approving a proposer takes its one-time code and dun's key;
  dun's key was made in Carl's browser and lives only in 1Password.

  **The key rotation and its bridge.** The old key (2CC27A171DE03D42) exists
  only as the GitHub secret `MINISIGN_SECRET_KEY`, which cannot be read back.
  Installs trust it alone, so the change goes through `key_next`
  (`internal/update/manifest.go`): one bridge release whose manifest is signed
  by the old key and endorses the new one. The old key signs twice more, in
  `.github/workflows/bridge-key.yml`: `step=endorse` signs the new key's line
  (commit its output as `release/key_next.json`, tag, `make stage`), and
  `step=sign` signs that draft's manifest; `make release` sees a signature that
  verifies with the tag's key and publishes without asking websign. Then:
  `release/minisign.pub` becomes the new key, `release/key_next.json` and
  `bridge-key.yml` go, and the secret is deleted. An install that never fetches
  the bridge release cannot follow (it needs a reinstall), so the bridge stays
  "latest" for a while. para signs with the same old key (the entry below): it
  needs its own product in websign and its own bridge.

  Done 2026-12-04: v0.16.0 was the bridge (endorsement: bridge-key.yml run
  47397842485; manifest: run 47402445950). Then `release/minisign.pub` became
  0B8E69E68561D609, `release/key_next.json` and `bridge-key.yml` were removed,
  and the secret was deleted: the old key no longer exists anywhere. Every
  dun signature from here goes through websign. para's releases have no key
  until it gets its own (it cannot be signed with the deleted one).

- **para shares dun's signing key (Carl, 2026-11-10); manifests are bound to
  their product.** `VerifyManifest` (`internal/update/manifest.go`, used by
  `Run` and `Switch`) requires the signature's trusted comment to be exactly
  `dun <version> manifest` (what `make release` signs) and refuses a
  `product` field other than `dun` (absent = dun). It runs before `key_next`
  is returned and before any `State` write, so a para manifest cannot add a
  trusted key or move the replay floor. The registry index keeps its own
  check (`VerifyAny`, comment `dun registry`, unchanged).

- **A source build moves to releases only when asked (Carl, 2026-11-10;
  reverses item 47's "dev/source builds have no download paths at all",
  `git show cb0e5bd:plan/plan.md`).** The manifest URL is in every build
  (`release/key.go`, beside the key that was already there), but a source
  build reads it only on an explicit `/upgrade --channel=release`; it never
  self-updates from releases otherwise. The channel stays a property of the
  binary, not a config key: the installed release identifies itself, so
  plain `/upgrade` follows releases afterwards. The explicit switch may
  install an older version than the running one (a source build is usually
  ahead of the last tag) and shows both; the manifest replay check stays,
  and plain `/upgrade` still refuses a downgrade. The launcher's binary is
  not overwritten (the launcher would rebuild it from source on the next
  start); the release goes to install.sh's `~/.local/bin/dun`, and any `dun`
  that comes first on PATH is named, never deleted. Release → source is
  `make install` in the checkout: dun downloads and builds nothing for it.
  Details: `sessions-and-dund.md`, Release and source channels.
- **Carl: questions don't hold an upgrade; idle actions wait for it
  (2026-11-10).** Questions: a turn waiting on an `ask_user` question waits
  on the person, so it no longer holds a restart (it held for up to
  `upgradeGrace`, then the agent was told to ask again). The stop saves the
  question in the registry; the next dund shows it again and the answer
  arrives as a new `[automatic]` user message, not as the tool result —
  Carl accepted that; the engine that asked is gone, and a message needs no
  engine to keep a call open across the restart. Interrupting it leaves a
  quiet note: an interrupted question starts no turn today either. Idle
  actions: while an upgrade is pending dund starts no
  turn, because each turn is one more thing the restart waits for. The
  scheduler fires nothing (`scheduler.held`); a held entry keeps its `At`,
  so `schedule.json` already carries the hold across the restart, and the
  next dund fires each held entry once (missed loop runs are not replayed,
  as after any downtime). A failed upgrade pokes the scheduler. One
  exception, Carl's choice: an idle session with background jobs or
  sub-agents the upgrade waits for is woken by the wrap-up notice, once per
  pending upgrade, so it can wrap them up (the 2026-10-28 "wakes for it if
  idle" stands for them); a turn would otherwise wait for its jobs or the
  grace period. The wrap-up notice to a running turn and the "did not
  happen" notice are quiet; a session with nothing running is not told.
  Not covered: the engine's own wakes (a
  job finishing, an aside escalating, a tool server's wake) and a peer's
  `dun_msg` with wake; they are not idle actions of dund's. (Covered since
  USER 2026-11-17, next bullet.)
- **Decided (USER, 2026-11-17): automatic launches wait for the new build;
  the resume is written before anything is cut, and continues the cut
  work.** Drain gate: while an upgrade is pending, a message no person
  typed is kept in the registry (`record.Queued`) and sent after the
  restart; the sender gets `ack {queued}` ("dund is upgrading; …"), also
  without a cid, and `dun_start`/`dun_send` return `queued: …`. Automatic is
  said by the sender (no client or source field existed): `User.Auto`, set
  by dun mcp's `dun_start`/`dun_send` only, and a peer's `dun_msg` from
  another session's agent. The TUI, the web and the app are people, also
  typing into a `--worker` session; `dun msg` from a shell is a person
  (`PeerMsg.Human`: the engine's hold lets its wake through). An older dun
  mcp sends no `Auto` and is taken for a person. A message a person types
  starts at once and holds the restart as before. `dun_start` while pending makes the session and
  starts its idle engine (no turn: nothing the upgrade waits for); only
  the first message waits, and a session whose only message is queued is
  kept on load. Engine self-wakes: dund sends `upgrade_hold {on}` to every
  engine (and to each one started while pending; `on:false` when the
  upgrade fails), numbered (`gen`, up at each change; an engine ignores an
  older one, so a start racing a failure cannot stay held). Held, the engine's loop runs no turn of its own — every
  self-wake (job end, peer `dun_msg`, server wake, escalated aside, settle)
  goes through `h.wake` and `Pending`, one place to gate —; it writes the
  waking news into the conversation (`HoldPending`, persisted in the
  transcript) and emits `wake_held`, which dund keeps out of the log and
  turns into a registry wake for the next start. Chosen over "the engine
  queues it in its state": the engine is killed at the restart (adoption
  is icebox i_1m7pe91wn18bq6j9m61cv1), so in-memory state would need a
  second durable store; the transcript already is one, and the next turn
  reads the news where it would have anyway. A person's message and dund's
  waking wrap-up notice (one pass) still start a turn; quiet news (asides,
  `wake:false`) stays in memory and rides the next turn, lost at a restart
  as before. A peer's `dun_msg` to an idle session says "queued". Once
  the stop has begun (`PrepareStop`, state `restarting`), `dun_msg` and
  `dun msg` are refused ("dund is restarting: send … again") — the record
  is written; a `wake_held` that arrives after the record records itself
  and rewrites the registry (`heldAfterStop`). Scheduled entries stay held as before. Durable resume: the
  stop records every working session's resume (and held wakes, cut
  sub-agents) and writes the registry first; a failed write takes the
  flags back, interrupts nothing, and puts the upgrade back to `pending`
  with the error, retried every `upgradeRetry` (5 s); failing for
  `upgradeRecordGiveUp` (2 min), the upgrade fails (the hold ends, the
  queued messages go). Queued messages and sub-agent continues are
  delivered at least once: one whose send fails is kept for the next try,
  and a crash between a delivery and the registry write after it sends it
  again. A SIGTERM cannot be
  refused: the error is logged and dund stops. After the restart each cut
  turn auto-continues: the `[automatic]` message names the tool calls in
  flight (dund now tracks `tool_call`/`tool_result`) and the killed jobs
  with their commands. One continue per cut turn: dund marks the session
  `continued` until a turn ends that the person caused or saw (done, an
  error, their interrupt or stop; not dund's own stop interrupt); a stop or crash that cuts
  it again records `resume_quiet`, and the next start leaves a quiet
  `[dun]` note and wakes nothing (no loop). Sub-agents running at the
  stop are recorded (`record.Agents`) and each gets `agent {action:
  continue}` after the parent's message — restarted from its transcript
  if it came back stopped (`Harness.AgentContinue`), then told to go on —
  and the parent's message and an aside say so. This replaces the
  2026-10-27 "children come back idle, not re-run" for children a restart
  cut; a child idle at the stop still comes back idle. Open `ask_user`
  is unchanged.
- **A build that passes `--check` can still die at start; the previous build
  is kept and restored (2026-11-24).** `serve --check` runs beside the live
  dund, out of its way (no pidfile, no HTTP bind, no registry), so a failure
  it does not see is the one that needs the live dund gone. `installHandover`
  now keeps the service's previous build as `<exe>.prev` before the final
  rename (handover.go). A guard at the top of `serve` (service-managed dunds
  only, after the pidfile is claimed) counts consecutive starts that die
  before serving, in `<home>/dund/failed-starts`; at the second such
  failure it restores `.prev` over the binary, clears the counter, and writes
  `upgrade-refused.txt` beside the binary. `canHandOver` consults the marker,
  so no upgrade is accepted while it is there. The marker and the counter are
  removed once a dund is actually serving (`rollbackClear`, after the
  listener is up), so the refusal ends when a good build serves. Two
  failures, not one: a single failed start after a handover can be the
  manager racing the rename. The counter is per-home (DUN_HOME), not per
  binary: the binary may be the rolled-back build by the time the next start
  reads it. A corrupt binary that dies before reaching `serve` is not caught
  here; only the manager's start limits catch it. (rollback.go,
  rollback_test.go.)

## Sessions, supervision and diagnosis

- **Turn errors are kept beside the session, structured (2026-11-18; aw4
  i_1m7rqbptp6z6f22q6jgff8).** `<session>.errors.jsonl`
  (`internal/harness/turnerrors.go`, written from `turnThenTriggers`, so
  engine, `-p` and children alike): time, session, provider, endpoint host,
  model, error text, HTTP status, the server's body; payload and text at most
  8 KiB, the newest 200 per file; the endpoint's key, Authorization and key
  headers and fields, bearer and `sk-` tokens become `[redacted]`. A
  canceled or held turn is not kept. A sidecar, not a transcript entry: the
  transcript's `error` entry (`turnerror.go`) keeps only the text, and
  reading it back means every transcript. `dun errors [--session <id>]
  [--json] [-n N]` prints them from `$DUN_HOME` with no dund. Limit:
  agentkit v0.37.0 keeps only an SSE error event's `error.message`
  (`llm/client.go` ~2028-2069, then `fmt.Errorf("%s")` in
  `agent/session.go` ~1113); type, code, metadata and the raw event are
  dropped, so a record of one holds the text alone.
- **Engines outlive a dund restart (USER 2026-11-17).** dund starts each
  engine with `--listen <home>/dund/engines` (its own unix socket; stdin
  `/dev/null`, output to `engines/<pid>.log`) and, under systemd, in a
  transient scope of its own; an upgrade's restart (in-place exec and the
  exit-75 handover) detaches from the engines and the next dund dials them
  back (`engines/<pid>.json`, hello, `link_resume{after}`). Before, every
  restart killed every engine four ways: `svc.Close()`, the unit's
  `KillMode=control-group`, SIGPIPE on fd 1, EOF on stdin; so an upgrade had
  to drain or cut work. Turns and self-wakes run on in the gap; the engine
  rings 16 MB of numbered events and replays them, a ring overflow becomes
  `history{reason:"reattach"}`. An adopted engine of an older build moves to
  the new build at its next idle. The drain and resume record stay as the
  fallback when adoption fails (version mismatch, dead socket, wrong
  session). SIGTERM still stops and kills. Wire format, acks, skew:
  `engine-adoption.md`.
- **One representation, not two.** The agentkit entry list is both the model's
  context and the TUI history (`internal/harness/store.go`). A new entry at
  the end is appended as one line; any other change (fold, recap, drop, an
  entry edited in place, Reset) is a full rewrite to a temp file plus rename.
  The rewrite on every append cost ~50 ms per entry at 8000 entries, on the
  engine's input reader (i_1m8ahnbd9c7n63pm19fvmw); the append is ~15 µs.
  The append runs only when the file is known to hold exactly the entries
  before it (`onDisk`, and its size is the one the store last wrote); a
  just-loaded file, a failed write or a file changed by another hand takes
  the rewrite. A crash mid-append can leave one torn last line: load stops
  before it, and the first write after a load is a rewrite, so nothing is
  appended after torn bytes. Neither path fsyncs (`fsutil.WriteAtomic`
  does not): a machine crash may lose the newest entries. Both paths encode
  through one function, so the JSONL is the same bytes either way. Entries
  over 8 KiB go to content-addressed blobs.
- **An EOF must name its engine.** Deliberately closing an engine (session
  switch, `/reconnect`) still yields an EOF from its reader goroutine. A
  supervisor that cannot tell that from a crash restarts the engine you just
  replaced; it broke `/resume` with three restarts and a give-up. `eofMsg`
  carries its `*dunProc`; a stale one is ignored.
- **The TUI supervises its engine, including the first one.** A crash (stdout
  EOF with no `exit` event) respawns against the same session id, skipping the
  history replay and restoring the switches. A first engine that never spawned
  does not stop the UI opening (that is where the error is legible and
  `/reconnect` lives) but must not reattach, or a fresh `dun` would grab an
  unrelated old session. Capped at 3 per 2 minutes (`engineRestartMax`,
  `engineRestartWindow`): a crash loop is reported, not hidden.
- **The TUI is the default mode; long flags are `--long`.** Bare `dun` printed
  usage and exited, making the interactive UI the one mode you had to ask
  for. A headless task (`dun -p "task"`) does not open a UI, so scripts do
  not. `flag.Usage` is overridden because Go prints `-tui`, which reads like
  `-t -u -i`.
- **`-p` is the headless task; `--engine` is the JSON protocol (USER
  2026-11-17).** `dun -p "task"` runs one task and exits: the answer on
  stdout, the work and the diff on stderr (answer.go); with no task and stdin
  not a terminal, stdin is the task, the way other CLI agents read a pipe. The
  line-delimited JSON events that dund, the TUI and the Harbor adapter drive
  moved to `--engine`. Bare words are only subcommands: `dun "fix it"` is
  refused with the `dun -p` spelling, so a typo in a subcommand cannot start a
  paid run. A dund from before the rename still spawns `dun -p` with no task;
  exactly that spawn (argv `-p --workspace …`, `DUN_CHILD=1`, `DUN_DUND=1`,
  stdin a pipe) stays the engine (cli.go `oldDundSpawn`), so an upgrade does
  not turn its sessions into headless runs that read their JSON as a task.
  Remove it one release after the rename.
- **A recorded session is the reproduction.** `DUN_TRACE` records engine events
  with offsets; `--replay` drives the real TUI from them. Built after three
  perf findings in a row had to be inferred from after-the-fact benchmarks.
  Replay compresses idle gaps (`--max-gap`, default 2 s) and keeps bursts
  verbatim, offsets stay absolute so the scheduler stays jitter-proof, and it
  reports what it compressed; silently rewritten time is not evidence.
- **Performance metrics must attribute, not just measure.** An input stall was
  glamour's auto-style: an OSC background query with a 5 s timeout that tmux
  does not answer, rebuilt on every `WindowSizeMsg` inside `Update`. It is now
  resolved once before the loop and skipped in multiplexers
  (`DUN_MD_STYLE`, `DUN_MD_QUERY=1`). It was found only because the slow-frame dump names
  the message type behind the worst frame. Frame stats are always on (a dump
  is written when frames stutter; `/perf` was removed); pprof is opt-in (`DUN_PPROF`).
- **Rendering is paced and cached** (details in `tui-architecture.md`):
  `refresh()` re-wrapped the whole scrollback per streamed token (7.8 ms per
  frame at 200 blocks, ~1 s CPU per 100-token reply, on the goroutine that
  reads the keyboard). Fixed by a per-block wrap cache (invalidated by width
  and open state) and a frame cap (`renderHz`).
- **dun writes nothing into a repo.** Per-project state lives under
  `$DUN_HOME/projects/<id>/`; a repo's own `dun.json`, `.dun/` and
  `dun.local.json` are read, never created (`mcp-and-tools.md`).
- **The divider is a centered line with pane labels (2026-11-17).** One dim
  `─` across the full row, the same glyph whatever has focus, with the panes
  named left-aligned: `─ input ─[messages]─ jobs ───`. The focused name is
  accent, bold and bracketed, so it reads without colour; `jobs` shows only
  while the activity strip has rows. Narrow rows drop names in order: full,
  short (in/msg/jobs), the focused one alone, a plain line below 20 columns;
  the "↓ newest" cue stays at the right end before any name. Names are
  clickable (one function draws them and returns their columns). Pushed
  screens name their panes the same way. This replaces the earlier half-line
  that leaned toward the focused pane (and its ▁/▄/▔/▀ glyphs).
- **`/rules add ./path` at project or global scope names each project's file
  (2026-11-20).** Kept as typed and resolved against the open workspace when
  the rules load, so `/rules add ./AGENTS.local.md --global` reads each
  project's own file; a workspace without it gets a "not found" row. Rows say
  "(each project's)". Without `./`, `~/` and absolute paths stay absolute at
  those scopes, as before; session scope is unchanged. At project scope the
  `./` resolves per worktree or subdirectory that shares the project's
  config, so each reads its own copy.
- **The AGENTS.md guard is removed (2026-11-23).** poly-lsp-mcp's file hook
  (`POLY_LSP_HOOK`, `agents_hook.go`) cancelled a read or edit until the model
  had read the nearest AGENTS.md. It predates rules in the system prompt: it
  blocked the root file the model already had (rules.go loads the root AGENTS.md
  and CLAUDE.md), a read through the shell did not count, and a hook can only
  cancel, not proceed with a note. Agents began to avoid the code server to
  dodge it. Gone with it: the host-hook arming (the guard was the only
  script), `DUN_AGENTS_STATE`, the `agents_read` state and its import from
  `.dun/`. Existing `agents_read` files under `$DUN_HOME/projects/*/` stay on
  disk; only a pruned worktree's overlay dir is removed, as before.
  `host_hooks` is still accepted in a manifest as a deprecated field and
  ignored, because installed and published poly-lsp manifests still carry it.

## The harbor sweep is gated on a proven env (2026-11-25)

- **No sweep subtask is dispatched into an unproven env.** The
  rule a dispatcher reads, for the `examples/harbor` sweep:
  1. `run.sh preflight` (below) has PASSED on the host the sweep will run
     on, since the last change to any of its inputs (harbor build,
     `TASKS` dir, `~/.dun/config.json`);
  2. the sweep's doc names the most recent proof trial — one real
     end-to-end trial through `run.sh` (smallest task, cheapest
     model/effort, `ATTEMPTS=1`) — with its `result.json` (a reward
     present) and agent logs (model requests made) as the evidence.
  A sweep dispatched without both is a dispatch error: it stops, and the
  missing proof is the first thing restored.
- **Preflight is one command, and a failed check names itself.**
  `HARBOR=<venv>/bin/harbor TASKS=<tasks> ./run.sh preflight` checks the
  harbor binary and its version (0.26.0 takes `run --config <jobconfig>`,
  not the retired `-p <tasks-dir>`), the docker daemon, `~/.dun/config.json`
  (url and key present), and the `TASKS` dir (usable: a task with a
  `task.toml`, or a `task.yaml` that `convert_task_yaml.py` converts).
  It exits non-zero and prints each failed check by name. The command
  itself is the sibling subtask's draft under p_1m879sa8f8dtd4rzm7vwna,
  not yet in the tree; the wording of its checks is what this section
  pins.
- **Why: the blocker must be proven before dispatch, not discovered in
  it.** Sprint 21's arm A subtask was invalidated and sessions were burned
  discovering the env was unrunnable (issue i_1m7yw2xpe7c7p1f5b9y4j9
  documents the drift: task.toml v2 vs task.yaml v1, the flag rejected);
  the harness prerequisites (harbor venv path, docker's state,
  `~/.dun/config.json`) live on the aw4 host, outside the repo, and were
  not verifiable from the log. The adaptation of `run.sh` to harbor
  0.26.0 is done (the RFX x_1m87aaybx5hqmjwtktqy99 measured it: `run.sh`
  on base writes a per-task JobConfig YAML and calls `harbor run
  --config`; `convert_task_yaml.py` is present) — what was missing was
  proof the adapted path runs end-to-end, and a check cheap enough to run
  at dispatch time.
- **A converted task keeps the task's limits, and its verifier runs the
  tests (2026-12-07, i_1m929996d235ar31x3z295).** From 01f60cdc
  (2026-11-23) to d49ff536 (2026-12-05) the shim ran `//run-tests.sh` and
  wrote 0.0 without a test run: a reward present was not proof. Results
  from that window are suspect. `convert_task_yaml.py` also dropped
  `max_agent_timeout_sec` / `max_test_timeout_sec`, so harbor ran the
  agent with no timeout (its `[agent] timeout_sec` defaults to none, and
  `--agent-timeout-multiplier` scaled nothing) and the verifier at 600 s.
  It now writes `[agent]` and `[verifier]` `timeout_sec`
  (test_convert_task_yaml.py).
- **Machine-side enforcement is a separate issue.** This section is the
  human-side rule: a dispatcher reads it. The structural "no dispatch
  without proof" gate is i_1m7zc0nq22f0zrs4dkn55y and belongs there, not
  were.
- **Provenance.** RFX x_1m87aaybx5hqmjwtktqy99 is approved; the F16 spec
  row `sp_1m8h7ghz33tqv2ydrrd33z` ("sweep env proven before dispatch") is
  in the tree. This section is the documented rule that row is judged
  against; the `run.sh preflight` subcommand is the sibling subtask's
  deliverable.

## File edits on tool results (USER 2026-11-24)

- **A tool result carries the files it changed, whole texts before and after**
  (`tool_result.edits[]`, docs/event-protocol.md "File edits"), for an ACP
  bridge's `diff` content and any client. The engine reads the files around
  the call (`withEdits`, fileedits.go) rather than the tools reporting them:
  agentkit's file tools and poly-lsp's node_edit answer with text or JSON
  that has no file text, and reading the disk is one rule for both. The model
  is not sent the texts; its result is unchanged.
- **Only tools whose arguments name every file they change.** exec and
  mcpshell's eval (a command or script changes anything), node_refactor and
  node_rename_file (importers across the workspace) are not read: a list of
  edits that misses files would tell an ACP client a wrong story. A
  workspace diff per call would cover them but cost a tree walk per call.
- **Caps: 1 MiB a file, 2 MiB a call, 8 MiB a history replay.** dund keeps
  20,000 events in memory per session; with no cap, a session editing a big
  file would hold every version. A file past a cap, binary, a directory or a
  symlink is named with `skipped` and no texts.
- **Persisted in a sidecar, not the transcript** (`<id>.edits.jsonl`, texts
  over 8 KiB as blobs). The transcript is agentkit's Entry, which has no field
  for it, and what the model reads. Size: one line per editing call, plus one
  blob per file version over 8 KiB (content-addressed, so an edit's old text
  is the previous edit's new text, kept once). `/clear` removes it.

## ACP bridge (USER 2026-11-24)

`dun acp` (`internal/acp`, `docs/acp.md`) lets editors (Zed, JetBrains
Air, Neovim) drive dun over the Agent Client Protocol.

- **A dund client, not an engine mode** (USER). The bridge talks to dund
  over its unix socket as the TUI does and translates; dund keeps owning
  sessions, so an ACP session is an ordinary one that the TUI and web
  follow too, and the rule that clients stay dumb holds: no turn state is
  inferred beyond what a prompt's answer needs.
- **SDK: github.com/coder/acp-go-sdk v0.20.0** (USER: a community Go SDK,
  coder's first). Apache-2.0 (on the notices allow-list, no exception),
  standard library only, ACP protocol version 1 at schema 1.32.0, generated
  from the official schemas, every method behind an interface the build
  checks (`sdk.Agent`, `sdk.AgentLoader`). Maintained by Coder, many
  releases (v0.18 to v0.20 on 2026-11-18): v0.20 broke API on purpose
  (MIGRATION_v0.20.md), so an upgrade is a reviewed change, not a
  renovate merge. Not evaluated further: it fit.
- **In place** (USER). session/new's `cwd` is the workspace and no
  `--worktree` is passed (dun's default is in place): the editor shows the
  files on disk. No dund change was needed.
- **A mid-turn prompt is queued** (USER), and its JSON-RPC answer waits
  for the end of the turn that gave its message to the model (`delivered`,
  or a turn's input), with that turn's stop reason. ACP does not say what a
  second prompt means; answering the earlier prompt at its own turn's end
  and the queued one at the end of the turn that read it is the one rule
  that never answers a prompt before the model has seen it. The SDK
  cancels the earlier prompt's context when the next arrives; the bridge
  ignores prompt contexts and stops a turn only on session/cancel.
- **Questions**: one answer from options is session/request_permission
  (the file-access question is the case it was asked for); a multiple
  choice is the agent's text, answered by the next prompt. ACP's
  permission is one choice from options, and the editor has no other
  question UI.
- **--no-suggest** on ACP sessions: no ACP client shows suggestions, and
  each costs a side call.

## Stop conditions: /until (USER 2026-11-24)

"You're dun when…": `/until` (`internal/harness/until.go`,
`cmd/dun/until.go`) keeps a session starting turns itself until a
condition fires. Carl approved the feature and layered conditions; the
rest below are assumptions he can overturn.

- **A set of conditions, not one mode** (USER). `turns N`, `goal <text>
  [--check "<cmd>"]`, `plan`, any of them at once
  (`/until plan turns 15`, `/until goal "tests pass" --check "make test"
  turns 10`). The run goes on while every target is unmet and stops at the
  first that fires, and says which. goal or plan without turns stops at 20
  turns. `/until off` clears them; bare `/until` shows each condition's
  progress. The name: no command, flag or tool was called until.
- **Safety stops, always** (USER): the person interrupted (a turn, or an
  interrupt between turns while the goal is judged); the turn failed; two
  turns in a row with no progress. Progress: a plan node changed state
  (with plan), or the turn made a tool call (with goal or turns).
- **A question pauses the run, the answer resumes it** (USER 2026-11-24;
  it stopped the run before). While a question to the person is open
  (ask_user, or a file-access question: the permission prompt; both are
  `Config.Ask`, which waits inside the turn), the `until` event says
  `paused` and its line `until: paused (question) · step 3/15`. Whatever
  answers the ask (the TUI, the web client, ACP's request_permission)
  ends the pause: the turn goes on, and the run with it, turn and stall
  counts kept. An interrupt while paused cancels the ask and the turn: the
  run stops (`interrupted`). `/until off` while paused ends the run; the
  question stays open and the turn ends as usual. Paused is in the
  sidecar, and survives the engine (2026-11-24, "Questions survive a
  restart"): the new engine owes the run no turn, asks the question again
  (the run paused all the while), and the answer goes on with the turn and
  the run. The continuation counts as the run's next turn.
- **Engine-owned, persisted** (USER: dund and the engine own semantics,
  clients dumb). The conditions and the run are in `<session>.until.json`
  and in a `until` state event (event-protocol.md) with a one-line summary
  for status bars. A run under way when the engine stops (dund's restart,
  a model switch, a crash; an interrupt with a reason is not the person's)
  is owed its next turn, which the new engine starts at once. A
  `[automatic]` resume message dund sends meanwhile is queued into that
  turn, or is a turn of the run itself. Not tested live: only the sidecar
  round trip is (until_test.go). `/clear` stops a run and, since Carl
  2026-12-09 ("/until conditions clear", below), clears the conditions.
- **A turn is any turn the session runs** while conditions are set: the
  person's message is turn 1 (or the turn running when /until is given).
  The conditions stay after a run stops (USER 2026-11-24), so the next
  message starts a new run (a mode, as the ACP option reads); reversed in
  part by Carl 2026-12-09 ("/until conditions clear", below). They are on
  show at all times: the event's line is set idle too (`until: plan ·
  turns 15`), on the TUI's status line (ready, working, and a parked
  question's line) and in the web client's session header. Messages typed during
  a run are queued and delivered as always; they do not stop it.
- **The next turn is a user-set turn**, started with a `[until]`
  notification that says the turn number, the cap, the goal's last
  verdict and the plan's open nodes. User-set (autoturn.go): not under the
  automatic-turn budget, and ask_user is not refused in it, because the
  person asked for the run.
- **Goal judging** (USER). With `--check`, the command alone decides:
  run in the session's exec backend in a subshell, 10 minutes at most,
  exit 0 is met; a failure's last 2000 bytes of output are the verdict
  the next turn reads. Without it, a side call of kind `until` (its own
  role, tier work like learn, since it judges) gets the goal, the last
  turn's reply (6000 bytes) and its tool-call count, and must answer
  `{"met": bool, "reason": "…"}`; 2048 tokens out, reasoningBudget's share
  for thinking. An answer that does not parse, or a failed call, is not
  met: the run goes on to its cap or stalls.
- **plan stops when no node is ready or under way**: drained (none
  open), empty, or open nodes all blocked or waiting (said as such).
  Archived nodes are not counted.
- **ACP: two options** (USER): `mode` (off/goal/plan/goal+plan) and
  `turn_cap` (off/5/10/20/50, custom category `_turn_cap`); a turn cap with
  mode off is "run N turns". A goal's text is the next prompt's (or the
  running one's). A prompt is answered when its run stops. Details:
  acp.md "Stop conditions".
- **Not done**: no `--max` flag (turns N is the cap; one way to say it);
  the web client shows the event's line in its header, and nothing else of
  the run (no way to set conditions there but the `/until` command); the judge does not see tool results, only the reply and
  the call count.

## Questions survive a restart; in-flight calls are optionally replayable (USER 2026-11-24)

Carl: "we shouldn't lose questions? are they not tool calls that expect a
response?" A question is a tool call waiting for its result. Before, an
engine that stopped while ask_user or the file-access question waited
lost it: the next turn's heal answered the call "INTERRUPTED — the
connection to the model dropped" (wrong, too), dund's planned stops showed
a saved copy and sent the answer as a new `[automatic]` message, and a
model switch or a crash dropped it with no trace.

- **The rule** (Carl): in-flight tool calls are optionally replayable. A
  tool that declares itself replayable survives a restart: its pending
  call is restored and replayed on engine start. A call of any other tool
  that was in flight gets a failed result that says it was cut off by a
  restart and tells the model to try again (`restartedCall`, turn.go;
  before: "the connection to the model dropped"). An unanswered call can
  only be a stop's: agentkit answers every call while the engine runs.
- **Replayable is the tool's** (`Harness.replayable`, replay.go): ask_user,
  and the file tools while they wait on the access question, which runs
  before the call does anything. Replay means the call is dispatched again
  from its arguments, through the whole dispatcher (tool events, guards,
  the lift of queued messages), so it asks again and the answer becomes
  its result as on the first run. exec, MCP tools, the agent tool and the
  rest are not. Candidates not turned on: the pure reads (file_read,
  search, plan_show, session_search) could replay with no question, but
  that starts a turn on engine start with nobody asking for it, and dund
  already wakes a crashed session with a resume message. MCP tools: the
  spec's annotations (`readOnlyHint`, `idempotentHint`) would say which
  are safe, but agentkit's MCP client does not read them (none in v0.40.0),
  so none is replayable.
- **Kept**: a replayable call's question goes in
  `<session>.pending.json` when it opens (ask id, call id, tool, the
  arguments, the question, options, multi, no_custom, recommended, the
  turn's origin) and is removed when it is answered or cancelled. A
  record whose call has a result or is gone (a /clear) is dropped.
- **Stop**: a `stop` while the question is open (dund's restart, a model
  switch: `Restart`, /exit) SUSPENDS it (`ErrSuspended`): the call gets no
  result (the store drops agentkit's), the turn ends (`done` `suspended`,
  no fold, no further round) and the engine exits at once instead of after
  dund's 10 s kill. A kill or a crash leaves the same state with no help.
- **Start**: before anything else in the engine loop (before /until), a
  pending question is replayed (`Harness.Replay`, `replayStep`): a turn
  of the origin the asking turn had, the call dispatched again, the same
  `ask` event (same `ask_id`, `call_id`) to every client. The answer is
  the call's result and the turn goes on: the next round reads it last,
  as after any call, with no new user message and no asks or plan block
  after it ("The person's message ends the prompt"). Not a true mid-turn
  resume (the round's other calls, after the question, were never run and
  get `restartedCall`), but what the model reads is the same.
- **Interrupt** of the asked-again question: its result says the user
  cancelled it (`questionCancelled`; the live ask_user's interrupt says the
  same now), the turn ends interrupted, no model round.
- **A message instead of an answer**: as for any open question (the replay
  is a turn, behind the same gate), a `user` message is queued mid-turn
  and rides the call's result once the question is answered; only an
  `answer` answers it.
- **dund** (internal/dund): an engine that keeps its question
  (`questionPending`: the sidecar, and its call unanswered) is not
  interrupted by a planned stop (an interrupt is the person cancelling),
  no question is saved in the registry, and the next dund starts that
  engine (`reask`) with no crash resume message. A crashed engine dund
  restarts asks again by itself. An older engine keeps the restored path
  (the saved question, the answer as a message).
- **/until**: a run paused on the question stays paused across the
  restart and goes on with the answer (until.go, Stop conditions above).
- **Lost still**: a running exec or background job (killed with the
  engine; the call gets `restartedCall`, the job dund's resume note), a
  sub-agent's question (children have no sidecar; the child is resumed
  with its task), a mount question, and the terminal (non-engine) mode's
  question, which nothing replays.
- Tests: replay_test.go (ask again and continue, cancel, file access,
  other calls fail, /until, stale record), dund reask_test.go,
  cmd/dun askstop_test.go. Live 2026-11-24 (a private dund and `ux llm`):
  engine killed by PID mid-question, and a `switch_model` mid-question:
  each time the same ask id and call id came again, the answer was the
  call's one result, and the turn replied.

## `dun sessions` and /resume share one listing (2026-11-25)

- `internal/sesslist.Collect` builds the rows for `dun sessions [--all] [-n N]
  [--json]` (`dun --sessions` is an alias) and for the TUI /resume picker.
  This workspace sessions come first, then the others, each newest first.
- Status is what the dund session list gives: running, stopped (dund knows
  it, no engine) or saved (file only; all of them when dund is down). That
  list does not say generating, asking or queued; that needs an attach per
  session and is not done.
- Speed: the last request is read from the last 512 KB of a transcript, only
  for the rows returned. Session directories come from the registry
  (`project.SessionDir`), not `harness.RootDir`, which runs a VCS command per
  call. /resume went from about 520 ms (18 rows) to about 75 ms (60 rows, all
  workspaces); `dun sessions --all` takes about 100 ms.
- Not listed: the model (the transcript does not hold it), and legacy
  path-keyed session directories that no registry entry points to.

## Media in tool results (agentkit v0.42.0, 2026-11-25)

- agentkit's `ToolDispatcher` returns `llm.ToolResult{Text, Parts}`. Every
  dun wrapper hands Parts on; a wrapper that adds a line changes Text only
  (`TestWrappersKeepMediaParts`, toolmedia_test.go).
- **A model without vision**: `Session.PrepareToolResult`
  (`Harness.prepareToolResult`, toolmedia.go), not a dispatcher wrapper,
  because the answer is the session's model, not the tool's, and it sees
  every toolset. A model recorded without vision
  (vision.json) gets each image as the vision model's description, the
  describer a user message's image uses; with none, a label says it was
  left out. A model not yet probed gets the image: the probe is a user
  message's (images.go), and a tool result has no retry without the image.
- **Views**: the tool's end event and the history carry a label per media
  part (`[image/png, 412 KiB]`); no event carries the media.
- **The read policy** (mediapolicy.go): agentkit's `files.MediaPolicy`,
  built from the session's `/media` choices and the vision record, and set
  on the toolset before every read (withFiles), so a change applies at the
  next read on every toolset (workspace, session tmp, /file add) and a
  vision probe that records "no vision" mid-session applies too. Images are
  off while the model is recorded without vision and no vision model is
  set; `/media images send` overrides that. Per session, not saved.
- **Scaler**: agentkit's tools (magick, convert, ffmpeg, vipsthumbnail, then
  its stdlib for png, jpeg, gif). A host scaler replaces them all, so dun's
  x/image scaler (adds webp) is the host scaler only when none of those
  tools is pinned or on PATH. `/media scale off` is a host scaler that
  refuses: a file over its cap is not sent, one over the edge only is sent
  as is.
- **Events**: agentkit's `OnMedia` is a quiet UI line (`Config.OnMediaNote`,
  notification kind `media`) and a `media` RoundEvent (outcome, the scaler
  as `tool`, the kind, the sizes).
- **MCP media** (Carl, declined): mcpmgr keeps an MCP image as the text
  `[image: <mime>, N bytes]`. Media reaches the model only through
  agentkit's own tools; PrepareToolResult's describer is for file_read.
- **Storage**: a tool result's media parts are the KindToolResult entry's
  Parts. The session file holds none of their bytes: every entry's image,
  audio, video and PDF parts go to `blobs/<sha256>.<ext>` and a ref
  (storemedia.go), the way a user message's image always did.
- **Old media** (`ShaperPolicy.StubMediaOlderThan = 4`, setMediaStub): a
  part that 4 model rounds have followed is no longer resent; it renders
  as a label naming `media:<hex>`, and file_read on that path reads the
  stored part back (`files.Config.MediaRef` = `Session.MediaRef`) while the
  entry is in context. 4: the model uses a read image in the next few
  rounds (act on it, check, read again); past that, an image is resent on
  every request for nothing. agentkit steps the boundary by LODStep, so the
  prompt prefix stays cacheable.

## Host functions: exec inside eval (DUN_HOST_TOOLS, 2026-11-26)

Removed 2026-11-30 with mcpshell ("mcpshell and eval removed"); kept as
history.

- **What**: `DUN_HOST_TOOLS=exec` moves exec from the tool list into the
  shell's eval as `Host.exec({command, timeout?, stdin?})` (mcpshell
  `--host-functions`, v0.17.0; docs/design.md "Host functions" in
  mcpshell). A script runs a build or a test and keeps going, instead of
  ending the eval for a tool call and starting a new one. Code:
  internal/harness/hostfuncs.go. Off (unset, the default): the tool list,
  the shell's argv and the initialize capabilities are as before.
- **Fixed per session**: read once at start (Config.HostTools), and the
  hosted set decided once, at the first build that lists the shell's eval
  (hostedTools), for the prompt cache. An mcpshell too old for the flag at
  that start (gate `v0.17.0`, the release with host functions, `--limits`, `--commands` and evalRequestId) leaves exec a
  tool for the session. After that a shell that stops or restarts changes
  no tool list or prompt: Host calls fail, as any eval does then.
- **Declared**: under `capabilities.experimental["mcpshell/host"]`, merged
  with roots; the tool's own input schema and a short description (it is in
  eval's description on every request). With `--host-functions`, dun adds
  `--max-limits timeout=20m --limits timeout=10m` unless the shell's args
  set limits: exec waits up to 5 min before it hands a command to a job.
- **One dispatch path**: a call is a tool call `host-<run>-N` (unique across resumes: the edits sidecar is keyed by call id) through the whole
  chain (events, edits, guards, ledger, cap and spill), run by the session
  whose shell call is in flight: the shell is the root's and its sub-agents'
  (a child in its own tree has its own, answered by the child). Calls from
  two sessions' evals at once are refused: mcpshell does not say which eval
  asks. The result is `{output, failed}`; a failed command is a value, a
  call that could not run a JSON-RPC error (eval throws it). exec called as
  a tool is refused, naming Host.exec.
- **Events**: the host call's start and end come between the eval's
  (CallID `host-<run>-N`, Tool `exec`); no history item has that id. The
  per-call notes (toolCur) are a frame per call, so the eval's and the host
  call's results, edits and sub-agent do not mix; a report goes to the
  latest frame of its tool, edits to their call's, and a note that matches
  no open call is dropped unless only one call is open (a host call that
  outlived its eval must not write on the next eval's frame).
- **Queue**: what is buffered during a host call (a job's end, the person's
  message) is not lifted into its result, which a script may drop: it rides
  the eval's.
- **Hostable**: only tools in `hostables` (exec now). agent, recap and eval
  are not: a host call runs inside an eval inside a turn.
- **Not yet**: mcpshell's notifications/cancelled (its timeout, the eval's
  limit) ends the call's ctx only with agentkit v0.43.1; until then a call
  runs on, bounded by exec's own hand-off to a job.
- **Eval addendum**: with exec hosted, eval's addendum (toolDocs["eval"])
  is replaced whole by hostEvalAddendum (hostfuncs.go): two Host.exec
  chaining examples first, `{output, failed}`, the job hand-off, content
  through vars and files through the write tool (measured on Qwen 27B:
  plain JSON content 92% byte-exact, vars 85%, JS string literals 68%).
  It does not repeat mcpshell's own description (double-escaping, vars,
  raw strings), which the model reads beside it. Default text pinned by
  sha256 (TestHostEvalDocs).
- **Declared commands** (`DUN_SHELL_COMMANDS=<file.json>`, mcpshell
  `--commands`): read once at start and passed inline as compact JSON, so
  the set is fixed for the session; passed only with host functions on.
  eval calls them as `ns.method({…})` with typed arguments and no shell;
  mcpshell lists the namespaces in eval's description. They run inside
  mcpshell, outside dun's exec: no dun tool events, edits, guards or
  ledger, no Docker or worktree isolation of dun's (the process runs where
  mcpshell runs). For sandboxed runs only (the Harbor container);
  examples/harbor/commands.json is the starter set.

## Lean read and write by outline (USER 2026-11-27)

- **What** (Carl: "I like read outline. As long as it summarizes large
  items (34 direct children), and collapses single child items and has some
  pretuned that can be overridden in .dun/read_tree_rules.json"): lean's
  read takes `outline` and `node`, write takes `node`. docs/outline.md is the
  design; internal/outline has no dun imports.
- **Choices**: pure Go parsers only (dun is a static binary: no cgo
  tree-sitter); go/ast for Go, go.yaml.in/yaml/v3, x/net/html, encoding/xml
  (already in the module graph, now direct); hand scanners for Markdown,
  JSON (byte offsets), TOML, Python and JS/TS (heuristic). Ids are full
  paths on every line (copyable, no assembly) and a unique suffix finds a
  node. A node read is the ranged file_read of its lines, so caps, checks
  and format are the usual. A node write is a whole write, so the plan
  check and the edits record need nothing new. The rules file is read,
  never written. Outline is lean only; default file_read is unchanged.

## Lean mode (USER 2026-11-27)

- **What** (Carl: "It's a go", one integrated lean run; aw4
  i_1m8f8y9z8bb1yrbabtpevh): a per-session mode, off by default, with three
  tools (bash, read, write), the plan as a Markdown file, and plan and
  sub-agent operations as `dunctl plan|agent|ask` through bash over a control
  socket. The spec's decisions are Carl's; docs/lean.md is the whole design.
  Code: internal/harness/lean*.go, internal/planfile, internal/ctl,
  cmd/dun/cmd.go.
- **The plan's store is <session>.plan.json; the file is the view** (agreed
  with agentkit, 2026-11-27): the form and its rules are agentkit
  taskgraph's (v0.44.1); a text is validated against the stored graph and
  merged by id (ClosedAt, ClosedBy, Meta kept). internal/planfile is the dun
  layer: the header comment, `rules:` in Meta, the merge, the wording. A
  child's step shows `owner: child N`.
- **Fixed per session** for the prompt cache: `--lean` / `DUN_LEAN`, kept in
  the session's meta; a change on a session with history is refused. Off,
  the tool list, the prompt (pinned by sha256 against host-functions 9c48957),
  the servers and exec's env are unchanged (TestLean_OffUnchanged).
- **Choices where the spec was silent** (the simplest thing; each is
  catchable here):
  - No tool server starts in a lean session (withoutDirServers): "nothing
    else" in the tool list, and a server with no tool listed only costs its
    start. mcpshell's args are moot in lean.
  - The lean prompt replaces the default whole: no thinking titles, identity
    line, slot note, turn-limit line, branch line or recap line. Kept: the
    bash start-dir rule, the clip line (naming read), the non-interactive
    line, SystemNote, and the rules block for the root.
  - No asks ledger and no plan nudges in lean (both name tools it lacks).
  - bash keeps exec's `stdin` flag: `N.in` exists only for a command started
    with `stdin:true` (a FIFO renamed to N.in when the job is numbered); the
    rest get /dev/null, as by default, so a command that reads stdin does not
    hang. `N.out` holds stdout and stderr together; there is no `N.err` (the
    backends capture one combined pipe; splitting it is a backend change,
    not done).
  - write: `{path, content}` replaces with overwrite (no read-first refusal);
    `{path, old, new}` is file_edit (agentkit names the match count);
    `{path, section, content}` matches a step id or a heading's slug and keeps
    the heading unless content starts with one. A write to the plan file is
    validated and saved by dun, not by the file tools.
  - `dunctl plan` operations write the file from the store in the canonical
    form: a hand-formatted step is normalized by the next one. A kept hand
    edit stays as written until then.
  - The plan file is checked after every tool call (a bash edit, a job, a
    child's bash) and as each turn begins; a valid change is taken, an
    invalid one put back with the problems in that result or the turn's aside.
  - `dunctl agent tell N` and `stop N` address the child by its step id, as
    `run --step N` does. `run` marks a todo step `[>]` (its needs must be
    done); one child per step. Stopping a child leaves the step as it is.
  - The child's report is its final message (no separate report method);
    `dunctl ask` is the child's only socket call.
  - Effort: low/medium/high map to the model's levels of those names, then
    the clamp; the step-up climbs minimal … max, the clamp is the ceiling.
    The root's step is its first `[>]` step with no child working it.
  - Rules: the lean root keeps the rules as configured
    (DUN_WORKSPACE_RULES, DUN_USER_RULES); a lean child has both off unless
    its step says `rules: workspace` (then the workspace's only).
  - The socket exists only in lean (the off invariant). An in-memory session
    puts it in a temp dir of its own. A call to one of dun's own tool names
    (exec, file_edit) is refused.
  - Exit codes of the commands: 0 done, 1 refused or failed, 2 usage.
- **The plan file is in DUN_HOME, not the repo** (Carl, 2026-11-27; first
  `.dun/plans/<session>.md`, the spec's path): `<session>.plan/` beside the
  session file holds plan.md (`$DUN_PLAN`), preamble.md and the reports;
  the store stays `<session>.plan.json` beside it, where the default mode
  keeps it. Under --docker the plan dir is mounted read-write at its own
  path (the isolation tmp is read-only). No migration: lean was not
  released.
- **Control socket protocol** for later clients (mcpx, Carl 2026-11-27):
  generic envelope, namespaced methods, internal/ctl imports nothing of
  dun's (docs/lean.md "Control socket").
- **A step's report back** (Carl, 2026-11-27): `--report` on `dunctl plan add`
  (the step's `report:`), `Report back:` ending the child's brief (a default
  when the step names none), the child's whole final message saved to
  `<session>.plan/<N>.report.md` and named by the step's `result:`, a
  short form plus the path in the parent's notice. report and result are
  taskgraph's Node.Report/Node.Result (agentkit v0.44.2). A later run on the same step overwrites the
  report. The parent still closes the step.
- **Plan auto-advance; effort follows the step** (Carl, 2026-11-27): when the
  parent has no `[>]` step, dun gives it the next ready one (plan order, not
  a child's) with a one-time notice that recommends a hand-off for a low or
  medium step; the model's `dunctl plan start` wins and dun never moves a step
  the model started. Effort is saved on assign and restored on hand-off or
  end. Choices: the trigger is every plan change (not a list of events),
  since "the parent has no step" is the condition; a saved `/effort` level is
  the session's level, not "the person's /effort" (only one set in this
  session overrides step effort); no step means the session's level (the
  pilot's 104k of 228k tokens came from those rounds; the level is an eval
  arm's setting). `dunctl plan close` of a todo step starts it first. Off:
  DUN_PLAN_ADVANCE=0. docs/lean.md "Auto-advance".
- **`dunctl agent ls`, `dunctl bash ls|kill|monitor`** (Carl, 2026-11-27): the
  jobs tool's management as CLI verbs, the caller's own jobs only; monitor
  mirrors every_secs, every_bytes and mute (no new monitor features). kill
  detaches the caller's exec from workEnded so its own bash is not handed
  off by the end it caused. Still no `N.err` (one combined pipe per backend).

## Nudge registry (Carl 2026-11-27)

- **What** (aw4 i_1m8fkjjp1e66t10r5x499v): one table of every cue and
  notice dun injects (internal/harness/nudges.go), one `nudges` key in
  `$DUN_HOME/config.json`, `dun nudges [--json] [--lean]`, and an engine
  `nudge` event per firing. docs/nudges.md is the table and the config.
- **Index, not text store**: each nudge's text stays next to its trigger.
  Moving it would put the wording far from the condition that makes it
  true (the plan stall text names open nodes the trigger computed), and
  the registry would hold format strings with call-site arguments.
- **Cues vs notices**: a cue (advice on a signal) has on/off and knobs; a
  notice (a job ended, the tools changed, a fold dropped what ran) is
  listed as fixed: turning one off would leave the model without a fact
  it acts on.
- **Precedence**: on: fixed > lean preset > flag > env > file > default;
  a knob: flag (or /context config) > env > file > default. The flags and
  env vars from before the registry keep their meaning, 0 = off included.
  The lean preset sits above the flags because leanConfig overwrote them
  before (lean's plan nudges were off whatever the flags said).
- **Resolved at each check**, not once at Start: an env var is read where
  it was read before, so a test or a process that sets one sees no change.
- **Defaults unchanged**: the constants became knobs with the same values;
  with no config the behavior and the system prompt are byte-identical
  (the prompt sha tests). config.json's nudges never make the file
  unreadable: a bad value is kept aside and `dun nudges` names it.
- **Lean**: a preset over the registry (`nudges`): asks line and plan
  nudges off, as before. The recap cues stay on in lean (Carl: "Recap
  cues should be handlable by a dun recap command similar to the agent and
  plan") and name `dunctl recap` there (docs/lean.md "Recap"); its fold is
  applied as the bash call that ran it returns, so that call's result is
  in the folded session (Carl, same day).
- **Not knobs**: exec-clip's 20000 (quoted in two system prompts),
  the whole-read room share (quoted in the cue's words), the loop guard's
  quoted-result length (a format detail), the surfacing floors (a ranker's
  tuning, /rag's switches), the server wake rate limits.

## dunctl: the model-facing CLI (Carl 2026-11-27)

- **What**: lean's commands (`plan`, `agent`, `bash`, `ask`, `recap`) are
  `dunctl …`, not `dun …`. Carl: the model-facing CLI must not share the
  root `dun` command; "dunctl … tuned to this". One binary, multi-call:
  dun run with argv[0]'s base name `dunctl` is those commands only
  (cmd/dun/cmd.go). The root `dun` has none of them; lean was
  unreleased, so no aliases.
- **PATH**: bash's PATH on the host begins with `<isoTmp>/bin`, which holds
  only a `dunctl` link to the running binary; in a container the static
  binary is mounted read-only as `/usr/local/bin/dunctl`. `dun` itself is
  not put on the model's PATH: the model has no reason to start a session,
  change config or run `dun nudges`. Harbor (examples/harbor/dun_agent.py)
  runs dun by absolute path and, with DUN_LEAN, puts a dir with only
  `dunctl` on PATH in place of dun's upload dir.
- **Schema-backed table**: each verb's params are a JSON Schema
  (`ctl.Verb.Params`: names, types, required, descriptions; marshals as an
  object schema), and the parser, `dunctl --help` and each `--help` are
  made from it. The mcpx path: an MCP front end serves the same table as
  tools (name from group and verb, inputSchema from Params, the call is the
  socket's method). Not built now: the CLI is the one front end.
- **Types**: every param is a string or a list of strings, as the handlers
  read them (a step number is a string); the schema says what is sent,
  not a type the handler does not take.

## Lean interactive prompt: no approach confirmation (USER 2026-11-27)

- Carl: "We don't need to confirm with the user, frequently we only want to
  confirm things with external implications, obvious paths, plans, and
  options should not be risen for confirmation. If a plan has an obvious
  direction, just start." The interactive lean flow is research, plan,
  execute, as non-interactive, plus one rule: ask only before external
  effects or when no option is clearly better (`flowAsk`, profiles.go).
- Carl, same day: "presenting options should have pros/cons/risks/confidence
  if there's no clear recommendation." Added to `flowAsk`.

## Default profile (Carl 2026-11-28)

- **What**: sessions run under a named profile, fixed at start. `default` is
  lean mode (docs/lean.md); `legacy` was the old mode, reachable by
  `--profile legacy` or `DUN_LEAN=0` until it was removed ("Legacy profile
  removed", 2026-11-30; "The legacy profile is removed", 2026-12-09: the
  mechanism is kept with `default` alone).
  `--profile lean`, `--lean` and `DUN_LEAN=1` alias `default`. Precedence:
  `--profile`, `--lean`, `DUN_PROFILE`, `DUN_LEAN`, default. `NudgeSrcLean`
  became `NudgeSrcProfile` ("profile").
- **Why**: overnight 2026-11-28, qab-L5 (lean) vs qab-A2x (old mode), 6
  tasks x 4: 10/24 vs 7/24 passes (p=0.55, not significant); cost per pass
  $0.061 vs $0.120 at GLM prices; harness-caused call failures 1.4% vs 3.7%.
  Cheaper and no worse; the pass difference is within noise.
- **Untested**: interactive use. The default is lean there too because the
  old mode is going away, not because interactive lean was measured.
  A session started before this keeps its mode (meta).
- **Harbor**: the adapter passed `DUN_PROFILE=legacy` when no profile was
  set, so A2-style arms reproduced (until 2026-11-30).

## Plan hand-off and conductor mode (Carl 2026-11-28)

- **What**: a plan written outside dun is imported into a lean session
  (`dun --plan`, `dunctl plan import`, control `plan-import`) and its
  result written as JSON beside it. Conductor mode gives every ready step
  to a sub-agent and makes the main session the joiner (close or reopen,
  2 reopens then blocked). docs/plan-format.md.
- **Why**: an outside planner (a Claude Code session) plans, dun executes;
  and fixed seed plans let an eval measure sub-agent execution alone
  (per-step tokens, rounds, rereads, reopens).
- **Choices where the ask was silent**:
  - The format is leanplan's. Added: `risks`, `files`, `provides` as dun
    fields in `Node.Meta` (no agentkit change), and "the first backticked
    span of done when is the command dun runs". Prose done whens are not
    run: the joiner judges them.
  - The result path strips the plan's extension (`seed.md` →
    `seed.result.json`).
  - dun runs the check in the join (a one-off host command, never the
    persistent shell the model may be using; 2 min cap) and reports it; it
    never closes a step itself, as before.
  - A reopen starts a new child (attempt N+1) with the reason and the
    previous report, not a tell to the old one: each attempt is one run to
    measure. Reopen works without conduct too, for a step a child ran.
  - `DUN_CONDUCT_MAX` above 1 was refused while the isolation is `shared`
    (until "One level of sub-agents; limits with defaults": now steps with
    disjoint `files:` run at once); `worktree` and `copy` are refused until
    their merge is built (phase 2).
  - The structured report is a fenced JSON block the brief asks for; the
    files a child wrote with `write` are added to it.
  - The step records live in the process (not the plan store): a resume
    loses the runs before it.
  - `--profile`, `--plan` and `--conduct` added to dund's allowed engine
    flags (`--profile` was missing: a TUI's `--profile` through dund was
    refused).

## One level of sub-agents; limits with defaults (Carl 2026-11-28)

- **Depth: one level, always.** Carl: "more than one level is the
  description of work, not parallel execution." A child that wants to split
  its work proposes the steps in its result; the root adds and runs them.
  Enforced at every spawn (`spawnAgentFor`, the lean run, the legacy agent
  call, the socket's parent verbs), not only by the child's tool set, so a
  new path cannot forget it. The refusal says what to do instead.
- **Parallelism has a default the user can raise and revert.** `agents.max`
  2 for every spawn path; `jobs.max` 8 background jobs per session;
  `agents.notice_chars` 4000 per parent turn; `agents.budget` 0 (off).
  They are registry entries (kind `limit`), so config.json, env vars and
  `dun nudges set|reset` reach them; `/limits` changes one for the session
  and `default` reverts.
- **Queue, not refuse, over agents.max.** A refusal makes the model retry
  or poll; a queue keeps the order it asked for and the start arrives as a
  notice. Live = running or starting; an idle child holds no slot (it costs
  nothing until told). A tell to an idle child is not held: it is the
  parent continuing work it already started.
- **conduct.max is clamped to agents.max**, not replaced: the conductor's
  own knob stays for eval arms; the conductor fills free slots and never
  queues.
- **Shared-tree parallelism by declared files** (Carl, same day: "We should
  be allowed to run more than one even if we don't have isolation … as soon
  as the stubs exist, both can be worked on"; "Out of file reads are ok").
  The refusal of conduct.max > 1 in a shared tree is gone. `files:` is a
  step's write set; steps whose write sets do not overlap run at once, the
  rest are serialized; no `files:` means it writes anywhere, so it runs
  alone. Reads are never checked. A write outside `files:` into another busy
  step's `files:` is a deviation for both (the join's notice, the other
  run's record, a tell to the other child). A manual `agent run` on an
  overlapping step is warned, not refused: the person or the model chose it.
  conduct.max stays 1 by default: the measured arms ran 1, and a parallel
  default changes what an eval measures; raise it per run.
- **jobs.max holds in the foreground, does not refuse.** At the hand-off
  the command has already run for its wait; refusing would kill that work.
  Holding costs the turn's time, not its tokens, and an interrupt ends it.
- **Notice budget folds, keeps order, loses nothing.** The reports are
  saved (result files, `agent({id})`); the fold line names the children.
  The turn's first report always goes through, so one long join is never
  folded away.
- **Not built**: the TUI status line "agents r/M". The activity strip lists
  running agents already; a count against the limit needs the limit in an
  engine event and a place in the status rows: a design call.

## A cap on held sub-agents (2026-12-08; aw4 i_1m5r9bwxp05dkq9z3tcjhr)

- **The gap.** `agents.max` counted running and starting children only. An
  idle (finished) child holds its harness until it is dismissed, and
  closing or dropping a step forgot its child without dismissing it, so a
  plan of N steps left N idle children that no `dunctl` verb could name
  (they are addressed by step). The queue had no bound either. The promise
  (sp_1m7j2ax5230bk99npxr3b5: "a session at its cap refuses further spawns
  and reports the cap on the refusal") was false.
- **Decided: two bounds from the one knob.** No new setting.
  - `agents.max` children *run* at once; over it a spawn is queued, as
    before ("Queue, not refuse, over agents.max" stands: it is Carl's call
    and the queue keeps the order asked for).
  - A session *holds* at most `2 × agents.max` children: running, starting,
    idle and queued. A spawn at it is refused, not queued, and the refusal
    names the count, the limit and the ways out (close or drop a finished
    step, `dunctl agent stop N`, or `/limits agents <n>`). Why 2×: at the
    default 2 a model can still queue as many spawns as run, and hold as
    many finished children for review as run; past that a queue only grows
    and an idle child only costs. One knob means `/limits agents 4` raises
    both, which is what someone who wants more parallelism means.
  - Closing or dropping a step dismisses its child (`stepRelease`) and
    takes a queued spawn for it out of the queue. Without that the held cap
    would fill with unnameable children and refuse forever. A dismissal keeps
    the transcript and a worktree that holds work (`isolation.release`); a
    stopped child of a resumed session holds no harness and is not counted.
- **Every path.** The gate (`spawnGated`) checks the held bound;
  `spawnAgentFor` checks resident children against the same bound, so a
  future path that skips the gate cannot hold children without one. Today
  `agentStart`, under the gate, is `spawnAgentFor`'s only caller: the
  legacy agent tool and plan-node spawn no longer exist, so the issue's
  "the legacy paths may not honour agents.max" has nothing left to fix.
  The conductor dispatches only when `agentSlotFree`, which now also needs
  a held place, so it waits rather than raising a refusal notice each tick.
- **Not done:** the promise's wording for the running bound still says
  "refuses"; the code queues. Amending the spec to say "queues over
  agents.max, refuses at twice it" is Carl's.

## Lean per-server MCP mode (Carl 2026-11-30; aw4 i_1m8qd8bnp4rj3a7acxwx5v)

- **Carl**: "Let's go B" — in lean, a per-server mode: scripted (mcpx only)
  or direct (tools also in the model's list). His lifecycle model: "turning
  on global should be one connection, regardless of mode, instance selection
  only allows selecting enabled instance), and then project and session
  would turn on/off their own connections". Why: "a lot of churn as a user
  cycles through modes". User guide: `docs/lean.md`; lifecycle:
  `docs/mcp-and-tools.md` "Lean: switches own connections".
- **D1 (superseded)**: mode in a field of its own, apart from `via`
  (`lean_mode`, built then removed). Now `via` is the lean mode (shell or
  unset = scripted, direct = direct) since the legacy profile is retired;
  `default_via` is not read in lean.
- **D3**: instance validity follows the enabling scope. On at global:
  shared (default), session, agent. On at project, session or run flag:
  session (default), agent; shared is refused.
- **D4**: built-ins may be direct.
- **D6**: unset global is off in lean; a one-time migration
  (`lean_migrated`) turns on, at global, the servers that were on only for
  being scripted.
- **Effects**: a mode change is 0 stops, 0 starts; an instance change is a
  stop and a start; the model gets one "Your tools changed" notice.
- **D2**: a mode change reaches the model at the next turn boundary with
  one "Your tools changed" notice; the control states the cost (the tool
  list changes, the prompt cache resets).
- **D5**: editor (ACP) servers default to scripted, like every server.

## mcpx (Carl 2026-11-27)

- **What**: MCP servers' tools are reached from bash, Python and JS, made
  from each server's tool list by one schema pipeline. User guide:
  `docs/mcpx.md`; wire protocol: `docs/mcpx-protocol.md`.
- **Lean**: the servers' tools are not in the model's tool list; the prompt
  lists servers only (one line each), so the tool list stays short.
- **Not a host boundary**: a model's command runs as the person's uid;
  only Docker isolates. A session's commands never fall through to dund's
  socket.

## Legacy profile removed (Carl 2026-11-30)

- **What**: the legacy profile is gone from selection. `--profile legacy`,
  `--lean=false`, `DUN_PROFILE=legacy`, `DUN_LEAN=0` (`false`, `off`, `no`),
  `dun nudges --legacy` and dund's `--profile legacy` are refused: "the
  legacy profile was removed (2026-11-30); dun has one mode: drop the flag"
  (`harness.ErrLegacyRemoved`). `--profile default|lean`, `--lean`,
  `DUN_LEAN=1` stay as no-ops. A session whose meta says legacy always
  resumes in lean (`DUN_RESUME_DEFAULT` is gone); `SessionMeta.Lean` and
  `FromLegacy` stay read-only. The legacy code paths were deleted after
  (retire-delete; then "mcpshell and eval removed" below).
- **Why**: Carl: "I think we can drop out legacy now." On the notice
  period (D3): "drop": the spellings are an error now, no deprecation
  window. The measurement is in "Default profile" above.
- **Harbor**: the adapter no longer defaults `DUN_PROFILE=legacy`. A
  baseline arm is a pinned old binary (`DUN_HARBOR_BIN`).

## mcpshell and eval removed (Carl 2026-11-30)

- **What**: the `eval` tool and mcpshell are gone. The `shell` built-in
  server (`mcpserver.ServerShell`), hosting servers inside it (`--mcp
  shell-mcp.json`, `Spec.Shell`, hosted state, shell shares, auth_cmd
  logins), its file roots (`shellroots.go`), host functions
  (`hostfuncs.go`, `DUN_HOST_TOOLS`, `DUN_SHELL_COMMANDS`), the overflow
  read dir, `dun`'s eval vars, the eval tool docs, round stats' scripted
  savings, and mcpshell's pin (`release/supported.go`, `release/deps.json`,
  the site registry entry, doctor, Dockerfile, pinned-tools.sh).
- **Why**: the legacy profile was the only user of eval and of scripted
  servers hosted in the shell; lean reaches every server through mcpx and
  connects to it itself. aw4 i_1m8hhkk0t0t41sdseejrm7.
- **`via` keeps its stored value.** `ViaShell` is now `ViaScripted`, and
  its value is still `"shell"`: existing mcp.json, dun.json and session
  sidecars load as scripted, and an older dun reads what this one writes
  (`TestResolve_ViaShellLoadsAsScripted`). `"scripted"` and `"standalone"`
  are read as synonyms; `/mcp mode` takes `direct|scripted|unset`.
- **`/mcp default` removed.** Lean never read `default_via` (unset is
  scripted). Honouring it would turn every server of a user who once set
  `/mcp default standalone` direct, which is not what lean showed them. The
  field stays only for the one-time lean migration (`MigrateGlobalOn`).
- **Kept for old sessions**: the renderers of an `eval` call in history
  (TUI `evalrender.go`, ACP tool kinds, the web registry) and
  `modelToolName`; a session with eval calls loads and renders.
  `procps` still names an orphaned mcpshell process an older dun left.
  `dun oauth token` stays (it prints a bearer for any program; mcpshell
  ran it as `auth_cmd`).
- **Harbor**: a baseline arm with an older dun needs mcpshell in the bin dir
  (`make -C examples/harbor bin MCPSHELL_VERSION=v0.17.0`); the adapter
  uploads and points at it only when it is there.

## Skill extraction (Carl 2026-11-30)

- **What**: dun drafts a skill (SKILL.md: name, description, when to use,
  steps) from a resolved fail streak (`skills.extract: churn`) or a plan
  step closed done (`task`), once the plan verifies; the person approves or
  rejects each draft (`/skill drafts|approve|reject`). The model can only
  list drafts (`dunctl skill drafts`): approval is the person's act, never
  the model's own (2026-12-01). Design:
  `docs/lean.md` "Skill extraction".
- **Why**: Carl: "configurable - either it's post churn, or post task - we
  need stats on how much tokens/spend is on skill extraction, and how often
  it happens." Decisions (2026-12-01): default off; when on, post-churn is
  the recommended setting.
- **Stats are first-class**: every extraction is counted by outcome with
  its tokens and reported cost (the usage event's `skills`, `/usage`) and
  is a `skill_extract` line in the stats ledger, so the month's rate and
  spend are read back without a model call (`dun usage --repairs`).
- **Drafts, not skills**: a draft is outside every skill root until the
  user approves it, so a task-specific draft that slips past the checks
  costs nothing until a person reads it. Drafts sit in the project's state
  dir, not the repo (dun never creates `.dun`; an approve, the person's
  command, does).
- **Cheap**: the `learn` side call defaults to the fast tier (was work,
  for the removed learning phase); at most 3 calls a session.

## plan go: the one way a plan starts sub-agents (Carl 2026-12-01)

- **What**: `dunctl plan go [--dry]` gives every eligible step (an effort,
  ready, no child; or the step dun just gave the parent and it has not
  worked) to a sub-agent through the agent run path, up to agents.max, and
  lists the rest with why. A notice after a plan change names new eligible
  todo steps, once. Design: docs/lean.md "Plan go".
- **Why**: lean agents wrote `owner:` and `effort:` on steps and waited for
  a sub-agent that nothing started (auto-dispatch is conduct only), and the
  prompt named both the file and `dunctl plan add` as the way to plan. The
  prompt now says one rule: edit the file to add, change, start or block;
  close, drop, reopen by verb; go or agent run to start sub-agents.
- **Owner is dun's**: it records which child works a step, so dun can
  tell, stop and join that child; a model-written owner would claim a child
  that does not exist. A file edit may not write `owner: child N`.
- **Effort is the delegate signal**: a step with none has no tier, so go
  leaves it to the parent. go never queues: it starts what has a slot now
  and says what is left, as the conductor does.

## plan go: DAG order, files: overlap is a note (USER 2026-12-01)

- **What**: `plan go` starts every eligible step (needs done) up to
  agents.max; overlapping `files:` print a note and do not block. A plan
  with no `needs:`/`files:` starts one child and says to raise the limit.
  `dunctl plan set-agent-max [n]` sets/shows the session's agents.max (the
  `/limits agents` override). Conduct is unchanged (own rule, own code).
- **Why**: model-written plans rarely carry `files:`, so the shared-tree
  rule ran one child per go. Without ordering information, one child is the
  safe default; the user raises it knowingly.

## Tiers low, medium, high; the effort scale (USER 2026-12-01)

- **What**: the tiers fast, work and think are named low, medium and high.
  Effort is one scale, N.F from 1.0 to 3.9: N the tier, F the thinking
  level on its model, `.0` its lowest level and `.9` its highest, spread
  over the levels the model takes. Words are named points: lowest 1.0,
  highest 3.9, low 1.5, medium 2.5, high 3.5, `<tier>-low|-medium|-high`
  N.0, N.5, N.9. A bare 1/2/3, or no effort (the default tier), is the
  tier at its default effort. `/model` has a row per tier (main, high,
  medium, low, then the retrieval roles) that edits its provider, model
  (enter) and default effort (e); the child row is gone. Code:
  `internal/dunconfig/tiers.go`, `internal/planfile/effort.go`,
  `internal/harness/effortscale.go`, `tier.go`, `effortctl.go`,
  `internal/tui/roles.go`. Design: docs/lean.md "Which model a step's
  child runs on".
- **Why**: the step's effort words and the tier names said the same thing
  twice (low → fast); one name per tier, and one number that also sets how
  hard the tier's model thinks, without naming a provider's level.
- **The scale is the only effort language** of a step, `dunctl plan add`,
  `dunctl agent run --effort`, plan go and conduct. A provider level word
  (none, minimal, xhigh, max) is refused there with the scale's words; low,
  medium, high and lowest are scale points, no longer raw levels (the
  words collide; the scale wins). Provider levels stay internal: the
  ladder, the clamp, logs, doctor. facets.child's effort and
  `--child-effort` are unchanged; the session's `/effort`, facets.main's
  effort and the ACP thinking option took the scale the same day (next
  entry).
- **A tier's default effort is the decimal alone**, a string: `"effort":
  ".5"` (`"0.5"` read as it). A provider word there is legacy: the config
  load writes it as a decimal (lowest/none/minimal/low .0, medium .3, high
  .5, xhigh .7, max .9: its place on low, medium, high, xhigh), so the
  next save writes the decimal. `/model` `e` cycles .0, .3, .5, .7, .9,
  unset, and shows the level beside it (`.7 (xhigh)`, from the model's
  stored record). With no effort set, a tier's built-in default applies,
  with or without a model (low the model's lowest, high `high`, medium the
  saved /effort level), below the child default's own effort.
- **The decimal's mapping**: the ladder is the levels agentkit's clamp
  passes as asked. Until the record knows a refused level, only low,
  medium, high, xhigh and the levels it has seen served count: a guess
  never asks max. A model with no client that clamps: low, medium, high,
  xhigh. Ten decimals in one run per level, the end runs no shorter than
  the inner (four levels: .0-.2, .3-.4, .5-.6, .7-.9). A refused level is
  resent one lower by agentkit and narrows the ladder. No per-provider
  table in dun.
- **The parent's own step** has no tier: low, medium and high keep the
  2026-11-28 rule (lowest, middle, highest of the model's ladder once a
  refusal is known, else the level of that name); another point is cut
  over the whole scale (30 points) on the session model's ladder; a bare
  integer leaves the session's level. Replaced the same day by the
  uniform rule (next entry).
- **Old tier names are aliases, never written**: `fast`, `work`, `think`
  are read as config keys, `default_tier`, `side_calls` values,
  `--tier-fast`, `DUN_TIER_FAST`, `dunctl agent run --tier`; the config
  load renames the keys. A key under both names keeps the new one's fields,
  the old one's filling the empty ones. `/model use` takes only the new
  names (a provider may be named `fast` or `work`).
- **The validator**: agentkit's taskgraph checks a node's effort against
  its exported `Efforts` list; leanplan widens it to the scale at init and
  rewrites the refusal into the scale's words: no agentkit change. The
  plan tools' effort description (agentkit's) still names low, medium,
  high.
- **Child row removed**: a child runs on its tier. `facets.child`,
  `--child-model`, `--child-provider`, `--child-effort` are kept as the
  child default (the model of a tier with none), marked legacy in
  `--help`; `/model` notes a saved facets.child. Main is unchanged.
- **Leftovers removed**: `harness/testdata/agent_tool_notier.golden.json`
  and `agentEffortEnum`, unused since the agent tool went (09768cad).

## Summarizers run at 1.0, and a cut summary is kept (USER 2026-12-01)

A turn failed on DeepSeek at medium effort: "summarize: the reply was cut
at the length limit". The fold's cap is `SummaryCap(budget)` (about 12.5k
for a big fold) and thinking shares max_tokens on OpenAI-style APIs; the
failure was dun's own (`sideguard.go` fails any side call on a length stop).

- **fold and rescue default to the low tier** (`DefaultSideCalls`), at the
  role intent `lowest` (scale 1.0, the tier's .0). With no low model, or
  low off, they stay on the session's model at its lowest. A `side_calls`
  entry still moves them; one to `session` or `low` is not warned about.
  The window check (`tierRetry`) still sends a fold to the session's model
  when the low model's window cannot hold the input.
- **A cut fold is asked once more** (`foldRunner.call`): thinking off
  (the tier clamps it to its lowest) and twice MaxTokens, held to the
  session model's output limit when known (never under the first cap).
- **A summary cut twice is kept**, with the notice "compaction summary was
  cut at N tokens; kept as is". `sideGuard` passes a length stop through
  for fold and rescue (`keepsCut`); every other side call still fails on
  it. A cut reply with nothing in it still fails. Rescue does not retry:
  it keeps the cut summary and says so.

## Monitors, not a held prompt (USER 2026-12-01)

- **What**: an ACP prompt ends with the parent's turn, even while children
  work; the plan's doing steps may stay in progress. Monitors make "in
  progress" true: a child whose turn ended while its jobs run is
  `waiting-job` (agent ls, the agents event, dund counts it busy, the ACP
  entry says "(child 2: waiting on job, 12m)"); it settles idle only when
  every job looks hung (the heartbeat's /proc verdict, held over two samples)
  or is blocked on stdin, and its report names them; a lean child idle with
  its step open is nudged once, then the parent woken once
  (agents.idle_open, 2m); a stopped child's jobs are killed. Design:
  docs/lean.md "Children that stop working"; internal/harness/childmon.go.
- **Why**: holding the prompt open until every child ended would block the
  editor for as long as the slowest child, and still not say which child
  stopped working. A child that went idle after 30s of quiet output left a
  long build unwatched, and a child idle with its step open left the plan
  showing work nobody did.
- **Rejected**: settling on quiet output (a build prints nothing for
  minutes); nudging in a loop (once per step per idle episode; a tell from
  the parent starts a new episode).

## The main session's effort is the scale (USER 2026-12-01, option b)

- **What**: `/effort`, `facets.main.effort` and the ACP thinking option
  take the effort scale (1.0-3.9, named points, a bare integer) or
  `default` (nothing sent). Main's value picks a tier and a thinking
  level, as a child's: 2.5 is the medium tier's model at `.5`. Code:
  `internal/harness/effort.go` (CanonMainEffort, SetEffort, the saved
  value, MigrateSavedEffort), `effortscale.go` (mainLevel, MainTierMove),
  `effortctl.go` (stepLevel), `cmd/dun/tiers.go` (mainTierModel,
  migrateMainEffort), `internal/dunconfig/tiers.go` (MainEffortScale,
  SessionTier), `internal/planfile/effort.go` (CanonEffort, MainPoints),
  `internal/acp/config.go`. Design: docs/lean.md "The main session's
  effort".
- **Why**: one effort language for every role; main named provider levels
  while every step, spawn and tier named the scale.
- **Model precedence**: main's own model, from any layer (`--model`,
  `DUN_MODEL`, `facets.main` as `/model main` saves it, a `/model` or ACP
  Model switch, which restart the engine with `--model`), wins; then only
  the decimal applies, as `agent run --model` with a scale effort. With
  none, the integer's tier's model (its provider's URL and key) when the
  tier names one that can be served; else none, as before. Chosen at
  engine start: an `/effort` that names another tier says the tier's model
  is the next start's.
- **Level**: the decimal on main's model's ladder (scaleLevel, as a
  child); a bare integer the tier's default effort on main's model
  (`tiers.<t>.effort`, else the built-in: low `lowest`, medium nothing
  sent, high `high`); `default` nothing. Value precedence unchanged:
  `/effort` in this session > saved `/effort` > `facets.main.effort` >
  default.
- **Stored as a number** (`"3.5"`, `"2"`), never a word: main's value is
  read as the scale only when it starts with a digit, so a child's
  provider level (`high`, from its spawn) is never read as the point
  `high`.
- **Provider words refused** on `/effort` with the scale's words (as for
  a child). `none`/`off` go: thinking off is no longer an `/effort`
  choice. `default` stays: it is no provider level, and it is the only
  way to send nothing.
- **Migration** of a saved provider word (effort.json at engine start,
  rewritten once and said on stderr; `facets.main.effort` on config load,
  written on the next save): the integer is the session's tier (the tier
  whose model is main's, else `default_tier`, else medium), the decimal
  the word's place on the ladder as for a tier's legacy effort (lowest,
  none, off, minimal, low `.0`; medium `.3`; high `.5`; xhigh `.7`; max
  `.9`). low, medium, high in those files are read as provider words
  (they were written as such). Until migrated, a read takes the default
  tier.
- **Parent's own step: the uniform rule** replaces the 2026-11-28 rule
  kept by the tiers entry: a step's decimal on the session model's ladder
  (`high` 3.5 is `.5`, which is `high` on low/medium/high/xhigh and
  `medium` on low/medium/xhigh; `high-high` is the highest). A bare
  integer leaves the session's level.
- **Picker and ACP**: `default` and nine points (lowest 1.0, low 1.5,
  low-high 1.9, medium-low 2.0, medium 2.5, medium-high 2.9, high-low 3.0,
  high 3.5, highest 3.9): ten rows, each with its tier and the level it
  sends. ACP's value is the point, its name `medium (2.5)`. `/status`
  shows the value, its word and the level.
- **Children** with no effort of their own take the saved value's decimal
  on their model (before, the saved level as it was).
- **Tier switch (USER 2026-12-01)**: main on a tier's model (no model of
  its own) and `/effort` or ACP Thinking naming another tier switches main
  to that tier's model at the next idle, by the engine's `move_request`
  to dund (restart on the same flags, as a stale engine moves); a tier with
  no model or an off provider keeps the model and says so. Chosen over
  "the next start's" because the editor showed one model and ran another.

## ACP prints a notice on a turn retry; give-up errors carry the retry context (2026-12-01)

- **What**: on a turn-scope `Retry` (kind `interrupted`) after reply text
  was already streamed, ACP sends an agent-message line: "[connection lost;
  retrying the reply (attempt N) — the text above is discarded]"
  (`internal/acp/session.go` noteCut). No text yet: the thought line only.
  When the turn retry gives up, `runTurn` wraps the error with `%w`:
  "(retried N times over D; turn_retry_budget B)" (`internal/harness/retry.go`).
- **Why**: the TUI drops the partial reply on a retry; an editor cannot
  unsend streamed text, so the restarted reply would read as a duplicate
  or a splice. Saying so is the only honest option. The bare
  "connection reset by peer" at give-up hid that dun had retried for an hour.

## Near-copy loops get a note, then a refusal (2026-12-05)

- **What**: `near-loop` (`internal/harness/nearloop.go`, docs/nudges.md).
  A call is a repeat when one of the 4 calls before it was the same tool
  with arguments and result at least 80% alike. Alike means Jaccard over
  token sets, with digits masked in the arguments only. After 6 repeats in
  a row, the result carries a note: stop making variants, reason about why
  the output is what it is, then run one different experiment or change
  approach. At 12 the note comes again, firmer, and the effort steps up.
  From 18 on, a near-copy is not run. A different call ends the run. A
  result too small to compare ("done") counts only when the arguments are
  95% alike.
- **Why**: polyglot-c-py (lean, Qwen4-35B-A3B, 2026-12-05) spent 160
  rounds, to its timeout, on near-copies (d146.c, d147.c…, then pgA.c …
  pgAZ.c) that all got the same output, with no thinking. loopguard.go only
  sees byte-identical calls, and its header rejected argument similarity
  because healthy debugging scored 0.01–0.29 there. Requiring the RESULT to
  match as well is what keeps it precise. Across all 458 dun.jsonl in
  examples/harbor/jobs it fires on three runs, each a real loop
  (polyglot-c-py, cobol-modernization, mailman), and on nothing else. A note
  rather than an early refusal, because a near-copy may be the one that
  differs. Replayed on the stuck context, the note broke the loop in one
  request.
- **Not done**: reply sizes (the 187/189 alternation) are not a signal. They
  tell nothing that the calls do not already tell.

## The image edge follows the model; the response leaves room for the estimate's error; basalt's refusal is a refusal (2026-12-06)

Three findings from the TB2 official run against pi (Qwen4-35B-A3B via
corrallm/basalt, 4x time), each filed in aw4 and fixed together.

- **Image edge** (i_1m95302g33pcyqghvjm1se). dun scaled every image to
  1568 px, Anthropic's guidance, for every model. An endpoint that is not
  Anthropic's does not scale down for us, so the cut only lost detail:
  financial-document-processor's A4 scans reached Qwen4 at 1108x1568 and dun
  read one invoice's subtotal as its total in 3 of 3 tries; pi, at 2000 px,
  passed 2 of 2. Now: 1568 for an Anthropic model (by dialect, or a model id
  naming Claude), 2048 for any other; `DUN_IMAGE_EDGE` and `/media edge`
  override. Not "as large as the model takes" (Qwen4 takes ~16 MP): an
  image's tokens grow with its area, and 2048 costs Qwen4 ~1.7x the tokens
  of 1568 for the same picture. Unmeasured beyond that task: rerun the image
  tasks to check it.
- **Estimate margin** (i_1m955m4b00h4c0m3js2kke). The response was sized to
  the window minus the prompt estimate minus a fixed 2048. The estimate is
  a fit, wrong by a spread (+80% to -28% in one session), so near a full
  window the endpoint refused prompt + max_tokens. Now the response is sized
  against the estimate plus its worst under-estimate over the last 16 rounds
  (tokenmeter.Slack, capped at 35%), and the build line says how much was
  held back. The Shaper's prompt budget is unchanged: this narrows the
  response, it does not fold sooner.
- **basalt's refusal** (i_1m95t29rbbb7504d8ara04). The rescue (fold and
  resend) runs on a refusal dun recognises; basalt's "request exceeds the
  context window: prompt (N) + max tokens (M) exceeds the context (W)" was
  not among them, so the turn failed and dun exited (make-mips-interpreter).
  rescue.go's text match now includes it. agentkit's typed check
  (bodyIsInputTooLarge) misses it too: fixed there, for its next release.

## max_tokens is sized against the server's count, with a floor on the margin (2026-12-08)

aw4 i_1m955m4b00h4c0m3js2kke, second pass. The 2026-12-06 fix sized the
response against the estimate plus tokenmeter.Slack, the worst
under-estimate of the last 16 rounds. That left three holes: Slack is 0 on
the first rounds, after any run of estimates that ran high, and for an
error the window has not seen yet; and below the 4,096 floor dun kept the
previous round's cap, which was sized for a smaller prompt, so the request
was refused for certain.

- **Anchor on the server's count** (responseBasis, tokenmeter.Anchor).
  Each build's messages are fingerprinted (the cache accounting's msgSig)
  with the tool schemas. When a round's usage arrives, the provider's
  prompt count becomes the anchor for that build. A later build that keeps
  every anchored message in place, with the same schemas (append-only, the
  common round), is sized as that count plus the estimate of the new
  messages and the margin on them alone: the error left is the tail's, not
  6% of 120k. Never under the whole estimate, so a count the provider got
  wrong (a mispaired round, a cache-only figure) gives the response no more
  room than before. Anchored even on a round the ratio checks reject: an
  image's tokens are invisible to chars, and the count is what the prompt
  cost.
- **A floor on the margin** (tokenmeter.Margin, minSlack 8%). A rewrite (a
  fold, an LOD step, a tool change) has no anchor; it is the estimate plus
  max(Slack, 8%). 8% covers the two refusals measured in the issue (3% and
  6% low) with a third of the larger to spare, and only costs the response
  room when the window is nearly full: further from it, the 32k cap binds.
- **Below the floor, send the floor.** applyGeneration sends 4,096 and the
  build line says the room was under it. That fits whenever the margin was
  more than the error; when it does not, the refusal is the one the old cap
  got, and the rescue folds as before.
- **Not changed**: the Shaper still shapes to the estimate (the anchor
  narrows the response, it does not fold sooner); refusals are not yet
  counted per trial in the request stats (the issue's second ask).
  Unmeasured live: rerun a TB2 trial that ran near a full window and check
  the build lines' "the server's N for M messages" against the next
  round's observation.


## Exec refuses a pattern kill that reaches dun's own tree (2026-11-30, 2026-12-07)

- **What** (selfkillguard.go, i_1m8nb840a2z2kcf4j8r2ez). An exec command
  with `pkill -f` or `killall -r`, or a `pgrep -f` in a command that also
  runs kill (through `$(…)`, backticks, `| xargs kill` or a variable),
  whose pattern matches the
  cmdline of dun or an ancestor is refused before it runs. The refusal
  names the process and says to kill by exact PID; it does not offer a
  narrower pattern (Carl's standing rule: no pattern kills). A pgrep that
  only lists (`pgrep -f server` to see whether it is up) runs: it kills
  nothing (Carl, 2026-12-07).
- **Why 2026-12-07.** The first guard split the command on whitespace, so
  `pkill -f 'x'` kept its quotes and matched nothing, `-af`, `-fl` and
  `--full` were not seen as -f, and a quoted `a|b` was cut at the `|`. It
  also matched the NUL-joined cmdline where pkill matches argv joined with
  spaces. The command is now read as sh reads it (quotes, clustered and
  long flags, substitutions), and matched as pkill matches.
- **Kills by name too (Carl, 2026-12-07).** `pkill <name>`, `pgrep
  <name>` (no -f), `killall <name>`, `killall -r|-m <regex>` match the
  process NAME, and `killall dun`, or `pkill bash` with a bash above dun,
  end the session as surely. They are refused when the name matches dun or
  an ancestor, the way the tool matches: pkill/pgrep a regex (-x whole,
  -i, -v), killall the whole name (-I; a name longer than the kernel's 15
  bytes matches by its prefix unless -e), -r/-m a regex. The names tried
  are the kernel's (comm) and argv[0]'s base, since macOS pkill sees the
  full name and a #! script's comm is the script; that refuses a little
  more than one OS would kill. `pkill python` with no python above dun
  runs.
- **The refusal says how to find the PID** (Carl, 2026-12-07): still "kill
  by exact PID", never a narrower pattern; the pid from `$!` right after
  starting a background process, or `dunctl bash ls` for dun's own jobs
  (`dunctl bash kill N` stops one).
- **The ancestor walk was cut at the first hop** until 2026-12-07: it
  stopped when a parent's pid was not above its child's, which is the
  usual order, so in production it saw dun and pid 1 and never the
  wrapper. It now follows ppid to init, bounded at 128 steps.
- **macOS (2026-12-07).** The ancestors were read from /proc only, so on
  darwin the guard protected nothing. selfkillguard_darwin.go reads them
  with sysctl (kern.proc.pid's kinfo_proc for ppid and p_comm,
  kern.procargs2 for argv; golang.org/x/sys/unix, no ps). Another user's
  argv (launchd, sshd) cannot be read; its name still counts. macOS pkill
  and pgrep skip their own ancestors unless -a, so there the guard refuses
  some pkill/pgrep calls that would have been harmless; killall has no
  such exclusion.
- **Not covered.** Other OSes read no ancestors. A pattern held in a
  variable (`pkill $P`) is matched as written.

## A headless run's exit status names a dead endpoint (2026-12-07)

- **`--engine --non-interactive` exits 3 when its last turn ended on the
  model endpoint failing**, 1 when it ended on any other error, 0 when it
  finished or its own --timeout cut it (cmd/dun/headless_exit.go). The endpoint failing is
  `llm.TransientUpstream` (a gateway status, a 429, a dropped or refused
  connection, the retry budget spent on them), `harness.NetworkDown` (a dial
  that timed out, no such host), a spent key budget, or the endpoint refusing
  the key or the model (401, 403, 404). stderr says which.
- **A bad key is caught before the run** (`run.sh`): after `/models` lists
  the model, one one-token chat request with the run's key must answer 200,
  or the run stops (exit 2) before any trial. `/models` alone passed while a
  proxy's backend was down, and does not prove the key may call the model or
  has budget left. The 401/403/404 exit 3 covers a key revoked mid-run.
- **Why.** A dead endpoint is the harness's failure, not the model's, and
  harbor scored such trials 0.0 (i_1m92c4scr4r71hk0ags6cg: 17 trials on
  2026-12-04; i_1m8cj3vaq7r446xt3ns8ax: 2026-11-26). The exit 1 of 87b67834
  did not reach harbor: the adapter's command ended on `echo`.
- **The adapter passes on every nonzero status; run.sh stops on 3 alone**
  (Carl 2026-12-07; `examples/harbor/dun_agent.py` EXIT_STATUS,
  `examples/harbor/trials.py`). A nonzero dun status fails the trial
  (harbor raises `NonZeroAgentExitCodeError`) and dun.stderr ends with
  `dun exit N`, which `run.sh` reads. An exit 3 stops the run (exit 2): a
  dead endpoint ruins every later trial. An exit 1 is dun itself breaking (a
  400 for a request dun built, an unexpected error): the trial fails as a
  dun error, visibly, rather than hiding among the model's 0.0 scores, and
  the run goes on; run.sh prints each and lists them all at its end. A dun
  error before dun's first model request still stops the run (every trial
  would repeat it).
- **The --timeout cut exits 0.** A turn that ran past its budget and grace
  ends on `harness.BudgetCut`; it exited 1 until this change, and now
  exits 0 (headless_exit.go `budgetCut`): the run's own time limit is the
  model's outcome, as harbor's agent timeout is. The error event still says
  the turn was cut. `--deadline` never failed a run (its stop is an
  interrupt). Under a --timeout a headless run has no round cap
  (turnlimit.go), so max rounds, still 1, does not end one.
- **A failed last turn ends a headless run** (headless_exit.go
  `headlessHalted`). After it, no job report, wake or post-input drain
  starts another turn: each turn cleared the failure as it began, so a run
  whose turn spent its 429 retries ran five empty drain turns and exited 0
  (2026-12-08, write-compressor).
- **Only the last turn counts.** An endpoint that drops out and comes back
  cost a turn, not the run.

## Compaction thrashing: the meter, clipping, backoff, the warning (2026-12-07)

aw4 i_1m93t2q2g1kd5dwvqrav6b ask 3. Terminal-Bench write-compressor, Qwen4
on a 131k window shaped to 96k: "newest 4 kept (102.5k) · history 112.8k →
112.7k · 2nd fold this turn", then 6+ folds in a turn and THRASHING.

- **The meter counts tool-call arguments** (`promptTexts`, shaping.go).
  measuredBuild fitted chars/token on message Content only; the Shaper
  estimates each call's arguments with the same meter. Calls that wrote
  whole files calibrated it at 1.08 chars/token (the text is ~2-3), so the
  recap call of 90k chars (29.6k completion tokens) counted as ~84k and a
  38k-token prompt (provider's count) was estimated at 176k and folded.
- **Oversized entries are clipped before a fold** (foldclip.go, on the
  Shaper's Rehead hook). The fold keeps the newest entries whole and LOD
  reaches only older ones; agentkit bounds a tail result at 64k and nothing
  bounds a tail call's arguments or an assistant's text. Entries over 1/12
  of the budget become head and tail (a call's long string arguments, JSON
  kept valid; a write names its file), the whole text saved via saveBoth.
  The newest round stays whole unless it alone is over the budget. 1/12:
  the pristine tail is ten entries, so it cannot exceed 83% of the budget.
  The fix that would avoid the persistent rewrite belongs in agentkit (a
  render-time bound on every tail entry, not only results); open.
- **After a weak fold, no fold until the history grows by a quarter of the
  budget** (foldbackoff.go). Builds meanwhile render unbudgeted with
  AlwaysLOD, after clipping; one that does not fit the budget folds anyway.
- **Thrashing is two weak folds in a row** (compaction.go `foldWeak`: freed
  under 20% of its history, or left it over target), not two folds in a
  turn: a headless run is one turn. The advice names what was kept against
  the budget; "unset = no compaction" was wrong (unset is the server's
  window).
- **dunctl recap refuses a summary over 8000 chars or a term over 200**
  (docs/lean.md "Recap").
- **Replay** (TestFoldFixtures over the 195 tb89-held-v{2,7,8} fold dumps,
  at the dumps' own inflated ratio, fake summarizer): folds 201 → 160,
  fixtures re-folding within 3 rounds 4 → 0. write-compressor EW3XrZm
  fold-2 (8 entries, ~112k): 2 folds → 0; fold-1: 3 folds (2nd at round 1)
  → 1 at round 8.

## A reply that deliberates to half its output cap is stopped (2026-12-07)

- **The cause is a skipped think block, not a budget cut.** All 22 rounds
  of 2026-12-07's held runs with over 8k chars of reply before the call
  streamed no reasoning; rounds that thought to their budget wrote 143
  chars of reply on average. Budgets stay as they are.
- **Stop at half the cap, not at 8k.** The working-out goes with passes
  (write-compressor 6/6 with it, 5/10 without), so a low cut may trade
  passes for tokens. What is lost for sure is a reply that leaves no room
  for its call (a 32768-token round whose write was cut off). Half the cap
  leaves the other half for the call; it stops 3 of the 22.
- **Shape: the tee cancels the request and hands agentkit a length cut**
  with finish "deliberation"; onOverflow answers it with its own note and
  never folds. Not llm.Client.Watch: a watcher's cut is a repetition cut,
  and agentkit's notice for that says the reply was repeating itself.
- **The text stays as the reply.** It is the reply, not the think block,
  so keeping it replays no reasoning; dropping it would make the model
  derive it again.
- Open: why the model skips thinking in 87% of rounds (docs/lean.md
  "Thinking outside a step"); a prompt line asking for working-out in the
  think block is untested.

## Reasoning replay within the turn (Carl 2026-12-07)

- **Across user turns, reasoning is never sent back** (USER 2026-12-06:
  "Thinking is for internally exploring and ideating, not for retention of
  flow"). Conclusions go in the messages. That stands; this entry supersedes
  "never replay reasoning" for the within-turn case only.
- **Within one turn's tool loop, it goes back when the model's capability
  says so** (Carl 2026-12-07: make it part of the capability system, not a
  blanket switch). `ShaperPolicy.ReplayReasoning` is `ReplayTurn` or
  `ReplayNone`, never `ReplayAll`. Why: interleaved-thinking models expect
  it. Qwen3's template renders `reasoning_content` after the last user
  query and an empty think block when none is sent; Anthropic requires the
  thinking blocks with tool use; Kimi K2 Thinking and MiniMax M2 say keep
  it. Qwen4-35B-A3B on basalt thought in 13% of dun's rounds and 74% of
  pi's on the same tasks; pi sends each thinking block back in the field it
  came in. DeepSeek R1's API rejects the field.
- **Order: learned > override > template > family table > none.** A refusal
  is evidence and the field cannot be sent anyway, so it beats the
  override. The template is what the server renders, so it beats the
  table. Unknown stays none: requests are byte-identical to before.
  docs/providers-and-cost.md "Reasoning replay within the turn" has the
  table; `internal/harness/replayreasoning.go`.
- **The template answer is a declared fact; the table is not recorded.**
  The template is the endpoint's own claim (source `declared`), so a refusal
  replaces it. It is written only where no refusal is recorded on any route:
  agentkit merges this key by newest, and a fresh claim would hide an older
  route's refusal. The table is dun's knowledge and is recomputed each
  start; a stored copy would outlive a fix to the table.
- **One line on stderr names the arm and its source**, so a benchmark's
  PROVENANCE shows it; `DUN_REPLAY_REASONING=turn|none` forces an arm
  (harbor passes it through).
- Proof: `internal/harness/replayreasoning_test.go`
  (`TestHarness_ReplaysOnlyTheTurnsReasoning`: round 2 of a turn carries
  round 1's reasoning, the next user turn carries none;
  `TestReplay_RefusalLearnedStoredAndTurnedOff`). Not yet measured live.

## The harbor adapter tells dun the trial's time limit (2026-12-07)

- **What.** `examples/harbor/dun_agent.py` passes `--deadline <s>`: the
  trial's agent timeout resolved as harbor resolves it (the run's
  override, else the task's `[agent] timeout_sec`, capped at
  `max_timeout_sec`, times the multiplier; from the trial's `config.json`
  and the task's `task.toml`), less 5% (at least 60 s, never under half).
  dun then warns at 50/75/90%, stops at it and exits 0. `--timeout 24h`
  stays as the backstop. `DUN_HARBOR_DEADLINE=off` turns it off.
- **Why.** Harbor gives the effective agent timeout only to its oracle
  agent. dun ran under `--timeout 24h` and was never warned: 0 of 73
  trials on 2026-12-07 saw a `[deadline]` note, and a harbor kill landed
  mid-step with nothing written (aw4 i_1m947a0bxegaphw0pbj789 item 2).

## Harbor arms are compared paired, over tasks (2026-12-08)

- **`examples/harbor/compare.py` reads two or more arms and says whether
  the difference is real.** Each arm is `NAME=GLOB[,GLOB]` of job dirs
  (relative to `--jobs`, default `examples/harbor/jobs`):

      python3 -I examples/harbor/compare.py --cost --exclude polyglot-c-py \
          on='tb89-held-replay-turn-*' off='tb89-held-replay-none-*'

  Per arm it prints passes/trials and the rate, with and without the
  `--exclude` tasks (names, comma-separated, or a file of them: the
  held-out list), and the trials it left out by reason. Each later arm is
  paired against the first on the tasks both scored: per-task pass counts
  side by side, the pooled-rate difference with a 95% interval from a
  bootstrap that resamples tasks with their attempts kept together
  (`--seed`, default 0), and an exact sign test on per-task wins (ties
  dropped). It says when the interval includes 0. `--cost` adds input and
  output tokens, agent minutes and USD per pass. Tests:
  `python3 -I examples/harbor/test_compare.py`.
- **What is left out, and why.** trials.py's "stop" and "dun-error"
  trials (the harness's or dun's failure, not the model's), unfinished
  trials, a trial with neither a reward nor an agent timeout, and a
  failed trial whose `dun.stderr` says `429 backpressure` or
  `retry budget` (the shared server paused it). A pass despite a pause is
  kept: the pause did not cost it the task.
- **Why over tasks, not trials.** An arm's attempts on one task are not
  independent (the task decides most of the outcome), so a trial-level
  test (Fisher's on 19/30 vs 24/30, p = 0.25) overstates n. The task is
  the unit; 14 tasks x 3 attempts is 14 paired observations.
- **Seeds are repetitions, not a sampling seed.** `ATTEMPTS` (harbor
  `-k`) gives 3-5 attempts per (task, arm), which is what the paired
  analysis needs. A pinned sampling seed is not in reach from
  `examples/harbor`: agentkit's `ChatOpts.Seed` sends `seed`, but dun
  never sets it (no flag or env), and harbor tells the agent nothing that
  numbers the attempt. Pinning it would need a dun flag (e.g. `--seed`)
  and the adapter passing a per-attempt value; a local server may still
  not be deterministic under batching. aw4 i_1m7f542g91faz0m0cwhhe5.

## The prompt estimate counts images (2026-12-08)

aw4 i_1m5r9btxg36krbk8ymch8k. The estimate is a chars/token fit, and an
image is a content part, not chars: an attached image added 0 to the
build's estimate, to /context's "in use" and to the response's room. The
anchor (above) covers an image once a round has priced it; a new one is in
the unpriced tail.

- **Per family** (tokenmeter.ImageTokens, harness imagetokens.go). Each
  image part of a built message is priced at the size it is sent at, read
  from the image header in the part (the bytes are already fitted to
  imageEdge). Claude (Anthropic dialect, or a model id naming claude):
  w×h/750 after a 1568 px fit. OpenAI (OpenAI dialect, or a gpt-/o1-style
  id): fit to 2048, short side to 768, 85 + 170 per 512 px tile. Anything
  else: 3,000 per image, conservative for the area-priced open models
  (Qwen2.5-VL is one token per 28×28 px: ~2,650 for a 1920×1080 shot). An
  image whose size cannot be read is the family's largest.
- **The text of a message with Parts.** agentkit renders a user turn with
  images (and a tool result with media) as Parts with Content empty, so
  its text was not counted either. promptTexts now counts text parts.
- **Not changed**: the fit's x is still chars only, so a round with images
  puts their tokens into the fit's y; the Shaper's own budget (agentkit's
  estimator over entries) still sees no image. Unmeasured live: send a
  large image and compare the build line's estimate with the observation.

## Sticky LOD: consecutive requests extend each other (2026-12-08)

aw4 i_1m9bsm70j4yshb7srcatyx. With tool_lod on, every main build stubbed
the previous round's result (`[truncated event_id=… len=…]`), so each
request diverged from the one before just short of its end. On basalt
(Qwen4 GDN, 3 checkpoints per slot: the root and the two latest turn ends)
that cost the whole prompt but the 2k root on most rounds.

- **agentkit `ShaperPolicy.LODHysteresisPct` (default 50).** The Shaper
  holds the LOD boundary it last sent per session and sends everything
  after it verbatim; only a build over target moves it, to half the target,
  with Rehead (the clip) at the same build when stubs alone fall short.
  The why of 50 is in agentkit's field comment. dun sets nothing: the
  default is on.
- **The fold backoff no longer renders with AlwaysLOD** (foldbackoff.go).
  AlwaysLOD stubs every entry older than the pristine tail on every build,
  a per-round rewrite by contract. It now builds with agentkit `NoFold`
  and `LODHeadroomTokens -1` (shaped to the budget, at the same sticky
  boundary); over the budget it still falls back to the fold.
- **Not changed, and why.** The bash stub (bashstub.go) and agentkit's
  media stubs step their boundaries by 24 entries, so they break the
  prefix once per step, not per round. The render cap is unused by dun.
  The clip (foldclip.go) is a store rewrite on the Rehead hook: it now runs
  at boundary moves, and see below.
- **Measured** (basalt, local-qwen4-35b-a3b, the fix3 task: 12 Go files,
  36k window, tool_lod default; scratchpad measure/fix3B before, fix4B-D
  after, fix3A tool_lod off). Main rounds not right after a fold:

  | run | builds that extend the previous | LOD breaks | clip breaks | cached/C |
  |---|---|---|---|---|
  | before (fix3B) | 20/49 | 16 | 12 | 50.2% |
  | after (fix4B) | 9/12 | 1 | 2 | 69.6% |
  | after (fix4C) | 33/47 | 2 | 12 | 69.5% |
  | after (fix4D) | 22/30 | 2 | 5 | 72.6% |
  | tool_lod off (fix3A) | 21/30 | 1 | 8 | 77.6% |

  All main rounds: 47.2% before, 50.0/63.2/68.4% after (fix4B read whole
  files and folded 6 times in 24 rounds). Fold cached/C: 45.3% before,
  65.8/53.0/96.2% after; the misses left are folds cut where basalt holds
  no checkpoint (foldclass.py "checkpoint limit").
- **What is left: the clip.** In a window this tight the pristine tail
  (four whole reads) is near the target, so a move cannot reach its mark
  and Rehead clips the result that has just left the newest round: one
  rewrite a round, with or without LOD (fix3A has 8). Clipping a result
  that size before it is first sent, or a smaller tail on a small window,
  would end it; not done here.

## dun's 3.4x input tokens against pi was steps, not prompt size (2026-12-09)

The TB2 official run (2026-12-05/06, Qwen4-35B-A3B on basalt, 89 tasks x
2-4) had dun at 9.76M input tokens per pass against pi's 2.90M. Both
harnesses count input the same way (prompt tokens, cache reads included:
pi's n_input_tokens is input + cacheRead), so the gap was real. Where it
came from:

- **Not prompt size.** Mean prompt per call was ~21k in both arms.
- **Steps.** dun made a median 62 calls a trial against pi's 20, one tool
  call per call in both, none from sub-agents or side calls. On the 38
  tasks both arms always passed: 27 against 14, and dun more on 34 of 38.
  The extra steps were trial and error: on circuit-fibsqrt, 422 steps
  against 34, most of them one-off `cd /tmp && python3 - <<EOF` probes.
- **Cause: no reasoning replay.** Qwen thought in 17% of dun's rounds and
  75% of pi's. Without its reasoning sent back, the template shows the
  turn's earlier steps with empty think blocks and the model stops
  thinking, so it works the problem out through tool calls instead.

The replay A/B on the 14 held tasks (2026-12-07, one tree, only
DUN_REPLAY_REASONING differing; "Reasoning replay within the turn"):

| arm | calls/trial (median) | rounds thinking | input tok/pass | passed |
|---|---|---|---|---|
| pi, official run, same tasks | 20 | 75% | 2.18M | 17/28 |
| dun, official run | 52 | 17% | 3.48M | 14/28 |
| dun, replay none | 52 | 14% | 5.07M | 24/42 |
| dun, replay turn | 20 | 81% | 1.08M | 31/42 |
| dun, 2026-12-08 diag on/off | 20-22 | 87-88% | 2.06-2.41M | 29-30/42 |

With replay, dun's steps and tokens per pass match pi's on these tasks.
Limits: 14 hard tasks; pi's row is another day's run under other load;
the official run used the exec/file_* tools, not lean. The full rerun of
both arms on v0.18.0 (concurrent, N=8 each, 2 attempts, 4x timeouts:
jobs/tb89-v018-dun-20261209-081543, tb89-v018-pi-20261209-081545) is
what settles it. Scripts: the token split reads dun.jsonl's cumulative
`spend` events and pi's session `usage` records per call.

**Result (2026-12-09).** The full rerun settled it; the gap is no longer
tokens but pass rate and time. pi's 21 trials lost to an npm registry
outage (ETARGET on @aws-sdk/credential-provider-http, 11:43-11:47) were
rerun (tb89-v018-pi-rerun-20261209-170529), and a regex-chess trial
stuck past 3h was killed and retried (tb89-v018-pi-regexchess-*):

| arm | pass | in tok/pass | out tok/pass | min/pass |
|---|---|---|---|---|
| dun v0.18.0 | 139/174 (79.9%) | 2.54M | 55.6k | 16.5 |
| pi | 116/178 (65.2%) | 2.40M | 94.1k | 33.0 |

Paired over the 89 tasks: pi - dun = -14.7%, 95% interval [-22.2%,
-7.3%]; per-task wins dun 29, pi 6, ties 54 (sign test p < 0.001).
Failures: wrong answers about even (dun 35, pi 37); pi timed out 18
times, dun never. pi wrote 1.7x the output tokens and took 2x the time
per pass. dun's 4 `dun exit 1` trials are excluded. The harbor PATH bug
(e68237bb: dun's upload dir on the model's PATH) did not touch these
trials: the model never ran `dun`, and dunctl came from the engine's own
PATH.

## /exit asks before it stops work under way (Carl 2026-12-09)

- **What.** /exit and /close ask when the session has work under way (a
  turn running, a sub-agent working, a background job running, open steps
  in the session's plan): stop the work and close, or close and leave it
  running (the primary, on the right). Nothing under way: it leaves and
  quits as before. ctrl+c is unchanged. The esc hint no longer offers
  ctrl+c and /exit as one thing. Refines USER 2026-10-27 (/close is
  /exit), which had /exit stop the engine with no question.
- **Why.** Carl: "/exit should offer stop working on active things or
  close — ctrl+c just stops it." An /exit typed during a long run stopped
  it with no warning; quitting without stopping took a double ctrl+c.
- **Where.** `internal/tui/exitask.go`; docs/ui-decisions.md. Only the
  TUI sends `leave` (dund `Service.Leave`): the web/mobile client
  (mobile/) and the ACP bridge never stop a session's engine on leaving,
  so they have nothing to ask; webterm runs the TUI and asks as it does.

## /until conditions clear (Carl 2026-12-09)

- **What.** The stop conditions no longer stay for good. `/clear` clears
  them with the conversation (it used to stop the run and keep them). And
  a run that has stopped is cleared once the session has fully settled
  with its own plan done: no turn, no settle owed or running
  (settle.go), nothing pending, no job or child running, and the
  session's plan has nodes and none open (todo, doing, blocked). The
  person is told in one line: `until: cleared (<conditions>) · the run
  settled with its plan done`. With no plan, or a step open, they stay as
  before, and `/until off` clears them as before.
- **Why.** Carl: "/until should be cleared by /clear, and it should be
  cleared on full settle + owned plan done." Reverses USER 2026-11-24
  ("so the next message starts a new run") for those two cases:
  conditions left over from finished work started an unasked run on the
  next message, or on the new conversation after `/clear`.
- **Where.** `harness.UntilSettled` and `untilClearReset`
  (internal/harness/until.go), run by the engine loop before it waits
  (cmd/dun/until.go). The ACP bridge reads the `until` event, so its
  mode and turn-cap options show `off` after either clear.
- **Not done** at the time: a settle turn is a Continue, so with
  conditions still set it started a new run; the settled check ran after
  it. Done since: a settle turn starts no run ("The quiet wake reviews
  open work only", below).

## Effort .0 is thinking off (Carl 2026-12-09)

- **What**: on the effort scale N.F, `.0` is thinking off on the tier's
  model where the model can turn it off (agentkit's clamp keeps none),
  else its lowest level, and `/effort`'s row says so ("it cannot turn
  thinking off: .0 is its lowest level"). `.1`-`.9` ask what they did:
  the ten-decimal cut of the ladder (scaleIndex), so `.1` is the lowest
  thinking level. One rule for `/effort`, `facets.main.effort`, the ACP
  thinking option, steps, spawns and `tiers.<t>.effort`, all through
  `scaleLevel` (`internal/harness/effortscale.go`). Design: docs/lean.md
  "Which model a step's child runs on".
- **Reverses** "none/off go" in "The main session's effort is the scale
  (USER 2026-12-01)": thinking off is an `/effort` choice again, as `.0`
  (`/effort 1.0`, `lowest`); the words `none` and `off` stay refused, as
  provider levels.
- **Why**: Carl: "I figured 1.0 was lowest model no thinking, 1.1 is
  lowest model low thinking." Since the scale, nothing a person could set
  turned thinking off, though fold and rescue (role intent `lowest`) did.
- **Named points**: low 1.5, medium 2.5, high 3.5, highest 3.9 kept.
  `lowest` stays 1.0 and so is off: the role intent `lowest` (fold,
  rescue, the low tier's built-in) was already none where the model can,
  so the word now means one thing. `<tier>-low` moves from N.0 to N.1, the
  tier's lowest thinking (its name says low thinking, not none). The
  picker and ACP list ten points: lowest 1.0, low-low 1.1, low 1.5,
  low-high 1.9, medium-low 2.1, medium 2.5, medium-high 2.9, high-low 3.1,
  high 3.5, highest 3.9. `/model`'s `e` on a tier row cycles .0, .1, .3,
  .5, .7, .9.
- **Wire**: off is `llm.EffortNone`, each dialect's own (agentkit
  v0.49.0): OpenAI and a Messages-API shim `reasoning_effort: "none"`,
  OpenRouter `reasoning: {enabled: false}`, llama.cpp
  `enable_thinking: false` with `reasoning_budget_tokens: 0`,
  Anthropic-compatible no `thinking` block. A model that refuses it
  (thinking-only, OpenRouter mandatory) is learned from the 400 and resent
  at its lowest level, with the once-per-session note (noteOffRefused,
  now for a main value at .0 too).
- **Migration: none of the values.** A saved `.0` (effort.json,
  facets.main.effort, tiers.<t>.effort) keeps its value and now turns
  thinking off: what Carl meant by it, and a value is a number, so there
  is no telling a deliberate `1.0` from one saved under the old rule.
  The first engine start names each such value once on stderr ("dun:
  effort .0 is thinking off now …: /effort 1.0, tiers.low.effort .0")
  and marks effort.json `"scale": 2` (ZeroOffNotice). A legacy provider
  word not yet migrated maps by its meaning: none, off and lowest `.0`;
  minimal and low `.1` (they were `.0`).
- **Rejected**: rewriting saved `.0` to `.1` (keeps the old wire, but the
  value then says what Carl's scale does not); spreading `.1`-`.9` anew
  over the ladder (every saved decimal would move a rung).

## Memory scopes: global, project, session (Carl 2026-12-09)

Carl: "memory: public is weird, we should stick to conventions: global,
project, session". `memory.md`, "Scopes".

- **Three scopes, the convention `/mcp`, `/file` and the switches use.**
  project (the default) and global as before; session is new: the root
  session's `<session>.memory/` (and `<session>.strategies/`), beside its
  log as `<session>.folds/` is, so it goes with `/close`. It is indexed in
  the project's `memories` index rather than an index of its own: it ranks
  with the project's notes, and the store's directory filter keeps another
  session's out. A sub-agent's session scope is its root's.
- **`public` is dropped** from the memory call, `dunctl memory add` and
  the frontmatter. It was recorded and changed nothing locally (USER
  2026-10-21); with raglit it chose the layer a note uploads to; now
  every note goes to the private one. An old note's `public` line is
  read and ignored, except that a void still forgets the note from the
  public layer it was uploaded to.
- **Remembering asks where** (Carl: "when you want to remember something,
  it's like: project wide? user wide? session wide?"). When the person
  asks dun to remember (`/remember`, a trigger's fork, or the model's
  `dunctl memory add` in a person's turn whose latest message asks to
  remember), dun asks "yes, for this session / this project / everywhere",
  project recommended, through the session's Ask as the file-access
  question does. A note the model saves on its own, a sub-agent's, and a
  session with nobody to ask are not asked: the call's scope stands.
- **This reverses USER 2026-10-19's reply**: a "remember I want…" no longer
  saves a private note with a reply telling the user to move it to
  `~/.dun/AGENTS.md` by hand. "Everywhere" saves a global note marked
  important, which the standing list names in every session's system
  prompt. The old rule's concern was a model-inferred pinned entry; here
  the person chose everywhere, so the entry is theirs. Chosen over
  appending to `~/.dun/AGENTS.md`: dun does not write the person's
  hand-edited file, the note can be undone with `/memories rm` or
  `unimportant` and keeps its attestation log, and the list is capped and
  costs a line an item rather than the text in the rules budget. The
  price: the list shows the item's name, and the model reads the detail
  before it acts on it.

## /file filters as you type (Carl 2026-12-09)

Reverses USER 2026-11-06 ("we should HAVE to type "/" to search"). Bare
letters as row keys (g/p/s, r/w) made /file the one switch list that did
not filter, and typing a name did nothing visible. Now it filters as the
others; the row keys moved to ctrl (ctrl+g/p/s scopes, ctrl+r read only,
ctrl+w read and write), and enter on a row opens a picker for scope ×
mode and on/off (internal/tui/filepick.go). A filter starting with `/`
or `~` is still a path that enter adds, so the filter and a new path are
one field. Keys checked: ctrl+r is used only in whoview; ctrl+s reaches
the app because raw mode clears IXON. Details in `ui-decisions.md`.

## The quiet wake reviews open work only (Carl 2026-12-09)

- **What.** Narrows USER 2026-11-07 (the delayed settle). The quiet wake
  is for reviewing plans and work that are open and inactive while the
  person is idle, not a check after every tool-using turn. The person's
  turn that used tools still makes the session eligible for one settle,
  but the timer runs only while work is open (`settleOpen`,
  internal/harness/settle.go): a plan node ready or doing that no child
  works (the main agent's own count as worked while one of its jobs
  runs), a blocked node, or news queued that no turn has read. A tool
  turn that leaves none arms nothing; the settle prompt names what is
  open.
- **When it is checked.** Both ends. As any turn ends while the session
  is eligible, so a job's wake turn that leaves a node stalled arms it;
  and as the timer fires, because state moves in two minutes (a child
  takes the node, the person closes it from another client). Nothing open
  at the fire: no wake, nothing owed, still eligible. Firing ends the
  eligibility, so it stays once per user message.
- **Presence from every surface.** Control `presence` restarts the timer
  from the TUI (keys, paste, wheel), webterm (it runs the TUI in a pty),
  the web and mobile client (typing, scrolling, focusing the composer, the
  app becoming active; while idle) and the ACP bridge. ACP has no
  keystroke stream, so anything the editor sends for the session counts:
  a prompt, a cancel, a permission or form answer, a config change, a
  `session/load`. All throttled to one every 10 s.
- **A settle turn starts no /until run** (`untilTurnBegin`): the person
  did not ask for it. Inside a running run it counts as the run's turn.
- **Kept.** The delay (2 minutes; `--settle-delay`, `DUN_SETTLE_DELAY`,
  0 is off), main agent only, interactive only, the report in context,
  the prompt dropped at the next turn, the owed sidecar and resume note.
  The delay is unchanged: what this narrows is when a settle is worth
  its cost, not how long a reader needs. Settle yield is still
  unmeasured (attention.md, "Measurements").
- **Not done.** The plan notifies of attention.md §2 (a node ready with
  no owner, a node blocked, the plan done) are still not built beyond
  `planFromChild`; the settle reads those states instead. turn_state's
  `notes_waiting` (news held while idle) is not set by the engine as of
  this change, so held news is open work only while it is queued.

## dun msg survives a dund restart (Carl 2026-12-09)

"We should make those more durable." Reverses the owner's rule of
2026-11-04 that `dun msg` listeners live in dund's memory only, which
recorded no reason; under it every dund restart or upgrade ended every
listener and lost the messages queued for it. mcp-and-tools.md, "Messaging
from a shell", has the mechanism.

- **Mailboxes on disk.** One file a listener in `<dund dir>/mailboxes`,
  written with `writeFileAtomic` like the registry and `peer-done.json`:
  the owner, name, token, the next seq and the messages not yet acked. A
  file a box, not one file for all: a busy box's writes do not rewrite
  the others'.
- **Acked, not sent, is delivered.** A message queued to a connection can
  die in dund's write queue or the socket, so dund keeps it until the
  listener acks its seq (`msg_ack`), and a listener that comes back sends
  `after`, the last seq it printed, for the ack that was in flight. With
  both, nothing is lost and nothing printed twice. A client that does not
  ack (before this) has its messages dropped once queued, as before.
- **The server restores the registration; the client reconnects.** dund
  loads the boxes, unheld, so a message sent while the listener is away
  waits and `--as-token` keeps working; the client redials and takes the
  name back with its token. The filters a listener has are only its name,
  so the box is the whole registration. Not client-only: a message sent
  between the restart and the reconnect would have nowhere to wait, and a
  new token would break scripts holding the old one.
- **Only a restart keeps a name.** A listener that stops while dund runs
  ends its name and file, as before. dund keeps a box when its connection
  closes while dund stops (`stopReason`, `Close`); an upgrade's exec keeps
  every file without closing anything.
- **Bounds.** 200 messages a box (unchanged, the oldest dropped with a
  notice), 24 hours a message, and an hour for a kept box's listener to
  come back. The client redials the socket for 10 minutes, without
  starting dund: a dund stopped on purpose stays stopped.
- **No version bump.** New optional fields and a new command, which
  proto.Version's rule says older peers cope with.

## /session-review (Carl 2026-12-09)

"I do like skill extraction, perhaps a /session-review that ends with the
breakdown that I commonly need to write to improve the thrash and churn."
aw4 i_1m9e5hwka46hwq6s7rg3z9. docs/lean.md "Session review" has the
mechanism.

- **Facts before the model.** The counts (fail streaks, repeated
  failures, failing runs, loop cuts, edits undone or redone, retries,
  timeouts, stretches with no file change, each turn's calls, tokens and
  time) come from the log with no model call, and the model is given them
  with the transcript around them. A model asked to find thrash in a raw
  transcript has to count first and counts badly; given the episodes, it
  explains them. The facts are also in the saved review, so a review whose
  prose is wrong still holds what happened.
- **Reuse, not new detectors.** The fail streak is skill extraction's
  churn (3 in a row, `skillTarget`); a test run is the fold's `testCmdRe`;
  a failure is `ToolFailed`; a repair is `repairNoticeTags`; a loop cut is
  the loop guard's own refusal. The live detectors (the loop guard, the
  fold's thrash warning) watch a turn as it runs and do not read a log, so
  the log-side ones are new code, with those definitions.
- **From the log, not a live turn.** A review of another session, or of
  this one after a resume, has only the file. The log loses a folded
  span's calls (the fold keeps a summary); the facts say how many folds
  there were rather than guess. Recap archives are read: a recap keeps its
  span whole.
- **The session's model.** The `review` side call defaults to the
  session's model, not low: the person asked for it, it runs once, and it
  judges a whole session. Its input is bounded to half the window, so it
  fits that model.
- **Extraction stays the person's.** The review's `[skill]` items are
  listed with numbers; `/session-review extract <n>|all` sends them through
  skill extraction (its checks, drafts and stats, trigger `review`).
  Nothing is drafted unasked: a review proposes, and a draft is still the
  person's to approve. A follow-up command, not a question: a question
  would hold an ACP editor's prompt and the TUI's input while the person
  reads the review.
- **Saved beside the session**, `<session>.reviewN.md`, numbered as the
  recap archives are; `/close` removes them with the session, a prune
  does not (as the other sidecars).
- **skills.extract stays off by default.** The docs call churn the
  recommended setting, and the question was whether to make it the
  default. Not now: Carl made off the default on 2026-12-01 until the
  stats (`skill_extract` ledger lines, `/usage`) say what extraction costs
  and how often it fires, and no such reading is recorded yet. Turning it
  on would start side calls, and drafts with their notices, in every
  session and in the benchmark runs, unasked. `/session-review extract`
  is the way to extract on demand meanwhile; the default is worth revisiting
  once the ledger has a month of churn-mode sessions.

## Project identity: git repo, then dir; groups and relink (Carl 2026-12-09)

Reverses the cost USER 2026-10-22 accepted ("a moved repo gets a new id and
its old state is orphaned", mcp-and-tools.md, "Project registry"). Carl:
"relink is good — perhaps even using something like an alt grouping, like
git repo, and fallback to dir if missing, also allowing multi-groupings
(assign a dir to a group)". Code: `internal/project/identity.go`,
`relink.go`, `group.go`; `cmd/dun/projectscmd.go`.

- **Resolution order**: a group assigned to the directory or an ancestor;
  the repo's root commit (`git rev-list --max-parents=0 HEAD`, first line,
  as raglit's project id; cached in the registry, checked with `cat-file`,
  since rev-list walks the whole history); the path, for a directory that
  is not a repo with commits. A key names a minted id, so ids stay
  readable and every existing id keeps its files.
- **Two clones share the project** (Carl's "group by git repo"). What a
  person learns about a repo (memory, strategies, settings, sessions) is
  about the repo, not one checkout of it. The stores that name a path stay
  per checkout, by the mechanism linked worktrees already had: the first
  checkout seen is the id's home; any other writes its switches (so
  `paths.json` grants on its own absolute paths), `acp.json` and
  `dun.local.json` to its overlay, which wins on read, and puts session
  worktrees in `overlays/<clone>/worktrees/` (a worktree belongs to one
  clone's `.git`, and its mount links point at that clone's siblings).
  Sessions in two clones at once share the sessions directory as two
  sessions in one checkout always did. Prune lists a clone's own `git
  worktree list`, so it never sees another clone's trees.
- **A moved home is taken over.** When the home path is gone, the checkout
  that finds the id by its key, with no overlay of its own, becomes the
  home (said once), and `git worktree repair` reconnects the session
  worktrees. A clone that already has an overlay does not take over: its
  own switches would be lost.
- **Migration, once.** A key dun has not seen adopts the id the directory
  had by path, and says so on stderr; nothing moves. A checkout whose own
  id holds state, when its repo's key names another id, keeps its own and
  is told so (once a process) with the two ways out: group it to keep it
  apart quietly, or relink once one side is empty. Two non-empty states are
  never merged, by migration, group or relink.
- **Relink.** `<old>` is an id or the path it was registered under. To a
  directory: the registry maps the directory's path and key to `<old>` in
  one atomic write; an empty id the directory had meanwhile is dropped. To
  an id: each store (`project.Stores`: `projects/`, `sessions/`, `memory/`,
  `strategies/`, `dund/rag/`) is renamed under the registry lock, after a
  journal (`$DUN_HOME/relink.json`) is written and before it is removed;
  the next dun to take the lock finishes a journal a crash left, every step
  skipping what is done. **Refused while dund runs**, not routed through
  it: dund holds an id's rag indexes open and its sessions hold the id, and
  a relink is rare enough to ask for a stop. No protocol change.
- **Groups.** `dun project group <dir> <name>` (`--clear`, `groups`). A
  new group takes the project of the checkout it is first assigned to; one
  assigned inside a repo (a monorepo part, a linked worktree) starts its
  own and leaves the repo's path record alone. Session worktrees of a
  grouped part stay the repo's: they are made from the repo root.
- **Costs.** Two repos whose root commits are equal (an identical first
  commit by the same author in the same second, or a fork) are one project
  until grouped apart; tests that build two repos give each its own first
  commit. A HEAD on an orphan branch (gh-pages) is another root. An older
  dun rewriting the registry drops `keys`, `homes`, `groups` and `roots`;
  the next new dun re-adopts by path.

## The legacy profile is removed (Carl 2026-12-09)

Carl: "lean.vLATEST => default -- we should remove the old default and keep
the swapping system for A/B testing of new things." aw4
i_1m9e5hxf171rsbvkx56y3k.

- **Already done before this** ("Legacy profile removed", 2026-11-30, and
  the retire-select and retire-delete merges): every legacy spelling
  refused, the legacy tools, prompt, gates, asks ledger, plan nudges and
  Config.Lean deleted, the harness tests on lean, mcpshell and eval gone.
  There was no separate inventory file; that work was the list.
- **Removed now**: the lean flag the profile had become (`ProfileName`,
  `LeanFor`, `mcpserver.LeanProfile`, `ResolveProfile`); the legacy agent
  tool's leftovers: `spawnAgentFor`'s plan node (`planCanAssign`,
  `planAssign`, `planBrief`, `planFix`, the `agentNo*` refusals, the spawn
  queue's node), `subAgent.peek`, `memoryCall`, `childPlanNote`.
- **The mechanism kept**: profiles by name (`profiles`, `ProfileNamed`,
  `ProfileWanted`, `ProfileFor` in internal/harness/profiles.go), `--profile`,
  `DUN_PROFILE`, and the aliases `lean`, `--lean`, `DUN_LEAN=1`. The name
  is in the session's meta (`profile`) and fixed at start: a resume keeps
  its own and says so on stderr when another was asked; a meta whose
  profile has since gone resumes under `default`, said. A candidate for an
  A/B arm is a new name in `profiles` and the code that reads it. dund
  checks `--profile` by the same resolution.
- **A legacy request is refused, not fallen back**, as on 2026-11-30 (D3,
  Carl: "drop"). A silent fall-back would let a baseline arm that asked for
  legacy record lean results under the legacy label: the A/B mechanism
  must not swap an arm. The refusal is one line and names the fix.
- **Saved legacy sessions** still load: they resume under `default`, with
  the plan import, the model's note and the UI line (docs/lean.md
  "Resuming an old session"); clients still draw the old tool calls.
- **Harbor**: since 2026-11-30 a run naming no profile got the old mode's
  PATH (dun's dir on the model's PATH, dun run by name) while the binary
  ran lean. `old_mode` now means an explicit legacy spelling only.
- **Kept, legacy-shaped but shared or still read**:
  - `SessionMeta.Lean` and `FromLegacy`, legacyresume.go and its tests,
    `TestLegacyHistory_WireEveryDialect`, the clients' renderers of the old
    tools: they load old sessions.
  - The `agent:N` plan owners (`planOwner`, `planAgentNum`,
    `planRelease*`, `ReleaseOnView`, `planOwed`, `owed`,
    `planBlockedByAgent`, `planTellKeyed`'s children): nothing makes one
    now, but an old plan the import refused keeps them, and plan_test and
    agentblocked_test build graphs with them. Removing them is its own
    change.
  - Plan mode's stored `mode`/`approved` (plan.json, `PlanSnapshot`, the
    TUI): read from old plans; `/plan mode` answers that it was removed.
  - netwait.go: off (`netWaitOn`), kept until it resumes a lean step
    (its own comment).
  - The taskgraph store and `planCall` in tests: lean's plan file is
    backed by the same store.

## /loop gates (Carl 2026-12-09)

Carl: "/loop needs to support bash gate. something that runs the cmd and
if is successful it triggers the llm side of the loop w/ a reference to the
last command's exec out dir if the output is large, otherwise, it supplies
the output as a part of the llm trigger". docs/scheduling.md "Gates" has
the mechanism.

- **dund runs the gate, before the firing**, so a closed gate costs no
  engine start and no model call. As the person, `bash -c`, in the
  session's workspace, stdin /dev/null, output combined in order.
- **Time limit**: 5m, and under half a fixed loop's interval (a 1m loop:
  30s). Half, not "a little under": the firing still needs its turn inside
  the period.
- **Closed** (non-zero, or timed out): the run is skipped silently, the
  loop moves on by its interval. A self-paced loop retries after the last
  `dunctl loop next` interval, else 20m: the model's own pace is the best
  guess at how often to look, and an unpaced loop gets the default it
  would get anyway. The skips since the last firing and the last result
  are kept and listed.
- **Open**: the output goes in the message. Whole up to execInlineMax;
  past it clipped by `harness.CapExecOutput` (exec's own clip, its note and
  the one-long-line advice) and saved as `gate-<loop>-<run>.out` in the
  session's `dun-jobs/<session>/` dir (`harness.JobsDir`), which the model
  reads with no grant. The newest 5 per loop are kept.
- **No code moved.** The brief asked to move the clip and the path
  derivation out of harness so dund need not import it; dund already
  imports harness (`SessionFile`, `PersonText`, …), so it calls the two
  exported functions instead. One copy of each, no new package.
- **A person sets a gate, or the model on its own loop.** A person sets it
  with `/loop --gate` or `/schedule edit <id> --gate`; the model with
  `dunctl loop gate '<cmd>'` (`loop_ctl`, `""` removes), recorded against
  the asking session's own last-fired loop. Every entry keeps who set it
  (`SchedEntry.GateBy`: `person` / `model`; a save from before provenance
  reads as the person's — the safe reading), and **a person's gate stands
  against the model**: `loop_ctl` carrying a different gate or a clear is
  refused (`harness.ErrLoopGate`) and the entry is left as it is. The
  other loop verbs (`ls`, `next`, `stop`) still refuse a `--gate` flag,
  pointing at `dunctl loop gate`. Where a model-set gate *runs* — inside
  the session's isolation rather than on the host — is still this
  decision's open part, aw4 i_1m9efm0j89qb0danfzq8th: dund runs every
  gate on the host, as the person, in the session's workspace, whichever
  of them set it.
- The workspace, not a dun worktree: dund knows a session's worktree only
  from a live engine's events, so a gate would run in different places
  across a dund restart.

## Scope words: session, project, global, everywhere (Carl 2026-12-09)

- **What**: the file-access question's options are "yes, session", "yes,
  project", "yes, global", "no"; the expand question says "at project
  scope" (fileperm.ScopeWords) and the grant's note says what it opened
  and at which scope; the memory where question's options are "session",
  "project", "global". /file already said session, project and global.
- **Why**: Carl: "for this project should be project, we have the same
  thing: session, project, global". Three names for one axis, and an
  expand question that said only "at the same scope", let a directory
  typed after "yes, for this project" (in ACP) read as a global grant; the
  next session in another project asked again.
- **Compatibility**: the old labels still read as answers (fileperm's
  oldAllow, memory.ParseWhere), and fileperm.IsAllow takes either option
  set, so a replayed transcript or an older engine behind a newer client
  still works.

## ACP file permission: unique kinds, scope in the form (Carl 2026-12-09)

- **What**: over ACP the file-access allow question is three options,
  one per kind: "Allow for this session" (`allow_once`, yes, session),
  "Allow always (every project)" (`allow_always`, yes, global), "Deny"
  (`reject_once`, no). The form after it (the expand or write question)
  has a `scope` field, session / project / global, defaulting to what the
  permission said; a different pick goes with the answer as
  `<answer> — scope: <scope>`, and the harness re-scopes the grant by it
  (`fileperm.CutScope`, `harness/fileaccess.go`). A form's `answer` value
  that is none of its options is typed words, taken as the answer when
  the question takes words (`other` still wins). `DUN_ACP_TRACE=1` logs
  the keys of an accepted form's content and the kind of each value,
  never the text.
- **Why**: Carl, in IntelliJ, clicked "yes, global", then typed
  /Users/…/src into the expand form; the project's paths.json got the git
  root, the form's default. Two editor behaviours are suspected, neither
  seen (the trace logs no params, and answers are not kept): (1) the
  editor collapses options by kind, and "yes, project" and "yes, global"
  were both `allow_always`, so it sent the first, project; (2) the typed
  text did not arrive as `other`, likely in the enum field itself, which
  `elicitAnswer` dropped as not an option, falling back to the default.
- **How the scope travels**: the harness asks two questions in sequence
  and blocks on the first, so the bridge cannot hold the allow answer
  until the form returns; nor does the harness know its client. The
  bridge remembers the scope it sent for the allow question and offers it
  as the follow-up form's default; the answer carries a change as a
  suffix the harness reads. The TUI's options, questions and answers are
  unchanged; it never sends the suffix.
- **Limits**: an editor without forms has no project scope from ACP
  (allow always is global, and says so). With forms, when the expand
  question has a single choice it is not asked, so allow always stays
  global. A follow-up answered after a permission answered elsewhere (the
  TUI) has no scope field.

## Multi-host: peer dunds, stage 1 (Carl 2026-12-09)

Design: aw4 i_1m9ekyymv4zhqswrm8y6h1 (with its transport revision and
Carl's decisions); docs/multi-host.md has the mechanism. Stage 1 is
connect and pair; addressing (`<dund>:<id>`) and `/dund transfer` are
stages 2 and 3, on the same link.

- **The person makes the path; dun runs no ssh.** `dun dund connect
  <host:port>` dials `/peer` on the other dund's existing web listener (an
  ssh -L/-R forward, a VPN, a LAN address). One WebSocket carries both
  directions, so a one-way forward is enough.
- **/peer is open in dundapi, authenticated by its own handshake**: no
  cookie, no bearer. A request with an Origin header (a browser page) is
  refused.
- **Each dund has a name and an ed25519 key** in its state dir
  (`dund/name`, `dund/peer-key.pem`, 0600, made at first start). The name
  defaults to the host name's first label, and is a host label: never a
  `:`, which stage 2 uses in `<dund>:<id>`.
- **The pairing code is derived from the transcript, not sent**, with the
  dialler committing to its nonce first (a SAS with commitment). A
  middleman gets different codes on its two sides and cannot grind one to
  match; typed codes are rate-limited (5 attempts per remote host per 5
  minutes; a wrong code counts against every host with a pairing waiting),
  and expire in 5 minutes. Considered: a code made by one side and sent in
  the clear, which a middleman relays unchanged; a PAKE, which would also
  let the dialler verify the approval, and is more than stage 1 needs. The
  dialler instead shows the other side's fingerprint, to check against
  `dun dund status` there.
- **Every connection after pairing is mutual challenge-response**: each
  side signs both names, keys and nonces with its role. Nothing
  replayable is kept or sent. An unpaired key gets only the pairing
  handshake.
- **Name collisions (Carl)**: the first dund to hold a name keeps it; a
  later one is recorded as `name-2`. The suffix is local to the recording
  side (each side names its own peers, and stage 2 addresses by the local
  name); `claims` keeps the name the peer gives itself. A peer named as
  this dund is suffixed too.
- **Only the dialler redials** (backoff 1 s to 1 min): the tunnel may only
  go one way. A newer connection from the same peer replaces the older.
- **The version rule applies to the link**: `peer.hello` `{name, build,
  v}` is answered at any v; a peer of another v is "linked, needs
  upgrade" and every other request either way is refused. The envelope
  (`id`, `re`, `type`, `body`, `error`, `more`) is fixed across versions.
- **The pending-pairing notice** goes to every client of the dialled dund
  as a session-less notification (kind `dund_peer`), shown by the TUI; the
  web app does not show it yet. `status` and `peers` list waiting
  pairings too.
- **Unpair** removes the record and closes the link at once. The other side
  is not told; its redials are refused until it pairs again.

## /context over ACP (Carl 2026-12-09)

- **What**: `/context` is in the engine's command list (enginecmd
  OwnCommands), so an ACP editor is offered it with config and config
  loops. The engine routes it (routeSlash): bare, control `context`, one
  control event of text (cmd/dun/contextview.go: the window used of its
  size, the prompt budget and the response's reserve, the system prompt
  and its parts, compactions, recaps and truncated tool results since the
  engine started, the settings in force); config, `ctxconfig`; config
  loops, `loops`.
- **Why**: Carl: "why can't I edit context in ACP? /context is missing".
  It was a TUI command: an editor sees only the engine's list.
- **The TUI keeps its own**: the screen, the picker for bare config, and
  the ctxconfig and loops controls it sent before (engineSlash, tuiRuns,
  contextSlash), not the slash line, so an older engine still takes them.
  The engine's list names each command once: /context is no longer in the
  TUI's own table (TestTUIDoesNotShadowEngineCommands), and allSlash lists
  it from this build's list until, or unless, the engine's has it.
- **The counts are the engine's**: the TUI counts compactions, recaps and
  truncated results from the events it saw; the engine counts the same
  events as it writes them (emitter.ctx). Both start at zero with their
  process, so the two can differ after a reconnect.
- **Left as they are**: other TUI-only commands an editor cannot reach
  (/usage and its spend control, /model caps|probe) are left as they
  were.

## dund's own slash commands (Carl 2026-12-09)

- **What**: dund has slash commands of its own, for what is its state and
  not one engine's. It lists them in its `hello` reply (`commands`, the
  engine's `CommandSpec`); a client runs one with `dund_command {line}`
  in the session's envelope, and dund answers that connection with
  `dund_reply {text}`. The first two: `/sessions` (the TUI's screen as
  text, `sesslist.LiveText`) and `/persist [on|off|status]` (the same
  `SetPersist` the TUI's `persist` frame calls). The ACP bridge offers
  them after the engine's and routes a prompt naming one to dund.
- **Why**: i_1m9eq7fc64n9shdxsafvrg. Nine of the TUI's commands are dund
  operations (sessions, who, ps, dund, upgrade, persist, resume, new,
  reconnect); an editor or the web app sees only the engine's list, and
  the engine cannot run them (its `slash` runs in the engine).
- **In hello, not the snapshot or an event**: the list is dund's, the
  same for every session, and fixed for a build. Every client link says
  hello first (the bridge at open and at each reconnect), so the list is
  there before the first snapshot, and a restarted dund's new list comes
  with the reconnect's hello. A snapshot is sent only on a gap, and an
  event in each session's log would repeat dund's list per session.
- **Text, by the request's id**: a dund command's answer goes only to the
  connection that asked, matched by its id, not to the session's log:
  the other clients did not ask, and an engine command's reply still
  answers the oldest engine command waiting. The answer is text because
  every client can show text; a client with a screen for it (the TUI)
  keeps the screen.
- **No version bump**: a new frame type and an optional field
  (`docs/event-protocol.md`). A dund older than this lists none, and a
  client then offers none and sends none.
- **Precedence**: the engine's list first. A name both have is the
  engine's; dund's goes unoffered. A skill gives way to both.
- **Persist over ACP**: the same setting, a different effect. A TUI's
  `/exit` stops the engine unless the session persists; an editor only
  detaches, so its engine ran on anyway until the 30-minute idle stop.
  For an editor, persist keeps it past that stop. dund's reply says both.
- **The TUI**: keeps its own `/sessions` screen and `/persist` (its
  `persist` frame and its words, which speak of `/exit`). The screen and
  dund's text share their rows (`sesslist.LiveHeader`, `LiveRow`,
  `LiveDetail`), so the table has one layout.
- **The other seven**: each is an entry in `dundCommands`
  (`internal/dund/commands.go`); clients offer it with no change. `/who`
  and `/ps` are text over state dund has (`Peers` and `Listeners`,
  `Procs`); `/dund` (peers, connect, pair, unpair, name) is text over
  `DundPeer`; `/reconnect` is `Restart` on the session, whose engine
  events every client follows already; `/upgrade` (status, now, on, off)
  is the upgrade state and `UpgradeNow`, though installing the pinned
  tools stays the client's. `/new` and `/resume` switch the asking
  client to another session: dund can create or find it, but the switch
  is the client's, so they need a `dund_reply` field the client acts on
  (the session to open), not only text: added when the first of them
  comes.

## /model and /usage over ACP (Carl 2026-12-09)

- **What**: `/model` and `/usage` are in the engine's command list
  (enginecmd OwnCommands), as `/context` is, so an ACP editor and the web
  app are offered them. The engine routes them (routeSlash). `/model`:
  bare, every role's model and where it came from, and the role table
  (what each request runs on now, effort wanted and sent), one control
  event of text (cmd/dun/modelview.go); caps and probe as before
  (capscmd.go); `<name>`, `<provider> <name>`, `use [<role>]
  <provider>/<id>`, each with `--session`, set a model. `/usage`: bare,
  the session's tokens, side calls, cache, cost and limits, and this
  month's spend and budget (usageview.go); spend with an action is the
  `spend` control the TUI's Spend tab sends; bare spend, repairs and perf
  are text. The repairs and perf text is the stats ledger's
  (internal/repairs, ~13 ms); perf leaves out frame times and the
  session's command times, which only a TUI has.
- **Why**: issue i_1m9eq7fc64n9shdxsafvrg: TUI-only commands that are the
  engine's or the session's config, out of an editor's reach.
- **One writer of a pick**: the TUI saved /model's choices itself
  (cfg.Use, SetFacet, SetTier, SaveConfig). Both now save through
  `dunconfig.ApplyProviderOp` op `use`, which the web's provider control
  already used; it takes a tier (its effort kept), a role with no provider
  (main's), and the running provider not yet saved (its URL and key). The
  TUI still calls it itself, not through the engine: /model has to work
  when no engine can start (no model chosen yet), the reason
  ApplyProviderOp says it is the one implementation for both.
- **A switch of main from the engine** is a `move_request` with the model
  and URL: dund sets `--model` and `--url` on the session's flags, as
  `switch_model` does, and moves the engine at its next idle (no turn,
  question, job or sub-agent), so a running turn is not cut; clients see
  a model switch. The TUI keeps its own restart (`restart`), which clears
  its screen for the new engine at once.
- **The editor's model select** (internal/acp/config.go) stays: it is the
  session-only switch (`switch_model`), refused while a prompt runs. The
  slash form also saves the default and waits for idle instead of
  refusing. Either way the new engine's settings event updates the select
  (config_option_update); neither duplicates the other's list.
- **The TUI keeps its own**: the roles window and picker, the stats
  screen's tabs (engineSlash hands them to modelSlash and usageSlash;
  tuiRuns lists them once, from this build's list until the engine's has
  them). /model caps and probe go as the slash line, the spend actions as
  the `spend` control, which every engine takes. paletteFirst keeps
  /login, /provider, /model at the top of the palette, now that /model is
  an engine command (listed first in its group otherwise).
- **spend login** is answered with the terminal command (`dun spend
  login`): the Console login opens a browser or reads a pasted code,
  which neither an engine nor an editor's prompt has.

## /config and /status over ACP (Carl 2026-12-09)

- **What**: `/config` and `/status` are in the engine's command list
  (enginecmd OwnCommands), as `/context`, `/model` and `/usage` are, so an
  ACP editor and the web app are offered them; routeSlash routes them.
  `/config`: bare, the session's model settings as one control event of
  text, the rows the TUI's /config appends (provider, address, model,
  key set or not, the config file; cmd/dun/configview.go). `/status`:
  bare, this session as text (cmd/dun/statusview.go): the engine's build,
  the workspace, the model and its effort (and the level sent, when the
  clamp moved it), the tools and what they cost in every request, the
  context before you type, the session's spend, then each server, skill
  and rules file, the TUI's /status rows from the harness.
- **Why**: issue i_1m9eq7fc64n9shdxsafvrg, as for /model and /usage.
- **/config reset and effort**: `/config reset <role>` and `/config effort
  <tier> <value>` are the TUI roles window's `x` and `e`, so an editor can
  do what the window does. On /config, not /model: /model picks a model,
  and these change a saved setting beside it; /config was the settings'
  command and had no forms. The value is a decimal (.0 to .9), a level
  word (saved as its decimal) or default, as the tier's `effort` in
  config.json takes it; e still cycles the decimals.
- **One writer**: `x` and `e` wrote config.json themselves (SetTier,
  SetFacet, SaveConfig), the follow-up e5ae6f19 left. They, the TUI's
  /config forms and the engine's now save through
  `dunconfig.ApplyProviderOp`, new ops `reset` (a role or a tier) and
  `effort` (a tier), with `ErrAlreadyDefault` and `ErrTierNoModel` for
  the answers each client words itself. The TUI calls it directly, as for
  /model's picks: it must work when no engine can start.
- **The TUI keeps its own**: /config appends its settings and saves its
  forms itself (configSlash), /status its splash's rows (statusSlash);
  engineSlash hands them over, and tuiRuns lists them once, from this
  build's list until the engine's has them. paletteFirst keeps /config
  after /help in setup, where it was as the TUI's.
- **The build**: the engine's /status says the engine's build; only the
  TUI knows its own. The TUI's /status says its build, and the engine's
  beside it when they differ (the ready event's version), so a skew is
  visible where both are known.

## /who, /ps, /dund, /reconnect from every client (Carl 2026-12-09)

- **What**: four more of dund's own commands (`dundCommands`,
  `internal/dund/commands.go`), each answered with text: `/who` (this
  session, its sub-agents, the other live sessions and the `dun msg`
  listeners), `/ps` (`dun ps`'s table, one reading), `/dund [peers |
  connect | pair | unpair | name]` (the peer dunds) and `/reconnect`
  (`Restart` on the session, its flags kept). An ACP editor and any
  other client that reads dund's hello offer them with no change.
- **Why**: i_1m9eq7fc64n9shdxsafvrg, the next of "the other seven" in the
  entry above. They are dund's state (its Peers and Listeners, Procs, peer
  links, the session's engine), so dund runs them, not the engine.
- **One text per screen**: the TUI keeps its screens, and each screen and
  dund's text share their parts. `/who`'s rows move to sesslist
  (`WhoSession`, `WhoAgent`, `WhoListener`, the counts; `WhoText` is the
  text), as `/sessions`' did. `/dund`'s words move to dundpeer
  (`FormatPeers`, `FormatConnect`, `ConnectDone`, `ParseSlash`,
  `SlashUsage`): the CLI, the TUI and dund say the same. `/ps`'s reading
  moves from dundcli to a package of its own, `internal/pssample`
  (`Read`, `Cache`, `View`, `Render`, `Sampler`), because dund cannot
  import dundcli (dundcli builds dund); dundcli keeps `PSView` and
  `PSSampler` as aliases, so psview and the TUI did not change.
  `compactDur` and `compactTokens` are `numfmt.MinSec` and `KTok`.
- **Server, not Service**: `RunCommand` moves to the Server, and a
  command gets a `cmdCall` (service, server, caller, session): `/dund`
  needs the server's peer ops and `/ps` its retrieval, both set on the
  Server by dundcli (SetPeers, SetRag).
- **/who's sub-agents**: dund kept only the working ones (for `busy` and
  holders). The session now keeps the engine's last `agents` list whole,
  with its time (`agentList`, `agentsAt`), so `/who` shows idle ones too
  and counts a working one's time on, as the TUI's tree does.
- **/ps waits a second**: CPU and IO are rates, so a reading compares two
  process tables a second apart (pssample.Window). Each `/ps` takes its
  own window rather than rating against the last `/ps` minutes ago,
  which would average over the gap. The answer is within the bridge's 3 s.
- **/dund connect answers at the code**: the CLI's connect waits for the
  pairing to finish (up to the code's 5 minutes); a prompt cannot. dund's
  answer is the first reply (the code and the other dund's key), and the
  pairing waits on in dund; `/dund peers` shows the link, and dund's
  `dund_peer` notice reaches every client. A dund that does not answer
  in 15 s gets a reply saying so; the dial goes on.
- **Wrong words and failed ops are text**: `/dund frob` is the usage and
  `/dund pair <wrong code>` is the error, as text, as `/persist maybe`
  is. An error ack stays for a command that cannot run at all (no such
  session).
- **/reconnect does not wait for idle**: the TUI's does not either; the
  person asks for it when the engine is stuck or gone. The reply names
  what it ended (a turn, jobs, sub-agents), from the same `holders` the
  upgrade's move uses.
- **No name clash**: none of the four is an engine command (enginecmd
  OwnCommands, cmd/dun's list); a bridge test pins it against
  OwnCommands. Three of the nine are left: `/upgrade`, `/new`,
  `/resume`.

## /upgrade, /new, /resume from every client (Carl 2026-12-09)

- **What**: the last three of dund's own commands (`dundCommands`;
  `internal/dund/cmdupgrade.go`, `cmdsession.go`). `/upgrade [now
  [--force] | off | on | --channel=release|source]`: dund's build and
  this session's engine's, the pending upgrade, each tool against its
  pin; `now` restarts dund into the pending upgrade or moves this
  session's older engine. `/new`: a fresh session in this workspace.
  `/resume [id]`: bare, this workspace's sessions as text; with an id,
  that session, adopted from its session file when dund does not have
  it. The TUI keeps its own three (its `/upgrade` screen, its picker).
- **Why**: i_1m9eq7fc64n9shdxsafvrg; with these, every TUI-local command
  that is dund's reaches an editor. The pending upgrade, the builds and
  the sessions are dund's state.
- **Tools stay a client's step**: dund reports the tools (`dun tools
  --json` from its own binary, as the TUI runs it) but does not install
  them. A download or `go install` runs for minutes and its failures are
  read in a terminal; an editor's prompt would wait on it (the bridge
  ends the prompt after 3 s) and dund restarting after it would cut the
  editor's link. The reply names `dun tools --upgrade`, `dun doctor
  --fix` and the TUI's `/upgrade now`. `--channel=release` does install
  (the release over dund's own binary), because that is what moves dund
  to a release, and makes the move pending rather than immediate.
- **The reply before the restart**: a command can act after its reply is
  queued (`cmdOut.after`, run by the server after `reply`). `/upgrade
  now` asks `UpgradeNow` there; the restart's `Drain` writes every queue
  before dund execs, so the editor reads the answer, then its bridge
  redials as after any dund upgrade. A test's fake upgrader waits for
  the client to have read the reply.
- **off|on and --channel are shared**: the TUI's `upgradeSwitch` and
  `switchToRelease` bodies move to `internal/relswitch` (`Updates`,
  `ToRelease`, `NewSwitcher`), so dund and the TUI say the same; the TUI
  keeps its test hooks (`newSwitcher`, `channelExe`).
- **/new is the TUI's path**: the TUI's `/new` sends `create` with no
  `resume` and no `reuse_idle` (`Service.Create`); dund's makes the
  session the same way, in this session's workspace on its flags, and
  holds it for the asker as `CreateOrReuse` holds a fresh one
  (`reuseHold`), so a plain `dun` starting meanwhile does not take it.
- **`open`, and no switch in an editor**: `dund_reply` gains `open`, the
  session for the asking client to open. A client that can switch opens
  it. ACP has no agent-initiated switch (SDK v0.20.0: `session/new` and
  `session/load` are the editor's requests; no `session/update` asks for
  one; the unstable `subagent` update announces a child session, which
  this is not, so using it would misstate what the session is). Rebinding
  the editor's session id to the other dund session would show one
  conversation under another's id. So the bridge shows the reply and a
  note: the editor stays on its session, the other's id, and how to open
  it (load it in the editor if it loads by id, or `dun --resume <id>`).
  Considered: a `_meta` hint on the message for a dun-aware editor; none
  exists, so it was left out until one does.
- **Bare /resume lists one workspace**: the session's own, saved and
  running, as the picker's first group; `/sessions` is the every-workspace
  live view. An id from another workspace opens when dund has it; one it
  does not is adopted only from this workspace's file, as `session/load`
  does with the editor's cwd.
- **No name clash**: none of the three is an engine command; the bridge
  test pins all nine against `enginecmd.OwnCommands`.

## /skill, /login, /logout, /provider over ACP (Carl 2026-12-09)

- **What**: `/skill`, `/login`, `/logout` and `/provider` are in the
  engine's command list (enginecmd OwnCommands), so an ACP editor and the
  web app are offered them; routeSlash routes them. `/skill`
  (cmd/dun/skillcmd.go): bare, every skill as text with its switch, the
  scope that decided it, its source and the mode; on|off|unset and mode
  switch them (switchOp, the TUI list's); `<name> [text]` is the message
  that uses it (harness.SkillUse), sent back as a prompt event as an MCP
  prompt is. `/provider` (cmd/dun/login.go): each provider, the one in
  use, its address, key set or not, its models. `/logout <name>` forgets
  one. All saves through `dunconfig.ApplyProviderOp`.
- **Why**: issue i_1m9eq7fc64n9shdxsafvrg, as for /config and /status.
- **One /skill in an editor**: the bridge offered its own `/skill` and a
  `/<name>` per skill (docs/acp.md Skills). With the engine's `/skill` in
  the list the bridge offers that one, once; `/<name>` and `/skill <name>
  [text]` for a skill that is on stay the bridge's, because the turn must
  be the prompt's own (a prompt event is a client's to send, and the
  bridge does not send one). Everything else on /skill is the engine's.
  An older engine, whose list has no /skill, still gets the bridge's.
- **The key never travels as prompt text**: a typed `/login name url key`
  would put the key in the editor's chat history, in the slash reply's
  event and in the session file. So `/login [name]` takes the key in a
  form, and a /login line with more than a name is refused: by the bridge,
  which does not send it on, and by the engine, whose reply repeats only
  `login` (slashShown).
- **The form is the engine's question**: `proto.Ask` gains `fields`
  (name, title, description, default, required, `secret`), the smallest
  addition to the question proto. Its one option is `cancel`, no_custom,
  so a client that knows no forms (the TUI, an older bridge, the web app
  today) can only cancel it, never type a key as an answer. The answer is
  a JSON object of the values; for a form with a secret field the engine's
  `answered` event carries `(answered in a form)`, not the answer, so the
  key is not in dund's event ring or any client. The engine asks it like
  `/worktree commit`'s question, through Config.Ask (engineAsk, moved out
  of main.go so a test drives it), from a detached control goroutine.
- **Over ACP**: the form is an elicitation form, the key's field marked
  `secret` in `_meta`: ACP's string schema has no password format, so
  whether it is masked is the editor's. The key field has no default. A
  decline, a cancel or a failed request answers `cancel`, never the
  question as text (the next prompt would be the key). An editor with no
  elicitation is refused by the bridge before anything is sent: run `dun
  login` in a terminal. The trace keeps the form's keys and kinds
  (contentShape), never the values.
- **The check stays**: the TUI's form asks the service for its models
  with the key before it saves; the engine's /login does the same
  (dunconfig.AskModels), saving nothing on a refused key or no answer. A
  service's error that repeats the key (an HTTP 401 body) is scrubbed
  from the reply.
- **Where the key goes**: the form's answer, to the engine; the check; and
  config.json (0600). Not the `answered` event, the slash reply, the
  session file (which keeps `/login` and its reply), the ACP trace or the
  agent's text; tests check each. What we cannot reach: a line typed with
  the key stays in the editor's own chat, and the bridge says so.
- **The TUI keeps its own**: its login form masks the key and opens the
  model picker; /provider, /logout and /skill's list are its own.
  engineSlash hands the four to loginSlash, providerSlash, logoutSlash and
  skillSlash; tuiRuns lists them once; paletteFirst keeps /login and
  /provider first in setup, /logout last, and /skill last in tools, where
  they were as the TUI's. Both paths save through ApplyProviderOp.

## Multi-host stage 2a: sealed link, transports, candidates, hub forwarding (Carl 2026-12-09)

- **What**: the peer layer's foundation (docs/multi-host.md, "Stage 2a"
  and "Bridges"). Every frame after the handshake is sealed end to end; the
  link runs over a Transport interface (WebSocket; hub-forwarded streams;
  a relay seam); each dund announces candidate addresses and either side
  redials, dialling in parallel and keeping the best path; a dund linked
  to two peers forwards a sealed link between them; hello carries caps and
  a protocol range. Not session addressing (2b).
- **Why**: Carl's ground rules (no plain text, verified peers, abstracted
  transport) and his "it would work both directions depending on network
  bullshit"; the transport and NAT notes on issue i_1m9ekyymv4zhqswrm8y6h1.
- **The crypto: a signed ephemeral Diffie-Hellman, not Noise.** Each side
  adds a fresh X25519 key to the stage-1 handshake; both ephemeral public
  keys go into the transcript each side signs with its ed25519 key (as
  TLS 1.3's CertificateVerify and SIGMA do); the shared secret goes through
  HKDF-SHA256, salted with the transcript's hash, into one
  ChaCha20-Poly1305 key per direction; each frame carries a counter the
  receiver must see next. Why not Noise (flynn/noise, XX or IK):
  - Noise's static keys are X25519; ours are the ed25519 keys people
    already approved by fingerprint. Binding them means signing Noise's
    handshake hash with ed25519 anyway, or converting keys, either way a
    second identity scheme beside the one pairing uses.
  - The stage-1 handshake already is a signed transcript with nonces,
    roles and a commitment, which the pairing code needs (the dialler
    commits before it sees the other's nonce). Adding the ephemeral keys to
    it is a small change to reviewed code; Noise would sit beside it, with
    the code derivation and the commitment still ours.
  - No new dependency: crypto/ecdh and crypto/hkdf are the standard
    library, and golang.org/x/crypto/chacha20poly1305 is in a module dun
    already requires. flynn/noise is well made but is one more module, and
    not cached here.
  - The pieces are the textbook ones: ephemeral-ephemeral DH for forward
    secrecy, both identities and both ephemerals signed (no unknown-key
    share, no misbinding), a per-direction key (a frame reflected back
    fails), an implicit-order counter in the nonce and the associated data
    (replay, drop and reorder fail). What it does not give, and Noise XX
    would: identity hiding (the keys and names cross in the clear, as in
    stage 1). That is accepted: the keys are public, and the path is the
    person's.
- **The pairing code commits to both identity keys and both ephemeral
  keys**: it is derived from the whole transcript, and the dialler's
  commitment now covers its ephemeral key as well as its nonce, so neither
  end of a middleman can grind it. A hub that forwards a pairing and swaps
  any key shows two different codes (tested with a middle that keeps the
  identity keys and swaps the ephemerals). Stage 1's derivation already
  covered both identity keys; without the eph in the commitment a middle
  could have ground its own ephemeral after seeing both nonces.
- **Requests survive a path change by id**: the ids are the link's, not
  the path's. Unanswered requests are sent again on the new path with
  the same id, and the receiver answers an id once (in flight: ignored;
  answered: the kept reply, last 1024). Chosen over making handlers
  idempotent: 2b's requests start engines and run commands.
- **One path per link, decided alike on both sides**: the path whose
  dialler says it lost the current one; then the better kind; then the
  lower dialler key; then the later dial. Link ids (sids) in the
  handshake tell a restart (a new link, waiting requests fail) from a
  redial (the same link, another path).
- **Hub policy**: forwards only between two peers it is paired with and
  linked to; the opener names the other by key; the other must take the
  stream (fwd.open answered by it). Read as "both ends asked for that peer
  by key": the target's taking it is its asking, and for an unpaired
  opener it only offers pairing, which its person approves with the code.
  Per opener 30 opens a minute and 16 streams. Hubs are on by default
  (Config.NoForward turns it off); a hub is also discovered: a peer with
  no working direct path is tried through every linked peer whose caps
  have fwd.open.
- **Relay**: a seam only (`ErrRelayPlanned`). Carl: a relay may run on the
  iodesystems hz as a reference deployment of a supported bridge, possibly
  not public; behind a reverse proxy on 443 (WebSocket, TLS ended by the
  proxy), admitting dunds by ed25519 key with an optional allowlist, and
  forwarding only sealed streams. So hub and relay share the fwd.* framing,
  and a relay is a hub that holds no sessions.
- **Candidates**: listener interface addresses (lan, public, overlay by
  Tailscale's ranges or an overlay's interface name), `dun dund address`
  entries (tunnel), the address connect dialled, hubs. No VPN embedded.
  Polled every 30 s.
- **Versions**: hello's `v` became `min`/`max` (this build 2..2; stage 1
  was 1) and `caps`; a request is refused before sending when the peer
  does not serve it. The handshake has its own version (`hs: 2`); a stage-1
  dund is told which side to upgrade.

## Multi-host 2a: pairing fixes after the security review (Carl 2026-12-09)

An independent review of `internal/dundpeer` (ce79b513, a3a945a5,
4524d5b6) found six problems and two for 2b. The handshake is now version
3 (`hs: 3`, `offer: [3]`); a dund on 2a's first build (`hs: 2`) is told to
upgrade, which is fine since that build was never pushed. docs/multi-host.md,
"The handshake (version 3)" and "Limits before and after authentication",
has the protocol.

1. **Critical: a middleman could grind the pairing code.** The commitment
   covered only the dialler's nonce and eph; its reveal also carried sid,
   path, seq and replaces, checked only for length, all in the transcript
   and so in the code. A middleman could fix one side's code and vary those
   toward the other (about 31^6 SHA-256s, seconds). Fix: the commitment
   covers everything the dialler puts into the transcript (version, offer,
   name, key, nonce, eph, domain-separated), and the transcript holds
   nothing that is chosen after the other side's values are seen: sid,
   path, seq and replaces left the transcript and the reveal, and travel
   as the first sealed frame each way (`hs.link`), after both sides have
   authenticated, where path must be a known kind and replaces empty or 16
   bytes. The dialled side contributes its nonce and eph in its hs.open,
   before the reveal, and nothing after. Handshake bodies are read
   strictly. Considered and kept as they are: a longer derived code or a
   slow KDF; with nothing grindable, the derived part's 31^-6 is a per
   attempt chance, and attempts are limited.
2. **High: the dialler trusted an unauthenticated hs.paired** and recorded
   the peer on it, before even the other side's signature. The suggested
   fix, a key-confirmation MAC keyed from the handshake's secret, is not
   enough alone: a middleman that answers the dialler with its own key is
   an end of that handshake and holds its secret, so it can make the MAC
   (the codes differ, so the real dialled side refuses, but the dialler
   would not know). Chosen: the code gets four more characters,
   `ABC-DEF-GHJK`, random, chosen by the dialler and never sent. They reach
   the dialled side only through the person who types the code; hs.paired
   carries HMAC-SHA256 over the transcript and those four, keyed by HKDF of
   the handshake's X25519 secret. The dialler records only after that MAC
   checks and the other side's hs.auth verifies. A middleman gets one guess
   at 31^4 per connect. This is option (a) made sound, without (b)'s second
   code typed back on the dialler. Also: a target named by fingerprint is
   pinned (`connect --fp`, `connect <hub>/<fingerprint>`, matched on the
   whole fingerprint).
3. **Medium: no size limit before authentication.** Now: 64 KiB per
   handshake message (the WebSocket read limit, refused from the frame's
   header), then 16 MiB per sealed frame (checked before sealing and
   before opening), 8 MiB per forwarded message, 32 MiB queued per
   forwarded stream. Handshakes under way on the dialled side: 64 at once,
   8 per remote host, refused with 503 before the upgrade.
4. **Medium: a hub chose the far end's rate-limit key** (`from`), and
   the far end had no stream cap. Now the far end counts against the hub
   link: 30 opens a minute and 16 streams per hub, its handshakes and
   pairing attempts as host `via <hub key>`, and 4 pending pairings per
   host (of 16). A forwarded stream whose handshake is from another key
   than `from` is refused.
5. **Low: unauthenticated probes learned which keys are paired** (hs.open's
   `known`, the live sid) and wrote sid state. Now the dialled side's
   hs.open says nothing about the dialler; the dialler signals auth or pair
   by the message it sends; an hs.auth not taken gets one answer for an
   unknown key and a bad signature (`msgNotAccepted`); link ids are asked
   for and kept only after authentication. A dialler that connects to a
   dund that forgot it pairs again on a second connection.
6. **Low: Approve recorded the peer before the signature was checked.**
   Now Approve only hands the typed code to the waiting handshake, which
   records after the dialler's hs.auth verifies; Approve waits for that
   and returns how it ended (a secret part typed wrong is refused by the
   dialler, and neither side records anything).
7. **For 2b, recorded** (multi-host.md, "Stage 2b, planned"): the answered
   request ids are in memory only, so a retry after a restart runs again;
   requests that start processes need caller-chosen idempotency ids the
   receiver persists. The per-link in-flight cap was cheap and is built:
   64 of the peer's requests at once, one more answered with an error and
   not run.

Also: the transcript binds the handshake version and both sides' offers
(no downgrade of a later build that speaks two); fingerprints are 128 bits
(16 bytes of SHA-256, hex by fours) in status, peers, connect and the
pending-pairing notice; on load the state dir is closed to 0700 if group or
others can open it, and a key file they can read or write is refused (it
may have been read: the person replaces it, and the code does not quietly
chmod it).

Tests: security_test.go (one per finding), and the stage-1 and 2a tests
updated for the new code and for Approve waiting.

## ACP shows a pending dund upgrade (Carl 2026-12-09)

Carl, after `make install`: "acp not starting?" The IntelliJ log: a
session/load answered; its prompt got nothing, not even a thought; a
session/new answered after 66 s with no model or thinking option
("Model: openrouter/... (the agent has no such control)"); prompts to it
got nothing.

What the code says (internal/dund, read and tested with a real dund in
`internal/acp/realdund_test.go`): a pending upgrade holds only automatic
messages (`User.Auto`) and the engines' own wakes. A person's prompt and
a `create` go through at once. The waits are turns, questions, jobs and
sub-agents of sessions whose engines are not on the engine link (adopted
engines run through the restart); an idle session is never one. So after
`make install` with one idle ACP session and nothing running, the upgrade
waits for nothing and dund restarts at its next poll (under a second).
The upgrade alone does not explain 66 s: session/new waits for `create`,
which waits for the new engine to name its session, then up to 5 s for
the options. The numbers fit an engine that took about a minute to start
and never reported its settings; the engine log
(`~/.dun/dund/engines/<pid>.log`) and dund's log say why, and were not
available.

What was wrong in the bridge, and fixed:

- It did nothing with the `upgrade` broadcast: the editor saw silence
  while the TUI showed a banner. Now each session says it as agent text
  (docs/acp.md, "What an ACP session is"): at each prompt's start while
  one is pending, and in a running prompt when what it waits for changes,
  when dund restarts, when it is back, or when the upgrade fails. The
  text says the prompt runs (dund does not hold it) and that
  `/upgrade now` restarts dund at once. Not on every event: dund sends the
  status again on each new link.
- A prompt sent while dund was down between its stop and its restart
  failed "not connected to dund". It now waits for the redial and says so.
- A restarted dund does not keep a session nothing was asked in, so a
  session/new with no prompt yet was gone after the restart: the
  bridge's resubscribe got "no such session" and retried it silently for
  two minutes, and its prompts failed. The bridge now starts it again
  under its id (`create` with `resume`). Found by the real-dund test.
- session/new's model option needed the engine's settings. It is now
  offered from dun's config (the main role as the engine resolves it) and
  replaced by the engine's, and a `<saved provider>/<model>` value is
  taken before that provider's list came, so an editor can re-apply its
  saved model while the engine is late.

Not done: session/new cannot answer before `create` does, since the
session id is the engine's, and no session/update can be sent before the
editor has an id.

## `dun dund version`: which processes run the old build (Carl 2026-12-09)

- **Why**: after `make install` Carl could not tell which processes still
  ran the old build. With ACP there are three kinds that outlive an
  install: the `dun acp` bridge the editor keeps alive, dund itself, and
  each live session's engine (an engine on the engine link keeps running
  across a dund restart, so it can lag dund).
- **What**: `dun dund version` (internal/dundcli/versioncmd.go) prints the
  installed build (this binary's), dund's (its hello reply), each live
  session's engine's and each connected client's, and marks STALE the ones
  that differ from the installed build, each with its one-line fix: a
  bridge, restart the agent in the editor; an engine, `/upgrade now` in
  the session or a new session; dund, its pending upgrade (`/upgrade
  now`), else `dun` from this build or `dun dund service restart`. A build
  a process did not say is "unknown", never stale. When dund does not
  answer it says so, as `status` does. `--json` prints the report.
- **Plumbing**: dund already knew every client's build (the connection's
  `hello`, kept for upgrades) and each engine's (its `ready`, its link
  hello); neither reached the session list. `ClientState.Version` is now
  filled by dund from the connection's hello when it lists (so neither
  client changed, and the order of hello and `client_state` does not
  matter), and `SessionSummary.Engine` is the running engine's build.
- **Not done**: a bridge that has opened no session is invisible to dund's
  session list, so it is not listed.

## dund answers before retrieval opens (Carl 2026-12-09)

After a `make install` on a Mac with dozens of rag indexes, dund walked every index (and logged an embed-model mismatch for each) before its socket answered. Clients gave up ("dund did not come up"), and each retry restarted it, so it looked hung and unkillable. Now `serve` starts answering as soon as the socket, peers, web and mcp socket are up, and opens retrieval in the background. A rag command that arrives meanwhile waits for it (up to 2 minutes) and is not refused. A failed open is reported to the command. Stopping dund waits up to 30 s for an open in progress, so a stuck model endpoint can't block the stop. The embed mismatch is now said once per kind of mismatch, not once per index.

## ACP file access: two screens (Carl 2026-12-10)

- **Why**: in IntelliJ the file-access question took up to three screens:
  the editor's permission buttons (allow for now, allow always, deny),
  then a reason form after a deny, or after a yes the "how much" form with
  a scope field. The scope was picked twice, "this project" only on the
  last screen, and a deny had no reason until a second form.
- **What** (approved by Carl as a mockup before it was built): an editor
  with forms gets the allow question as a form, yes this session, yes this
  project, yes everywhere, or no, and an optional reason sent to the model
  either way; cancel is a no. After a yes, "how much" (the file, its
  folder, the git root, or a typed directory) with no scope field; its
  cancel opens the file. An editor without forms keeps the permission
  buttons, now Deny · Allow always (every project) · Allow for now (this
  session), the primary action on the right.
- **The default for "how much" is the narrowest** (the file), on every
  surface: the git root as default meant a hurried OK opened the whole
  repository.
- **Trade-off**: IntelliJ's inline approval buttons are no longer used for
  file access when the editor takes forms; the question is a form dialog
  like dun's other questions.
- **The reason is the custom answer** (Carl's test, the same day): a
  `reason` field of its own showed in IntelliJ as a second step ("2/2"),
  even after a yes; IntelliJ shows each plain field as a step and only the
  custom-answer field inline. Typed words there ("no, that's my tax
  folder") are read as the TUI's typed answers are; a pick has no reason.
- **Left in place**: `fileperm.WithScope`/`CutScope` (the scope suffix on a
  follow-up's answer): the bridge no longer sends it, but the harness
  still reads it from an older bridge.

## "Lean" is dropped as a name (Carl 2026-12-10)

- **Why**: lean mode has been dun's only mode since the legacy profile went
  (2026-11-30), so "lean" named nothing to tell apart, and "a lean
  sub-agent" read as a kind of sub-agent there is no other of.
- **What**: gone from identifiers (renamed with gopls, which refuses a
  rename that shadows or collides), file names, the `leanplan` package (now
  `internal/planfile`), comments, messages and the current docs
  (`docs/lean.md` is `docs/sessions.md`). The prompt override files are
  `prompt.md` / `child-prompt.md` and `$DUN_PROMPT` / `$DUN_CHILD_PROMPT`;
  the fixed nudge entries `lean-job-notice` and `lean-agent-notice` merged
  into `job-notice` and `agent-notice`, `lean-plan-revert` is
  `plan-revert`.
- **Kept, as settings people or files have**: `--lean` (hidden from help),
  `DUN_LEAN`, profile `lean` as an alias of `default`, the session meta's
  `"lean"` key, the `"lean"` key in proto and `servers_runtime` JSON,
  `lean_migrated` in mcp.json, and the old prompt file and variable names
  (read after the new ones). This file's dated entries keep the word.

## A sub-agent is told its workspace's rules files (Carl 2026-12-10)

A step's child has the rules off unless the step says `rules: workspace`,
and nothing told it the workspace had any. Now, with its rules off, its
first message ends with `[rules] Your workspace has rules files: <paths>.
Read them before you start, unless your brief says otherwise.` In a
worktree the paths are the worktree's copies. With its rules on they are
in its prompt, so nothing is added.

## A new cross-package path ships with a compile-time assertion and one real-composition test (2026-12-10)

- **Why**: dev round 1 of a session-gating change was green on every
  package suite and dead end to end. Tests were written against fakes
  (the harness test double for `LoopGater`; a dund test calling
  `svc.loopCtl` directly), and the production `peerLink` in `cmd/dun`
  was never wired to `harness.LoopGater`, so the gate could not gate in
  a real session. Every suite passed; the promise had no proof.
- **The rule**: a new production type that implements a peer package's
  interface ships (1) a compile-time assertion —
  `var _ harness.LoopGater = (*peerLink)(nil)` — and (2) at least one
  test that drives the real composition of the boundary. A test that
  substitutes a fake for the peer attests nothing about the path, however
  green every package's own suite is.
- **The gate**: `internal/composition` scans the whole module on every
  `go test` (`TestCompositionCoverage`). A pair of packages with no
  assertion between them, or an assertion whose interface is never
  referenced by a real-type test (only fakes, only same-package tests),
  fails the suite. Pre-existing pairs are ratcheted in
  `internal/composition/testdata/baseline.txt`; the baseline may only
  shrink, so new paths cannot ride in on old ones. Blind spots the scan
  does not cover are listed in `internal/composition/doc.go`.
- **The incident this cites**: the session-gating round, filed as
  st_1m9fxjak3c08v1fz22v8zh's round 1 (follow-up
  sprint_dun_138#4628373 of i_1m9g0ctp94z8nwgnyw7pgb).


## dun-acp: a tiled web desk for ACP agents on many hosts (Carl 2026-12-10)

- **What**: a separate binary, `dun-acp`, in this repo, that replaces
  dun-web once it covers what dun-web is used for. Every window is a
  session with an ACP agent on some host; any ACP agent, not only dun.
  Design: `dun-acp.md`.
- **Why separate and ACP only**: Carl, "If it's ACP only, then it can be
  a separate webserver binary, for people who might want to use their own
  or other harnesses with acp." dun-web needs dund and reaches one host;
  "Dun web has the same problem that a regular harness cli has: it was
  too centralized."
- **Transport**: stdio to agents, the remote transport RFD's WebSocket
  everywhere else, at its latest revision ("we would use the latest
  draft for the websocket"). Nothing of dun-acp's own between hosts;
  dundpeer is not used.
- **The desk**: tiled, keyboard first in the manner of i3 and sway; window
  mode on Shift twice (Ctrl+Space rejected: "pretty bad"); arrows as well
  as `h j k l`; Shift with a direction moves the pane; Ctrl+K (Cmd+K)
  switcher. React, Vite and TypeScript.
- **Cobrowsing**: browsers driven over CDP, on the agent's gateway, the
  desk's, or any CDP URL, shown in a tile; the agent gets the browser
  tools as an MCP server through `session/new`. A proxied iframe may come
  later for a person's own apps.
- **Editor** (Carl 2026-12-10, "Let's get an editor in there"): editor
  tiles on CodeMirror 6, Vim keys optional and off by default. With them
  the gateway offers agents ACP's `fs/*` (open buffers first) and
  `terminal/*`, which without an editor would only reach the same disk
  the agent already reaches. The gateway's file API for the desk is the
  one thing of dun-acp's own besides desks.

## dun-acp signs people in with OIDC, through dund's relying party (Carl 2026-12-10)

- **What**: `dun-acp serve --oidc-issuer … --oidc-client-id …` with at
  least one of `--oidc-allow`, `--oidc-allow-group`, `--oidc-allow-domain`
  signs people in with Zitadel; a 7-day session cookie then opens what the
  token opens. Details: `dun-acp.md`, "Sign-in with OIDC (as built)".
- **One relying party, not three**: dund's code moved to
  `internal/oidclogin` and both use it; aw4 and hz keep their own copies.
  The shape is dund's because neither server has a safe place for a
  secret: a public app, PKCE, client id in the token request's body,
  state and nonce, a verified email.
- **Never an open gateway**: half the flags, or no allow rule, is a startup
  error. A gateway whose callback the provider does not know fails at
  startup too (the preflight: 302 good, 400 the app or the redirect URI is
  missing), not at the first person's sign-in.
- **The session is opaque and stored hashed**: a random cookie, its SHA-256
  in a file under the gateway's home, so reading the home does not yield a
  live cookie, and logout deletes it. SameSite=Lax, not Strict like the
  token cookie: the page load that ends the provider's redirect back is
  cross-site to the browser, which withholds a Strict cookie from it; the
  Origin check guards the WebSocket and writes.
- **The token stays** for scripts and relayed gateways.

## dun-acp's editor: versions are content hashes; a clash is a merge view (2026-12-10)

Choices made building the editor (`dun-acp.md` "The editor as built"),
which the design left open:

- **A file's version is its content's hash, not its mtime.** Two writes
  in one second (an agent's, then a save) share an mtime on many file
  systems; a hash never says "unchanged" for changed text. A write names
  the version it replaces and is refused (409, with the disk's text)
  when it is stale, so a save never silently replaces an agent's write.
- **The desks' file channel is its own WebSocket, `/fs/ws`, not the ACP
  connections.** A desk has one ACP connection per agent, but its open
  buffers belong to the browser, not to an agent; asking "which desk has
  this file dirty" needs one place per browser.
- **An agent's read waits 3s on a desk's buffer, then reads the disk.**
  dun waits 10s on its editor and keeps the disk's result on any error;
  a hung browser tab must not stall an agent's turn for long.
- **Unsaved changes merge by line.** A change to lines the person has not
  touched is applied into their unsaved buffer (undoable); the same or
  adjacent lines are a merge view. Character-level merging of one line
  makes text neither side wrote.
- **ACP's `fs/*` are confined to that session's `cwd`; the file API to
  every session's.** An agent reaches only its own project through the
  desk; the person browses every project the gateway has a session in.

## dun-acp's phone view: one window, recents, no tiles (2026-12-10)

Carl asked for Android's phone-sized windows instead of tiles on a phone
(`dun-acp.md` "The phone view as built"). Choices:

- **The same windows, not a phone layout of its own.** The phone shows the
  focused tile's active window and opens new ones as tabs of that tile,
  so the desktop's tree is never re-split by phone use and both views
  agree on what is in front. A separate phone layout would have had to be
  kept in step with the tree.
- **Recents is most recently used, Back is a back stack.** The overview
  and the swipes along the bar walk recency, as Android's do. Back pops
  the windows left, so pressing it again goes further back; it does not
  reorder recents, so the window Back left is still one swipe away.
- **The breakpoint is the viewport, not the device**: narrow (700px), or
  a short touch screen (a phone on its side). A tablet gets the tiles.
- **No gesture library**: pointer events, native sideways scrolling with
  scroll snap for the cards, `touch-action` to split a card's sideways
  scroll from its swipe up.

## dun-acp: the phone's bar is on top; files travel in the prompt (Carl 2026-12-10)

- **No bottom bar on the phone.** Carl: "Get rid of the mobile nav bar,
  the upper tabs is great, it should have the search and + in there." The
  top bar holds search (the switcher), + and the windows count; the swipe
  that flicked windows moved to the top bar; Back is the phone's own.
- **+ starts a session like the one shown** (same agent and directory),
  since search already covers picking another agent or directory.
- **Attached files go in the prompt, not to the host's disk.** A browser
  file has no path the agent can read; writing uploads into the session's
  directory would put files in the person's project they did not place
  there. So text goes as an embedded resource (or tagged text) and images
  as image blocks, as the agent's prompt capabilities allow, and the rest
  is refused with the reason. Uploading to the host stays open for files
  an agent should keep (a later step, through the file API).

## dun-acp's many hosts: one relaying gateway, /h/<host>/, raw WebSocket relay (2026-12-10)

Choices made building step 4 (`dun-acp.md` "Many hosts as built"), on
the design the coordinator handed over:

- **Host-scoped routes are registered, not listed in a switch.**
  `s.hostRoute(pattern, handler)` makes a route served bare, at
  `/h/<self>/`, and relayed for every other host, so terminals and
  browsers (the next steps) each add one line and get the relay, the
  one-hop guard and the error handling for free. A handler sees the bare
  path and gates itself, as before, so nothing changed for the routes
  that existed.
- **The desk addresses its own host through `/h/<self>/` too.** One
  addressing path in the desk, and the gateway's own `/h/<self>/` is
  exercised by every desk. The bare routes stay for scripts and older
  desks.
- **The relay is `httputil.ReverseProxy`, a WebSocket relayed as bytes.**
  It hijacks both sides after the far 101 and copies, so frames, pings
  and closes pass unchanged and TCP's backpressure applies. Parsing frames
  to re-send them would add a queue to bound and nothing else. `Rewrite`
  (not `Director`) drops the `X-Forwarded-*` headers on its own.
- **The far token goes as a Bearer header, never a subprotocol.** A
  gateway answers the subprotocol it was offered, and that answer would
  carry the far token back to the browser. A browser that offered its own
  token as a subprotocol gets that one answered by the edge.
- **One hop is a request header, `Dun-Acp-Relayed-By`.** A relayed
  request to `/h/…` is refused, which also covers a hosts entry whose URL
  points into another gateway's `/h/`. A browser setting the header only
  refuses its own request.
- **The hosts file's URL carries nothing secret** (no user, query or
  fragment) because `/hosts` shows it. Tokens are read from `token_file`
  at startup.
- **`/hosts` probes each host's `/agents` with a 3s timeout and keeps the
  answer 5s**, so a hosts window refreshing every 15s, on several desks,
  does not ask each host on every request. A host that is down does not
  delay the others (they are asked in parallel).
- **The desk keys everything by host.** Sessions are keyed by host, agent
  and id, since two hosts' fake agents both say `s1`. Buffers and
  `fs/ws` connections are keyed by host. A saved desk from before is
  migrated on load to this gateway's host.
- **A session window has a workspace host beside its agent host** (Carl,
  through the coordinator: a session may move to another agent or host
  while its files stay put). It is equal to the agent's host today.
  Everything about files uses the workspace. In the gateway, the
  redirect would go in `Agent.fsRequest`, the one place an agent's
  `fs/*` is answered.
- **Switcher rows carry a host field, and `@host` filters on it**, not on
  the label's text. Rows that are windows are keyed by window id: two
  sessions with the same agent, host and directory had the same React
  key, and stale rows survived a filter.

## dun-acp's terminals: the gateway runs them; dun keeps its own (2026-12-10)

- **The gateway answers `terminal/*` itself, on its own host.** An agent's
  command runs where its files are, confined like `fs/*`: the cwd, the
  session's or one the agent names, must resolve inside the session's
  directory (symlinks followed), else -32602. A desk does not run commands:
  it watches them (`/term/ws`), so the agent's command never depends on a
  browser being open.
- **dun does not use them.** dun records the `terminal` capability in its
  editor offer and runs commands itself (`internal/harness/editor.go`:
  "not used: dun runs commands itself (bash's background jobs, output caps,
  process-group kill)"; docs/acp.md "What the editor offers"). So moving a
  dun session's controller to another host does not move its commands with
  it through ACP: dun's own process runs them. For agents that do use
  `terminal/*` (Zed-style clients' agents), `Agent.termRequest`
  (`internal/acpgw/term.go`) is the one place to send them to the
  session's workspace host, beside `fsRequest`.
- **A command line with no `args` runs in `bash -c` (else `/bin/sh -c`);
  with `args` it is executed directly.** Agents send whole shell lines
  written for bash. The person's login shell is not used for them: a fish
  or zsh user would get an agent's bash syntax misread.
- **Each command is its own process group** (`Setpgid`), so kill reaches
  what it started: SIGTERM, then SIGKILL after 2s. Released terminals, and
  those of an agent that exited (its sessions went with it), are killed.
  `Close` kills all. On Linux `Pdeathsig` kills the command if the gateway
  is killed outright; on macOS a crash can leave a command running, and a
  shell's pty hangs up when the gateway's end closes.
- **Output is kept twice**: within the agent's `outputByteLimit` (1 MiB if
  unset, at most 16 MiB) for `terminal/output`, and the newest 1 MiB for
  desks. Both drop the oldest bytes and then skip to the next UTF-8 rune
  start, as ACP requires. A read that stops mid-rune holds the rest for the
  next read. A released terminal stays watchable (the last 64), because a
  tool call that embeds it should keep showing its output.
- **The tool card shows an agent's terminal as text, not xterm.js.** The
  output is a command's, not an interactive screen: a pre with escape
  sequences dropped and `\r` honoured (progress bars) can be selected,
  folds like the card's other output, wraps on a phone and costs nothing
  per card. The fold keeps the newest 12 lines, as a running command's end
  is what says most. xterm.js is for the person's own shells.
- **The person's shells are ptys the gateway keeps** (`creack/pty`, already
  in go.mod for webterm). Unlike `internal/webterm`, a shell is not tied to
  its WebSocket: it outlives a reload, and its last 512 KiB of output are
  replayed on attach (cut at a line start where one is near, so a replay
  rarely begins mid-escape). The framing is webterm's (0x00 keys, 0x01
  resize; output as binary frames) with `hello`/`exit` as JSON text frames.
- **A shell starts in a session's directory or the home, never elsewhere.**
  The start directory is checked like the file API's roots, with the home
  added so "Terminal @host" works on a host with no sessions. This is not
  a sandbox: whoever holds the token can already run agents, and a shell
  can `cd` anywhere. The gate (token or sign-in, Origin) is the security.
- **Closing a terminal window ends its shell; hiding it does not.** The
  desk keeps each window's xterm and WebSocket in a module-level client,
  moved into whichever tile shows it, so another tab or the phone's other
  windows leave its screen alone. The close is seen as the window leaving
  the store (the tiles' ×, `q`, the phone's swipe), which sends DELETE.
- **Keys in a terminal are the shell's**, except Ctrl/Cmd+K (the switcher)
  and Shift twice (window mode). Ctrl+P is the shell's history there, so
  the finder is Cmd+P only while a terminal has the focus.

## dun-acp's cobrowsing: CDP on a pipe, MCP over HTTP or a stdio shim (2026-12-10)

Choices made building cobrowsing (`dun-acp.md` "Cobrowsing as built"), on
the design's CDP-first order (the proxied iframe is later):

- **The gateway speaks CDP itself, not through chromedp.** It needs about
  a dozen methods and events (targets, contexts, screencast, input,
  Fetch, Runtime.evaluate); `cdp.go` is 250 lines over the WebSocket
  package the gateway already uses. chromedp would bring its generated
  protocol packages for that.
- **The browser it starts is driven over `--remote-debugging-pipe`, not a
  port.** A debugging port on 127.0.0.1 can be driven by any local user,
  with every page's cookies. The pipe is the gateway's alone, and there is
  no port to find or collide on.
- **The sandbox is never turned off by default.** `no_sandbox` in
  browser.json is the person's choice, documented with why it exists
  (Ubuntu 23.10 and later restrict the user namespaces Chromium's sandbox
  needs); when the browser fails to start for that reason the error says
  so and names the setting. The tests and the headless check turn it off,
  loading only their own pages.
- **One browser per gateway, one browser context per window.** A window
  has its own cookies and storage, and closing it disposes of its context
  only. Attached to a person's Chrome (`cdp_url`), windows open in its
  default context instead, since keeping their logins is why they attach;
  the gateway then closes its tabs and leaves the browser running.
- **The agent's MCP server is HTTP when the agent says it takes HTTP, else
  a stdio shim.** ACP says a client may offer an HTTP server only to an
  agent whose `mcpCapabilities.http` is true, and every agent takes stdio.
  HTTP is served by the gateway itself at `/browser/mcp`, a host-scoped
  route, with the session's secret as a bearer token (in a header, out of
  URLs and logs). The shim (`dun-acp mcp-shim`) carries stdio lines to the
  same endpoint with the secret in its environment. dun takes HTTP servers
  but does not say so, so it gets the shim (an issue asks for the
  capability).
- **A secret per session, bound when session/new answers.** The secret is
  minted when the request passes through and bound to the session id the
  agent answers with; a refused session/new forgets it. The gateway's own
  token does not open the MCP endpoint, and the secret opens nothing else.
- **While the person has taken over, the agent's actions fail at once**
  with a message saying so, rather than waiting: a tool call that hangs
  for as long as the person browses would stall the agent's turn with no
  word to it. Reading the page, screenshots and waiting still work, as
  they change nothing.
- **Questions wait for the person, up to five minutes**, and are put to
  the window, not the session: running script (allow once, for this site,
  or refuse) and a document request that is not GET or HEAD to an origin
  the window's main frame has not been at, caught with Fetch at the
  request stage. A refused post is aborted, so the page stays where it
  was. Only while the agent drives: the person's own posts are theirs.
- **The screencast goes at the slowest watcher's pace.** Frames are acked
  once every desk watching has sent the latest; one not yet sent is
  replaced by a newer one, not queued. Every frame is acked (the browser
  keeps two in flight and stalls on a lost ack). With no one watching the
  screencast stops.
- **An identical frame is dropped where it arrives, and acked at once.**
  A frame whose JPEG bytes and CDP metadata both equal the last accepted
  one is sent to no desk; one differing in any byte or field goes out at
  once — no coalescing, no pixel tolerance, since a tolerant comparison
  can hide a real change and a timer holds one back. The last accepted
  picture is kept, so a desk joining late still gets a real one; a drop
  does not move the frame counter the desks' cursors read. Dropping at
  arrival, acking straight away, is where the latency win comes from: a
  still page (caret blink, compositor churn) used to re-encode and flood
  every desk ("the image is sending LOTS of updates, but it doesn't need
  to"). `castFrames` counts every frame; `castDupes` the dropped ones.
- **The page is the size of the tile that last said its size.** Several
  desks of different sizes watch one page; each shows it scaled to fit.
- **Only http, https and about:blank load**, from the URL bar and the
  agent's tools: `file:` would show the gateway's host's files outside the
  sessions' roots.
- **An agent's first browser action opens the window beside its session
  without moving the focus** (focus moves only by a key or a click); the
  gateway says so with `_dunacp/browser`, again when it asks something.

## dun-acp: moving a session: its agent stays with its files; the log rebuilds it (Carl 2026-12-10)

- **The agent runs where the session's directory is.** (Carl: "keep process
  on original host, moving dir is a bit nutty".) Moving a session changes
  which desk and gateway drive it, through the `/h/<host>/` relay; its
  agent process, files, terminals and browser stay on the host it started
  on. So an agent that runs its own commands (dun does, not through ACP
  `terminal/*`) still runs them on the right machine, and nothing has to
  route an agent's `fs/*` or `terminal/*` to another host.
- **Moving to another agent rebuilds the session from the gateway's log.**
  (Carl: "We rebuild the session with our message log".) The new agent,
  started on the same host in the same directory, is given the messages the
  gateway kept (the session's 64 MB sliding window, durable once the log is
  written to disk) as its starting context. What is older than the window,
  and the old agent's internal state, is not carried; dun to dun on the same
  host can instead `session/load` the dund session, which is lossless.

## dun-acp: session logs on disk; a restart rebuilds from them (2026-12-10)

Built toward the entry above (docs/dun-acp.md "Session logs as built").

- **One JSONL file per session, the header first**, under
  `<home>/logs/<agent>/`, not `sessions/` (sign-in's). The entries are
  the messages exactly as desks are sent them, so a replay from disk is
  byte for byte the replay from memory, and the header is the only thing
  rewritten when what it says changes (a rebuild's id map, new modes).
- **Appended and flushed per message, no fsync, under the agent's lock.**
  A write to the page cache does not wait for the disk; a goroutine and
  queue per session would add ordering and shutdown to get around a stall
  that only a cache full of dirty pages causes. A killed gateway loses
  nothing it recorded; a power cut may lose the last seconds of a
  transcript, which is acceptable.
- **Compaction at a quarter over the window**, rewriting from the window
  memory already holds (temp file and rename), so the rewrite costs one
  sequential write per 16 MiB of traffic. The 64 MiB / 50,000-entry
  window is unchanged.
- **Logs are read when asked for, not at startup.** A gateway with many
  old sessions does not load them all; `session/load` reads one, outside
  the agent's lock.
- **An agent with `loadSession` is trusted over the log.** Its own store is
  lossless (thoughts, tool state, what is older than the window), so the
  log is started over with its replay instead of merged with it; the log
  is only the fallback if its load fails.
- **The desk keeps its session id; the gateway maps it.** A rebuilt
  session is a new agent session, but the desk's windows, saved desks,
  editors and terminals are keyed by the old id; mapping `sessionId` at the
  one place messages cross (both ways, params and result) changes nothing
  else. The same map gives a new session an id of its own (agent's id,
  `~`, random) when the agent reuses an id a log already has, so a counter
  that restarts at 1 cannot overwrite an old session's log.
- **The transcript is plain text, given once, before the next prompt**, not
  replayed as fake turns: ACP has no way to give an agent a history, and a
  text block framed as the earlier conversation works with any agent. It
  leaves out thoughts and tool output (the agent can re-read files; the
  output is the bulk of a log) and keeps the newest 256 KiB. It is not
  sent at rebuild time, as a prompt of its own, because that would cost a
  turn the person did not ask for.
- **The note is logged.** A desk that reattaches later sees where the
  session was rebuilt, in place, rather than only the desk that was there.
- **The desk sends no `session/close`.** Closing a window does not end a
  session (another desk or the switcher may show it); logs end by
  `session/close` from a client that sends it, or by pruning after 30
  untouched days (`--log-days`).

## dun-acp: closing a session's window hides it; End ends it; a new session picks its folder (Carl 2026-12-10)

Carl: "I closed a window with q, and it said sessions 1, and I couldn't
open it back up?" The window went, the session stayed in the desk's store
and ran on at the gateway, but nothing listed it (docs/dun-acp.md
"Sessions: closing, reopening, starting").

- **Close is hide, never end.** A session is work an agent may still be
  doing; a key that ends it by accident loses that. Closing keeps the
  session, says so in a toast, lists it everywhere a session can be
  picked (switcher, the session count, the empty desk, the phone's
  overview) and saves it with the desk, so a reload keeps it. Ending is a
  separate, asked-for action (End, then End session on the right), the
  only place the desk sends `session/close`.
- **The desk keeps its closed sessions in the saved desk (`kept`)**
  rather than asking the gateway which sessions it holds: the desk knows
  which sessions are its own, and another desk's sessions are not this
  desk's closed windows. The gateway's list is for what the desk does not
  know: previous sessions.
- **Previous sessions come from the logs (`GET /sessions`)**, newest
  first, bounded (200 rows, 256 KiB read per log), with the first prompt
  as the name people recognize. Reopening one is `session/load`, which
  the gateway already answers by reload or rebuild; no new protocol.
- **A new session's folder is picked, not typed** (Carl: "should use the
  nice file browser (with search) and have recent locations"), on the
  host the session runs on. `/fs/dirs` is new and wider than the file
  API (the home, not only session roots), so it names folders only and
  counts files: enough to pick a folder, and nothing an agent started
  there could not already read. Recent locations are the logs' folders
  plus this browser's own, so a fresh browser still has them.
- **A folder that is not there is made on the person's word** (Carl
  2026-12-28). `POST /fs/dirs` extends the picker's route: one route for
  a new session's folder, listed or made, under the same rule (the home
  or a session root). The desk asks first (Create directories and start
  session here), never makes it unasked; an older host gets the mkdir line to run.
- **Terminal tabs are the tiles' tabs**: a terminal tab is a terminal
  window stacked in a tile, so window mode, the phone's recents and the
  saved desk need nothing new. Ctrl+Shift+W does not ask: the gateway
  cannot yet say what runs in a shell's foreground.

## dun-acp: a browser window has one owner session; sessions have a colour and an icon (Carl 2026-12-10)

(Carl: "cannot tell which agent is connected, if any? We don't want two
agents messing with the same browser. This means agent windows get custom
border colors and custom gravatar style hash-icons, so we can see who is
using the browser.") Built as docs/dun-acp.md "Session identity" and
"Browser ownership".

- **Ownership is the gateway's, not the desk's.** A window's owner is a
  field of the window, and every tool call checks it before acting, so a
  desk that is out of date, or none at all, cannot let two agents share a
  window. The tools still name no window: a session acts on "its" window,
  which keeps the agent's view simple and leaves nothing to guess.
- **A session holds at most one window.** Giving a session a window lets
  its old one go, unowned rather than closed: the person may be looking
  at it, and closing is theirs to do.
- **Losing a window fails the next call, once, and does nothing.** An
  agent mid-task that silently found itself on a new blank page would act
  on the wrong thing; one that silently kept going on the given-away
  window would fight the new owner. The failure says what happened and
  that the next call gets a new window, so the agent can re-navigate. The
  new owner's next result is prefixed instead: it gained something, and
  its call is still worth doing.
- **An unowned window is used only if the person says so, and only if
  someone is watching it.** A person's own window may hold their logins;
  an agent taking it unasked would act as them. Nobody watching means
  nobody to ask, so the agent gets its own window at once rather than
  waiting. The question waits 30 seconds, not the five minutes other
  questions wait: refusing is the safe default and the agent has
  somewhere else to go.
- **Identity is derived, not assigned.** The colour and icon are hashes of
  the session key, so every desk and the phone agree with no state to
  keep or sync, and a session keeps its look across reloads and
  restarts. Twelve colours collide sometimes; the icon (32 768 patterns)
  and the name beside it tell two same-coloured sessions apart.
- **No red or amber in the palette**: those mean danger and "waiting on
  you" in the desk, and an agent's colour must not read as either.
  Neighbouring hues alternate light and deep so two sessions of nearby
  hues still look different; the blue is deeper than the focus blue, so a
  focused unowned window is not taken for an owned one.

## dun-acp: messages during a turn are steered, float until delivered, and go held as one prompt (Carl 2026-12-10)

Carl: "no message queueing? I like our OOB delivery system"; "registered
as queued and floating until they drain". docs/dun-acp.md, "Messages while
the agent works"; docs/acp.md, "Steering".

- **`_session/steering`, not a second `session/prompt`.** dun takes both,
  but a mid-turn `session/prompt` has no meaning in ACP: another agent may
  refuse it or (the Go SDK cancels a prompt's context when a newer one
  comes) cancel the running one, and a desk cannot tell in advance. An
  extension method is explicit, and an agent that does not know it says
  so (-32601), which makes trying it safe. It is answered at once, so the
  gateway's one-prompt-per-turn bookkeeping is untouched.
- **Detection is trying, not a flag.** dun advertises
  `agentCapabilities._meta["dun/steering"]`, but the capability only says
  what follows (notifications, unsteer); an agent that takes the method
  without advertising it still works, and -32601 is the one answer a
  desk can act on. The refusal is remembered per agent until its
  connection opens again.
- **dun says delivery with an extension notification** (`_dun/steering`),
  not a `user_message_chunk` at the delivery point: Air shows its own
  steering message, so a chunk would double it, and unknown extension
  notifications are ignored. The gateway turns `delivered` into logged,
  marked user chunks, so the log stays ACP for every desk and replay.
- **Held messages go as one prompt**: written as one train of thought;
  one prompt each would cost a turn each and arrive mid-answer.
- **Removing a steered message takes back all and re-sends the rest**:
  dun's `unqueue` has no per-message form; the bridge exposes it as
  `_session/unsteer` rather than change the engine.
- **No engine change for speed.** dun delivers at the next tool round, or
  at the turn's end as the next turn's input with no settle wait (code in
  docs/acp.md). Sooner would mean cutting into a streaming reply.
- **Known gap**: a turn a steered message starts (delivered with no call)
  is followed through dun's `done` for it; an agent with steering but no
  notifications gives no such end, and its turn shows idle.

## dun-acp: a long session loads tail first, its replay folded at once (Carl 2026-12-10)

Carl: "when loading a session, it renders all of it instead of tail up".
docs/dun-acp.md, "Long sessions".

- **Fold the replay in one state change**, not one per notification: the
  cost was a copy of the items and a render of the whole log per chunk
  (250 items took 13 s to reload; 2000 did not finish in 13 minutes).
  Collected until `session/load` answers, which also keeps the old log on
  screen during a reconnect.
- **Render the tail, grow upward on demand**, a window over the items
  rather than a virtual list: rows vary in height (diffs, Markdown,
  folded output) and a virtual list would have to measure them; 60 rows
  render in a third of a second and the page only grows as far as the
  person scrolls.
- **The gateway sends the whole log**: the desk-side changes brought 2000
  items to about 330 ms, and a tail-only load would need paging over a
  log whose replay is meant to be exactly what desks were sent.

## dun-acp: browser engines, profiles, password guards, and video over the WebSocket (Carl 2026-12-10)

(Carl: offer both engines, full Chrome and the headless shell; persistent
profiles; agents never read passwords; video with WebCodecs over the
existing WebSocket, no relay and no WebRTC.) Built as docs/dun-acp.md
"Browser engines and profiles", "Password guards" and "The transport:
screencast and video".

- **Two engines, each where it is good.** The headless shell starts fast
  and light and has no extensions: right for throwaway windows. Full
  Chrome (`--headless=new`) has extensions and tab capture: right for
  profiles, which are where a person keeps logins and wants video. Both
  are found by themselves, and a browser.json from before engines still
  means what it meant.
- **One process per open profile, stopped with its last window.** A
  profile is a Chrome user-data directory, which Chrome locks to one
  process; separate processes also keep one profile's cookies out of
  another's. Stopping it with Browser.close (not a kill) is what writes
  the cookies to disk, so a login survives a restart; the same graceful
  stop runs when the gateway stops. The gateway waits for the process to
  exit: Chrome exits only once its network service has saved the
  cookies, and at load 80+ that took past the 8 s the gateway used to
  wait before a kill, losing the login (2026-12-31). A last-resort kill
  60 s after the close, logged in plain words, stops a hung browser from
  blocking a gateway's Close: an update or restart has to reconnect or
  roll back.
- **Profiles are plain directories, 0700, and the docs say so.** A
  headless server has no keyring, so Chrome's cookie store is readable to
  whoever reads the directory. The alternative, encrypting them with a key
  the gateway holds, protects nothing against the user the gateway runs
  as; saying it plainly, where a profile is made, is the honest version.
- **An agent's use of a profile is the person's choice, per agent.** A
  profile acts as the person on every site it is signed in to, so an
  agent not on the profile's list is asked in a window of the profile
  (once, always for this agent, or refuse), and a watched unowned window
  of the profile asks the same question rather than the plain claim, so
  the person always learns it is a profile being asked for.
- **Password guards are in the tools, not the page.** The tools that
  return page content (read, the names in click and type answers,
  screenshots) leave guarded values out; the person's own view is not
  changed. It is best effort: a page can hide a secret anywhere, which is
  why eval stays asked first and the question says when a filled guarded
  field is on the page.
- **Capture: an extension of dun-acp's own, loaded through CDP, using
  `chrome.tabCapture`.** Tried and rejected: `getDisplayMedia` needs a
  picker and a gesture (no person at the headless browser);
  `Page.startScreencast` is what we had (JPEG per frame, no inter-frame
  compression); CDP has no video stream. `--load-extension` no longer
  works in branded Chrome (137 and later), so the extension is loaded with
  `Extensions.loadUnpacked`, which needs
  `--enable-unsafe-extension-debugging`; that is safe here because CDP is
  on a pipe only the gateway holds. Its key pins its id, and
  `--allowlisted-extension-id` with that id lets `tabCapture` run without
  a user gesture. Tab capture cannot see pages in a created browser
  context, so throwaway windows (each its own context) stay on the
  screencast; profile windows are in the default context and get video.
- **The encoder runs in the browser, the chunks come back over a
  WebSocket to the gateway, and the gateway relays them.** No new port,
  no relay server, no WebRTC: the desk already has a WebSocket per window
  (through `/h/<host>/` for other hosts, which passes binary through),
  and the gateway already decides which desk gets what. The encoder's
  WebSocket is checked by its origin (the extension's) and a one-time
  secret.
- **Binary frames, and the JSON path kept for desks that send no
  hello.** Hosts upgrade one at a time and a desk reaches another host's
  gateway through the relay, so a gateway can meet an older desk; it
  then sends the old JSON frames. A desk says what it takes in its first
  message, so no version numbers are compared.
- **Backpressure by dropping, recovery by keyframes.** A slow desk loses
  frames, never time: the screencast replaces an unsent frame with the
  next and drops quality while frames queue; video drops a desk's queue
  and asks for a keyframe, which every decoder can start from. A desk
  whose decoder fails asks for a keyframe; one that keeps failing goes
  back to the screencast, so a codec quirk costs bandwidth, not the view.
- **Codecs offered best first by measurement**: H.264 and VP8 came in at
  about an eighth of the screencast's bytes while scrolling, VP9 (Chrome's
  software encoder) at several times theirs, so the desk offers H.264,
  VP8, VP9 in that order.

## dun-acp: MCP servers for any agent, inline or mcpx, at global, project and session scope (Carl 2026-12-11)

Carl: "mCP can per host, but also per session, we should have a similar
setup to the dun mCP global, project, session", "Inline means regular
mCP, mcpx means mcpx contained mcp", and on an MCP front for mcpx:
"adding another mCP lookup area is kinda complex" — mcpx goes through
bash instead: "Don't we start our acp? Don't we provide bash on hosts?"
Built 2026-12-11 (docs/dun-acp.md "MCP, mcpx and rules (as built)"),
except host-provided servers; the deviations are at the end.

- **Scopes as dun's**: global (the gateway's own `mcp.json`, so per host),
  project (by the session's folder, kept in the gateway's home so tokens
  stay out of repos), session (set from the desk). Nearest scope wins for
  a server's definition and its on/off.
- **inline**: a regular MCP server, passed in ACP's `session/new` /
  `session/load` `mcpServers` as itself; its tools are in the model's
  list. Changing the inline set reloads the session (non-dun agents are
  rebuilt from the gateway's log).
- **mcpx**: reached from bash with `dunctl mcp`, as in dun. No MCP server
  fronts it.
  - **One agent process per session.** The gateway starts the agent, so it
    sets that session's environment: PATH with the host's `dunctl` (none
    on the host: no mcpx, the session still runs), `DUN_CTL` (the
    gateway's mcpx socket) and a token for that session. Every bash the
    agent runs inherits it, its own or the gateway's `terminal/*`. An idle
    session's process can stop; `session/load` (or the log) brings it
    back.
  - **The gateway's socket** speaks the mcpx protocol (`internal/mcpx/serve`),
    resolves the session's three layers and passes calls through to
    dund's mcp socket, so a server is one connection across sessions.
    dund's owner token never reaches an agent; the gateway's session
    token stands in for it.
- **What the model sees**: inline servers as tools, and the session's
  instructions: the mcpx note (`dunctl mcp` lists and calls its servers)
  and the person's rules. Carl: "The tool inclusion should be like the
  system prompt … sensible harnesses would re render it before the
  compaction summary." So they go into the agent's system prompt where
  the agent takes an addition, which it re-renders every request and so
  keeps past compaction. ACP has no system-prompt field; each agent's
  entry in `agents.json` says its route: a `_meta` key in `session/new`,
  a command-line flag or an env var (one process per session makes the
  last two per session), or none. Routes to verify from each adapter's
  source before relying on them: Claude Code's adapter (`_meta`; the CLI
  has `--append-system-prompt`), Codex (`-c` instructions), Gemini
  (`GEMINI_SYSTEM_MD` replaces rather than adds). With no route the
  gateway prefixes the session's first prompt and again after a rebuild
  or reload; the desk shows the person's words, not the prefix.
- **Host-provided servers** (Carl 2026-12-11: "host provided mCP? Such
  that other host acp launches network through the provider host"). A
  server runs on the host that has what it needs (the credentials, the
  network, the files) and agents on the person's other hosts use it
  there:
  - The provider host's config marks a server **exported**, to all hosts
    of its system or to named ones; nothing is exported by default.
  - Another host lists it as `<host>:<id>` (`office:github`) at any
    scope, inline or mcpx, like its own servers. Its gateway carries the
    calls to the provider's gateway over the host-to-host path
    (`/h/<host>/` today; the relay tunnel or a direct path once the relay
    exists), and the provider runs the server: its tokens never leave it,
    and the server's own network traffic goes out from the provider's
    network.
  - inline: the agent's `mcpServers` entry points at its own gateway
    (HTTP, or the stdio shim), which forwards; mcpx: the gateway's mcpx
    socket forwards. The agent cannot tell a host-provided server from a
    local one.
  - The provider sees which host called which tool (in its log, not the
    content beyond the gateway's own call log); it can switch an export
    off, and a call from a host not allowed is refused there, whatever
    the caller's config says.
  - **Not** a general network route: the agent's own bash and web
    requests still go out from its own host. A proxy through another
    host for everything would be a separate, opt-in feature.
- **Sessions message each other, whatever their agent** (Carl
  2026-12-11: "the organizer, like all acp sessions, should be able to
  talk to each other (think dunctl msg across acp)"). dun already has it
  among dun sessions: `dun_sessions` / `dun_send` (cmd/dun/mcpserve.go's
  `msg` group) and `dun msg` from a shell, through dund's mailbox
  (internal/dund/mailbox.go, proto/msg.go). dun-acp makes the same
  available to every session it runs:
  - **One namespace**: the gateway's sessions (any agent) and dund's,
    by name and id, with role marks (organizer, goal: …) and, across a
    system's hosts, `<host>/<name>`. A dun session under dun-acp is one
    entry, not two.
  - **Reaching it**: an MCP server the gateway offers every session
    (the same tools, `dun_sessions` and `dun_send`, so a prompt written
    for dun works for any agent), and `dun msg` from the agent's bash
    with its session token (one process per session, above).
  - **Delivery**: to an idle session, a prompt (woken unless
    `--no-wake`); to a busy one, a steered message (`_session/steering`
    where the agent takes it, else queued until its turn ends, as the
    desk's queue does). The message is marked with its sender in the
    target's history and the desk ("from organizer"). A reply waits on
    `dun_send`'s timeout, as in dun.
  - **Who may**: sessions of the same system; the person sees every
    message in both sessions' histories. A host-provided session (another
    host) is reached over the system's tunnel.
  - **Built 2026-12-11, same host only** (docs/dun-acp.md "Messages
    between sessions (as built)"). `<host>/<name>` is refused at the
    `msgRemote` hook. Where it differs:
    - The tools are a second MCP server, `dun-acp-msg`, rather than
      part of the browser's, though they share its per-session secret.
    - `dun msg` reaches the gateway by trying `$DUN_CTL`'s `msg.*`
      first, and falls back to dund when that socket does not know them.
    - dund's sessions are reached through dund's mailbox (`msg_send`).
      The gateway holds a dund listener per gateway session, so a dun
      session's `dun_msg` reply, or a message it starts, comes back.
    - The reply is the text of the turn that read the message.
    - Gateway sessions have no role marks yet (no organizer exists); dund
      sessions show their task line.
- **Rules** (Carl 2026-12-11, yes): text for the agent at global, project
  and session scope, layered like the servers, rendered with the mcpx
  note by the same route. Short by design: they ride every request.
- **dun** gets no note (it already tells its model) and runs its own
  global and project layers: the gateway hands it the session layer, the
  session's rules and the browser server only.
- **As built, where it differs:**
  - **Only references go through dund.** dund's mcp socket runs only
    servers in dun's own config, so a server defined in dun-acp's files
    cannot pass through it. Such a server runs in the gateway, with
    agentkit's manager: one connection across the gateway's sessions.
    An id the gateway's scopes only name (no definition) is dun's, called
    through dund's socket when dund runs (dund's token stays in the
    gateway), else run by the gateway from dun's config.
  - **via is resolved on its own**, like on/off: a scope can make a
    server defined lower inline, by naming its id.
  - **The routes, read from source** (2026-12-11), differ from what was
    guessed:
    - ACP now has a `systemPrompt` request field, with a capability in
      `sessionCapabilities`. Claude's adapter (`claude-agent-acp`) and
      Codex's (`codex-acp`) both take it, Codex in append mode only.
      With no route configured, the gateway uses it when it is offered.
    - Gemini CLI has no per-session route, so it gets the prompt prefix.
      `GEMINI_SYSTEM_MD` would replace its whole prompt.
    - dun reads no system-prompt field yet, so it also gets the prompt
      prefix.
  - **A process is per session, with a probe.** The process that answers
    the desk's `initialize` serves no session and stops after 2 minutes.
    `"process": "shared"` keeps the old one-process mode, in which the
    `arg` and `env` routes carry nothing.

## dun-acp: a side navigation, a rail on the desktop and a drawer on the phone (Carl 2026-12-11)

Carl: "mobile drawer and desktop collapsible sidenav", before the next big
feature (docs/dun-acp.md "The side navigation").

- **One component, two frames.** The desktop's rail and the phone's
  drawer render the same `SideNav` from the same pure model
  (`nav/model.ts`), so a session, window or host looks and acts the same
  on both; only the frame (rail or drawer) and the targets' size differ.
  The phone's drawer closes after every action, since it covers the view.
- **Sessions keep the desk's order, not a status sort.** The session
  list sorts waiting first, which suits a list opened to pick from; a
  nav that is always on screen and reorders itself as turns start and
  stop is hard to click. The state is a badge instead.
- **Ctrl+B, but not inside a terminal or Vim.** keys.ts had no Ctrl+B,
  but a shell has (readline's back a character, tmux's prefix) and so
  does Vim (a page up). As with Ctrl+P, Cmd+B works everywhere and Ctrl+B
  everywhere else; window mode's b works anywhere.
- **The hosts window is no longer the first run.** It was the only place
  to start a session when the desk began; the nav now lists the hosts,
  their agents and New session at all times, and the empty desk offers
  them too, so a new desk opens empty. The window stays (the switcher,
  the empty desk, the nav's Hosts header) for hosts.json's hints and the
  typed-path start.
- **Clicks in the rail do not move the keyboard focus** (mousedown does
  not focus), so the tile being typed in keeps the keys; Tab still
  reaches the rail.

## dun-acp: no desktop header; windows pop out into their own browser window (Carl 2026-12-11)

Carl: "header bar on desktop (switch to, domain, session, closed) doesn't
need to exist; session should be full height" and "there should be a way
to break a tab out into its own window" (docs/dun-acp.md "No header bar"
and "Pop-out windows").

- **The side bar holds what the header did.** The side bar is always
  there (expanded or its rail), so its top is the place for its own
  toggle and Switch to…, and its foot for the host and the sessions'
  count. Kept out of `SideNav.tsx` (`NavEnds.tsx`), whose lists change
  often.
- **A pop-out is the desk's page, not a window the desk drives.** It
  boots and connects on its own (`/?win=<id>`), as a second desk on the
  same session already does, instead of the desk relaying its state over
  a channel. So it needs no new protocol to the gateway, works the same
  for direct desks and the hostless app (its own tunnels; the device keys
  are in this browser's storage), and keeps working when the desk closes
  or reloads. The cost is a second connection (and in the hostless app a
  second handshake) per pop-out.
- **The desk keeps the tile, marked, rather than removing it.** The
  layout stays as it was, Bring back is one click from the place it went
  from, and there is nothing to restore; a closed pop-out just shows its
  tile again.
- **Liveness by a Web Lock, a poll where there are none.** A lock the
  pop-out holds is freed however it ends (closed, crashed), with no timers
  that a hidden window's throttling would make lie; plain-http desks on a
  LAN address have no locks, so there the desk asks who is out every 10 s
  (messages are not throttled as timers are).
- **The pop-out saves nothing.** Only the desk writes the desk, so two
  pages cannot overwrite each other's layout.

## dun-acp: forms in Markdown through flowdown, drawn by the desk, answered in the log (Carl 2026-12-11)

Carl: "Forms in markdown! See flowdown?" (docs/dun-acp.md "Forms in
Markdown").

- **Keep react-markdown; take flowdown's model, and its renderer only for
  widgets.** Two routes: (a) keep react-markdown and add flowdown's
  fences and widgets; (b) replace the renderer with flowdown's
  `<Markdown>`. (b) would work (its `components` take `a`, `img`, `pre`,
  `table` and a `diagram`, so the desk's links, code, mermaid and tables
  port) but changes every message: its own parser, callouts, steps, tabs
  and `$` handling, raw HTML parsed and sanitised instead of shown as
  text, and a 40 kB renderer in the main chunk, for forms most messages
  do not have. (a) as asked does not integrate fully: flowdown's remark
  plugin is its callouts and containers, not the quiz or the widgets,
  and its quiz React parts render only inside its own `<Markdown>`. So:
  react-markdown stays; an ask/quiz fence is read by flowdown's quiz
  model and drawn by the desk (which also makes it look like the
  elicitation form, as asked); and only a message with widget tags is
  drawn by flowdown's `<Markdown>`, lazily, with the desk's components.
  Nothing a message without forms renders changes.
- **The answer is the person's next message, and the record.** Sent like
  a typed message (queued while a turn runs), with a heading naming the
  form, so the agent reads it and the desk reads it back: a form is
  answered when a later message of the person's holds its heading. A
  reload, a replayed log and another desk agree without anything stored
  beside the log. A record (local storage, or a gateway note) was the
  other choice; it would be per-desk, or a new log kind, for what the
  message already says.
- **Widgets are recorded on the desk instead.** A widget's `send` text is
  the agent's own words, so a message cannot be tied to the widget that
  sent it; this desk keeps what it sent (local storage, by the session
  and the message) to draw the widget as sent after a reload.
- **Every widget send is shown before it goes.** The asked rule was "if it
  differs from the visible form"; a widget's message is the agent's text
  plus the values, never what the form shows, so it always differs: the
  desk always shows it. State stays in the page; of the app's actions
  only copy is allowed (flowdown drops any other before the host).
- **All questions at once, one Submit.** flowdown steps through a form's
  questions; the desk's elicitation form shows its fields together with
  one Submit, and the two should behave alike.

## dun-acp ships in dun's signed release and updates itself (Carl 2026-12-11)

Carl: "the steady state is a signed release that hz pulls itself; his
websign signature is the deploy approval." (docs/relay.md "Updating".)

- **Part of dun's release, not its own.** `make dist` builds
  `dun-acp_<os>_<arch>.tar.gz` beside dun's, and the one manifest lists it
  as the artifact `dun-acp`. A second manifest or a second key would be a
  second thing to sign and to rotate; one signature already covers the
  tools dun pins.
- **A new artifact, not a new schema.** Every dun since v0.1.1 refuses a
  schema it does not know but reads any artifact; a schema bump would
  strand every installed dun. `TestManifest_OldClients` pins it, and
  v0.19.0's update code was run against a manifest with `dun-acp` in it.
- **dun's update code, not a copy.** `update.Updater` gained `Artifact`
  (which entry, and which file in the archive), `KeepPrevious` (the old
  binary as `.prev`, by a hard link taken before the rename) and `RunNow`
  (no daily limit); every check (the key, `key_next`, the trusted
  comment, the replay and downgrade refusals, the sha256 and size) is the
  one dun runs.
- **A timer, not a loop in the server.** A oneshot unit on a timer
  (`dun-acp service install --update-timer`) installs and then restarts
  the gateway's unit with `systemctl --user`. The gateway itself carries
  no update code path, and a failed update cannot take the gateway down
  with it. `update --watch` exists for a host with no systemd; under
  systemd as its own unit it exits 75 for the unit to restart it.
- **install.sh does not trust what it has not verified.** It checks the
  manifest's signature with minisign, or with openssl doing minisign's
  checks itself, before it runs anything it downloaded; asking the
  downloaded dun-acp to check its own archive proves nothing. The key is
  the one the serving dun-acp pins, filled in when it serves the script.
- **A release serves only its own desk.** The hostless app's page holds
  the device keys' use and the tunnels' plaintext, so a release refuses
  `--desk`; a development build may, and says "development build".
- **Testing with a throwaway key.** The `updatetest` build tag (never in
  `make dist`) reads the key and the manifest URL from the environment;
  a release binary cannot be pointed at another key.

## dun-acp: an invite-only relay, invites signed offline (Carl 2026-12-11)

Carl: "limit registration to invite codes that you can generate for me,
and put it on public". docs/relay.md "Invite-only relays".

- **Invites are Ed25519-signed by an operator key the relay never holds.**
  The hz service runs as a user whose state Carl cannot read, so a token
  in its state would need server access to use; a public key on the
  server needs none, and a compromised server cannot mint.
- **An invite admits a system, and members admit members.** The relay
  cannot read the list (it would learn names), so it keeps hashed member
  keys per system relay id; a device redeems with its own signature, and
  vouches (signs) for each host or device it adds. A mailbox or relay id
  is never proof: every entry point checks a signature by a member key.
- **Redeemed after the authenticator, checked before it.** Going back in
  the first visit makes a new system id; redeeming at the end spends the
  invite once, on the system that is kept.
- **Rate limits later** (Carl 2026-12-11: "per-IP / per-user rate limits
  come after going public — the invite gate is enough for now").

## dun-acp finds a host's ACP agents, installs dun from its signed release, and pins sessions to their install (Carl 2026-12-11)

Carl: "When we start an agent in a host, we should be able to select any
agent, and it should be able to see what ACP enabled agents we have on the
host; if none, we propose dun." (docs/dun-acp.md "Agents on a host (as
built)".)

- **A table, not a scan.** Only the files a known table names (dun,
  claude-agent-acp and claude-code-acp, codex-acp, gemini) and agents.json's
  entries are ever run. Running whatever is on PATH to see whether it
  speaks ACP would run anything.
- **Verified with initialize.** A file of the right name is not an agent:
  each is asked, the answer gives its name and version, and one that does
  not answer is listed with why rather than offered. Cached by path, size
  and mtime, so a gateway start costs a probe only for what changed.
- **One install, one agent.** Two dun installs (a source build in
  `~/.local/bin`, a release) are two agents with stable ids from their
  folder, labelled by version and place, deduped by real path. One "dun"
  agent that resolves to whichever is first on PATH would make a session
  run a different binary after a PATH change.
- **The managed dun beside, never over, the person's.** It goes in
  dun-acp's own data folder, one folder per version, not on PATH. A
  person's `~/.local/bin/dun` is theirs (Carl's is a source build); a
  tool that replaced it would be a tool to distrust.
- **dun's update code and key.** The install is `update.Updater` with
  every check dun and dun-acp make for themselves; no second path to
  verify, and an unsigned or altered release installs nothing.
- **Previous kept, not every version.** The current and the previous
  version stay, so a session started before an update keeps its file
  through one update, and a rollback has something to go back to; older
  ones are removed.
- **Sessions pinned, never moved silently.** A session runs the install
  it started on; if that is gone or now says another version, the desk is
  told and the person chooses to go on with the default. Resuming a
  conversation on another agent or version without saying so would make
  its earlier answers look like this agent's.
- **Model setup is not here.** A dun with no model says what to run on
  the host; doing it from the desk is its own piece of work (aw4 issue).

## dun-acp lists dund's sessions through dun, and opens them as dun does (Carl 2026-12-11)

Carl: "I have a ton of sessions in intellij acp, why do they not show up?
... I thought the ACP would still be using the dund system." (docs/dun-acp.md
"dund's sessions in the desk (as built)".)

- **dun's list, by running dun.** The gateway runs `dun sessions --all
  --json` with the host's dun rather than reading dund's registry and the
  session files itself. That list (dund's live state, the saved files, the
  last request from each transcript's end) is what the TUI's `/resume`
  shows, and its code is dun's: linking it into dun-acp would pull in the
  harness (agentkit and the rest) and fix dun-acp to one version of dun's
  file layout. A process per listing is cheap next to that, and is cached
  for 5 s.
- **The default dun opens them.** A dund session belongs to dund, not to
  the install that started it; every dun on the host reaches the dund its
  home names. So dund's rows open with the host's default agent when it
  is a dun (else the first dun), through `session/load`, the path a
  gateway session already takes when the gateway holds no log of it.
- **Attach, never copy.** Opening a live session attaches a second client
  to the same engine (dund multiplexes them), so IntelliJ and the desk see
  one conversation, prompts from either shown in both. Copying or
  rebuilding it under a gateway id would fork the conversation silently.
- **One resume at a time, in dund.** Two clients resuming one saved
  conversation at once each started an engine on the same transcript.
  The fix is dund's (a resume in progress per id; the second waits and
  gets the first's session), since any two clients can race, not only the
  gateway and an editor.
- **The origin is recorded where it is known.** dund records who started
  a session (the first client to say what it is, or web for the HTTP API)
  and keeps it in its registry; the gateway remembers the origins it sees,
  because dund forgets a session an editor closes and the saved file says
  nothing of its client. Guessing from engine flags (`dun acp` passes
  `--no-suggest`) was rejected: a person can pass it too.
- **Shown once.** A gateway dun session is a dund session; listing it
  twice would invite opening it twice. The gateway's row wins, with dund's
  clients added.

## dun-acp lists Claude's sessions, and forks one in use (Carl 2026-12-11)

Carl's IntelliJ sessions with Claude are Claude Code's, not dund's. The
desk lists them through the adapter's ACP `session/list` (a process of its
own per listing), marked "Claude". There is no live attach in ACP: each
client runs its own adapter, so two clients on one session write one
transcript and diverge. A session Claude Code's live registry holds, or
that changed within two minutes, is opened only after asking, with Fork as
the primary choice and "Resume anyway" beside it; a saved one is resumed.
The gateway reads the registry rather than declaring the AIR writer guard,
because any AIR meta changes the adapter's behavior throughout.
docs/dun-acp.md "Claude's sessions in the desk".

## dun-acp tells the desk what may be updated, and updates only what is its to update (Carl 2026-12-11)

Carl: "How are upgrades handled? I'd like for dun-acp upgrade to inform my
service of dun upgrade opportunity." Then: a per-install "Update
automatically" for release duns. (docs/relay.md "What the desk is told".)

- **Each install by its origin.** The managed dun is dun-acp's, so dun-acp
  updates it. A release dun has its own updater, so dun-acp runs that
  (`dun update`), never its own installer over it: one way a binary
  changes, the one its owner chose. A go install, Homebrew or source build
  is told how, not touched; a source build cannot be compared with a
  release at all. Amended below: a release dun from before `dun update`
  gets the release installed over it by dun-acp.
- **`dun update` rather than a copy of it in dun-acp.** dun's update is
  more than a download: its own state file, dund's coordinated move to the
  new build. The command keeps that in dun.
- **No info rather than wrong info.** The check verifies the manifest
  exactly as an update does; one that fails forgets what it knew.
- **Cached, background.** A desk polls `/agents` every 15 s; the release is
  read every few hours, in the background, and never because of a poll
  alone.
- **Update automatically is opt-in, per install, release only.** It runs
  what the Update button runs, from the timer that already updates the
  managed dun; its last result is kept for the desk.

## dun-acp: an install's file is looked at on every poll, probed only when it changed (Carl 2026-12-11)

Carl reinstalled his v0.19.0 dun with install.sh; `dun --version` said
v0.20.3 and the desk kept saying v0.19.0, "update available", until a
Refresh. Detection ran at start and on Refresh only. (docs/relay.md "What
the desk is told", docs/dun-acp.md "Finding agents".)

- **A stat per install per look, a probe per change.** `/agents` and
  `/updates` stat each row's file and resolve its symlinks again; probing
  on every poll would start every agent every 15 s. Size, mtime and inode:
  an installer that renames a same-size file over the old one changes the
  inode, one that writes in place changes the mtime. The probe cache's key
  has the inode too.
- **Debounced, so nothing runs half-written.** A changed file is probed
  once it is the same on two stats a second apart (five tries, then the
  last answer and the next poll tries again). The request that sees the
  change waits for it, about a second, so the answer it gives is the new
  one; a concurrent request waits on the same look instead of starting
  its own. The wait is an injected `After`, so tests do not sleep.
- **Gone is gone.** A file that vanished is detected again (after the same
  wait: a reinstall may remove before it writes) and drops out, rather than
  being shown at the version it had.
- **The gateway's own actions re-detect.** The managed install and a run
  of `dun update` or a release install already refresh when they end; the
  update timer's Update automatically runs in another process, so the
  gateway watches `updates-settings.json` (where each run's result goes)
  as it watches `managed.json`.

## dun-acp: a transient probe failure is not the file's verdict (2026-12-27)

TestBridgesWatcher hung 268 s in CI (aw4 i_1max116n25066sfm27yjr7): the
rewritten dun's probe failed, the failure was cached for that file's
state, the agent went gone, and the watcher stopped looking (no dun
agent's session ran, by `followsInstall`). Nothing probed the file again
until it changed: a `dun update` on a loaded box could leave the agent
unusable and its sessions on the old build. Likely `ETXTBSY` past its
tries (a fork of another goroutine inherits the write descriptor, Go
issue 22315) or the 10 s initialize timeout; the start failure was not
logged, so which is unknown. (docs/dun-acp.md "Finding agents".)

- **Two kinds of failure.** About the file: not an ACP agent, refused
  initialize, exited before answering, no `protocolVersion`, a start
  refused for a missing file, permission or format. About the moment:
  `ETXTBSY` past `busyTries`, `EAGAIN`, `ENOMEM`, `EMFILE`, `ENFILE`, no
  pipe, no answer within the timeout, the look's ctx ended
  (`probeResult.Transient`).
- **A transient failure is never the verdict.** However many times in a
  row: a box loaded past two looks is slow, not failed.
- **Background looks probe it again; requests do not wait on it.** A
  detection says what it is for (`Look`, one knob in place of `retry`):
  `LookAnswer` (a request: `/agents`, `/updates`, a CLI command, gateway
  start) reuses every cached failure; `LookBackground` (the bridge
  watcher's tick) probes the transient ones; `LookRetry` (Refresh) probes
  every failure. The watcher's tick looks while a dun session's process
  runs, as before, and also while any row, any agent's (codex, gemini
  too), failed transiently. Its re-probe runs beside recheckFiles' one
  look at a time, not in it, so a request never waits on it. A changed
  file's first probe is still the request's, after its settle, as before.
- **The cost.** A program that never answers (a hanging codex-acp) is
  probed once per watcher tick, every 30 s, for as long as the gateway
  runs: a 10 s probe in the background, killed by its PID. Accepted for
  not leaving an install unusable on a loaded box.
- **Every probe failure is logged**, the start's too.
- **The tests write the fake dun in place.** Written atomically, the temp
  file's inode is the one renamed over the path, and a fork can hold its
  write descriptor all the same: the product's rule is the fix.

## dun-acp: a wrapper's version, and no move loop (2026-12-27)

Carl's box: dun-acp-beta logged every 30 s "session 20261216-230102 runs
v0.26.0-rc.2.dev.788.g6dfcfe8; moving it to v0.24.3-beta.406.g1e2f310",
and each move restarted the session's MCP servers and reopened the desk's
chat. `~/.local/bin/dun` is a 455-byte bash wrapper that execs the build
`managed.json` names. `agents-cache.json` had it at v0.24.3-beta.406, the
probe of Dec 16, keyed by the wrapper's file state, which never changed.
Each process said dev.788; `process.older` compared it with the cache's
version; follow moved the session; its new process said dev.788 again.
(docs/dun-acp.md "Finding agents", "Bridges follow a dun update".)

- **A process's initialize answer corrects the detection.** A process
  the gateway started from a row's file, unchanged since its probe, that
  says another version: the row, its label and the cache take it
  (`Server.ranVersion`), before the process is ready, so no look compares
  it with the stale version. Not a re-probe: the answer is a probe of
  that file at that moment; a second probe costs a process and can say
  otherwise (a wrapper that picks by working folder or environment).
- **A session is moved toward an install once** (`session.movedTo`: file
  and version). A move whose new process still says another version is
  not repeated for that install; a new install moves it.
- **A dun script is probed again on each background look** (`isBinary`:
  not ELF, Mach-O, PE; `Detected.script`). Keying the cache by what the
  script runs was the other way: not knowable without running it (this
  wrapper reads `managed.json`). The cost: one dun probe per 30 s tick
  while a dun session's process runs. Only dun's: its sessions follow
  their install; gemini and claude-agent-acp are node scripts, and their
  stale version is a label.
- **A script's failure is not its verdict either.** The watcher also
  re-probes a dun script whose row failed, sessions or not: a wrapper
  run half-written failed "exited before answering", the agent went gone,
  and the watcher stopped looking (TestBridgesWatcher hung 18 min in a
  4 × 500 stress at GOMAXPROCS=1).
- **A background look never probes a changed file.** It keeps the last
  probe's row and state; the tick detects changed files first, settled
  (`recheckFiles`), while a dun session runs or a row is to probe again.
  The re-probe each tick otherwise ran the fake dun mid-write.
- **Close waits for the watcher** (`bridgeRuns`), its look's ctx ended
  by the stop: a look in flight wrote `agents-cache.json` into a home
  being removed ("TempDir RemoveAll cleanup: directory not empty", 12 in
  4 × 500).
- **No graph.** docs/graphs has no bridges or detection flow.

## dun-acp installs the release over a release dun from before `dun update` (Carl 2026-12-11)

A v0.19.0 release dun has no `dun update`, so the desk could only explain
("it installs a new release at its own daily check when its TUI starts").
Carl: for a release-origin dun at a path that is not the managed one,
Update has dun-acp install the release itself. This amends "dun-acp never
puts its own installer over a dun it did not install" above, for this one
case. (docs/relay.md "What the desk is told".)

- **It is what that dun's own check would do.** A release dun's daily
  check installs the newest signed release over its own file; dun-acp does
  the same with the same checks (the managed install's `InstallNew`: the
  manifest's minisign signature, replay and downgrade refusals, the
  archive's sha256 and size), and keeps the old one as `<name>.prev`, as
  dun-acp's own update keeps its previous build, for a rollback by hand. Only for
  a release build: a source build, a go install or Homebrew's would be
  replaced by something its owner did not choose.
- **The press is the consent.** No dialog: the person pressed Update on
  that row. Update automatically does it only with the toggle on and dun's
  `/upgrade off` not set, exactly as for `dun update`.
- **Refuse what is not plainly the person's own file.** The gateway's
  user must own the file and be able to write its folder (the rename is
  in the folder); a symlink is followed only to such a regular file, the
  link left as it is. The file's build info is read again at the press, and
  its state compared after the download, so a file that changed meanwhile
  is not replaced.
- **dund is asked, as `dun update` asks.** The Hello/Upgrade exchange is
  now `internal/dundask`, used by the TUI's check, `dun update` and
  dun-acp; dun-acp does not link the TUI. As with `dun update`, the ask is
  sent to the user's dund whichever dun it runs: it moves to the new file
  at its next quiet moment.
- **Fixtures are built by make, not by the tests.** The tests need a real
  release build's build info; tools/testfixtures' `oldDunJob` built a
  small dun from before `dun update` as release v0.19.0 and v0.20.3 and
  as a source build (`acpgw-olddun-*`), found with `internal/testfixture`.
  Since 2026-12-12 they are the real releases v0.19.0 and v0.20.3 and a
  stand-in source build ("Test fixtures are real old releases", below).
- **A refresh's staleness check and its change are one step.** Checked
  apart (as before), an older refresh that passed the check could mark
  gone what a newer one had just served; the extra re-detections made it
  likelier, so `RefreshAgents` holds `detection.apply` across both.

## dun-acp: the desk's look is a type, spacing and colour scale, and calm (Carl 2026-12-11)

Carl: "Let's make the font more readable, the NEON border and agent
colors are too painful on the eyes. The message icons are too large, and
have too much padding. Our main focus next is legibility of fonts, size,
spacing, and padding/margins." He kept the bottom hint bar; the primary
action stays on the right. The scale is in docs/dun-acp.md "The look".

- **Variables, not pixels.** The desk had sizes from 9 to 24px chosen
  rule by rule (fifteen of them, with 12.5 and 11.5), so related text
  drifted apart. A scale of eight sizes, one mono size and five spaces
  in `:root` makes "the same kind of text" one value; the phone changes
  the scale, not the rules.
- **Prose 15px at 1.55, capped at 84ch; code and output full width.**
  Messages were 13px at 1.45 across the whole tile (over 160 characters
  a line at 1440px). The cap is on a message's paragraphs, lists and
  headings, not on the message, so a table, a code block or a diagram is
  not squeezed to the prose's width.
- **Mono at 13.5px.** A mono face's x-height is larger than the UI face's
  at the same size; 13.5px mono sits at 15px prose's x-height, so inline
  code, code blocks and output read as the same size. The terminal and
  the editor take the same value (xterm cannot read CSS, so `look.ts`
  reads the variable when a terminal opens).
- **The system face, no web font.** Inter was first in the old stack but
  never shipped, so most machines fell through to system-ui anyway. A
  download would add a request and a flash for a small gain; the stack
  names each platform's UI face.
- **No glow on focus.** The focused window had a 2px border in the
  session's saturated colour (teal, often) or the bright blue; on a dark
  desk it is the brightest thing on screen and pulls the eye away from the
  text. Focus is now a border a few steps lighter (3.2:1 against the
  panel, the WCAG 1.4.11 minimum for a UI boundary) and a 2px mark on the
  tab in the session's colour.
- **Muted identity colours.** The twelve hues keep their OKLCH hue and
  light/deep alternation, so sessions stay told apart; chroma drops to
  0.07–0.09. Each still has 4.9:1 or more on the panel. Every desk's
  colours change once (the hash is unchanged, so a session keeps its hue).
- **Text softened, contrast kept.** Body text from `#e6e8eb` to
  `#dcdfe4` (13.6 to 12.5:1); the primary button from `#3d7bf0` (white
  3.97:1, under AA) to `#3268d2` (5.19:1). Muted, faint, links, code and
  the kind labels are 4.8:1 or more; diff line numbers 3.3:1 (they are
  not read as text).
- **Tool cards: the kind is a label, not a badge.** "tool", "run", "read"
  were boxed chips as loud as the title; now an 11px uppercase word in
  `--faint` (edit and run keep a hint of their colour), and "done" is
  `--faint` too, so the title and the output carry the card.

## dun-acp: projects are registered folders; a project's AGENTS.md says how its subprojects start and finish (Carl 2026-12-11)

Carl: "I frequently, in IntelliJ, have organization of agents, so I can
quickly start new goals within some sort of project context. A project
folder with subfolders, and I can create a new subfolder from a prompt";
then "GOAL.md is not required. A parent project may just have rules about
subprojects like AGENTS.md", and "rebase on main as a teardown and deal
with conflicts, but ask me a question for a clarification". (docs/dun-acp.md
"Projects (as built)".)

- **Registered in the gateway, not marked on disk.** A project is a path in
  `<home>/projects.json` (with its title, prompt, status, sessions), so any
  folder can be one and nothing is written into it. The first cut made a
  folder a subproject iff it held a GOAL.md, and walked the tree for them;
  Carl dropped it: a marker file per goal is a convention every project
  would have to adopt, and the walk cost grows with the tree. The tree is
  the registered paths' nesting, read from one small file; no walk, no
  symlink loop to guard. Unregistered folders are not shown ("Mark as
  project" registers one, as a subproject when a project holds it).
- **How subprojects start and finish is the project's own text.** A
  `## Subprojects` section with `### Startup` and `### Teardown` in the
  project's AGENTS.md (CLAUDE.md when AGENTS.md has none), found from the
  parent folder up to the top project, the nearest winning. AGENTS.md
  because the agents read it anyway and the person edits it there; a
  `.dun/project.md` was the other choice, rejected as one more file only
  dun knows. The section describes a project's *subprojects*, so a
  subproject's own teardown comes from above it, and a subproject that is a
  parent overrides for its subtree. A git worktree carries the repo's
  AGENTS.md with it, so a worktree subproject usually "defines" the same
  section for its own subprojects: the nearest copy is the same text.
- **Startup owns git.** The gateway makes the folder empty (git takes an
  empty folder for a worktree), starts the session there, and sends the
  startup and the person's prompt as two blocks of the first prompt: the
  model reads both, the desk shows the prompt as the message and the
  startup collapsed ("Startup instructions from <project>", by its
  `_meta["dunacp/instructions"]`). Only with no startup anywhere up does
  the dialog offer the gateway's own worktree (branch `goal/<slug>`, at the
  subproject's folder, its path added to the repo's `info/exclude` so the
  parent checkout's status and `git add -A` pass it by). Nested in the
  parent rather than a sibling directory, so the tree and the agents' walk
  up for AGENTS.md/CLAUDE.md hold.
- **Done is a process when there is a teardown.** The subproject becomes
  *finishing*, the teardown goes as a prompt to its last session the
  gateway holds (held for its turn's end if busy; a new session in its
  folder if none), and the agent reports with `dun_project_status`: done
  (it moves to Done), open (back to active, with the reason), blocked
  (waiting on a question). A teardown may run long and ask through the
  normal permission and form flow; the gateway lists that session as
  "asking", so the tree says "waiting on you" without a desk holding it. A
  turn that ends with no report since the teardown started marks it
  stalled (Retry, Mark done anyway, Reopen). Without a teardown, Done is
  done. Nothing is deleted.
- **The gateway's own client.** The desk's dialog and the `dun_subproject`
  tool both go through `POST /projects/new`: the gateway is the ACP client
  that makes the session and sends the first prompt, and leaves at the
  prompt's answer or the agent's first question, so the question waits for
  a desk as for any session no desk shows. One code path for both, tested
  in Go; the desk only opens the session after.
- **Names from the prompt, no model.** The folder's name is the first
  sentence's words less filler, five words and 40 bytes at most, unique in
  the parent (a folder or a `goal/<name>` branch taken adds -2); editable
  before creating. Lower-case letters, digits and single `-_.` between,
  so it is a valid branch name too.
- **The side bar's modes are a list.** Main (the side navigation as it was)
  and Projects, Ctrl/Cmd+1 and +2, remembered in the browser; a mode is an
  entry in `navModes` (`desk/src/nav/modes.tsx`), so an organizer Inbox
  is one more. The switch lives outside `SideNav.tsx` so builders changing
  the side navigation do not collide with it.

## dun-acp: a run of tool calls is one line that grows (Carl 2026-12-11)

Carl: "After that comes readability: dun cli has strategies for
packaging lots of items, so does IDEA's ACP — with tool calls being
single line, expandable, with a growing list: '32 tool calls, current:
bash …'." What was built is in docs/dun-acp.md "Tool call groups".

- **From dun's TUI** (`internal/tui/toolrun.go`): the run as the unit
  (the calls of a turn and the thinking between them; a reply, a user
  message or a notification ends it); a header that carries the summary
  and changes in place ("⚙ 5 steps — exec ×4 · 1 failed"), counts by
  kind most used first; a failed call keeps its first lines of error
  visible; one call is drawn as that call's line, with no summary over it
  (`single`); nothing above a live run shrinks while it grows.
- **From IntelliJ's ACP view**: every call is a single line, expandable;
  the group's line names the call running now ("current: …"); a lone
  call is a line too, not a card.
- **Not taken from the TUI**: its per-tool grouping inside a run (`read
  ×4: a.go, b.go`): the desk has room for a line per call once the run is
  open, and a line per call is what opens to that call's card. And its
  box with a height cap that scrolls inside: in a browser the log scrolls;
  a second scroller inside it is harder to use with a wheel and on a phone.
- **A lone call is a line.** A tile of cards made every call as loud as
  the answer. The things a card showed that matter at a glance stay on
  the line: an edit's +added −removed, "N images", failed in red, the
  time. Edits' diffs are one click away, not gone.
- **What needs the person is never folded.** A failed call (red row and
  its error), the call a permission question is about (open as its card),
  the running call and its last output lines: shut, the run still shows
  them, so collapsing never hides a reason to act.
- **Thoughts join the run, prose ends it.** Reasoning between calls is
  part of the work the run summarizes; an agent message is what the
  person reads, so it stands alone and starts a new run after it. A
  thought before the first call stays itself, so a thought already drawn
  does not move into a run when a call follows.
- **Grouped by default, a setting for the old look.** Someone reviewing
  every edit can choose Always expanded (localStorage); Expand all and
  Collapse all are per session and per page (memory), because what one
  opened is about that session now, not a preference.
- **Times only when seen live.** The gateway's log has no timestamps; a
  replay would make every call take 0ms. A call is timed when this desk
  saw it start and finish, and a replayed run shows no time rather than a
  wrong one. Recording times in the gateway's log would fix that; not
  done (the log is "what desks are sent").
- **Computed from the last step.** A long session's log is thousands of
  items and each streamed chunk is a state change; walking it whole on
  each would be the cost Long sessions removed. Items are only appended
  (or replaced by one of the same kind), so only the last run is walked
  again; a reload or a new /clear walks the log once.

## dun-acp: no bounce in the log; a run and a thought are one quiet line; long content is a 40vh box (Carl 2026-12-11)

Carl: "like the TUI, the web UI should strive to not have bounce - I see
with toolcalls/thinking, we remove the last causing the box to jump up -
it also doesn't need to be two lines, and the count can be smaller,
doesn't need a big bar, or even a container box - I like the systems
that if there's a lot of something it opens a scroll box that is about
2/5ths of the screen height so you can scroll it"; "Long thinking needs
to be boxed as well"; thinking titles as the TUI's, "it can just be '#
I should check the logs'". Built: docs/dun-acp.md "Thinking" and "No
bounce".

- **The cause was things that go.** A run's "current:" line and peek
  under its line, "thinking…" in their place, a lone call's peek, a
  thought drawn whole that folded into a run: each left when the next
  thing came, and pinned to the bottom a shorter log moves everything.
  So the line carries what changes (the call running now and its last
  output line, or the thought's title), and nothing under a line comes
  and goes while the turn runs.
- **Held, not just designed not to shrink** (`tools/hold.ts`): a block
  of the running turn keeps the tallest height it had, as the TUI's
  `maxH`. Designing each part not to shrink is not enough: a permission
  card, a failed call's lines or a thought replaced by the next one
  change heights in ways no one listed. The hold is set on the element
  by a ResizeObserver, never through React state, so a measure cannot
  start a render loop (the log's window, `logwin.ts`, had one).
- **Let go only out of view.** Folding the turn's thoughts when it ends
  would move what the person is reading at the moment they read the
  answer. A held block lets go once an IntersectionObserver says it is
  out of the log's view; above the view, scroll anchoring (by hand where
  the browser has none) keeps what is in view still. Measured after the
  turn: the answer in view moved 0px.
- **A thought is open while its turn runs.** Carl wants thinking read as
  it streams and boxed when long; after the turn, its title line is
  enough. The title rules are the TUI's, ported rule for rule, with the
  cases in one JSON shape (`desk/src/tools/thinktitle.json`); the desk's
  test also runs the TUI's `internal/tui/testdata/thinktitle.json` when
  it exists, so the two say the same line.
- **Reverses "not taken from the TUI: its box with a height cap"** (the
  entry above): a second scroller in the log was thought harder to use;
  Carl asked for it. It is capped at 40vh, so the log itself always has
  room to scroll past it, and the wheel carries on into the log at the
  box's ends (no `overscroll-behavior: contain`), so scrolling the
  transcript over a box does not get stuck.
- **No container box, no kinds bar.** The run is a line in the
  transcript, as quiet as a thought's; the breakdown by kind stays as
  words (after the turn) and in the tooltip.

## dun-acp: model setup from a desk is a gateway route, not ACP `authenticate` (2026-12-10)

A dun agent dun-acp detects or installs on a host with no model configured
was offered only a static note — run `dun --setup` on the host — which
assumes a terminal on that host. A user who installed dun from the desk,
on a host reachable only through the relay, has no such fallback: the
agent is detected but unusable. The desk now drives the setup itself.

- **Why a plain-HTTP route and not ACP `authenticate`.** ACP has an
  `authenticate` method with advertised auth methods, and it is the
  standard way a client would drive a login. But dun exposes no auth
  methods today (verified on base: its ACP side advertises none; its
  model setup is the terminal wizard `dun --setup`, and the TUI's
  `/provider`), so there is nothing for `authenticate` to offer and the
  desk could not drive it. The alternative — adding auth methods to dun
  — is a change to dun's ACP surface for a flow that is three fields
  (URL, optional key, model). So the gateway carries it as a route:
  `POST /setup-model`, gated and host-scoped like `/agents`, reachable
  through `/h/<host>/` so a relay-only host works. If dun ever
  advertises auth methods, the route can shrink to a wrapper over them.
- **The key lands in dun's own config, never the gateway's.** The route
  writes through `dunconfig.SaveConfig` — `$DUN_HOME/config.json` on the
  gateway's host, mode 0600 — the same file and the same save path
  `dun --setup` writes. It never touches the gateway's config, hosts
  file or token.
- **The secret never appears in a session log, or in any log line.** A
  setup request carries no session and passes no session log; the
  route's own log line names the config path, the URL, the model and
  whether a key was saved — never the key — and the answers (the
  route's, and `/agents`'s `dun` status) echo `keySet`, never the key.
  The composition test proves all four: setup through the route, the
  key in `$DUN_HOME/config.json` and nowhere under the gateway's home,
  no secret in a session log that exists, and re-detection showing the
  agent configured with setup no longer offered
  (`TestDeskModelSetupComposition`).

## dun-acp: a tab drags to a tile, a tile's edge, the desk's edge, or out (Carl 2026-12-11)

Carl: "Dragging a tab should be able to move the tab to another window
or out of a window." What was built is in docs/dun-acp.md "Dragging
tabs".

- **One pure layout step, moveTab.** Every target (a strip position, a
  tile's side, the desk's edge) is one `wm.moveTab` with a typed target,
  so the drag's code only measures and asks, and every move is tested
  without a browser. Where a drop lands is also pure (`tiles/tabdrag.ts`,
  rectangles in, a target out), so the geometry is tested too.
- **Pointer events, not HTML5 drag and drop.** HTML5 drag gives no
  control over the image, no touch, and fires dragend with no position
  outside the page; pointer events with pointer capture work for mouse,
  pen and touch, keep coming over iframes (a browser tile) and, while a
  mouse button is down, past the page's edge.
- **A threshold for mouse and pen, a long press for touch.** 5px, so a
  click still selects a tab (the click that ends a drag is eaten). On
  touch a drag would take the swipe; holding still 450ms starts one, so
  swipes stay swipes.
- **Out of the desk: the side bar as a drop zone, and a release past the
  page's edge.** Browsers do not report where a pointer drag ended
  outside the page as a drop. Chrome does deliver pointerup with
  coordinates outside the viewport while the pointer is captured, so that
  release pops out, at the release point. Where that is not reported,
  the visible zone always works; the side bar is that zone because it is
  never a target for a tab (a strip at the top would cover the top tiles'
  tab strips, the drop targets people aim for most). Both reuse
  popout.ts.
- **A drag longer than the browser's activation asks for a click.** A
  pop-up needs transient activation (about 5 s after the press in
  Chrome, and mousemove does not renew it); after that `window.open`
  is blocked, and the "allow pop-ups" toast would be wrong. So a late drop
  shows an "Open in its own window" button, whose click is fresh
  activation.
- **Nothing happens where nothing would change.** Beside itself in its
  own strip, its own body's middle, a lone tab to its own tile's edge, the
  desk's only tab to an edge: no shade, and moveTab returns the same
  layout. A highlight always means a change.
- **The desk's outer band before tiles' edges.** Left, right and bottom
  24px; the top only 10px, because the top tiles' tab strips start just
  below it and strips win over edges everywhere else. Only a split at a
  desk-edge tile's edge and a desk edge differ by that band; the shade
  shows which.
- **A session's view keeps its state per session, not per tile.** A move
  remounts the tile's body (React cannot reparent), so SessionTile keeps
  its draft, attachments, scroll and rendered rows in a per-session map
  written as they change (the new tile renders before the old one
  unmounts, so an unmount save is too late), and it is keyed by window:
  before, one SessionTile was reused across a tile's tabs and a draft
  followed the tile from one session to another. Moving bodies' DOM
  between tiles was rejected: scroll offsets do not survive a detach, and
  an iframe reloads.
- **A long folder in the active tab gives way.** The tab strip hides its
  overflow; a long cwd pushed the other tabs and the tile's buttons out
  of reach, so they could be neither clicked nor dropped beside. The cwd
  now ellipsizes first.

## dun-acp: links resolve to previews; the host says what it can show (Carl 2026-12-11)

Carl: "I tried to get a dun session to show me images, is it that the
models don't know how to do this? … if there's a 127 or a localhost or a
path, if we can resolve these, we should be able to render them … HTML
would render in an iframe (and would load related resources). Text files
would be editors. Images rendered." Then (USER, 2026-12-11): "We want to
scan the output, and ask the session host if they can/or do proxy the
resource. Proxied resources have a LRU." What was built is in
docs/dun-acp.md "Links resolve to previews".

- **Both ends: the model was never told, and the desk did not look.** The
  desk showed a path only alone on a line or in `![]()`; a model writes
  "saved to `/tmp/shot.png`". The fix is a sentence in the session's
  instructions (`deskNote`) and a scan of prose and inline code. The note
  goes only to an agent the desk initialized (`clientInfo.name`
  `dun-acp-desk`): dun's TUI, `dun acp` under another client, and the
  gateway's own headless initializations are not the desk, and a model
  told it can show images where it cannot would claim to have shown them.
  It rides the existing instructions route, one place, not a new one.
- **The desk scans, the host decides (USER).** Detection is generous (a
  word with a slash and an extension, inline code, a loopback URL in any
  spelling) because a false candidate costs one line in a batch, never a
  wrong link: a candidate is text until the host answers yes. One POST per
  batch per host and folder, not a stat per thumbnail; a yes is kept 5
  minutes, a no 15 seconds (the agent may write the file next), and stale
  answers are asked again when new answers arrive, which is what new
  output brings. Tool output is scanned narrowly (a loopback URL, a path
  alone on its line): a grep's `file:line:` lines would otherwise all be
  links.
- **The host says "can" and "do"**: `proxied` (a preview of it is open)
  and `cached` (its LRU holds it), shown on the card ("open on box").
- **A capability, not the desk's credential, opens a preview.** The
  frame must be an opaque origin (below), and an opaque origin's requests
  carry none of the desk's cookies, checked in Chrome: SameSite Lax and
  Strict cookies are not sent, `Sec-Fetch-Site: cross-site`, `Origin:
  null`, no `Referer` even under `unsafe-url`. So a frame cannot
  authenticate with the desk's sign-in at all, by design, and the URL
  carries its own credential: `/preview/c/<cap>/`, 24 random bytes,
  granted by a gated `POST /preview/open` for one folder or one port. A
  relaying gateway passes `/preview/c/` through without its gate (it has
  nothing to check) and the host checks the capability; everything else
  under `/h/<host>/` stays gated. The cost: a leaked capability URL shows
  that folder or port to whoever has it until it idles out (12 h) or the
  gateway restarts; it opens nothing else.
- **Opaque origin twice, not a separate origin.** A separate origin per
  preview (a subdomain, a port) would let root-relative URLs work
  untouched, but needs wildcard DNS or another listener, which hz's HTTPS
  proxy, a LAN address and the relay do not have. `*.localhost` works only
  for a desk on loopback. So previews share the gateway's origin and are
  made opaque: the frame's `sandbox` without `allow-same-origin`, and the
  answer's own `Content-Security-Policy: sandbox`, which holds when the
  URL is opened in a tab directly (the attribute alone would not).
  `frame-ancestors 'self'` keeps other sites from framing it. The page
  keeps scripts, forms, popups and modals: previews are of the person's
  own work, and a page without its scripts is not a preview.
- **What a previewed app may not send back**: `Set-Cookie` (an app on
  the port could set `dun_acp_token` on the gateway's site; a cookie set
  in a cross-site context is still a cookie of that site),
  `Clear-Site-Data` (it could sign the desk out), HSTS, `Alt-Svc`,
  `Service-Worker-Allowed`, and its own CSP and CORS. Checked in the e2e:
  the site sets `dun_acp_token=stolen` and the desk's cookie is unchanged.
  Apps that need their own cookies do not work in the frame; the host's
  browser window (below) does.
- **Loopback only, by construction.** The proxy's dialer ignores the
  URL's host and dials `127.0.0.1:PORT` then `[::1]:PORT`, refusing a far
  end that is not loopback. Nothing is resolved by name, so DNS rebinding
  (a name that answers 127.0.0.1 once and another address later) has
  nothing to aim at, and `resolve` accepts only loopback names and
  addresses as written (`localtest.me` is refused though it resolves to
  127.0.0.1: what the host reaches must not depend on DNS). The desk's
  cookies, a relaying gateway's bearer token (`Authorization`), `Referer`,
  the relay header and `X-Forwarded-*` are removed on the way to the port.
- **Only ports the person opened.** A port is a service with its own
  data; the first preview of one asks "Show localhost:5173 from box?",
  kept per host and port in this browser. The gateway does not keep the
  list: any signed-in desk could open a port anyway (it has a terminal),
  so the ask is the person's intent, not a boundary. Files do not ask:
  they are files the person can already open in the editor, and only from
  the places the file routes allow (session roots; images and HTML also
  from dun's output places, as `/fs/image`), confined to the HTML file's
  folder for its relative loads.
- **Root-relative URLs are the capability's root.** Dev servers write
  `/src/main.ts` and `/style.css`; under a path prefix they would hit the
  gateway. Attributes and CSS are rewritten to relative, an import map
  maps `/` (and the root to itself), and a first script maps the URLs
  scripts make (`fetch`, XHR, WebSocket, EventSource; and
  `http://localhost:PORT/…`). A Referer-based redirect was the other way
  and does not work: an opaque origin sends no Referer. What is still
  wrong: an app that routes on `location.pathname`. "In box's browser"
  opens the URL live in the host's own browser window (cobrowsing),
  where its localhost is the host's and nothing is rewritten.
- **The LRU is the host's (USER).** It saves re-reading and re-asking the
  port (a dev server's transform is slow), keyed by path, mtime and size
  for files and by port, path and query for answers, with validators:
  `no-store` is never kept, a `max-age` is served while fresh, an
  `ETag`/`Last-Modified` is revalidated each time. The coordinator's note
  that it saves tunnel crossings is not quite so: a cache on the far side
  of the tunnel cannot save the crossing. What saves it is the browser's
  own cache: every answer carries an ETag, so a repeat view is a 304 of a
  few bytes through the hop or the tunnel. Budgets: 64 MiB, 4096 entries,
  8 MiB an item; numbers at `/preview/stats` and on the hosts window.
- **The relay: the host inlines the page, the frame has no network.** The
  E2E property means the relay sees ciphertext only. A frame's requests go
  to its URL's origin (the relay's) in the clear, so the frame must make
  none. A service worker on the app's origin was the obvious carrier and
  does not work: checked in Chrome 159 (headless shell), a sandboxed
  frame's navigation is not given to the service worker, and a document
  the service worker answered with `CSP: sandbox` (opaque) has its
  subresources fetched from the network, not the worker. A postMessage
  bridge would need to patch every way a page loads (`<img>`, CSS
  `url()`). So the hostless desk asks the host for a bundle
  (`?dun-bundle=1`): stylesheets with their `url()` and `@import`, scripts
  and images inlined as `data:`, fetched through the tunnel, shown as a
  sandboxed `srcdoc` with `default-src 'none'` (data: and inline only).
  It is a snapshot; a live view of a port through the relay is the host's
  browser window, which already streams through the tunnel.

## dun-acp: the desk installs as an app, with no service worker (Carl 2026-12-11)

Carl: "no install pwa on the client? I'd like to be able to install it as
an app on osx". What was built is in docs/dun-acp.md "The desk as an
app".

- **No service worker.** Chrome and Edge dropped the fetch-handler
  requirement for installing (Chrome 108 on Android, 112 on the
  desktop); checked in Chrome 159: `Page.getInstallabilityErrors` is
  empty and `beforeinstallprompt` fires with none. Safari's Add to Dock
  and iOS's Add to Home Screen never needed one. What one would add is
  an offline shell, and the desk does nothing offline: every view is a
  gateway's or a tunnel's. Against that, a worker scoped to the desk's
  root (`/`, where it is served) would sit in front of every request the
  origin makes, the gateway's API, `/h/` routes, `/preview/` capability
  URLs and the relay's `/relay/`, and a bug in it (a cached index, a
  cached answer, an intercepted fetch) could break the relay's E2E
  tunnel or the loopback path for every installed app until it updated
  itself; and the hostless app's code is what its signed release covers
  (docs/relay.md "Where the desk's code comes from"), which a cache of an
  older shell would sidestep. A new desk is already found by
  `version.ts` (the uncached index.html's entry script). If an offline
  shell is wanted later: scope it to `/` but answer only
  `/assets/*` (hashed, cache first) and the navigation (network first,
  the cached shell only when offline), pass everything else through
  without `respondWith`, and keep `version.ts`'s check.
  (2026-12-17: a service worker exists now, for Web Push only, with no
  fetch handler and at scopes no page is at: "Desk notifications" below.
  Everything above about the app still holds.)
- **Relative ids in the manifest, absolute links in index.html.** `id`,
  `start_url` and `scope` are `"./"`, resolved against the manifest's
  URL, so the same file serves a gateway and app.dun, and each origin is
  its own app (its own cookies, desks and badge). index.html links
  `/manifest.webmanifest` and the icons absolutely, as Vite already
  names `/assets/…`: the desk is served at an origin's root, and the
  gateway answers any unknown path with index.html, where a relative
  link would resolve under that path and get the page back.
- **The offer is a row in the side bar's foot, not a banner.** The desk
  keeps `beforeinstallprompt` (preventDefault: no mini-infobar) and
  offers it where the account and host already are. Safari has no event,
  so it gets a line saying where its menu item is; the iOS line covers
  iPhone, iPad (which says it is a Mac, with touch) and other iOS
  browsers (all WebKit, all Share → Add to Home Screen). Firefox on the
  desktop does not install sites: nothing.
- **The badge counts sessions waiting on you, and only the desk sets
  it.** The badge is the app's, shared by its windows; a pop-out knows
  only its one session and would overwrite the desk's count. "Waiting"
  is `session.status` (an ask, connected, not ended), the same as the
  side bar's amber mark, so the two cannot disagree.
- **Titles name the focused window.** The Dock's and Mission Control's
  window lists show titles; "dun-acp" on every window said nothing.
  The title is set from the store by one subscriber (pwa.ts), which
  replaced the pop-out's two setters, so a session's title arriving
  later renames its window.
- **Standalone, not window-controls-overlay.** WCO would put the tabs in
  the title bar, but macOS's window buttons sit at the top left, over
  the side bar's toggle and Switch to…, and the strip would need drag
  regions (`app-region: drag`) that do not swallow tab drags. Not worth
  it for a title bar's height.
- **Icons are files, drawn once.** The dun man (site/apple-touch-icon.png,
  16x16 cells) scaled by whole cells, nearest neighbour, on a dark tile:
  the `any` icons with the macOS icon grid's margin and corners (Chrome
  on macOS shows them as given), the maskable one full bleed with the
  man inside the 80% safe circle, the apple-touch-icon opaque and full
  bleed (iOS and Safari round it). Committed as PNGs; nothing generates
  them in a build or a test.

## Start asks the provider at once, and each URL once a process (Carl 2026-12-11)

- **Probes at start run together and are decided in order.** The window,
  the reasoning-replay decision and the tokenizer's discovery start before
  the servers' grace; `/props` candidates are asked in parallel and a
  candidate counts only once every one before it has said no, so the
  answer is the sequential walk's. At a 50 ms gateway that took the start
  from 0.87 s to 0.33 s (`internal/harness/probes.go`).
- **One `/props` read a process serves every reader.** Same URL and key,
  same answer: the window (agentkit's rule, `windowRule`) and the template
  (`templateRule`) are read off one walk, kept as agentkit kept its read
  (an answer or a definitive absence; never a fault).
  `TestWindowRule_AgreesWithAgentkit` holds dun's rule to agentkit's.
- **Nothing about the provider is kept on disk.** After the above a cache
  saves one round trip, and would serve a window or template from before a
  model swap for its TTL. Why: `docs/notes/startup-probes.md`.

## Startup: a shared server answers within the grace; the window off the start path (2026-12-27)

Opening a chat on Carl's box took 6-11 s, nearly all the engine's start:
"built-in servers" was 5.00 s on 45 of the 54 starts in his ledgers
(2026-12-14 to 12-27), and "model's context window" 4.80 s on one.

- **dund's replies are read from the peer link's creation.** A shared
  server's start (`mcp_share`) and an OAuth token wait on a `peer_reply`
  inside `harness.Start`; the reply waited behind the peer handler, which
  the engine installs after Start. The server never answered within the
  grace. Now `peer_reply` goes to `inputStream.replyFn`, installed with the
  link. An engine under dund with one shared server: 5.12-5.22 s →
  0.28-0.31 s to ready (`TestEngine_SharedServerAnswersWithinTheGrace`).
- **The grace still waits for a server the person added.** Asked to stop
  waiting for them: the grace's reason covers them. The first prompt's
  MCP section is made once (the prompt cache) and lists every server as
  it is then (483b6e93, 2026-11-30); a server that misses it is listed
  "(starting)" and announced later as an aside. A user server that does
  not answer still costs the 5 s.
- **A first message does not stop the reader (2026-12-28).** dund writes a
  session's first message before it answers the engine's `mcp_share`. The
  reader sent the message on `users`, unbuffered, which the turn loop reads
  only after Start: the reply behind it was read once the grace ran out.
  78ba0ff9 fixed the handler, not this order. A spike at 436fcdf5, dund
  with one shared server: every start logged "built-in servers" 5.00 s; a
  spawned child's first model request came at 6.18 s against 1.2 s with no
  server, and its parent paid the same. Now the reader appends user
  messages to a queue (`inputStream.uq`, in order, unbounded: a bound would
  block the reader again) and `pumpUsers` hands its head to `users`. A
  message read while one is queued joins the queue, not the running turn
  or an open question, so order holds. A stop closes `users` after the
  queue drains, as before. Engine under a fake dund that writes a message
  first, 5 runs: 5.28 s → 0.30-0.34 s to ready; "built-in servers"
  5003 ms → 12-18 ms (`TestEngine_SharedServerAnswersBehindAFirstMessage`).
  No other frame blocks the reader: every other kind queues until its
  handler is installed, and no installed handler waits on another frame.
- **Start does not wait for the window or the replay decision.** The first
  prompt build waits for them (`awaitProbes`); nothing before it needs
  them. No window is guessed. Until the answer `/context` says none; when
  it lands the engine sends its settings again (`Config.OnWindow`). A
  start whose `/props` answers in 3 s: 3.07-3.12 s → 0.04-0.05 s to
  Start's return; the first request waits the rest.

## Tests: no sleeps, no builds; the local gate is the change and the pins (Carl 2026-12-11)

- **No time.Sleep in a test.** "we want to drop out all time.Sleep, right?
  bad in test." A test waits for what it means: a channel or hook the code
  has, `internal/testwait` (a bounded poll of a state whose deadline is a
  failure), or an injected clock; "nothing happened" is a sync point and
  then an assertion. About 250 sleeps went; the few that pace a fake on
  purpose are in `tools/testlint/allow.txt`, each with why.
- **No test runs the go command.** "We should NOT build binaries in test.
  Running a binary for artifact conformance seems normal." What tests run
  is built by `tools/testfixtures` beside go test (`make test-fixtures`);
  the two-worktree guard, which runs go test by its nature, is a make step
  (`tools/two-worktrees.sh`). `tools/testlint` is a test that fails on
  either, and on an allow entry that matches nothing.
- **The local gate is `make test-changed` and `make test-pinned`.**
  test-changed runs the changed packages and their importers, then the
  new or changed tests with -count=5; test-pinned runs only the packages
  whose tests reach the pinned tools (`tools/pinned-pkgs.sh`), with
  `DUN_POLY_LSP_MCP`/`DUN_RAGLIT` and not PATH, so it keeps the test cache.
  The full suite is CI's run on the tagged commit; `make test-pinned-all`
  is that run locally. Was: the full make test once and the pinned full
  suite again before every merge.
- **make test's steps run side by side**, and go test runs internal/harness
  and internal/acpgw in shards (`tools/gotest.sh`), their serial tests being
  the long pole. Timings: `docs/notes/test-times.md`.

## project.Roots answers from a per-process cache while the tree is unchanged (2026-12-11)

An engine's start ran git 93 times, 81 of them the same two `rev-parse`
questions about one directory. `Roots` keeps an answer while what git
read is as it was: no `.git` between the directory and its top, and
`top/.git` the same directory or the same unchanged file (a linked
worktree's). A non-repo is never kept, so a `git init` is seen at once;
the git discovery env vars are part of the key. 23 git runs remain. Not
shared across processes: each engine is its own, and a cross-process
cache would have to be invalidated by the same checks, which cost what
they save.

## Startup: instant, and every phase timed (Carl 2026-12-11)

"dun starting should be INSTANT, dun ready doesn't have to be, but I'd
like to know WHAT is taking all the time." The desk's open session looked
like it did nothing for too long.

**The ledger.** `harness.PhaseClock` times a start from the process's own
start (the kernel's record: /proc on Linux, sysctl on macOS, so the
runtime's and the packages' init are its first phase) to ready, and a
turn from the message to its first model request. Each phase has a start
offset and a time; `Begin` names the phase that runs now (so a client can
say it), `Span` times one beside the path (the staleness check, the
housekeeping, a server's start). Always on: a phase is a lock and an
append. It goes everywhere at once: `--timings`/`DUN_TIMINGS=1` print it
as it runs; the engine's log always gets `dun: startup …` and `dun: turn
N: first model request after …`; `<session>.timings.jsonl` keeps every
ledger and `dun doctor` shows the newest; the engine sends `phases`
events (a state type, so a late snapshot has the latest), which the ACP
bridge passes on as `session_info_update` `_meta["dun/phases"]` with its
own part of session/new (`docs/acp.md`, "Startup phases"), and the desk
shows "Starting dun: <phase>… <s>" and keeps the summaries in the
session's settings. Over ACP because the desk on Carl's Mac (a release
build, through the relay) is where the slow case is and nothing here can
reach it: the phases say there what took the time.

**What was slow, and what changed** (desktop, warm repo, the base being
main after the probe work, `docs/notes/startup-probes.md`):

- *session/new waited for the engine's whole start, then up to 5 s for
  its settings and model list.* dund's create returns at the engine's
  `session` event, which came after `harness.Start`; then `awaitConfig`.
  Now the engine names its session right after its session file and
  profile (before the worktree, the housekeeping, the servers, the
  provider's probes and the tools), and the bridge answers with the
  provisional model option; the rest is `config_option_update`. A message
  sent meanwhile waits in the engine's input stream for the first turn.
  A failure of `Start` after the name is a fatal error event in the
  session (dund's capped restarts end it) instead of create's error.
  session/new 0.15-0.24 s → 0.08-0.09 s (0.6-1.2 s before the probe
  work); of that, ~0.05-0.07 s is the engine's process start and package
  init (chroma's lexers and styles, jsonschema: `GODEBUG=inittrace=1`),
  which only a lazier import graph would cut.
- *The source-staleness check ran before every start of a source build*
  (1.08 s measured on Carl's desktop; a replay of its walk over the dun
  checkout: 0.8 s warm, 8.6 s cold, 21,000 directories of benchmark output
  under the ignored examples/harbor/jobs). Now it runs beside the start,
  lists the repository's files (`ls-files -co --exclude-standard`, 10 ms)
  instead of walking, skips nested repositories and worktrees on the walk
  it falls back to, and a stale binary is rebuilt in the background in a
  process of its own (beside the binary, then renamed over it; one at a
  time, `$DUN_HOME/logs/rebuild.log`). The next start runs it: this one
  no longer re-execs. `DUN_AUTOBUILD=wait` is the old way.
- *Housekeeping* (pruning trees and sessions, the closed folds in dund:
  20-60 ms) runs in the background; nothing a session needs waits on it.
- `node --version` (30-60 ms) is asked when the session file is known,
  not when Start begins.
- *The prompt build.* Carl's 0.66 s between "tools ready" and "built
  prompt" did not reproduce here (0.03-0.09 s from the message to the
  first request, warm, with and without dund); the turn ledger now names
  its parts (turn setup, prepare turn, turn ledger, the message into the
  session, turn start, docs and memory recall, prompt build), so the next
  slow one says which.
- *The cold 3.5 s* did not reproduce either: a fresh `DUN_HOME` and a
  fresh repository, no dund, was ready in 0.19 s and sent its request at
  0.22 s; a cold dund start is ~0.16 s of session/new. Its candidates
  (a tool fetch, dund's first index of the project, the registry's
  refresh) now show as phases where they block.

Not done: the per-process package init, and a dund-chosen session id
(which would let create answer before the engine runs at all): the first
needs the import graph split, the second changes how dund and the engine
agree on a new session.

## Tests move a virtual clock past waits, and drain raglit's queues themselves (Carl 2026-12-11)

Carl, on the remaining slow tests: "dund's 2s change-notification delay
can't be shortened in tests: virtual clock?" and "raglit: virtual clock?"
(i_1m9ktqh59cpyntnz7b23v9, i_1m9ktq82733fvqr3s600kw).

- *internal/vclock*: a `Clock` (Now, AfterFunc) that is the time package
  by default, and a `Fake` that moves only on `Advance`. Its funcs run
  inside Advance, on the test's goroutine, so when Advance returns every
  func that came due has run; `WaitPending(n)` is the sync point before
  an Advance when the component arms its timer on another goroutine.
- The tools/list_changed coalescer (harness/coalesce.go, used by the
  harness and by dund's MCP gateway) arms its 2 s wait on a clock instead
  of a sleeping goroutine; `Gateway.SetClock` sets it (and the grace stop)
  and dund's gateway holder passes a test's clock through.
  TestMCPSocket_ListChanged is now exact: no listing at 1.999 s, one at
  2 s (the fake server counts its tools/list), none after the quiet wait.
  2.06 s → 0.03 s. TestCoalescer likewise, with no real delay.
- The two dund upgrade tests that proved "not restarted" by watching
  UpgradeReady for 50 ms: one waits for the loop's next pass (it retries
  and fails again), the other needs no wait at all (a failed install ends
  the loop, and ready is sent only past a successful one).
- *raglit has no way to skip its runner's idle wait*: v0.11.1's
  `Runner.runQueue` waits a hardcoded 500 ms when a pass finds no job, with
  no field, env, flag or wake on enqueue (`Worker.IdlePoll` is Worker.Run's
  only). It does have a synchronous call, `Worker.Drain`. So ragd's tests
  open the Host with no runner (`openHost(..., false)`) and their waits
  drain the queues on the test's goroutine, with the metered workers the
  runners would make: a real indexing pass, at once. The tests whose
  subject is the runner (TestTwoRunners, TestCloseDrainsAndTheNextStartResumes,
  TestSearchDoesNotWaitForIngestAdmission) keep it. internal/ragd 26.5 s →
  3-4 s.
- Not in the product: a drain from the enqueuer would bypass the runners'
  width (codeRunners = 2), and the 500 ms is only the first job's latency
  after an idle queue. The fix at the source (wake on enqueue, or a
  `Runner.IdlePoll`) is written up for raglit in i_1m9kwx3e6e9fahb32n1ytt
  (raglit's own: i_1m9kv17mv57717698kx3w7); once released, dund's
  TestRagCommandsOverTheSocket (0.56 s, a real runner) and the three
  runner tests stop paying it too.

## dun-acp: a debug panel, and bug reports through the server that served the desk (Carl 2026-12-11)

Carl: "Perhaps we need shift shift d for debug so we can get app.dun debug
logs - network, rendering, timings, etc", then "integrate with aw4 to get
bug reports!", "and error logs". docs/dun-acp.md "The debug panel" and
"Bug reports and error logs" have the whole of it.

- *No chord of its own.* Carl finds Shift Shift awkward and it is likely to
  give way to Ctrl K (once for the palette, twice for a sticky keyboard
  mode). The panel is a Ctrl K row and an action id (`debug.toggle`);
  today's keyboard mode binds `d` to that id and nothing more.
- *Always recording, nearly free.* A ring buffer that only counts; the
  panel is a separate React root that reads it twice a second, so opening
  it changes no count and closing it costs nothing. The release build
  profiles (`react-dom/profiling`): the bug to catch is in app.dun's
  release, not in a dev build.
- *Idle commits are the loop signal.* A render loop renders when nothing
  arrives; a busy stream renders because frames arrive. Counting commits
  in seconds with no input separates the two, so the flag is red only for
  the first.
- *Redact as recorded, and again when it leaves.* Nothing in the recorder
  is a secret, so a pasted report is safe; the server scrubs again with
  its own secrets.
- *The desk knows no tracker.* It posts to `/debug/*` on its own origin; a
  `Sink` chosen by the operator's private config forwards it (`none` by
  default, `aw4` for ours). The browser never holds the tracker's key, and
  a user's host never forwards: the reporter lives on app.dun or an
  operator's gateway.
- *Identity is the system and the device, signed.* The relay knows systems
  and their member keys, not people; a device signs each report and the
  app checks the key's membership. Names are labels. A user id comes later
  through `bugreport.Users`.
- *aw4 as it is.* Only the report-only ingest key and `POST /api/v1/report`;
  the reporter rides in `context` because aw4 refuses unknown fields today,
  and the `reporter` field is a config switch for when it takes it.

## app.dun systems belong to users; the invite is the approval (Carl 2026-12-11)

Carl: "Let's get app.dun user IDs, an invite should carry a user id.
(Patch mine to have my email)"; "when we have new users, they get their
own id, supply email (we should validate email), and a name"; "we assume
a sendgrid token"; "but an invite is already approved". As built:
docs/relay.md "Users".

- *A user is the relay's record of whose system it is, not a login.*
  Identities stay keys. A user (id, email, display name, emailVerified)
  is bound to a system's admission; one user may have several systems.
- *The operator's word is signed into what carries it.* An invite with a
  user is version 2, its user under the operator's signature (a version
  1 invite, no user, is still minted when there is none, so older relays
  read it); an existing system is bound by a signed statement (`relay
  user set`), verified against the operator keys as a revocation is,
  replay-protected by time, nonce and a per-system monotonic time on
  disk. The operator's email counts as verified.
- *An invite that names no user asks the person*: email and name, the
  email's syntax and mail domain (MX, else an address) checked at entry,
  the id made by the relay. A code mailed to it confirms it.
- *Verification gates nothing.* The first cut held a system back after an
  hour unconfirmed; Carl: "but an invite is already approved". The
  operator approved the person by inviting them; the email is contact
  data for reports and later mail, so `emailVerified` is a flag on the
  user and nothing on the relay reads it. With no mailer, redemption
  works and the email stays unconfirmed.
- *SendGrid behind a `Mailer`*: the production mailer is SendGrid's v3
  Mail Send API with a Mail Send-only key from a private file in the
  relay's state; a log mailer exists for development and is refused
  without `--dev-mail-log`. SMTP was dropped (Carl: "we assume a
  sendgrid token").
- *Who may see an email*: a member of the system that signs
  (`POST /relay/admitted`), and the operator (signed listing). The
  unsigned GET, `/relay/info`, logs and metrics never carry it (logs
  carry the user id, which may not contain `@`).
- *Reports key on the user*: `relay.Server.UserOf` gives the app
  server's reporter `reporter.user` (`{id, email, name, emailVerified}`);
  aw4 should key reporters on `(dun, user.id)` when present, since the
  user outlives a person's second system.

## dun-acp: the desk's keys: the palette key twice, not Shift Shift; Emacs keys in text boxes (Carl 2026-12-11)

Carl: "I find shift shift to be somewhat problematic", "ctrl+k and debug
makes more sense", then "yeah, I'd like to have emacs keys, alt w, ctrl u,
ctrl k in text boxes", and "probably needs intro tutorial". docs/dun-acp.md
"The keyboard first" has the table; the code is `desk/src/keys.ts` and
`desk/src/keymap/`.

- *One key opens everything; the same key again is keyboard mode.* Shift
  Shift was a timing chord (two Shifts in 350 ms) that nothing else uses,
  which is why it collided with nothing and also why nobody found it, and
  fast typists hit it. The palette's key pressed twice, the second time
  while the palette is open and empty, is deliberate and visible (the
  palette's strip says what the second press does). With a query typed,
  the key closes the palette instead, so it never throws away a search.
- *Alt+X everywhere, Ctrl+K only outside text, ⌘K on a Mac.* With Emacs
  keys in text boxes, Ctrl+K there is the kill, so the palette needs a key
  that works inside one: Emacs's own M-x. It matches the physical key
  (`e.code` KeyX when `e.key` is not a letter) so a Mac's Option+X opens
  the palette instead of typing ≈, while a Dvorak or AZERTY layout's own
  x still counts. With Emacs keys off, Ctrl+K, Ctrl+P and Ctrl+B work in a
  text box as before. Inside the palette's own field and in keyboard mode,
  Ctrl+K stays the palette's key, or the double press could not work.
- *Keyboard mode is sticky and only Esc, the palette key or a click end
  it.* `d` toggling the debug panel and `1`-`9` the side bar's mode no
  longer end it (they did under Shift Shift), so a key can be repeated.
  `o` (pop out) and `n v s` (they open the palette) still end it. The
  bottom bar's button is the mouse's way in and is exempt from the click
  that ends it.
- *Emacs lines are the text's lines.* Ctrl+A / E and Ctrl+P / N use the
  logical line between newlines, not a textarea's wrapped line: the
  caret's place in the text decides, so it is the same at every width and
  is tested without a layout.
- *Edits go through execCommand.* `insertText` and `delete` keep the
  browser's undo stack and fire the input event React's controlled fields
  listen for; `setRangeText` plus our own input event is the fallback.
  Checked in headless Chrome: Ctrl+K then Ctrl+Z restores the text.
- *The kill ring is the desk's; the clipboard gets a copy.* Kills and
  Alt+W write `navigator.clipboard.writeText` (silently nothing where the
  page may not), but Ctrl+Y yanks the ring: reading the clipboard asks for
  a permission each time. A run of kills joins only while nothing else
  touched the field, so a paste or an IME between two kills starts a new
  entry.
- *Ctrl+P / N at a field's edge are its Up / Down.* A one-line field has no
  line to go to, and the palette, the finder and the slash menu all move
  their choice on the arrows; a synthetic ArrowUp/Down gives every list
  Emacs motion without each one binding it.
- *What the browser keeps.* Chrome reserves Ctrl+N, Ctrl+T, Ctrl+W (and
  their Shift forms) in a tab: the page never sees the keydown. So no
  Ctrl+W (Alt+Backspace kills a word back), and Ctrl+N works on a Mac and
  is the arrow Down elsewhere.
- *Fields with their own keys keep them.* The terminal (the shell's
  readline), CodeMirror (its keymap; Vim; on a Mac its default keymap
  already has the Ctrl Emacs motions) and the browser tile's key field
  (the remote page's) get no Emacs keys from the desk; password fields
  neither, so a kill never puts a password on the clipboard.
- *Option as Meta, and Esc as Meta when it is off.* A page cannot change
  what Option types, only prevent the keydown; on by default with Emacs
  keys. Off gives Option its characters back, and Esc then the letter is
  Meta for the next key only, as Emacs's Esc prefix. It arms only on an
  Esc nothing else used (keyboard mode, the palette, a dialog, the slash
  menu), so closing a menu does not turn the next b into a word motion.
- *The intro is a card, not a dialog.* `[role=dialog]` stops the desk's
  keys, and the intro teaches those keys, so it must not be one. Each step
  moves on when its own key is pressed. The old keymap stored no flag of
  Shift Shift's use, so every device sees "Shift Shift is gone" once.

## Closing an empty session deletes it, decided by the agent last (Carl 2026-12-11)

Carl: "When we close AN EMPTY session, it should go away - if we enter text
in it, it should stay, but if has NO text, and NO history, it should be
auto deleted". docs/dun-acp.md "Closing an empty session (as built)" has
the whole of it.

- *Every layer checks what it knows, and the one with the transcript
  decides.* The desk knows drafts and its windows, the gateway knows its
  desks and its log, dund knows what reached the engine and what the
  transcript holds. A "no" anywhere keeps the session as it was; only
  dund's "yes" removes dun's files.
- *The race is closed by the lock that writes, not by a re-check.* A
  prompt from another client goes through `session.write` under
  `session.mu`; `DeleteEmpty` decides and marks the session deleting
  under the same lock. So either the message was written (the session is
  asked, the delete refused) or it is refused (the session is gone). A
  disk re-check alone would miss a message on its way through the
  engine's stdin. The transcript is still checked again after the engine
  stops, before anything is removed.
- *Remove exactly what session/new wrote.* Measured against a real dund
  (dun acp, session/new, close): transcript (claimed empty), meta,
  harness record, timings, plan directory; the person token goes with the
  engine. `harness.RemoveUnaskedSession` removes those and refuses an
  asked session or one with a worktree.
- *A close, not a page going away.* Only an explicit close of the last
  window deletes: a reload, a crash or a closed browser tab closes no
  window, so a session opened and left stays until a window of it is
  closed. A pop-out says it let go of the session before it closes, so
  it is not counted as a second desk.
- *Two desks: the last one decides.* The first desk to close lets go of
  the session (it drops it from its lists, as it has nothing to lose);
  the gateway deletes only when no other desk is attached.
- *Drafts became per session and persistent.* They were in memory per
  page; now the text is in localStorage per session key, so a pop-out
  (another page) and a reload see it, and a draft alone keeps the
  session.
- *Other agents' files are theirs.* For claude or codex the session is
  closed (`session/close`) and the gateway's log removed; nothing of the
  agent's own is deleted.
- *Old empty sessions are hidden, and cleaned on request.* Their logs are
  left out of /sessions and counted; "Clean up N empty sessions" removes
  them, with no confirmation (there is nothing in them).

## dun-acp: a dead or disabled host says why and how to fix it; a host is removed by a signed entry (Carl 2026-12-11)

Carl: "my host exists but is disabled, and I cannot get to the invite",
"not being able to remove a host, or a dead host", "Or fix a dead host".
As built: docs/relay.md "When a host is down" and "Removing a host or a
device".

- *One status per host, derived in one place* (desk/src/relay/status.ts,
  pure and tested), from the tunnel's close code and what happened in
  it, the relay's admission and last seen, and what this browser saw.
  The row shows a few words and the likeliest fix; Details shows the
  rest. The admission comes first: a not-admitted system makes every
  host look offline, and the fix is the invite, not a restart.
- *The way in is never hidden.* A failed admission check is an error to
  show, not "nothing to show": the invite stays offered in the System
  dialog, the side bar, the palette and the host's row. Redeeming is
  safe to offer when unsure: it says whether one was needed.
- *Fixes are lines to run, not buttons that pretend.* The app cannot
  restart a dead host; it gives the exact line for its OS (from
  `/_paths` or `/hosts`; both when unknown), with Copy.
- *A removal is an entry the device signs and a host attests with the
  code*, as an add is: no new authority. Another host than the removed
  one checks the code, so a dead host can be removed; with no host on,
  nothing can check the code, and the app says so rather than removing
  locally (a local-only removal would split the list).
- *The relay is told, signed by a device of the system* (`/relay/drop`):
  an invite-only relay drops the mailbox and refuses it (4410) until a
  vouch re-adds it; that keeps a removed host from occupying its
  mailbox. An open relay has no systems to drop from; the hosts' lists
  are what refuses the host, and the app delivers the removal to it
  when it is next on.
- *A removed host stops tight-looping*: hourly, with one log line, and
  `dun-acp system` says how to pair it again. Hourly, not never: a vouch
  (pairing it again) can let it back.
- *Last seen is kept in memory on the relay*, with the relay's start
  time, so a restart says "not seen since the relay started", not a
  wrong time; nothing new on disk.
- *Gateway mode edits hosts.json* (`DELETE /hosts/<name>`), keeping the
  file's other fields and mode; it does not touch the host itself.

## title_for_user: every tool call carries a line for the person watching (Carl 2026-12-11)

Carl: "manipulating toolcall schema to include a show_to_user field that
does the same with the toolcalls" — the same as a thinking step's title:
a short line the person sees, the full thing behind an expand.
`internal/harness/titleforuser.go` has it; the events are in
`session-events.md`, the ACP title in `acp.md`.

- *The name is `title_for_user`*, not Carl's first `show_to_user`, which
  reads as a boolean ("should this be shown?"); not `title` (real tools'
  parameters use it), not `summary` (it invites sentences). One constant,
  `showField`; the events' JSON key is `title_for_user` too. Measured on
  the local model (Qwen4-35B-A3B, `dun -p`, 4 tasks x 2 runs each name):
  title_for_user was filled on 23 of 31 calls (bash 23/23), show_to_user
  on 18 of 28 (bash 18/24); neither name was ever filled on read (0/8) or
  write (0/4), whose arguments say what they do already. Samples:
  "Searching for TODO comments in all files", "Renaming add to sum_two and
  running tests", "Trying venv for pip".
- *Injected where dun builds the tool list* (`rebuild`, tools.go), so dun's
  bash/read/write and a direct server's MCP tools get it alike: one
  optional string property, Carl's description ("One short line for the
  person watching: …"). Not added to `required`; a schema with
  `additionalProperties: false` takes it (it is named, so it is not
  additional). A **strict** tool is skipped: OpenAI strict mode wants
  every property required, and a field the model must fill on every call
  is not an optional line. A tool that already declares the name keeps its
  own and gets it as an argument (never stripped). The input schemas are
  copied, not changed.
- *Stripped before anything runs the call* (`withTitleForUser`, outermost
  in the dispatch chain): the loop guards, the ledger, exec, the file tools
  and an MCP server never see it (`TestTitleForUser_StrippedBeforeExecAndMCP`:
  the fake server logs its arguments). The other arguments go on as the
  model wrote them (raw JSON values: no number through a float64). The
  session file keeps the model's call as sent; history's items take it out
  the same way, so `args` never has it live or replayed.
- *Kept on the record*: `ToolStart.TitleForUser`, the `tool_call` event's
  and history item's `title_for_user`, the ACP `tool_call` title (the
  title IS it when present; the arguments stay `rawInput`), the TUI's call
  line (the call itself in the pager and the plain text), the TUI's group
  line (the latest title, then the tool and count: `✓ Reading its tests ·
  read ×3`), the status line's running tool. The desk shows the ACP title,
  so it needs no change.
- *Cost*: on the default tool set (bash, read, write) +141 tokens of tool
  schema and +21 of prompt per request (Qwen4 tokenizer on the request's
  JSON: 1152 → 1293, 625 → 646), cached with the prefix; each direct MCP
  tool adds about 47. And the model's output: a few tokens per call.
- *Where*: a session a person watches. Off for a sub-agent (its calls go
  to its parent), `--non-interactive` and `--worker`, as the thinking
  heading sentence. The switch: `DUN_TITLE_FOR_USER=0` (1 forces on),
  else the endpoint's provider's `title_for_user` in config.json, else the
  config's top-level `title_for_user`; on when nothing says.
- *A provider that refuses it*: a 4xx whose body names the field or a tool
  schema's parts (additional properties, unknown property, invalid schema,
  `tools[N]`, parameters; not an overflow, rate or budget refusal), as the
  request's error (agentkit's client returns a 4xx before any stream; the
  stream itself is never read in between: a goroutine there held chunks an
  interrupt's partial capture must see, TestInterrupt_SavesPartialAndMarker),
  while the request carried the field:
  the request goes again without it, the session turns it off (one log
  line, one notice), and the next rebuild (on the turn's way out) drops it
  from the tools and the prompt. Off is remembered for the session only.
  Gap: a fold in the same turn, before the rebuild, sends the session's
  tools (the cache prefix) as they were.
- *The prompt* (interactive root only): "While you think, open each step
  with a heading line for the person watching, `# <what you are doing, in
  a few words>`; it belongs in your thinking, not your reply." and, while
  the field is offered, " Fill each tool call's title_for_user the same
  way: one plain line, no # or prefix." The heading is Carl's (2026-12-11:
  "we don't want to prefix it, it can just be '# I should check the
  logs'"); the TUI's `thinkTitle` and the desk's port read a plain `#` to
  `###` heading as the title, outside code fences, and the older forms
  still. A heading that leaks into a reply renders as a heading (Carl:
  "that's fine, because headers are like that"); `demoteStepHeads` still
  demotes only the prefixed forms. On the same 16 runs the model opened 5
  of 36 thinking blocks with a heading, as sentences rather than a few
  words. The cases are one table both clients run:
  `internal/tui/testdata/thinktitle.json` and
  `desk/src/tools/thinktitle.json`, `[{name, text, live, want}]`.

## dun-acp: a direct path over WebRTC; the whole session moves; no TURN, no public STUN (Carl 2026-12-11)

Carl: "I'm on the same wifi as my host, why must I go through relay?",
then "why not any network accessible machine?". As built: docs/relay.md
"As built (direct: WebRTC)"; the path order is in "The shortest path".

- *WebRTC, because a page has no other way to reach a LAN address.* An
  https page cannot open `ws://` to one (mixed content), and the host
  has no certificate for its LAN address. A data channel is the
  browser's only direct transport, and ICE tries every address both
  sides have: LAN, VPN interfaces, public addresses, and the
  server-reflexive one when STUN is configured.
- *The data channel carries the same Noise tunnel; DTLS is only the
  carrier.* There is no second authentication scheme to get right: the
  host's `tunnel.Server` checks the device's static key against the
  system's list, as on the relay. The channel is also bound to the
  device whose tunnel carried the offer (`ServeAs`), so another member
  cannot ride it.
- *Signalling inside the tunnel* (`POST /_sys/rtc`), so the relay never
  sees an address, and the DTLS fingerprints in the SDP are
  authenticated by Noise. There is no trickle: the offer carries all
  candidates, which is one round trip, and gathering is bounded at 2 to
  3 s.
- *Order: loopback, then WebRTC, then the relay. Start on whatever
  connects first and move up in the background.* The relay is usually
  up within one round trip; WebRTC takes 0.1 to 0.2 s more on a LAN and
  is never waited for. Loopback still wins over WebRTC on the same
  machine: it needs no ICE.
- *The whole session moves, not stream by stream.* The session's
  numbered, resent frames sit below every stream, so terminals, ACP
  connections, browser video and requests carry on through a move. No
  stream knows its transport, and none is left behind on the longer
  path. That was already true for loopback, and a data channel is one
  more `MsgSocket` for the same `HostTunnel.move`. Per-stream migration
  would only add a second way for a stream to break.
- *Fall back at once, retry with backoff.* A closed channel, ICE
  "failed", or 3 s of ICE "disconnected" makes the tunnel reconnect
  (loopback, else the relay), resuming the session there. WebRTC is
  tried again after 5 s, doubling to 5 min. The relay channel is not
  kept open beside the direct one: redialling it is one round trip, and
  keeping it costs the relay a channel per device. (Measured on one box:
  fallback in about 0.5 s, the terminal intact; back on WebRTC 4.5 s
  later.)
- *A network change renegotiates* with a new peer connection, rather
  than `restartIce()` on the old one. The new channel replaces the old
  through the same move, so there is one code path. If the old one dies
  first, the fallback covers the gap.
- *No TURN.* The relay already is the fallback, as TURN would be, and
  TURN would mean a second relay that sees as much (sizes, timing,
  addresses).
- *No public STUN by default.* Google's (or anyone's) would see every
  attempt and both sides' public addresses. The relay's own responder
  (`serve --hostless --stun-addr`) tells its operator nothing new, so it
  is the one `/relay/info` names. With none, host candidates only:
  enough for a LAN, a VPN, and a host with a public address. For
  app.dun it needs UDP 3478 opened on hz (hz configuration, Carl's
  hz-admin code).
- *Labels:* **local** (loopback), **direct · LAN/VPN/internet**
  (WebRTC), **relayed**. Loopback's label was "direct" until WebRTC
  came: "direct" now means across a network without the relay, and
  "local" means this machine.
- *Chrome 159 does not gate WebRTC by Local Network Access.* A public
  https page reached a LAN address with both LNA permissions at
  "prompt", with no prompt shown. So WebRTC covers the same-machine case
  too, over the LAN address, when the loopback permission is not given.
  Re-check when Chrome changes LNA.
- *pion/webrtc* is MIT and used for data channels only. It costs about
  6 MB in dun-acp (17.9 → 24.2 MB, a development build) and nothing in
  `dun`.

## dund proves it answers, and one stuck part does not stop the rest (2026-12-11)

- **The check is a client's hello on the socket's path, from inside.** A
  heartbeat from the accept loop would have passed on 2026-12-11: the
  accept loop was alive and the hello was what hung. The reply must name
  this pid, so a socket path another dund took is no answer either. The
  exit dumps the stacks first: the SIGQUIT a person sends comes hours late
  and loses them if pasted partly. It exits without a clean stop: a clean
  stop takes the locks that are wedged.
- **Lists and hello never wait on one session.** Summaries are bounded
  (250 ms for all, a stale value past it) rather than lock-free
  snapshots kept by every writer: the writers are many, the readers are
  two. A held lock is named in the log and dumped once, so the next wedge
  says who holds it.
- **The pidfile is a lock, not a pid.** `kill(pid, 0)` answers yes for a
  zombie and for a reused pid; the kernel drops a flock when the process
  dies. The old pid test stays only for a dund of an older build, and
  then requires a live, non-zombie `dund serve` command line.
- **Engine starts are capped at 4, and the wait is outside the session's
  lock**: a start holds its session's lock through the handshake, and a
  queue under the lock would have made the cap a new way to hang lists.
- **The check's copy of the registry is 0600.** It was written with
  `DirEntry.Type().Perm()`, which is always 0: `service install --start`
  refused on every machine with mailboxes or a schedule. It had passed
  tests only because the corrupt-registry test failed on the unreadable
  copy instead of on the corruption.
- **raglit's stale worker is worked around in dun, and written up for
  raglit.** v0.11.1's `Runner.runQueue` caches `workers[index name]` for
  the runner's life; ragd's caps close and reopen sets, so the cached
  Worker held a closed Store. ragd now gives a reopened index a new name
  for the runners. Drop that once raglit keys its workers by Store (or
  drops one whose Store is closed).

## Test fixtures are real old releases and self-exec fakes, not builds (Carl 2026-12-12)

tools/testfixtures built 24 binaries before the tests ran: this tree's dun
five times (stamped v9.9.1/v9.9.2 for the adoption test, a v9.8.1 and a
proto.Version+1 copy of the tree for the cross-build handshake), and
nineteen small fake modules (fake duns of each install kind, a fake old
dun, six stamp builds, a go-installed fake tool at three versions). Carl:
"why? old source just download an old release? fake version? ... fake
tools? use mocks?" and "fake versions should again be the old versions".
Now it makes this tree's dun once and fetches the releases
`tools/testfixtures/releases.json` pins; nothing else is built.

- **The old side of an upgrade test is a published release.** The
  adoption test (TestAdoptAcrossDundReexec, and its systemd and launchd
  handovers) upgrades a real v0.21.0 dund (no pidfile lock) and a real
  v0.22.0 one (the first with it) into this tree's build: the upgrade
  users do. The release-install tests install the real v0.20.3 archive,
  as published, over the real v0.19.0 (from before `dun update`). The
  cross-build handshake's old side is the real v0.22.0. A stamped copy of
  this tree only claimed to be old; a release is the old code, and its
  build information is a real release's.
- **Releases are downloaded once, pinned and verified, by make.**
  `make test-build` (every target that runs go test) fetches this
  platform's archive of each pinned release into
  `${XDG_CACHE_HOME:-~/.cache}/dun/releases`, as tools/pinned-tools.sh
  keeps the tools: the manifest and its signature must be the pinned
  bytes and verify with `release/minisign.pub` (update.VerifyManifest),
  the signed manifest must name the pinned archive (url, sha256, size),
  and the archive must be the pinned bytes. Each hash in the pins was
  computed from the downloaded file. A cached release touches no network.
  A test never downloads.
- **A missing release fails the test, unless offline.** A test that needs
  one and finds it missing fails with "run make test-build"; with
  `DUN_TEST_OFFLINE=1`, make downloads nothing, and a test whose release is
  not cached skips (testfixture.Release). One rule, both places.
- **The next protocol version is this tree's code, not a release.** Every
  release so far, and this tree, speaks protocol v1, so no two real builds
  disagree yet. The cross-build test's new side is the cmd/dun test binary
  playing dun with `proto.Version` one higher (`proto.Version` is a var for
  that alone; nothing else sets it): exactly the bump a wire change comes
  with, and still past the release when this tree bumps for real.
- **A fake is the test binary.** The fake duns acpgw's update tests run
  (--version, a fake `dun update`, the fake ACP agent) are a two-line
  script that runs the acpgw test binary with an env var its TestMain
  reads: the helper-process pattern, as the fake ACP agents already were.
- **A build's build information is given, not built.** What a test reads
  from a fake's file (release, go install at a version, a stamped or
  modified checkout) is the `go version -m` text recorded from the real
  build of that kind, given to a small stand-in file
  (updatetest.FakeBuild; every reader goes through update.ReadBuildInfo,
  which updatetest.UseFakeBuilds wraps once in TestMain). A stand-in is
  known by its bytes, so a copy of it reads the same. The stamp reading
  itself is unit-tested on that recorded text (TestFromBuildInfo_Recorded),
  and one conformance check reads real files: the release reads as release
  v0.22.0, this tree's build as a build from its checkout
  (TestOfFile_RealBinaries).
- **No -race builds of dun.** The adoption and cross tests' `.race`
  fixtures (make test-fixtures RACE=1) went with the stamped builds: the
  old side is a release, and nothing ran them (make test has no -race).
- **Times** (docs/notes/test-times.md, back to back at load 41-45): make
  test-build from an empty fixtures dir 20.8 s before, 5.7 s after (7.4 s
  with the release cache empty too: the downloads); make test-go 52.9 s
  and 51.9 s, the two-worktree guard's either way.

## The side bar shows only signals: a session's name, one status dot, the current one in weight (Carl 2026-12-12)

Carl: "It's incredibly hard to tell the sessions apart. They should be the
same name as their dir [...] I think less is more, focusing on minimizing
visual information to the bare essentials and signal providing - things
like borders or fancy componentry takes away from users' limited
understanding complexity budget."

- **A session is named by its folder** unless it has a title: `dun`, not
  `fake @ devbox`, `~/local/src/iodesystems/dun` or its first prompt. One
  function names it everywhere (`desk/src/hosts.ts sessionName`): the side
  bar, the switcher, the session list, tile tabs, the browser window's
  title, the phone. Two sessions in folders of one name are told apart by
  the line under the name and by the switcher's folder.
- **A row carries signals, nothing else.** The side bar draws a name, one
  dot (waiting: amber; working: pulsing blue; reconnecting: a red ring;
  idle: none) and the current row's weight. Removed: the identicon (kept
  in the collapsed rail, where it is the only mark a session has), the
  agent · folder line, the spinner and ! badges, "ended", the waiting
  rows' tint, the current row's accent bar, the count chips, uppercase
  headings, the boxes round Switch to… and the mode switch, the side bar's
  and foot's borders, the green dot on every reachable host, "this
  gateway", the agents' letter icons and state lines, the windows' kind
  icons and paths. Each was either the same on every row (no signal) or
  said what a tooltip can.
- **Actions that are not the row's own show on hover or focus**: Remove N,
  a host's Terminal, Browser and MCP, an agent's New session (always in
  the phone's drawer: touch has no hover). Every function stays: open, the
  ×, the menu, the swipe, End.
- **Names flush with headings; status and actions share the right edge**
  (Carl 2026-12-12, the third of three side bar variants): the left dot
  gutter is gone, so every name (sessions, hosts, agents, windows,
  Previous sessions…) starts at its heading's x and the names read as one
  column. The status dot, and a loop's ↻ before it, sit at the row's right
  edge on the name's first line; on hover or focus a session's ⋯ (its
  menu) and ×, a host's Terminal, Browser and MCP, an agent's New session
  replace them in the same place, so a row never widens and the edge
  carries one thing at a time. The phone's drawer keeps the status
  (swipe and long press reach a session's actions); the collapsed rail is
  unchanged.
- **The line under the name is a setting** (Carl, on the preview: "Make a
  configuration for both"): Names only, While active (the default: only
  under a session that waits on the person, what it asks, or works, its
  last message), Always. It is what a session needs from the person, or
  what it is doing; an idle row is its name. The switcher always shows it.
- **A folder is cut from the left** (`ClipPath.tsx`, CSS `direction: rtl`
  outside and the path isolated left-to-right inside): its end is what
  tells folders apart.
- **The last message is the gateway's from the log's last 64 KB**
  (`internal/acpgw/sessions.go lastMessage`), not the whole transcript: a
  list of two hundred sessions reads at most 64 KB of each. Only what the
  person or the agent said counts; the gateway's own blocks (instructions,
  another session's message, any `dunacp/` mark but a steered message's)
  are skipped.
- **No standing help** (Carl: "Remove the overbearing help"): the bottom
  bar of key hints, the switcher's key strip and footer and the file
  finder's footer are gone, and "Closed the window; …" is "Closed; the
  session keeps running." Every key is in Keyboard shortcuts, one row of
  the palette (or `?` alone); keyboard mode shows its keys in one line
  while it is on. The saved desk's `hints` is read and ignored.


## The side bar's sessions in groups, by state (Carl 2026-12-12)

Carl: "the expected flow is having something like 100 sessions, 6
active, 3 favorite, 10 total recent", then "100 sessions wouldn't be
active in the backend, they would be in the following states: active,
waiting for user interaction, waiting for user, plan finished, working on
plan (subagents active), archived, and deleted."

- **One function says where a session stands** (`session.ts
  sessionState`): interaction, plan-finished, working, plan-working,
  your-turn, archived; from what the desk already has (a pending ask, the
  turn, the plan entries, the running tool calls). Nothing new is asked of
  the gateway. Archived is in the type before anything sets it, so archive
  with a reason plugs in without touching the groups. Deleted is not a
  state: an ended session's log is gone.
- **Groups follow the states, not the windows.** Favorites; Needs you
  (interaction, then plan-finished); Working (working, plan-working);
  Recent (your-turn, newest first, 10). A window open used to put a
  session near the top; at a hundred sessions what matters is whether it
  needs the person, then whether it works. Each session once, in its
  first group; empty groups hidden.
- **Favorites are the person's, so the gateway keeps them**
  (`GET`/`PUT /favorites`, `<home>/favorites.json`): the desk's saved
  layout is per desk and localStorage per browser, and Carl uses the
  desktop and the phone. Each keeps its folder and title, so a favorite
  whose log is gone still shows (dimmed) and still resumes. A change reads
  the list first and applies itself to it, so two devices do not undo each
  other. Order by the menu's Move up and Move down; no star on rows (the
  heading says it).
- **Everything else is one row**: "All sessions (N)…", the switcher on
  sessions alone, which already searches name, last message and folder.
  It replaced Previous sessions… and Running elsewhere, and the cap
  replaced Remove N and the older fold: one way in, nothing to tidy.
- **A subagent count only where the agent says so**: a running tool call
  whose input names a subagent (Claude Code's Task tool). Other agents
  show none rather than a guess.
- **A down host is "offline" and a ring**; the error, How to restart it
  and Details… moved to its tooltip and its hover, where they no longer
  push the hosts below them down.

## Sessions name themselves; loops are the gateway's (Carl 2026-12-12)

Carl: "The agents don't have the ability to start a loop, or rename
themselves. As such, it's incredibly hard to tell the sessions apart. They
should be the same name as their dir, but after the first response, we
send a meta message telling it to rename themselves to the task at hand
(short is better, 3 words max)." Built as docs/dun-acp.md "Session names
and loops (as built)".

- **Both are gateway tools, in dun-acp-msg, for every agent.** Claude Code
  and Codex have no rename or loop of their own over ACP, and dun's own
  would reach only dun sessions. The gateway already offers every session
  dun-acp-msg, bound to it by a secret. So one dun_rename, one dun_loop
  and one dun_loop_stop serve them all, and they behave alike for each.
- **A rename is a session_info_update the gateway makes.** It goes into
  the log and to the desks the way an agent's own title does, so no desk
  path is new. The latest title wins, whoever gave it. titles.json keeps
  dun_rename's title, because an agent's session/load replay starts the
  log over and /sessions reads only a log's start.
- **The nudge waits for the person.** It goes 2 s after the first turn's
  end, and only when the session is still idle and untitled. A turn that
  starts meanwhile goes first, and the nudge follows that turn's end.
  - The other choices were worse. Skipping it would leave the session
    unnamed, which is the problem Carl names.
  - Sending it at once would race the desk's queued message. The message
    would be steered into the nudge's turn or wait behind it, and the
    person's prompt would be mixed with a gateway chore.
  - The wait also lets an agent that titles its sessions itself, a moment
    after its first answer, do so first.
- **The nudge goes once, and only to new sessions.** A resumed session had
  its first turn before. A session without dun-acp-msg could not answer
  the nudge. The desk shows the nudge as one muted line, since it is the
  gateway's chore and not the person's words.
- **A dun session is named by a side call, not by the nudge** (2026-12-23;
  aw4 i_1majer4nm3rk5bvagrk8p1, i_1majka2dvbhwms3we8gg53). The nudge is a
  prompt, so a turn. In the budgets' core flow (docs/notes/budgets.md) an
  approval made within its 2 s queued behind it, and the approved turn's
  last words came in one frame at its end (538-894 ms against 500); its
  turn also showed an idle ask Working and moved it in the Asks list, and
  in F1 a click meant for one ask landed on the Done heading. dun offers
  `_dun/session/name`; the gateway asks it at the first turn's end, and dun
  answers with one side call over the first message and the latest answer.
  - Not a turn: no turn state, the queue untouched, nothing in the
    conversation; its spend is the session's (side calls are).
  - The other choices: naming from the first words and the plan's goal,
    with no model call, is what the list shows already (the model's
    titleOf), so it would name nothing new; making the name part of the
    first turn's end would still hold the turn open for a model call the
    person waits behind.
  - Claude Code and Codex have no side call over ACP: they keep the nudge
    (its turn, and its wait for the person's next turn).
- **A loop never stacks and never catches up.** A firing that comes due
  mid-turn waits for the turn's end, and at most one waits. An overdue
  loop fires once after a restart, and its next firing counts from then.
  A loop that ran N times while the gateway was down would only flood the
  session.
  - A loop's session is brought back from its log when the gateway does
    not hold it, so a loop outlives a restart with no desk open.
  - A loop whose session ended is dropped.
- **A loop's gate is the person's to allow** (Carl's follow-up, after
  dun's `dunctl loop gate`). A gate is a bash command that the gateway
  runs before each firing, outside the agent's own permission prompts:
  Claude Code would ask before running that command itself. So a gate is
  set or changed only through a permission question on the session's
  desks, the kind the gateway already relays, showing the command and
  the folder.
  - Without that question, `dun_loop` would be a way around every
    agent's bash approval.
  - A loop with no gate, and clearing a gate, ask nothing: neither runs
    anything new.
  - The question waits for a desk rather than failing, so a session no
    one watches can still be allowed later.
  - The gate runs in its own process group with a 60 s limit, so a hung
    gate cannot hold the loop or leave processes behind.
- **The desk's part is a mark.** It shows a ↻ with a tooltip and Stop
  loop in the row's menu, with no loop editor: the agent sets loops, and
  the person can see and stop them.

## A tile is at least 400 px wide; new windows go to the left (Carl 2026-12-12)

Carl: "Super thin panes don't make sense, there should be 450 minimum px
on desktop mode (or whatever works best for laptop screens 3 col? 4?) -
making the left most window where new ones go, and we need to look into
tab organization." Every opener used to split the focused tile in half,
so a handful of sessions made five 70 px slivers.

- **400 px, not 450.** The number comes from laptop widths with the side
  bar (248 px) or the rail (52 px), less the desk's padding and the 6 px
  gaps:

  | screen | side bar open | rail |
  |---|---|---|
  | 1280 | 2 columns | 3 |
  | 1366 | 2 | 3 |
  | 1440 | 2 | 3 |
  | 1920 | 4 | 4 |

  At 450 the 1920 desk with the side bar holds three, and 1280 with the
  rail two: the common laptop loses a column for no gain in reading. A
  400 px tile sets a prose line (15 px, 84ch measure) at about 50
  characters, measured in the screenshots, inside the 45 to 75 that
  reads well. Below it the composer's bar starts giving items up. The
  height minimum, 240 px, keeps the tab strip, a few lines and the
  composer.
- **The minimum is the tree's rule, in pixels.** `wm.ts` stays pure: the
  desk passes its measured size (`Fit`) and `place`, `drag`, `resize`,
  `move`, `placeTab` and `fold` check every tile against it. With no size
  (tests, the phone's callers), the old fractions apply.
- **New windows take a new leftmost column, else the leftmost tile's
  tabs.** The left is where the eye starts and where Carl asked for them.
  Columns keep their place, so the rightmost are the oldest. When no
  column fits the window becomes the active tab of the leftmost tile,
  with no toast: it is the expected place, not a refusal. A window
  already open is focused, as before.
- **An explicit split with no room is a tab, with a toast.** The person
  asked for a split (Ctrl or Shift+Enter, `v`/`s`, a drop on an edge), so
  a quiet tab would look like a bug; the toast says why.
- **Shrinking folds the narrowest, rightmost tile into its left
  neighbour, in the drawing only.** Folding keeps every window as a tab,
  so nothing is lost. The first cut folded the saved layout itself, and
  a four-pane desk opened once at 1440 stayed two panes at 1920. Now
  the saved layout is the person's and the desk draws `wm.view(layout,
  size)`, so widening draws the saved tiles again.
  - Actions that keep the tiles (close, pick a tab, drop on a strip, a
    new window) change the saved layout as it is; a new window joins
    the leftmost drawn tile as a tab of that saved tile.
  - Actions on the geometry (a split, a drag, a resize, a move, a drop
    on an edge) made while folded arrange what the person sees, so the
    drawn layout becomes the saved one first. Mapping a drag of a
    folded split back onto tiles that are not drawn has no answer the
    person could predict.
  - Folding the least recently used column instead is left to Carl
    (docs/notes/tab-organization.md).
- **Many tabs show whole or not at all, never shrink.** A tab keeps 9ch
  to 24ch; the strip shows a run of whole tabs (a clipped "In" says
  nothing) and "+N" lists them all, waiting first, with an amber dot
  when a hidden tab waits. Shrinking tabs to fit, as browsers do, turns twenty
  tabs into twenty dots that say nothing.

## One choice list: what the model's question sends and is told (Carl 2026-12-12)

Carl approved unifying how dun asks the person: the desk shows every
question as one vertical choice list (one click answers, a muted detail
per option, one recommended row highlighted, "Something else…" second to
last, "Skip" last; multi-select and forms keep Send). dun's side is
`dunctl ask` (the model's question, told to clients as ask_user) and its
rendering; the keys are docs/acp.md "The choice list".

- **A detail per option, as `--detail` after its `--option`.** A detail
  belongs to an option, and the flags are a list, so `ctl.Param.Follows`
  pins each value to the latest `--option`: the details line up with the
  options, `""` for one without. A detail with no option before it, or
  two for one option, is a usage error. One separator inside the option
  (`"SQLite | one file"`) was the other way; it changes the option's
  text, which is also the answer sent back, and an option may hold any
  character.
- **One recommendation, also for `--multi`.** The list has one
  highlighted row. Two or more is exit 1, "recommend one, the one you
  would pick". With one answer it stays required (USER 2026-10-21); with
  `--multi` none is fine, since a pre-checked set was the only use of
  several.
- **Free text by default, `--closed` to opt out.** Every question with
  options takes the person's words unless the model says the set is
  closed (yes or no). Words that are none of the options come back as
  `the person's own words (none of your options): …`, per line with
  `--multi`: the model never takes typed words for a pick. History shows
  the person's row without the marker (`askAnswerShown`).
- **Skip replaces decline and the timeout's failure toward the model.**
  Both read "the person skipped: decide yourself and say what you
  decided", the timeout after "no answer in 5m: ", exit 0: a skip is an
  answer about the question, not a failed call, and the model should act
  on it, not retry. On the wire a skip is `answer {skip: true}`
  (`proto.Answer.Skip`), offered only where `proto.Ask.skip` says so (the
  model's questions), so the file-access question's decline is still a
  no. In ACP it is `decline` (elicitation) or a `skip` option
  (`request_permission`). An empty answer to a model's question is a skip
  too, so an older client or dund that drops the key still works.
  `cancel` still parks the question as text: the person closed a dialog,
  they did not answer.
- **The timeout as a countdown.** `deadline` (RFC 3339) was already
  there; `timeoutSeconds` (left when the form was sent) lets the desk
  count down without trusting the two clocks.
- **One question per call, not several in one.** A call carries one
  question, and the help says to ask the next after the answer. Several
  in one call would be shown one at a time anyway, but the model would
  have to write every question before seeing any answer, the replay of a
  stopped engine (`replay.go`) holds one ask per call, and one result
  would carry several answers or skips to tell apart. So `_meta.dun`
  has `index` (the question's number since the person's last prompt,
  `seq` before) and no `total`: dun cannot know how many follow.
- **The TUI shows the details dim after each option**, beside its
  "(recommended)". Its skip is not built: esc leaves the question for
  later, and the person can type "skip".

## Close with a reason; review on request (Carl 2026-12-12)

Carl: "when we close a session, we should be able to cite the reason
quickly", and a review like his /session-check-and-fix skill that looks
for churn and hard-won research and proposes changes to the project's
rules, docs and helpers, "not expected to ALWAYS produce suggestions". His
choices: the review runs when the person asks for it on close, its
proposals land in a review session, and it uses the same agent as the
reviewed session. Built as docs/dun-acp.md "Closing, archiving and
deleting sessions (as built)".

- **Closing archives; it never deletes.** End session… deleted the
  gateway's log, which threw away the one record of what the session did,
  and gave no reason. Close… keeps the log and the reason, so a closed
  session stays searchable and resumable, and the reasons can be counted
  later. Deleting is a separate, confirmed action.
- **One way to finish a session.** End session… was folded into Close…
  rather than kept beside it: two destructive-sounding actions with
  different results would be guessed at. Remove from list stays, because
  it does something else: it only hides a session from this desk.
- **One click closes.** The reason is the click. A separate Confirm would
  make the common case two steps, and Close… loses nothing: opening the
  session brings it back.
- **The review's default follows the reason.** Done and Abandoned are the
  sessions with something to learn: a finished task's path, or why it
  failed. Superseded, Duplicate and Blocked usually say more about
  planning than about the project's tooling. The person's toggle is
  remembered per reason, since habits differ by reason, not overall.
- **The review is a session, not a report.** Its proposals need the
  person's choice ("apply 1 and 3") and then an agent to apply them, which
  a session already is. It lands in the side bar like any session, and
  nothing opens by itself.
- **The transcript goes by path.** A long session's transcript would fill
  the review's context before it starts. The gateway writes a compact
  rendering (messages and tool calls, without thoughts or output) and
  gives its path and size; the agent reads as much as it needs.
- **The project's own instructions win**, found the way subproject
  instructions are (nearest folder up), so a project can tune what a
  review looks for without a gateway setting. `.dun/reviews.log`, one line
  per review, lets the next review see a task kind that keeps coming back,
  which is what generic helpers are for.
- **Delete is the gateway's record only.** The agent's own transcripts
  are its files, possibly shared with another client (Claude Code's
  `~/.claude`). The gateway does not own them, so it never removes them,
  and the confirm says so.

## One choice list for every ask; in a list the main action comes first (Carl 2026-12-12)

Carl: "Sameness is simpleness": every ask should look like the agent's
ask_user choice list. Built as docs/dun-acp.md "Asking the person: one
choice list (as built)".

- **One component.** Permissions, forms, ask fences, Close…, and every
  confirm were eight designs with their own boxes and button rows. The
  person had to read each one's layout before its words. One list reads
  the same every time, and its keys (1–9, Enter, Esc) work everywhere.
- **In a vertical list the main action comes first.** The first row is
  highlighted, so Enter takes it, and the eye starts there. Cancel, Skip
  and refusals go last, in muted text. Carl's primary-on-the-right rule
  is about buttons in a row; it still holds for those, such as a form's
  Send at the bottom right.
- **A single choice answers on a click.** A Submit after a pick made
  every answer two steps. A form with fields or several picks cannot be
  finished by one click, so it keeps Send.
- **Skip replaces Decline and Cancel.** The two meant slightly different
  things that the person could not tell apart. Skip declines, so the
  agent decides for itself and says so.
- **No "who" line.** The tile already says whose session it is; a "The
  agent asks" line repeated it.
- **Answered asks fold to one line**, and open on a click: the log keeps
  what was asked and answered without a card that stays open.
- **The waiting signal is the session's dot.** The amber box was a second
  signal for the same state.

## Green main goes to staging, unsigned (Carl 2026-12-12)

Carl: "It's clear that I need a staging environment - non-vpn, think of it
like the beta channel where you can publish a beta and I can try it out
before we release - release then user-evaluate seems wrong." His choices:
every main that passes CI goes to staging, with no publish step and no
signature; staging covers dun, dun-acp and the relay (beta.dun on hz: a
beta relay and app, and a beta gateway host with a beta dun). Built as
docs/relay.md "The beta channel" (now "Channels": these builds are the
unstable channel since 2026-12-17, "Three channels: unstable, beta,
release"); the box is tools/hz/staging/.

- **No signature on a beta, and that is acceptable here.** The signature is
  Carl's deploy approval for releases; a beta exists so he can evaluate
  before approving, so asking him to approve each one defeats it. What the
  beta has instead: the commit is one ci.yml passed (the beta job needs
  the test job, on a push to main only); the archives come over TLS from
  the repository's own prerelease, with GitHub's build provenance; the box
  that follows them holds no prod state (its own user, ports, homes, relay
  state and operator key); and releases stay signed by Carl, as before.
- **The risk Carl accepted: whatever lands on main runs on a public box**,
  within about 10 minutes and with no one approving it. A bad commit that
  passes CI reaches beta.dun's relay and its host's agents. The blast
  radius is the `dun-beta` user on hz and the beta system's sessions,
  which is why staging gets keys and repositories of its own and never
  real work.
- **A beta is never seen by a release client**, three ways: the beta
  manifest has its own name (dun-beta-manifest.json) on a prerelease that
  is never "latest", so releases/latest never names it; a client reads the
  beta URL only on channel beta; and a manifest marked "channel": "beta"
  is refused as a release even if it were signed. The rolling tag is kept
  out of version stamps (git describe --match 'v[0-9]*').
- **The channel is the client's state, not a flag on each run.** dun-acp
  update --channel writes it to update.json, so the timer, which runs a
  plain dun-acp update, follows it; with none set a build follows its own
  stamp (main.channel=beta follows beta). A release build may opt into
  beta explicitly; that is a person's choice on that box, recorded.
- **Leaving beta is the one downgrade allowed.** A beta's version is the
  next patch's pre-release (v0.20.4-beta.N after v0.20.3), so the newest
  release is usually lower. On channel release a beta build installs it
  anyway: the release is signed and its replay checks stay (the beta's
  manifests are recorded apart, so a beta never raises the release's
  replay floor). A release build is never downgraded.
- **The beta's version only grows.** v<next patch>-beta.<run>.g<sha>: the
  run number orders betas (pre-releases now compare by semver's rule, so
  beta.9 < beta.10), the next release is above every beta before it, and
  the sha names the commit, which the desk shows ("dun-acp beta
  v0.20.4-beta.12 · 1a2b3c4").
- **dun update --channel beta was not added.** On staging the dun is the
  managed one, which follows the gateway's channel; a standalone dun's
  self-update (its daily check, /upgrade's channel switch, dund's move)
  would need its own beta path for no user yet.
  Superseded 2026-12-17 (Carl: "There's no easy way to change the update
  channel of acp/dun"): `dun update --channel release|beta` records it in
  dun's update.json and the desk switches it (docs/relay.md "Switching
  channels"); the TUI's daily check still follows releases only.

## The web client, dund's remote access and the native app are removed (Carl 2026-12-12)

Carl, on removing the old web client, dundapi's remote access and what
served only them: "1,2,3 are great - get rid of the native-mobile-app as
well - that is going to be re-built when dun-acp stabilizes". dun-acp's
desk (`desk/`), its relay and its pairing (`internal/relay`,
`internal/acpgw`, `internal/pairing`, `cmd/dun-acp`) replace the web client
and every way a browser or a phone reached dund; dund keeps its unix
socket, the TUI and engine links, and the peer listener.

- **Removed**: `mobile/` (the Expo app, its web export and the native
  builds), `tools/release-android`, `tools/e2e-web.cjs`; `internal/dundapi`
  whole (the huma and GraphQL API, the web client it served and embedded in
  release builds, `/tui`, the chooser, token and OIDC sign-in, browser
  session cookies, trusted proxies, phone pairing, `/releases` and
  `/dun.apk`); dund's local token, sign-in tokens and pairing codes
  (`internal/dund/token.go`, `sessiontokens.go`, `pair.go`); `dund schema`,
  plain `dund token`, `dund enable|disable tui`, `enable web --url --token
  --trust-proxy`; the Makefile's `web`, `webapp` and `schema` targets and
  `make install`'s web step. `make dist` and `make dist-beta` need pnpm and
  node for the desk only; no Expo anywhere.
- **Kept**: dund's HTTP listener (`dun dund enable|disable web`), which now
  serves only `/peer` and `/healthz` (`internal/dundcli/web.go`): peer
  dunds link over it (multi-host.md), so it is not remote access for a
  browser. Named API tokens stay, for the mcp socket. `internal/webterm`,
  `internal/oidclogin` and the rest that dun-acp uses stay.
- **Old settings load and say so, never fail.** A `web.json` with `tui`,
  `trusted_proxies` or `public_url` set gets one line at dund's start
  ("… ignored: the web client, /tui and phone pairing were removed"), and
  the next save drops them. `dund serve --web-root`, `--oidc-issuer`,
  `--oidc-client-id`, `--oidc-allow`, `--oidc-redirect` and `--releases`
  are hidden and ignored with a line each: an installed unit may pass them,
  and a new build's handover check runs with the unit's flags, so refusing
  them would stop the upgrade.
- **The native app returns as dun-acp-mobile**, a client of dun-acp as
  dun-acp-app (the hostless app) is, once dun-acp stabilizes. It is not
  rebuilt on dund.

## The person's file routes reach what the host user can (Carl 2026-12-15)

Carl: ""outside the session roots" error is quite annoying, can we
override that?". The desk's own file routes (read, write, list, find,
watch, images, link resolving and HTML previews; `internal/acpgw/files.go`
`personRoots`) took only the session roots, and the home read only. They
now take any absolute path, with the OS's permissions as the only limit; a
file the user may not write opens read only.

- **Why that is no loss:** the desk opens a shell on the host as that user
  (`/term/`), so the confinement kept nothing from the person; it only made
  them `cat` a file in a terminal instead.
- **What stays confined:** an agent's ACP file access (`fsagent.go`), to
  its own session's folder; Carl approves any change there (ACP file
  access). `/fs/roots` still answers the session roots, which the desk
  lists.
- **Relayed hosts:** the far host answers by its own rule, the same one.

## The editor is told the session's background jobs (2026-12-15)

The desk's composer shows the session's jobs; ACP had them only in a
pending upgrade's waiting text. The bridge sends `_meta.dun.jobs` on a
`session_info_update` (docs/acp.md, "Background jobs").

- **Children's jobs are their own event, `agent_jobs`.** A child's job
  numbers are its own (each harness counts from 1), and the TUI's pane,
  `/jobs kill N`, dund's job output and its upgrade waits all read `jobs`
  as the session's own: folding children's into it would collide ids
  there. A child's harness had no job callback (its UI callbacks are nil);
  its `OnJobs` is now the parent's hook, which keeps the child's list and
  pushes every child's.
- **Sent on change, not on a timer:** the 10-minute window is applied at
  each send, so an ended job leaves at the next change after it, not at
  its tenth minute. A timer would wake every session every minute for a
  row the desk can age out itself (`ended` is in the row).
- **An ended job's state:** the engine's `error` (the command did not
  run) is `failed` with no `exit`; `killed` is `stopped` with no `exit`.


## Several systems: the membership log's open choices (Carl 2026-12-15)

Carl decided the shape (docs/relay.md "Several systems"): any side of a
split may change things; non-conflicting changes all apply; a removal
wins; two changes to the same thing go to the majority side, else the
side with the lowest host id; the loser is archived as superseded and
shown in History. What the decisions left open, and why it was settled
so (`internal/acpsys` `fold.go`, `logbook.go`):

- **A side is the hosts that acked or approved an entry on its branch
  that does not follow the other entry.** Approvals alone would count one
  host per change, so a three-host side with one change would read as one
  host and lose a majority it has. Acks are entries in the DAG, so who was
  on which side is fixed by the hashes, the same on every host, forever;
  an ack after the merge follows both and counts for neither.
- **The voters are the hosts both sides had** (the membership in the two
  entries' common past), so a host one side added does not grow its own
  majority.
- **Ties after the lowest host id go to the lower entry hash**, so the
  fold is a function of the set of entries and nothing else.
- **A removed key never returns.** Re-adding it is void; pairing again
  makes a new key (as the linear list already did). Without this a late
  or concurrent add could resurrect a revoked device, and removal-wins
  would depend on order.
- **A removed member's concurrent entries are superseded, removals
  included**, except two devices removing each other, which go to the
  side rule. Otherwise a stolen phone revoked on one side could revoke
  the owner's laptop on the other and both would stand; with it, the
  side rule picks one. A change approved only by a host removed on the
  other side is superseded the same way (a compromised host's approvals).
- **A removal that would leave no device is void**, in fold order: the
  system keeps a device, as the list did; recovery is at a host.
- **Superseded entries cascade by voiding**: a device whose addition lost
  is no member, so what it signed is void (not superseded: it never had
  standing). The fold repeats while the apply voids more; voids only
  grow, so it ends.
- **A checkpoint needs every host's ack of every change it covers** and
  keeps every covered hash (acks included: an offline device's late entry
  may follow one). 32 bytes an entry, and checkpoints are rare; the hashes
  are what make a rollback detectable and a late entry placeable.
- **A late entry folds on top of the checkpoint.** Its approval is checked
  when it arrives, so it is a change made then; comparing it with covered
  entries it was concurrent with would need the dropped entries back.
- **The log is additive to the linear list**, with its own labels
  (`-v2`), so the desk, the hosts and the relay keep running the list
  until the wiring moves them; a host's list becomes the log's first
  checkpoint (`CheckpointFromList`). No flag day for the bytes.
- **An approval is the host's signature over the entry, the method and
  the proof's hash.** The log does not verify WebAuthn; the host does, and
  signs. The assertion is kept for the record.
- **Not in the log yet: the two-device TOTP reset** (docs/relay.md "A
  second factor"). A reset is an ordinary `set` of `totp` here, approved
  like any change; a cosignature field is the planned way to require two
  devices.
- **`tools/statelint` counts a test's writes as writes**: a package var a
  test swaps is a knob the code reads at run time, shared by every system
  in the process; pass it in instead. That is why `relay.PlateTTL` became
  `relay.Server.PlateTTL` (pairing's test swapped it) and `pairing.Words`
  became unexported. `internal/acpgw` has findings and is not checked yet
  (tools/statelint/checked.txt lists them); `internal/tunnel` is, since
  2026-12-15.

## Skills: /<name> in the TUI, a worn skill, plugins' skills (Carl 2026-12-15)

Carl: "/skill blah should be /blah, and the agents can wear a skill on
themselves with dunctl skill blah ... I have some skills and was unable to
load them in the agent." Design in `docs/sessions.md` "Skills".

- **`use` and `drop`**: `dunctl skill use|drop <name>` (`wear` an alias of
  use). Not `on|off`: those are the person's switches (`/skill on|off`), and
  an agent wearing a skill is not the skill being switched on. Not a bare
  `dunctl skill <name>`: the group's verbs (ls, show, drafts) would shadow
  skills of those names.
- **The system prompt, not a message**: a worn skill is an instruction for
  the rest of the session; a message is folded by compaction, the system
  prompt never is. The cost: the provider's prompt cache breaks once per
  change. Within the turn that wears it, the text is the call's result; the
  prompt carries it from the next turn on (the tool set and prompt are
  rebuilt at a turn's end, as for a server start).
- **Kept beside the log**, as the session's switches are, so resume needs
  no replay of the transcript.
- **Who may wear what**: the model only what it may load (on, not
  user-only). The person's `/<name>` keeps its meaning, the turn that uses
  the skill once: what a person asks for one turn is not a standing
  instruction, and nothing in the request asked to change it.
- **A child wears only what its run names** (`--skill`), not its parent's:
  a worn skill is for the session that put it on, and the brief is the
  child's whole instruction otherwise. The parent's transcript says which
  child wears what.
- **Not in the ACP config options**: they are single selects (model,
  thinking); a set of worn skills is not one. The editor's command list
  marks a worn skill `(worn)` instead, and the change is a thought line.
- **TUI `/<name>` runs by the whole name only, listed once a letter is
  typed**: 60 skills would make many command prefixes ambiguous (`/re`)
  and fill the bare `/` palette.
- **Plugins' skills named `<plugin>:<skill>`**, as Claude Code names them,
  so a plugin never takes a user's skill's name. Enabled unless an
  `enabledPlugins` entry says false: an install is the person's act, and a
  false their off. The marketplaces' clones are catalogues, not installs.
- **A repo's top-level `skills/` only when its rules name it**: no common
  convention reads it (Claude Code reads `.claude/skills`; a plugin its own
  `skills/`), and not every `skills/` is Agent Skills. A project whose
  AGENTS.md or CLAUDE.md points at `skills/` (llama.cpp: "reusable task
  workflows live in the [skills/](skills/) directory") says it is.
- **Why Carl's skills did not load** (this machine, 2026-12-15, read only):
  `~/.claude/plugins` holds no `installed_plugins.json` and no
  `enabledPlugins`; its 62 SKILL.md are the claude-plugins-official
  marketplace's clone, a catalogue Claude Code does not load either, and
  one of them (math-olympiad) has a description wrapped below its key,
  which the frontmatter reader dropped. The 15 claude.ai synced skills did
  load. llama.cpp's four skills (`skills/`, named in its AGENTS.md) were
  not read; they are now. `/skill` and `dunctl skill ls --all` now say why
  each SKILL.md is skipped.

## Skills: the person's drop, a plan step's skills (2026-12-15)

Follow-ups of the entry above (issue i_1m9ym2r934x45qfd9mvayn). Design in
`docs/sessions.md` "Skills", `docs/plan-format.md` "Fields".

- **`/skill drop <name>`, the engine's**: one place for the TUI and an ACP
  editor (the engine's `skill` control), as the rest of `/skill` is since
  2026-12-09. `drop`, the word `dunctl skill drop` has, so the person and
  the agent say the same thing; a skill named drop is still run by `/skill
  drop`.
- **The agent is told** (an aside with its next turn): the system prompt
  only loses the block, and the `use` result in the conversation still
  says "you wear it"; an untold agent may put it on again.
- **One line, the answer**: `DropSkill` sends no `◆` note beside it (the
  agent's own `use|drop` still does): two lines for one act is noise.
- **Over ACP, in the worn skill's own command description**, where the
  editor shows it: no extra command per worn skill (the list would grow by
  one per skill worn, and `/skill drop` completes nothing there). Only with
  the engine's `/skill`: an older engine has no drop.
- **`skills:` a step field, the step's names first, then `--skill`**: the
  field is the plan's word on how the step is done, the call's adds to it.
- **Checked where dun knows the skills**: the parser does not (it reads a
  file another planner wrote, often away from the session), so `plan add`
  refuses (the issue's "a clear error"), a file edit or import is warned
  (an import refused for one unknown name would refuse a whole plan written
  elsewhere), and a dispatch refuses, as `--skill` does.
- **A sub-agent's only**: the main agent working a step it was handed is
  not made to wear skills mid-session; it wears what it put on itself.

## The side bar's data rides /sessions and a pushed note (2026-12-15)

The side bar draws every session with its cost, last title_for_user, state
and next firing, and a Scheduled section of the host's loops (docs/dun-acp.md
"The side bar's data"). The issue left open how they reach the desk and
what they are called.

- **The side bar's state is `activity`, not `state`.** A `/sessions` row's
  `state` is dund's engine's (busy, asking, idle), which the top bar's list,
  the switcher and `sourceText` read. Reusing the name would make a desk
  read an older remote gateway's `busy` as an activity, and the other way
  round. Its values are Carl's legend: waiting, working, plan-working,
  scheduled, done, your-turn, stopped.
- **Pushed on the agent connections, to desks that ask.** There is no
  host-wide channel; the desk's only open sockets are its agent
  connections. So `_dunacp/sessions` goes on every one of a host's agent
  connections whose `initialize` asked (`clientCapabilities._meta
  ["dunacp/sessions"]`), not to all: an editor's ACP client, and every
  test that reads each message, would get a note it never asked for. A
  desk on two agents gets it twice; a patch is idempotent. A desk with no
  connection to a host keeps its 30 s `/sessions` poll, which a new host
  channel would only replace for those few.
- **Stopped is the last turn's stopReason.** "Stopped: turn cap 20
  reached" in the mockup is `max_turn_requests`; any stopReason but
  `end_turn`, or an error, is stopped, `cancelled` too (the person's own
  stop still leaves the work unfinished). It outranks scheduled: a loop
  set on a session whose turn hit its cap still needs a look. A log that
  ends mid-turn (the gateway restarted) is not stopped: a session/load's
  replay has prompts with no turn end after them, and they would read so.
- **dund's loops through a new client command, `sched_list`.** dund's
  scheduler answered only an engine's peer request, for that session's
  owner. A client command with no session (a new frame type: no protocol
  bump, an older dund refuses it with an Ack) lists every entry of the
  caller's; the gateway asks with each push and every 30 s, reusing an
  answer for 5 s. dund pushes no schedule changes, so that is the
  freshness.
- **No cost or line for dund's own rows.** `dun sessions --json` has
  neither; adding them reads every listed transcript's end in dun. Left
  out until a row of dund's needs them; a gateway dun session (the
  desk's) has both.
- **A log's row reads its last 256 KB.** A cost further back is not
  found: usage_update comes at each turn's end, so the tail nearly always
  has one, and two hundred rows do not read two hundred whole logs.

## The folding side bar: what the mockup left open (2026-12-15)

Carl approved docs/mockups/sidebar.html "Proposed" ("Proposed, a lot";
aw4 issue i_1m9yk3j06dpjs5t5pvrxbc; docs/dun-acp.md "The side bar (as
built)"). Where it said nothing:

- **Projects is reached from the switcher, not a folder's ⋯.** Its row,
  **Projects (the side bar)**, is found by name like Keyboard shortcuts,
  and keyboard mode's 2 still picks it; the view takes the sessions'
  place at the top with **‹ Sessions** to come back. A folder's ⋯ would
  need a menu on every session row to lead somewhere that lists folders
  anyway, and the rows have no folder of their own to anchor it.
- **Today is since local midnight, uncapped; so is Earlier.** (Replaced
  by Active and Recent: "The side bar's Pinned, Active, Recent", below.) Today is
  the day's work, which the person wants whole. Earlier was capped at 10,
  read from "10 total recent" in a description of the expected scale;
  Carl 2026-12-26: never a cap he asked for ("What would I want 10 total
  recent?! I never said that"), and a row gone from the bar is bad
  (principle 12, "Nothing disappears"). Its heading counts all of it,
  and All sessions · N (every session known) is behind it. The host's log rows are in both now,
  not only the desk's own: the mockup draws them.
- **A waiting session leaves Pinned while it waits.** "A waiting session
  shows only there until answered" is read for every section, Pinned
  included; once answered it is back in its pinned place.
- **Today's spend is the cost of today's sessions.** The gateway sends a
  session's spend so far, not per day; summing the cost of every session
  active today (Waiting, Pinned, Today) is the nearest the desk can say
  without a ledger. A session begun yesterday and used today counts in
  full. Mixed currencies are summed apart and joined ("$1.50 + €2.00").
- **Empty bottom sections are not drawn.** Scheduled, Background jobs and
  Windows show only with rows, and Pinned only with pins: a heading over
  nothing is noise (less is more). Hosts always shows (its gear is the
  way to the Hosts window); Active (was Today) always shows (its + and, on
  a new desk, "No sessions yet"); Recent (was Earlier) whenever any session
  is known (it holds All sessions · N).
- **The bottom fits its content until dragged.** As tall as what it holds,
  half the side bar at most; dragged, a fixed height kept in this browser,
  between one heading (28px) and the side bar less 72px for the top. A
  double-click gives it back to its content; ↑ ↓ on the focused line move
  it, so it is not mouse-only.
- **The line under a name falls back to the last message.** The mockup's
  line is the last `title_for_user`; a session with no tool call yet
  would have none, so its last message stands in, and a waiting one says
  what it asks. The side bar's setting (Always, While active, Names only)
  stays, its default now Always, as the mockup draws a line under every
  row.
- **Pin and ⋯ on hover; Remove went to the menu and the swipe.** The
  mockup's hover has two actions in the cost's place, so the × of
  2026-12-11 is the menu's Remove from list (and the swipe's Remove on
  touch). Favorite / Unfavorite are now Pin / Unpin, the section's word.
- **A working icon turns.** The mockup draws it still; turning is the one
  motion that says "now", as the pulsing dot did, and reduced motion
  stops it.
- **The side bar takes the desk's `--panel`.** It had a cool grey of its
  own from before the warm theme; the mockup is drawn in the desk's
  colours.
- **Gone: the host list's ↻, the foot's `dun-acp <host>` and sessions
  count, the drawer's logo, title and ×.** The hosts are polled every
  15 s and the Hosts window has refresh; All sessions · N is the count;
  the drawer closes by its scrim, Esc, Back and a swipe, and its top row
  is the mockup's (Switch to… and +).
## Several systems: the wiring's open choices (2026-12-15)

The gateway and relay wiring of docs/relay.md "Several systems" ("The
wiring, as built", "The desk's calls"). What the issue left open, and why:

- **The origin label is the system's relay id** (`RelaySystemID`), not a
  label of its own: an invite-only relay then knows which system a
  labelled page belongs to and refuses its channel to another system's
  mailbox. The relay serves the origin and sees the label anyway.
- **The list moves to the log on the first log change, not on upgrade.**
  A host makes its list the log's first checkpoint at once, but keeps the
  list's calls working (remaking the checkpoint from the longer list)
  until a change is made as a log entry. The desk on main still speaks
  the list; nothing breaks before the desk moves.
- **The TOTP step used rides in the approval's proof** (`{"step": n}`),
  and every host that takes the entry in refuses that step: one host's
  replay window would let a code spent at one host approve a second change
  at another inside 90 seconds. An unlock's code is local to the host
  (an unlock changes nothing in the system).
- **Passkeys live in the log as a device's own setting**, so every host
  can check an assertion with no other exchange. Registering is a change
  approved by the code: a stolen unlocked device cannot make its own
  passkey the approver. User verification is required at registration,
  approval and unlock. Attestation is not checked; a minimal CBOR reader
  and ES256/EdDSA checks in `internal/webauthn`, no new module
  (docs/dependencies.md: nothing in go.mod does WebAuthn, and the check is
  a hundred lines of the standard library).
- **The unlock's wrap is derived from the TOTP secret** (HKDF, per
  device), so every host releases the same wrap with no new secret to
  hand round at pairing, and the TOTP secret's custody (hosts only) is the
  wrap's. A TOTP reset changes every wrap: the desk re-wraps after one.
  The passkey's PRF is the desk's own second layer, not the host's.
- **One unlock opens every host by a host-signed ticket**, refused at a
  host after the device locked there. Lock is per host, so the desk calls
  it on each host it reaches; a ticket outlives a lock only at hosts the
  desk did not reach, until it expires (12 h at most).
- **Lock enforcement is a system setting (`lock.enforce`), off by
  default**, because enforcing it before the desk unlocks would lock every
  existing desk out. The desk turns it on with the unlock UI.
- **Hosts gossip through the relay only**, as devices reach them, with
  the host's own X25519 key; a host lets another host of its system call
  `/_sys/gossip` and nothing else (not the gateway, not the state). A
  host does not learn of a newly paired host by itself: the device that
  paired it carries the log (the other host would otherwise have to
  accept a tunnel from an unknown key).
- **The lowest host id makes checkpoints**, every 64 settled entries, so
  hosts do not race to sign the same one; another host's equal-sequence
  checkpoint is compatible (the same coverage), so a race is harmless.
- **"Prove isolation" searches for canaries only** (`dun-canary-` and 32
  hex): a host that searched its home for any string a device sent would
  be an oracle for its own secrets.
- **An open relay knows every id** at `<id>.<apex>`: it keeps no systems,
  so it cannot say an id is unknown; an invite-only relay refuses ids it
  has not admitted.
- **The canary test runs in one process**, two real gateways
  (`acpgw.NewServer`) and links, not two `dun-acp` binaries: the fixtures
  build only `dun`, and in one process the test also catches anything
  shared through package state in the gateway, which statelint does not
  check yet.

## Hosts share providers and MCP servers: what the issue left open (2026-12-15)

Carl 2026-12-15 (aw4 `i_1m9ym2mga4x82d004myfyd`): a host exposes an MCP
server to any of the other hosts; each receiving host chooses per edge
the scope (host, folder, session: the same three files) and the mode
(scripted, the default, or inline); providers the same way, running
where they live, an offer naming hosts, models and a daily cap per host,
the session's ZDR policy travelling with each call. Built as
docs/multi-host.md "Sharing providers and MCP servers" and dun-acp.md
"Sharing between hosts". Where the issue was silent:

- **dund carries it, not the gateway.** The peer link is dund's, and the
  desk's `/h/` relay is one hop from the desk's gateway only. So the
  owner's side (checks, keys, the meter, stdio servers) runs in dund, and
  the user's processes reach it through a loopback listener dund serves
  (`share.json`); the gateway only names servers in its scopes and wraps
  dund's control API. A dun engine needs nothing new: a provider is a
  URL and a key.
- **One wire for both: an HTTP exchange on a link stream.** A provider
  call and an MCP exchange are each one `share.http` stream, so the
  user's side is a dumb carrier and every decision is the owner's. The
  streams are a new dundpeer facility (`st.*`), not the hub's `fwd.*`,
  whose streams carry a sealed inner link and need a handshake. Each
  stream message is counted, since a notice lost with a path would
  otherwise leave a silent hole in an answer.
- **The local token is not a secret copied.** The user's processes
  authenticate to their own dund with a token of that host's; the owner's
  key is added on the owner after the stream. A dun provider of kind peer
  saves no URL or key; both resolve on every read.
- **The cap is a provider's, in USD, required, on reported cost.** The
  mockup's "$5 a day for each host". A provider offered without a cap
  could spend without bound on another host's key, so `capUSD` is
  required. Spend is what the provider reports (corrallm, LiteLLM and
  OpenRouter do); a provider that reports none is counted in calls and
  tokens and its cap is never reached (a price table per model would be
  a guess). Calls under way when the cap is crossed finish.
- **ZDR is the owner's vouch, per offer** (superseded 2026-12-16: the
  owner decides from its own config, "Blessing, local again, the owner's
  ZDR"). `zdr: true` says the owner
  vouches the provider keeps no data; a call that asks for it (`/p-zdr/`
  or `X-Dun-ZDR: 1`) is refused without. Every session asks for it now
  ("Zero data retention, always asked").
- **Only model calls cross.** The owner's key opens more than a model
  (a LiteLLM key's info, an admin route): a provider offer reaches the
  model-call paths only.
- **MCP stdio servers run one process per session on the owner**, which
  speaks Streamable HTTP for them with JSON answers. The server's own
  requests (sampling, elicitation) and out-of-band notifications are not
  carried: a server that needs them is offered by URL, or not at all.
- **A stdio-only agent gets no inline host-provided server.** It is a
  remote server to the agent (an HTTP URL), as any remote server is; such
  an agent reaches it scripted. A stdio shim would close the gap later.
- **An offer is the system's change.** An offer is an `acpsys.OpOffer`
  (subject `<kind>:<owner>:<name>`, so two hosts' offers of one name never
  meet; value the offer's JSON), approved like any change; the owner takes
  it from the folded log (`hostshare.FromLog`). Only a host in no system
  records offers itself (`offers.json`, `approval: "local"`): "Sharing
  offers approved" below. Offer names are lower case, as the log's
  subjects are.
- **Hosts are named as the owner names its peers.** Names are each side's
  own (dundpeer); the owner checks a call by its name for the caller's
  key, the user names the owner by its name for it (`desktop:github`).
- **No re-offering yet.** The issue proposes office → desktop → hz, each
  hop an offer its owner approves; a host cannot offer what it was offered
  (a peer provider or a `<host>:<id>` server has no definition there).
- **Withdrawing cuts what is under way.** A streamed answer is cut, not
  let finish, and MCP sessions end: a withdrawal is taken as "stop now".


## Sharing between hosts: the desk's choices (2026-12-15)

aw4 issue i_1m9ym2mga4x82d004myfyd; docs/dun-acp.md "Sharing between
hosts (as built)", "The desk (as built)". Where the issue and the mockup
were silent:

- **ZDR is always asked for; the owner's vouch is the one choice**
  (superseded 2026-12-16: no checkbox, the owner's answer is shown;
  "Blessing, local again, the owner's ZDR"). Carl:
  no on/off for asking (and turning ZDR off is a session's explicit
  opt-out, not the offer's). An offered provider whose owner does not
  vouch refuses every call that asks, so the Share… dialog keeps one
  checkbox: the owner vouches the provider keeps no data. It is checked
  by default for a provider on the owner's loopback (a model server on
  that machine), unchecked for a remote one: a vouch for a cloud
  provider is the person's statement, not the desk's guess. A loopback
  gateway to a cloud (corrallm) is the person's to uncheck. The rows say
  "ZDR vouched", "ZDR, local" (vouched, and on the owner's machine) or
  "no ZDR".
- **The cap is filled in, not optional.** $5 a day for each host, as the
  mockup; Share is disabled, with the reason said, while it is empty or
  not a positive amount.
- **/host lists dun's providers.** The rows need the providers that are
  not shared too ("openrouter · this host only"), and the gateway had no
  list of them; names, where, local, a key saved: never the URL's path or
  the key.
- **A shared provider as dun's model is `/setup-model` by name.** The
  model step's URL-and-key form would save the share listener's URL and
  local token as a plain provider; by name, the peer provider stays a
  peer one, resolved on every read.
- **"Pick" models is typed ids.** The owner's provider lists its models
  with its key, which the desk does not have; the offer's models are
  what the user side picks from.
- **The Map is a dialog, not a window.** It is a glance from the Hosts
  section's ⋯ and holds nothing to come back to; laid out owners left,
  users right, the rest below; the path is the user's view of the link,
  or the owner's when the user did not answer.
- **Share… is on hover; Use on <host>… is always shown.** The owner's
  Share… is an edit of what exists (less is more); an offer not used yet
  is the thing the section is for.

## A window per host: what the issue left open (2026-12-15)

aw4 issue i_1m9ykndjf8sfbj18z8dq9d; docs/dun-acp.md "A window per host
(as built)".

- **Approve after the machine reports.** The mockup approves first; today
  an approval is the authenticator's code on the entry that adds the
  host, and the entry needs the host's key, which arrives with its hello.
  A code taken up front would be stale (30 s) by the time an install
  finishes. So Approve is step 2, with the name, and is one component
  (`ApproveStep`) and one call for the systems wiring to move up.
- **The first host's code is checked in the browser** before it is sent
  (the app holds that secret until a host has it), so a typo is retried
  on the same pairing; a later host's code is checked by the system's
  hosts, and a refusal spends the pairing (flows.ts closes the channel).
- **Upgrade waits for the turns in flight on the gateway**, not in the
  desk: `POST /host/upgrade` polls the served sessions every 2 s (at most
  2 h) and then starts the update timer's unit, so closing the desk does
  not lose it. Sessions dund holds are not counted: dund's own upgrade
  waits for them.
- **Hidden is per host, in the gateway's home** (`agents-hidden.json`),
  like the default (`agents-settings.json`), so every desk of the host
  agrees. The default cannot be hidden (New session would start with an
  agent it does not offer): star another first.
- **Today's spend in the header is the desk's sum** of this host's rows
  (the side bar's rule: a session active today counts in full), not a
  gateway figure: the rows already carry each session's cost.
- **MCP health is what the gateway knows**: an mcpx server's runner state;
  an inline server runs in each session's agent, so the window says "in
  each session" rather than guess. A host-provided server
  (`<host>:<id>`) is "from <host>": it runs there. A server's version is not shown: the
  gateway learns it only from a running server's initialize, which it
  does not keep. A 401 or 403 in a failed start reads as "sign in again".
- **A model from another host is not offered yet**: sharing landed on the
  gateway (`/shares`, share-core) while this was built; its desk (offers,
  uses, docs/mockups/routing.html) is its own issue's, and the model step
  gains "use one another host shares" there. The model step offers a
  local server (loopback ports of Ollama, LM Studio, llama.cpp, vLLM) or a
  URL and key, and checks the key with the provider's `/models` before
  saving, so a refused key is said and nothing is written.
- **Host windows are not listed under Windows** in the side bar: the
  host's row under Hosts opens it.

## Zero data retention, always asked (Carl 2026-12-15)

aw4 `i_1m9yt6q8eaxjja88apc7vs`; as built: dun-acp.md "The data policy".
The issue asked for a Data row (off · no training · zero retention) per
session; Carl then decided against any switch.

- **ZDR on every request, no off switch.** Carl: "ZDR is REQUIRED by
  default", then "There's no global ZDR on/off, it's always confirm
  through." No config default, no ACP `data` option, no `dunctl agent run
  --data`: the earlier Data row and per-session off were built and taken
  out.
- **The only way around it is the person's click on a pick.** Carl: "a
  model that can't honour ZDR is NOT blocked in the type-ahead. Selecting
  it warns … and the person can proceed." The engine for that pick runs
  with `--data off`; any later switch drops the flag. The confirmation
  rides on the ACP request's `_meta.dun.withoutZdr`, not as a value of
  the option, so an editor that knows nothing of it is refused with the
  words, never moved silently.
- **A sub-agent on the session's own model shares its client**, so after
  a confirmed pick it runs without ZDR too: it is the person's pick, not
  a move to another model. On any other model a sub-agent's client asks
  for ZDR, and a model that cannot honour it is asked about as a model
  approval (dun-acp.md "Model approvals"); refused without the person's
  yes.
- **No fallback loosens.** A tier that cannot honour ZDR falls to the
  child default under the same policy, refused in turn if it cannot. A
  side call whose tier cannot is on the session's model, as any tier
  failure is (the session's model is the person's pick).
- **A provider on the person's own machines counts as honouring ZDR**
  (Carl confirmed 2026-12-15), shown "local: no retention outside your
  hosts": loopback, private, overlay, link-local and unique-local
  addresses, and names resolving only to those. One switch,
  `datapolicy.LocalCounts`. **Narrowed the same day** (below).
- **Narrowed: local means a plain model server on this machine; a gateway
  counts because it enforces** (2026-12-15; the local part undone
  2026-12-16, "Blessing, local again, the owner's ZDR" below: the person's
  own machines count again, a gateway there is still a gateway). A corrallm at a private
  address counted as local, but agentkit v0.51 sends OpenRouter's
  `provider: {"zdr": true}` only to OpenRouter, so corrallm got ordinary
  requests and could serve a remote model that keeps data. Now:
  - `LocalCounts` covers only loopback (localhost, 127/8, ::1) that is
    not a gateway, shown "local: a model server on this machine" (a
    llama-server, an ollama: they cannot take the field and keep nothing
    off the machine). The LAN and the overlay no longer count by address:
    that is where a gateway to a cloud lives. A plain server there is the
    person's to vouch for with `account_zdr`.
  - A ZDR gateway (corrallm, or `gateway: "corrallm"|"provider-fields"`,
    named as agentkit v0.52's option will be) counts wherever it is,
    because it reads the field and refuses what it cannot honour (403
    `zdr_unavailable`, read as "no ZDR route for <model>"), and dun sends
    the field on its requests under a policy, never on a confirmed off.
  - corrallm is known by its `/v1/models` (`owned_by: "corrallm"`), the
    only mark it puts on every answer a client already asks for (its
    `X-Corrallm-*` headers come only on a proxied reply, after the fact).
    A provider on the person's own hosts is asked when no list is kept; a
    public address is not probed with its key, so a public gateway no list
    has shown is named with `gateway`. A failed ask is never an answer
    for a request about to go (a corrallm down at the client's build gets
    the fields once up).
  - The field went on in one seam, `internal/datapolicy/field.go`: with
    agentkit v0.51 a wrapper on the client's HTTP transport reached by
    reflection, and an AccountZDR set for the gateway (v0.51's only way
    past its gate). With agentkit v0.52 the seam is `Client.Gateway`
    (`gatewayFor`): no reflection, and AccountZDR means the account (or a
    plain local server) again, with no fields. Superseded with it:
    every POST with a JSON body to a gateway carried the field, not only
    chat (corrallm reads it on any request). agentkit sends it on chat
    and the context probe only, and refuses a gateway's tokenize,
    counting and embeddings under a policy unless AccountZDR: those
    shapes have no `provider` object and corrallm's passthrough skips its
    ZDR filter, so the field there promised nothing; refusing is the
    honest answer. A blessed gateway (AccountZDR) still makes those requests.
  - **A gateway is decided when its client is built** (agentkit v0.52's
    `Client.Gateway` is a field, where v0.51's seam asked on each
    request; the engine caches its clients per address, model and
    policy, so the build's answer is the engine's). The build takes no failed ask for an answer, and a
    provider on the person's own hosts that still does not answer is
    named `provider-fields`: it may be a corrallm that is down, and a
    client built now would otherwise reach it without the fields once it
    is up. A plain server that was down then gets a `provider` object it
    ignores; that costs nothing, and the other way round is a cloud
    model serving a ZDR session without ZDR.
  - corrallm's per-model `zdr` (when present) marks a model "no ZDR" in
    the pickers, asked about on a pick as a no-ZDR provider's are; absent
    (an older corrallm), nothing is marked and the 403 refuses. Only a
    gateway's list is read for it.
  - The price check ("a model on the person's own machines costs nothing
    per token") keeps the wider address test (`datapolicy.OwnHosts`): a
    gateway on the LAN is still free of a per-token price table as before.
- **A shared provider counts as honouring it**: its calls go on the
  owner's `/p-zdr/` route (the path, not the header: agentkit has no
  per-client header), and the owner refuses what it cannot vouch for.
  Under no_train too, since the owner's one term is zdr and it is the
  stricter.
- **The bridge marks by an explicit `noZdr`**, not by an absent `data`
  list, so an engine older than the policy marks nothing rather than
  everything.
- **no_train is kept, not offered.** agentkit has it (OpenRouter's
  `data_collection: deny`); ZDR implies it. `--data no_train` is taken
  by the engine; no UI sets it.
- **What agentkit gates that dun does not choose**: under a policy,
  agentkit also refuses the non-chat requests that carry data
  (embeddings, tokenize, token counting) unless AccountZDR, so an
  OpenRouter provider or a gateway that is not blessed loses those. The
  context probe (`DiscoverContext`, `/model probe`) is gated as a chat
  request since agentkit v0.52: it goes to OpenRouter and a gateway with
  the fields on each probe, and a refusal ends it as the turn's would
  ("no ZDR route for <model>"). The ragd embedder runs
  in its own process and does not carry the policy yet (a follow-up).


## Blessing, local again, the owner's ZDR (Carl 2026-12-16)

aw4 `i_1m9zns5vr8pqhgn00e7tph` (and its attachment bless2.md); as built:
dun-acp.md "The data policy (as built)" → "Blessing", "Sharing between
hosts" → "ZDR on a shared provider", "The desk (as built)".

- **A blessing is the person's word, and it stays visible.** Carl first
  chose "Bless = trust it, all run" (no mark, no confirmation, no field);
  then, the same day: "a blessed model stays marked, 'no ZDR · blessed',
  wherever 'no ZDR' shows … It runs without the confirmation, but it is
  obvious it has no ZDR and was blessed. The weight icon dot shows while
  running on it. A model that does honour ZDR shows no mark, even on a
  blessed provider." So a blessing changes only what a model without ZDR
  does: it runs unasked. It does not make a provider honour ZDR
  (`Honours` and `HowOf` say what it can do; `Allowed` and `Under` add the
  blessing), and the words never say it does.
- **A blessed model runs exactly as a confirmed pick does**: the engine
  under `--data off` (`datapolicy.Under`, at the engine's start and in
  each client it builds, so a sub-agent, a side call, the vision
  describer on a blessed model agree), no field to its gateway, the
  shared provider's `/p/` route, and the settings' off (the dot). One
  path, not a second policy: nothing in agentkit or the harness had to
  learn about blessings.
- **Per model, also on a blessed provider.** "No ZDR field sent (corrallm
  then serves all its models)" is met model by model: a blessed provider's
  model that honours ZDR (corrallm's `zdr: true`, OpenRouter, a local
  server) keeps the field and its ZDR; its `zdr: false` models go without
  it, so corrallm serves both. An older corrallm that marks no model is
  taken as honouring ZDR on every model: the field goes, and its 403 is
  the refusal, blessed or not (dropping the field there would send its
  ZDR-capable models without ZDR to serve the others).
- **Stored on the provider**, `blessed` and `blessed_models` in dun's
  `config.json`, beside `gateway`: a rename keeps them, a logout drops
  them, a login again keeps them. `account_zdr` folds in at load (read,
  then saved as `blessed`); its op and `/setup-model`'s `accountZdr` are
  bless and unbless of the provider, so an older client keeps working.
  Unblessing a provider takes back its model blessings too ("unbless
  restores the normal rules"); unblessing one model of a provider blessed
  whole says the provider is still blessed.
- **Who blesses: the person, from a person's surface.** The host window's
  Providers row (`POST /providers/bless`, behind the gateway's token, not
  a system change: a blessing is one host's config, as `gateway` and the
  model are, and it takes nothing from anyone), the TUI (`/model bless`,
  ctrl+b on the picker's row), and the engine's `/model bless` (typed by a
  person in any client) or the `provider` control's `ProviderOp`. Not a
  dunctl op: dunctl is the session's command line, which the model runs,
  and the issue says never by a model.
- **Bless asks once, in the row; Unbless does not.** Bless is a statement
  that loosens what the person sees asked, so the row asks (Cancel left,
  Bless right); Unbless restores the normal rules and goes at once. The
  desk blesses a whole provider; one model is blessed from the TUI or
  `/model bless <provider>/<model>`, and the row says "blessed: m1, m2"
  with Unbless taking all of it back.
- **Local counts again: the person's own machines and their system's
  hosts.** Loopback, private, link-local, overlay (100.64/10),
  unique-local, a name resolving only to those, or an address a paired
  dund was reached at or announced (`peers.json`: the only list of "a
  host of their system" a dun has without asking dund). A gateway there
  is still a gateway: its per-model answer applies unless blessed. The
  share listener (a peer provider, on loopback) is never "local": its
  owner decides.
- **The owner decides, from its config, by the same rules.** No vouch, no
  checkbox: dund computes `ZDRTerms` on each call and listing (how it
  honours ZDR, its gateway's models without, its person's blessings), the
  offer says it, and the owner adds OpenRouter's field for an OpenRouter
  or a gateway upstream (the user's dun cannot: it sees a peer, not a
  gateway). A model the owner's person blessed is served under a ZDR ask
  without the field: the owner's person said so for that provider, and
  the user's host shows it "no ZDR · blessed". A call that does not ask
  (`/p/`: confirmed off, or blessed, on the user's host) is never refused
  for it.
- **The owner's per-model answer rides the model list** (`dun_zdr`,
  `dun_blessed` on each `/models` entry through the share), not a new
  peer request: the user's dun reads every model list already, and keeps
  gateway marks the same way. Only a peer provider's list may bless.
- **The host window shows "no ZDR" always and "ZDR: …" when shared.**
  Less is more: the signal is the missing ZDR (and its blessing); the
  positive answer matters where another host relies on it, on a shared
  provider's row and in the Share… dialog. Bless is offered only where it
  means something (no ZDR, a gateway's models, a shared provider).
- **`/host`'s `zdr` says "none"** rather than leaving it out when a
  provider can't honour ZDR, so the desk tells "can't" from an older
  gateway that does not say (and says nothing then).

## Model approvals: what the issues left open (2026-12-15)

aw4 i_1m9yg0fd4fr56dbt93de4x and i_1m9yvy1fv077jsw1be6daj; as built:
dun-acp.md "Model approvals (as built)".

- **An unknown price on either side counts as higher.** The issue says
  "price unknown counts as higher"; with the session's price unknown a
  move cannot be shown to be no increase either, so it is asked too
  (corp's gateway models, which the table does not know, were the
  incident). prices.json adds a model to the table.
- **A model on the person's own machines costs nothing per token**: a
  known 0, so a move to it is never asked about for cost. The address
  test ZDR's local rule used to be (`datapolicy.OwnHosts`); ZDR's is now
  narrower ("Zero data retention, always asked": a gateway is no plain
  local server), and the price check kept the wider one.
- **Costlier is either rate higher**, in or out: a model cheaper in and
  dearer out is asked about. No blended rate guesses the mix.
- **One question for both reasons**, so a move that is costlier and has
  no ZDR is one click, with both said.
- **"For this session" is per model** (a cost yes per move from-to), in
  memory: a restart asks again. A restored sub-agent that ran without ZDR
  is not asked again at the engine's start (nothing may answer then); its
  resume is refused, "no ZDR route", and a new spawn asks.
- **A no on a spawn is not kept**: the model may ask again with reason,
  and it is told to pick a cheaper model instead. A side call's no is
  kept for the session: an automatic call cannot choose another model,
  and it would ask on every call.
- **The side call that does not fit its tier's window** goes to the
  session's model unasked, as before: that is the role's routing (the
  session's model is a side call's default), not a fallback after a
  failure. Only the retry after a failed tier call is checked.
- **A tier without ZDR, nobody to ask, still falls to the child default**
  (checked in turn), as before the approval existed: an unattended run
  keeps working on the person's default. With a person there, the tier's
  model is asked about, and a no fails the spawn (the model then picks).
- **Not built**: a config allow-list of approved models, the step's model
  or tier "set or approved by the person" counting as an approval, the
  price on spawn lines, and a dollar budget per round (the issue's
  separate follow-up).
## Several systems: the desk's open choices (2026-12-15)

The desk's side of docs/relay.md "Several systems" ("The desk, as
built"). What the issue left open, and why:

- **The apex is the landing page, and keeps only what the person lists
  there.** "List it on this page" is on by default: without it the apex
  would know nothing and a person would have to keep the addresses
  themselves; with it the apex holds names and addresses, never ids,
  keys or anything a system's desk holds. An apex that already keeps a
  system (the desk before this) goes on running it, so nobody is locked
  out of a system by the upgrade.
- **The switcher's list is per origin, kept by the person** (Add a system
  from a desk keeps it in that desk's switcher). An origin cannot read
  another's list, and a shared one would be a crossing. The canary test
  allows exactly this: another system's label inside `dun.systems`.
- **A new system is made at its own origin**, its id handed over in the
  URL fragment (never sent to a server) and taken only when its label is
  the page's. Making it at the apex and moving it would put its key in
  the apex's storage, if only for a moment.
- **A device joins at the system's own address.** Add a device shows the
  address and the code; the hello carries the page's label and the issuer
  refuses another's, before anything changes.
- **The desk trusts `/_sys/state` from the system's hosts** for members,
  names and settings, rather than folding the log itself: the hosts are
  the log's keepers and the tunnel authenticates them. The desk checks
  what it signs (`draftSays`), which is where trusting a host blindly would
  cost something.
- **Systems are born as a log** (a create entry), not as the list:
  nothing new should start on the format the hosts are leaving.
- **A system made or joined in this tab stays unlocked until a reload**
  (`fresh`): its device has no unlock yet (no host for a new system), and
  asking for the code a second time in the same minute is friction with
  nothing behind it.
- **The unlock's ticket is in sessionStorage**, so a reload unlocks again
  and closing the browser locks (Carl: "when the browser closes"); a
  system that sets `lock.close` to `0` keeps it in localStorage. The idle
  time is the system's `lock.idle`, 30 minutes by default.
- **Sealed: the system record, the desk layouts and the favorites.**
  They are what tells most about the system. Other localStorage (the
  theme, the palette's recents, a few window sizes) is not sealed yet:
  aw4 i_1m9yxzwbrbmzgsd9bcyqfy. The device key is not wrapped (it is a
  non-extractable WebCrypto key; wrapping it would need it extractable);
  `lock.enforce` is what makes a stolen locked profile useless (the
  passkey-PRF wrap the design names: aw4 i_1m9yy03cb34a4j437rqjxq).
- **The lock is not enforced until the person turns it on** (Devices:
  Enforce the lock, an approved change): enforcing stops older desks of
  the system, so it is the person's call, as the design said.
- **A later host approved with a passkey still pairs with a code**: the
  pairing's `Join` needs a TOTP code for the new host's own approval, so
  the desk computes it from the `totp_secret` the approval gave back.
- **Apply again** is offered only for a superseded entry still in the
  log copy: a compacted entry has only its summary, not the fields.
- **A device removes only its own passkey**: another device's goes with
  the device (Revoke). A passkey's setting is the device's own.
- **Hosts that predate the unlock (404 on `/_sys/unlock`) leave the
  desk unlocked** (`none`), with a line in Devices: the desk must not lock
  a person out of a system whose hosts cannot unlock it.
- **The old remove flow and its test went**: `removeFromSystem` (the
  list's `/_sys/change`) has no caller once the hosts keep the log;
  `change.test.ts` tests what replaced it (draft, check, sign, approve at
  the host that holds the proposal, the run-time scope check).


## Sharing offers approved: what was left open (2026-12-16)

docs/dun-acp.md "Sharing between hosts" → "Approval". Sharing offers are
system changes and must be approved; the local path stays only for a host
with no system.

- **dund reads the gateway's log; the gateway pokes it.** The log is the
  gateway's (`system-log.json` in its home, gossiped by hostlink); dund
  folds it read-only, where it already finds the gateway's `mcp.json`.
  The gateway calls `POST /share/system` on each change to its log, and
  dund folds on start and on each `GET /share/state` too, so a dund that
  was down or missed a poke catches up without a poll. Pushing the offers
  from the gateway instead would leave dund with nothing when it starts
  before the gateway, or would need its own copy kept in step.
- **The owner drafts the offer.** The desk asks the owner (`POST
  /shares/offers/check`) for the subject and value: the terms are checked
  where the thing is (the provider is there, the subject fits the log's
  64), with the owner's name for itself in the subject and its clock in
  `at`, before anyone types a code. The desk keeps the draft per terms,
  so a wrong code's retry approves the same change.
- **In a system, offers.json is not read.** A host that joins a system
  with local offers stops offering them until they are offered again,
  approved: carrying them over would make changes nobody approved.
  Local `PUT`/`DELETE` answer `409`. A log that does not read keeps the
  host in a system (nothing is made locally past it), with its last fold.
- **A withdrawal is approved too, and needs no majority.** It is a
  removal in the log (wins over a concurrent offer of the same subject),
  approved with a passkey or the code like any change; the owner ends the
  calls and sessions under way when it folds it.
- **The owner, not the desk, says "in a system".** The dialog goes by the
  owner's `/shares` `system` (what dund enforces); a desk not in that
  system cannot approve, and Approve says why.

## One refresh per MCP token, across processes (2026-12-16)

Carl 2026-12-16: "I'm seeing global MCP reauth in two sessions on the same
host." `internal/oauth/mcpoauth.go` serialised a refresh with an in-process
mutex only, so two processes on one token file could present the same
refresh token at once; a server that rotates refresh tokens refused the
second, and one with reuse detection revoked the family and logged both out.
docs/mcp-and-tools.md, "The token file's lock", has the rule.

- **flock on `<id>.json.lock`, not the token file itself.** The token file is
  replaced by rename (`fsutil.WriteAtomic`), so a lock on it would be on an
  inode the next save unlinks. flock rather than a marker file: the kernel
  drops it when a process dies, and two opens in one process exclude each
  other too, so two clients in one dund (the broker replaces a client whose
  spec changed) are covered as well. No new dependency (`fsutil.TryLockFile`,
  `fsutil.LockFileContext`); Linux and macOS are the targets.
- **The lock is taken before the in-process mutex, never under it.** A login
  holds the lock for as long as the person takes; `Status` (the `/mcp`
  column) takes only the mutex, so it answers from the cache meanwhile.
  Order: file lock, `loginMu`, `mu`.
- **After the lock, re-read whatever the mtime says.** Two writes within the
  filesystem's mtime granularity look unchanged; under the lock the read is
  cheap and always right.
- **"Usable" is fresh and not the token the server refused.** A 401's
  refused token is the Authorization last handed out (`Client.sent`), else
  the stored one: a token another process stored since is used without a
  refresh; the refused one is refreshed as before.
- **The person's `/mcp login` still logs in** when a token is stored (it may
  be to change account); only an implicit login (a 401, `Ensure`) takes a
  token that landed while it waited.
- **A waiter is told, as before.** A process waiting on another's login is
  notified with an empty URL ("waiting for a login to it that another session
  started", the line the busy-port wait already used), unless the lock is
  held by this client's own login, whose URL was shown already: under dund an
  empty URL would overwrite the broker's shown one.
- **The waits are bounded by the login's 5 min**, the refresh's and the 401's
  too: the holder can be a login. A logout waits 5 s and then deletes anyway,
  so `/mcp logout` does not wait out a login.
- **`deadRefresh` only when the file still holds that refresh token.** Under
  the lock a refusal is genuine; the check covers a writer that takes no lock
  (an older dun during an upgrade), whose rotation would otherwise mark this
  process's next refresh dead and open a login.
- **Who holds a client, for an HTTP server with OAuth.** Under dund, every
  session uses dund's one broker (`internal/dund/oauth.go`): a server with
  the default `instance: shared` goes through the gateway
  (`internal/harness/gateway.go`), whose upstream logs in through the broker;
  a `session` or `agent` instance connects from the engine
  (`servers_oauth.go`) with a brokered source that asks the same broker; the
  mcp socket (`dun mcp` in a shell) is the gateway again. One client per
  server id, so dund alone was already one refresher. The others on the file
  are an engine with no dund, `dun mcp login|logout` and `dun oauth token`
  when dund does not answer, `dun mcp call` with neither session nor dund
  (`cmd/dun/mcponeshot.go`), and a second broker client when a request's
  spec differs (`Broker.client` compares `fmt.Sprint(spec)`: a `$NAME`
  client secret resolved in dund's environment by the mcp socket and in the
  engine's by a session differ). The lock covers them all, so the broker's
  comparison is left as it is.

## Trust, the one elevation: what was left open (2026-12-16)

docs/dun-acp.md "Trust: the one elevation". aw4 i_1m9zs2qc08c3can1bpjyec,
with Carl's "sudo once, with trust" and "trust first". The coordinator then
moved it onto agentkit/trust: the authority is embedded on the primary
host, each step is a run of a sha-pinned shipped script, and no custom
helper is used.

- **No dun-acp-root helper.** An earlier draft (commit 7c5e62b2) had
  dun's own root helper: a verb whitelist, a caller check, sudoers and
  polkit generators, and a forwarder. agentkit's `trust exec` already is
  that narrow path. It reads only root's config, checks a signed grant
  against its pins and scope, checks the script's sha256 and runs it in a
  clean environment. Two root paths would be two things to audit. What
  stays of the draft is the content of the scripts (the unit's sandbox,
  the grants drop-in, the plists, the folder confinement) and their
  tests.
- **internal/acpsys/trust.go is dropped, all of it.** Its ReadLink and
  VerifyTrust checked that the link and the grant were the system's.
  Trust's own pins (the device key, the scope, in root's
  `exec-link.json`) and the device's signature over the grant cover that.
  The only system-side check left is that the approval change is in the
  log, approved, by the pinned device, and names this request and grant.
  That is an ordinary `OpSet` read by `hosttrust.ApprovedIn`, so acpsys
  needs no new code. The hostlog changes of the draft (a bound passkey
  challenge, a TOTP MAC, a refusal of other hosts' `trust.*`) went with
  it; they belong to the split-key build if anywhere.
- **The pinned key is the device's, as an ExternalSigner.** A key on the
  gateway would let a compromised gateway (the very user being confined)
  sign its own root runs. The device's Ed25519 key never reaches the
  host. Its scope is narrow: root runs on this host, no secrets, at most
  15 minutes. Every device in the system at the link is pinned, and the
  approving device names its own key (`trust.Decision.Key`, the same in
  the Draft and in ApproveSigned; below). Carl's
  split key (part on the primary host, part on the device under the
  passkey) is the next build, i_1m9zsy82t3cqk03tn4ctm9.
- **Two halves to an approval, on purpose.** The system's change (passkey
  or the authenticator's code, at that host) is the Fresh vouch and the
  History entry. The device's signature over the grant is what root
  checks. Either alone is not enough. A stolen session can't sign, and a
  device can't run anything the system didn't approve and log.
- **A queue, not sudo, between the gateway and root.** The gateway runs
  as `dun` with `NoNewPrivileges`, so it can't sudo, and it shouldn't be
  able to. It drops the approved run's id in a `root:dun 1730` queue. A
  root path unit runs `trust exec ID` for each plain id. Who calls trust
  exec doesn't matter, since it checks the grant. The person's sudoers
  line (`trust exec *`) is for the person running a run by hand.
- **Restarts are delayed 10 s, and runs are kept on disk.** A grant
  restarts the service it is reported to. The delay lets trust exec's
  report land, and `trust-runs.json` keeps the run's state across the
  restart.
- **The gateway checks a folder before asking.** `CheckFolderForm`
  mirrors the script's plain-path rules and deny list (a test keeps them
  equal), so a `~/.ssh` is refused with words before an approval is spent
  on it. The script checks again as root: ownership, symlinks, system
  folders. That second check is the one that counts.
- **The separate user is the host's isolation, not a session profile.**
  agentkit/isolation's box profiles confine a session. The separate user
  confines the whole host, and the two compose. So the window says "runs
  as dun / your user", and `profiles.minimum` is a seam for
  i_1m9zsm0bh0bznfmgm0s9qp, not a second Profile type.
- **The current-user install stays the default line, and the setup
  recommends the separate user.** `install.sh` without `--user` is
  unchanged (no root). New host shows `--user dun` first, with "Run it as
  your own user instead", labelled less isolated.
- **"Remove the helper" is a command, not a run.** Removing trust exec
  through a trust run would remove the thing running it. The window shows
  the root command with Copy.
- **Moving an existing host to a separate user is not built.** It needs a
  migration of sessions, keys and the pairing, so it is a follow-up
  issue (aw4 i_1m9zv41wdeactx7wd5x3jw). Today, install again with `--user`.

agentkit gaps this build had, and what agentkit v0.53 (trust gaps 1-5,
7) gave for them; dun uses each (aw4 i_1ma07aq02921tzfqsq4vy9):

- choosing the external key a Draft is for: `Decision.Key`. Every device
  is pinned; the desk names its key (`?device=`, `"device"`), and the
  gateway passes its key id to Draft and ApproveSigned alike;
- a file-backed `Store`: `trust.NewFileStore(path)` on `trust-store.json`.
  dun's own store's list is seeded with `FileStore.Import` once, and the
  old file renamed `.imported`, not deleted (the runs as they were, should
  the import be questioned). `ErrStoreBusy` is "another gateway has this
  home's trust store open"; `dun-acp trust status` reads beside the
  gateway with `OpenFileStoreReadOnly`;
- `ExecConfig` in package trust: `hosttrust.ExecConfig` builds a
  `trust.ExecConfig`; the bytes written are parsed back
  (`ParseExecConfig`) and checked with `Validate(ExecValidation{Hostname:
  host, RequireQueue: true})`; the file names the queue;
- `trust exec --init --json`: the setup hands its `trust.ExecInit` line to
  `dun-acp trust host-key`;
- a root-side claimer that needs no sudo caller: `trust exec --drain
  QUEUE` is the path unit's service (and the LaunchDaemon's arguments);
  `trust-drain.sh` is gone.

Still open:

- adding a device's key to the pins after setup, through key lists (today:
  link again, as root);
- Delegated Authorities dialing the primary host's over the system's
  links (a seam here).

## The split key: agentkit's keypart in dun-acp (2026-12-16)

docs/dun-acp.md "Split-key signing"; aw4 i_1m9zsy82t3cqk03tn4ctm9
(desktrust4-7), against agentkit dev 5ea0fbc, then 8050edc. Carl: the split key's part
lives on the primary system host, and the trust web experience runs from
dun-acp and is locally hosted; dun-acp only mounts keypart and implements
its hooks, and the logic is agentkit's.

- **One tap for both halves.** The two halves of an approval stay: the
  system's change (History, the Fresh vouch) and the signature root
  checks. keypart's `Approve` hook runs after the tap verifies and before
  anything is signed. Its `ref` is the hash of the change the device
  proposed at the primary, bound into the challenge, so the one tap
  provably covers both. The log keeps keypart's challenge and assertion
  as the approval's proof and does not verify them again
  (`acpsys.ApproveVerified`): keypart's `Used` already moved the counter,
  so a second check would refuse it. The other hosts check the host's
  signature over the approval, as for every approval.
- **The change must say what is signed.** The hook refuses a tap whose
  change is not the run's approval for that request and grant sha256, or,
  for a split's proof, the `trust.keypart` setting naming this host and
  this key. A split key here signs root runs and its own proof only; the
  other kinds (product signatures, key lists, proposals) are refused until
  dun needs them.
- **The passkeys stay the log's.** keypart reads them through a
  `PasskeySource` over the log's settings. There is no `PasskeyRegistry`,
  so registering a passkey stays the log's TOTP-approved flow. dun's
  passkey is one per device, named "passkey".
- **The primary is named in the log.** It is the `trust.keypart` setting,
  approved by the split's own proof tap, so the key is in the log before it
  signs. Other hosts learn the split key's public key from that setting
  and hold it as an external signer. They reload their keys when it
  changes. Only the primary serves the ceremonies; another host's run is
  signed through `/draft/begin` there.
- **Root pins the split key alone, at a re-link.** A split key alongside
  the device pins would let one device sign by itself, which is what the
  split is meant to prevent. So a link after a split pins only the split
  key, with the same run scope. Until root is re-linked, devices keep
  signing with their own keys. The gateway re-reads `trust.json` at each
  draft, so a re-link counts without a restart.
- **The origin the desk claims is the origin.** A tunnel stream has no
  browser-set Origin. keypart checks that the tap's signed origin maps to
  the same RP ID, so a false claim fails the tap and cannot widen it.
- **The keypart calls are not recorded.** The isolation test's recorder
  sees every other `/_sys/` body. A split carries part 1, and an unlock
  carries a wrap.
- **History is dun's.** keypart keeps no history, so each event goes to
  `trust-events.jsonl`, as keypart's `Event` JSON is (8050edc tags it), and
  to the desk's push. The History's words need nothing Event does not
  carry. A tap whose round never
  signed reads "approved, not signed": the log has the approval, and trust
  needs both halves, so nothing ran.
- **The passkey's user ID is the device's key.** dun's passkeys were
  created with the device's key as their WebAuthn user ID, not keypart's
  `UserID(sub)`. At 5ea0fbc that refused every tap that sent its handle,
  and the desk dropped it. agentkit 8050edc added `Passkey.UserID`; dun's
  PasskeySource sets it, and the handle goes as the passkey gives it.
- **Reloads are keypart's.** `trustkp.Watch` calls `kp.Reload` when the
  log's setting changes, so a refused reload is keypart's own
  `key.reload_failed`. Before an Authority is attached (`ErrNotAttached`),
  there is nothing to reload, and nothing is reported.
- **Part 2 on the device is PRF-sealed only.** It uses keypart's device
  record v1, mode `prf`. Mode `device` keeps a browser key that a copy of
  the profile carries, so it is not offered. A passkey without PRF keeps
  part 2 in the person's password manager, like part 3, and each approval
  asks for it.
- **Part 3 is shown once, as text.** A password manager, the downloaded
  file, or a printout: whatever the person keeps off this device. keypart
  defines the text (`trust-part-v1.`) and nothing more. dun stores no copy.
- **Delivery waits out the gossip.** The approval is approved at the
  primary, and the owning host checks its own log, so the desk retries
  `/host/trust/approve` while it answers "no approval" (up to five tries,
  waiting 1 to 4 seconds).

Secrets exposure has nothing to show here: a run is given no secret, and
agentkit reports no exposures.

## RAG behind one interface: a port or raglit (Carl 2026-12-16)

aw4 i_1m9zsz14f2en8y9cd72xqg (RAG as a system service). Carl: port
"some smaller subset" of raglit, "the spaces, queue, and processing,
definitely under a separate package", and "a simple interface here that
we can responsibly implement, or delegate it to raglit". Built in
`internal/rag` (docs/rag.md, "A rag interface, two backends").

- **The interface comes first, and holds only what both backends do.**
  `rag.Backend` is spaces, enqueue, process, jobs, search, forget. A
  call raglit has and the port does not (tags, filters, OCR, branches)
  is not on it; a caller that needs one uses raglit. This is what lets a
  system's host serve either one without its callers knowing.
- **The contract is one test suite, run by both.** `internal/rag/ragtest`
  states the promises (an unknown space reads empty and is made by
  nothing, enqueue dedupes against pending and running only, a pending
  job survives a restart, a re-read replaces the document, an unreadable
  source fails its job and not the call). It checks the first hit, not
  the only one, because a backend with vectors may rank others below it.
- **raglit stays the pinned tool.** The delegate is raglit itself, and
  ragd keeps hosting raglit for dund's indexes. The port is small on
  purpose (plain text and Markdown); everything else stays raglit's.
- **The port reuses, it does not port, the model side.** Fragments are
  `raglit.OverlapFragments`; embedding is an interface that
  `*raglit.Embedder` meets. Porting raglit's model plumbing would have
  been most of raglit.
- **The delegate is the library, not ragd.Host.** A Host keeps a fixed
  set of indexes per project with dund's caps, meters and sources; a
  space is any name its owner gives.
- **A space is owned by a host.** `{Owner, Name}`, raglit's
  `<project>__<local>` with the host as the namespace, so a system's
  hosts can each hold theirs and be asked over the links (not built).
- **One worker per space, in-process.** The port opens SQLite with one
  connection and resets a job left running to pending at open; raglit
  marks such a job an error, because several processes may share its
  index. Process drains on the caller's goroutine: no polling runner,
  and tests need no wait.

## Isolation profiles: what was left open (2026-12-16)

aw4 i_1m9zsm0bh0bznfmgm0s9qp; docs/dun-acp.md "Isolation profiles (as
built)". Carl: "Check out agentkit isolation package", "There's also
agentkit/trust", "Most of this is solved, we are in configuration and
plumbing".

- **agentkit's profiles, by stamp; none of dun's.** `internal/isoprofile`
  wraps `isolation.LookupProfile`, `ProfileNames`, `ProfileRevisions`.
  Every stored profile (a session's meta, a minimum setting) is the
  stamp, and is checked against this release's hash when read: a
  mismatch refuses the session's start or fails the minimum closed. dun
  never reads a bare name as the tables it meant months ago.
- **A loosening is agentkit's content comparison, not the ladder.** The
  first build ordered by `ProfileNames` and counted any move between two
  revisions of one name as a loosening, as nothing agentkit exported
  could order them. agentkit v0.53's `CompareProfiles(a, b)` judges the
  tables per dimension, so `isoprofile.Loosens` is its `Loosens` (a
  revision that changed nothing is the same; one that allows what its
  predecessor denied is a loosening), and what dun shows and records as
  widened is its `LoosenedDimensions()`. None is agentkit's zero stamp,
  judged by content as well (from `open` to none widens only
  `filesystem`, `syscalls` and `secrets`), so dun has no rule of its own
  for it. A stamp this release cannot verify is asked. Both minimums apply (a profile loosening either is asked); the
  stricter is only what is shown and what a new session starts at, and
  the ladder (the later revision on a tie) only picks it when neither
  loosens the other.
- **Recorded, gated, reported; not enforced yet.** dun's exec runs on
  the host shell or in docker, not in an agentkit box, so the profile
  confines nothing yet. Wiring an `isolation.LocalHost` under exec (tree
  push and Apply, kinds per host, the persistent shell) is its own build:
  aw4 i_1ma0752xe41bskdabrzvcm. The Security window says "Not enforced
  yet" so a profile name is never read as a guarantee.
- **`--profile` takes both.** The flag already named the tool profile,
  which has one mode (`default`, alias `lean`). An agentkit profile name
  (or `none`) is the isolation profile; anything else is the tool
  profile as before. The names cannot collide, and Carl's words were
  `dun --profile`.
- **The host's minimum is a system setting too.** Both minimums are
  `op set` changes approved with the passkey or the code, so changing a
  host's floor is as hard as changing the system's, and History has
  both. A host in no system has no minimum.
- **The confirmation is a system change, not a trustisolation grant.**
  `trustisolation` answers a box's `UpdateProfile` with signed grant
  layers, checked by `HostPolicy.VerifyGrant`. There is no box yet, so
  there is nothing to grant to; the person's word is an approved
  `profile.loosen.<host>` change naming the request, agent, session,
  profile ref and hash, used once (the gateway's
  `profile-loosenings.jsonl`). When exec runs in a box, a mid-session
  widening of a live dimension becomes a grant.
- **The gateway gates; the bridge only checks names.** The minimum and
  the approvals live in the system's log, which the gateway holds. `dun
  acp` and dund take the profile they are given. A person running `dun
  --profile open` on their own account is the person.
- **Widening mid-session is always asked**, even above the minimum
  ("expanding on a session requires secure confirmation"). It restarts
  the engine (`switch_profile`), as a model switch does: the profile is
  fixed for an engine's life.
- **Only dun's sessions.** Another agent ignores `_meta.dun`, so it
  carries no profile and the gate skips it. Whether a minimum should
  refuse non-dun agents outright is an open question for Carl.
  (Answered: "Agents other than dun: no profile, a pick without ZDR",
  below.)
- **"The session header" is the weight.** The desk has no header bar
  ("No header bar", 2026-12-11): the composer's weight icon's label says
  "profile secure", and its pop holds the choice.

agentkit gaps, and what agentkit v0.53 gave (dun uses the first two):

- a comparison of two stamps: `isolation.CompareProfiles`, per dimension
  (`isoprofile.Compare`, `Loosens`, `Widens`);
- `ProfileStamp.Ref()` and `VerifyStamp` (typed `*ProfileRefError`,
  `*ProfileHashError`; an empty revision refused): `isoprofile.Ref` and
  `Verify` are now these;
- the host's floor: `HostPolicy.MinimumProfiles`, every entry binding,
  no grant past it (`*ProfileFloorError` with a breach per minimum). Not
  set by dun: there is no box yet. When exec runs in boxes (aw4
  i_1ma0752xe41bskdabrzvcm), the system's and the host's minimums both go
  there; `Minimum.Breaches` already has that shape.

## Answered by: the model that answered, when it is not the one asked (Carl 2026-12-16)

When the model that answered differs from the one picked, dun says so: a
corrallm lane `claude-sonnet` under ZDR served by `local-qwen4-35b-a3b`
read "claude-sonnet" everywhere.

- **Generic, the gateway's word.** What answered is what the gateway
  said: corrallm's `X-Corrallm-Served` (on a stream that waited past 30s,
  its late SSE comment `: x-corrallm-served: <member>`), which agentkit
  carries as `llm.Route.Served`, else `Usage.ServedModel` when it is not
  the body's model. dun knows nothing of lanes; any gateway that sends the
  header is read the same way.
- **Never the body alone.** `Usage.ServedModel` falls back to the reply's
  `model`, and that is no proof of anything: on chat it is the backend's
  own name (`qwen4-35b-a3b`, not the member `local-qwen4-35b-a3b`), on
  `/v1/messages` an echo of the lane asked. Taking it would say "answered
  by" on turns nothing happened to.
- **The same model is not another.** Compared with what dun asked for
  (the session's model, and the id agentkit sent after resolving an
  alias), past a provider prefix and case, and a dated snapshot of the
  asked name (`claude-sonnet-4-5-20250929`) is the asked name.
- **Per turn, main rounds.** `turn_stats.answered_by` is the last main
  round's differing name; a side model's round does not speak for the
  turn. The ledger's round line has it as `answered`.
- **Said once, where the model shows.** The TUI head reads `· claude-sonnet,
  answered by local-qwen4-35b-a3b` while it holds (left out when the row
  would wrap), and the turn's stats line (enter on the message) says it
  per turn. ACP carries it as state on `usage_update`'s
  `_meta.dun.answeredBy`; the desk puts it in the weight's label and pop,
  quietly, nothing opened. Not repeated per reply: a session served the
  same way every turn says it once.
- **Dropped: the lane note.** Naming the lane (`X-Corrallm-Requested`) or
  ZDR's narrowing (`X-Corrallm-Zdr`) is corrallm's concern; dun knows
  what it asked for.

An agentkit gap, now closed: `Usage.ServedModel` was stamped from the
response headers only, so the late `: x-corrallm-served:` comment on a
stream reached `Route.Served` but not `ServedModel`. agentkit e5160f0 (in
v0.53) stamps it from the late comment too. dun's code stays as it is: it
reads `Route.Served` first, and `ServedModel` only when it differs from the
body's model, which now also agrees on a stream.

## Agents other than dun: no profile, a pick without ZDR (Carl 2026-12-16)

For the agents the desk runs that are not dun (Claude Code, Codex, any
other ACP agent dun-acp starts). docs/dun-acp.md "The data policy" and
"Isolation profiles"; code `internal/acpgw/externalagent.go`,
`desk/src/agents/zdr.ts`.

Carl's two decisions:

1. **Isolation profile.** "These agents carry no profile, so they count
   as 'no profile'. That is the loosest setting": moving to none loosens
   every dimension. Under a minimum (the system's or the host's),
   starting one needs the confirmation a loosening of a dun session
   needs: an approved system change by passkey or code, used once,
   recorded in `profile-loosenings.jsonl`. With no minimum, nothing
   changes. The Security window lists them, with who confirmed each.
2. **ZDR.** Whether Claude Code keeps data depends on the person's
   Anthropic account (Claude Code Enterprise can be ZDR; other plans are
   not), and nothing can detect it. Carl: "isn't this a model selection
   problem?" Yes: picking such an agent is a model pick in the existing
   ZDR flow. By default it counts as no ZDR, so the person confirms per
   pick (Allow once, Allow for this session, Deny) and an unattended
   start is refused; the person can bless the agent once, and then it
   shows "no ZDR · blessed" and runs without asking.

What was left to choose:

- **One path each, reused.** The profile check is `gateProfile`'s, with
  the agent's profile fixed at none whatever `_meta.dun.profile` says;
  the confirmation, its subject, its single use and its record are a dun
  session's. The ZDR yes is the model switch's `_meta.dun.withoutZdr`, on
  `session/new`.
- **Blessed by the agent's id**, as `blessed_models` keys a model by its
  id under its provider: dun's `config.json` `blessed_agents`, a list of
  dun-acp's agent ids (`/a/<id>/acp`). Written by the one writer
  (`ProviderOp` `{"op": "bless"|"unbless", "agent": "<id>"}`), from the
  host window's agent row (`POST /providers/bless {"agent", "blessed"}`).
  An id is per install (`claude-agent-acp.local-bin`): a second install
  of the same agent is blessed on its own, as a second provider would be.
- **"Allow for this session" lasts the desk's session.** At a pick there
  is no agent session yet, and the gateway asks only at a start (a
  reattach, a reopen and a wake are no new pick, and a reconnect must not
  ask), so "this session" is the desk's: later starts of that agent on
  that host go unasked, carrying the yes, until the page loads again.
  Allow once is this start.
- **Both at once is one approval.** The passkey or code is the stronger
  word, so when both apply the desk shows only it, its words naming both
  ("… with no isolation profile, below this host's minimum (secure) …
  can't honour zero data retention …"), and its yes is the ZDR yes for
  that start. The gateway still checks each on its own; the ZDR check goes
  first, so its refusal never spends a profile confirmation.
- **Refusals the desk can read**: the ZDR one is -32052 with data
  `{"need": "zdr_confirmation", "agent", "noZdr", "warn"}`, as the
  profile's -32051 is. A start from the switcher or a project that needs
  the person opens New session's folder picker to ask; a subproject the
  gateway starts from a prompt has nobody to ask, and is refused.
- **Not asked:** `session/fork` of such a session (its data went at the
  start) and the gateway's own rebuild of an ended one.

## Plan owners close their own plans (Carl 2026-12-16)

aw4 i_1ma0rwrba00jpkcfb2j31h: Carl wants many plans, each owned by a
session and driven to completion, and a desk view of them. A session
spawns another to own a plan (`dunctl plan spawn`, `/plan spawn`;
docs/sessions.md "Spawned plan owners").

- **Carl, 2026-12-16: an owner closes its plan itself when its checks
  pass, as steps close today, and then reports to the originator. No
  confirmation is needed.** So the owner's `dunctl plan close` is the
  same close as anywhere (its done-when command runs and a failing one
  refuses it), and the originator hears of a finished plan after the
  fact; it is not asked first.
- **One plan per session stays.** Owning a plan is being the session
  whose plan it is; the spawn is a new session, through dund's `Create`
  and the existing import, `/until plan` and the kickoff message.
- **The report rides the scheduler.** An entry due now `--to` the
  originator, so the "from session" bracket says who, and an originator
  stopped for being idle is woken; `dun_msg` reaches only loaded
  sessions. No new channel.
- **What is told:** done, a step blocked on someone, a run that stopped
  short; once each. Steps closing one by one are the owner's to show, not
  news for the originator.
- **Only narrower.** The owner's isolation profile is the spawner's or
  stricter, from the person's `/plan spawn` too, and dund carries over the
  spawner's docker and data flags: spawning is never a way out.
- **A cap, because sessions had none.** `agents.owners` (2) open owners per
  originator, refused past it rather than queued: a queued session would
  start with nobody watching when it does.

## Asks on plan steps: what was decided (Carl 2026-12-16)

aw4 i_1ma0rwrba00jpkcfb2j31h item 3, i_1ma0ssd3ea1nmnc05gctdc; docs/sessions.md
"Asks on plan steps".

- **An ask does not hold the turn.** The step goes `[!]` blocked by you
  and the session goes on with other steps; the answer arrives as a
  message, which wakes an engine asleep. `dunctl ask` stays for the
  question the turn cannot go on without.
- **It lives while its step waits on it.** Closed, dropped or started
  again, the step no longer waits, and the ask goes; no separate cancel.
- **A sub-agent's ask is refused.** The plan and the person are the
  parent's; a child that needs the person says so in its result.
- **The discussion is a fork with a working copy** (superseded
  2026-12-17 by "One ask": the discussion is the asking session's chat),
  never the owner's files: Carl's "the fork edits a working copy that
  belongs to the ask".
  Confined by dun's own dispatch (bash only to its dunctl verbs, writes
  only in its folder, no MCP tools), since isolation profiles do not yet
  confine exec.
- **The answer is the person's.** From the full view, or from the fork's
  `dunctl plan answer` only once the person confirmed the exact words in
  their own ask panel; never from a round dun started. It goes to the
  owner, on the version shown, a copy kept in the owner's plan dir.


## The planning system is a package: internal/plansvc (Carl 2026-12-17)

aw4 i_1ma11v0ca0qw7j866cyq3x, step 1. dun exports its planning system so
the ACP gateway can give it to every agent (Claude Code, Codex, dun), and
so the task layer is built on the same code: "Dund would have this
functionality, but it would also be imported into dun-acp ... the same
implementation (no copy pasta)".

- **One package, no host in it.** internal/plansvc imports taskgraph,
  planfile, fsutil and proto, never harness, dund or acpgw. The store
  (Store: FileStore in the `<session>.plan.json` format, so an existing
  session's plan loads; MapStore; Mem for one plan in memory), the verbs
  (Verbs: show, add, start, close, block, needs, drop, reopen; import's
  parse and replace check; an ask's step side), the done-when check
  (RunCheck, Flights, CloseCheck on a Runner), the events (StepChanges,
  StatusChanges, Event, Sink) and the MCP tools (Tools, Service.Call,
  Instructions) are its.
- **A host plugs in through small interfaces**: Plan (one plan's stored
  graph and its edit path), Host (what the host adds around a verb),
  Runner (where a check runs), Sink (where events go), AskKeeper (who
  keeps an ask). Service is the host-neutral host, over a Store, for dund
  and the gateway; dun's engine is a host of Verbs with its own Plan (the
  plan file, planEdit) and Host (conduct, sub-agents, the step's runs).
- **The ratchet is the package's.** Close needs an account and a passing
  backticked done-when (a Service with no Runner refuses such a close
  rather than let it through); reopen needs a reason and is capped
  (MaxReopens), then blocks. A capped reopen of a done step goes through
  todo first (it failed with a transitions error before).
- **The MCP surface is written once.** The answers are dunctl's words
  (planfile's are too); Call puts them in the tools' (ToolWords), so one
  set of messages serves both.
- **Strategies is one constant**: the MCP server's instructions, and later
  the task owner's part of dun's system prompt. It says "when available"
  of watch, clarify and reply, which come in later steps.
- **Not in it yet: the task layer** (plan owners, the durable ask store,
  watches, the running queue, budgets, the folder lock), a sibling package
  over plansvc, so that dund's planowners.go and planasks.go become host
  code over it.

## Tasks: one package, two hosts (Carl 2026-12-17)

aw4 i_1ma11v0ca0qw7j866cyq3x, step 2. Carl: "Dund would have this
functionality, but it would also be imported into dun-acp so it can be
exposed to other harnesses -- it would be nice if it was the same
implementation (no copy pasta)." So the task layer is one package,
internal/tasksvc, over plansvc, and nothing moves out of dund: dund is its
first host, and dun-acp hosts the same code next, for ACP agents.

- **What is the package's**: plan owners (the spawn's checks and args,
  their first commands, the report), the durable ask store and the
  answer's flow (Asks, behind plansvc.AskKeeper; the fork's data side),
  the running queue (the held and waiting owners, oldest first; admission
  under `plans.running` and the folder lock, an owner in its own worktree
  exempt; the yield and idle rules), the budget (the trip on reported
  cost only, "spend unknown" otherwise, the three-option ask and what each
  option does), tasks and their ratchet, and the task tools with the one
  instructions text.
- **What stays the host's**: dund's engine start and stop, the reaper,
  the registry, its config knobs, delivery through its scheduler, and the
  fork's session creation. The host interfaces are small and named for
  what the package asks, so dun-acp can give them with no dund present:
  Engines (StartOwner, StopOwner), Writer (WriteCommands), Feed
  (OwnersNow), Waker (WakeSession), Approver (AskPerson), State
  (ReadState, WriteState), plansvc's Runner; TaskHost for the tools.
- **The cap of 2 open plans was a builder default, not Carl's decision.**
  `agents.owners` (2 per originator, refused past it) came in with plan
  spawn because sessions had no cap; Carl's use case is the other way:
  "collect my obligations on slack, and end up with 16 tasks that need
  resolving". So open plans have no cap (an owner asleep is files), and
  what is bounded is the owners running at once (`plans.running`, 3,
  queued past it) and their spend (`plans.budget`, $2). This replaces the
  "A cap, because sessions had none" point of "Plan owners close their
  own plans" above.
- **The purpose is in the system prompt.** Carl wants an owner's purpose
  and strategies where compaction cannot drop them: a fixed section of
  dun's system prompt for a session that owns a plan or a task, the same
  text as the MCP instructions (`tasksvc.Instructions`: plansvc.Strategies
  and the owner's part), set once at the spawn so the prefix stays
  cache-stable. The kickoff is one line.
- **A task is a one-goal plan** owned by a new session, the same machinery
  as plan spawn, and the owner may break it into steps. **The ratchet**: it
  is done only when its done-when passes; with no command in it, the
  person approves the account through an approve ask, and the close is
  refused until they have.
- **The budget asks, it does not kill.** At the budget the plan pauses and
  the person chooses: add to it, stop the plan, or keep going this once.
  A cost dun cannot see (a local model) never trips it; the desk says
  "spend unknown" so the person knows the budget does not hold there.

## dun-acp gives every agent dun's system tools, and hosts tasks with no dund (Carl 2026-12-17)

aw4 i_1ma11v0ca0qw7j866cyq3x, step 3. Carl: "dun-acp needs to expose the
base system tools to the acp agent and that includes mcpx and these
planning tools, it would be good if dun could export it's planning system
to expose it to the other agents and allow it to be used for the task
system as well." And: "Dund would have this functionality, but it would
also be imported into dun-acp so it can be exposed to other harnesses --
it would be nice if it was the same implementation (no copy pasta)."
Tasks must work on a host running dun-acp with no dund.

- **One built-in server, "dun", for every agent but dun.** It carries
  plansvc's plan tools on the session's own plan and tasksvc's task tools,
  with tasksvc.Instructions as its instructions (Claude Code puts them in
  its system prompt, where compaction does not reach). The definitions and
  the dispatch are the packages'; the gateway's file is the transport.
- **The transport is the one the gateway's own servers use**: HTTP at
  /sys/mcp with the session's secret as the bearer, the stdio mcp-shim for
  an agent that takes stdio only, the same secret as dun-acp-browser and
  dun-acp-msg. Nothing new to secure: the secret is per session, made at
  session/new, and opens only that session's server; the gateway's token
  does not open it. A `dun-acp mcp system --session` subcommand would have
  needed its own way back to the gateway and its own proof of the session.
- **mcpx is not in it.** The gateway's mcpx surface is already every
  session's, from its bash (`dunctl mcp`, the note in its instructions);
  MCP tools in front of it would put into the model's tool list what mcpx
  exists to keep out of it.
- **dun is offered nothing.** dun has the plan tools natively, and its task
  tools through dund (`dunctl task create`), which `dun acp` always runs
  beside it. A plan of dun's stays dun's, so the desk never sees one plan
  twice.
- **The gateway hosts tasksvc** for its agents: owners are ACP sessions of
  the caller's agent (or one named), queued for plans.running slots,
  stopped to give a slot back; plans are kept in the gateway's home,
  edited through the tools only. dun's controls mean something only to
  dun, so the gateway does them itself: plan-import and plan-answer on its
  store, until as its own turn bound (an owner is sent on while its plan is
  open, and stops after two turns that change nothing).
- **Nothing is written into a repo.** A task's plan.md is mirrored into its
  folder only when the folder is in no git repository, and never over a
  plan.md the gateway did not write; otherwise the owner reads its plan
  with plan_show, and the file stays in the gateway's home.
- **An ask's discussion stays dun's** (superseded 2026-12-17 by "One
  ask": no fork, every ask is discussed in its session). Its fork is a dun session made from
  a dun owner's transcript, which is dun's confinement. A non-dun owner's
  ACP log is not that transcript, and no dund may be there to run the
  fork, so its asks have no discussion: the desk says why, and they are
  answered in place.

## Plans can need other plans' steps (Carl 2026-12-17)

aw4 i_1ma15cywx7m1s1tf57ae5z. Carl: "We also need to make sure that plans
can depend on external plan nodes." So a step's `needs` takes
`<plan>#<step>` beside its own step ids (docs/plan-format.md "Needs on
other plans", docs/sessions.md "Plans that need other plans").

- **Kept out of the graph's needs.** agentkit's taskgraph validates,
  starts and waits on local ids only; an external need is a Meta field
  (`xneeds`, its state in `xneeds state`), and dun's planfile.CanStart and
  Waiting add it. Nothing in agentkit changed. agentkit could carry it
  natively: a node's external needs, met or not, in CanStart and Waiting.
- **The host resolves, the engine waits.** The engine sees one plan, so
  resolution, the cycle check on the union graph and the moves are the
  host's (tasksvc.XNeeds, not dund-specific: dun-acp hosts it too). Each
  move is pushed to the dependent's engine as a control and wakes it
  through the scheduler and the running queue: no watch and no turns while
  it waits.
- **Never on the person.** A step waiting on another plan says what it
  waits on; it is not an ask and the person is not shown as the blocker.
  A lost need blocks the step for its owner's decision, with the reason.
- **No peer call under the plan's lock or on the command reader.** The
  reader that runs dund's controls (an import, an answer) also receives
  dund's replies, so a call from it would wait forever. The verbs resolve
  before they lock; every other edit resolves after, and a refused need is
  taken out with a word rather than refusing the edit.

## A structure server: documents by address (Carl 2026-12-17)

aw4 i_1ma1798pv03ve20tzbw9c2. Carl: "I would love a structure mCP (sort of
a light weight polylsp thing. We should support a few common formats of
structured documents, markdown included)". docs/structure-mcp.md has the
whole of it.

- **File-scoped, no daemon, no index.** Each call reads and parses one
  file; internal/structdoc imports no host. poly-lsp-mcp's daemon and
  index are for code across a workspace; a document needs neither.
- **poly-lsp-mcp's address shape**, `<file>#<path>`, and its Markdown
  sections: segment.Sections cuts them (already in dun for the code
  index), and heading names are normalized as segment makes them, so an
  address from one works in the other. Quoted segments for names with
  spaces or dots; a heading unique in the file stands alone.
- **An edit is a splice, then a parse, then the validators, then an
  atomic write.** Splicing keeps every byte outside the node, comments
  and formatting included, which a decode-and-re-encode cannot (yaml.v3's
  encoder re-flows a file). A result that does not parse, a validator's
  problem, or a file changed since the read (or since the caller's base)
  refuses the edit with the file unchanged.
- **TOML is go-toml v2** (v2.4.3, already in the module graph at v2.2.2):
  BurntSushi/toml gives no byte offsets; go-toml's `unstable` parser does.
  It is marked unstable, so the version is pinned and the use is one file.
- **The plan file's check is plansvc's** (DocValidator: planfile's format,
  Validate against the store, Transitions, Stale), registered by the
  server for the session's $DUN_PLAN. It is the full ratchet a check with
  no store can be: CheckText, then the root rule on each move and the
  done-when check of each step the text marks done, run in --root and
  refusing the edit when the command fails. What still needs a Store (the
  task layer's Guard beyond the root rule, Refs, an ask's files) runs
  where the save is applied; docs/structure-mcp.md "The plan file" lists
  it.
- **Built in, off by default**, like poly-lsp and raglit: a fixed
  `session` instance (it checks its session's plan file).

## Desk notifications: Web Push with self-made VAPID keys, a push-only worker (Carl 2026-12-17)

aw4 i_1ma15smpf3dcs4z8ee8smn (its push.md). Carl: "The work for level 2,
don't we need vapid keys and some extensive setup and pay dev account? Or
is it really that easy?" The answer: it is that easy. VAPID keys are a
P-256 key pair the sender makes itself; a browser's subscription is made
with the public key and names its push service's endpoint, and a push is
an HTTPS POST to that endpoint signed with the private key. No push
service takes an account or a registration for it: not Google's (FCM,
for Chrome), not Mozilla's, and not Apple's, where Safari 16+ uses
standard Web Push with no Apple Developer membership (that is for native
APNs). The one condition is iOS's: only an installed (Home Screen) web
app may subscribe. Carl: "Yep, go". What was built is in docs/dun-acp.md
"Notifications".

- **Keys in each gateway's home, made on first use** (`push.key`, 0600,
  as `host.key`). Each host is its own sender; nothing is shared or
  central, so the relay and app.dun hold no key and see no push.
- **The service worker exists now, for push only.** A push is delivered
  to a service worker, so there is no Web Push without one; that is the
  reason, and the only one. It has no fetch handler and no cache, so the
  reasons there was none ("the desk installs as an app" above) still
  hold: no request of the desk's passes through it, and no older shell
  can be served from a cache. It is registered at `/push/<host>/`, a
  scope no page is at, so it controls no page either. It is registered
  only when the person turns notifications on.
- **One registration per host.** A subscription is bound to the one
  key it was made with, and a registration holds one subscription; the
  hosts' keys differ. A registration per host keeps every host its own
  sender (the other choice, the desk's own gateway pushing for all the
  hosts, would need it to watch every other host). The worker file is
  one: the origin's `/sw.js`, which every origin the desk is served from
  has (a gateway's `serveDesk`, the hostless app's `DeskHandler`).
- **Counts and kinds, titles opt-in.** A push service sees timing and
  size only (the payload is encrypted to the device), but a lock screen
  shows the notification; so it says "2 asks, 1 budget pause" unless the
  person turns Show titles on.
- **Once per item, across windows and restarts**: the gateway keeps what
  it sent (`push/seen.json`); the desk keeps what it showed in
  localStorage under a Web Lock, and tags each notification with its
  item's key, so the push's and the desk's are one. A host this device
  is subscribed on is left to its pushes.
- **Implemented, not github.com/SherClockHolmes/webpush-go.** The
  standard library has ECDH, ECDSA, HKDF and AES-GCM; the sender is
  about 200 lines (`internal/webpush`), tested against RFC 8291's
  Appendix A and an httptest push service that decrypts with the
  subscription's key. The library's last release (v1.4.0) is from early
  2025, and it would bring golang-jwt in as a direct dependency.
- **Polled, with one kick.** dund's asks come only by asking it, so the
  gateway reads what waits every 10 s while a device is subscribed; a
  permission asked kicks a read at once (`Agent.askKick`). No hook in
  plansvc or tasksvc.

## The plan is a watched file (Carl 2026-12-17)

aw4 i_1ma11v0ca0qw7j866cyq3x. Carl, on the system tools: "Hmm, look at all
those tools. What about just getting the markdown file, editing it and
having it apply or error?", then "plan read and write are also bad. It
should be a watched file." On the block at its top: "So that we could use
a tool like structure to print out a table of contents." On where it is:
"Perhaps in ~/.dun/acp/$sessionId and these files are allowed to be
edited."

- **The file is the interface.** The ten plan tools and the task tools
  are gone from the built-in dun server; for plans it serves the
  instructions only, beside the proposals' two tools, `propose` and
  `proposal_status`. An agent edits `plan.md` with its own tools, and each
  save applies whole or errors. The store stays the record; the file is
  how it is changed.
- **One ratchet.** `plansvc.CheckText` (and `CheckEdit(old, new []byte)
  []Problem`) is the only check of a plan file edit: the gateway's watcher,
  dun's engine (its write tool and bash put-back, where fileGuard's rules
  moved from), the structure server's DocValidator and dunctl run it. That
  also closes i_1ma18tz9h5dv5hdcyzhskb (the structure server's check was
  not the full one). What needs the host runs when the host applies:
  done-when checks (a failing one reopens its step with the output as a
  note, the rest applying), cycles through other plans, the task Guard.
- **Closes go through the verbs in dun's engine.** A `[x]`, `[-]` or
  reopen in the file is no longer refused: once the rest of the edit is
  kept, the verbs make it, so the check, the reopen's report and the
  records are the verbs' own.
- **A session directory**, `~/.dun/acp/<agent>-<session>/` (`DUN_ACP_DIR`
  for the root): plan.md, tasks.md, `.store`. Never a repository; the
  gateway's in-folder mirror is gone. The gateway lets an agent's edits
  there through with no question, after resolving symlinks.
- **The contents block** is dun's index of the file (steps, line ranges,
  ready, errors with lines); edits in it are ignored.
- **Asks and delegation are fields**: `ask:` (options, doc, picks, why,
  recommend) on a step blocked by you; `delegate: task` (agent, budget,
  folder) makes a task the step needs.
- **tasks.md, not task_show**: a generated, read-only file beside the plan
  needs no tool; nothing else needed one.

## Who is told: one rule, one envelope (Carl 2026-12-17)

Carl: "I can see a user or the session agent changing plan item
definitions, and the subagent should be notified of the diff -- if the
session agents plan is modified it gets notified (for example, the session
agent in charge of a node is complete, the parent session is notified as
well as the dependent plan item tasks)". Then: one envelope for every
notice, notices merged while queued, and a wake only for those that need
action.

- **The rule** (`plansvc.Route`, both hosts): every change to a step goes
  to whoever works it, except the writer. A child working a `[>]` step,
  the plan's session agent (for a change by anyone else; not dun's own
  writes, whose answers and check results are their own messages), a
  delegated step's task (its contract: title, done when, body). Upward
  stays as it was: an owner's report (`tasksvc.Report`) and XNeeds for
  dependents, which in the gateway also see a close the session's own
  agent saved. docs/sessions.md "Who is told" has the table.
- **The envelope**: `[dun] <plan> step N: <event> by <who>`, then the diff
  or the account (`plansvc.Notice`), in place of `[plan] Step N…`,
  `[plan owner]`, `[task owner]`, `[from task owner …]`, the XNeeds words
  and the plan-file error word. The desk already shows a message that
  starts with a bracketed tag as dun's quiet line; dun's engine files it
  as a notification (KindNotification), not as the person's message.
- **Wake is a field** (`Notice.Wake`): an answer, a need met or lost, a
  contract change of a step it works, a budget event wake; the rest waits
  for the next turn and starts none.
- **Merged while queued** (`plansvc.Inbox`; the engine's inbox, below):
  one message at a turn's end or a wake, never one per event. dund sends
  them as one service notice (quiet unless one needs action) instead of a
  scheduler entry each.
- **Left as they were**: the engine's own status asides (`[plan] step N is
  now yours`, `nothing is ready`, `can go to sub-agents`): they are the
  engine's word to its own model about its turn, not a notice of another's
  change.

## One inbox a session (Carl 2026-12-17)

Carl's simplification pass: there were about five ways to tell a session
something — plantell's tell of a child (a person's message, so the child
was nudged to "reply to the person"), `PlanNotice` (merged, `[dun]`),
`PeerMessage` (`[peer] [dun msg from …]`, its own kinds), `ServiceNotice`
(`[dun]`, its own kinds, sniffing a plan notice to hand to `PlanNotice`),
and the person's mid-turn message / `_session/steering`. Now one inbox,
the engine's buffer (`internal/harness/inbox.go`), one entry for dun's
word (`Harness.Tell`), one envelope, one record.

- **Every sender writes into it.** dun's notices go through `Tell` (a
  `plansvc.Notice`) or its written-out form (`ServiceNotice`,
  `ServiceNoticeQuiet`, `PeerMessage`): a plan's change, a running child's
  step changed (`TurnGate.Notice`, under the gate's lock as `Offer`), a
  peer's `dun_msg`, dund's word on the service and its plans. The person's
  words — typed, steered, or a `/schedule` firing — enter through the gate
  (`SayAs`) into the same buffer.
- **Read at the boundaries only**: the next tool result of a running turn
  (`liftQueued`), or the start of the next turn (`prepareTurn`). A tool
  that waits is freed by any notice (the boundary comes now); only one that
  needs action, or the person's message, keeps a later wait from starting.
- **One envelope**: `[dun] <plan> step N: <event> by <who>`, or for no plan
  `[dun] <event> by <who>` — a peer's is `[dun] message from <name>
  (session <id>)`, the text, and that it is not the user's. The queued
  item's text is the envelope itself, so it reads the same lifted into a
  result, flushed at a turn's end, or carried silently into the next turn.
- **Coalesced while queued**: dun's notices not yet read are one item, a
  repeat of the last left out; the item wakes if any of them does
  (`Notice.Wake`). The session log records it once: in the tool result that
  carried it, or as one notification entry. The TUI splits such an entry
  back into its notices on replay (a peer's is still a message box).
- **A child is told into its inbox, not as its person.** A plan tell used
  to be the child's next user message; it now is a notice in its inbox:
  coalesced, `[dun]`, a turn for it only when it needs action. The child's
  work loop runs a turn for a waking notice as it does for a message
  (`wakeQueued`). An idle child is not told (it has reported), as before.
- **Kept separate**:
  - *The person's words* (typed, steered, scheduled) are a user message of
    their own after the round's results, never inside the envelope: a
    model reads text inside a tool result as the machinery's and kept
    calling tools (midreply.go, USER 2026-11-18). A scheduled firing stays
    the person's message, `[scheduled …]`: it is the person's word, set
    earlier, and clients mark it by that prefix.
  - *Background jobs and asides* (`Notify`, `Aside`) share the buffer and
    the boundaries but keep their labels: they are the session's own
    machinery, not a sender's word.
  - *Hosts with no engine to hold it*: dund keeps a session's notices while
    its engine is not running (`plansvc.Inbox`), and sends them as one
    service notice when it is; the gateway keeps them for an external ACP
    agent, whose only boundary dun controls is the prompt. Both deliver into
    this inbox or the agent's next prompt; neither is a second envelope.
  - *`dun_msg`'s owner scoping* stays in dund (`peer.go`): it decides who
    may send; the inbox only receives.

## Watches and living artifacts: one piece, scripted or raw (Carl 2026-12-17)

aw4 i_1ma185xtk7tts6v1s18sft. Carl: living artifacts, "a visible mermaid
diagram", kept up to date as things change; "you could poke an artifact,
view it's definition, and edit its script"; "We just defined a scripted
one, but a raw one is editable".

- **One piece**: a watch and an artifact are a command, a trigger and its
  output kept (`plansvc.Live`), run by dund and the gateway alike with no
  copy; the fields are the plan's (`watch:`, `artifact:`, `render:`,
  `on:`), so the owner writes them where it writes the rest.
- **Scripted or raw.** With `render:` the host keeps the file and the
  desk says it is the script's; without, the owner and the person both
  edit it, and each edit is a notice to the other side. A host-derived
  view (`plan.mmd`) is scripted, with dun's own script.
- **Plan-level items are lines in the plan's notes** (`artifact: x ·
  render: …`), one per line, not a new block: the notes are already the
  plan's free text above its steps, and the fields read as they do on a
  step.
- **Runs start no model turn.** Only a watch's change wakes its owner;
  renders, pokes and failures are records, so a 10-minute watch costs
  nothing until something happens.
- **Unconfined for now**: they run with no approval until isolation
  profiles are enforced (i_1ma0752xe41bskdabrzvcm); docs/sessions.md
  "Watches and artifacts" says why.

## The outbox: what goes out as the person, approved first (Carl 2026-12-17)

(Superseded in part: the outbox item and the publish gate went; see
"propose: the approval is the protected step", below.)

Carl: "I call it outbox. Io. Outbox is for anything that will be public as
me (linkable drafts are okay, emails, confluence, draft prs, anything that
is a draft with the review cycle is okay, but should be linked for the
outbox approval) anything without a draft like a slack message, goes
through text review." And: "It covers things that are published that
others will read." On clarifying: "Clarify can mean different things - is
it the users purview? Do they need to delegate it to someone external?"

- **Plan fields, not a new store**: an outbox item is a `[!]` step
  blocked by you with `outbox: draft|text` (docs/plan-format.md), so it
  is an ask like the others: the same desk, the same answer path, the
  same discussion (its session's chat, since "One ask"). Reject with an optional reason replaces "Ask
  for changes" on every kind.
- **The gate is where the calls are**: the gateway's mcpx path carries
  every MCP call an ACP agent's bash makes, and the desk's answers pass
  the gateway too, so the approval is recorded there and matched to the
  call (the text equal, the draft at its version). It fails closed: an
  approval made elsewhere has no id and is refused by the host. An agent
  never approves one.
- **The id is an argument** (`_outbox`, taken out before the call goes):
  `dunctl mcp call` has no `_meta`, and an argument is what an agent
  already writes.
- **What it cannot see is said, not hidden**: an agent's own MCP config,
  inline servers and dun engine sessions call their servers themselves;
  the item's row lists them. Gating those is the next step (aw4).
- **Clarify** is an ask with `kind: clarify`: findable means do not ask;
  else the readings, a recommendation and whose call it is (`decides`)
  with why. Every route is offered whoever's call it is; deciding the
  requester's question yourself is said in the answer the owner gets.

## One trigger engine (Carl 2026-12-17)

The simplification pass: "A watch is a loop with a gate. A living
artifact is a watch whose output is a file." Three clocks did the same
work: dund's scheduler (`/schedule`, `/loop`), the gateway's `dun_loop`
hub, and `plansvc.Live`'s per-item timers. Now `internal/trigger` is the
one (docs/scheduling.md "One engine").

- **An entry is a when, an optional gate, and an action.** The engine
  keeps the clock and its guarantees (the wall clock read every minute,
  the cron DST rules, one run at a time, a busy session's loop pending
  until the turn's end, a burst staggered, a pass re-checked before it
  fires, a failed delivery put back); the host keeps the store, the rules
  of who may do what, and the action.
- **The guarantees stay with whoever owns them.** The person's gate and
  loop standing against the model, and one model-set loop per session,
  are dund's rules on its store, not the engine's. The gateway's person
  approving a model's gate, and read-only watches running with none, are
  the hosts' too. Idle not firing on restart is dund's idle predicate.
  The engine cannot weaken what it never decides.
- **Stores stay as they were.** schedule.json, loops.json and
  `.runs/<key>/state.json` load unchanged: a store is a person's data,
  and a migration buys nothing the engine needs. An entry type embeds
  `trigger.Entry`, whose JSON is schedule.json's.
- **An instance per store, one type each** (generic), rather than one per
  host holding everything: a host's tests drive its own clock, and nothing
  in a host coordinates its loops with its watches.
- **The gateway takes dund's semantics where they differed**: a gate runs
  off the look (it blocked the tick), its limit is under half the
  interval too, a pass fires at the next look after the session is
  checked again, and its skips count since the loop last fired. dund
  takes the gateway's: a loop deferred for a turn fires at its end.
- **One runner**, `trigger.Shell`, for gates, watches, renders and
  done-when checks; it keeps a gate's stdout and stderr in one pipe, in
  order, and a render's apart.
- **Not here**: `/until` (a stop condition, replaced elsewhere by one
  budget); it would plug in as `Engine.Ended`, which the gateway's count
  already uses.

## A model's spend budget is the engine's, beside the plan budget (rescue review 2026-12-16)

(`/context config --budget`; `spendmeter/budget.go`, `cmd/dun/spend.go`
gateUsage, `harness/window.go` budgetRefusal. Rescued from aw4's clone,
commits 15a4663e and ae9f23cc.) Two budgets, two owners:

- **The plan budget** (docs/sessions.md "Budgets", `tasksvc.Budget`) is
  dund's, on a plan's session: at it the plan pauses and the person is
  asked (Add $X, Stop, Keep going once).
- **A model's budget** is the engine's, on one model, in any session,
  dund or not: a limit set per model in /context config and saved with
  the model's other context settings. It asks nothing. A cost that
  crosses it stops the run with the budget as the reason, said once per
  budget, and every turn checks it before its first request, so a stop
  missed between turns or on a turn's last round costs at most that round.
  Raising or clearing it lets the next turn run.

They stay apart because the plan budget's ask needs dund and a plan, and
a model's budget has to hold where neither is. Dollars are one currency
to both: the reported and the estimated USD count together.

## One plan package, no tasks; tracked steps (Carl 2026-12-17)

docs/notes/modes-plan-response.md, Carl's calls: "tasksvc folds into
plansvc. One package for both hosts, one vocabulary. dunctl task, /task
and the word 'task' as a kind go." And: "A step lifts out with `track:
<title>`." This replaces the package split of "Tasks: one package, two
hosts" above; its other points stand.

- **One package.** internal/tasksvc's code moved into internal/plansvc
  as it was (owners, the asks store, the queue and folder lock, budgets,
  xneeds, the owner's prompt and strategies, the host interfaces); its
  `Instructions` is `OwnerInstructions` beside plansvc's own. dund and the
  gateway import plansvc only.
- **No tasks.** `dunctl task create`, `/task new`, the TaskPlan generator,
  TaskSpec and the TaskHost interface (CreateTask, ListTasks,
  AnswerTask: no caller but tests) are gone. `plan spawn` covers a plan
  handed over whole; a step's `delegate: spawn` covers one step handed
  over (the step as a plan of its own, `DelegatedPlan`, whose root is the
  step). `delegate: task` still reads as `spawn`, so plan files out there
  keep working.
- **The ratchet is the root rule.** In a plan someone handed over, a
  done-when that names no command closes on the person's approval only at
  the plan's root, its goal step: the delegated step, or for a plan
  spawned whole the one step no other step needs (none when there are
  several: no one goal step). Deeper steps close on their owner's
  account. A session's own plan, nobody's handover, has none: the person
  is there, and holding every prose done-when for an ask would stop a
  plain session's plan for no one's benefit. New: a plan spawned whole
  now holds its root too (the task ratchet held only a task's step 1).
- **The wire and the state keep "task".** The plan-owner control's key,
  `PlanSpawnReq.task`, the engine's `owner.json` and the gateway's
  `owners.json` still say `task` (the Go field is Root): pinned engines
  and state written before talk to a new dund and gateway unchanged. The
  gateway's new owners are `owner-N` (old `task-N` still load), and
  `tasks.md` is `overview.md`, the old file removed when the new one is
  written.
- **A tracked step** is a step with `track: <title>` (40 runes, one
  line), or a delegated step under its title. It is listed on its own:
  `OpenPlan.Tracked` in plan_list and the gateway's listing, `tracked`
  rows on /plans, a "Tracked" block in overview.md. Each carries its
  title, status, whose move it is, its worker and its parent. The move is
  the overview's grouping, computed once on the host, not in each client:
  you (an ask, or blocked on the person, or blocked with no one named and
  no child: the desk's own reading), checking (a watch on it), someone
  (blocked by a name; waiting on another plan unless the step is
  delegated, where the owner is working it), scheduled (its worker idle
  with a message or loop scheduled into it), agent (the rest). Nesting is
  by needs inside a plan (the nearest tracked step that needs it) and by
  delegation across plans (an owner's top tracked steps under the step
  delegated to it), so the side bar can hang a tree under each session.
  The desk's "Tasks" heading is these; its view is a later step.
- **One listing.** dund's plan_list and the gateway's listing were two
  builds of the same rows; both are `plansvc.Listing` now. A host gives
  only what it alone knows through `ListingSource`: its sessions' plans
  with their owners' runs (`ListedPlans`), the asks still open on them
  (`ListedAsks`, the host dropping the stale ones first), and whether a
  session waits on a schedule (`ScheduledIdle`). The gateway's rows gain
  what dund's had (needs on other plans, a child's owner line, waiting
  on, plans with asks first).

## One ask: four kinds, one store, one answer path (Carl 2026-12-17)

The simplification pass (docs/modes-plan.md). dun had grown six ways to
ask the person something, each with its own store, card and route: a
tool's permission prompt, file-access approval, the outbox's approval,
plan `ask:` steps, clarify asks, and the plan budget's ask. (A watch has
no approval: it runs unconfined, docs/sessions.md "Watches and
artifacts"; a loop's gate is a permission prompt the gateway asks of its
own.) Now:

- **One object, four kinds** (three since `propose`: the outbox kind
  folded into approve, below). `proto.StepAsk`, of kind `choose` (options
  and the person's own words, or images), `approve` (a document, or an
  agent's request to allow), `clarify` (readings with whose call it is, or
  a plain question), `outbox`. The old six became these: `answer` is a
  choose of options, `choose` of images is a choose of images, `text` is a
  clarify with no readings, the budget ask is a choose, a permission or
  file-access prompt is an approve, a form an agent asks is a clarify.
  Each kind keeps what it did: the answer words and the owner's message
  are the same per variant (`plansvc.AnswerWords`, `AnswerCommands`).
- **It belongs to the session that asked** and is a card in that
  session's chat, as in the Asks and on the phone. One card component
  (`desk/src/plans/AskCard.tsx`) with the kind's content; one answer bar.
- **One answer path.** A kept ask (dund's or the gateway's store,
  `plansvc.Asks`: the same code on both hosts) is answered by
  `POST /plans/answer`, whichever surface sends it; the first answer
  takes it and the rest get 404. A live ask (an agent's request held open
  now: a permission, a form) is listed by the same route and answered by
  it with the request's result, through the gateway's one first-answer
  path (`fromDesk`), which withdraws it from every other desk.
- **Reject with an optional reason on every kind**, live ones included
  (a permission's reject option; a form's decline).
- **Discuss is the asking session's chat.** The fork-to-discuss path
  (dund's `plan_fork`, its working copy and revisions, the fork's
  confinement in `harness/askfork.go`, `dunctl plan answer`, the
  `plan_answer` peer op, `PlanAnswer.Dry`, the replay's fork point,
  `/plans/fork`) is removed. Its users were the desk's full view (Discuss,
  the phone's Chat tab and its first message), the Outbox's Discuss, and
  the fork session itself (`dunctl plan answer`, the confinement and the
  replay's fold); nothing else. Why: the owner's chat already is the
  conversation about the ask, and the fork was a second session to make,
  confine, keep in step and answer through. A revision is now the owner
  asking again, which replaces the ask on its step.
- **Migration.** A stored ask of the old words loads as its kind now
  (`proto.AskKind`, in `OpenAsks`, `Put` and `Engine`) and answers as it
  did; its fork fields are ignored; the files a fork left are not deleted
  (each was a session's folder). `--kind answer|text` and a plan's
  `kind:` still read.
- **Kept separate, and why.**
  - *Live asks are not stored.* The agent waits on the request in its
    turn; it dies with the process, so keeping it would list an ask
    nobody can answer. It is listed and answered like a kept one.
  - *The outbox's approvals and text revisions* stay in the gateway
    (`internal/outbox` Store): it is the publish gate's record (the item
    id, the approved text or version, used once), and the gate is where
    the calls are. The gate still checks the approved item's id and its
    text or version.
  - *Forms keep their renderer* (`forms/FormCard.tsx`) inside the one
    card: a form is an agent's schema, and its answer is the form's
    values.
  - *`dunctl ask` in the turn* still holds the turn (it is a live ask);
    a step's ask does not.

## Compatibility shims removed (Carl 2026-12-17)

The simplification pass: compatibility code kept for things that no longer
exist goes, unless a supported client or data on disk still uses it. The
evidence was Carl's stores, read without writing (`~/.dun`,
`~/.config/dun-acp`, `~/.config/dun-acp-beta`), the release tags (stable is
v0.24.x; v0.23.0 of 2026-12-12 the one before) and main's history. A shim
whose data or sender exists nowhere we can see, and that no tagged release
wrote, goes; one that a release wrote, or that an installed unit or a
person's habit on another machine may still send, stays with a dated
comment naming what lets it go.

Removed:

- **The legacy-session resume** (`harness/legacyresume.go`, `FromLegacy`,
  the meta's `lean` flag, the `profile` UI line and its TUI case, the rule
  that a moved session's children stay stopped). Every one of the 43 metas
  in `~/.dun/sessions` names its profile; none carries `from_legacy`. A
  meta with no profile (none, or from before 2026-12-09) resumes under
  `default` and gains the name, as a meta-less session already did.
  `TestLegacyHistory_WireEveryDialect` stays: it guards any history whose
  calls name tools gone since.
- **The "loop_ctl (legacy profile)" section** of `scheduling.md` (a tool
  listed while a loop existed, fed by a `loops` count command nothing sends
  now), and the stale comments that described that command. dund's firing
  bracket names `dunctl loop` itself.
- **"A save from before provenance"** for loop gates (`GateBy`) and loops
  (`SetBy`): it was comments only. Every check compares with `model`, and
  `~/.dun/dund/schedule.json` holds no entry.
- **`account_zdr`** (config field, `ProviderOp` op, `/setup-model`'s
  `accountZdr`): its name for one day on main (2026-12-15 to -16), in no
  tag; no config holds it and no client sends it. agentkit's
  `Client.AccountZDR` is a different field and stays.
- **`--ship`, `--pr`, `--no-ship`** (inert since 2026-10-27, kept "because
  an older TUI or dund passes them"): neither v0.24.0 nor main passes them,
  and no session in `~/.dun/dund/sessions.json` carries them. dund's
  allowed engine flags lose them too.
- **The tier names fast, work and think** (renamed 2026-12-01): every
  release since writes the new names and LoadConfigFile renamed old keys
  on load; no config, plan or session under `~/.dun` names one, and no
  environment sets `DUN_TIER_FAST` and the like. `--tier-fast`,
  `--tier-work` and `--tier-think` go with them.
- **The `trust-runs.json` import** (hosttrust): that store lived a few hours
  on main on 2026-12-16, in no tag; no such file exists on the machine.

Kept, with a dated comment:

- **The engine's rewrite of loop_ctl's words** (`harness/loop.go`
  `loopWording`): engines outlive dund's restart, so a new engine can run
  under a dund of an earlier build. It goes once no dund before 2026-12-17
  runs: the next stable release after it.
- **`--web-tui` and `--addr`** (refused, naming dun-acp; removed
  2026-12-12): a person's habit. Until the next stable release.
- **dund serve's `--http` and the flags removed on 2026-12-12**: a unit
  installed by an older dun may pass them, and a dund that refuses its
  unit's flags does not start. v0.23.0 still took them.
- **`MigrateSavedEffort`**: every release since 2026-12-01 runs it, so a
  supported dun's `effort.json` is numbers already; it goes with the next
  change to that file's form.

Kept, not a shim or still read:

- The top-level `model`/`provider` of `config.json` (`SourceOld`): Carl's
  config has them.
- `migrateLegacySessions` (path-keyed to id-keyed sessions) and memory's
  `migrateFrom`: they run whenever an unregistered workspace is
  registered, not once.
- `effort off` as `none`: a word a person types.
- The wire action `loop_ctl` in `SchedReq`: engine and dund of different
  builds speak it; renaming it would need the alias this pass removes.
- The `lean` prompt-file and env names (`oldPromptNames`) and the
  `lean`/legacy profile spellings: the one-profile branch's.
- "plan item N" comments: they cite measurements, and CLAUDE.md maps them
  to `git show cb0e5bd:plan/plan.md`.
- The built-in tool groups in `/mcp` (`harness/builtins.go`) named the
  legacy profile's tools (exec, file_*, agent, loop_ctl): dead in the
  default profile. Removed: only `dun:core` (bash, read, write, always on)
  remains, with no `builtins.json` switch; the other `dun:*` ids are
  unknown servers.

## A sub-agent is a hosted session (Carl 2026-12-17)

Carl: "every sub-agent is a full, chattable session; the only difference
from a top-level session is that a sub-agent cannot launch sub-agents. It
can still write a sub-plan." Then, asked "why a separate process?": the
child stays in its parent's engine and gains a session identity. And the
address: `dun#3.5@host` is session 3's sub-agent 5 on host.

- **Hosted, not spawned.** A sub-agent stays a harness in its parent's
  engine, on the parent's MCP servers, tree and LLM client. Under dund it
  is the session `<parent>.<n>`: its events go out on the parent's stdio
  tagged with its id (`cmd/dun/childhost.go`), dund keeps them in a log of
  its own and routes the commands for its id back through the parent's
  pipe (`internal/dund/hosted.go`). Measured on 2026-12-17 (this machine,
  one MCP server configured): a process per child is 0.34 to 1.5 s from
  spawn to ready and about 104 MB resident, 60 MB for the engine and 44 MB
  for its MCP server (each engine starts its own), against a harness in
  the parent's process, which starts no server. The io points that
  assumed one session = one engine pipe were few: event numbering and
  storage (readEvents hands a tagged event to the child's log), attach
  and reload (its log, and its transcript `<parent>.sub<n>.jsonl`, the
  file children always had), commands (send writes on the parent's pipe
  with the id; ensureRunning starts the parent), asks and approvals (its
  events and the answers carry its id), fork (a transcript copy, as for
  any session). None needed a second process.
- **Its life follows its session.** A stop reason in its sidecar: done,
  failed, stopped (the person or the parent; an interrupt), budget. The
  session ends, its sub-agents end, their transcripts stay. The session
  restarts (an upgrade, a crash, a resume): one with no stop reason (cut
  by the end) restarts under the same id from its own transcript and is
  told to go on, once. A stop is a decision: a stopped or budget-stopped
  one stays parked, and so does a failed one (it would fail again); a
  message to its session starts it again.
- **Its brief only** (fixed): the step's section, the plan's goal and the
  steps it needs by name, the plan's notes as `DUN_SUB_CONTEXT` says.
  Never its parent's memory or conversation: a memory with too much detail
  once poisoned sub-agents' tasks, so no note surfaces in a sub-agent's
  context by recall (it may still search the notes itself).
- **No sub-agents of its own.** Every spawn path refuses a sub-agent with
  the way on: a sub-plan, the steps of its own step's details, which it
  works itself. Its own plan file would be a second plan per session; the
  step's details are the part of its parent's plan it may already edit.
- **Budget.** `dunctl agent run --budget` stops a child at its reported
  spend. One meter per engine, so a child's spend is its parent's too and
  counts toward the parent's plan budget in dund, with nothing added.
- **One address.** `[<agent>#]<session>[.<sub>][@<host>]`
  (`proto.ParseAddress`): the agent defaults to dun, no host is this one,
  nesting stops at one level. It replaces stage 2b's planned
  `<dund>:<id>` (docs/multi-host.md), so a host and a sub-agent are named
  one way. The desk's `<owner>#N` from before is read as `<owner>.<N>`.
  The tracked listing's worker for a sub-agent's step is its session id;
  the `child` field is gone.
- **Without dund the in-process child stays as it was.** dun runs
  without dund (`plan spawn needs dund: this session runs without it`),
  and then there is nothing to keep a second session's log or route its
  commands: the child has no session of its own (a dun run outside dund,
  as `dun -p` in a shell). This is the only use of the old path kept; under dund every
  sub-agent is a session. An engine from before (adopted across a dund
  upgrade) says no `hosts_agents` in its ready and would read a command's
  session id as its own: dund refuses commands for its sub-agents until it
  moves to a new engine, and the desk's child view (`_dun/agent`) is what
  reaches them meanwhile.

## One way to change a plan: edit its file (Carl 2026-12-17)

The simplification pass. The watched plan file is the source of truth
(Carl: "It should be a watched file"), and three things changed it: the
file, the `dunctl plan` verbs and `/plan` slash forms, and the structure
server's doc_edit (which is the file). Two ways that do the same thing
drift: the verbs had checks the file did not (a start refused under
conduct, an ask's material checked before anything changed), the file had
forms the verbs did not (delegate, outbox, watch), and the person's
`/plan edit|drop` wrote the store past the ratchet altogether.

- **Removed, as edits the file expresses**: `dunctl plan add`, `start`,
  `close` (and its alias `done`), `block`, `drop`, `needs`, `reopen` and
  `ask`; the socket's `plan.check_command`, which only served close's
  stderr line; ctl's `Announce`, `Progress` and `WaitEnv`, which only
  close used; the person's `/plan edit` and `/plan drop` and the TUI's
  e, m, d keys that sent them (they answer that the plan is the file now;
  `t` tells the step's owner what to change).
- **Kept, as what an edit cannot do**: `plan show` (reading, beside the
  contents block), `import` (a whole plan from elsewhere, with
  `--replace`), `spawn` (starting an owner), `result`, `go` and
  `set-agent-max` (starting sub-agents, the running limit); `/plan tell`,
  `clear`, `unarchive`, `summary`, `spawn`.
- **What the verbs did beyond the edit moved into the file path**, so
  nothing is lost: under conduct a `[>]` on a todo step is refused
  (`EditOpts.NoStart` in `plansvc.CheckText`); a start the model writes is
  its own step (`startByModel`: a step dun gave goes back to todo); an
  ask's options, document and images are checked before the save is kept,
  a bad one refusing it (as the gateway already did); a close's check runs
  under the call that made the edit, so the call's end kills it, and its
  bound is `DUN_CHECK_TIMEOUT` (no per-close flag). Closes, drops and
  reopens still go through plansvc's `SetStatus` and `Reopen` (the root
  rule, the check's record, the child's release, the reopen's report).
- **Not moved**: `plan add --skills` refused a skill not in reach; the
  file warns of it in the Plan check and `agent run` refuses the step,
  which is where it matters. Skills, risks and files are kept as written
  (the verb tidied them).
- **Two guards widened for it.** A step a child works stays dun's, but
  the parent may now close it, drop it or send it back (`[ ]` with
  `reason:`) in the file, as the verbs let it: the verbs still make the
  move (the child released, or given the step again). A step that leaves
  `[!]` drops its blocked by, ready when and ask fields (`clearUnblocked`,
  as the verbs' unblock did), and the file is written from the plan.
- **Every message that named a removed verb names the file's form**
  (`[x] with account: on step N in $DUN_PLAN`), so the gateway's
  `FileWords` shrinks to the path and the read-only verbs; a model that
  runs a removed verb gets `dunctl plan --help`, which opens with the
  forms (`ctl.PlanFileNote`).

## One meaning of profile (Carl 2026-12-17)

(The simplification pass; docs/modes-plan.md "A profile, selected";
docs/sessions.md "Profiles".) "Profile" named four things: the harness
profile (only `default` left, with dead aliases), the sandbox
(agentkit's isolation profiles), a role's model ("model profiles") and
dun-acp's persistent browsers ("browser profiles"). It now names one: a
session's **work-style profile**, `vanilla` or `task-driver`, chosen at
start and fixed for the session (the prompt cache). A profile changes
only prompt sections, nudges and defaults; no profile disables a feature.

- **Work style** (`internal/workstyle`, harness/profiles.go). The harness
  slot holds `vanilla` (no section) and `task-driver` (a placeholder
  section until the modes plan fills it in). `default`, the old one
  profile, is vanilla, so every existing meta resumes as vanilla. The
  person's default is `profile` in config.json (below `--profile` and
  `DUN_PROFILE`); the desk's new-session flow offers the choice for any
  agent and keeps the last pick as the desk's default. For an agent other
  than dun, dun-acp applies it (acpgw/workstyle.go): the section goes
  first in the session's instructions, by the agent's system-prompt
  route, and after the built-in MCP server's instructions; the log
  header keeps it. dun applies its own: the ACP bridge passes
  `--profile`.
- **Renamed, mechanically, the old spellings kept as read-only aliases**
  (each with a one-line deprecation note in the code) so existing config
  and older desks still work:
  - isolation profile → **sandbox**: `internal/isoprofile` →
    `internal/sandbox`; `--sandbox` (`--profile <sandbox>` still read, on
    dun, dund, plan spawn and agent run); `_meta.dun.sandbox`
    and `sandboxApproval` (`profile`/`profileApproval` naming a sandbox
    still read); the ACP option `sandbox`/`_sandbox` (`profile` still
    taken); dund `switch_sandbox`; `/host/sandboxes` (`/host/profiles`
    still served); settings subjects `sandbox.minimum[.host]`,
    `sandbox.loosen.host` (the old minimums' `profile.minimum[.host]` are
    read when unset; a loosening's value still takes `profile` for
    `sandbox`; a confirmation is a one-use nonce, so the old loosen
    subject is not read). Which
    one a `profile` names is decided by its value: a sandbox ref (`open`
    … `paranoid`, `name@rev`, `none`) or a work-style name. agentkit's
    own names (`isolation.ProfileStamp` and the rest) are agentkit's.
  - model/role profile → **role model**: `ModelProfile` → `RoleModel`,
    `ProfileOf` → `RoleModelOf`, `RoleResolver.Profile` → `ModelOf`
    (harness/rolemodel.go). No wire or config key carried the word.
  - browser profile → **named browser** (the wire says `browser`):
    `/browser/browsers` (`/browser/profiles` still served), the tool
    `browser_list` (`browser_profiles` still answered, not listed), each
    tool's `browser` argument and a window's `browser` (`profile` still
    read), the ask kind `browser`, browser.json's `browser_default`
    (`profile_default` still read). On disk a named browser stays at
    `browser/profiles/<name>/profile.json`.
- **Dropped**: `lean` (the name), `--lean`, `DUN_LEAN`, `dun nudges
  --lean`/`--legacy`, the legacy-refusal spellings (now unknown names),
  and the `lean`/`default` names in the profile table ("Compatibility
  shims removed" above had already taken the legacy-session resume and
  `from_legacy`). Checked first, read-only: all 43 session metas under
  `~/.dun` said `profile: default`, none was legacy and none had
  `from_legacy` pending; `~/.config/dun-acp-beta` held no session metas
  and no `profile.*` settings subjects. The two meta-less session files
  with history there are ask forks from 2026-12-16 (modern tools); they
  resume as vanilla. `DUN_LEAN_PROMPT` and the `lean-prompt.md` names
  are the prompt file's old names, not a profile's, and stay. The
  `lean_migrated` marker in mcp.json is a migration's, not a profile
  alias, and stays.

## The outbox is a toggle, and its gate is in every host (Carl 2026-12-17)

(Superseded in part: the toggle stays, as a prompt rule only; the gate
went. See "propose: the approval is the protected step", below.)

(docs/modes-plan.md "What the harness enforces"; docs/sessions.md "The
outbox"; docs/dun-acp.md "Outbox"; aw4 i_1ma1egeqn3xy0v8dwv8mm9.) The
outbox covers only what is published as the person (Slack, email, PRs,
Confluence, comments): a real draft is linked, anything else is a
simulated draft with approve, reject with a reason, or discuss. It is not
a general irreversible-action gate.

- **A toggleable rules append, per person or session.** "Some people
  don't care." On: the outbox section is in the prompt (both hosts:
  `plansvc.OutboxSection`, out of the base strategies) and the publish
  gate refuses an unapproved publishing call. Off: neither, and calls
  pass (any `_outbox` stripped). The setting is a config key
  (`outbox` in config.json), a desk choice per session beside the
  profile (`_meta.dun.outbox`, the last pick the desk's default), and
  `--outbox`/`DUN_OUTBOX` for dun. It is fixed at start, as the profile
  is, so the prompt keeps its cache, and it combines with either
  profile.
- **Default off, but on for a person who already used it.** A new install
  is off. With no config key, the gateway turns it on when its record
  (`<home>/outbox.json`) holds an approval or a revision
  (`outbox.Default`): the migration is in code, never a write to the
  person's config. Read-only check on 2026-12-17: `~/.config/dun-acp-beta`
  (and `~/.config/dun-acp`) had no `outbox.json`, no outbox marks in any
  mcp entry, and dund's `plan-asks.json` held no outbox asks; so Carl's
  default resolves to off until he sets `outbox: true` or picks it.
- **One package, every host.** `internal/outbox` holds the rules, the
  record and the gate; the gateway runs it on mcpx calls and, through a
  gated proxy, on inline servers; dun's engine runs it on its own MCP
  dispatch and `dunctl mcp call`. The engine cannot reach the gateway's
  record, so the approval travels with the answer
  (`PlanAnswerCtl.Outbox`) and the engine keeps its own copy, one publish
  per approval. Trust: a process running as the person can write to
  dund's socket, as it can reach the services themselves; the gate
  stops an agent publishing on its own, not one bent on going around it.
- **A nudge, never a refusal, for a name no rule knows.** A tool the rules
  and the server's marks do not name, whose name reads as publishing,
  goes on with one line in its result. Refusing on a guess would block
  real work; the marks are how the person makes the guess a rule.
- **Still ungated:** an ACP agent's own MCP servers (its own config): they
  never pass the gateway. Its outbox items say so.

## One budget: turns, wall time and cost, per plan and per session (Carl 2026-12-17)

(docs/modes-plan.md "What the harness enforces"; docs/sessions.md
"Budgets"; `internal/budget`, `harness/sessionbudget.go`.) It replaces
`until plan turns N` as the way to bound a run and folds in the per-model
spend budget ("A model's spend budget is the engine's", above). One type,
`budget.Limits{Turns, Wall, Cost}`, at both scopes; one command,
`/budget turns 20 time 45m cost $2`; one spawn form, `--budget "turns 40
time 2h cost $3"` (a bare amount is still the cost).

- **Each limit stops through the path that already stopped and
  reported**, so each keeps what it did. Turns: the cap of an `/until`
  run (its stop and reason, its sidecar). Time: the deadline (its
  warnings, its stop notice, its refusals). Cost: the spend meter's gate
  (said once per budget, re-armed by a new one) and the turn refusal
  before the first request; the meter is seeded from the ledger on a
  resume, as before.
- **The old commands are aliases of the same limits**, not second
  budgets: `/until … turns N` is the budget's turns (`/budget turns`
  changes it), `/limits deadline` and `--deadline` its time, `/context
  config --budget` the cost of a session that sets none (still saved
  per model). A plan's `--budget $X` is its cost, dund's pause and ask
  unchanged.
- **A plan's turns and time go to its owner**: turns as its run's cap
  (`plan turns N`), time as its `--deadline` (dund now allows the flag).
  The owner's session keeps its deadline as a time (`<session>.budget.json`),
  so dund starting it again with the same flag does not restart the clock.
- **A sub-agent's comes from its spawn** (`dunctl agent run --budget "time
  20m cost $1"`) and counts toward its parent's: its spend is the parent
  session's spend, so its plan's; its time is the sooner of its own and
  the parent's left less 10%. It has no turns budget (it runs until its
  step is done; a turns budget there is refused with that reason).

Changed or not kept:

- **The cost counts the session's whole spend in USD, not one model's.**
  The per-model budget counted only that model's spend; the session's cost
  counts every model's, its sub-agents' and side calls' too. That is what
  "the session's budget" means, and a cheap side model no longer runs
  unbudgeted beside the main one.
- **The cost is USD only.** The per-model budget could name another
  currency; the gateway's costs are USD (reported or estimated), so the
  one budget is in USD, and a cost in another currency does not count.
- **A turns budget bounds runs, not the person.** The person's own
  message is not refused for turns: turns cap a run dun drives itself.
  The cost still refuses every turn, as the per-model budget did.
- **A deadline is the session's from its first start.** `--deadline` on a
  resumed session no longer restarts the clock: the kept time wins
  (`/budget time` or `/limits deadline` sets a new one; `default` goes
  back to the flag's, counted from that start).
- The gateway's owners for agents other than dun take only the cost from
  a full `--budget`: their run's turns and time are the gateway's own
  (`acpgw/tasks.go`), not yet the one budget's.

## Transcript checks: a cheap judge, cases kept locally (2026-12-17)

(docs/modes-plan.md "Checking"; docs/transcripts.md; `internal/transcheck`,
`cmd/dun/transcriptscmd.go`.) `dun transcripts check` asks a cheap model,
per compact window of a few turns, which of task-driver's eight principles
a turn broke; each flagged turn is a case file, and `dun transcripts
replay` feeds a case to the session's model under today's prompt. These
replace the persona simulations of round 7 (docs/notes/modes-*.md) as the
test of the principles: real turns, not imagined ones.

- **The judge is a side call, `transcripts`, on `low` by default.** It
  goes through the tier and role resolver every side call uses, so
  `side_calls.transcripts` moves it and a tier with no model is the
  session's; the client is the engine's tier client (address, key, data
  policy). No provider of its own: a transcript goes nowhere dun does not
  already send the session.
- **Windows, not whole sessions.** At most 4 turns and 6000 runes, each
  entry cut (a result to 200 runes): a cheap model's window always holds
  one, the verdict names a turn, and a long session costs in proportion.
  The turn before is context only, so a breach of "the latest steer wins"
  can be seen at a window's edge. One verdict per window (the clearest
  breach): a window with two is found again once the first is fixed.
- **A verdict is a small JSON object, checked.** A principle outside 1-8 or
  a turn outside the window is an error in the report, never a case: a
  judge that invents turns must not make tests.
- **Finished task-driver sessions by default.** The principles are
  task-driver's; a vanilla session never had them in its prompt. A session
  dund still runs is not finished. Both are flags, never silent.
- **The cost guard is before and during.** The estimate (tokens at the
  price list dun's Claude estimates use, else an assumed $1/$5 per Mtok,
  said so) is printed before any call, and a run over `--max-cost`
  (default $0.50) is refused; during the run the spend meter, tied to the
  machine's ledger, is read before each window. Measured: about 4.2k
  tokens in and 0.6k out a session, $0.007 at $1/$5.
- **Cases hold transcript text, so they stay local:** owner-only under
  `$DUN_HOME/transcript-cases`, never written into a repository, and the
  help says so. A case worth a permanent test is rewritten by hand.
- **The replay runs the principles' text, not the harness.** The model gets
  a short preamble and task-driver's section, no tools (it writes calls as
  lines), and the judge is asked about the replayed turn alone. It tests
  what a principle's rewording changes; dun's whole prompt and its nudges
  are not replayed (they need the engine, and a stub-free replay of them
  is an e2e run, not a check).

## A hard gate is opt-in and asks for a passkey or a code (Carl 2026-12-17)

dun ships no hard gate on publishing: the outbox is a prompt rule, and
`propose`'s approval is the protected step (only the person can give it).
Someone who wants a hard gate on a tool, publishing or anything else, opts
in, and the gated call then carries proof from the person as an argument:

- **A passkey assertion**, the strong form. The challenge is derived from
  the call (the tool and a hash of its arguments), so an assertion covers
  that one call and nothing else, and a replay fails on the counter (the
  same compare-and-swap the system log's passkeys use).
- **An authenticator code** (TOTP), the fallback where the device has no
  passkey. A code cannot be bound to the arguments, so it is single use:
  marked used on first check, refused again in its window.

The person gives the proof on the desk or through the ACP client when the
call is shown; the agent passes it along but never holds a secret that
outlives the call. Nothing is gated unless configured, so there is no new
prompt on ordinary writes. It reuses the host system's passkeys and
authenticator (docs/dun-acp.md, the system log) rather than a second
enrolment.

The gate cannot be a script beside the agent, and hiding its code is not
the point; three things must be out of the agent's reach:

- **The verifier's secret.** A passkey's private key never leaves the
  person's device: the gate keeps only the public key and its counter, so
  reading the gate gives nothing. A TOTP seed must stay secret on the
  machine, which is why the code is the weaker form.
- **The gate's integrity.** The agent must not be able to edit the gate,
  add its own key to the trust store or reset a counter.
- **The credential behind the tool.** An agent that can read the gated
  service's token can call the service directly and the gate never runs.

**The shape: a CLI exposed as an MCP tool by dun-acp, with protected
argument patterns layered over it** (Carl 2026-12-17). The gateway runs the
CLI (`gh`, `git push`, a cloud CLI) with credentials only it holds, and
matches each call's argv against patterns: a call matching a protected
pattern carries the proof; the rest run as they are. The agent's own copy
of the CLI, without the credential, can do nothing that needs one.

- Patterns match the parsed argv, never a command string: the gateway
  execs argv directly, with no shell, so `;`, `&&` and quoting cannot
  slip a second command past a pattern.
- The CLI runs with a config and environment the gateway controls (no
  agent-written aliases, config files or `PATH` entries), since a CLI
  alias is another way around a pattern.
- A passkey's challenge covers the argv and stdin. File arguments a
  protected call reads (`--body-file`) are hashed into it too, or the
  pattern refuses them.
- An argv no pattern names is gated by default: a list of what to protect
  always misses something, so the person lists what passes freely.
- **It holds only in a sandbox** that keeps the gateway's home and the
  CLI's credentials out of the session (agentkit's `balanced` or stricter,
  or a separate OS user). With no sandbox the agent is the gateway's
  user and can take the token. A gated tool sets its sandbox minimum the
  way systems and hosts do, and the gateway refuses the gate, saying why,
  in a session below it rather than claiming a gate it cannot hold.

## propose: the approval is the protected step (Carl 2026-12-17)

(docs/modes-plan.md "What the harness enforces"; docs/plan-format.md
"Proposals".) Carl: "propose an artifact for a use", and then: no hard
publish gate. The outbox item, its ask kind, its plan fields, the publish
gate (`internal/outbox` Gate and Store, the engine's dispatch check, the
gated `/gx/mcp/<id>` proxy, the `_outbox` argument, the publish-like-name
nudge) all went. What stays:

- **One generic tool.** `propose(artifacts, use, why)` (`dunctl propose`;
  the built-in server's `propose` for an ACP agent) asks the person to
  approve one or more artifacts, a link at its version or a text, for a
  use. It knows nothing of publishing. The outbox is a prompt rule on when
  to use it.
- **Its step, its ask.** The proposal is a step dun writes on the
  session's plan, `[!]` blocked by you, kept by the host as an approve ask
  with the artifacts; a plan with no steps gets the goal "Proposals". The
  answer closes the step: done when approved, dropped when rejected.
- **The approval cannot be made from inside a session.** The host keeps
  the person's answer (dund's `plan-asks.json` `decided`, the gateway's
  own store for its sessions) and tells the proposing session only its
  status, binding the artifacts as proposed: a link's version (a short
  sha of 7 or more matches by prefix), a text's hash (line ends and
  trailing space aside). A file edit cannot make, change, close or answer
  a proposal's step (`plansvc` `proposalGuard`, for the agent's edits and
  the person's file edits both: the answer is the desk's). A sub-agent
  cannot propose. No engine has a peer op to answer. dund refuses an
  answer to a proposal from a client whose process, or an ancestor, has a
  session's control in its environment (SO_PEERCRED's pid, `/proc`).
- **The message is not the record.** The approved message comes through
  the session's inbox and could be imitated by a peer's message or a
  tool's output, so the rule says to check `--status` before use; only the
  status says approved.
- **What it does not stop.** A process of the agent's that leaves its
  session's environment and parents (a double fork, `env -i`) can reach
  dund's socket as the same user; the gateway's HTTP token is a file the
  same user can read. Both are the same user's reach, which a sandbox
  narrows; a hard gate for them is the opt-in one above.
- **No plan migration.** There is none in dun; the old `outbox:` field is
  not read.

## Branches: dev, vN.x release branches, RC tags (Carl 2026-12-17)

Carl 2026-12-17: "responsible sdlc". It supersedes the 2026-11-09 rule
("pick a system and keep it": main the development line, no dev, a release
a tag on main, a patch branch `release/vX.Y` cut from a tag when needed).
The procedure with the exact commands is the release skill
(`.claude/skills/release/SKILL.md`, sections 0 and 5).

- **`dev` is the development line.** Builders, aw4 and the lead's merges
  land there; nothing is merged to main by hand. ci.yml tests every push
  to dev, and a dev that passes is ~~the beta~~ the unstable channel's
  newest (superseded by "Three channels: unstable, beta, release" below;
  it followed main until now). `make test-changed`'s BASE is
  origin/dev.
- **A release is cut as the branch `vX.Y.x`** from origin/dev when one is
  due (`make rc-branch VERSION=vX.Y`, `tools/rc-branch.sh`). Release
  candidates `vX.Y.Z-rc.N` are tagged there (`make tag`,
  `tools/tag-release.sh`, which refuses a tag off its `vX.Y.x`, on a commit
  not pushed there, or on one ci.yml has not passed).
- **An rc is an installable prerelease, never seen by a release client.**
  release.yml drafts it as a GitHub prerelease; `make release` publishes it
  `--prerelease --latest=false`. Release clients read
  `releases/latest/download/dun-manifest.json` (`release.ManifestURL`),
  and GitHub's releases/latest never names a prerelease, so an rc cannot
  reach them; the client code (internal/update) needs no channel for it.
  (Since "Three channels" below, the beta channel follows the rcs.)
  It is signed like a release (its manifest says "dun vX.Y.Z-rc.N
  manifest"), so someone who installs it from its tag's URL gets a
  checked build; such a build updates to the final, which is newer
  (semver: v0.26.0-rc.2 < v0.26.0), and never back to an older release.
- **Hardening fixes go on `vX.Y.x`** and are merged back into dev right
  away; a fix after an rc means a new rc (`-rc.N+1`).
- **The final `vX.Y.Z` is tagged on the commit of the rc that held up**,
  on `vX.Y.x`: `make tag` refuses a final whose commit carries no
  `vX.Y.Z-rc.N`, so what is released is the tested commit (release.yml
  builds it again with the final version stamped; the code is the same).
  Then `make tag` fast-forwards main to it (`git push origin SHA:main`,
  no force; it refuses before tagging if main is not an ancestor): **main
  is the latest release**, nothing else.
- **A patch to a past release** goes on its `vX.Y.x`, rc first, tagged
  `vX.Y.Z+1`, and is merged back into dev. When it is not the newest
  final (v0.25.1 after v0.26.0), main stays where it is and `make release`
  does not mark it latest, so releases/latest stays on the newest line.
- **v0.25.0 was the last release cut from main** (its tag is at 58f12751;
  dev was created at that commit).
- The self-hosted runner's guard (`/var/lib/gh-runner/guard.sh`) must admit
  pushes to dev and `v*.x`, not only main: ci.yml runs every push there.

## A watch follows the outcome (Carl 2026-12-17)

(docs/plan-format.md "Watches and artifacts", "Tracked steps".) Carl
tracks some twenty external things as tracked steps, many with a `watch:`
and a hosted owner (`delegate: spawn`), and a watch must change as the
thing's state is learned: a PR is superseded by another. Carl's call: the
step names the OUTCOME; the watch is only the current way of checking it.

- **Same outcome, new thing** (rebased, split, reopened): the owner
  retargets the watch, notes it in the step's body and goes on; a one-line
  FYI to the person, no ask.
- **The replacement changes the outcome** (another approach, scope or
  owner): an ask, the step blocked by you, with the choice: track the new
  one, or stop.
- **Abandoned, no successor**: the step is dropped with an account.

It is a prompt rule, twice: task-driver's ninth principle
(internal/workstyle), and a sentence of the strategies every plan owner
hears (plansvc.Strategies), so a vanilla agent using watches has it too.

What dun adds is visibility, not a gate:

- **The history is kept beside the plan, not in it.** plansvc.Live sees
  each save; a change of a step's watch command (not every: or on change:,
  which do not change what is watched) is appended to
  `.runs/step-<id>/retargets.json` in the session directory, the last 10,
  with the step body's last paragraph as the note (the rule asks for that
  note; dun does not parse it). One place for both hosts, as the runs are.
  After a restart, the last good run's command stands for the one before;
  the same change seen twice is kept once.
- **The listing says it.** A tracked step's row carries its `watch` and
  its latest `retargeted` (only while that is the watch now); the desk
  shows "retargeted from <old command, cut>" quietly under the row.
- **A delegated step's title follows its owner.** The owner may rename its
  own root but cannot edit the delegating plan (owners never write their
  parent's plan), so the row would still say "PR 212". The listing, where
  both plans are known (NestTracked, which both hosts run, and the
  gateway again over the merge), takes the owner's root title when it
  differs from the delegated step's, and keeps the old one as `was`.
  Rejected: letting the owner edit the parent's step, or a notice that
  asks the parent to rename it (a turn spent on bookkeeping).

## Asks and proposals are one list (Carl 2026-12-17)

An ask ("I can't proceed without input or a decision") and a proposal
("I have these things and I'm going to do this with them: approve, or
discuss") are one category: things a session cannot finish without the
person. The desk had two side-bar sections, "Asks" ("Waiting on you · N")
and "Proposals" ("To approve · N"), each opening its own view, and a
third, "Waiting on you", for the sessions a question waits on. Now there
is one section, "Waiting on you", with one count (the asks, a proposal
once among them, and the waiting sessions no ask accounts for, as the
badge counts), and one view: the oldest waiting first, both kinds mixed,
each row naming its kind as a verb ("<session> asks: …", "<session>
proposes: …") and opening its own card. A quiet filter shows only one
kind, off by default; `store.openProposals` opens the view with it on.
Empty, the section is its heading alone (it was its heading and a 0;
since "What opens: the signal of the thing in focus", 2026-12-20, no
section shows a 0), and the view has no sentence
(Carl: '"Nothing waits on you" is dumb, very llm-ese'). Rejected: keeping
Proposals as its own section (two places to look for one kind of thing).

## Three channels: unstable, beta, release (Carl 2026-12-17)

Carl 2026-12-17: three update channels matching the branch model (dev →
vX.Y.x rc tags → final tags). It supersedes "a dev that passes is the
beta" (Branches, above) and the two-channel switch of the same day. The
design is docs/relay.md "Channels"; the code internal/update/channels.go.

- **unstable** is every dev that passes CI: what "beta" named until now,
  renamed everywhere (tag `unstable`, `dun-unstable-manifest.json`,
  `"channel": "unstable"`, versions `vX.Y.Z-dev.N.g<sha>`, stamp
  `main.channel=unstable`, ci.yml's `unstable` job). Unsigned, for
  UNSTABLE_TARGETS only.
- **beta** is the newest rc tag, a full signed release build on every
  platform. Clients need a fixed URL, so sign-release.sh also uploads the
  signed manifest to the rolling prerelease tagged `beta-channel` (not
  `beta`: that tag is the old dev builds', still read by v0.26 clients)
  when it publishes an rc, and when it publishes a final newer than every
  rc: the beta offers max(latest rc, latest final), so it never lags the
  release. It is verified exactly as a release (minisign, the trusted
  comment, sha256 and size): same trust as release.
- **release** (Carl said "prod"; the name stays `release` in code,
  config and the desk) is unchanged.
- **No downgrade within a channel; a switch installs the channel's
  newest.** The rule is by kind of build (`update.Publishes`), not by
  pairs of channels: a build the channel does not publish is replaced
  whatever its version. So beta → release installs the newest final even
  when older than the rc, as unstable → release did, and beta → unstable
  installs the newest dev build (since the dev suffix below, never one
  below the newest tag).
- **Why semver's order is enough.** dev < rc < final for one X.Y.Z, and
  the old `-beta.N` < `-dev.N` ("beta" < "dev", in v0.25's comparePre as
  in this one), so the first new build is newer than every old one of the
  same version.
- **Each channel has its own replay record** (`rc_version`,
  `unstable_version` beside `version`): a signed rc manifest stays valid
  for ever, as a release's does, and no channel may raise another's
  floor. The release client also refuses an rc's or a dev build's version
  at the release URL.
- **One release of migration.** An update.json "beta" without
  `"channels": 3` is from before and means unstable; its owner rewrites it
  on first read, dun-acp never rewrites a release dun's (that dun may be
  older and know no "unstable"). The old manifest is read when the new one
  is missing (404). dun-acp speaks an old dun's words when it switches it
  (unstable is its "beta"; beta is refused until it is updated), by
  version (`ThreeChannelsSince`, v0.27.0: the first release cut from a dev
  with this).
- **Nobody is stranded: the old tag keeps getting the dev builds** for the
  transition (the coordinator for Carl, 2026-12-17: his Mac, his Linux
  desktop and the staging box all followed the old beta on v0.25/v0.26
  code). CI uploads each build's archives to the tag `beta` too, with a
  `dun-beta-manifest.json` naming them there, its version said
  `vX.Y.Z-beta.N` (the old ParseBeta takes only beta versions; checked
  against v0.26's code). The binary inside is the `-dev.N` one, which
  sorts above every `-beta.N` of its X.Y.Z, so the old client installs it
  once and the new binary follows the unstable tag. An old update unit
  (`--channel beta --restart …`) keeps working: on a home marked
  `from_old_beta` (the migration sets it, any channel choice clears it),
  `dun-acp update --channel beta` with no terminal follows unstable. All
  of it goes after v0.27.0 has been out a while.
- **An rc build follows beta by default** (`update.BuildChannel`): who
  installs an rc wants the rcs.
- **Carl 2026-12-17: dev = the newest tag plus a dev suffix.** The
  newest tag (by semver, among origin's vX.Y.Z and vX.Y.Z-rc.N) an rc →
  `vX.Y.Z-rc.N.dev.RUN.g<sha7>`; a final → `vX.Y.(Z+1)-dev.RUN.g<sha7>`;
  a just-cut vX.Y.x above every tag → `vX.Y.0-dev.RUN.g<sha7>` (below
  its rc.1, accepted). It replaces "dev carries the newest release line"
  (ff494120: `v0.26.0-dev.N`, which sorted below v0.26.0-rc.1, so a dev
  build after an rc looked older than it). RUN precedes g<sha> so the
  run decides; ci.yml fails the build unless the version sorts above
  every tag (tools/unstable-version-check.sh). `-rc.N.dev.M` is unstable,
  not an rc (`update.IsUnstable`, `update.IsRC`). The old beta tag gets
  `vX.Y.Z-beta.RUN` of the same X.Y.Z, so every old `-beta.N` client
  still moves; v0.26.0-rc.1 on its old "beta" cannot (no `-beta` of
  v0.26.0 is above rc.1, and one of v0.26.1 would become every migrated
  client's unstable replay floor): it moves on by release (docs/relay.md
  "From two channels to three").


## Asks are briefings, made by a sub-agent (Carl 2026-12-17)

Supersedes the narrow-choice ask as the main agent's tool (docs/asks.md).
Carl: Waiting on you "overloads me with a bunch of disparate decisions that
have narrow options and a lack of context"; what he wants is "an agent who
is presenting me something with tldr; pros/cons/risks recommendations,
relevant links and files and I can discuss with it, refine it redirect it,
ask for more context." And: the ask stops the session until the person
deals with it, so the main agent must not make it; it goes through a plan
item and a sub-agent, which does the research and compiles the context
first. The same for proposals.

- An ask is a plan step (`[!] … ask:`, `delegate: spawn`) owned by a
  sub-agent; the main agent goes on with what needs no answer.
- The owner researches, then briefs: tl;dr, options with pros/cons/risks,
  a recommendation, links and files. checkAsk refuses less, and refuses a
  many-item multiple choice (one item: "here is what I would do with each").
- Opening the item is a chat with the owner; it closes the step when it
  judges the matter resolved; a proposal's approval stays the person's act.
- Waiting on you: a list in the menu bar; clicking is a queue (the next
  prepared item, Next/Later), what blocks most first.
- Stale: the owner is the step, not the process; a stopped owner is woken,
  an ended one is replaced by the step's parent, from the transcript and
  briefing.

## A session with no plan asks directly, briefed (2026-12-17)

Under "Asks are briefings, made by a sub-agent": the root refusal applies
to a session with a plan only. A planless session is a conversation with
the person in it; its question stops a turn they are watching, and there
is no work behind it to keep going. Making it an ask step would mean a
plan made to hold one question and a session spawned to ask it. So it
asks with `dunctl ask` as before, and the briefing rules apply the same.
The desk hands an ended owner's ask to its parent at the person's click,
not dund on its own: whether the question still matters is their call.
docs/asks.md "As built".

## The desk's six sections (Carl 2026-12-17)

Waiting on you (asks, proposals), Watches (periodic or scripted checks, a
script's result, optionally interpreted by the owner), Background (every
active agent and running command, long tool calls included), Scheduled,
Artifacts (everything produced), References (everything linkable). Every
item has an owner, can be pinned and navigated to; background commands and
calls are viewable in a window and terminable (Carl: "I want background bash
to be able to be viewable in a window and terminatable, this also includes
things like long running toolcalls"). docs/desk-sections.md.

## Stop has two layers (Carl 2026-12-17)

"Stop should have two layers: when you stop a session or a subagent in
desk, offer to just stop the agent, or all downstream tasks (count them,
subagents, and background tasks)." Stop alone ends the turn and hands a
running command off as a background job, so work the person meant to end
ran on under sub-agents and jobs. docs/dun-acp.md "Stop all".

- **Ask only when it matters.** With nothing downstream, Stop just stops:
  a question every time would teach the person to click through it. The
  gateway counts (from /background's data, every call), so the question
  names what Stop all would end: "2 sub-agents, 3 commands and 1 tool
  call".
- **Inline, not a dialog**; Stop agent left, Stop all right (primary
  right), Stop agent focused: the conservative one is what Enter or a
  stray click takes, and Stop all says what it ends. The keyboard's
  ⌘↵ / Ctrl+↵ keeps the old single stop.
- **The turn first, then children first.** Stopping the turn first stops
  the model starting anything new; a sub-agent's own sub-agents end
  before it, and a session's sub-agents before its own commands, so
  nothing outlives what started it and nothing restarts behind the stop.
  Commands are killed after the interrupt, so one it just handed off is
  killed too, not left as a job.
- **Through the engine, never by pid.** The desk and the gateway send one
  request; the bridge and the engine (harness `StopAll`) end what they
  own, and a task owner is paused and let go by the gateway that runs it.
  Partial failures are said in the session's line, not swallowed.
- **A sub-agent stopped is kept**: stopped by the person, its harness and
  conversation kept, as an interrupt leaves it; a message starts it again.

## Tests need no prebuilt fixtures: the test binary is the binary (Carl 2026-12-18)

aw4's landing trial runs a plain `go test` in a fresh worktree, where
tmp/testfixtures (tools/testfixtures' build of this tree's dun) never
existed: 32 dun landings were refused with "no test fixture dun" (aw4
i_1ma1jd5610g3b3jj15d9h4). Carl: no prebuilt fixture tree, and "why MUST
it be a separate binary? … bash/binary path can be mocked unless you
carry crazy amounts of state requirements." None of these did. The rule of
2026-12-11 holds: no go build, no go tool in a test (tools/testlint).

- **A test that runs dun runs its own test binary as dun.** cmd/dun's
  TestMain runs `main()` when DUN_TEST_MAIN=1, with a fresh
  flag.CommandLine (go test's -test.* flags are on the default one, and
  would reach dun's parsing and its --help). testDun is a two-line script
  that execs the test binary with the variable (as the cross-build test's
  nextProtoDun already did); what dun starts of itself (dund's engines, a
  re-exec through os.Executable) inherits it. The test binary is every line
  of this tree's dun; what it lacks is the -X stamps, which a plain go
  build lacks too. The adoption test's new build is a copy of the test
  binary, the variable in dund's environment (the old release ignores it).
  The poly-lsp tmux check, which drives a real dund of this tree, moved
  from internal/handtest into cmd/dun for this; handtest keeps the driver.
- **dunctl is any test binary that bash runs by that name.** dunctl moved
  into internal/ctlmain (cmd/dun calls it). internal/harness's TestMain
  runs it when argv0 is dunctl, so binDir's dunctl link to os.Executable
  is the client, with nothing built; it needs only what bash's environment
  carries (DUN_CTL, DUN_SESSION, the token). The container tests' alpine
  (musl) cannot run a cgo test binary: they skip, naming
  `CGO_ENABLED=0 go test`, which runs them.
- **The tagged releases are fetched by the test, into the user's cache.**
  The pinned real releases (internal/testfixture/releases.json, the old
  side of the adoption, cross-build and release-install tests) are not a
  build: testfixture.Release fetches one on demand the first time on a
  machine, into `${XDG_CACHE_HOME:-~/.cache}/dun/releases/<version>/`
  (read at package init, before a TestMain moves HOME), verified as before
  (the signed manifest against the release key, every file against the
  pins' sha256 and size). A flock per release serializes packages and
  worktrees, and every file is renamed into place. A cached release touches
  no network; DUN_TEST_OFFLINE=1 with a release not cached skips the test,
  naming what is missing. This replaces "Releases are downloaded once,
  pinned and verified, by make" and "A test never downloads" above.
- **Gone:** tools/testfixtures, DUN_TEST_FIXTURES, make test-fixtures and
  its wiring in make test, test-build, test-pinned, test-changed and
  test-pkg. A plain `go test ./...` in a fresh clone is the whole suite.
- **Times** (docs/notes/test-times.md "No fixtures", load 50-58): the five
  packages that ran fixtures, 18.8 s of fixture build then 92 s before; 91 s
  after, the release cache empty (the downloads inside it). `go test ./...`
  110.6 s after a fixture build before; 89.1 s from a fresh clone after.

## The relay tunnel runs on agentkit/securelink (Carl 2026-12-12)

Carl approved moving `internal/tunnel`'s handshake, transport and
resumable session onto agentkit's `securelink` ("go"). One implementation
of the channel serves dun's relay tunnel and agentkit's isolation links,
and agentkit's review of it found four defects in the tunnel's own
session code (aw4 i_1m9q69nxy75j9jefkgsxg7, docs/relay.md "The tunnel"):
a replayed msg1 detached a live session, replayed hellos filled the
session table, Detach set no Linger, and OnData could run out of order
across a reconnect.

- **The wire does not change.** Prologue `dun-tunnel-v1`, the same
  suite, frames and resume JSON. `internal/tunnel/vectors_test.go` checks
  securelink against `desk/src/relay/vectors.json`, and
  `flynn_test.go` runs the old flynn handshake against securelink both
  ways and resumes sessions across the two. flynn/noise stays a
  test-only dependency for that and for `internal/pairing`'s vector
  generator.
- **dun keeps** the stream mux, `tunnel.Client` and `tunnel.Server` (thin
  over `ResumeClient` and `ResumeServer`), so hostlink and the desk are
  unchanged.
- **Every attach starts with an ack frame**, on both sides, the desk
  included: it is what proves a resuming transport to a host that still
  holds a half-open old one.
- **`ServeAs` refuses another member inside the handshake**, as before:
  `ResumeServer.ServeWith(ctx, c, securelink.OnlyKey(want))` adds a
  per-connection check to the server's Verifier, so another key gets
  nothing back and no session.
- **securelink's Session.Close is abortive**; only its `Stream`'s Close
  flushes, and dun's mux does not use that. Nothing in dun closes a
  tunnel session expecting a flush (a removal or a shutdown ends it).
- **The host-agent link (dun-agent) uses a plain `Transport`**, not a
  `Session`: its drops must be seen (securelink's package doc).
- **Landed 2026-12-18** (wip/tunnel-securelink rebased onto dev): on the
  agentkit dun already pins (v0.53.0, which has `ServeWith` and
  `OnlyKey`), with no `replace`. dev's tunnel changes since are kept:
  `DefaultLinger` (15 min) is the ResumeServer's Linger when the Server
  sets none, `HandshakeTimeout` is a const, and the package exports no
  error vars (statelint: callers use `securelink.ErrClosed` and
  `ErrProtocol`). The resend bound is securelink's `MaxUnacked` (a const;
  the per-Session knob dev added for its test is gone, and
  `TestUnackedBound` fills the real bound).

## The dund relay is internal/dundrelay, apart from dun-acp's relay (2026-12-18)

aw4 recorded a dund-to-dund relay (the "Relay (planned)" bridge of
docs/multi-host.md; decisions "Relay: a seam only" above) as landed on
2026-12-11, but its commits never reached origin (aw4
i_1m9b9ehyx657zwh5fg1jx3; branch aw4-clone-unlanded). They put it in
`internal/relay` and its design in a new docs/relay.md, both of which
dun-acp's relay (mailboxes, pairing, invites, users) has since taken.

- **Its own package**, `internal/dundrelay`, and its own section,
  docs/multi-host.md "Relay". The two relays share nothing but the word:
  dun-acp's carries the desk's tunnels to hosts; this one carries sealed
  dund links with the hub's fwd.* framing.
- **Metrics named `dund_relay_*`**, apart from dun-acp's `dun_relay_*`.
- **The relay is a library until something runs it**: no `dun relay`
  command yet.
- **Not salvaged:** the doc-parsing test (TestRelayPhase1Docs) and its
  twin in the relay test, which failed when a heading moved; and the
  TOTP hand-off over a dund link (b5c7f59e), a seam no dund uses: dund
  holds no TOTP secret, and the hand-off docs/relay.md's Phase 2 asks for
  is between dun-acp hosts of a system, which link through dun-acp's
  relay, not dundpeer.

## Bridges follow a dun update (Carl 2026-12-18)

Carl updated dun (`dun update --channel unstable`, to
v0.26.0-rc.2.dev.519) for a fix to the ACP bridge, and the session stayed
broken: `dun update` replaced the file and dund moved its engines to the
new build, but the `dun acp` the gateway had started for the session was
a process of the old file, and Restart engine restarts the engine only.
Only restarting dun-acp moved it. A fix looked shipped while the session
ran old code.

- **The gateway moves its dun sessions' processes to the install.** It
  compares each process with its agent's install as the detection last
  verified it: the file's real path, size, mtime and inode (`rowFile`,
  taken when the process started) and the version its initialize said.
  An older one's session is reloaded in a new process from the install
  (session/load: dund's session goes on; the desk is told, "dun was
  updated: the session moved to dun …") and pinned to it. This reverses
  "Running sessions keep running" for dun only: a dun bridge is a client
  of dund, whose engines have already moved, so the old process keeps
  nothing worth keeping. Another agent's process is its whole agent, and
  is never moved; agents.json's shared process is not either.
- **Never a running turn.** A session in a turn, also one whose turn
  waits on the person's question, moves when the turn ends
  (`reloadAfterTurn`): the question stays open and answerable on the
  bridge that asked it. Moving it mid-question would end the desk's turn
  (the prompt is the old process's), though dund would keep the question.
- **A session asleep is not touched.** Its log keeps its pin, and its next
  wake is the pin's (the desk asks, as before): only the gateway's own
  move re-pins.
- **When it looks.** After every detection (the desk's `/agents` and
  `/updates` notice a changed file once it kept still; a desk-started
  update and the managed dun's install re-detect), every 30 s while a dun
  session's process runs (`bridgeWatchEvery`), and on the desk's Restart
  (`POST /agents/follow {"id"}`). **`dun update` does not tell the
  gateway**: the watcher sees it. dun knows nothing of gateways, and a
  stat every 30 s is cheaper than an IPC both sides would have to keep.
- **The desk says it, quietly.** The host window's dun row: "running dun
  …dev.487; dun …dev.519 is installed · Restart", while any of its
  sessions' processes is older (`/agents`' `bridges`). Restart is the move
  now; one in a turn still waits for its end.

## dund applies config.json edits (Carl 2026-12-18)

Asked "Does dun reload when its config.json is edited?": no, an engine
read it once at start (cmd/dun/main.go's LoadConfig before the flags).
Carl chose: **dund watches the file and restarts idle engines when it
changes; a busy one restarts once it goes idle.** Detail:
sessions-and-dund.md "Config edits".

- **dund, not the engine, watches.** An engine resolves its config into
  flags, clients, tiers and prompts at start; re-reading in place would
  touch every one of them. dund already restarts an engine on its
  conversation without losing anything (restart_engine, `moveEngine`), and
  knows when it is idle (turn_state, jobs, agents): the reload is that
  restart, at that moment.
- **Watched: config.json and global-model.json for all, a workspace's
  committed dun.json and .dun/dun.json for its engines.** dun.local.json,
  the project state files and mcp.json are dun's own writes, applied by
  the engine as it makes them; watching them would restart an engine
  after its own `/mcp add`.
- **A change is a different parse** (the JSON re-encoded), looked at
  500 ms after a burst's last event: a save is several writes, a touch is
  none.
- **A question the engine keeps is carried across it** ("Open asks are
  carried across a restart", below): the stop suspends it, the new engine
  asks it again with the same id, and the desk keeps the form it has. One
  that cannot be carried (a mount question, an older engine's) waits for
  its answer.
- **A file that does not parse restarts nothing and drops the waiting
  marks**: an engine started on it would read a zero config (no model).
  Said in dund's log and to each session (`config_reload {error}`).
- **An engine nothing needs is stopped, not restarted**, as an adopted
  engine's move is (2026-12-17, "So many idle"): its next start reads the
  new file.
- **The person sees two lines at most**: "config changed · restarts when
  idle" while it waits ("· restarts after your answer" while a question
  that cannot be carried holds it), "Restarted on the config change."
  after.
- **Off:** `DUN_NO_CONFIG_RELOAD=1` for dund, or `no_config_reload` in
  config.json.

## A shared provider's URL and key are never written from the desk (2026-12-18)

aw4 i_1ma295y530x62wyc0afmm5 asked whether `/edit-model` may save a URL
or key onto a provider found by `Named()`, a shared `<host>:<provider>`
one included, while `/setup-model` by name refuses both.

- **Refused, both routes, however it is found.** A peer provider
  (`dunconfig.ProviderPeer`) holds no URL or key of its own: both are this
  host's share listener and its local token, resolved on every read, and
  the owner's key never comes here. `/edit-model` refuses a URL or key
  for it whether the provider is named or found by its URL (the
  listener's); `/setup-model` with a URL that is a peer provider's is
  refused too, naming it and saying to set it up by name. Saved as a
  plain provider it would stop being a peer one and keep the listener's
  token as a key. Its model is still the edit's: that is this host's
  choice.
- **Shared is the kind, not the name.** A colon in a name is not checked:
  only `PeerProvider` makes a peer entry, and the kind is what reads
  resolve on.
- **The owner's own provider is edited, and the desk says who else it
  reaches.** A provider this host shares out is this host's, with this
  host's key; the other hosts call it through the share. A new URL or key
  there is what they use too, so the edit form says "Shared with mac: a
  new URL or key here is what mac uses too." rather than refusing.

## config.json holds settings, not state (Carl 2026-12-18)

"If config.json stores state — that's a bug." config.json (and
global-model.json, a workspace's dun.json and .dun/dun.json) is what the
person chose. What dun records about what happened lives in dun's state:
`$DUN_HOME/state.json` (`dunconfig.State`, internal/dunconfig/state.go),
or a state file of its own (effort.json, update.json, the ledgers). Since
dund restarts idle engines when config.json's parse changes
("dund applies config.json edits"), a state write there would also
restart every idle session for nothing.

An edit through dun's own UI (/login, /model, the desk's model forms,
/upgrade off|on) is the person's edit: it stays in config.json, and the
reload applying it to idle sessions is correct.

The audit, every writer of these files (`SaveConfig`; `SaveGlobalModel`
has no caller outside tests; nothing in dun writes a workspace's dun.json
or .dun/dun.json):

| field | writer | kind | lives |
|---|---|---|---|
| url, key, model, provider, providers[] (name, kind, url, key) | ApplyProviderOp login/logout/use/rename (/login, /logout, /model on every client); `dun --setup` (tui/setup.go); the desk's /setup-model and /edit-model (acpgw/dunmodel.go); PUT /shares/use (dundcli/share.go) | setting | config.json |
| url, key, model, provider **copied from global-model.json** (adoptGlobalModel on load) | any SaveConfig of a config that ran under the global model | **state (a value read, not chosen)** | not saved: `unadopt` drops them (and ProviderList's stand-in for them) unless the person picked a model since (facets.main) |
| providers[].blessed, blessed_models, gateway; blessed_agents | ApplyProviderOp bless/unbless/gateway; the desk's forms | setting | config.json |
| facets, tiers, default_tier | ApplyProviderOp use/reset/effort (/model, /config, the roles window) | setting | config.json |
| retry_budget, turn_retry_budget, retry_5xx_attempts | /retry (cmd/dun/engine.go, retrycmd.go) | setting | config.json; **now only the knob the person set** is written (the client's others may be a flag's or DUN_RETRY_BUDGET's) |
| loops | /context config loops (loopscmd.go) | setting | config.json; **now only the knob set** (the running mode may be DUN_LOOP_DETECT's) |
| spend_budget_usd | /usage spend budget | setting | config.json |
| spend_known {usd, at} | /usage spend reconcile | **state** (a reading of the Console at a time, true for its month: a record, not a choice) | **state.json**; moved out of config.json on load |
| nudges | dun nudges set/reset (nudgescmd.go) | setting | config.json (`Bad` is never written) |
| no_updates | /upgrade off\|on (relswitch.Updates) | setting | config.json |
| vision_model, vision_provider, reasoning, side_calls, profile, outbox, title_for_user, no_config_reload, providers[].reasoning/effort_off/fold_user_into_tool_result/title_for_user | the person, by hand (no dun writer) | setting | config.json |
| legacy tier names, a legacy facets.main.effort word | canonTiers / canonMainEffort on load, saved only with a person's save | setting (the same choice, spelled as now) | config.json |
| peer providers' url, key | resolvePeers on load | derived | never saved (unresolvePeers, as before) |
| update bookkeeping (last check, pending) | internal/update | state | update.json, as before |
| /effort level; its `scale` marker | SetEffort; ZeroOffNotice / MigrateSavedEffort | setting; the marker is state | effort.json, as before (not config.json) |

- **The move.** `LoadConfigFile` runs `migrateState` first: a
  `StateKeys` key found in config.json is written to state.json (a value
  state.json has already is newer and kept), then config.json is
  rewritten once, atomically, with only that member cut out: the rest of
  the file is byte for byte as it was (spacing, key order, keys dun does
  not know), and its mode is kept. The cut is checked to parse to the
  same members less the moved; a file written meanwhile is left for the
  next load. A config with no state key is never written by a load.
- **The move restarts nothing.** dund's config watch compares config.json's
  parse less `StateKeys` (`dunconfig.SettingsJSON`), so whichever process
  loads first, the rewrite is no settings change. A setting saved through
  SaveConfig still is.
- A new state field goes in `State`, never `DunConfig`; one that was in
  config.json is added to `StateKeys` so the move and the watch know it.

## Plan steps are unitary; scope grows through the DAG (Carl 2026-12-18)

Carl: "main agents sometimes OVERLOAD a single subagent instead of building a dag - plan items should be simple and unitary - adjustments are meant for refining and redirecting, however, expanding scope should be implemented via Plan DAG."

What the prompts now say (plansvc.Strategies, which every plan owner gets, both as the built-in server's instructions and in the system prompt; harness systemChild):

- A step is one result that one owner can finish and check alone. A step that holds several results is split into steps joined by needs: before it is delegated, so independent parts run in parallel.
- A message to a running owner only refines or redirects that owner's own step. More work, or wider work, becomes new steps in the plan. It is never piled onto an owner's step or sent to the owner as more work.
- A sub-agent does only its step. Work it finds beyond the step goes in its report as proposed steps, and the parent turns those into steps.

Only the prompt carries this. Nothing in the harness refuses a large step, because deciding what is "one result" takes judgement.

## Idle-time pushes are off (Carl 2026-12-18)

Carl's words:
- "I would disable wait idle for now. We used it a while ago to propose future prompts (not necessary), and to push undone plans (not necessary either, as we can go to a plan item now, and push it with a subagent)"
- "There are plenty of cases where the main agent should be idle, and we go and push subplan agents independently"
- "Disable all of them unless there is a still valid use case"

What is off by default now:

- **The settle wake** (settle.go, nudge `settle`). It started a turn of its own 2 minutes after the person's turn whenever plan work was open, and a blocked step counted as open, so a main agent waiting on an ask was woken. `dun nudges set settle on`, or `--settle-delay`, brings it back.
- **The turn-end plan list** (idlecheck.go `idlePlanPush`). It sent a main agent that was ending its turn back to the plan's open steps.
- **Next-message suggestions** (`--no-suggest` now defaults to true). The ACP bridge already passed it.

Already off: plan auto-advance (`plan-advance`) and conduct mode (`conduct`, which is opt-in).

What stays on, each of them an event or the absence of a person:

- **Wakes on news:**
  - a sub-agent's report waking its parent;
  - a `watch:` whose output changed;
  - a `needs:` step in another plan becoming done;
  - a scheduled prompt;
  - a job that finished;
  - a heartbeat the agent asked to be escalated.
- **Turns that were cut:**
  - the resume of a turn a restart cut (`[automatic]`);
  - the re-ask of a kept question.
- **Turn-end checks that are not pushes:**
  - the `--non-interactive` requirement check, where no person reads the result (measured on TB2.1);
  - the correction of a tool call written as text.

## A running sub-agent is one window, reached from everywhere (Carl 2026-12-18)

Carl (aw4 i_1ma5evt8p6629dr4ph7eev): "I cannot see it in background tasks,
and I cannot see it from the main spawn session, and I cannot see it from
the plan -- I see a name like child 2 under the tasks of a session -- but I
cannot navigate to it."

- **One window: the sub-agent's own session** (`<parent>.<n>`, "A
  sub-agent is a hosted session"). Background's row, the side bar's tree,
  a plan step whose owner is `child N` (PlansWin stepOpens, through
  store.openAgent) and a tool window's maker link (store.openMaker) all
  open the session key host|agent|`<parent>.<n>`, so they land in the same
  window. The tool window's link opened the old child view
  (agents/ChildTile.tsx, the `_dun/agent` view) until now: a second,
  different window for the same sub-agent. The child view stays only for
  an engine from before hosted sub-agents (docs/dun-acp.md "A sub-agent's
  chat"); nothing opens it now.
- **Back to the parent**: a sub-agent's session window says "sub-agent of
  <parent>", the tool window's maker link (tools/maker.tsx) reused.
- **In Background while it works, not while its parent runs.** dund lists
  a hosted sub-agent's row as `running` as long as its parent's engine
  runs, whatever the sub-agent does; Background took that, so a finished
  sub-agent stayed listed until the parent's engine stopped. It lists one
  now only while busy or asking (its row's state, from the agent's).
- **Named by its step.** A plan step's brief starts "Work step N of your
  parent's plan:" (harness agents.go brief), which named every step's
  sub-agent alike. dund's row title (hosted.go hostedTitle) is the step's
  title for such a brief, the brief's first line for any other; the desk
  names the row as it names a session: the folder, then three words.

## An open question is busy for restarts (Carl 2026-12-18; superseded)

Superseded the same day by "Open asks are carried across a restart": a
proposal days old pinned its session's config and build.

Carl: "I'm seeing it interact badly with some things -- cancelling
requests and stuff. It seems like wait idle interrupts asks?" The
restart-when-idle of a config edit (dund's config watch) took an engine
whose turn waited only on the person's question as idle when the question
was replayable (ask_user, dunctl ask): the engine was stopped, the new one
asked it again with the same ask id. Through the gateway the desk saw the
form it was answering replaced by a second one ("Question 2") and that one
withdrawn as the first one's answer went in; an answer that arrived
between the stop and the new engine's ask had no question to go to. So:

- **An open question to the person is busy**, as a turn is, for the
  restarts nobody asked for: dund's config reload (`configIdle`: any ask,
  mount or file-access question; a proposal not yet answered) and the
  gateway's move of a session to a new dun build (`follow`: any request
  the gateway holds for the session, the agent's permission or form, or
  its own proposal or loop gate). Neither restarts the session; it
  restarts once the question is answered and the turn is over.
- **The wait says what it waits on**: `config_reload {waiting, asking}`;
  the desk's line is "config changed · restarts after your answer".
- **Unchanged:** a dund upgrade's own path (its stop keeps a replayable
  question, the next dund's engine asks it again), and the restarts the
  person asks for (restart_engine, stop_engine, a model or sandbox
  switch), which suspend a replayable question as before. An adopted
  engine's move at idle (checkStale) already counted a question as busy.
- A proposal or a loop gate can stay open for days; the session keeps its
  old config or build until it is answered. That is the rule: the person's
  open question is not taken from them by a background restart.

## Asks and proposals render off the chat (Carl 2026-12-18)

Superseded 2026-12-30: "An ask is a card in the chat that asked" below.
Kept: the card in the chat is light, a closed ask one quiet line.

Carl: "asks and proposals CLOUD the originating session, they should
render in the asks and proposals view and the chat view should have a link
to the waiting on you proposals that filter for that chat (or their
subagents) -- something like a chip + count". He approved the mockup
(screens "Proposed" and "The link opens Waiting on you, filtered").

- **No ask or proposal card in a chat.** Its kept asks and proposals, its
  sub-agents' items and the person's open question (ask_user, dunctl ask)
  are in Waiting on you only. The chat keeps one quiet line where each was
  made ("Asked you: … · open", "Sub-agent 2 proposed: … · open"), "open"
  the queue at it; the line stays with how it ended. The originator's
  "N asks from your plans" (and its cards on the phone) went with them: the
  link counts those too.
- **One link in the window's bar**: a dot and "N waiting on you", the
  session's own items and those of every sub-agent below it (`<id>.<n>`,
  any depth, the dund id of the plan it holds too) and of the sessions its
  plans spawned; hidden at 0. It opens Waiting on you filtered to them.
- **The queue filtered** (`{ queue, of }`): its header names the chat,
  "and its sub-agents", with "Show all N"; Next and Later walk only those;
  "Back to the chat" and "open the chat" lead back.
- **What stays in the chat**: a tool's permission
  (session/request_permission for a tool call), a form the turn needs typed
  into (/login's fields, a key: never asked as text, so never in the
  queue's composer either) and dun's file-access question: each is about the
  turn in front of the person, answered in a click, and the file access is
  a permission in a form's clothes. Told apart by the form's schema
  (forms/form.ts `isPersonAsk`: dun's `answer` field, not the allow scopes,
  no secret field), so no change in what dun sends.
- **An ask that holds the turn goes too**: the queue's item is the live
  request's own form, answered through `/plans/answer`; the gateway answers
  the turn and withdraws the chat's copy.

## The ownership chain: one hop, and each hop decides (Carl 2026-12-18)

Carl: "We need some sort of ownership chain to notify the parent of the resolution". Then: "a->b->c (c done, b gets notified and b determines if it is also done or needs to change)".

The rule lives in docs/asks.md, "The ownership chain".

- A finished item, or a finished child, is told to its direct parent only.
- The parent decides whether its own step is done or needs to change. dund never closes a parent's step for it. This rules out the alternative I had proposed, where dund closed an owner's step with the recorded decision when the owner did not.
- What dund guarantees is delivery. The person's resolution is recorded on the item, and the next living link in the chain is told.

## An ask is a blocker node; the blocking call is its sugar (Carl 2026-12-18)

Carl: "in the DAG world, a proposal or question tends to be a blocker for the current item … it would pause the subagent chat, and then wait for the resolution of the item"; then: "Which works well with the existing plan system where plan items are owned by subagents."

The model is now docs/asks.md, "An ask is a blocker node".

- A question or a proposal is a `[!]` node, `blocked by: you`, that the waiting item `needs:`.
- `ask_user`, `dunctl ask` and `propose` are sugar for adding that node and pausing the caller until it resolves.
- Discussion is a turn of the paused agent, and leaves the node open.
- The resolution goes one hop, to the item's owner.

Consequences:

- **Restarts:** the reimport work, and the open-question hold before it, become the way the sugar survives a restart. The edge itself needs nothing.
- **Discussion:** the separate discussion sub-agent per item (branch `discuss-subagent`) is not needed for an owned item, since the owner is the discussion.
- **Main agents:** the special case for a main agent becomes "the node goes under its current item".

## Open asks are carried across a restart (Carl 2026-12-18)

Supersedes "An open question is busy for restarts". Holding a restart on
an open question meant a proposal or a loop gate days old pinned its
session's config and build. Carl: "open proposals and toolcalls should be
reimported and the model should not continue, and continues when the
virtual toolcall resume finishes". So a restart nobody asked for (dund's
config reload, the gateway's move of a session to a new dun build) goes
ahead with asks open, and they are carried across it:

- **A question the engine keeps** (ask_user, dunctl ask, a file tool's
  file-access question: replayable, `<session>.pending.json`) does not
  hold a config reload. The stop suspends it (done `suspended`: the turn
  is not over); the new engine dispatches the call again and asks the
  same question with the same ask id, with no model request: the "virtual
  tool call". The turn continues only with its answer.
- **The desk sees one question throughout.** The form or permission
  request it has stays open across the restart (the bridge keeps it: the
  re-ask with the same id is held). An answer lands once as the call's
  result whenever it is given: before the stop (the old engine takes it),
  while the engine stops (dund holds it for the next engine,
  `heldAnswers`, and the next engine's question takes it), or after the
  re-ask. One given between the old engine's stop and the new one's ask
  is not raised again: the bridge sent it (`answeredAsk`), and the new
  engine takes it from its input when it asks.
- **The model does not run in between**: no settle (the bridge's
  `suspended`), no `[automatic]` message, no turn.
- **Proposals and loop gates are the gateway's** (and dund's kept ask):
  the engine's restart and the bridge's move leave them and their
  requests as they are, same ids, and they hold neither.
- **What still holds a restart**, because it cannot be carried: a mount
  question, a question of an engine that keeps none (an older build),
  work running (a turn's model call or tool call, jobs, sub-agents), and
  for the gateway's move a turn the desk's prompt is in (its
  session/prompt is the old bridge's) or the agent's own request (a
  permission or form) open on the old bridge, which dies with it.
- **Unchanged:** a dund upgrade's own path, and the restarts the person
  asks for (restart_engine, stop_engine, a model or sandbox switch).
- A proposal's request raised twice (a sync between a client's answer
  and its taking: aw4 i_1ma5gwcyy8pzrxa22wt3em) is fixed on the way: the
  syncs run one at a time, and a proposal being answered is not raised.


## A discussion is a sub-agent per item, started by the asking engine (Carl 2026-12-18)

Carl: "the discussion of the proposal/ask should be a new subagent under
the originating session. I have a STACK of proposals from a main agent,
and want to have micro discussions with each proposal individually."
(docs/asks.md "One discussion per item".)

- **The originating engine spawns it, not the gateway.** The desk asks
  the session's own engine (`_dun/discuss` → control `discuss` →
  harness `Discuss`), which starts a sub-agent through the same gate as
  any (`spawnGated`, `spawnAgentFor`): a hosted session `<parent>.<n>`
  on the parent's model, client, MCP servers, tree, sandbox and limits
  (agents.max, the held bound, the budget). A session the gateway or dund
  started beside it would be a second top-level session with its own
  engine and settings, not a sub-agent of that session, and would hear
  the answer by another path. The cost: only an agent that offers it
  (dun's bridge) has discussions; another agent's item is its own chat,
  as before.
- **Keyed by the step, in the child's record.** One discussion per item,
  found by its step (a proposal is one step, made once); the sidecar's
  `discuss` keeps it across a restart. A discussion is not its step's
  worker: it has no `step`, so its end does not close the proposal and
  the conductor never counts it.
- **Quiet until the answer.** A discussion's runs report nothing to its
  parent; the person is its audience. Its report goes once, when the
  person answered the item (`PlanAnswered`, from dund's answer path),
  and it is then dismissed.
- **Revise by asking the parent.** Sub-agents still cannot propose. A
  discussion's `dunctl propose` is its revision, checked as a proposal is
  and sent to the parent as a notice with the command; the parent
  proposes. No new way to make, change or answer a proposal: the
  approval stays the person's act on the card, unchanged (propose.go,
  "propose: the approval is the protected step").
- **No queue for it.** With no slot for a sub-agent, Discuss says so and
  starts nothing: a queued start would tell the parent (`[agents] the
  queued … started`), which is the main chat.

## The main agent's ask and propose make the node, not a refusal (Carl 2026-12-18)

Carl: "the ask/propose shouldn't require a cycle, it should JUST make the
plan item for the main agent session", "the agent doesn't start until the
user interacts with it", "One of the predefined choices or a custom
answer, skip subagent inference. discussion, start the agent". The spec is
docs/asks.md "The main chat never blocks itself", and the "As built"
note there describes what was built.

- **The call writes the node from its own fields.** In a planned session
  there used to be a refusal with a form to copy. That cost a round trip,
  and the model could get the form wrong. In a planless session the call
  used to block the turn. Now the call writes the `[!]` step, dund keeps
  it, and the call returns its id. The checks on the call (checkAsk,
  CheckBrief, a proposal's Check) are the same as before.
- **The answer closes the node.** A node made by a call is the question
  itself, not work. If the answer only unblocked it (`[ ] todo`), the
  plan's advance or the conductor would treat it as a step to work, and
  that would start an agent nobody asked for. So the answer closes it:
  done, or dropped when the person rejects it. The steps that `needs:` it
  are then ready. The record carries `node`, derived from the step's done
  when (`plansvc.CallNode`), so a re-ask from the file keeps it.
- **Nothing interprets the person's answer.** A choice is the choice. The
  person's own words reach the agent as they wrote them. Approve stays the
  person's act through dund's answer path. Text in an artifact or a
  discussion message approves nothing.
- **Kept as before:**
  - Without dund, the ask is still asked in the turn. With no dund, no one
    keeps a node, and refusing the ask would leave the agent with nothing
    to do.
  - An ask step's owner still asks the person itself. It is a sub-agent
    whose own turn is the one that waits.
  - A sub-agent's ask still goes to its parent.
- **`--multi` is refused at the root.** A plan step takes one answer, so
  a multi-choice question has no form as a step. It is a malformed call,
  refused the way checkAsk refuses one, and the refusal says how to ask it
  as one choice.
- **The gateway's propose returns JSON only.** It adds `step` to
  `{id, status}`, so a client that reads the result as JSON still can.
  dunctl's answer adds the "Added as step N" line.


## The plan sheet shows its sub-agents; the side bar's dot says they work (Carl 2026-12-18)

Carl: "the composer plan button has a bad sheet that gets chopped off --
and since all subagents are implemented via plan nodes, fixing the plan
sheet (and show the working agents, and be able to click on the plan
items to nav to the agent window would be fantastic), in the sidebar, we
have a spinner that says that the main agent is working, inside that
spinner, we could have a pulsing dot to show that subagents are working
-- when the subagents are stuck on a prompt, dot turns blue (other
working agents cause blue pulse)".

- **A composer panel fits in what shows of its tile.** It opened upward
  from its icon with a height bound by the viewport alone, while the tile
  clips what is outside it: in a short tile the plan sheet lost its head
  and first steps, with nothing to scroll to them. On opening (and on a
  resize) a panel measures its room, from its bottom to the top of the
  screen cut by every parent that clips, less a gap, and the width that
  shows; CSS bounds it by them (`--room`, `--roomw`), it scrolls inside,
  and it moves inside the tile's sides (Composer.tsx popRoom). The phone's
  sheet is the same panel, edge to edge.
- **A step a sub-agent owns says so, and is its window's link.** dun acp
  names the owner in the entry's `_meta.dun` (`child`, and the node's own
  `title`; an older dun acp's text "(child N: …)" is read too). The sheet
  shows the title, then "sub-agent N", and "working" or "waiting on you"
  with the dot below; a click opens the sub-agent's own session
  `<parent>.<N>` through store.openAgent, the window Background and its
  parent's link open. A step no sub-agent owns is not a link. The state
  is not the text's (the engine's agents event knows no asking): it is
  dund's row, as Background reads it (GET /background, the sub-agent rows
  listed while busy or asking), with the rows of what that sub-agent
  started. No read of its own but one as the sheet opens.
- **The side bar's status icon has a dot while sub-agents work.** A main
  session that only waits on its sub-agents read as idle (a plain ring).
  While any sub-agent under it, at any depth (a row's parent, and the id
  `<parent>.<n>` itself, as an idle one in the middle is not listed),
  works or waits, a dot sits inside its icon, the spinner's or the
  ring's: amber pulsing while they work, blue while one waits on the
  person, pulsing blue when others still work; none when nothing under it
  does. It takes the place of the icon's own mark (the clock, the check,
  the ×), but not of !: the session's own question is the person's first.
  The pulse stops under reduced motion. The blue is `--ask`, the desk's
  one blue (the projects' branch): the palette had no blue for waiting
  (`--wait` is amber); Carl, on seeing it: "Blue: seems good." Same data as the sheet; the window bar does not
  show it (it does not draw the status icon with the dot).

## Session reviews: instant close, two background reviews, approve to submit (Carl 2026-12-18)

Carl's words are quoted in docs/dun-acp.md "The session review", under "Being replaced". The new design:

- **Close is instant.** The review no longer opens a session window: that delayed the close, took a while to set up, and put the review in the desk.
- **Two reviews run in the background,** each a non-interactive engine. Each can read only the closed session's folder and its transcript, and every ask or access request it makes is denied.
- **The harness review** covers friction in dun itself. What it finds is filed in dun's aw4, without project details.
- **The project review** covers friction in the project and its configuration for dun. Its changes are applied on a branch, or filed in the project's tracker.
- **Each review produces one proposal in Waiting on you.** Approving it submits the review.

Why split them: one review mixed the two. In the review of "Visible tasks", it offered an AGENTS.md workaround for a dun bug (`dunctl plan show` and `$DUN_PLAN` disagree, i_1ma631mh), when the fix belongs in dun.

**As built (2026-12-18).** docs/dun-acp.md "The session review" has it.

- **The review's engine is the gateway's own client of the agent, not a session.** No desk attaches, so nothing it asks can reach the person: the gateway answers every request itself. Reads are served by the client's `fs/read_text_file`, bounded to the folder and the transcript; a permission gets its reject option, a form is declined, and anything else is refused. It gets no MCP servers, so it has no way to ask, propose or file. This works the same for any ACP agent.
- **dun is bounded by its own machinery as well.** A dun agent starts at the secure sandbox (or the host's stricter minimum) with no outbox and with no exec (`--no-exec`). Its own allow-list (`/file`) makes its tree read only and opens the transcript. Its file tools read on their own, not through the client, which is why this is needed. Exec is off rather than read only because dun's exec does not run in a box yet, so no sandbox mode can make the tree read only to it. A review needs only to read, so it loses nothing by having no exec. A dun that does not confirm the read-only tree is not reviewed. Another agent's own tools are bounded only by what it asks permission for, and every such ask is refused.
- **The approval is a structured answer on the one answer path.** It is `/plans/answer` with item numbers. The review's text is data and never an answer. Filing runs only after that answer, by a command template from config.json. The template is a setting, not code, so Carl's box files in aw4. It has no default. A default that filed in dun's GitHub issues would publish every user's items, unasked, in a public repo. Unset, an approved item is recorded in the harness log and on its proposal, and no command runs.
- **Project items are applied by a session the person can see**, on a branch of its own, after approval. Only the review itself is hidden.
- **The window path was removed** once the background path's tests held, rather than kept behind a setting. A setting would keep a second review path to maintain, with nothing left that needs it.

## Harness review items go through Report a bug, and only significant friction is proposed (Carl 2026-12-18)

Carl, on where approved harness-review items go: "if we wire this up to the report issue and only include the harness problems if there is significant friction." And: "Then after the review, we can offer the user to review and submit the friction report."

This replaces the harness half of "Session reviews: instant close, two background reviews, approve to submit": its config.json command template (`session_review.harness_tracker`) is removed. docs/dun-acp.md "The session review" has it as built.

- **The harness review's approval is Report a bug.** Its primary is "Report to <label>", the label from `/debug/info`. It opens the Report a bug form, prefilled with the friction report of the items ticked: each item with its cost and whether it recurs. The person reads it, edits it if they like, and sends it with the form's own button. The report goes to the server that served the desk, through the same `bugreport.Handler` as every report (same scrub, redaction, rate limits). Only then does the desk answer the proposal, with the report's ref. That ref is kept on the items and in the harness log. Cancel sends nothing. With no tracker the proposal says "Bug reports are not set up here" and offers Copy.
- **Why the form, not a post on approve:** Carl's second word. The person sees what leaves, in the form they already know, and can change it. Every tracker detail stays behind the one interface (`bugreport.Sink`), so the gateway needs no command template, and an operator who has set up bug reports has set up this too.
- **One report a review, not one an item:** one issue to triage per session reads better in aw4 than several near-duplicates. It also keeps a review well inside the form's 10 reports an hour. It is a bug when one item is a dun defect, else a feature request. The person can switch it.
- **The gateway can refuse, but cannot send.** A harness approval without a report ref is a 400, and the gateway runs nothing. So the approval is still only the person's answer, and nothing goes before it.
- **Significant only.** An item must be a dun defect, friction that cost roughly 10+ tool calls or several minutes, or friction the harness log already holds. The instructions ask the review to give each item's kind, cost and recurrence. The gateway checks what it can: the kind, the numbers in the cost (10 calls, 5 minutes), and the title against the log. Anything less is one `minor` line in the harness log and no proposal, so if the same finding comes back, it is proposed then.
- **One path:** the old setting is not kept as a fallback. A config that still sets it is ignored, with one log line.

## Your asks are dund's record, moved by the agent, closed by the person (Carl 2026-12-18)

docs/asks.md "Your questions and requests: the other direction" is the
design; this is why the build is the way it is.

- **dund keeps them, in a state file of its own** (`your-asks.json`), not
  in a session's plan or transcript: the list is across sessions and
  outlives them (the journal), and config is settings only. The project's
  default done when is a setting (`asks.done_when` in dun.json).
- **Recorded live by the main agent, one call per message.** An
  interpreter pass afterwards was cheaper but lags and reads the person's
  words a second time. The call batches every item of a message, and the
  quote is checked against the person's recent messages, so the item
  shows words they wrote, not the model's paraphrase.
- **The person's acts have no agent path.** Accept, drop and reopen are
  operations a client sends dund; the agent's set refuses those states and
  archived items, and a client run from inside a session is refused them,
  as a proposal's answer is. Words in a resolution change nothing.
- **Done is evidence, not say-so.** A request's done when is checked where
  it can be (its steps' done whens, a command in it, run by the engine as
  a step's check is) and otherwise needs evidence named; dund refuses a
  done with none.
- **Discuss waits.** The one-discussion-per-item machinery is keyed by a
  plan step; bending it to an item would be a second key and brief path
  inside it. It is the next increment, said so in the docs.

## A gateway restart leaves dund running; its start wakes a stopped one (Carl 2026-12-18)

Carl: "Upon upgrade of dun-acp/dun, interrupted sessions need a poke to
resume -- can we not transparently auto-resume interrupted sessions?" On
his box the gateway runs as a systemd user unit; `dun-acp update
--restart systemd` restarts it. dund was started by the first `dun acp`
bridge, so it was a process of the gateway's service, in its cgroup, and
the unit's default `KillMode=control-group` stopped dund with the gateway:
dund's own stop recorded each cut turn and killed its engines (their
scopes kept them from systemd, not from dund). Nothing started dund again
until the person opened a session, often past the 30-minute crash window.
Reproduced in `TestGatewayRestartLeavesDund` (cmd/dun, opt-in
`DUN_TEST_SYSTEMD=1`) before the fix: dund in the service's cgroup, gone
after the restart.

- **dund is not the gateway's.** A dund a client starts from inside a
  systemd service's cgroup (`/proc/self/cgroup` ends in `.service`: the
  gateway's bridge; not a terminal, and not INVOCATION_ID, which a tmux
  can carry) runs in a transient scope of its own, `systemd-run --user
  --scope` (the engines' prefix, `dund.ScopePrefix`), so the gateway's
  restart touches neither dund nor its engines: turns run on, and the
  desk's bridges reattach. Chosen over `KillMode=process` in the unit
  dun-acp writes: that needs every installed unit rewritten (Carl's has no
  such line, and a unit is the person's file), leaves the bridges as
  strays systemd warns about, and does nothing for a dund started under
  any other service. The scope needs no install change: the first
  gateway start on the new dun puts the next dund in one. Without a
  working systemd-run it starts as before. On a Mac nothing changes:
  launchd ends a job's process group, and dund's `Setsid` already leaves
  it, so a gateway kickstart never ended dund there (by launchd's
  documented AbandonProcessGroup semantics; not run on a Mac here).
- **The gateway's start wakes dund** (`dun dund wake`, run with its dun
  agent, `acpgw.WakeDund`): dund starts at once when its last stop left
  work — a record to deliver (a cut turn's `[automatic]` continue, a
  question, cut sub-agents, held messages, a fallback), a transcript a
  crash cut within the crash window, or an engine left running to adopt
  (`dund.RecordedWork`) — and nothing starts otherwise. This is what
  makes the first update from an old install whole: the old gateway's
  restart still stops the old dund (it is in that cgroup), and the new
  gateway, starting on the new dun, wakes dund at once, whose record
  continues each cut turn with no desk open. It also covers a reboot.
  The gateway reads no dun file: dun decides. A dun too old to know
  `wake` is a logged line; dund then starts with the first session, as
  before.
- **One continue per cut turn, unchanged.** A second stop that cuts the
  continue records `resume_quiet`; the next wake leaves a quiet note and
  starts no turn (`TestGatewayStartResumesACutTurnWithNoDesk`). The
  30-minute crash window is not the gate any more for a stop: a stop
  records, and the wake runs at the gateway's start, not at the person's
  next session. It stays for a crash (no record), which the wake now
  counts too.
- **Not done.** dund's own upgrade (its binary replaced, or a client of a
  newer build) already re-execs in place and adopts its engines, so it
  needs no start from outside; a managed dun update keeps the old file
  and dund on it until the bridges follow (decisions "Bridges follow a
  dun update"). A dund that dies while the gateway runs is not restarted
  by the gateway (only at its start), and schedules alone do not wake it.

## Channels dev, rc, release; desks dev.desk.dun, rc.desk.dun, desk.dun; dev signed by CI, rc and release by trust (Carl 2026-12-18; planned)

Carl:
- "Beta.dun and the concept of beta should go away -- we have, once again nuance: we want dev.desk.dun, rc.desk.dun and the production desk.dun, right?"
- "It would be preferable if we had an external auto-sign of dev builds -- perhaps a github secret, so we can say that this was built by github and not manipulated by an attacker. Then for RC and main, we use trust."

**The plan, not built:**
- **Channels follow the branch model.**
  - unstable becomes **dev**: every dev commit that passes CI.
  - beta becomes **rc**: `vX.Y.Z-rc.N`.
  - **release** stays: `vX.Y.Z`, on main.
- **One desk per channel, each on its own origin, separate from the relay:**
  - dev.desk.dun replaces beta.dun;
  - rc.desk.dun is new;
  - desk.dun replaces app.dun.
- **Signing:**
  - dev builds are signed in CI by a dev key held as a GitHub secret. That shows a build came from this repo's CI.
  - rc and release builds are signed by trust (websign, with the key in 1Password).
  - The keys never cross: an rc or release client accepts only the release key, and a dev client only the dev key.

**Order, keeping a working system at every step:**
1. Ship updaters that accept both the old and the new channel names. Add a CI check that the last published updater accepts the next build's name: an updater that refused a new version name stranded beta.dun and a gateway on 2026-12-18.
   **Built (branch channel-names):**
   - **The names.** dev is unstable and rc is beta (`update.CanonicalChannel`). They are taken wherever a channel is read:
     - `dun update --channel` and `dun-acp update --channel`;
     - the desk's `POST /updates/channel`;
     - update.json's `"channel"`, which its owner rewrites in the old words;
     - a dev build's stamp `main.channel=dev`;
     - the unstable manifest's `"channel": "dev"`;
     - a signed manifest's `"channel": "rc"`. The release channel refuses that one.
   - **Only the old names are written or passed on.** A build that knows only them reads what a new one writes. The URLs and file names are unchanged, and nothing is published under the new names.
   - **Version names.** Any pre-release with a `dev` identifier is a dev build's, wherever it stands (`hasDev`), so the next shape of a dev version is taken before CI stamps one. v0.26.0-dev.487's `IsUnstable` took only `-dev.M…` and `-beta.N…`. Its `ParseUnstable` refused the published v0.26.0-rc.2.dev.565 manifest with "the unstable manifest's version … is not an unstable build's" (run against its own code, 0f26ef1).
   - **The check.** `dun-acp update --check-accepts VERSION [--manifest FILE] [--channel CH]` asks a build's own updater code (`Updater.Accepts`). It runs ParseUnstable, or VerifyManifest when FILE.minisig is beside the file, then the release channel's refusals, Publishes, the platform's archive and the downgrade refusal. It fetches, installs and records nothing. tools/check-accepts.sh downloads the newest published dun-acp of release, beta-channel and unstable (sha256 against its manifest). It asks each one about the build in an empty home, with no GH_TOKEN. ci.yml's unstable job runs it after the build and before anything is published. A refusal stops the publish. `make check-accepts CHECK=<manifest or version>` runs it locally.
   - **Until a published updater has the flag, it cannot be asked.** An updater from before the flag is reported as "predates --check-accepts" and does not fail the check; otherwise the first updater that has it could never be published. Today all three predate it. From the first unstable publish after this lands, the unstable channel's updater is asked for real; rc and release follow with the next rc and release.
2. Switch the manifests and `update.json`.
3. Stand up the new desks. The old names say where the desk moved; browsers add systems again, because device keys and pairing belong to the origin.
4. Drop the old names once nothing old runs.

The dev key's design and hardening are in docs/desk-integrity.md (aw4 i_1ma57daqz2kys50s4x4ez4). Nothing real is created without Carl.

## The desk's integrity: the anchor is the browser's origin attribution, not a pinning worker (Carl 2026-12-18)

aw4 i_1ma57daqz2kys50s4x4ez4 (p1). Carl: "What do we think of security
here? Would someone, if they owned beta.dun server be able to do anything
bad to the dun users?" The answer was yes. Whoever serves the desk's
JavaScript holds the tunnels' plaintext and the use of the device key.
In practice that is remote control of every paired host, and
persistence by phishing a TOTP code to add a device. Carl's "Yes" to
working on it led to docs/desk-integrity.md (the threat model, the
options, the browser facts, the spike in tools/spike-desk-integrity.mjs).

- **A pinning service worker is not an anchor.** Measured in Chrome 159:
  - it refuses changed assets and a forged manifest;
  - the browser re-fetches a changed worker script on its own, and the
    old worker cannot refuse it;
  - a hard reload skips the worker, and one hostile page then
    unregisters the pin.

  The HTTP cache delays a swap by 24 h at most (the spec). It is not
  built, not even as a tripwire. "The desk installs as an app, with no
  service worker" stands.
- **The anchor is WebAuthn's origin.** The browser writes
  `clientDataJSON.origin` and refuses an rpId outside the page's domain,
  so a page cannot claim another origin. The host's own desk
  (`<id>.localhost:<port>`) is code from the host's signed binary.
  Approvals made there are code-trusted. Hosts require them, or a
  confirm at a host's shell, for membership and authority changes: add
  a device or host, passkeys, a TOTP reset, invites, trust links and
  runs, and the split key. TOTP from the hosted desk only proposes.
  This narrows "TOTP first" for those changes; that is Carl's call
  before increment 2. The check compares the full origin, port
  included, because rpIds carry no port (measured), and it requires
  device-bound passkeys.
- **The local desk is the end state on computers** (dun-desk local, the
  re-arch). Phones keep the hosted desk until a shell exists. A
  hosted-desk device stays the operator's while unlocked, but no longer
  escalates or persists.
- **Desks apart from the relay** (Carl 2026-12-18: dev.desk.dun,
  rc.desk.dun, desk.dun; channels dev, rc, release). A relay compromise
  no longer reaches the code. The desk origin's operator and its DNS
  still do.
- **Dev builds signed by CI with a dev key** (Carl: "an external
  auto-sign of dev builds -- perhaps a github secret … Then for RC and
  main, we use trust"):
  - The dev key is an Ed25519 key in minisign's format, pinned only by
    dev builds, and never accepted on rc or release.
  - Pins are kept per channel, so `key_next` rotates only its own
    channel's pin.
  - The secret lives in an Environment limited to dev. A separate
    signing job on a GitHub runner, after the tests, has no
    pull_request trigger and pins its actions by SHA.
  - Sigstore attestations stay, for audit.
  - It proves CI built the bytes from a commit on dev. It does not
    prove the commit or the workflow were not someone's who can push.
  - "Built by GitHub" needs the dev build on GitHub's runners rather
    than the self-hosted one.
  - No real key or secret has been made; that waits on Carl.

## The root signing key is Carl's trust key; the dev key is certified by it (Carl 2026-12-18)

Carl: "The root signing key should be my trust key - that's the safest thing I own -- passkeys in 1pw, remote key part, encrypted half key."

- **The one key clients pin is the trust key:** a split key, with passkeys in 1Password, a remote key part and an encrypted half. It signs rc and release manifests.
- **The CI dev key is not pinned.** It is accepted only with a certificate the trust key signs: "dev key K, channel dev only, valid until T", short-lived, about 90 days.
- **This replaces docs/desk-integrity.md's pin per channel.** Clients pin one root. A leaked dev key reaches dev users only until its certificate expires, or until the root signs a revocation, with no client release.
- **The rule from before holds:** an rc or release client never accepts a dev certificate.
- **Rotating the root** is `key_next`, signed by the current root.

## Passkey first, the code as the fallback (Carl 2026-12-18)

A system change (an entry the hosts take by device signature and TOTP or
passkey) is approved in the desk's one Approve form (desk/src/relay/Approve.tsx).

- **A device with a passkey is asked for it first.** A look-alike site
  cannot use a passkey: the browser binds it to the rpId, this system's
  own address. A typed TOTP code works on any page that asks for it.
- **The code is a quiet link, "Use the code instead"**, before the action
  on the right. A device with no passkey, or a browser with no WebAuthn,
  gets the code's field.
- **A passkey cancelled, failed in the browser or refused by the host
  (401) turns the form to the code**, with the reason shown and the code's
  field focused. The proposed change is kept, so the code approves the same
  one. A host that is off, or a change that will not take effect, leaves
  the passkey in place, since the passkey did not cause them.
- **Registering a passkey is still approved by the code**, and the hosts'
  rules do not change. The desk only picks which approval to ask for first.

## A passkey's loopback origin is checked port and all (2026-12-18)

aw4 i_1ma6aczrf734jadq429qay, from the desk-integrity spike
(docs/desk-integrity.md, "The anchor that exists today"). An rpId
carries no port, so a page on `<label>.localhost` at any other local
port gets the system's passkey to answer, and only the port in
`clientDataJSON.origin` tells it from the host's own desk.
`sysorigin.WebOrigin` accepted any port there.

- **A loopback origin passes only on a port this system is served on
  here:** the gateway's (`dun-acp serve` gives it to the host,
  `Host.SetDesk`, and the link has it as `Gateway`), and a relay, public
  URL or `--origin` on this machine (`sysorigin.LocalBase`:
  `localhost:<port>`). The app's hosts (`https://<label>.<base>`) are
  unchanged: their port is the operator's.
- **Every ceremony goes through it:** the log's approvals and unlocks,
  passkey registration, and the split key's ceremonies (trustkp's
  RP.Check is the host's OriginCheck). A host with no gateway URL
  accepts no loopback origin. The direct path's page check is a
  transport's and still takes any port for its label; the approval on
  it is checked here.
- **The gateway serves no `/.well-known/webauthn`**, not even from a
  `--desk` directory that holds one: such a list would let another
  origin use the desk's rpId. No other `/.well-known/` name falls back
  to the desk's page.

## Approvals record where they came from; nothing enforces it (Carl 2026-12-18)

Carl 2026-12-18 agreed to record-only origin data: increment 1 of
docs/desk-integrity.md's recommendation, before any enforcement.

- **The approving host classes each approval** (`Approval.From`,
  internal/acpsys/origin.go): `own` (a passkey at this host's own desk,
  `<label>.localhost:<its gateway's port>`, scheme and port exact),
  `hosted` (a passkey at any other origin the check let through: a
  hosted desk, a relay apex, an `--origin`), `shell` (the code typed at
  `dun-acp pair`), `unknown` (a TOTP code: the host cannot tell which
  page it was typed into). Only the host that verified knows its own
  port, so it records the class; the origin itself is read again from
  the kept assertion (`ProofOrigin`, both the log's and the split key's
  proof) when History is asked.
- **Outside the approval's signature, omitempty.** Older hosts decode
  the entry without it and gossip it on without it; the approval still
  verifies, and copies with and without it unite (TestApprovalFromIsUnsigned).
  Rollback is dropping the field. Since nothing signs it, it is a record
  between hosts, not evidence; a checkpoint's archive does not keep it.
- **The System dialog's History says it**, in the muted line it had:
  "approved by passkey from app.dun", "… at a host's own desk", "… at a
  host's shell"; nothing for unknown.

## A review is a proposal: one discussion, one wake (Carl 2026-12-19)

Carl, asked whether a session review's discussion should be the one
every other item has: "Yes. Since a review is basically a proposal".
docs/asks.md "A review is a proposal" and "One wake for every
resolution" have it as built.

- **One discussion machinery, a third key.** A review's discussion is a
  lazy sub-agent keyed by the review's id, as a step's and a your-ask's
  are, rendered by the same desk pane. The separate path (a whole
  session started per review, shown as its chat) is removed, not kept
  beside: it was the only thing that made a review a parallel kind.
- **The parent is a host the gateway keeps for the review**, not the
  reviewed session and not the review's engine. The reviewed session is
  archived, and opening it unarchives it. The engine is the gateway's
  private client, stopped with its turn, and nothing a desk attaches to.
  The host is that engine's bounds kept on a real session: started in
  the folder with no exec, no outbox, the review's sandbox and the tree
  read only, never prompted, so no model runs for it. The discussion
  inherits the bounds through the harness's own rules (a child's
  sandbox and exec are its parent's; the session scope's grants resolve
  up the chain), so "changes nothing" is enforced, not asked. The host
  is made on the first message only: a review nobody discusses costs
  nothing.
- **One wake format.** Every resolution and correction is one dun
  notice: the item and what the person did, what was decided or
  changed, their words, what follows (`plansvc.Resolution`). Plan
  answers moved from `[plan ask] …` to it, and the prompts that named
  the old shape say the new one. A review has no owner to tell (its
  session is closed), so the same text is recorded on the review.
- **Old pending reviews are not migrated.** Their record has no host;
  the first Discuss makes one. Their old discussion session, if any,
  stays an ordinary session. A desk from before gets a session to open
  from the same endpoint, so neither side has to be upgraded first.

## The desk is walked in a sealed container; the personas run on the local model (Carl 2026-12-19)

Carl: "I see a value for having a desk harness and an isolation container so
we can have Lenny, George, and Ives run a round with it (all local)", then
"And they would run on the localllm".

- **bin/ux-desk is bin/ux for the desk, and keeps its rules**: hermetic, a
  real arrival (LEN-4), a self-contained run directory (LEN-2) of the same
  shape, so the personas read it unchanged. A step's text is the
  accessibility tree of what was on screen and not covered, never the DOM's
  tags or classes: an evaluator who reads class names learns the code's
  vocabulary.
- **The walk runs in a container with `--network none`**, not on the host
  with chosen ports: the desk is a gateway, dund, an agent and a browser,
  and a stray default (port 7477, ~/.dun, the host's dund socket) on the
  host would reach Carl's running desk. In the container there is nothing
  to reach. The image holds only the environment (pinned by digest, apt
  from a fixed snapshot); the code is built from the checkout and mounted.
- **The round runs on the local model, outside the container**: each
  persona a `dun -p --no-exec` run in its own copy of the run directory,
  read only but for its report, a scratch HOME, the persona's agent text
  word for word. Only the walk is sealed; the walk's agent stays on the
  stub so walks are reproducible, and only the judging uses a real model.
- docs/ux-desk.md has the build.

## What opens: the signal of the thing in focus (Carl 2026-12-20)

Supersedes the desk rule that nothing auto-expands (docs/notes/
modes-plan-response.md, and the "nothing opens by itself" lines that
followed it, where they were about content). Carl 2026-12-20: "The real
rule is: high itemized signal for the thing in focus or desired, low
visual complexity, and the ability to investigate the process of how it
was made and refinements." On proposals: "you originally clicked it
because you need to see the relevant parts of the thing - what it is, how
it will be used -- this is the essential signal." Before it, the same day:
"what expands should be the thing that needs focus -- for a convo, the
thinking and toolcalls are steps to the thing you wanted, the thing you
wanted should be expanded - the idea here is to provide an idea of the
steps required and allow investigation for inefficiencies of mistakes,
but not make that the whole users focus - the user can only deal with a
limited amount of information, but should be allowed to investigate when
something is off or seems churny".

- **The thing in focus leads, itemized and open.** What the person must
  read or decide on: an ask's question and options, a proposal, an
  artifact the person asked for, the agent's final answer. Itemized by
  type weight and spacing, not boxes: low visual complexity still means
  no borders, chips or cards.
- **The process is folded, one click away, with a summary that hints at
  churn.** Thinking, tool calls and their failures ("▸ 32 tool calls ·
  ✕ 1 failed"), a sub-agent's brief, how an artifact is made (its
  definition, script, runs), a proposal's earlier versions.
- **A proposal** (desk/src/plans/ProposalDoc.tsx) leads with What (each
  artifact: a file by its name, a link at its version), On Approve (its
  use), Changed (a revision: the lines added and removed against the
  version before it), Why and In reply to; then each text in full, open,
  by its type ("Proposals show a text by its type", below); the version
  before folded under it. The discussion and the owner's tool
  calls stay where they are, folded. "Changed" compares with the version
  this page saw: a reload shows the revision without it (the gateway
  keeps no earlier text of a revised proposal for the desk to read). A
  review's proposal keeps its ticked items, each text folded: its items
  are the list it leads with.
- **A plan's artifacts** (desk/src/plans/Living.tsx) open in the plan
  view: they are what the person asked to be kept. dun's own plan.mmd
  and the watches are steps: folded.
- **The start screen's thing in focus is starting or picking a
  session.** A New session row leads with the agent and its host; its
  build is a quiet line under them (the Hosts section still says each
  host's version, as Carl asked 2026-12-18). No side-bar count shows a 0.
  In New session the folder and Start lead; how it runs (profile,
  outbox, sandbox) is one line that says what it is now ("How it runs:
  sandbox secure"), and opened, each choice says what it does.
- **Chrome is not content.** Side-bar sections, menus, dialogs and
  trees keep their rule: they open when the person opens them and stay
  as they were left (nav/fold.ts). The Waiting on you list's rows are
  its itemized signal; a row opens its card.
- **Not decided here** (Carl has not ruled): renaming Reject to "Send
  back", and New session's default folder.

## The Asks view: contexts, asks and the agent chain (Carl 2026-12-21)

Asks were lost across many conversations, and approvals, documents and
discussions each worked several ways. The desk gets an Asks view, a
setting beside the old desk (which stays as it is): contexts are the
gateway's Projects, flat; an ask is one root session and its agent chain
(hosted sub-agents and plan owners, in whatever folder), whose state
(needs you, working, planning, done) is derived from the sessions, /plans
and your asks, with nothing stored; each plan step carries its runner and
its items (spawned, linked, delivered, and the files and links its
messages name, "wrote" or "refers to"), each with Discuss. A file or link
gets its own discussion (`item:<ref>`); a produced item's discussion
edits it, a referenced one's proposes; the owner hears of a new version as
a resolution; a discussion asks its parent by its number. Your asks merge
in a later phase; plan approval is decided separately. Why: one list of
what needs the person, across every conversation and folder, built from
the pieces the desk already has. docs/asks.md "Contexts and asks: the
Asks view" has the model, Carl's four decisions and the phases.

## Test waits: events first, then a clock, then a poll; never a delay (Carl 2026-12-21)

"we can pause or wait if we can manipulate time - the premise here is to
reduce test runtime, and pause or delay is a fundamental antipatern,
favoring subscription and events to poll looping where possible." A test
waits, in order of preference: (1) on an event or subscription the code
gives (a channel, a hook such as hosttrust's `Service.Listening`, a
call's return), adding a small one where it is cheap; (2) on an injected
clock or window the test advances (fshub's `settleWait`); (3) on
`testwait.Until`, only where the code gives no event and adding one would
be invasive, with the reason in the test. Never a real delay: no
time.Sleep, no `time.After` used as a pause, no ticker, no helper that
hides one. Why: a delay is runtime spent on a guess; an event is as fast
as the code. Extends "Tests: no sleeps, no builds" (2026-12-11).

## Correcting a proposal: revise, withdraw, versions (Carl 2026-12-22)

A proposal could not be changed or taken back. A discussion's revision
went to the parent, which proposed it as a new item beside the old one,
so the person saw several identical cards waiting on them. Carl's calls:

1. **An approval binds the version shown.** A proposal has a version, 1
   as proposed and one more at each revision. An approval names the
   version on screen; if the proposal changed since, the approval is
   refused and the caller is told what changed. (A rejection is taken at
   any version. A surface that sends no version is taken as showing v1,
   so the desk keeps working until it sends one.)
2. **A discussion edits its own item.** It does not send the change to the
   parent to propose again. The edit is a visible event (old → new title
   and details), and the parent is told the delta.
3. **Withdraw.** The proposing agent, its parent, or the person may
   withdraw a proposal, with a one-line reason. It is kept as
   `withdrawn`, with its discussion, not erased, and the others are told.
4. **Duplicates are refused.** Proposing something that matches a pending
   proposal (the same use, or a near-identical one) is refused with
   "revise <step> instead", naming it.
5. **`--replace` waits.** A plan import with `--replace` is refused while
   any step waits on the person (a pending proposal, an ask, so any in
   discussion too): use revise or withdraw. Otherwise it is allowed, and
   the steps it removes are kept as `dropped`, with their history.
6. **The Discuss fallback bug** (the desk's discussion lookup is null
   before the store initializes and is never tried again) is fixed in
   this first phase, in the desk step.
7. **Disagreements.** The node's owner decides within its contract. A
   change that breaks the contract, or a disagreement still open after
   one round each, becomes an ask to the person, who is final. (Recorded;
   built later.)
8. **A room log per node** in dund: append-only messages, edits, deltas
   and approvals. (Recorded; phase b.)

Every refusal names the verb that does the thing instead (`dunctl revise`,
`dunctl withdraw`). Agents went for `--replace` because nothing told them
the verbs existed. Code: internal/plansvc/revise.go,
internal/harness/revise.go. Graphs:
docs/graphs/flow-correct-proposal-asks.yaml (phase a),
flow-node-room-asks.yaml (later phases).

Phase a, second pass (2026-12-22): a withdrawn proposal, or one whose step
was dropped while it waited, is kept closed (plansvc closed.go) and listed
apart from the open asks (`PlanListing.Closed`, `/plans` `closed`, each
with its `status`), so nothing counts it as waiting; the desk shows it as
one line on its step ("Withdrawn by you: <reason>"), its edits and
discussion a tap away. `dunctl revise` and `withdraw`, and the gateway's
revise and withdraw tools, take the step or the proposal's id. The parent
of decision 3 is the session that spawned the proposer (`spawnedBy`): it
withdraws by id, and dund drops the proposer's step and tells it.

## New chats get ids made on the device (Carl 2026-12-23)

Opening a chat, making an ask or adding a context shows its screen at
once (docs/product.md tenet 9, F16). The desk waited for session/new to
answer before it made a chat's window, because the window is keyed by the
session's id and only the host named sessions. Now the desk names a new
chat as the person asks for it: `YYYYMMDD-HHMMSS-` and eight of [0-9a-z],
never all digits (desk/src/sessionid.ts, proto/sessionid.go). The time
first keeps a listing by id a listing by creation time, as the engine's
own ids are; the random part keeps two devices asking in the same second
apart, and its letters keep it apart from an engine id's collision counter
(`-2`).

- **Where the id goes.** session/new's `_meta.dun.id`. The gateway checks
  the shape and refuses an id it holds or has a log of (-32053,
  internal/acpgw/deviceid.go); an agent that names its own sessions is
  known to desks by the device's id (the session's agentID, the alias
  deskSid already uses). dun's bridge passes it as `proto.Create.ID`;
  dund's CreateNamed starts the engine with `--resume <id>` (with no
  transcript, a resume is a new conversation under that id), refusing a
  taken id: a session it has, one starting (waited for, then refused, so
  the asker loads it), or a transcript in the workspace. Without an id,
  everything is as before; an older host that ignores it answers with its
  own id, and the desk moves the window and its queue there (rekey).
- **The window carries its pending start** (`Win.start`): a reload before
  the host answered starts it again under the same id, and a -32053 means
  it started, so it is loaded.
- **The composer's queue is kept on the device** (desk/src/keptqueue.ts)
  until the host has each message: held ones (editable, removable), and
  sent ones until their turn answers. After a reload a sent message the
  replayed log has is dropped, one it lacks is held again: sent once.
- **A start that fails says so in place**, with Retry (the same id); the
  composer keeps what was typed.

Measured before and after: docs/notes/instant-open.md.

## A sub-agent's start is bounded (Carl 2026-12-23)

Carl's engine (session 20261221-083349) hung every `dunctl agent run
--step N` after 12:41 on Dec 22: each start took a slot (spawnQ.starting)
and never returned, so its child was never on record, `agent ls` showed
nothing, `agent stop N` found no child, and every later spawn queued
behind the leaked slots until the engine restarted. Tenets 5 and 6: a
start that goes wrong says so, and the work it was for stays reachable.

- **A start has a deadline** (agentlimits.go runStart, 90 s: under the
  CLI's 2 min, so the call answers with the reason, not an i/o timeout).
  Past it, or on a panic, or on `dunctl agent stop N`, the start is given
  up: its slot is freed at once (finishStart, once), its ctx cancelled
  (what it waits on gives up: the person's approval of its model, which
  now waits for its turn with its ctx), a child it puts on record later
  is dismissed (startAdopt), and the step is put back as it was
  (stepUnstart). The parent hears `[agents] the sub-agent on step N did
  not start: <why>`, the why naming what the start was doing (its phase).
- **A start in progress is listed**: `agent ls` shows `step N: starting
  since <time> (<for>; <phase>)`, a second run of the step is refused,
  and the conductor counts it as the step's child.
- **Past the deadline, the engine's log gets every goroutine's stack**, so
  a hang reports where it is stuck the first time.
- **The engine's one-question lock is a channel** (cmd/dun login.go
  engineAsk): a question behind an open one gives up with its ctx; a
  mutex held it, and the start asking it, as long as the open one stayed
  open.
- **Close waits for a start it gives up** (2026-12-28). spawnQueueClose
  gives up every start under way. The start, its child's dismissal and
  its onFail (the step put back: a plan write) run in `h.spawnWork`;
  Close waits for them at most `agentCloseGrace` (5 s; tests 2 min), as
  it waits for a child, and past it the engine's log gets every
  goroutine's stack. Capped because a start that ignores its ctx (the
  hang above) must not hang Close. Plan-change work (`h.bg`: the word to
  the originator, its needs resolved) is not capped: Close waits for it
  until it ends, as before, so a slow word at Close is not lost. Before,
  the start's work ran on goroutines nobody waited for: onFail wrote the
  plan's `.tmp` file after Close returned, into a TempDir being removed
  (TestLimits_SessionSetAndDefault on CI, load 100-200).

## A question its agent closes is decided for the person; a re-proposal is a revision; the chat caps a foreground wait (2026-12-24, owner sims)

Three findings of the owner sims (S17, S12, S9, S19), each an aw4 issue.

- **A question closed by its agent is decided, not lost**
  (i_1mamp6na61p9ep3thss6mc). An agent may close the step of a question it
  asked the person (`[x]` with `account:`): deciding the obvious is wanted
  (docs/product.md "What waits on the person"), and an agent relaying what
  the person said in its chat does the same. Before, the ask left
  plan-asks.json with nothing kept, so the decision log lost it. Now the
  asks' prune (plansvc `Asks.Prune`, both hosts) keeps such an ask closed
  with status `decided` and the step's account as the decision
  (`StepAsk.Account`); the model draws it as a Question in state
  `decided`, size `decided`, its answer the account by the agent; the desk
  shows it as one quiet line on its step ("Decided: …"), with its
  discussion, where the person reverses it by replying. Not refused, not
  asked again. A proposal is never decided this way: its approval is the
  person's alone, and a proposal step closed without an answer stays
  `dropped`. A question the person answered (its answer in the step's
  body) is answered, not decided.
- **A change to a pending proposal is a revision** (i_1mamp6s8kc36majc684sc4).
  The duplicate check matched the use's words only; S9's agent re-proposed
  the note as "0.5 release note (revised)" with a reworded use, and the
  person got a second card. `DuplicateOf` now also matches an artifact
  name of two words or more near-identical to a pending one's (a one-word
  name, "post", "reply", names no target; one link proposed for two uses
  is two proposals). The refusal names the proposal's id when the host
  knows it: "pa1 (step 1) is pending for this …: a change to it is a
  revision, not a second proposal. Change it with dunctl revise pa1 …".
  The conductor's propose line says the same in one clause.
- **The chat caps a foreground wait at 60 s** (i_1mamp6xxjcpt8bdsy8h63n).
  A command is a job past its grace (30 s, or the model's `timeout`, at
  most 5 min); the person's message ends the wait at once (userWaiting),
  so nothing is held for delivery, but S19's deploy run with timeout 300
  kept the chat silent 2.5 minutes. In the root of a chat with the person
  (not a sub-agent, a `--non-interactive` run or an MCP worker) the cap is
  twice the default grace, 60 s: a focused test run or a build still
  answers inline, and past that the command is a job whose end wakes the
  agent. bash's description there says to run long work as a job from the
  start (timeout 0). Elsewhere the 5 min cap stays (Terminal-Bench's
  reason, exec.go).

## Low priority is a step's field; a need raises it (Carl 2026-12-24)

docs/product.md "Low priority, for what comes up on the way" built as
`priority: low` on a plan step (planfile priority.go), not a state: the
box stays `[ ]`. No later or icebox state existed to convert.

- **Its context** is the step's own fields: `from:` (the person's message
  it came after; dun's engine fills in the latest one's id for a new low
  step with none), `why:` (allowed on a step with a priority, not only an
  ask's), `files:` or `see:`.
- **Counted apart**: the listing's Total leaves out open low steps and
  `OpenPlan.Low` counts them, so a plan whose other steps are closed is
  Finished and its ask done; the harness's PlanCounts likewise.
- **Not started on its own**: planfile.Ready (and so the conductor and the
  ready line), `plan go`, the until loop's counts, the settle check and the
  turn-end list of open nodes skip it. The person starts it, or a need
  raises it, or "work the low ones" (the agent takes the field off or
  starts the step).
- **A need raises it**: as any host keeps a plan, an open step of normal
  priority whose own needs name an open low step sets it to
  `priority: normal` (kept, so its why: stays legal and the file shows it
  was raised) and the agent is told "raised from low: step N (…) … since
  step M needs it" (dun's engine: a notice; plansvc.ApplyText: an Errors
  line). Another plan's need (`<plan>#<step>`) raises it through its own
  plan's engine: XNeeds.Sync sends the control `plan-raise` and wakes that
  session with the same words, once while the step is low.
- **The global list** is `PlanListing.Low`: every open low step of every
  listed plan (open or finished), newest plan first, each plan's in its
  order, with its session, name and folder; in the model each is a Task of
  `priority: low` (Task.Priority, Task.From; PlanBody.Low). Ranking past
  that order is the agent's proposal in why: (decided: no rank field until
  a list is long enough to want one). The desk view waits.
- **The prompt** (flowAsk, the chat only; the benchmark text is
  unchanged): keep to the target; a find or a "later: …" is a
  `priority: low` step with its context, said in one line ("queued for
  later: …"); fixed inline only when trivial and inside the current change.

## A proposal's answer in words is read by its own chat, checked against what the person sent (Carl 2026-12-24)

docs/product.md "A proposal's answer is read by its own chat", built
(docs/asks.md "It reads the person's answer in words"). Before, only the
card's Approve approved, and a "go" in the chat was ignored or, in the
sims, taken by the main agent as approval (S9, S10, S15, S19 failed on
it).

- **Who reads**: the proposal's discussion, never the main agent. The main
  agent's verb is `dunctl discuss <step> --say "<their words>"` (a hand-over:
  the discussion is started if need be and told the words and their
  message id); the flowAsk line says to hand them over and not act. The
  discussion's verb is `dunctl interpret --as approved|revised|retargeted|
  withdrawn --words "…"`, refused anywhere else.
- **Unforgeable enough**: dund keeps a reading only when the quoted words
  are in a message the person sent that session from their own client
  (`sendPerson`: a User that is not Auto, an AgentCmd tell); a peer's
  message, a program's, a notice or the agent's own text never counts.
  The message id is the engine's (the person's entry in the chat that
  holds the words). The heard record is in memory (50 a session): a
  restart forgets it, and the discussion then asks again, which is the
  safe side. What it does not prove is the reading itself: "go" said of
  something else could be read as approval; the record cites the message
  so the person can see why and reverse it (a reading is reversible as an
  approval is: the proposal's owner is told, and the person can withdraw).
- **The record**: approved goes through Asks.Answer (the one answer path;
  the version shown binds), with the note citing the message, and
  `ProposalDecision.Interpreted`; revised and retargeted are kept on the
  open ask (`StepAsk.Interpreted`), withdrawn on the withdrawn decision.
- **dund only**: the readings are a dun engine's discussions' and dund's
  record; dun-acp's agents (not dun's) offer no `dun/discuss` and keep the
  card's Approve alone.

## The side bar's Pinned, Active, Recent (Carl 2026-12-26)

docs/product.md principle 12, "Pinned, active, recent" ("all pinned, 10
active (configurable) + all that need you, and then the rest is
recent"); docs/dun-acp.md "The side bar (as built)". Today and Earlier
went; both bars, the ask layer off and on, have the three tiers
(`desk/src/nav/tiers.ts`, `model.ts` `tiered`). Decided while building,
listed for veto:

- **Cleared is done or closed** (the row's activity done, or archived by
  Close…), and with the layer on an ask whose AskView is done. A session
  at your-turn is not cleared: it is the usual idle state, and counting
  it would leave Active with only what runs. Answered is the person's
  use, so an answered row comes back to Active rather than leaving it.
- **A closed pinned session is in Recent, not Pinned.** Pinned stays as
  it was (closed ones left out); Recent takes every closed one, so
  nothing closed leaves the bar.
- **A row back from Recent by the count takes Active's end; a new or used
  one its top.** Arrivals at the top would put the oldest row above the
  newer ones, which reads as a move of every row under it.
- **In use is the pointer on the bar, or within 10 s of it leaving** (a
  touch ends with the pointer leaving). Focus is not counted: it stays in
  the bar after a click, and the bar would never rest. While in use only
  a row that comes to need the person, and one the person just used,
  move; the count's moves wait as the cleared ones do. A hidden page, the
  drawer opened and the rail shown are at rest.
- **Using a row is opening it from anywhere (the focused session),
  sending in it, or answering its permission.** An answer from the queue
  or a proposal's card does not touch its row yet: the answer carries the
  ask's id, not the session's key.
- **The places are the page's**, as the grouped bar's held order was: a
  reload starts newest first. Kept across reloads they would need a state
  file, and the side bar is drawn from the hosts' lists.
- **Recent's heading folds, open by default.** "Not a fold" is read as
  no tail and no More: the list is whole; the person may still shut the
  section, as any.
- **The count is a number field, 0 to 99**, kept in this browser
  (`dun-acp.navActive`), beside the other side bar settings.

## Recent is a pane with a search; Active sorts by last seen or last activity (Carl 2026-12-26)

The pane and its search went on 2026-12-27: Recent is a line per section
and a window per section ("Recent per section: a line and a window",
below). Active's sorts stand.

docs/product.md principle 12, "Pinned, active, recent" ("No fold, pane
and search"); docs/dun-acp.md "The side bar (as built)". Decided while
building, listed for veto:

- **Grouped, Recent is one pane with one search**, each folder's recent
  rows under the folder's name, an indentless context line, in the
  folders' order; the folders above hold their active rows only (one
  with none is drawn only when pinned). Per-folder lists in the pane
  were the other reading; one pane keeps "Pinned, Active, Recent for the
  whole bar" in both layer states.
- **Grouped, Active gets a quiet heading line** for its sort, above the
  folders: there was no Active heading to put it in.
- **Last seen is kept in this browser** (`dun-acp.navSeen`, the newest
  500), as Active's count and sort are: what one person looked at on one
  device. A gateway record (shared by desktop and phone, as the pins
  are) is the alternative, if looking on the phone should count on the
  desktop.
- **Last seen is opened, focused while visible, or used.** An answer
  from the queue counts (used), though the row was not looked at; a row
  not seen here is placed by its time when the bar first had it, so
  under last seen nothing moves as it works, and a reload does not put
  every unseen row first.
- **Active is sorted only at rest**, in both sorts; in use the held
  places stand (arrivals at the top, back by the count at the end). The
  person's pick of the other sort sorts it at once: that is their act.
- **Which rows are Active is as before** (the latest by last update or
  use, whatever the sort); the sort orders them.
- **The search matches title, folder name and path, and line** (the
  row's own and the ask layer's), case aside; it is the page's, not kept;
  Escape clears it and, cleared, the drawer's Escape closes the drawer.
- **An answer maps its ask to its session**: from the ask the card
  shows, else the host's listed ask by id; withdrawing a proposal counts
  as well.

## Your asks and Tasks are docked, below the side bar's line (Carl 2026-12-26)

Above the line they filled the phone's upper part and Active was out of view; they are now the docked part's first sections, before Scheduled, in both bars (grouping off and on), their content, counts and folds unchanged (docs/dun-acp.md "The side bar (as built)").

## The side bar groups by responsibility, the folder on each row (Carl 2026-12-26)

Carl: "We want to group by responsibility then by context, right? So I
don't have super headers per context folder." docs/product.md principle
12, "Grouped by responsibility, the folder as context"; docs/dun-acp.md
"The side bar (as built)"; docs/notes/desk-asks.md "Grouped by
responsibility, as built". One layout, top to bottom: Needs you, Pinned,
Working, Waiting on others, Recent (a pane with its search). The setting
"Group by what was asked" and its folder groups are gone, and the flat
bar (Waiting on you, Pinned, Active) with them. Carl approved the rows'
second line (state first, folder last, at the right, muted, cut first)
and sections as tinted containers, not indents. Decided while building,
listed for veto:

- **A pinned row that needs the person is in Pinned and in Needs you.**
  Pinned is the person's own list in their order, and a row leaving it
  while it waits would be a pinned row moving by state; Needs you must
  hold everything that waits on them. Any other row is in one section.
- **Needs you and Working always show; Waiting on others only with
  rows.** Needs you empty is its name and no count (as Waiting on you
  was); Working holds the + and Active's sort, and "No sessions yet"
  when there are none. An empty Waiting on others says nothing worth its
  room.
- **Active's sort is on Working's heading** and orders both Working and
  Waiting on others; they share Active's count.
- **While the bar is in use a row keeps its side of Working and Waiting
  on others**, as the tiers hold Active: it moves once the bar rests.
  Needs you still takes a row at once (what needs the person is never
  held back).
- **Waits on another** is the ask layer's wait (the deepest open node it
  started) for an ask whose own run is idle, else dund's plan
  `waitingOn`. An ask that runs itself is Working even when a sub-agent
  also works.
- **The row's title is its whole title**, cut by the row's width: the
  folder left the first line, so the three-word cut is only for a name
  taken from what was asked.
- **The second line's state words**: "asks you to approve" (a proposal),
  "question" (a question), "needs you" (a permission), "waiting on
  <name>", "running" with the ask's age ("running 4m"), "scheduled",
  "idle", "done 2h", "stopped", "reconnecting"; then the ask's signal,
  else what it last did, as the "under each session's name" setting
  says. That setting now says only whether what it last did shows
  (Never, While active, Always): the state and the folder always do.
- **The folder** is the folder's name, "~" for the host's home, the host
  after it ("dun · hz") only where two hosts on the bar have a folder of
  that name; capped at 12 characters on the phone, cut first on the
  desktop. Its hover title is the whole path and host.
- **Folder pins are gone from the side bar** (the search finds a
  folder). The gateway's `nav-folders` section of pinned.json is left as
  it is: the desk no longer reads or writes it. `dun-acp.navGroupByAsk`
  and `folder:` folds in `dun-acp.navFold` are ignored.
- **The ask's tree under its row and the title bar's ask line** were
  behind the same setting; both are on for every ask, each still through
  askSafe and AskLayer, today's tree and count the fallback.
- **The containers**: each section a surface of the theme's `--bar`
  (Needs you mixed with a little of `--wait` while it holds anything), a
  small radius, a few pixels apart; the rows inside keep their own
  padding and hover. No border, divider, chip or pill. The themes are
  all dark today, so the tokens are the whole of light and dark.

- What is above Recent is drawn whole (the coordinator's review of the
  walk, 2026-12-26: the Working box's tree was cut at a 60% cap): Recent
  takes the rest, 180px at least, and past that the session area
  scrolls as one; no section above Recent sits in a box of its own.
- The desktop's side bar opens 312px wide (was 248, still the least):
  at 1440x900 a row's title, its Review, and its second line's state
  and a recognizable folder fit. A saved width is kept, except a saved
  248, the old first width, taken as never dragged (store.ts SIDENAV_W).

## The Asks view goes ahead of c and d: no mode, its benefits on the desk (Carl 2026-12-26)

Carl, on the side bar's Asks entry: "Clicking on asks gets me to a bad state - is this the asks mode or is it a window to active asks? It looks like a mode switch that makes back confusing." And: "I don't want the mode. I want the benefits of the mode to be tastefully folded into the desk." So phase g of docs/notes/desk-asks.md moves ahead of c and d: the Asks view, its switch (`dun-acp.asksView`, now ignored), its phone layout, the side bar's Asks entry and the empty desk's Switch to Asks are removed, with the goals' Asks scripts, its walks and its flow graphs. The ask layer the desk reads (askSafe, AskLayer, the grouping, Needs you, the asks' model) stays. c (the ask's tree under its row) and d (the title bar's waiting line) go on, on the desk alone, with the inventory's other rows not yet done (docs/notes/desk-asks.md "Phase g, ahead of c and d"). The principle is docs/product.md 12: the desk is the base; asks enhance it.

## The phone's gutter rail goes (Carl 2026-12-26)

Carl, on his phone: "The gutter buttons seem useless". The rail (a stack of coloured pips at one screen edge, one per live ask, running job, answered verdict and parked log, with a grip; Carl 2026-12-17) is removed, with Rail.tsx, rail.ts, their tests and test plans, and its mockup (docs/mockups/plan-rail.html, in git history before this change). Each pip's kind is on the desk elsewhere:

- **An ask waiting on you**: the drawer's Needs you and Waiting on you, and the chat title bar's ask line (plans/ChatAsks.tsx).
- **A running job**: the side bar's Background.
- **An answered verdict**: Recent.
- **A parked chat's log**: its row in the drawer.

So the rail repeated what the drawer says, as icons with no words, and took 44px from the chat column on every phone chat that had one. Now .pWin has the full width of the phone's body, as it did with nothing live. The rail kept no stored state (its side was component state), so there is nothing to ignore. The principle is docs/product.md tenet 11, less is more on screen: the chat in focus gets the width, and what waits elsewhere is said once, in words, where it lives.

## The ask's page is a chat, the ask its first item (Carl 2026-12-26)

Carl, on his phone: "Scrolling is not possible on the ask? There seems to
be artificial dead space on an ask that doesn't scroll?", then "I think
the layout structure of an ask is wrong. It should be a chat layout, with
a scroll collapsible header", "The ask itself should be an item in the
chat history" and "It should have a good scroll experience (not a UI that
is split and various dead scroll areas)". The page had stacked the ask
over a discussion that held 24em (60vh on the phone) open before anything
was said, and its log was a second scroll inside the page's; on the phone
the log's `overscroll-behavior: contain` kept a swipe that landed on the
empty band from moving the page.

- **One scroll, the chat's log.** The bar, then `ItemDiscussion` with the
  ask as its `head`, drawn as the log's first item (SessionTile `head`,
  the column-reverse log's last child, its auto margin holding it at the
  top over a short log); the composer under the log. The page itself
  does not scroll (`.yaItem.yaChat`), nothing has a fixed height; the
  log sticks to the newest as before. yourasks.test.tsx checks that the
  log is the only scroller, on the desk and the phone.
- **The bar's one line** is the TUI's head bar (`tui_view.go`
  `scrollOverlay`: the message shown only once it is scrolled out of
  view), here the ask's current words: an IntersectionObserver on the
  item in its log; a tap scrolls the log, not the page, back to it.
- **No versions in the history yet**: a re-word, split, merge or applied
  suggestion is not an event with a place in the discussion, so the item
  is the current words. With nothing said, the chat opens at the ask's
  top; with a discussion, at the newest.
- Resource tabs (artifact/ResourceWin.tsx) keep their top over the chat
  for now: the resource there is an editable document, an HTML preview or
  an answer bar, which a chat item would not hold as it is.


## The chat's details drawer (Carl 2026-12-26)

Carl, with a phone screenshot of the "In this chat" row wrapped to three
lines of file names above the conversation: "In this chat is
unreasonable. It's going to get stupid fast. We haven't analyzed how
that can go wrong? I figured we have a left drawer for nav, and a right
drawer for chat details that open other windows for those resources."
Then, to the proposal: "I agree. And resources shouldn't be auto added,
if we click them, they get added." The row (artifact/InThisChat.tsx and
res.ts resourcesOf, removed) is replaced by the chat's details: one
button at the right of the title bar; on a phone a drawer from the
right, on a desktop a panel beside the chat that stays open
(docs/dun-acp.md "The chat's details"; docs/product.md "The chat's
panel").

How the row went wrong, and what the details do instead:

- **It grew with the chat.** Every file a message named and every file a
  tool wrote was a link on one wrapping line; a long chat's row pushed
  the conversation down the screen. The details are grouped, each group
  counted and folded below its first four, with a search past eight.
- **It was flat.** A question waiting on the person was one more link
  among file names, its "needs you" a small word after it. The details
  put what needs you first, with its act (Review, Answer) at the right,
  and the button carries the wait colour's dot.
- **Its height was always on.** It took lines above every chat, read or
  not. The details are behind a button; the title bar keeps one line.
- **It guessed.** It listed what the chat's prose and tools named, most
  of it never wanted. The details list only what the person opened from
  the chat (a file clicked in a message, a proposal or question opened
  as its tab, one opened from the details); a mention or a tool's write
  adds nothing.
- **Rows moved.** A new file named at the end reflowed the line under
  the pointer. In the details the order is when each was first opened,
  newest first; opening one again does not move it, and a removed row
  stays in place as "Removed · Undo" while the details show.

Decided, for veto:

- **"Opened" is kept on the gateway**, per chat and per person, as the
  pins are (`/opened`, `<home>/opened.json`, internal/acpgw/opened.go),
  with the desk's copy in localStorage for a reload and offline; at most
  50 a chat, 1500 in all. A small endpoint of its own rather than pins in
  pinned.json: the pins' 500 would fill with opened files and refuse a
  real pin. Two devices changing it at once can lose one change (the list
  is replaced whole, as the pins').
- **What counts as opened**: any `store.openResource` (a file in a
  message, a proposal or question opened as a tab, from the side bar's
  Needs you too, a row of the details). A web link opens outside the desk
  and is not listed; a proposal's "open" in the chat's ask line opens
  Waiting on you, not a tab, and is not listed (it is in Needs you while
  it waits). A job opened from the details is not added to Resources.
- **The windows count leaves the phone's title bar** for the menu's
  Windows · N, which opens the overview (Carl agreed); the details
  button takes the far right.
- **No swipe in from the right edge** on the phone: Android's Back
  gesture is there.
- **Report a bug on a phone** is the menu's last line (Report) and the
  details' options; the floating button sat over the messages (Carl's
  screenshot). The desktop keeps it floating. A dialog over the phone's
  menu now has to be closed before a report.
- **Favorite in its parent** is a pin in the section
  `chatfav:<parent's key>`, listed under the parent's Favorites; Pin to
  the side bar is the global favorite as before.

## Tests: the test's deadline is the only deadline (Carl 2026-12-26)

CI failed on a different 10 s wait each run at load averages of 40-130.
"We should be acceptable of that - I don't like test timers, but busy
systems are allowed to be sluggish." And: "We want fast tests and fast
build/gen steps, but we need to be reasonable about loaded systems."

- **A test fails on a wrong state or a hang, never on a slow state.** A
  wait for a state (`testwait.Until`, `Eventually`, `Recv`, `After`,
  `Ctx`, `Deadline`) ends at the test's own deadline (go test -timeout,
  `t.Deadline`) less a margin, so the failure names what it waited for
  before go test panics with every stack. The `limit` argument of Until
  and Recv is deprecated and ignored.
- **A window stays a window.** `testwait.Never` and a short
  `time.After` that proves nothing happens keep their bound: a busy box
  makes them pass more easily, not fail. A product timeout under test (an
  injected short one the code must honour) stays too. Each such line says
  why in a `// testlint:timer <reason>` comment; tools/testlint fails any
  other time.After, context.WithTimeout/WithDeadline or conn deadline from
  now in a test, and a failing `testwait.Within`.
- **Speed stays a goal, measured.** Waits are no longer than the state
  takes (events first; a poll starts at 1 ms); tools/testbudget reports the
  slowest tests beside the load average at the run's start and end, and
  stays report-only (GOTEST_BUDGET_STRICT=1 to gate). Why:
  docs/notes/test-times.md "Busy boxes are allowed to be sluggish".

## testwait and testlint live in std (Carl 2026-12-26)

The house stdlib `github.com/iodesystems/std` (public; the canon's
patterns/stdlib.md, STD-1..6; Carl: "Yes to 1,2,3") took dun's two test
packages as its first, rule X-TEST, at v0.1.0. dun is the first adopter:

- **testwait:** every test imports `github.com/iodesystems/std/testwait`;
  internal/testwait is removed. Same API and behaviour (a wait ends at the
  test's deadline), the deprecated `limit` arguments kept for the move.
- **testlint:** tools/testlint is one test calling `testlint.Check(t,
  testlint.Config{Root: "../..", Allow: "allow.txt"})`. The rules (sleep,
  gotool, timer, within), their messages and the allow-file format are
  std's, as dun had them; allow.txt (dun's reviewed exceptions) stays here.
  dun has no rules of its own.
- **Pinned like agentkit:** `go.mod` (docs/dependencies.md). A change to a
  rule is a std release first, then `go get` here; a fix made in dun's copy
  no longer stays in dun.

## The duplicates go: no Your asks or Tasks in the side bar, no list in the Plans window (Carl 2026-12-26)

The side bar now groups by responsibility, and below those sections, on
a laptop, the docked Your asks, Tasks and Hosts took half the bar at
1440x600. Phase h of docs/notes/desk-asks.md proposed removing the
duplicates, and Carl said "Yes". docs/product.md principle 12, "One
surface for each thing". Gone: the side bar's Your asks and Tasks
sections, the Plans window's list of what waits on the person (and its
kind filter), the Tasks view, and store.openAsks, openTasks and
openProposals. What only they did is homed (docs/notes/desk-asks.md
"Phase h, as built"). Decided while building, listed for veto:

- **The switcher holds what no section lists now.** "Your asks" (its
  open count), "Your asks: the journal", "Waiting on you, one at a time"
  (the queue, first among the windows while anything waits) and a row
  per open plan, "Plan: site Launch the beta", one whose session no row
  holds among them. The title bar's "Your asks N" stays for a chat's own.
- **A Plans window kept on the list or Tasks opens the queue**, not an
  empty pane (hosts.ts migrateWins).
- **The list's kind filter has no home.** Needs you's acts say the kind
  (Review, Answer); a filter over a handful of rows is noise.
- **Overview stays.** Phase c's tree does not show a node's watches or
  its needs on other plans with their state; Overview's "Being checked"
  does. It goes when the tree does (contested 4, settled so).
- **Hosts starts shut, one line**: "Hosts  laptop ●", each host's name
  and dot after the heading's name. Open at 1440x600 its host and agent
  rows took the room of Recent's heading and search. The person's fold
  is kept; the empty bar's "start one with an agent under Hosts" still
  holds, a click away.
- **A change not confirmed yet is on its row** (the Asks view's row did
  it; the inventory's last row but one): "Approve · sending…" in the
  line, no act while it sends; refused, "Not done: approve · why" and
  Retry as the row's act, on any row; shown whatever the snippet
  setting, since it is the person's own act in flight.
- **"+ artifacts" is not rebuilt.** The chat's details drawer lists what
  the person opened from the chat and what it started; whether a pin of
  one's own is still wanted is Carl's call.
- **An answered queue item still leaves Needs you at once** (it is an
  ask, not a row); the reverse list's "dimmed tail" for it is not built.

## A step that waits on the person is in Needs you; answered, it leaves at once (Carl 2026-12-27)

Phase h left a gap: a tracked step whose move is the person's with no
ask on it showed only on its session's tree, in the wait colour. Carl:
anything waiting on the person belongs in Needs you. He also settled the
answered item: it leaves Needs you at once, with no dimmed tail
(docs/product.md principle 12; docs/notes/desk-asks.md "Phase h, as
built"). Decided while building, listed for veto:

- **The source is dund's /plans**, not the host's model: each open
  plan's tracked steps with `move: "you"`, less those with an ask open
  on them, whose ask is in Needs you already. So it holds with no
  AskView on the host. It is computed through askSafe, as the queue is.
- **The step's row is its plan's session's**, the same one whose tree
  shows the step. Its line is "step 3 waits on you · Pick the logo"
  and its act Open, the plan at that step. A row that needs the person
  for its own ask or permission keeps that ask's line and act: one act
  per row.
- **A step no row holds is its own row**, after the queue's, "site:
  Pick the logo" with "step 3 waits on you", held in the order first
  seen. It has no pin: the queue's pin orders asks.

## The peer link: Ready, a control plane, one hello sender (Carl 2026-12-27)

An architecture review of internal/dundpeer (aw4 i_1maw5dd7s9yk0ast3hs686)
named the shared cause of TestInflightCap's hang, TestNetworkChangeLosesNoRequest's
hang, e11743ff (helloWait) and both halves of e1fc3ba9: a link says it is
usable before its own setup is done, and that setup runs as ordinary
requests in the tables the peer's work uses. Up is true at attach; Serves
is true at the peer's hello alone, before this side's hello is answered;
each hello takes a slot of the peer's 64 inflight and an entry in its
reply cache, and writes peers.json inside that slot. Carl approved the
review's recommendation, in this order ("Yes"). The graph:
docs/graphs/peer-link.yaml.

- **a. Ready.** One per link, closed when the peer answers this side's
  hello. The answer is the peer's hello, so both sides then hold each
  other's. Up, Serves, Call and OpenStream wait for it. helloWait goes.
- **b. Control requests are not the peer's work.** hello takes no inflight
  slot and no reply cache entry: dispatch keeps it in the read loop's
  order and replies from a goroutine. peer.ping, peer.list, fwd.open and
  st.open count against a cap of 16 apart from the 64 of work (the review
  listed hello, fwd.open, st.open and peer.list; peer.ping is the link's
  too, and hostshare times the link with it). Not as the review had it:
  fwd.open and st.open keep the reply cache. They are not idempotent: run
  a second time on a request sent again after a path change, each answers
  "that stream id is open" and the opener loses its stream. hello,
  peer.ping and peer.list run again instead (runsAgain).
- **c. One hello sender per link, newest wins.** A change while a hello is
  in flight drops that one (its call leaves l.calls; a late answer finds
  no call) and says the newer at once. Not the review's "send again on
  completion": that waits for an answer that may be lost with a dead path,
  while the newer hello is what names the path to move to. Built that way
  first, TestNetworkChangeLosesNoRequest hung in both of two -count=100 runs:
  b's first hello was answered into a's hole, and b's hello with its LAN
  address waited behind it. A refused or failed hello is said again after
  the backoff, or at once when a newer is asked for, its reason logged.
  The peer's record is written from the link's newest hello under m.mu.
- **No wire change.** peer.hello stays an ordinary request after hs.link,
  so a deployed dund links with a new one either way. Folding hello into
  hs.link would need a protocol bump; not done.
  TestPeerOnTheUnchangedWireLinks is the proof: the test plays a peer of
  the old behaviour on a sealed path (a request before its hello, a hello
  with no gen) and b links, answers, becomes Ready and calls it.
- **Tests wait on Ready and on their own calls.** readyLink waits for a
  link's Ready event; TestInflightCap counts its handler's own runs and
  keeps each call's error, failing with the first that ends early;
  TestNetworkChangeLosesNoRequest knows its request's frame by size in the
  hole, not by the link's calls table or a count of every write. No test
  reads a link's tables to decide it is linked.
- **Where the review was wrong.** Checked against the code, its mechanism
  holds, with three corrections. (1) The slot the peer's hello held was
  not always a disk write: gotHello writes peers.json only when the
  candidates changed, and in TestInflightCap they do not. The slot was
  held for m.mu (which linkUp holds while it writes peers.json) and the
  wakes, and for scheduling under load. (2) e1fc3ba9's echo answered with
  a hello body was caused by a link id used again (errLinkIDRetired fixed
  it); a shared reply cache only made the wrong reply a hello. (3)
  helloAll is not the only way a new candidate reaches the peer: each
  answer to the peer's hello carries this side's hello as it is then. And
  fwd.open and st.open need the reply cache (above).
- **Found, not changed here.** linkUp builds a new link for any path whose
  peer sid differs from the live link's, so a handshake that finishes late
  (the pairing path's, after a newer one from the same peer) replaces the
  newer link and closes its path. The tests met it as a test race
  (pairLinked). In use the peer redials and links again; whether a stale
  handshake should be refused (as errLinkIDRetired refuses this side's
  old sid) is open.

## The API stack: gat's read surface is the model; dundpeer gets a typed request registry (Carl 2026-12-27)

The proposal (docs/notes/api-stack.md, docs/graphs/api-stack.yaml) put
each list route on gat, batched them into one first-load document, and
carried gat's Connect calls between dunds in one request type, peer.rpc.
The architecture review (ARC-2) found 11 faults; Carl, on the review:
"Whatever is the most efficient and maintainable." All 11 are accepted:

- **gat's read surface is the host's model**: `model(since, epoch)` and a
  delta subscription, `modelDeltas`. A list becomes an op only if its
  state will never be in the model (usage, setup, updates). The lists the
  model replaces get no op: an op per route would freeze a copy of the
  model's state in a versioned schema.
- **One log.** The side bar's facts become model records (the gateway
  source puts them). Trust gets its own subscription, `trustEvents`:
  snapshot, then live, no cursor shared with the model. Not model
  records: trust's owner is the gateway (hosttrust, trust-events.jsonl),
  the model is dund's log with dund's epoch, and a dund restart or a dund
  down would hide a pending approval.
- **One host-event hub before any gat subscription**: the three host-wide
  pushes publish once; subscribers register (an ACP connection, later a
  gat subscription). Built first ("The host-event hub", below).
- **`leave` and `close_empty` stay on ACP**: they read the calling
  connection. The session-admin methods that use the connection only to
  answer move to mutations; `delete` with an in-process peer.
- **pinned, opened and favorites stay top-level routes**: the person's
  state; in the hostless app the browser serves them (relay/app.ts
  hfetch).
- **The desk decides per host by the path's own answer**: a 404 from
  `/h/<host>/api/graphql` means the old routes, remembered until the
  host's version changes. Not a field in `/agents`, which every gateway on
  the path would have to copy. HostStatus embeds agentsAnswer.
- **Per-op policy is op metadata in one place**: setup mode's 503 is one
  huma middleware reading each op's metadata; the route table is not
  copied.
- **A coalescing batcher in the desk's transport**: calls in one tick to
  one host go as one JSON-array batch; each module owns its query; no
  central first-load document.
- **A failed subscription falls back to ACP's pushes** while the desk
  runs (it initializes again asking for them).
- **gwag changes, requested, not made here**: settable WebSocket
  deadlines (3 s and 5 s today), the embedder's origin check, a loud
  Register after the build, and a light core (the gRPC surface and
  OpenAPI ingest opt-in: gw/gat adds 187 packages to dun today, about 60
  then).
- **dundpeer: option B.** Its request types become a typed registry: each
  type with its Go request and response structs, its class (control or
  work) and its resend rule (runs again, or the reply cached), and a
  schema snapshot test (a committed file the test compares to the
  registry; a change to a type fails the test until the file is updated).
  No peer.rpc; peer.list stays a link request. No gat in dund for now:
  the `dun` binary is dund, the engine and `dun acp`, so gat's ~408
  packages would land in every engine. Stage 2b carries dund's proto
  frames on a link stream. Revisit gat in dund when dund is its own binary
  or its cost is measured; a light gat core (about 60 packages over dun's)
  makes it cheaper.

## The host-event hub (Carl 2026-12-27)

The review of the API stack (ARC-2, finding 3; "The API stack: gat's read
surface is the model", above): pushSide, pushModel and PushTrust each
walked every agent's ACP peers and sent to those whose initialize asked
(`wantsSide`). The list of who gets a host-wide push was worked out again
at each call, and a gat subscription would have been a fourth walk.

- **One hub** (internal/acpgw hub.go, Server.pushes): the three publish
  once, under a topic; subscribers register with the topics they asked
  for. `conn.side` and `wantsSide` are gone: what a connection asked is
  its registration.
- **Who gets what is unchanged.** An ACP connection registers at
  initialize, just before `Agent.initialize` adds it to the agent's peers
  (where the walk found it), and unregisters in the same deferred step
  that detaches it. Its initialize's `_meta["dunacp/sessions"]` asks for
  all three topics, as the one flag did. The same notes, in the order
  each was published.
- **Order across desks is now one order.** Publishes are serialized by
  the hub's lock; before, two pushes from two goroutines could reach two
  desks in different orders. Per desk the order is publish order, as
  before.
- **The slow-desk policy is kept**: send only queues (conn.send), a desk
  past connQueueBytes is dropped, a closed one's send does nothing, so a
  slow or closed subscriber blocks no publish. A future subscriber kind
  must keep send non-blocking: the hub calls it under its lock.
- **Tests**: the push tests (TestSidePushedAndListed, the model tests)
  unchanged; hub_test.go: register and the per-subscriber filter, a
  stalled desk dropped while another gets every publish, and through the
  gateway a desk registered at initialize, sent PushTrust's note, and
  unregistered on close, with a desk that did not ask sent nothing.

## gat in the gateway: the query model (2026-12-27)

Increment b of docs/notes/api-stack.md ("The API stack: gat's read
surface is the model", above), on gwag v2.12.0. Decided in building it,
where the plan left it open:

- **The namespace is `dun`, and only `dun.v1.op` is served**
  (`VersionedOnly`). gat renders each op twice by default, at `ns.op`
  (the latest version) and `ns.v1.op`. A hostless desk is a versioned
  bundle that may be older than the host: it names the version it was
  built against, so a later version changes nothing it reads. One way.
- **The query answers no `reset` and no `setup`.** They were fields of
  ModelAnswer that `/model` never sent; they are the push's
  (`modelPush` embeds ModelAnswer: the push's JSON is unchanged), so the
  schema says what the query answers.
- **No REST op.** huma gives each op a REST path; `/api/` passes the
  API's mux only paths under `/api/`, where no op path is, so `/model` is
  served once (the old route) and the op once (GraphQL).
- **gat sends `seq` as `Long`, a decimal string.** dund's seq is a
  uint64; the desk reads it as a number (below 2^53).
- **HostStatus embeds agentsAnswer whole**: a `/hosts` row now also
  carries `host` (the name the host calls itself) and always
  `rfdRevision` and `home` (empty for a host not reached). The hostless
  app's `/hosts` spreads the answer the same way, so it also passes
  `os`, which it dropped.
- **The desk generates with graphql-codegen's core, not its CLI**:
  `@graphql-codegen/core`, `typescript-operations` and
  `typed-document-node` (dev dependencies, about 45 packages), run by a
  vitest test over the committed SDL and the desk's `.graphql` files. The
  test is the generator and the staleness check, so there is one command
  and no config file. The CLI's loaders and watch add more packages for
  nothing the desk needs. `documentMode: "string"`: no graphql runtime in
  the bundle.
- **"The same tick" is one microtask checkpoint** (queueMicrotask): no
  timer, so no delay is added to a call; calls made after an await in
  another task go in another POST.
- **A desk's node_modules from before needs `pnpm install`**: the
  generator test imports the new dev dependencies, and bin/pre-commit.sh
  installs only when node_modules is missing.

## The side bar's facts in the model (2026-12-27)

Increment c of docs/notes/api-stack.md ("One log for the side bar").
Decided in building it, where the plan left it open:

- **Fields of the chat record, no new record type.** A session's cost,
  line, activity and next firing are facts of its chat; its loops are
  too (each fires into one chat). proto.Chat gains `attached`, `cost`,
  `line`, `activity`, `next` and `loops`; the push's own types are the
  model's (proto.ChatCost, proto.Firing, proto.ChatLoop), so the push,
  `/sessions` and the records say them one way.
- **`attached` says whether the four are said.** The gateway knows them
  live only for a session it has attached (pushSide's rows). A chat with
  `attached` and no `next` has none; a chat without `attached` says
  nothing, and its row keeps `/sessions`' values (a log's end). Without
  the flag the desk could not tell "none" from "not known".
- **Loops go on the chat they name, attached or not.** The host's list is
  every chat's `loops`.
- **A session no listing names gets a chat record for its facts
  (`FactsOnly`).** An attached session whose row the gateway skips (a
  review, a log past the newest `maxListed`, 200) and a loop's session
  with no row: the gateway source puts a row with
  `ModelSession.FactsOnly`, its facts on it. Such a row makes a chat
  record and no ask; another source's row of the session, not
  FactsOnly, decides as before (merged with AND). Without it the desk,
  which ignores `_dunacp/sessions` on a sidebar host, would lose what the
  side bar shows today. Not a host-level record of loops: the attached
  session's cost and line are a chat's facts, and a host record would
  hold one fact (a loop) in two shapes, the host's list and the chat's
  `loops`. Not `Listed`: a Listed row makes no chat at all, and it merges
  with OR, so it would take the ask from a session dund lists.
- **Only a dund that says it reads them gets them:
  `ModelReply.ReadsFactsOnly`.** An older dund derives a FactsOnly row
  as any row (an attached review that works would be an ask), and drops
  the chat's side bar facts. dund outlives the gateway (Carl's runs an
  older build while the gateway updates). The signal is in the model's
  own reply, which dund's model (hostmodel Store) makes: the follower
  reads it from the first reply of each follow, the same reply that
  brings a new epoch, so a dund restarted onto another build is read
  again at once. Not HelloReply: that is dund's build and upgrade, asked
  on another connection; not `schema`: a bump makes every reader read
  snapshots, and a new field is no bump. The gateway's `sidebar` is the
  reply's `ReadsFactsOnly`, so behind an older dund the desk applies
  `_dunacp/sessions`, as before. A put made between a dund's restart and
  the follower's first reply carries the old value; the follower's put
  on that reply replaces the source whole.
- **The desk's signal is the model answer's `sidebar: true`.** Set by the
  host's own gateway on every answer it makes from dund's (answerOf), so
  GET `/model`, the query model and the delta pushes carry it; relays
  pass the body through. A per-chat test (any chat `attached`) would read
  "older gateway" on a host with no attached session, and flip as one
  attaches. The schema gains `sidebar: Boolean`; the chat's fields are
  inside `body` (`JSON`), no schema change.
- **The desk keeps the last applied answer's value per host.** A gateway
  rolled back answers without it, and the desk applies the pushes again
  from its next answer. A reset keeps it until the snapshot.
- **The desk still asks for the pushes.** One flag
  (`_meta["dunacp/sessions"]`) asks for all three host-wide pushes; the
  desk needs `_dun/model` and `_dunacp/trust`. It ignores
  `_dunacp/sessions` where `sidebar` is set; d stops the asking.
- **The model's facts lag the push.** pushSide sends after 300 ms
  (`sideDelay`) and marks the gateway source, which is put 1 s
  (`modelPutDelay`) after a mark. Putting it on each push would build the
  source (the logs' listing, dund's list) up to three times a second in a
  turn. Left at 1 s; measure before moving it.

## The subscriptions and the desk's fallback (2026-12-27)

docs/notes/api-stack.md increment d; docs/dun-acp.md "The subscriptions
(as built)". The plan left these open:

- **modelDeltas' first message is the query's answer**, a snapshot or
  the deltas after `since`, from the same read. Not a reset on a
  snapshot: the desk would ask for the same snapshot again. After it,
  only what the push sends (deltas, reset, setup).
- **The gateway drops deltas it sent and resets on a gap.** The first
  read can be ahead of the follower's pushes, so a push can repeat seqs
  already sent. The desk's seq rule would skip them too; the gateway
  does not send what it knows is stale.
- **trustEvents' snapshot is JSON**, GET `/host/trust`'s body as that
  route sends it. One decoder for both (desk/src/tiles/hostsec.ts
  toTrust). Typing it would put the run, signed and sandbox views in the
  schema twice over with the route. The event is typed (keypart.Event).
  Revisit when e moves `/host/trust` to a query.
- **Neither is served in setup mode**, as `/model` and `/host/` are not.
  A desk in setup mode keeps ACP's pushes, which carry the setup note.
- **gat's deadlines are `readWait` (90 s)**, the ACP socket's write
  deadline: one number for a desk's sockets. gat's 3 s and 5 s are missed
  on the relay and WebRTC paths.
- **A stream is cut at 16 MiB behind**, not the ACP socket's 256 MiB: no
  replay goes on a stream, and the desk resubscribes from its seq.
- **`ModelAnswer` is exported**: huma skips an unexported embedded
  struct, so `modelPush`'s schema had no answer fields. The JSON is
  unchanged. huma's `$schema` link hook is off in newAPI: no REST op is
  served, and it cannot add its field beside ModelAnswer's `Schema`.
- **The flag stays on a host without `sidebar`.** `_meta["dunacp/sessions"]`
  brings exactly three pushes (sideTopics): `_dun/model` and
  `_dunacp/trust` have streams; `_dunacp/sessions` has none, and a host
  behind an older dund still needs it for the side bar. A second flag per
  topic would be a wire change for one case; the flag, kept there, is
  none.
- **A stream ends: the pushes at once.** Not after a wait to see whether
  it comes back: each moment without either is a moment a delta can be
  missed, and the read from the desk's seq closes it only once the
  pushes are asked. One resubscribe at once; then the events that can
  bring it back (an ACP connection opening, setup ending, a wake), no
  timer.
- **Trust events once, by their fields.** The push carries no seq, and a
  counter of the gateway's would reset with it. An event's fields name
  it: kind, at, ceremony, sub, name, key, request, detail.
- **The desk never read `_dunacp/trust` before d.** It does now, on both
  paths, for one consumer: the Security window reads its state again on
  an event.


## The mutations and the reads (2026-12-27)

docs/notes/api-stack.md increment e; docs/dun-acp.md "The mutations and
the reads (as built)". The plan left these open:

- **downstream is a query.** `_dunacp/session/downstream` changes
  nothing; the plan listed it with the mutations. One op kind per what
  it does.
- **A mutation takes one argument, `body`**: the old route's JSON body,
  or the ACP method's params plus `agent`. The desk sends the object it
  sent before, and an input type is the route's body type. A query takes
  arguments, as `model` does.
- **One query per usage kind**, not one `usage(kind)`: each kind answers
  another type (a figure, a chat's spend, the host's spend). Times stay
  RFC 3339 strings so the route's own parse checks them.
- **One mutation per update act**, each answering `UpdatesAnswer`, as
  POST `/updates/<act>` does.
- **The status is the route's.** An op's error carries the HTTP status
  its route answers (`opErr`, `extensions.status`), so the desk reads a
  404 as "gone" on either path. An ACP method has no status: its op says
  400 for a bad argument, 404 for no such agent, 502 for `dun session`'s
  failure.
- **delete waits for closeWith, up to the request**: the gateway's
  records are gone before the agent answers `session/close`, so a 504
  says "deleted" too.
- **Mutations coalesce.** gat runs a batch's documents in order, each with
  its own answer and error (serveBatch), so a mutation batched with calls
  made in the same tick runs after the ones before it. The slow ones go
  alone (`restartEngine`, `stopEngine`, `stopAll`, `deleteSession`,
  `startSetup`, the update acts, `setup` with `wait`): no other call
  waits on them. The update acts all go alone: `updatesCall` sends each
  act by one path, and `runUpdate` and `checkUpdates` are slow.
- **The desk reads an op's answer in the route's shape.** `routeShape`
  (gql/client.ts) leaves a null out and turns the named Long fields
  into numbers, so `toUsageTotals`, the updates panel and the setup row
  read either path's answer unchanged. One reader per answer, not two.
- **Inputs are fields, not embedded structs.** gat's in-process call left
  `liveAnswer`'s embedded `PlanAnswer` fields unset: `answerPlan` takes
  `planAnswer`, the same fields flat. To be raised with gwag's owner.
- **e's rest: the other writes moved** (2026-12-27, "The other
  writes" below). They were routes for a first step; they are ops now,
  each with its desk callers.

## Recent per section: a line and a window (Carl 2026-12-27)

Carl: "recent isn't global, and searching for it is redundant with ctrl+k
-- What I wanted was something like under each folding section, the
recent list, and it's not a list, but a "Recent (count)" and you could
click on it which would open a tab window with the recent in a
searchable manner under that section". He approved the layout and the
window. docs/product.md principle 12, "Pinned, active, recent";
docs/dun-acp.md "The side bar (as built)". The Recent pane, its search
and its All sessions · N are gone. Needs you, Working and Waiting on
others each end with "Recent (N)"; a click opens that section's Recent
window (`nav/RecentWin.tsx`, `store.openRecent`). Which rows are Recent
is as before (`tiers.ts`); only where they show changed. Decided while
building, listed for veto:

- **A row's Recent is the section it was last seen in on the bar**
  (`Tiers.leftOf`, set by `groupedNav` on each draw, for the page's
  life). An answered ask that is cleared with the answer leaves from
  Needs you: Needs you's. An answered ask whose session goes on is
  back in Working first (answering is use), so when it later clears it
  is Working's. A pinned row counts in its state's section (needs you,
  waits on another, else Working). A row the desk never saw in a
  section (a reload, one first seen cleared) takes its state then:
  waiting on another, Waiting on others'; else Working's. No state file:
  the places were the page's already ("The places are the page's",
  above), and the fallback puts every row in one Recent.
- **Pull back puts the row in Active** as the newest (`tiers.touch`, as
  opening it does), so it shows in its state's section. From Needs you's
  Recent that is Working (or Waiting on others): Needs you holds only
  what waits on the person, and pulling back does not make a row wait.
- **Waiting on others always shows** (with sessions on the bar), for its
  Recent (N): "the place stays" wins over "an empty Waiting on others
  says nothing worth its room" (above). Before any session, no section
  has the line.
- **One window per section** (`recent:<section>`), as Usage & Cost is one
  per host; a second click shows the open one.
- **The window draws the bar's row**, with Pin (Unpin for a pinned one)
  and Pull back at its right, primary last; the row's hover pin and ⋯
  are hidden there (its acts say them). It draws no ask tree under a
  row: the tree shows once the row is opened or pulled back.
- **The window and the bar read one model** (`nav/bar.ts` `useBar`) and
  share one in-use (`tiers.ts` `useInUse`): the pointer on either holds
  the rows on both, so a row does not move under the pointer in the
  window either. Each calls `place()` on its draw; a second call with
  the same rows changes nothing.
- **Answered queue items with no session row are not in any Recent**:
  they were not in the pane either (it listed session rows only).

## dundpeer's typed request registry (api-stack f, 2026-12-27)

docs/notes/api-stack.md increment f; docs/multi-host.md "Request types".
Carl chose option B: no gat in dund for now. The plan left these open:

- **peer.hello has its own class, `hello`.** It is neither control nor
  work: dispatch answers it in the read loop, with no slot and no kept
  reply (decisions.md "The peer link", b). Calling it control would make
  the registry say a cap it does not count against.
- **A name the registry lacks is work, its reply cached**: what every
  type outside the old control map was. It is answered "unknown request"
  once.
- **One registry, filled at init.** Each type is a package var
  (`NewRequest`, `NewStream`) beside its structs; a name declared twice
  panics. A test's own types (test.echo, echo) are its binary's alone.
- **The snapshot is its own package**, internal/dundpeer/peerschema,
  importing the packages that declare types (dundpeer, hostshare). A
  test in dundpeer would render its test types; one in hostshare would
  be hostshare's. A new declaring package is imported there by hand: a
  test runs no `go list`.
- **One way per concept.** `Manager.Handle` takes a `Handler` made by
  the type (`t.Handler(f)`), for requests and streams: `HandleStream`
  goes. `Link.Call` and `Link.OpenStream` become unexported
  (`Request.Call`, `StreamType.Open` call them); no caller outside
  dundpeer sends a step at a time. `Link.Serves` takes a declared type.
- **A stream's messages are named, not typed on the wire.** share.http's
  are tagged bytes ('H' and a respHead, 'B' and bytes, 'E'); the
  registry lists them, with respHead's struct, so the snapshot shows a
  change. `Stream.Write` still takes bytes.
- **Notices are not declared** (`link.ping`, `link.drain`, `fwd.*`
  notices, `st.data`, `st.close`): they have no class or resend rule.
  The wire tests pin their bodies.
- **Decoding.** No body is the zero request (peer.ping from a test sent
  `null`, an old one may send none); a body that does not decode is
  refused with the decoder's error, as fwd.open and st.open did; a
  stream head with `<type>: <err>`, as share.http did. A reply that does
  not decode is the caller's error. hostshare's provider toggle ignored
  a bad share.list reply before; now it answers 502.
- **The wire proof is literals.** TestWireUnchangedForAnOldPeer and
  TestWireUnchangedForShares were committed first (f854bcec) and passed
  on the code before the registry; the registry's commit changes only
  their calls into the API, not one frame.

## The other writes (2026-12-27)

docs/notes/api-stack.md increment e's rest; docs/dun-acp.md "The other
writes (as built)". Each was checked for what an op cannot carry: bytes,
an upload, a stream, the calling connection, a body it streams.

- **Moved**: `/agents/{refresh,default,follow,install}`, `/setup-model`,
  `/edit-model`, `/providers/bless`, `/host/{upgrade,hide,model-check}`,
  `/host/trust/{ask,approve,deny}`, `/mcp/*` PUT and DELETE,
  `/projects/{mark,unmark,status,new}`, `/shares/use` PUT and DELETE,
  `/push/subscriptions` POST and DELETE, `/plans/living/{poke,pause,raw,
  script}` POST, `/artifacts/chat` POST, `/resolve`. Each reads a small
  JSON body and answers JSON; one function per route and op.
- **Trust moved, the check unchanged.** The route and the op call
  `hosttrust.Service.Approve` with the same `canon`, `sig` and `device`
  bytes: the system's approval of the draft's sha256 by that device
  (`Approved`, from the system log), then trust's check of the device's
  signature by its pinned key and scope. The op carries the bytes as
  base64 strings, decoded as encoding/json decodes the route's `[]byte`.
  The gate before either is `s.gate` (origin, token). Nothing the route
  checks is skipped: a test refuses no approval, an unpinned device,
  another key's signature and another canon on both paths.
- **Stay routes: the offers relay** (`/shares/offers` PUT,
  `/shares/offers/check`, `/shares/offers/<kind>/<name>` DELETE). The
  gateway passes the body to dund's share listener and its status and
  bytes back without reading them; an op would declare dund's types in
  the gateway.
- **`/host/sandboxes` has no write.** GET only; nothing to move.
- **modelCheck is a query, resolveRefs a mutation.** model-check asks a
  provider and changes nothing; resolve opens previews.
- **Optional stays optional.** huma makes a field without `omitempty`
  required; a field the route takes absent carries `required:"false"`,
  so the function behind both refuses it in the route's words (setup-
  model's `url` and `key`, bless's `provider`, shares/use's `scope`,
  push's `keys` and `host`, living's `session` and `key`).
- **An unbounded tree is JSON.** `/projects`' tree has no depth bound and
  a GraphQL selection has one: the projects ops answer `projects` as
  JSON, the rest of the answer typed.
- **A 204 is `{saved: true}`.** An op answers a type; the MCP and push
  routes' 204 is `saved`.
- **An exported embed.** huma leaves an unexported embedded struct out of
  the schema: `detectAnswer` became `DetectAnswer`, so the agents ops'
  answer has `defaultAgent` and the rest.

## trust: approvals carry the request's fingerprint (Carl, option 1, 2026-12-27)

agentkit v0.55.0-rc.1 call-out 9: a fresh approval through any Policy
must carry `Decision.Fingerprint`, the request's, unless the Policy is a
`CodeOnlyPolicy`. docs/dun-acp.md "A run".

- **Chosen: the desk shows it and sends it back** (option 1). `RunView`
  carries `fingerprint` and `fresh` (`Authority.FreshNeed`, rc.2: the Policy alone, under the caller's ctx). The Security
  window shows "request code K7Q2AB" beside the run it approves, in both
  the device's and the split key's window. The approve sends it, on the
  op `approveTrust` and the route `/host/trust/approve` alike: both call
  `trustApprove`, then `hosttrust.Service.Approve`.
- **Never looked up by dun.** The gateway passes the desk's fingerprint
  as it came. Filling it in from the pending request would pass every
  approval and check nothing.
- **Not `CodeOnlyPolicy`.** It would drop the check for every run.
- **Not in the signed canon.** The device signs the system's approval
  (request id, grant sha256) and the grant itself: both name the one
  request already. The fingerprint binds a bare code to a request, and
  dun-acp takes no bare code. agentkit's grant canon is agentkit's.
- **Refused in plain words.** `trust.ErrFingerprint` is 409 "the code
  doesn't match this request"; the run stays pending.
- **The desk reads `fresh`.** It sends the fingerprint when `fresh` is
  `code+fingerprint`, and shows it whenever the run has one. An older
  gateway's run has no `fresh`, so its approve carries no `fingerprint`
  field, which that gateway's schema would refuse.
- **Waits**: call-out 1 dropped `Hooks.PendingTTL`. hosttrust takes
  agentkit's per-kind default; a run waits 30 minutes, as before. No dun
  doc promised a wait.

## Proposals show a text by its type (Carl 2026-12-27)

Carl: "Okay, proposals, I wanted file types, but asking for a html view,
there are three options, a proxy server, a iframe to the proxy, local
native browser to the proxy, and on the proposal, why not just the file
with the mime? I thought we had a way to view the html proposals." An
agent asked for an HTML view of a proposal offered a server or a
browser. The text is in the desk already; it was shown as a `<pre>`
whatever it was. docs/plan-format.md "Proposals"; docs/dun-acp.md "The
desk's proposals".

- **One mapping, by MIME type, else extension** (`desk/src/artifact/kind.ts`
  `textKind`): text/html, .html, .htm → html; text/markdown, .md,
  .markdown → markdown; image/svg+xml, .svg → svg; else text. A
  proposal's artifact (planfile.Artifact) records name, link, version and
  text, no MIME type, so the name decides today. The artifact window, a
  chat's file tab (ResourceWin FileTop) and the proposal read it.
- **A name with no extension is text.** The artifact window drew it as
  Markdown before. A text is used word for word; rendering it could hide
  what is sent. Listed for veto.
- **A page: the preview's frame, no network.** `preview/frame.tsx`
  `SandboxFrame` is the one frame (the preview and a proposed page):
  sandbox `allow-scripts allow-forms allow-popups
  allow-popups-to-escape-sandbox allow-modals allow-downloads`, no
  allow-same-origin, so an opaque origin; `referrerpolicy=no-referrer`.
  A proposed page is srcdoc with, first (after its doctype), `<meta
  http-equiv="Content-Security-Policy" content="default-src 'none';
  script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:
  blob:; font-src data:; media-src data: blob:; form-action 'none';
  base-uri 'none'">`: its inline scripts and styles run, images, fonts and
  media load from data: and blob: only, nothing fetches, a form posts
  nowhere. Not blocked: the page navigating its own frame, and a link the
  person clicks opening a window (allow-popups, as the preview).
- **Its height.** A script after the page posts its height to the desk;
  the desk takes a number only, only from that frame's window. The frame
  is that tall up to 70vh, then the page scrolls inside it; 24rem before
  the first message. On a phone a fixed 60dvh: one box scrolls, never a
  frame that grows with the page under the finger. A drag of the frame's
  bottom edge sets its height and wins over later measurements (Carl
  2026-12-31): no higher cap, at least 8rem, kept for the page until the
  desk reloads; no grip on a touch screen, where a drag fights the
  chat's scroll; there the page's name opens its window. A window whose
  content is the page fills its free height with it (artifact.css
  fillPage), never the inline size.
- **An SVG is an image**: an `<img>` of a data: URL, so its scripts do
  not run and it is never in the desk's DOM. Other images: an artifact
  carries text, not bytes, so they show as text.
- **Source and back.** A drawn text has a quiet "Source" at its head's
  right, before "Open in a window"; it shows the text as before, and
  "Page" (an SVG: "Image") draws it again. Drawn is the default.
- **The diff is the source's.** "Changed" and "The version before" stay
  text: a diff is of the text.

## A resource's tab on a phone: the resource or its chat (Carl 2026-12-27)

Carl, with a phone screenshot of 3col-mockup.html's tab: "I can't get a
full screen viewing of the artifact ... I can't enlarge it so it's stuck
tiny. Header has way too much padding, perhaps tabs of artifact or
chat." At 390 wide the tab stacked the name line, the preview's bar
(reload, path, a dashed "snapshot" chip), the page in a ~30px strip, the
version line and "Chat about", then the chat. docs/dun-acp.md "A
resource's tab"; docs/product.md "Every resource is a node".

- **Two tabs, the resource first**: its name and Chat, as the ask's
  phone view has Artifact and Chat (ArtifactView PhoneArtifact; the same
  `artTabs` look). The resource fills the height under them.
- **One line over it**: the main chat's name › name · version line, ↻ at
  the right for a file. Four rows became one.
- **No "snapshot" chip** (no chips): its fact, the relay's page loaded
  once, is the line's "loaded once" and ↻'s title.
- **The page's viewport is not rewritten.** A frame's viewport meta is
  not applied by a phone's browser, and the desk allows pinch-zoom, which
  zooms the desk with the frame in it. Rewriting the page would change
  what was proposed or written.
- **The desktop is unchanged**: its tile is resized by the person, and
  the resource and the chat fit one above the other.


## A file's chat edits the file; a discussion's brief is its system prompt (Carl 2026-12-27)

Carl, on the phone, in "Chat about 3col-mockup.html": "chatting has a
large message that should be loaded as a part of its system prompt (and
we should be able to see it, but collapsed)" and "the subagent doesn't
think they can edit the file, super annoying". The chat had said it
could not edit the file, "I stage changes as proposals", and sent a
dark-theme change to its parent; nothing was written.

- **What blocked the edit: the brief, one branch.** An item's discussion
  had the write tool and no rule against the file. Its brief
  (`harness/discussitem.go` `itemBrief`) told a referenced item's chat
  (made "refers to": the parent only named it) "Your parent did not
  write it, so you never edit it", and to stage every change with
  `dunctl propose`. That branch is gone: either kind's brief says to
  change the file itself with write. The person's request in the file's
  own chat is their approval for that file alone (docs/product.md "The
  file's own chat edits it").
- **What stays proposed.** Another file, and an act that cannot be
  undone (publish, send, delete): `dunctl propose` from an item
  discussion still goes to the parent (`reviseToParent`), which proposes
  it to the person. A propose of the item's own file is refused, naming
  write: one way to change it.
- **The parent hears of each version** as before (`noteItemChange`: the
  file's sum changed over a run of the discussion; a wake when its step
  is open, quiet otherwise).
- **A stale write is refused** (`withItemGuard`, in the dispatch inside
  the tool events, so the refusal shows as the call's result). The
  engine keeps the file's sha256 as the discussion last read or wrote
  it; a write when the disk's differs, or before any read, is refused:
  "changed since you last read it: your parent or the person wrote it
  meanwhile. Read it again, then make your change on the text it has
  now". A missing file takes any write. Only write is guarded: a shell
  command's edit is not seen, and the brief says not to use one.
- **The brief is the system prompt's, for every discussion**
  (`startDiscussion`: step, item, your ask, review). `Config.Brief` is
  appended right after the sub-agent's core section (`profiles.go`
  `system`), so it is in the fixed prefix and the same on every request;
  a resume sets it again from the record (`agentRecord.SystemBrief`,
  `Prompt`). The first message is `discussKickoff`, "[dun] The person
  opened this chat.", a tagged line the desk draws quietly. The run
  still starts at the spawn: the desk's Discuss with no words needs the
  chat's opening lines.
- **How the desk sees it: the session's first update, one way.** The
  engine says it once at the spawn (`ChildHost.Brief`, a `brief`
  notification on the child's session, kept in dund's log), and its
  history leads with a `brief` item read from `agent.json`
  (`History`, `SessionHistory`). The bridge sends both as a
  `user_message_chunk` marked `_meta["dunacp/instructions"]: {kind:
  "brief"}`, the mark a project's startup instructions carry; the desk
  folds it to "Brief · N lines" (`SessionTile`), and does not fold the
  first message as the parent's brief then. Not chosen: a `_dun/discuss`
  answer field (the desk shows a sub-agent's chat opened from the side
  bar too, which never asks discuss).
- **Old discussions** (no `system_brief`) keep the brief as their first
  message, folded as before; their resume adds nothing to the system
  prompt.
- **ux walks**: the scripted model reads the brief from the system
  prompt's "# Your brief" (`tools/ux` `firstUser`), the kickoff is the
  brief's turn (`briefTurn`), and `ux check` reads a transcript's brief
  from its `agent.json` (`systemBrief`).

## The phone shell (Carl 2026-12-27)

A review of four phone walks at 390x844 (Lenny, George and Ives on the
pictures alone) scored every flow at or below +1, and "Artifact and its
chat" at -2 from all three. The same defect came back screen by screen:
a page squeezed to a 26px strip under four rows, a file's name four times,
status rows that come and go, list rows as tall as buttons, a scroll in a
scroll. Root cause: there is no phone shell. Phone.tsx draws one bar and
gives the rest to the window, which stacks its own rows, sets its own
scroll and picks its own heights against a global 44px floor. Nothing
owns what may sit above the content, so each fix trims one screen and the
next repeats it. Carl accepted the proposal ("looks good") and its
recommendations Q1-Q9. docs/dun-acp.md "The phone shell" is the rules;
docs/graphs/phone-shell.yaml the diff.

- **One layout**: bar 44px, tabs 40px when a thing has two or three
  views, content (one scroll owner), foot (the composer or the verdict's
  buttons). At most 84px above the content. Each kind of extra has one
  place (docs/dun-acp.md "Where each extra goes").
- **Q1.** No strip of a chat's resource tabs on the phone: the panel's
  Resources, the menu's Windows and the swipe along the bar switch. Two
  resources are two taps apart, not one.
- **Q2.** + leaves the bar; it stays at the menu's top. The title gets
  about 195px at 390 (21 characters). Search stays. Reverses part of the
  2026-12-10 call ("search and + in there").
- **Q3.** One entry to a screen's meta: Info holds who and where,
  settings and usage. The title's parent part goes up; the rest does
  nothing.
- **Q4.** What waits on the person is the panel's only. Info's dot means
  the connection: reconnecting or ended.
- **Q5.** The composer is on a resource's Page too: type the change with
  the page in view and watch it reload. 84px less page.
- **Q6.** `--row-1` 28px for rows a person scans, `--row-2` 40px for rows
  picked and tabs. 28 is to be recorded as the phone's compact variant
  in the design canon (IodeSystems/doc design.md; that repo's change).
- **Q7.** The proposal's mockups were hand HTML, for this decision only;
  the graph's nodes carry real-component renders.
- **Q8.** A proposal's foot: Reject left, Approve right; Withdraw in Info.
- **Q9.** Sheets cover the composer: one rule for every sheet.

The architect's review then set the seam; it keeps the regions, the
sizes, where each extra goes and Q1-Q9:

1. **One window view contract** (title, parent, mark, Info rows, view
   tabs, content, foot) drawn by two frames, the phone's Shell and later
   the desktop's Tile. Each window renders its frame in its own scope;
   the frame comes from context. Phone keeps the bar's fixed parts
   (menu, search, Info, the panel, the swipe). `framed` is a
   `Record<Win["kind"], …>`, so tsc fails on a kind left out.
2. **The chat splits** into ChatLog(skey) and ChatComposer(skey or a
   chat not made yet). The draft and its attachments live in drafts.ts
   alone, its one writer; the foot takes a composer bound to a chat.
   AskFullView's own composer (artCompose) goes when that window moves.
3. **ResourceWin is the one owner** of a resource and its chat;
   ArtifactView and AskFullView fold into it later.
4. **A framed root is marked `data-shell`**: the global 44px floor and
   its exemptions stop under it. No big-bang delete.
5. **Every menu and popover is a Sheet** on the phone, portaled; each
   overlay's fate is listed now.
6. **One ViewTabs** (roving arrow keys as WeightTabs, each view's scroll
   kept, every view mounted) for the Shell and the Sheet, later MCP and
   Debug. Window tabs are the desktop tile's strip only.
7. **The keyboard up** hides the tabs; a phone on its side shows the bar
   and the foot only.
8. **Graph before change**: the phone as it is drawn in desk-layout
   (the intent's missing finding), the change in phone-shell.yaml.
9. **Enforcement where text decides it**: a CSS ratchet (dashed borders,
   raw colours, sticky or fixed, `.phone ` selectors outside shell.css,
   `store.phone` reads outside the frames) that fails when a count rises,
   from the first step; a region test that renders the Shell with a
   kind's view; a 390x844 walk that measures the regions in a real
   browser.

The first increment is a file's window on the phone: the parent in the
bar, Page · Chat, the version line as the content's first line, reload
and "loaded once" in Info, the chat's composer in the foot on both views
(one draft per chat, before the chat exists too). Proposals and questions
keep the old phone layout until phase b. The panel is on a file's window
in that step, so its Resources is how a phone switches between a chat's
resources, and a file's window has no strip (Q1 for files first).

Not the shell's: text dun records for the person (an ask id like pa1, a
brief, "queued" that never clears) reaching the screen is its own class
and needs its own owner.

## No confirmation for a reply that asks nothing (Carl 2026-12-28)

Carl: "smaller asks end up having an 'accept' crap to it, like if I said
'hello, how are you', it ends up with a confirmation item?"; then "I can
understand large asks, and questions that need significant answers or
take research to keep track of them, but not every statement needs a
confirm that it is resolved, sometimes, it's just refinement."

The cause: the main agent's prompt rule (`plansvc.YourAsksLine`) said
"as you read each message of theirs, record what it asks of you". A
model read "how are you" as a question: `dunctl asks add --kind
question`, then `asks set --state answered`. An answered item's dot is
"check" (`hostmodel.dotOf`), which is a need: the chat's ask reads "1
needs you" with "check", and the item waits on Accept. No other path
makes an item: a plain chat with no item derives to done with no need.

The rule:

- **One owner, one signal.** The main agent decides, at its recording
  call, by what the message asks of it. An item: a request for work (it
  has a done when), or a question whose answer is significant or takes
  research. No item: a greeting, thanks, a small statement, a question
  the reply answers. A refinement of an open item (a follow-up that
  adjusts it) is `--refines <id>`, folded into that item, never a new
  one; a refinement with no open item to fold into records nothing.
- **Accept stays** for what is tracked: the person's last word on a
  large ask or a researched answer is unchanged.
- **Not a store rule.** dund cannot tell "how are you" from "why is CI
  red?" by its words; a keyword list in dund would be a second reader of
  the person's words, which "Recorded live" rejected. The store keeps
  checking what it can check: the quote, the kind, the done when, the
  evidence.

## Browser scripts: allow all, per window or always (Carl 2026-12-28)

Carl: "Both. go". `browser_eval` was asked on every origin not allowed
for the site, so an agent working across sites asked again at each one.

- **Per window.** The script ask gets a third answer, "Allow all sites
  in this window": the window runs the asking session's later scripts on
  any origin unasked, until it closes. The grant names the session
  (`bwin.scriptAll` is its owner key), so a session the window is given
  to later is asked; another window is asked. In gateway memory, like
  "Allow for this site" (`bwin.scriptOK`).
- **Always.** A setting, "Agents may run scripts on any site", off by
  default. The desk shows it in its settings (Keyboard shortcuts,
  System…), a row per host, with one line on what it exposes. Where it
  is stored: superseded the same day by "Only the person turns on
  scripts on any site" (below); it was `scripts_any_site` in the
  gateway's `browser.json`, which anything with the token could write.
- **Loopback** origins are not asked: the agent's own dev server is the
  common case, and an agent able to run a dev server already runs code
  as the person there.
- **Unchanged:** the POST-to-a-new-origin ask (no script grant skips
  it), the read and screenshot guards, the ask's warning on a filled
  guarded field. Unasked by the window grant or the setting with a
  filled guarded field on the page, the strip says so in one line (no
  ask): the person learns it without being stopped.
- **Order.** The ask is a ChoiceList (rows stacked, primary first,
  Refuse last and muted), so a third Allow does not crowd a phone: Allow
  once, Allow for this site, Allow all sites in this window, Refuse. No
  "More": no ask hides answers behind one today. The old doc text
  ("Refuse on the left") described the buttons before ChoiceList.

## Only the person turns on scripts on any site (Carl 2026-12-28)

Carl: "Yes". Anything with the gateway's token could `PATCH
/browser/settings {"scriptsAnySite": true}`, and an agent runs as the
gateway's user, so it can read the token: it could turn off the
`browser_eval` ask for itself. AGENTS.md "Approvals are the person's":
turning it on is the person's act, provable as such; turning it off is
anyone's.

- **The person's proof is the system change**, the owner sandbox
  loosenings and minimums already use (docs/relay.md "Every change is
  approved"): op `set`, subject `browser.scripts.<HostID[:16]>`, value
  `{"on": true, "request", "summary"}`, signed by the desk's device key
  and approved at that host with the passkey or the code. A device key
  never leaves the desk, and the code or passkey is the person's, so no
  token, host key or agent can make one. No second approval system.
- **On is read from the log, not a file.** The gateway's setting is the
  log's folded value (`LogState.Settings`: only device-signed,
  host-approved changes reach it). `browser.json` no longer holds it, so
  writing that file turns nothing on.
- **Off is a local record.** `PATCH {"scriptsAnySite": false}` writes the
  grant's request id to `browser-scripts.json` in the gateway's home (a
  state file: dun's record, not the person's setting) and to memory. A
  later grant has a new request id, so it is on. Off by a system change
  instead would make an agent unable to turn it off.
- **What stays open** (docs/security.md "Known gaps"): a same-user
  process that deletes `browser-scripts.json` and restarts the gateway
  turns a grant the person gave and turned off back on. It cannot make a
  grant. A same-user process can also replace the gateway's binary; that
  ends only with exec in a sandbox. The window's own asks (once, site,
  window) are answered over the window's connection with the token: a
  separate gap, not closed here.
- **Not the trust run's fingerprint.** The fingerprint binds a request
  the gateway filed to the person's approval of it. Here the desk drafts
  the change itself, as with a sandbox loosening, so there is no
  gateway-filed request to bind.
- **No system, no on.** A host in no system has no log to prove the
  person's word: its row is shown off and cannot be turned on. "Allow
  all sites in this window" still works there.

## agents.max in the desk's settings (Carl 2026-12-28)

Carl: "setting agents.max in the system settings."

- **The row.** "Sub-agents at once", a row per reachable host in the
  desk's settings (Keyboard shortcuts, System…): the value, where it
  comes from (Default / Set here / `DUN_AGENTS_MAX` in the host's
  environment), a number, Reset to default, Save. The env var wins over
  the file, so the row shows it read-only with that reason.
- **One writer.** The gateway's `POST /nudges` calls `harness.EditNudge`,
  the code `dun nudges set|reset` runs (moved from cmd/dun into the
  harness for it). No second JSON writer. The route takes `agents.max`
  only: a knob the desk does not show is not set from the desk.
- **1 to 16.** The registry has no bound (0 is read as 1). 16 at the
  route: each running sub-agent is a model stream and a process, a
  session holds twice agents.max, and past 16 one box's model or memory
  is the limit. `dun nudges set agents.max 32` still sets more.
- **New sessions.** dun reads config.json at its start; a running
  session keeps its value. Re-reading per spawn was not done: every
  knob is read once (`Config.Nudges`), and one knob read two ways is a
  second path. In a running session, `/limits agents N`.

## Joining from the app's address (Carl 2026-12-28)

"Won't let me join the https://beta.dun.iodesystems.com due to the hex
matcher?" Join one I have took only `https://<label>.<apex>`; people
know the apex. And Add a device on a page off the system's origin (an
apex that still keeps a system, a gateway's own address) showed that
page's address and no QR: an address Join one I have refused.

- **Add a device always shows the system's own address.** The desk has
  the system's label and its relay's address; the origin is
  `<label>.<the relay's host>` (`systemAt`), as the relay's
  `/relay/info` `system_origin` says. The link and QR are the same on
  every page. A relay at an IP address has none: the dialog says why and
  shows the address and code apart.
- **No nameplate-to-system lookup at the relay.** Nameplates are 1, 2,
  3…: a lookup would list which systems are pairing now, by label, to
  anyone. On an open relay the relay does not know a nameplate's system
  at all, so it would have to be told. And the nameplate would leave
  another origin. The apex is refused in plain words instead: open Add
  a device on a device already in the system; its link or QR has the
  system's address.
- **Error words name what to paste**, never "<32 hex>".

## A slow host is not a lost one (Carl 2026-12-28)

Carl: "delayed messages and slowness when reloading sessions": a reconnect
loop with a host on an older gateway (v0.26.0-rc.2.dev.682), through the
relay and WebRTC. This machine's gateway logged "a device is on the
direct path over WebRTC" 104 times in 3 h, every 15 to 70 s.

- **Lost is a transport's end, never a late reply.** docs/relay.md "What
  counts as lost" lists every case. A stream inside the tunnel (an ACP
  connection, the subscription socket) has no dial bound and no pong
  bound of its own: the tunnel delivers its answer or closes it. An 8 s
  dial bound on a tunnel stream made a host slower than 8 s unreachable,
  each retry adding a connection, each opened one reloading sessions.
- **Liveness from bytes.** WebRTC's 3 s "disconnected" rule gives way to
  any message received meanwhile; the host's acks (within 50 ms of a
  frame) say the link is up while its answers are slow.
- **A renegotiation needs a network change.** `navigator.connection`'s
  `change` fires on every move of Chrome's `rtt`/`downlink` estimate;
  each renegotiated a working WebRTC channel. Only `online` and a change
  of `connection.type` count now.
- **Flapping backs off.** A WebRTC connection counts as a success after
  60 s up; a shorter one adds a failure, so the retry wait doubles.
- **A move is not an open.** A path switch resumes the session and
  reports the path only; the unlock, sync and `/_sys/paths` run when the
  tunnel opens (or its session is new).
- **One line on the host:** "slow to answer (N s)" while open and
  unacknowledged past 5 s; "Lost: redialing" once an open tunnel redials.
- **Compat.** Desk only; no gateway change. The older gateway acks
  frames and resumes sessions as dev does (securelink v0.53 and v0.55
  have the same resume and ack code).
- **Proposed, not built:** per-stream flow control in the tunnel's mux, so
  a large replay on a slow path does not hold other streams' frames
  behind up to 16 MiB in flight.

## A session's tree folds its finished items (Carl 2026-12-28)

Carl: "I'm guessing that the working list shows working/recent idle
sessions, and it shows their plans underneath them? These plans can get
long, and done items stack up - I'd prefer if we had a sub fold for
recent plan items (x) -- and we always showed the blocked on you and the
working ones."

Before: under a row, an ask's tree (`nav/asktree.ts`) listed every step
of its plan in plan order, done and dropped ones too, then the chats it
started; today's tree (`nav/tree.ts` `sessionTree`) every tracked step
and sub-agent. A long plan's finished steps came first and pushed the
working one down.

The rule (docs/product.md principle 12; docs/dun-acp.md "A tree folds
its finished items"): a tree shows its live items (needs the person, or
works), in order; the rest go in "N more" at the level's end, shut,
opened in place, last update first. Decided while building, listed for
veto:

- **Live is the icon's word** (`stepActivity`: waiting, working,
  plan-working). A step blocked on another is not live: it waits on
  neither the person nor the agent. A finished item with a live item
  under it shows, so nothing live hides.
- **One line per level**, not one rolled up at the top. Rolled up, a
  done sub-step would show at the top level, away from the step it
  belongs to, and the top line would mix depths. Per level, a nested
  line draws only once the person opens that level (nested levels start
  shut), so the open tree has one line.
- **Last update** is what the desk reads: a chat's record's `updated`, a
  step's runner's, else its `started`. dund sends no step close time;
  with no time, later in the plan first. Adding one to `/plans` and the
  model is a host change, not made here.
- **Open or shut is page state** (TreeRows.tsx `folds`), as the tree's
  own is: not config, not a state file, gone on reload.
- **A step that finishes moves into the line** at once. The bar's
  in-use hold (`tiers.ts` `useInUse`) does not reach tree items.
- **"N more", not "Recent (N)"** (the coordinator, 2026-12-28, on the
  first walk's shot): the tree's "Recent (2)" sat right above the
  section's "Recent (13)", one word for a fold in place and a window.
  The tree's line says "2 more".
- **A section's Recent (N) is not drawn at 0** (same review). It was
  shown at 0 "so its place stays" (Recent per section, above); a line
  that opens an empty window is noise. Waiting on others, shown "for
  its Recent (N)", is not drawn with no row and an empty Recent. This
  reverses that entry's "Waiting on others always shows"; veto
  restores both.

## A tab's menu (Carl 2026-12-28)

Carl: "Dun needs a context menu on the tabs -- rename, close, etc."

Before: a tab selected on a click, dragged, and closed only by the
tile's × (the active tab). Renaming was the side bar's, for sessions
only. The desk had one context menu, the side bar row's, built inside
`nav/SessRows.tsx`.

The rule (docs/product.md F15 "renames the chat", principle 11;
docs/dun-acp.md "A tab's menu"): a tab's menu lists what applies to its
window, only actions the desk already has, plus Rename. Decided while
building, listed for veto:

- **One menu.** The row's menu box, keys and Rename field moved to
  `forms/Menu.tsx`; the side bar rows and the tabs both use it. Its
  items come in groups with a gap, no divider (desk rules).
- **Rename of a chat is the session's** (`renameSession`): the tab and
  the side bar show one name. **Rename of any other window is a desk
  label** (`Win.label`), saved with the desk: desk state, not
  config.json, not the host's.
- **Order**: the window itself (Rename…, Pin, Copy), where it is (Pop
  out, Maximize, the moves), closing (Close, Close other tabs, Close
  tabs to the right). Closing last; not red: a closed chat keeps
  running.
- **"Move to a new column"** is the desk's right edge, the drag's edge
  drop; a split of the tile itself is left to the drag. Moves up and
  down are not offered: the brief named left and right; veto adds them
  (`wm.neighbor` with k, j).
- **Long press on touch** opens the menu when the finger lifts without
  moving; a long press then a move is the drag, as before.
- **Not offered**: a pop-out's own tab, the phone's recents (cards, not
  tabs). Clearing a label: rename it to its old title; no "Reset name"
  item yet.

## Scrollback loads and lets go both ways (Carl 2026-12-28)

Carl: "Why can't I scroll back -- dun seems to cap my back scrolling (it
should dynamically load (and unload))". docs/dun-acp.md "Long sessions"
and "Session logs as built".

- **The cap was the reload.** A gateway restart, or dun's process exiting
  (an upgrade moves sessions), brings a session back by `session/load`;
  the gateway took dun's replay as the log and started its file over with
  it. dun replays its store, and a compaction drops the turns it folds
  from the store (decisions.md "Compaction is always reported"). After a
  compaction and a reload, the earlier turns were gone from the gateway's
  log, so the desk's "earlier" had nothing to page. The desk's paging,
  its observers and the phone shell's scroll were sound: on the code
  before this change, `tiles/scrollback.test.tsx` walks a 600-entry
  session to its first item in each frame, all 600 rows rendered.
- **A reload no longer drops the gateway's log** (`internal/acpgw`
  `earlier.go`): the saved log up to the newest tool call (by id), else
  person's message (by text), that dun's replay also has, then the replay
  from there. What the gateway saw stays; what dun did while it was away
  comes from dun. Not in dun then: its store is the model's context, and
  the folded spans it writes (`<session>.folds/*.md`) are text, not
  replayable items. No "N turns were compacted" line: the turns are shown.
  The splice is a stopgap: the next entry moves the history into dun, and
  its increment 4 removes the splice.
- **The desk renders a bounded window both ways** (`logwin.ts`): past 240
  rows, the far end goes, a "N later" line brings the bottom back. A line
  pages in only from the way the person scrolls, so letting go at one end
  cannot loop with the other (the 2026-12-11 flashing).
- **The desk lets go of older pages** at the newest (`store.ts`
  `letGoOlder`): whole pages, never past a /clear. Its items are bounded
  except while the person reads far back: the live tail is never let go
  (a streamed chunk extends it), and `_dun/session_window` pages only
  older entries.
- **Left as is:** the gateway's cap (50,000 entries or 64 MiB per
  session), and a reconnect's windowed replay resetting a person who was
  reading far back to the newest window (the view's distance is restored
  as far as the window reaches; "earlier" pages from there).

## dun owns a session's full history: one append-only record (Carl 2026-12-28)

Carl approved ("sure") the architecture review's design after the
scrollback fix above. Graph: `docs/graphs/session-history.yaml`.

Why:

- **Stitching archives is a rule per archive, and they nest.** History
  leaves the store five ways: /clear (`<id>.cleared.<time>.jsonl`), recap
  (`<id>.recapN.jsonl`, whole entries), rehead (`<id>.reheadN.jsonl`,
  originals, stubs left in place), clip (a tmp file, the cut left in
  place), fold (text only, `<id>.folds/<key>.md`). A reader that rebuilds
  history needs a rule for each, and for each nesting (a recap of a stub,
  a fold of a recap's replacement). `logEntries` reads one kind of the
  five.
- **The splice is a guess.** `earlier.go` cuts the gateway's log and dun's
  replay at one entry both have, by tool call id or by a message's text.
  No shared entry, or a repeated message, cuts in the wrong place. Only
  dun knows what it wrote.
- **Crash safety.** An append-only file loses at most a torn last line. The
  transcript is rewritten whole at every fold; an archive is written
  before the store changes, and a crash between the two leaves both.
- **Load.** One sequential read of a file in seq order pages history. No
  per-archive glob, no sort by time, no join.

The design:

- **One record per session**, `<id>.record.jsonl` beside the transcript,
  written when an entry enters the store: one helper (`enterLocked`) for
  every path that adds to the store's entries (Append, publish,
  appendSilent, recap, Compact's marker, reRoot's marker). The line is the
  transcript's bytes (`encodeLocked`: blob and media refs as now).
- **Edits in place are not recorded**: rehead, clip, setText. The record
  keeps what the person saw live. dropEntry appends a tombstone line.
  Reset (/clear) appends a cleared line; the record goes on under the same
  id.
- **A torn last line is dropped** on read, and cut off when the engine
  opens the record to write.
- **Segments and a cap**: 16 MiB segments, the live one
  `<id>.record.jsonl`, the older `<id>.record.N.jsonl`. Past 64 MiB a
  session's oldest whole segment is removed; each segment's head line
  names its first seq, so the reader says where history now starts.
- **The transcript stays the model's context.** For dun sessions the
  gateway log later becomes a cache.

Increments, a working system at each:

0. The graph and these docs.
1. The record written, nothing reads it. Seeded at the first open of an
   existing session, reconciled at every open (an older engine after a
   rollback wrote the transcript only).
2. dund reads it: the snapshot's span unchanged, its items the record's
   originals; a `history_page` op pages older entries by record seq.
3. The bridge puts the record seq on each update and says in initialize
   that it pages its own history; the gateway, for such an agent, pages
   below its log from dun.
4. The splice (`earlier.go`) goes for those agents.

Built in increment 1, decided while building, listed for veto:

- **Seed and reconcile are one pass** (`record.go catchUp`), at every
  engine open. An entry the record holds (by id, else kind and time; a
  dropped one too) is skipped. Order: the cleared transcripts by the time
  in their name, each with its cleared line, then the transcript. A recap
  citation places its sidecar's entries before the replacement (the
  citation never leaves the transcript: Context leaves it out, so no fold
  takes it). A rehead stub is written as its original, by id. A fold
  marker the record lacks gets a gap line, naming `<id>.folds/fold-<id>.md`
  when it is there. A sidecar entry no file places goes before the first
  newer fold marker (that fold took it), else at the end.
- **Not recoverable, seeded as the transcript has them**: a clipped entry
  (its whole text is in the isolation tmp), a setText's images, what a
  fold took (text only). An old engine's entries it appended and then
  folded are a gap.
- **Only the engine writes the record** (Harness New, `openRecord`).
  Readers of the transcript (SessionHistory, EndedMidTurn) open none.
- **dropTagged writes no drop line.** It removes machinery hints that
  expire (an overflow hint); the record keeps them as it keeps folded
  entries.
- **/close removes the record**, with the other sidecars
  (`removeSidecars`, `<id>.*.jsonl`). /close is the person forgetting the
  session; a record kept after it is up to 64 MiB nobody can open. A prune
  keeps it, as it keeps the archives (`pruneTranscript`).
- **An engine from before the record ignores it**: a session id has no
  dot (`scanIDsIn`), and `<id>.subN.record.jsonl` is no child
  (`subNumFromPath`: N is a number). v0.22.0 resumes a session with the
  record present (`cmd/dun record_oldengine_test.go`).
- **The open reads the whole record once**, for the ids it holds (at
  most 64 MiB, a decode of id, kind and time per line), and the
  transcript again; the sidecars only when an entry is missing.
- **The cap keeps what it took out of the reconcile**: past a dropped
  segment, an entry older than the record's oldest is the cap's, not
  missing.

## A session's name, one order everywhere (Carl 2026-12-28)

Carl: "left bar not showing the set name of a session (it's showing some
other marker instead)". He renamed a chat "vds-daily-report", in a
folder of that name. The title bar showed it; the side bar row showed
"Check email tows", the ask layer's title.

Why: `nav/model.ts shortTitle` returned "" for a title equal to the
folder's name, so the row counted as untitled and `SessRows.tsx` took
the ask layer's name (`askrows.ts rowAsk`). The row also read its title
as `s.title ?? l.title` while its name field read `s.title` alone. The
host window, Scheduled and the trees named a row a third way, "folder +
three words".

The rule (docs/dun-acp.md "Session names"): one order, one function.
`hosts.ts sessionName` names a session: its own title (the set name,
else the agent's), else what it was asked, else its folder's name.
`nav/model.ts navName` is the row's, over it. Decided while building,
listed for veto:

- **A name equal to its folder's is a name.** The desk cannot tell who
  set a title; no source titles a session by its folder unasked.
- **Stamps are no name**, by text (`stampTitle`): dund's
  `<folder>:<time>`, the session's id or a prefix of it, dun's tags.
- **The person's name wins over the agent's**, at the gateway: an
  agent's later `session_info_update` title is logged and sent with the
  person's (`names.go noteTitle`). One title reaches the desks, so the
  desk needs no source field. dun_rename after the person's still
  replaces it.
- **The host window, Scheduled, the trees and the chat's sub-agent rows
  show the row's name**, not "folder + three words": the host window's
  "fix fix e2e nightly" reads "fix e2e nightly". A plan's name (the
  Plans window, the switcher's Plan rows) is a plan's, not changed.

## A sub-agent opens as its own tab (Carl 2026-12-28)

Carl: "When clicking on a subagent/plan, it navigates me to the parent
tab -- why can't we go into the subagent's chat as a tab?"

Cause: the harness clears a step's `owner: child N` once the step's
child ends (`internal/harness/agents.go` `stepEnded`, on close, drop or
stop), so dund's tracked `worker` for that step is the plan's own
session. The side bar's tree (`nav/tree.ts` `sessionTree`) opened that
worker: the parent's window came up, and the sub-agent showed as a
second row. The Plans window (`plans/PlansWin.tsx` `stepOpens`) opened
nothing for a done step and the owner for a running one without
`child N`. The ask tree found the sub-agent by its title, as the only
surface that did.

The rule: one function, `plans.ts` `stepWorker`, names who works a step
(owner `child N`, the tracked worker when another session, the newest
sub-agent titled for the step, else the plan's own); every step click
goes through `store.openAgent` with it. openAgent opens a sub-agent by
its own list row first, takes the caller's `how`, and says why when it
can not. Decided while building, listed for veto:

- **The title is the link** once `child N` is gone. dund titles a step's
  sub-agent by the step (`hostedTitle`). Two with one title: the newest.
  A host field naming the step on the sub-agent's row would be exact; a
  host change, not made here.
- **A done step opens its sub-agent** in the Plans window ("worked it");
  a done step the plan's own session worked still opens nothing.
- **A delegated step opens its delegate** there, as the side bar's does,
  not the plan's owner.


## A discussion's first message shows at once (Carl 2026-12-28)

Carl: "huge delay when refining an ask -- initial message waits ~30s
before my message is even shown as queued." Then: "Shouldn't the brief
and my message get instantly queued?"

- **Before.** The first send called `start(first)`: it awaited the owner
  session's connection (`whenConnected`), then `_dun/discuss` (the
  engine's `DiscussYours`: dund's asks list, then the sub-agent's spawn),
  and only then `store.send` to the child. Until all of that answered,
  the message was nowhere: the composer cleared and the log was empty.
- **Now.** At send, in the same render: the log shows the brief's line
  still to come ("Brief · starting the discussion…") and the message,
  marked "queued: starting the discussion…". The message is a queued item
  under the chat's pending key (`store.queuePending`), kept on this
  device by keptqueue.ts as any session's queue. The child's session in
  the desk, the item moves into its queue with its id
  (`store.adoptPending`) and goes as any queued message (drained when
  idle, steered into a running turn, held until connected). The pending
  chat stays on screen until the move, so the message never leaves the
  log. A failed start keeps it, says why, and offers Retry on the right.
  A reload before delivery shows it and starts the discussion with it.
- **One composer.** Every discussion before it exists draws the chat's
  own composer (the pending SessionTile), the queue's item too: its
  bordered box and Discuss link are deleted (Carl, on the Waiting on you
  item: "Why am I seeing this shit instead of a composer box?"). A
  discussion now starts with words; a start with none had nothing for
  the sub-agent to answer but its kickoff.
- **The queue's item scrolls with its chat** (Carl, the same day: "all
  that vertical space is consumed by the question"). It is the chat's
  head, as an ask's page; the one-line way back is that page's (the
  TUI's `scrollOverlay`), not a new pattern. The ask's resource window
  (what Answer opens) did the same the same day: no fixed block over its
  chat; the phone's two tabs for it went (docs/dun-acp.md "A resource's
  tab"). A short chat's free space is under its last message
  (SessionTile `logEnd`), not between the item and the messages.
- **One queue.** The pending key's items are `queue.ts` `Queued`, written
  by the store and kept by keptqueue.ts. No second queue model: a pending
  key is the queue's key before the session exists.
- **The brief's line, not its text.** The engine writes the brief
  (`yoursBrief`, `discussBrief`) at the spawn; the desk has no copy
  before. The line holds its place; the real "Brief · N lines" replaces
  it. A desk-written brief would be a second writer.
- **Where the time goes, measured at 10f45932.** The sub-agent's start in
  the engine: 0.04-0.06 s (`TestDiscussYours_LazyOnePerAsk`, three runs,
  the new log line). The sealed walk (`bin/ux-desk desk-asks`, stub
  model): the message on screen within its 1 s check; the kickoff request
  and the person's message 1 s apart. agents.max is not a wait: a
  discussion is refused with no slot free (`startDiscussion`,
  `agentSlotFree`), never queued. Carl's engine logs carry no line for a
  sub-agent's start, so his ~30 s is not split from them; the waits left
  on that path are the owner's wake and session/load replay (an engine
  start is 0.5-1.5 s in his logs, 5.0 s when the built-in servers time
  out) and the round trip through dund. The new line: `dun: sub-agent
  start, <what>: <total> (<phase> <s>, …)`, a wait behind agents.max its
  first phase (harness agentlimits.go `startLine`).
- **The kickoff turn, gone** (decided while Carl slept, 2026-12-28,
  listed for veto). Before, a discussion's first run was "[dun] The
  person opened this chat.", a full model turn ("Start with the item in
  two or three lines"). The person's message reached the model only
  after it, as the next turn's input; its row landed in the middle of
  the kickoff reply's text, and kept its "queued" mark after the answer
  (seen in the phone walk). On Carl's box one request on a large prompt
  took 0.5-32 s. Now `_dun/discuss` takes the first message, `say`: a
  discussion started with one runs it as its first user message, the
  brief in the system prompt as before; no kickoff turn. The engine
  answers `said: true`; the desk then sends nothing: the queued item
  leaves the pending chat once the sub-agent's log shows the message
  (`store.adoptPending`). dund keeps `say` in its heard record, as a
  message the person sends the sub-agent, so `interpret` can cite it.
- **Compatible both ways.** An old engine or bridge ignores `say` and
  answers no `said`: the desk sends the message after the child exists,
  as before. A new engine without `say` (dunctl, the gateway's review
  discussions, a lookup) keeps the kickoff line. A discussion already
  running takes no `say` (`said` false): the desk sends to it.
- **Decided, for veto.** The brief's last line now reads both ways: the
  person's first message is answered; dun's line gets the item in two or
  three lines. A review's discussion (the gateway's POST
  /reviews/discuss) keeps the kickoff: its path is the gateway's, not
  the bridge's.

## A question's discussion answers, revises and tells its parent (Carl 2026-12-28)

Carl: "subagent for the ask is not clear that they should be able to
answer the question, modify the question, and notify their parent".
Before, a question's brief said "Asked to change the question, say what
you would ask instead; your report takes it to your parent" and "Never
approve, reject or answer it yourself"; the parent heard only at the end.
Proposals had revise, withdraw and interpret. Built as parity, by
extending the commands (docs/asks.md "A question's discussion answers,
revises and tells its parent"):

- **Answer: `dunctl interpret --as answered`.** One reading verb for both
  kinds. A question takes answered or revised; a proposal refuses
  answered. dund checks the words against its heard record, as for
  approved, and answers through `Asks.Answer`; the answer line cites the
  words and message. The record of a question's answer is that line on
  the step: questions have no decided record.
- **A draft confirmed is `--note`.** The answer is the person's words. A
  "yes" to the sub-agent's draft records the draft as the answer and
  cites the yes. The brief says never to record a draft without a yes in
  words.
- **Modify: `dunctl revise <step> --question/--option/--recommend`.** The
  same verb as a proposal's, switched on the step's kind. `ProposalFace`
  gains `question` and `options`, so `FaceDiff`, `EditLine` and the
  stored edit show old → new. The desk's `editChanges` reads title, the
  proposal fields, `question` (when it is not the title's change) and
  `options` (joined ", ", as `FaceDiff`): the edit row shows old → new
  options. A recommended option
  missing from new options is refused, naming `--recommend`.
- **Notify: `dunctl agent tell --parent "<note>"`.** No command sent a
  sub-agent's note to its parent: `dunctl ask` waits on an answer.
  `agent tell` already carries messages between parent and child; a
  sub-agent's `--parent` sends the other way and waits on nothing.
- **Never on its own judgment.** The brief keeps "Never approve, reject or
  answer it on your own judgment: only the person's words answer it".
- **The end waits on the call in flight** (the real-model trial). dund's
  answer to `dunctl interpret` ends the item, and its end's notice
  reached the sub-agent while the interpret call still ran. As the
  person's message, it freed exec's wait: the call was handed to the
  background, and the report was "Recorded: you chose Redis." alone.
  Now the end's notice is queued as one that frees no wait
  (`UserInput.AfterCall`): the call ends on its own, the notice follows
  its result, the report is whole. A message from the person still frees
  a wait at once; approving a proposal in words takes the same path.

## A repeated signal ends the turn; recall waits on input (2026-12-28)

aw4 i_1mayqs3bpeb30e9hwkjtke. Session 20261218-070728 asked the person
a question and signalled `waiting_on_other`. Then 41 `signal_state`
calls in 86 s: the model acked the note recall had added ("That note
is unrelated") and signalled waiting again with a reworded note.

Cause, two parts:

- Recall ran before every model call. The query is the newest text, so
  the model's ack was the next query, and it surfaced the next note: 8
  notes in 18 s. Dedup by note id worked: no note came twice. Once the
  notes ran out the model kept acking ones it had been shown.
- The loop guard keys on byte-identical arguments; each note differed.

Contracts:

- **Recall runs on input only** (`notify.go` `docsPreparer`): a pass
  needs a message from the person or a tool result other than
  `signal_state`'s since the last pass. A note surfaces once per turn
  (once per preparer; it is rebuilt only between turns).
- **A second same-state `signal_state` in a row ends the turn**
  (`loopguard.go` `signalRepeat`): the call runs, its result says the
  turn ends, the dispatcher returns `agent.ErrSessionClosed`. Key: the
  state alone.
  It ends the turn only: agentkit stops the tool loop and returns no
  error (`TurnTerminalTool`), the engine emits a plain Done, and the
  signal makes the phase `waiting_other`. agentkit has no other way for
  a tool to stop the loop; `ErrSuspended` uses the same.
- **A `signal_state` run starts over each turn** (`turnBegin`,
  `resetSignal`). Another tool's run goes on across turns, as before: a
  call repeated turn after turn is still caught.

## config.json's nudges apply to a running session (Carl 2026-12-28)

"Any reason why agents.max requires a restart of the session?" None: each
nudge was read at its check, but from the file as it was at start
(`Config.Nudges`), and dund restarted every engine at idle for any edit
(configwatch.go). Now one reader of the whole file, `dunconfig.Live`
(internal/dunconfig/live.go), and a list of the keys it serves,
`dunconfig.LiveKeys` (`nudges`). This replaces the "New sessions" bullet
of "agents.max in the desk's settings" and narrows "dund applies
config.json edits".

- **One reader, the whole file.** `Live.Config` stats config.json at
  most once a second; on a new mtime or size it reads and decodes the
  whole file (`decodeConfig`, as `LoadConfigFile`, without the state
  move) and swaps it in by an atomic pointer: no lock on the read. Other
  settings move onto it later, one by one, each by reading `Live.Config`
  where it is used; Carl takes an inventory first. Not one reader per
  setting.
- **Cost.** ~0.1 µs a check, ~2.6 µs with the stat (BenchmarkLiveConfig,
  Ryzen 3900X). A stat per check was 25x the throttled read; once a
  second is the delay a person sees. Linux mtime is coarse: two same-size
  writes a few ms apart read as one.
- **A failure keeps the last good values.** Unreadable, unparsable or
  empty (a write between its truncate and its write: seen in the race
  test), logged once until a read succeeds. Missing is no file, as at
  start.
- **dund restarts none for a live key.** `RestartJSON` (was
  `SettingsJSON`) leaves `LiveKeys` out of the watch's compare: an edit to
  `nudges` alone restarts no engine; any other key restarts at idle as
  before. An engine older than this reads nudges at start only: it takes
  the edit at its next restart for another reason.
- **agents.max.** A raise starts queued spawns within a second: a
  session with spawns queued and a live file polls the queue
  (`queuePoll`, 1 s), since nothing else drains it while its children
  are busy. A lower stops nothing: the running sub-agents finish, new
  spawns queue. `/limits agents N` still wins for its session.
- **memory-trigger** reads the live file too (`memoryTriggersOff`);
  `Config.DisableMemoryTriggers` and `Config.Nudges` are the values only
  where `Config.Live` is nil (tests, an embedder with no file).
- **Env vars and flags** keep precedence: they win over the file, live
  or not.

## A scanned join starts at once; the key shows on both screens (Carl 2026-12-28)

Carl approved a shorter join: no Join press after the scan, one passkey
tap on the device already in. docs/relay.md "Joining a device: who sends
what" has the flow, each step's property and the diff.

- **Only the QR joins at once.** Its link carries `scan=1`; the link
  shown and copied does not. A copied link travels by mail or chat, where
  scanners open pages: one that runs the page would claim the code. The
  QR goes from the screen to the person's camera. A typed or pasted code
  and Join one I have keep the Join press. `scan` is no credential: it
  only skips the press.
- **The passkey tap was there already** (2026-12-18, "Passkey first, the
  code as the fallback"). A device with no passkey keeps the code.
- **The challenge names the change.** `/_sys/propose` gives the change's
  hash then 16 random bytes, and the desk checks both against what it
  signed before it asks for the passkey. The host bound the challenge to
  the proposal before; now the assertion kept in the log says which
  change it approved. A host of an older release gives 32 random bytes:
  the desk takes them.
- **The key on both screens.** The joining device and the approving one
  show the newcomer's key (`keyPrint`, the first 16 hex of its id), so a
  stranger who used a seen code is told apart from the person's device
  even under the same name.
- **Accepted:** a page can send a browser to a system's address with
  `scan=1` and so join it with no press: only a system whose code the
  page has, at another origin, approved by that system's owner.

## A default sandbox beside the minimum (2026-12-28)

Carl: "system/host settings should have default isolation". A new
session's sandbox started at the minimum; there was no default apart
from the floor.

- **Settings**: `sandbox.default` (the system's), `sandbox.default.<host
  id[:16]>` (the host's), stamps like the minimum's, op `set`, approved
  as every system setting is. `internal/sandbox` reads them
  (`DefaultOf`), beside the minimum: one owner.
- **Resolution** (`sandbox.Start`): the host's default, else the
  system's, else the effective minimum. A default looser than either
  minimum gives the minimum. An unreadable default is skipped: the
  minimum still binds, so failing open on a default loosens nothing.
- **A starting point, not a floor.** A named sandbox wins. Looser than
  the default, at or above the minimum: nothing asked. Below the
  minimum: asked, as before.
- **Where**: only where the minimum filled in a sandbox before, the
  gateway's `session/new`. Sub-agents and plan owners keep inheriting
  their parent's. `dun` without `--sandbox`, a bare `dun acp` and
  dund's own starts read no system settings today; they stay as they
  were (none, or the session's kept sandbox).
- **Empty is unset**: a host cannot set `none` over a system's default.
  Rejected: a "none" value distinct from unset; no one asked for it, and
  it adds a third state to every reader.

## A proposed text carries its MIME type (Carl 2026-12-28)

Carl: "in a proposal, I'm seeing markdown that could have been
rendered, is it textContent, or do we have mimeType and textContent
that we can use to better display?" A text artifact carried name and
text only; the desk took its kind from the name's extension, so "PR
description" or "Reply to Sam" in Markdown showed as plain text.
docs/plan-format.md "Proposals"; supersedes "A name with no extension
is text" in "Proposals show a text by its type" for proposals.

- **One field, `mime`, end to end.** `proto.Artifact.Mime`,
  `planfile.Artifact.Mime` (the text block's info string,
  `` ```text/markdown ``; `text` is none), the gateway's `/plans` row,
  the desk's `ArtifactView` and `ProposalFace`. `dunctl propose` and
  `revise` take `--mime` (and `mime` in `--artifacts`); the gateway's
  propose and revise tools take `mime` on an artifact. A link has none.
  Lowercased, its parameters dropped.
- **Inferred once, from the name.** None given: `plansvc.TextMime`
  takes it from the name's extension (.md, .markdown, .html, .htm, .svg,
  .txt) when the proposal is kept. Any other extension: none; the desk
  still colours by it.
- **Not part of the approval.** An approval binds the text
  (`plansvc.Print`), not its type: a mime-only change does not reopen an
  approved proposal. A revise that changes it is an edit the person sees
  ("mime of X a → b"). A proposal with no mime keeps the key it had
  (`ProposalKey`): no ask is raised again on upgrade.
- **The desk sniffs what says nothing** (`desk/src/artifact/kind.ts`
  `looksMarkdown`): with no mime and no extension (an engine before
  mime, a proposer that gave none), a text with a heading line, 2+ list
  lines in a row, a fenced block, a link `[x](y)` or `**bold**` is drawn
  as Markdown, with Source; a `#!` script is not. A file (the window of
  a path, ResourceWin) is never sniffed: a Makefile's `# ` lines are not
  headings. text/plain given is plain, whatever the text.
- **The proposer says it.** The conductor's prompt, `dunctl propose`'s
  help and the tools' schema say to give `--mime` when the text is
  Markdown or HTML and its name has no such extension.

## Not done until more work: the discussion asks its parent (Carl 2026-12-28)

Carl, checking a done ask that needed a plan step with a watch first:
"the agents seemed confused about how to continue". Then: "shouldn't it
be that the subagent communicates with the parent in plaintext to get
that result?", "It's more of a systemprompt solve?", "the parent should
effectively have full control, so if the child needs something, it asks
the parent." (docs/asks.md "Not done until a step is")

- **Prompt words only.** The discussion's brief says to tell the parent
  in plain words with `dunctl agent tell --parent`. The parent's notice of
  a note from an ask's discussion names the ask by id and words and says
  what to do: set it working, plan the step and its watch, set it done
  when the step is.
- **The parent has full control.** The discussion changes no ask state;
  its `asks set` stays refused. The parent already had the commands:
  `asks set --state working` (done back to working), `--step N`, and
  done refused while a linked step is open.
- **Rejected** (built first, not landed): `agent tell --parent --needs
  --watch --every`, `asks set --wait N`, a `waits_on` record on the item,
  dun moving the ask when the step ended, and "waiting on step N" desk
  words. A second path for what the parent does with its own tools.


## Setup mode always leaves a way out (Carl 2026-12-28)

Carl's remote work Mac updated dun-acp from v0.26.0-rc.2.dev.682 to that
day's dev build and became unreachable; dun was the only way in. Carl:
"we shouldn't have a connection, upgrade, and then lose the connection."
Reproduced on Linux: a new gateway with the host's dun a tagged release
(no `dund wake --start`) and dund not running is setup mode `failed`
("unknown flag: --start"), and Set up runs the same start again; with an
old dund of the host's dun's version running, Restart moves it onto the
same version. In both, `/sessions`, `/term/` and `/updates` answered 503.
(docs/dun-acp.md "Setup mode: a gateway needs dund")

- **Replaces** the rule that setup mode serves only `/agents`, `/hosts`,
  `/setup` and `/api/`'s setup ops. `/updates`, `/updates/…` and `/term/`
  are served too, gated as ever, with the update ops, and `/agents`
  carries the updates' summary. None needs dund. The rest still answer
  503.
- **A dun too old for the gateway is Set up's to fix**, as no dun is:
  Set up installs the managed dun (the `agents install dun` path: signed
  release, same checks) and starts dund with it, or moves the old dund
  onto it. Too old: its `dund wake --help` does not name `--start`, or
  the old dund that answers is its own version. Problem `olddun`; Restart
  is not offered then.
- **A flag check, not an error match.** The help names the flag; the
  start's "unknown flag" words are cobra's and not a contract. A dun
  whose help cannot be run is not judged old: its start says what is
  wrong.
- **The gateway does not install by itself.** With the host's dun too
  old it does not run the start it knows fails; Set up waits for the
  person, as for no dun.
- **The words name the version installed only once it is known**: the
  signed manifest is read at the install, so the row says "installs dun
  for this gateway from its signed release", not a version.

## An update's check observes first (Carl 2026-12-28)

Carl updated dun-acp on a remote work Mac from the desk; the gateway came
back on the relay but in setup mode, unusable, and dun was the only way
in. Carl: "we shouldn't have a connection, upgrade, and then lose the
connection, that's the lesson here." (docs/relay.md "Checking an update")

- **Two rollback designs, not landed.** Both reviewed; both guessed the
  gateway's identity or authority at some hop: the prover in the wrong
  home (`systemd-run` drops `DUN_ACP_HOME`), the wrong unit restarted
  (`serve` ignored `service.json`), app.dun flipping builds (its updater
  and gateway in two homes), hz-beta's first hop rolled back and its
  updates switched off, a loaded box flapping the hold. The same class
  each round: per AGENTS.md "Review", cut scope.
- **Stage 1: one resolver, observe only.** `resolveGateway` (home, unit,
  scope, binary) for `serve`, `update` and the check; the check gets the
  home passed (`--home`, `-E DUN_ACP_HOME`), and where it cannot see the
  gateway's home it says so and does nothing.
- **The check asks, cheaply.** `/agents`, `/setup`, `/sessions` with no
  dund rows and no listing agents; floor `/agents` and `/setup`, never
  less than the proved build's. No answer is "not yet"; 5xx, 401, 403, a
  new pid, or a link down past 60 s reset the 60 s hold; 10 min bound.
  It records `proved` or `failed: <reason>` in the gateway's update.json.
- **No automatic rollback.** No timer off, no unit rewrite, no `.proved`
  link, no refusals. The desk offers Roll back (`--rollback`, through
  `/updates`, served in setup mode by f711ca47).
- **Stage 2** (automatic rollback) waits for every host on the resolver
  and a proof-aware updater, with homes, shared binaries, system units
  and split updater and gateway homes each answered (docs/relay.md).

## A release starts on every platform before it is drafted (Carl 2026-12-28)

release.yml built the tagged commit and ran nothing: a build that could not
start on a platform would ship. Carl approved a smoke check at release time.

- **Per platform, on its own runner.** linux_amd64 (ubuntu-24.04),
  linux_arm64 (ubuntu-24.04-arm), darwin_arm64 (macos-15), darwin_amd64
  (macos-15-intel). No emulation: each archive runs where its users run it.
  The repo is public, so GitHub's standard runners, macOS included, bill
  nothing; the cost is wall time, in parallel, a macOS queue the most of it.
- **What it starts** (`tools/smoke-release.sh DIST PLATFORM VERSION`): `dun
  --version` and `dun-acp --version` name VERSION and not a development
  build; `dun dund wake --help` names `--start` (dun-acp's Set up runs it);
  `trust --help` prints its usage; `dun-acp serve --hostless --addr
  127.0.0.1:0` in a temp HOME and DUN_ACP_HOME answers `/healthz` 200 and
  the desk at `/`, then exits 0 on SIGTERM.
- **Event-driven.** The script reads the gateway's log through a fifo until
  the "hostless at" line (bound 60 s), and to its end of file after SIGTERM
  (bound 20 s). No sleep.
- **No stray check.** A release build's first start in a home starts its
  update check, which runs up to 10 min. The temp home's update.json names
  the unpacked binary as proved, so none starts.
- **Hostless, not a host gateway.** A host start reads agents, dund and
  the relay link from the machine; on a runner that tests the runner. The
  update check (docs/relay.md "Checking an update") still covers a build
  that starts but fails as a host.
- **The draft is what was started.** The build job uploads dist/VERSION as
  an artifact; the smoke jobs and the draft job download it. Any platform
  failing stops the draft; fail-fast is off, so every platform reports.

## Coordinators and asks: the model, without new storage (Carl 2026-12-28)

Carl approved ("yes. go") the revised approach from an architecture
complexity review of docs/notes/coordinators-and-asks.md. The review:
the note as written added ~3-5k LOC, 6 concepts, 3 stores and 3 id
schemes and deleted nothing; the model (the one-dot rule, owner first,
one agent kind) removes complexity, the storage added it.

- **One agent kind.** Every sub-agent is a spawned session, owned by its
  launcher; the in-process path (internal/harness subagent*, ~3.4k LOC)
  is deleted. Cost ~30 MB RSS per child, accepted.
- **One plan host.** The gateway's (acpgw tasks.go and plans.go, `pag`
  ids, its tasks/ store, ~2.1k LOC) moves under dund's plansvc and is
  deleted.
- **No new store.** No asks/ or nodes/ store, no derived index, no
  hidden-anchor projection. A plan stays one file per session; plan.md
  stays the edit surface; Your asks is the ask list. Per-node files only
  if a measurement needs them, and then they replace plan.json in the
  same increment.
- **The address and depth/depsDepth stay** (Carl: "plan.md#root?depth=2",
  "&depsDepth=2"). `dunctl q` answers depth and depsDepth by a scan
  (PlansOf) until a caller needs more.
- **Every increment names what it deletes**; one that only adds does not
  land. The increments and the ledger: the note.
- product.md "Model" states the model; its "propose the change to the
  owner" rule is replaced by one dot: the parent may change its child's
  node, the child is told.

## One address grammar: # is a step (Carl 2026-12-28)

Increment 2 of docs/notes/coordinators-and-asks.md ("The address"). `#`
meant an agent in proto's address (`dun#3.5@hz`), a sub-agent in the
desk's old alias (`<owner>#2`) and a step in a need (`<plan>#<step>`).
Now one grammar, `[<kind>:]<id>[#<step>][@<host>][?depth=N&depsDepth=N]`,
in proto, mirrored by the desk, both tested on one vector file.

- **`#` is a step.** The agent moved to the kind slot (`claude:abc`);
  `ask` is a kind too (Carl's `ask:ya3`); a bare `ya3`/`pa67` is an ask.
  `dun#` is read and dropped. `<owner>#<n>` reads as a step; dund's lookup
  refuses a step's address, so an old alias is refused, never misdelivered.
- **Stored needs read as is.** They were always `<session id>#<step>`:
  no migration.
- **A need names its plan by session id only.** The handle resolution
  (id tail, name, title slug) is deleted: it guessed, and "two plans of
  one slug" was its own refusal path. `dunctl sessions` and `dunctl q`
  give ids.
- **`dunctl q` by scan.** Containment (an ask's steps, a session's
  steps, a delegated step's owner's steps) and needs, over `PlansOf` and
  the asks. No index, no other param.

## The one-dot change check (Carl 2026-12-28)

Increment 3 of docs/notes/coordinators-and-asks.md. Carl: "you cannot
modify your neighbors, but your parent can modify their children --
sibling modification goes through owner"; "we CAN read, and we CAN
block ourselves on things".

- **One check.** `plansvc.MayChange(actor, plan, parent)`: the person,
  the plan's owner (the plan's id), or the owner's parent changes it.
  Not a sibling, a grandparent or another coordinator. The refusal
  names the step's address, its owner, and says to message it.
- **One write.** `Service.Update` is every gateway plan write: the
  verbs, ApplyText, Import, propose, revise, withdraw, a reopen's
  record, the living preamble edit (it wrote the store directly). A
  refused save applies nothing and names each step it changed.
- **The actor is the existing `by`.** No identity store. "" is the
  plan's own host for its owner (a control: an answer delivered, a
  need's state, the spawner's first plan); `you` is the person; else a
  session's address. A test that passed a label (`agent`) as `by` now
  passes the plan's id.
- **A need is the waiter's own change.** Needing another coordinator's
  step asks no one. The needed plan's raise of a low step is that plan's
  own rule (plan-raise to its engine), kept.
- **dund's parent withdrawal** uses MayChange in place of its own
  `spawnedBy == from` test; `parentOf` (hosted sub-agent's parent, else
  `spawnedBy`) is the one parent lookup, Your asks' chain walks it too.
- **An engine's edits are its own plan's.** Its file, its socket's
  verbs, dund's controls; no edit there names another plan, so it needs
  no check. A file save names no writer and applies as the owner's.

## The new device decides a cancel against an approval (2026-12-28)

aw4 i_1mayzdd2p78emc0tmyancd: a join cancelled while its approval was
in flight still added the device. D1 read D2's cancel and closed its
dialog, but the approval already under way went on to the host. Flow
F18; docs/relay.md "Joining a device: who sends what", P8.

- **D2 is the one owner of "may it still be cancelled".** `JoinState`
  (flows.ts) goes `waiting` to `cancelled` (Cancel) or to `approving`
  (D1's `approving`), each in one step of D2's page. D1 sends the
  approval to the host only after D2's `ready`.
- **Not at the host.** D2 is not a member: it cannot reach a host. A
  cancel carried by D1 to the host would race the approval D1 already
  sent, so the host could still add a device whose screen says it
  cancelled.
- **The gate is after the passkey or the code, before the request**
  (`ChangeHandle.approve`'s gate, Approve's `gate`): D2's Cancel stays
  usable while the person on D1 decides and taps.
- **A refusal by the host releases D2** (`waiting`). An unknown outcome
  (a broken tunnel) closes the pairing instead: H may have added D2, so
  D2 is not offered a Cancel that might be false.
- **An older desk** (no `commit` in its hello) gets no `approving`: the
  race stays for it, and nothing breaks.

## Owner first: an ask to a session is a record (Carl 2026-12-28)

Increment 4 of docs/notes/coordinators-and-asks.md. Carl: "one agent that
launches another is in charge of it, and limits its tools and is in charge
of its approvals, asks and proposals"; "the parent should effectively have
full control, so if the child needs something, it asks the parent". Built
first as a notice plus prose paragraphs on the step; an architecture review
found its state in five places, a reply matched by arrival order, and
paragraph order deciding whether it was open. Rebuilt on the one ask store
("One ask: four kinds, one store, one answer path"); the first build never
landed.

- **An ask to a session is a `plansvc.Asks` record with `To`**: the session
  it waits on, "" the person. Every entry point makes one: `dunctl ask`,
  `dunctl propose`, a plan file's `ask:` from a session-spawned owner (op
  `plan_ask`). dund addresses it from the registry's `SpawnedBy`. No new
  store; one answer path.
- **Its notice names its id** (`ask:pa7`). Only an answer naming the id
  answers it: `dunctl answer pa7 …` (op `ask_answer`), or a message whose
  text names `ask:pa7`. Any other message is a message.
- **An answer is typed** as `proto.PlanAnswer` is (approve, reject, choice,
  note), and goes through `Asks.Take` (first wins; a later one is refused,
  naming the ask), then `AnswerCommands`/`AnswerStepCtl`.
- **Only `To` answers; only the person approves** an irreversible act.
  dund refuses another session, the person while `To` is a session, and a
  session's approval of a proposal.
- **Forward changes `To`, with a reason; nothing is copied.** The record
  stays the child's, so the person's approval binds it and moves its step.
  The proposal-status walk up the chain is not needed.
- **A hop is passed over on events only**: forgotten, paused at its
  budget, its engine did not start. No time bound: a slow hop keeps the ask,
  listed as waiting on it. Delivery is the scheduler's waking notice.
- **The record decides, paragraphs display.** The engine reads it to close
  (`plansvc.CloseRule`, op `ask_record`): a step whose ask waits on a
  session cannot close, and unblocking does not take it back; a root
  closes on its approval in the record. The person's answer paragraph
  still counts for a root approved before the record kept approvals.
- **Kept from the first build:** `SpawnedBy` the one spawner record (`by`,
  `by_name` dropped from `.owner.json`, read in an old file); the owner's
  prompt; the `ParentAsk`/`ParentPropose` wording; a sub-agent's propose
  going to its parent (its in-process notice path is unchanged in kind).
- **One wording for the child:** block the steps that need it and go on
  (the owner's prompt), not "end your turn".
- **Still to the person:** a person-spawned owner's asks, a session no one
  spawned, an ask step's owner (handing it the step was the forward; Carl,
  "agreed.").
- **`blocked by` names who has the ask.** The engine re-blocks the step
  on the spawner by name, and on each move (control `plan-block`, read
  against the record so moves out of order end the same) on the new hop,
  `you` for the person.
- **Not the person's until forwarded.** An ask waiting on a session is
  not in Needs you, Waiting on you, the badge or a push; it shows in Your
  asks and on its plan's card, `Waiting on <name>`, with no answer bar.

## One message verb (Carl 2026-12-28)

Increment 5 of docs/notes/coordinators-and-asks.md. Carl: "we can send
messages anywhere in the tree"; a message is not a change: the receiver
decides. There were three routes: dund's `PeerSend` (to live sessions by
id or name; its model-facing tool `dun_msg` was removed 2026-11-30, so
only plan tells reached it), `dunctl agent tell` (the engine's own route
to its in-process children, and `--parent` to the parent), and `dun msg`
from a shell (`MsgSend`, its own live-session lookup).

- **One verb: `dunctl msg <address> "<words>"`.** Any agent, a sub-agent
  too. `agent tell` is deleted, not aliased: its callers were dun's own
  prompts, which now print the target's address. The person's words to a
  sub-agent's chat (`_dun/agent/tell`, `AgentTell`) stay: they are the
  person's, not an agent's message.
- **One route: dund's `PeerSend`.** The engine sends every message to
  dund; a sub-agent's carries its number (`PeerRequest.Agent`), dund makes
  its address `<session>.<n>`. dund resolves the target as a scheduled
  message's (`resolveSession`: increment 2's address, an id, a name) and
  delivers on the target's engine; a sub-agent's on its parent's engine
  with its session id (`writeHosted`), taken as its next input
  (`AgentPeerMessage`). Without dund no message goes: a standalone engine's
  in-process sub-agents lose their tell until increment 6 makes every
  sub-agent a session. Accepted: dun runs under dund; the standalone engine
  is the headless and test path.
- **Delivery: the scheduler's path (`session.send`).** It is today's best:
  an engine not running is started for the message, a plan owner waiting
  for a slot gets it with its slot (`planGate`), and from there the
  engine's inbox has it, as a scheduled firing's. Not a schedule entry: the
  delivery is at once, so nothing waits to be kept; a failure is the
  sender's error, to send again. Not `plansvc.Inbox`: it is memory, lost
  at a dund restart, and starts no engine. No new store. Before, a message
  to a session not loaded was refused.
- **The words name the sender's address.** `[dun] <who> says:`, the text,
  "not your user", and `Reply: dunctl msg <address> "…"`. A parent names
  its child by what it does (a step's child, a discussion of an ask, with
  what to do with the note); the child names its parent `Your parent`.
  Another agent's message to a sub-agent is an aside at its parent.
- **A child's word to its parent always may wake it** (within 20 an
  hour). The ping-pong rule (a reply to the message that woke its sender
  does not wake the sender) would hold a plan owner's done report until
  its spawner's next turn, after the spawner messaged it.
- **Folded in:** a plan owner's `plan_report` (now a message from the
  owner, through `PeerSend`; `plansvc.Report` deleted), `dun msg`'s session
  delivery (`MsgSend` calls the same `deliver`). **Not folded:** asks (records,
  increment 4: answered by `dunctl answer`, or a message naming
  `ask:<id>`), dun's own notices (a plan's change, a need met, an owner's
  budget: `planHost.Tell`), listeners (`dun msg --name`), which keep their
  mailbox.
- **Refusals say what the address names:** a step (message its plan's
  session), an ask, another host's (the gateway routes it), else the
  grammar.

## One parent field: SpawnedBy (Carl 2026-12-28)

Increment 6a (docs/notes/coordinators-and-asks.md "Increment 6, in
steps"). The review's F1: the parent link was in five places (SessionSummary
Parent and SpawnedBy, dund parentOf's id-shape read, the desk's `parent ||
subParent || upOf` and its agent/stream split, the gateway's log header).

- **SpawnedBy is the one parent link, on every row.** A plan owner's is
  dund's registry record's; a hosted sub-agent's is set by dund on its row
  from the session whose engine hosts it (`session.spawner`), until 6g
  deletes them. A row with a SpawnedBy is a child; nothing else says so.
  parentOf reads it only: no shape branch.
- **One shape read.** `proto.ParseChildSession` (the desk's `address.ts
  subOf`) is the only read of `<parent>.<n>`: the hosted path's routing
  and transcript file, and the loader of a row from an older build that
  names no SpawnedBy (`proto.LoadChildRow`; the desk's `chatParent`).
  `proto.ChildSession` is the only builder. `agent` (the number) is the
  only mark of an in-process child, for what differs because its engine
  is its parent's.
- **Rollback.** The wire's `parent` (SessionSummary, `dun sessions
  --json`) and `spawned` (Chat) stay written through v0.27.x, read by
  nothing in this build: an older dun-acp (its session list, Background),
  `dun sessions`, the TUI's list and a desk tab from before (it never
  reloads by itself) read them. A newer reader of an older dund's row
  loads its SpawnedBy from the id. `dun sessions --json` drops `parent`
  after v0.27.x: a script reads `spawned_by`.
- **The hierarchy is looked up from SpawnedBy** (Carl: "Sure opaque IDs
  are ok, but we do need a way to lookup hierarchy."). `dunctl q
  <session>` prints the chain up to the root and the person as its
  header, always; `?depth=N|all` reaches the descendants (a session
  contains its children). A legacy `S.n` child answers the same. The
  desk's title bar shows the chain as links and a children count.
- **One tree kind.** The desk's ask tree has one kind for a child,
  `agent`: no word for which field named the parent.
- **Not here.** The gateway's `logHeader.SpawnedBy`/`StartedBy` (a
  stream's starter) is increment 7's. Carl's other answers, recorded in
  the note: the conductor moves to spawned children (6d), `dun -p` starts
  dund (6g), `agents.max` defaults to 4 and discussions do not count
  (6c).

## dund owns grants (2026-12-28)

Step 6b of docs/notes/coordinators-and-asks.md, from the architecture
review of increment 6: the engine decided its own child's limits
(`spawnBox`, a snapshot of the spawner's sandbox) and dund copied the
spawner's flags into the child's (`InheritedFlags`, `OwnerArgs`), once, at
the spawn. dund trusted the engine's word that the person typed a spawn.

- **A typed grant on dund's registry record** (`internal/grant`, the
  record's `grant`): the sandbox, docker, MCP server ids, data policy,
  outbox, the spawn right. A root's is its own flags. A spawned session's
  is `Clamp(the spawner's grant, asked)`: a looser field gets the
  spawner's, named in the spawn's answer, not refused.
- **Clamped again at every start** (`grant.Within`): narrowing a spawner
  narrows its children at their next start. A widening the person made on
  a child (`Person`) is not clamped back.
- **The engine reads its limits from dund's flags only:** the grant's
  flags, plus two new ones, `--mcp-servers` and `--no-spawn`. The record's
  args keep the confinement in the old flags for one release, never the
  new ones, so an older dund starts the child the same way (rollback).
- **dund enforces:** a spawn from a session with no spawn right, an
  `mcp_share` of an ungranted server, a sandbox widened from inside a
  session (`SwitchSandbox`, a restart's `--sandbox`; inSession, as for an
  answer to a proposal). The person's client may widen.
- **Person is dund's word.** The engine's `plan_spawn` Person counts only
  after a client outside any session sent that engine `/plan spawn`, one
  spawn per command. Before, a session could spawn an owner whose asks
  skipped it.
- **Another model gets zero retention.** OwnerArgs copied `--data off` to
  an owner on any model; "off" was the person's confirmation for the
  spawner's model only (datapolicy.Default).
- **One spawn request.** `PlanSpawnReq` gained the asked grant and the
  model, and 6c's fields (provider, effort, brief, step, subject, skills,
  rules), defined and not read yet. No second request type.
- **A tool list is not a boundary:** bash reaches dunctl, mcpx and the
  file system. Limits are the sandbox, the MCP server ids and the spawn
  right; a tool-name list only shapes the prompt.
- **Not moved:** an in-process sub-agent's data policy, server list and
  outbox line (6 of the 21 grant sites; docs/notes/inc6-ischild.md "6b:
  which grant sites moved"): that path goes in 6c to 6g.
- Deleted: the engine's `spawnBox`, plansvc's `InheritedFlags`,
  `OwnerArgs`, `CopyFlag`, `FlagOf`, dund's `copyFlag` and
  `takesValueFlag`.

## Three test tiers: smoke, CI, nightly (Carl 2026-12-28)

Carl: "I prefer a bit of smoke tests for commits, ci tests for releases,
and periodic sim tests for ideas, coverage, perf and confirming." It
supersedes the practice since 2026-12-11 ("Branches" above; test-times.md
"make test side by side"): `make test-changed` as the local gate, and
ci.yml's full suite on every push to dev, watched to green before the
next push. The times: test-times.md "Three tiers".

- **Smoke, for a commit.** `bin/pre-commit.sh`: gofmt, build, vet, then
  `SMOKE=1 tools/test-changed.sh`: the packages a file changed in (not
  their importers) under `-short`, through tools/gotest.sh (its shards and
  report); statelint, fmtcheck, testlint and composition on any Go
  change; graphview and tools/ux on a desk/, docs/graphs/ or ux/ change;
  the tests the change adds or edits once more without `-short`. The
  desk: `tsc -b` and `vitest related` on the changed sources. A budget of
  2 min (`SMOKE_BUDGET`), reported with each step's time and the load,
  never enforced. ci.yml runs the same script on a push to dev
  (`BASE` = the push's previous commit). The importers and the
  `-count=5` flake hunt are `make test-changed`'s and the nightly's.
- **`-short` skips what is slow by design**, with why on the skip: a
  whole-module listing, the graph page's build, a real release install, a
  wait out a real timeout. Each package keeps fast tests. The list:
  test-times.md "Three tiers".
- **CI, for a release.** ci.yml's full suite (make test's three parts,
  against the pins) runs on a push to `vX.Y.x` and main, on an rc tag (on
  GitHub's runners: a second run on a clean machine), on a pull request,
  and by hand. One workflow, so the unstable job's run numbers, which
  name its builds, keep counting. `make tag` and release.yml count only a
  full run: one that is not a push to dev. Never tag a commit the full
  suite has not passed.
- **Nightly, on dev.** nightly.yml at 03:23 Pacific, dev's quietest hour
  by its commits: the full suite with `-count=1` and coverage (a table
  per package), perf (testbudget's slowest list, the engine's start and
  first model request against the ux stub), two owner sims on corrallm's
  coding lane (skipped when the lane is not ready; nothing loads a model),
  e2e-systems. Thresholds, a failure and an issue: a test over the 30 s
  budget not allowlisted; a package past 2x and +30 s of last night's;
  the start or the first request over 1000 ms. By hand: one named sim or
  walk.
- **The issue is a file, not a call.** aw4 runs from a person's home and
  the runner has none: a failing night fails its run and leaves issue.md
  in the artifact and the summary on the run's page; `tools/nightly.sh
  file RUN_ID` files it from a machine with aw4.
- **Accepted:** a bug in an importer of a changed package, or in a test
  `-short` skips, reaches dev and is met that night, not at the commit.
  The unstable channel follows the smoke: an unsigned prerelease no
  release client reads, behind check-accepts.
- **Not yet running:** GitHub starts a schedule, and offers a dispatch,
  only for a file on the default branch (main), so nightly.yml, and
  ci.yml's run by hand, start once a final release carries them to main. The runner's guard admits pushes only: it must
  admit IodeSystems/dun's schedule and workflow_dispatch runs. Both are
  the owner's to change.

## The person's spawn carries a ticket (2026-12-28)

6b counted the person's `/plan spawn` commands per session; any
`plan_spawn` with Person took one. A session's own spawn, sent while the
person's was in flight, could take the person's count, and its owner's
asks would skip the session.

- **A one-time ticket.** When dund forwards a client's `/plan spawn` from
  outside any session, it puts a random ticket on the command
  (`ControlCmd.Ticket`) and records it on the session. The engine copies it
  onto that command's `plan_spawn` (`PlanSpawnReq.Ticket`). dund takes the
  spawn as the person's only with a ticket it gave that session's engine
  and that is unused; using it deletes it.
- **The model never sees it.** Only the engine's `/plan spawn` handler
  reads it; no tool or prompt carries it.
- **Bounded.** 16 unused tickets per session; the oldest goes first.
- **Rollback.** An engine before this sends `person: true` and no ticket:
  dund takes its spawn as the session's. `PlanSpawnReq.Person` is deleted;
  the key is read by nothing.
- Deleted: `PlanSpawnReq.Person`, dund's `personSpawns` count,
  `notePersonSpawn`, `takePersonSpawn`, plansvc's unused `Originator`.

## A brief's child is a spawned session (2026-12-28)

Increment 6c (docs/notes/coordinators-and-asks.md). `agent run --brief`
started an in-process child: the parent's engine ran it, queued it with
its own timers and counted its spend on its own meter.

- **One spawn request.** The engine sends dund `plan_spawn` with the
  brief, model, provider, effort, skills and rules. dund starts a session
  with an opaque id and SpawnedBy the asker, in the asker's folder.
- **Start settings on the record, as flags.** dund keeps effort, skills
  and rules on the child's registry record (`child`) and adds
  `--effort`, `--skill`, `--workspace-rules=off` at each start, not to its
  args: an older dund resumes the child without them, on its args alone.
- **The settle report is a message.** A turn's end (not an interrupt)
  sends the child's last reply to its spawner by PeerSend: `<child>
  finished: <reply>`, waking it. No new op.
- **One queue in dund.** `plans.running` over every spawned session,
  `agents.max` per spawner (default 4, Carl 2026-12-28); discussions do
  not count. A brief's child is exempt from the folder lock both ways: it
  works in its spawner's folder by design. Starts are events only: no
  timer. A waiting row's state is `queued`.
- **The budget is the tree's.** dund sums the spend of a session and its
  SpawnedBy subtree at each check, from the sessions it has; nothing is
  stored. The nearest budget reached up the chain trips.
- **The cascade.** Interrupt does not cascade. dund's forget, the CLI's
  prune and archive, and the desk's Close… take the children, deepest
  first, and list them first; a kept child keeps its parent.
- **MCP by tree.** Instance values shared, tree, agent; a stored `session`
  reads as tree. dund sets the tree (the SpawnedBy root) in the share key
  from its registry, never from the engine. poly-lsp's fixed workspace
  instance goes through the gateway keyed by spec and tree. structure
  stays the engine's own: it checks that session's plan file.
- **Not moved here.** A step's child, a discussion and an artifact chat
  stay in-process (6d, 6e); the engine's queue and cutAgents serve them
  until then. An artifact chat keeps the in-process brief start
  (`artifactRunBrief`) until 6e.
- Deleted: the brief's in-process start, `spawnStartTimeout` and the start
  timer, `queuePoll` and the queue's poller, `Waits.QueuePoll`.

## A step's child is a spawned session (2026-12-28)

Increment 6d (docs/notes/coordinators-and-asks.md): the conductor moves
to spawned children; it is not frozen. `agent run --step`,
plan go, a loop's firing and the conductor started an in-process child:
the parent's engine queued it, watched its tool calls for the stats and
the cross-writes, and dismissed it at the step's close.

- **One spawn request.** The step's brief goes in `plan_spawn` with `step:
  <session>#N`. dund checks the step is the spawner's own and starts the
  child in its queue (agents.max per spawner) with `--step-of`. The owner
  line is `child <id>`, an opaque id.
- **The report carries the run.** The child's engine counts its own run
  (tokens, rounds, reads, rereads, files read and written, cost) and puts
  it on its turn's end (`proto.Done.Step`). dund's settle report to the
  spawner carries it (`proto.StepReport` on the peer message), beside the
  text an older engine reads.
- **The parent joins the report.** It runs done when's command first (a
  shared tree): a failure sends the child back by message, at most twice.
  Then it records the run, saves the report, and under conduct runs the
  staged join, as before.
- **Cross-writes at the report.** A report's write into another running
  step's `files:` is a deviation for both, and that step's child gets
  `re-read <file>: step <N> wrote it` by the one message verb. Seen at the
  report, not mid-run.
- **The plan ends the child.** dund reads the spawner's plan event: a
  step done, dropped or gone, or an owner line that named the child and
  names it no more (agent stop, a reopen), stops it. Its end is no report.
- **The engine queues nothing.** Its waiting queue is gone. Past
  agents.max an in-process start (an artifact chat's, a discussion's) is
  refused.
- **Lost:** the live mid-run figures (a running child's reread count, its
  cost and rounds in `agent ls` and the result file); the idle-open
  monitor (`agents.idle_open`: the report is the wake); a step's child's
  quiet reminder at the parent; `--step` without dund (refused until 6g).
- Deleted: agentStart, childDone, the step's in-process start and its
  subAgent fields (step, budget, sentBack, the idle-open monitor), the
  engine's spawn queue (spawnDrain, startQueued, spawnQueuedFor,
  unqueueStep, queuedSpawns, startingFor, cancelSpawnStart), the live
  measures in PlanResult, Config.Step and SpawnEffort, Waits.IdleOpen,
  ArtifactChat.Queued.
- Left in-process: artifact chats (artifactRunBrief, artifactStartBrief)
  and discussions (discuss*.go), until 6e.

## poly-lsp-mcp removed (Carl 2026-12-28)

Carl: "too much cpu burn and too slow". dun ran poly-lsp-mcp as the
built-in `poly-lsp` server (`/lsp`): a proxy per session or tree, one
daemon per user, an index and child LSPs per root.

- **What agents use.** `exec` (grep, rg) and the file tools (`read`,
  `file_read` with grep); dund's `search` over this project's code and
  docs. No semantic navigation, rename or post-edit diagnostics from LSPs.
- **Measured** (stub model, throwaway DUN_HOME, a clone of dun's repo,
  4,259 files, load 41-57; three runs each). Default start, poly-lsp off
  (it was opt-in): engine ready 178-261 ms, ~60 MiB PSS, before and after
  alike. With `--lsp` before: ready 545-738 ms, 20.2-20.9 CPU-s in the
  20 s after ready, 397-468 MiB PSS (4 processes). With `--lsp` after: it
  is ignored; ready 260 ms, 59 MiB PSS, 2 processes.
- **Deleted.** The built-in and its gateway instance (`workspace`), the
  pin (release/deps.json, release/supported.go, tools/pinned-tools.sh,
  `DUN_POLY_LSP_MCP`, the Dockerfile copy), its registry entries and the
  example extension, the index protocol (index state, excludes, budget,
  index-anyway, setup languages, lsp switches, polycache, lspsafe,
  code guard), post-write diagnostics from `node_*` (fetchDiag), the
  `node_*` prompt notes and docs/node_query.md, `dun index`, `/lsp`'s
  verbs, `dun doctor`'s poly-lsp status, the TUI's indexing rows, and
  procps/psview's LSP roots and restart key.
- **Kept.** The module in go.mod: its `segment` package is dund's code
  segmenter (internal/ragd) and the structure server's Markdown sections
  (internal/structdoc), in process. The root guard, for dund's code index
  and the raglit ingest. The transcript renderers for `node_*` results
  (TUI, desk, ACP tool kinds), for old sessions. The pruner's skip of
  `.poly-lsp-mcp/`.
- **Rollback.** An older dun on the same DUN_HOME reads the same configs;
  nothing was rewritten. An older TUI passing `--lsp` through dund still
  starts: dund keeps the flag on its allow list, the engine ignores it.

### Release notes

- poly-lsp-mcp is no longer part of dun. Too much CPU, too slow; the model
  finds code with grep and file reads.
- An installed copy under `$DUN_HOME/tools/poly-lsp-mcp/` stays on disk;
  dun neither runs nor fetches it, and `/upgrade` no longer lists it.
  Delete the directory to reclaim the space. A running poly-lsp-mcp
  daemon from an older dun stops on its own idle stop.
- A config that names `poly-lsp` (or `code`) in `mcp.json`, `dun.json` or
  `dun.local.json` still loads: the entry is skipped with one log line
  per file. Remove it to quiet the line. Its keys `exclude`,
  `index_budget`, `index_anyway`, `lsp_roots` are ignored.
- `--lsp` and `--no-lsp` are accepted and ignored, with one line on
  stderr. `/lsp` and `/poly-lsp` say it was removed.

## Discussions and artifact chats are spawned sessions (2026-12-29)

Increment 6e (docs/notes/coordinators-and-asks.md). A discussion and an
artifact chat were the last in-process children: started in the
spawner's engine, keyed there, minting `S.n`.

- **One subject map, in dund.** One open child per (spawner, key): a
  step id, `yours:<ya>`, `item:<ref>`, `review:<hex>`,
  `artifact:<path>`. Found or spawned under one lock. The spawn request
  carries `subject`, `say`, `find`; dund starts the child with
  `--subject <spawner>#<key>`.
- **Turn order.** The discussion's session owns its transcript; its
  turns are the person's and its own. The spawner's engine owns the
  item: a revise, withdraw, interpret or changed file goes through dund
  (`subject_edit`) to the spawner's engine, which changes its plan and
  answers.
- **Its end is one report.** `subject_end` with the end message; the
  reply to it reaches the spawner as `<chat> finished: <reply>`; dund
  stops its engine. Its other turns report nothing.
- **Caps.** A discussion is in no queue (the person waits on it) and
  counts against `agents.discussions` (4), not agents.max or
  plans.running; a fifth is refused, not queued. An artifact chat is in
  the queue, against agents.max, and refused at it (6d's choice).
- **Prompt.** A discussion runs the session prompt with its brief as the
  system prompt (`--brief-file`), its workspace's rules on, at its
  spawner's model, `--no-exec` when its spawner has none.
- **Lost:** an open in-process discussion of an older engine is not
  restored after the upgrade (its transcript stays); dund resumes no cut
  in-process sub-agent; the yours discussion's sender guidance in `dunctl
  msg`; an item changed after the spawner's engine restarted is told
  without its account (the spawner keeps it in memory).
- Deleted: the in-process start (spawnAgentFor, childConfig,
  artifactRunBrief, artifactStartBrief), restoreAgents, resumeAgent, the
  engine's spawn queue (spawnQ, spawnGated), cutAgents, the isolation
  builder, the 6 waiting grant sites. Nothing makes a subAgent; its type
  and readers go in 6f and 6g.

## 6f: a child is a row plus attach (2026-12-29)

Increment 6f (docs/notes/coordinators-and-asks.md). Since 6e nothing
starts an in-process child; its type, readers and views were dead.

- **One list of children: dund's rows.** `dunctl agent ls`, `session
  show`, `session parent`, the TUI's /who and the desk read the rows
  whose `spawned_by` is the session (`proto.PeerSession.SpawnedBy`).
  `dunctl sessions` lists roots only.
- **The root's summary is `dunctl q <root>?depth=all`** (Carl: "We
  frequently want to talk to a root session about what's going on in the
  whole system"). No new command: each session node carries its run
  (queued, busy, asking, idle, done, stopped), its work (step, subject,
  brief), its open asks, its spend and its last report's first line
  (`proto.SessionFacts`). The report line is in dund's memory, cleared
  by a dund restart.
- **Legacy reads, two.** dund opens an older engine's `S.n` child
  read-only (`errLegacyChild`) and drops events tagged with a child's
  id; it still reads an older engine's agents event's busy list, so an
  upgrade or move waits for those children (rollback, handoff).
- **The wire stays one release.** Agents, AgentEntry, AgentJobs,
  AgentInfo, Ready.HostsAgents, StopAllResult.Agents, JobInfo.Step stay
  in proto, unread and unwritten, until 6g.
- **Lost:** `agent stop --child N` and `stop-all` with `agent N` refuse
  (no child runs in the engine); Stop all stops no spawned child (open:
  list and stop by `spawned_by`); the TUI's descended child view and
  agent rows; the desk's child tile (a saved one reopens as the session
  `<owner>.<N>`); ACP plan meta's child, title, cost and context (now
  `session`); the "its owner is told" aside for a message to a child.
- **Kept the cap for a step's child:** a step's child (`--step-of`) is
  not "in the chat", so its foreground wait cap is 5 min, as before 6d.
- Deleted: subAgent, AgentWatch, ChildHost, ChildSpend, cmd/dun
  childhost.go, dund hosted.go's hosting, internal/acp childview.go,
  `_dun/agent`, the desk's ChildTile and child.ts, the TUI's agent scope,
  the engine's OnAgents/OnAgentEntry/OnAgentJobs, the isolation record.

## Stop all reaches the spawned tree (2026-12-29)

A regression since 6c: Stop all stopped no spawned child. The gateway
saw them as engine rows; the engine's StopAll reaches only its own
turn, jobs and calls. Stop all is the person's brake on runaway agents:
it reaches every descendant. docs/sessions.md "Stop all", docs/dun-acp.md
"Stop all".

- **dund stops the tree, one op.** `proto.StopTree` (`dun session <id>
  stop-tree --json`, `internal/dund/stoptree.go`): every session under
  the session by SpawnedBy, every level. The gateway's Stop all calls it
  for the session it was asked on (and each task owner's session), after
  that session's own turn has stopped. dund has the tree, the queue and
  the spawns; the gateway sees only rows.
- **Mark first, then stop.** Each is marked stopped as the budget's Stop
  marks a plan (`plan_paused: stopped`): no new concept. Marked, the
  queue starts none, an exit queues none again, a spawn under it is
  refused, its queued commands are dropped. The marking repeats until no
  unmarked session is under it (a spawn before its spawner's mark is
  found, one after is refused, under dund's lock), and the queue's start
  looks again under the session's lock, so a start in flight is seen by
  the stop or refused. Then deepest level first: each engine's
  `stop-all` (its turn, process groups, calls), then its engine stopped.
- **The root's engine runs on.** Its conversation goes on; only its
  children are stopped.
- **One result shape.** `StopAllResult` moved to proto: the engine's
  stop-all answer and dund's StopTree answer. Its Agents, unread since
  6f, now carries the stopped sessions' ids (an older engine's in-process
  children for a rollback). The line counts them as sub-agents.
- **Per-session Stop stays one session.** An interrupt and `dun session
  <id> stop` do not cascade (docs/sessions.md "The cascade").
- **Kept:** the person's own message to a stopped session reaches it (its
  engine starts); for the queue and spawns it stays stopped, as after the
  budget's Stop.

## 6g: the in-process path deleted; the rollback window kept (2026-12-29)

The last step of increment 6 (docs/notes/coordinators-and-asks.md "6g").
Nothing starts an in-process child since 6e; 6g deletes what read one.

- **Deleted, dead since 6e:** isChild(), Config.Parent, Config.AgentID
  and every site that read them (docs/notes/inc6-ischild.md "6g");
  `agents.notice_chars` (`/limits notice`) and its fold of a child's
  reports (foldChildNotices, the held reports of a cleared conversation);
  `agents.heartbeat`; Config.Persist; `dun ps`'s sub-agent trees
  (ProcSession.agents, ProcAgent); the child prompt (`systemChild`,
  `child-prompt.md`, `$DUN_CHILD_PROMPT`: a spawned child reads the
  session's core); Nudge's `agent`.
- **A deleted knob loads.** A config.json that names `notice_chars` or
  `heartbeat` under `agents` loads; `dun nudges` lists each as an unknown
  knob. No error, no migration.
- **Wire: delete only what changes no bytes.** Gone: SessionSummary's
  `parent`, Ready's `hosts_agents`, the `agent_history` and `agent_entry`
  events, Nudge's `agent`. This build writes none of them and reads none;
  an older reader gets the absence it got from 6f.
- **Wire: the rollback window stays through v0.27.x.** v0.26.x is cut;
  the next release is v0.27.0. Each field kept names its older reader and
  goes after v0.27.x: sesslist Row `parent` (dun-acp v0.26.x), Chat
  `spawned` (desk v0.26.x), SessionSummary `agent`/`title`/`agent_state`
  and LoadChildRow (this build reading a v0.26.x dund's rows), Agents and
  AgentInfo (this dund holding an upgrade for an adopted v0.26.x engine's
  busy children), AgentJobs and JobInfo `agent`/`step` (this ACP bridge
  showing an adopted v0.26.x engine's children's jobs), AgentCmd and
  AgentTold (this engine refusing a v0.26.x client's tell), the
  registry's args copy of the confinement (a v0.26.x dund after a
  downgrade), dund's `--persist` (a v0.26.x engine restarting its
  children). The read-only open of an `S.n` transcript has no end: it is
  history on disk.
- **`dun -p` starting dund: not built.** A spawned child's spawner must
  be a dund session (SpawnedBy, the grant chain, the settle report by
  PeerSend over the engine's link); `dun -p` runs its engine in its own
  process. Making it a dund client, as the TUI is, is a new seam
  (AGENTS.md: review up front). Proposed in the note, for Carl. Until
  then a spawn from `dun -p` is refused in words, as since 6c.
- **Wording:** `/persist` no longer says "its sub-agents": a spawned
  session has its own idle stop.

## `dun -p` prints the engine's events: one printer, one exit class (2026-12-29)

A' increment 1 (docs/notes/coordinators-and-asks.md "A'"; Carl approved
A' 2026-12-29). Before, `-p` printed by harness callbacks and its loop
was runHuman; `--engine --non-interactive` derived its exit status from
atomics set by emitTurnError. A dund client would have added a third
printer and a second exit derivation.

- **One printer.** `-p` runs runProgrammatic in its own process; the
  emitter hands each event to headlessPrinter (cmd/dun headless.go) in
  place of the JSON writer, in order, under its lock. The printer writes
  the answer on stdout, the work on stderr, and reads an ask's answer
  from stdin off the event path. It reads proto events only, so a dund
  client feeds it the same events (increments 3 and 4).
- **The exit class is on the events.** `error.end` (`failed`,
  `endpoint`, `cut`) marks the error that ended a turn; the emitter reads
  it off the events, a turn event clears it, and `exit.end` carries the
  last turn's. `--non-interactive` exits by `exit.end` (exitStatus:
  endpoint 3, failed 1, else 0). `-p` exits 1 when its first turn failed,
  as before. Additive: an older reader ignores both.
- **A failed turn halts `-p` as it halts `--non-interactive`**
  (emitter.halted): no drain turn after it, as runHuman stopped on a
  failed continue.
- **The `⚙` line rides the tool_result.** `ran`, the call as dun ran it
  (dun's tool name, its arguments clipped), set from the reporter
  (ToolEnd.Ran). Config.OnToolCall is deleted: the reporter writes only
  the call's frame.
- **The contract, pinned.** TestHeadlessGolden (testdata/headless) was
  recorded on the callback printer: a plain answer, a task from stdin, a
  tool call with its worktree diff, an ask answered from stdin, two usage
  errors (2), a refused request (1), ctrl-C (1). It passes unchanged on
  the event printer. Differences off stdout and the exit codes are listed
  in the note.

## A standalone `dun -p` refuses a session an engine runs on (2026-12-29)

Found in A' increment 1's review: `dun --continue -p` took the latest
session even while dund's engine ran on it, and both appended turns to
one transcript (TestHeadlessContinueRefusesALiveSession failed: exit 0,
the turn run).

- **A flock per session, not dund's registry.** `<id>.lock` beside the
  session file (sessions-and-dund.md "One engine writes a transcript"):
  shared for every `--engine`, exclusive for `-p`, non-blocking. It needs
  no dund running, catches two `-p` on one session, and the kernel drops
  it with the process. dund's registry knows only its own engines.
- **Shared for engines:** dund's restart starts the new engine before the
  old one has exited; two shared holders do not exclude each other.
- **Refused both ways:** `-p` exits 1 naming the session; an engine on a
  session a `-p` holds exits 1 at start the same way.
- **The lock file is the session's:** SessionPaths' `<id>.*` takes it to
  the archive with the rest.
- **Not seen:** an engine older than this build takes no lock.

## `dun -p` as a dund client, increment 2: dund's side (Carl 2026-12-29)

Carl approved shape A': `dun -p` becomes a dund client, in four increments
(docs/notes/coordinators-and-asks.md). Increment 2 is dund's side, additive;
no client uses it yet. docs/sessions-and-dund.md "Client-run sessions" has the
rules.

- **The client's env and dun, from its own user only.** `Create{env, exe}`
  starts the engine as the client's dun in its environment: the key and the
  flags `dun -p` was run with reach the engine as they do today. Taken only
  from a local peer of dund's uid (peer credentials). Memory only: a registry
  record would put a key on disk. Engine on stdio: a client-owned session ends
  with its client, so no next dund adopts it.
- **Client-owned ends with the connection.** Stop all, then its own engine,
  then out of dund's list. Not "forgotten" (the transcript stays, as a
  standalone `dun -p`'s does) and not a stopped row (a row anything could
  start again). No persist, resume or move: each would outlive the client.
  An upgrade waits for it while its client is connected.
- **Tree settled is dund's one check**, the queue's idle rule over the tree,
  plus no settle report in flight and no slot waited for. A waking peer
  message now counts as unread until a turn reads it (`Activity.Wrote`), for
  the queue's idle rule too: an owner sent a report keeps its slot until it
  reads it. No timer. A running job holds it, where the quiet end did not.
- **Create from inside a session is its spawn.** Which session: an engine
  among the peer's ancestors, else `DUN_SESSION` in an ancestor's
  environment. A process of no session of this dund (another dund's, a
  dun-acp agent's) still makes a root: it has no grant here to widen, and
  dun's own tests run from an agent's shell start dunds of their own.
- **Capability, not version:** hello's `caps` lists `client_run`.
- **The test binary has no /proc by default** (`procRoot`): run from an
  agent's shell, every Create would read as that session's.

## An unread report holds no slot (Carl 2026-12-29)

Carl: "The slots are the queue processor, not resource locks." Increment 2
counted a waking peer message as unread for the queue's idle rule: an owner
sent a report kept its slot until a turn read it, and every slot could go
to owners waiting on reports while the session that writes or reads them
waits for one.

- **The queue's idle rule is as before increment 2:** a user message unread
  counts; a waking peer message does not. Supersedes increment 2's "an
  owner sent a report keeps its slot until it reads it".
- **tree_settled keeps it** in its own predicate (`settleIdle`); the queue
  never reads it.
- **No yield, resend or timer added.** A report an engine had not begun to
  read when a yield stopped it is lost, as before increment 2. The full
  worker queue is proposed (docs/notes/coordinators-and-asks.md) and waits
  for Carl's go.

## An older host's /api/: older documents, and a guard (Carl 2026-12-29)

Carl hit "Couldn't read updates: Cannot query field "check" on type
"dun_SelfStatus"": a new desk against a host whose dun-acp predates
0ab47638. The Updates screen updates a host, so that host could not be
updated from the desk. docs/dun-acp.md "The desk against an older host" has
the rules.

- **Older documents, generated, in the gat client.** On graphql-go's
  schema-lacks errors the client sends the op's older document once
  (older.ts: the document without `OPTIONAL`'s fields), else falls to the
  old route as a `NoAPI`. Chosen over a capability announcement: the hosts
  in the field announce nothing, and an older gateway is the case to serve.
  Chosen over a per-query split: one rule in the client for every op. No
  runtime query editing: the bundle has no graphql runtime.
- **Each field a host may lack is listed with what the desk does without
  it** (`skew.ts` `OPTIONAL`). An unlisted one fails skew.test.ts; so does a
  stale one.
- **Pinned to bde95865, every schema since.** The desk's release window
  (the last released minor, v0.26.x) has no /api/: no tag carries
  api.graphql, and those hosts take the old routes on a 404. The unstable
  builds since bde95865 serve /api/. One pin misses a field under one the
  pin lacks: bde95865 has no mutations, so RunUpdate's `check` shows only
  against f8935a52 to cfadd497, which have the mutations and not `check`.
  So the guard checks each commit that changed the schema. Moves to the
  oldest served release's tag once that tag has api.graphql.
- **Found now** (bde95865 to now): Updates' `check`, `canRollback`,
  `rollbackWhy` and `rollbackSelf`; Model's `sidebar`; trust's `RunView`
  `fingerprint` and `fresh`; every op added after its first /api/ (all
  mutations; nudges, downstream, setup, modelCheck, updates, usage*; the two
  subscriptions). Older documents: Model, Updates and its six mutations,
  AskTrust, ApproveTrust, DenyTrust.

## A conducted close runs done when's check (2026-12-29)

A trial closed two steps whose checks were `false` and `test -f nope.txt`
under `--conduct`: both closed, unchecked. `closeRuns` skipped every close
under conduct, on the reading that a join had run the check, true only
for a step whose child reported.

- **Every close runs the check once, conduct or not.** It is skipped only
  when the step's child's last report passed it (`stepKid.passed`).
  A close while the child works, or of a step no child took, is checked.
- **The join reuses the report's check** (`checkBeforeDone`'s result,
  `joinCtx.pre`): before, a conducted report in the shared tree ran the
  command twice.

## Conduct dispatches every ready step (2026-12-29)

A trial imported a conducted plan with no `agent:` lines. The import said
"dun gives each ready step to a sub-agent … Ready: 1, 2, 3", then nothing
ran. `conductNext` and `agentRunWith` passed only `agent: sub` steps
(506fc538: "A step with no agent field dispatches to the main agent
exactly as before"), while conduct refuses the main session's `[>]` on a
todo step: such a step waited forever.

- **Under conduct the `agent` field is not read.** Every ready step goes
  to a child, as docs/sessions.md and plan-format.md said; `dunctl agent
  run --step N` takes a main step too. Without conduct, only `agent: sub`
  steps go to a sub-agent (plan go, a loop's firing, agent run).
- **A delegated step is not dispatched**: its owner works it.

## A step's child sees its bash writes into the plan's files: (2026-12-29)

A trial's step 2 child ran `echo two >> a.txt`, a.txt in busy step 1's
`files:`. The join said "It conforms": files changed came from the write
tool's calls only.

- **The child stamps every step's `files:` around each bash call**
  (`--step-files`, `stepwatch.go`): size and mtime, sha256 when those
  moved. A file whose content differs after the call is one it changed:
  its run's `Written`. The join and `crossWrite` are unchanged.
- **Around each call, not from the child's start to its report.** In the
  shared tree a sibling writes its own files meanwhile; a whole-run window
  put those on the reporter (a deviation for both and a false re-read).
  Per call, only a long call that overlaps a sibling's write still does.
- **Not a worktree diff:** conduct's worktree and copy isolation are
  refused until their merge is built, so the shared tree is the case to
  see. The stamps run in the child's workspace, a worktree's too.
- **Not seen:** a background job's writes after its handoff; a bash write
  outside every step's `files:` (a conformance problem dun cannot see).

## A control that calls dund runs off the input reader (2026-12-29)

The person's `/artifact chat` sent `plan_spawn` from the engine's input
reader, the only reader of dund's replies. The call waited for a reply only
that reader could read: the engine took no input for 2 minutes
(spawnTimeout), and the chat's report behind it was lost. `/plan spawn` ran
detached and did not wedge.

- **Rule:** a control command that may call dund runs off the reader, as
  one that asks the person does. `ctrlCmdOffReader` (cmd/dun/servers.go)
  replaces `ctrlCmdAsks` and names them.
- **The ones found:** `artifact` (plan_spawn); `/plan tell` (msg to the
  step's child); `/file` (a server restart's mcp_share); dund's
  `plan-import`, `plan-answer`, `plan-block`, `plan-xneed`, `plan-raise`,
  `plan-field` (a plan edit tells a step's owner, the conductor starts a
  child, plan-block reads the ask record, plan-import hands dund its asks).
  The plan controls run one at a time (planCtlMu): each edits the one plan.
- **Guard:** `peerLink.callFor` refuses a call made on the reader at once
  (cmd/dun/onreader.go, by goroutine id), and says so on stderr. A command
  missed here fails in its reply; it no longer wedges the engine.

## Archive stops the tree; --idle counts spawned sessions (2026-12-29)

A trial archived a coordinator whose children's engines ran: `dun sessions
archive <root>` and `stop <root> --archive` printed "kept <child>: its
engine runs … nothing to archive". `stop --idle --all`, which the list's
footer recommends, left the idle children running.

- **Archive and prune of a named tree stop it first,** after the y/N,
  which says how many engines it stops: dund's `stop-tree` on the named
  session, then its own engine. A running session not named (a prune by
  age) is kept, and keeps its parent, as before. The gateway's archive
  (the desk's Close…) runs `stop-tree` before its cascade.
- **`--idle` counts a spawned session idle** (`session.idleForPerson`):
  owning its plan keeps the engine for the queue and its moves
  (`session.needs`, unchanged), not against the person's stop. Its next
  message starts it again.
- **A selected child comes before its parent** in the cascade
  (`withChildren`): in a prune by age it came after, so a kept child did
  not keep its parent, and dund's forget of the parent would take it.

## A root's budget counts its tree; dund checks it (2026-12-29)

A trial's root at `/budget cost $0.10` read "cost $0.01 of $0.10" after its
child spent $0.25, and kept spawning. dund summed a tree's spend (6c) only
against a spawned session's budget; a root's was its engine's alone, and
the engine sees its own requests only.

- **One rule:** every session's cost budget is checked against its
  SpawnedBy tree, the root's too.
- **One owner per check:** dund checks the tree (`budgetCheckUp`,
  `budgetAbove`); the engine's meter checks its own requests, as before.
- **The root's budget reaches dund** on its spend event
  (`proto.Spend.cost_budget`, sent at once on a `/budget` change). dund
  takes it when the engine's value changes (`rootBudget`); a root paused
  at its budget goes on when a new one is above its tree's spend
  (`budgetRearm`). Its Add $X sets the engine's `/budget cost` to match.
- **`/budget`** asks dund for the spend of the sessions under it (peer op
  `tree_spend`), so it runs off the input reader.
- **A paused root still gets its children's reports:** delivery gating is
  the queue's, for spawned sessions only.

## A complete ask and a step's critic (Carl 2026-12-29)

Carl named five workflows; F21 (a step gets a critic) and F22 (a complete
ask) are built (docs/notes/complete-ask-and-critic.md).

- **The completeness check is the rephrase call, not a second one.**
  `rewriteOnce` is the one rewrite side call; /rephrase and the check pass
  their own instruction. Kind `complete`, on the session's side runner.
- **The person sees an ask, not a new UI kind.** The main agent's own ask
  node ("Start work on this brief?", accept, edit, use my words) with the
  rewrite and their words in `ask-rewrite.md`. No model turn runs until
  they answer; a message while it waits drops the ask and starts work.
- **Only a root's first ask is checked.** A spawned session, a step's
  child, a discussion, an owner, a later message: never. One call per ask.
- **A child's brief gaps go to the parent, once.** `agent run --brief` is
  refused with the parts; the same brief again spawns, so a parent that
  judged the gap irrelevant is not looped. A step's brief gets no call: it
  is built from a validated step.
- **The critic is a spawned session, not a side call.** It reads the tree
  and runs commands, and it counts against agents.max like any child.
- **The critic never gets the author's report.** Only the step, its done
  when, the files changed, their diff and the checklist.
- **Two reopens, then the parent.** Matches conduct's reopen limit.
- **The verdict is a dun field on the step** (`critic:`), so the desk's row
  reads it from the plan listing it already has; no new store.

## A complete ask starts work on the rewrite (Carl's coordinator 2026-12-29)

The first build held every incomplete first ask for an accept card: the
person became the step every ask waited on. product.md's Goal: "The person
is brought in only for judgment, with the context and a recommendation."
This replaces the accept card of "A complete ask and a step's critic".

- **Work starts at once on the rewrite.** It is a decision made for the
  person: one line, "Working from a completed brief: <parts> filled in.
  Reply to change it.", and the file with the rewrite beside their words.
  No F13 record exists yet; when one does, the rewrite is one of its
  entries.
- **A reply changes the brief.** Their next message is recorded in the
  file and read as the change.
- **Only a BLOCKING open question holds,** one where a wrong guess wastes
  the work: asked alone, with options and a recommendation, on the ask
  card as built. At most one per ask.

## Intake: the person says so; the approval runs what they saw (Carl 2026-12-29)

F19: meeting notes become one list of obligations, fixed in one pass and
approved. Decided (docs/notes/intake.md; an architecture review before the
build found the approval forgeable and the file racing the card):

- **The person says so:** the message's first word is `intake`. A model's
  guess that splits one ask into seven costs more than the word.
- **One list, the existing ask shape:** an approve ask on a step, its doc
  the file, the file the step's raw artifact. No new UI kind; the desk's
  raw edit is the in-place fix, and an edit is asked again.
- **The approval runs dund's copy of the version shown**, never the live
  file: a file changed since is asked again and nothing starts. An
  approve ask's answer from inside a session is refused, as a
  proposal's: approvals are the person's.
- **Only the control starts work.** The wake runs no turn; a message
  that looks like an approval starts nothing.
- **One record of each line's state** (`intake.json`), written before and
  after its act; a line found mid-act after a restart is the person's to
  check, not done twice.
- **One dot:** another coordinator's ask gets a message with the delta;
  this coordinator's own ask gets a refinement. No other root's plan is
  edited.
- **The F22 check completes each new brief and never holds it:** the
  approval was the person's judgment.
- **Two kinds of item:** `meeting` (its items' addresses) and
  `investigation` (done only with a report on it).

## Session ids are claimed host-wide; dun's temp dirs are private (2026-12-29)

Found by review. Ids are the time to the second. NewSessionFile (a
standalone dun) checked O_EXCL in its own workspace only, so a dun in
workspace B and a dund spawn in A in the same second got the same id and
one `/tmp/dun-<id>/`. ctl.Listen removed the first session's "stale"
ctl.sock and bound its own; its Close later deleted it. And `/tmp` is
shared: MkdirAll took a `/tmp/dun-<id>` another user made first, who could
then bind the socket and read the tokens sent to it. `dun-jobs`,
`dun-plans`, `dun-bg`, `dun-mcp`, `dun-stdin-*`, `dun-acp-<uid>`, the
TUI's dumps and a long home's dund and mcp sockets were the same class.

- **One id maker:** `harness.NewSessionID`, for NewSessionFile and dund's
  newOwnerFile. The claim is an exclusive Mkdir of the session's dir in
  `<temp>/dun-<uid>`, then O_EXCL on the transcript; a taken id gets the
  next `-N`. The id's shape is unchanged (`20060102-150405[-N]`), so old
  ids, links and the address grammar still parse. Device-made ids are
  random and keep their own maker (proto.NewDeviceSessionID).
- **One maker of private dirs:** `ctl.PrivateDir` (and `ctl.TmpDir` over
  it). Each dir is made 0700 and checked at every open: a dir, not a
  link, this uid's, no group or other bits; refused with the reason
  otherwise (`internal/ctl/rundir.go`).
- **Two roots.** `<temp>/dun-<uid>` holds what dun saves: the session dir
  (isolation tmp), `jobs/`, `plans/`, `bg/`, `mcp/`, `stdin/`, `acp/`,
  the TUI's dumps. `$XDG_RUNTIME_DIR/dun` (else the same temp root) holds
  sockets only: a session's `<id>/ctl.sock`, the gateway's mcpx socket.
  Why (the coordinator, 2026-12-29): `$XDG_RUNTIME_DIR` is a tmpfs capped
  at about 10% of RAM and removed at logout; on a box with lingering off,
  a logout would lose a job's output mid-run. A socket is small, and its
  loss at logout is harmless. Under `--docker` the socket's dir is
  mounted read-only at its own path beside the isolation tmp.
- **A long home's sockets** (dund's, its mcp socket): `<name>-<hash>.sock`
  in `$XDG_RUNTIME_DIR` as before, else in `<temp>/dun-<uid>` (was the
  shared temp dir). One rule, `ctl.HomeSocket`, for dundcli, the gateway
  and mcpx's lookup, which had three copies with two length limits.
- **Listen never takes a socket it did not make:** removed only when it is
  this uid's socket, in a dir of this uid others cannot write, and a
  connect is refused. Close removes the path only while it is its own
  socket (same inode).
- **Upgrade:** readers try the new path, then the pre-v0.27 one, for one
  release; each is marked "Remove after v0.27.x". A session's socket
  (`<temp>/dun-<id>/ctl.sock`, `ctl.SockPaths`), a long home's dund and
  mcp sockets in the temp dir (`ctl.HomeSocketPaths`), and a session's
  `<temp>/dun-jobs/<id>` (read only when this user's: `ctl.OwnLegacyDir`).
- **dund writes to the dir its engine reads.** A beta dund re-execs onto a
  new build while older engines stay up (one on dev.829, 2026-12-29), so a
  gate's spilled output follows the engine: the private jobs dir when its
  link hello or ready lists `private-tmp` (`proto.CapPrivateTmp`), else
  `<temp>/dun-jobs/<id>` when that dir is this user's; else the output is
  not saved and the block says why. Never a shared dir another user made.
  Remove after v0.27.x.
  The gateway still serves images from `$TMPDIR/dun-*`. The in-memory
  plans and bg dirs, the stdin FIFOs, the gateway's own dirs and the
  TUI's dumps have no reader in another process: no old path.
- **Not changed:** dunhome's test home (`<temp>/dun-test-home-<pid>`, a
  test binary's only); MkdirTemp dirs (exclusive and random already).

## Closed asks are kept and discussed; an ask in full is one column (Carl 2026-12-29)

Carl, at step 18: "no way to approve, and the UI is pretty bad with the
discuss on a sidebar"; "'This ask is answered or cancelled.' is also
stupid, we should be able to see past asks and their answers"; "we
should still be able to discuss with it in case there was a problem or a
mitigation/change"; "each node gets its own agent". The missing bar was a
bug: AskFullView had no key, so the last ask's "said" closed the next one
(fixed alone first). Decided (docs/asks.md "Closed asks"):

- **One record, the ask store.** An answered ask goes to plan-asks.json
  `closed` with `status: answered` and `answer` (by, at, words, choice,
  note, rejected), beside withdrawn, dropped and decided ones. Any ask on
  a step is kept, not only proposals. No second store; `decided` stays
  the proposals' status record.
- **What happened after is read, not stored.** The listing adds
  `outcome` from the step now: status and account.
- **Kept until the session is deleted**, no cut by age, at most 2000 a
  host. The desk hides those of an archived root; dund does not know
  archives, and unarchiving lists them again.
- **The existing route.** GET /plans `closed` carries them; an older host
  sends none with an answer, and the desk says nothing about it.
- **Discuss is the node's own child, open or closed.** The full view's
  attach-the-asking-session path is gone: one way for asks and reviews
  (Discussion.tsx). A closed ask's key is `closed:<step>`, one per node;
  its brief has the answer and the outcome; it changes nothing of the
  plan: revise, withdraw, interpret and propose are refused, naming
  `dunctl msg <parent>`, and the parent edits the step or proposes again
  (one dot).
- **One column on both sizes.** Head and question over the page's
  scroll, document, folded context (none when it adds nothing to the
  head), the discussion below the document, the bar at the bottom. A
  closed ask has no bar: its record is the first section under the
  question, Discuss on its right. ArtifactView and its tabs and composer
  went.
- **The discussion grows from its content**, on the page's background:
  no fixed height, no fill. The head stays over the scroll rather than
  scrolling the new message into view: on a 900px window a reply would
  push the question out otherwise; the page follows the discussion's end
  unless the person scrolled up.
- **Quote by selection, phone and desktop.** Words selected in the
  document show "Quote “…”" over the bar; it opens the discussion and
  puts them in its composer as a "> " quote. It replaces the phone's
  tap-a-passage into the asking session's chat, which went with that
  chat; the passage anchor (file, revision, lines) is not sent.

## Build once, promote (Carl 2026-12-29)

Carl: the release process "best in class, highest success". A final tag
rebuilt the rc's commit with the final's version stamped, so the final's
bytes were never tested as an rc. The design is docs/notes/build-once-promote.md;
the graph docs/graphs/build-once-promote.yaml. It refines "Branches: dev, vN.x
release branches, RC tags" ("release.yml builds it again with the final
version stamped"), which stays true until increment 4.

- **Two names.** The binary keeps its build identity (the tag it was built
  as, the commit). The release name is the signed manifest's version it was
  installed from, kept beside the binary in `<binary>.release.json`.
  config.json stays settings; the record is state, beside the file it names.
- **The manifest already had both fields.** The top `version` is the
  release; `artifacts.<name>.version` the build tag. A promoted final keeps
  the rc's tag there. Older updaters compare that field with their own
  stamp, so they install the rc's bytes once and stop: no new schema, no
  reinstall loop. `artifacts.<name>.commit` is added, omitted before.
- **`--version`'s first word stays the build tag.** DunVersion, the smoke,
  and older gateways read it; dev builds print and sort as before. The
  release name follows in the parentheses.
- **No stamped build id.** Go's build ID is in every binary and
  content-derived; with reproducible builds (tag, commit) names one set of
  bytes. A run id stamped in would break reproducibility.
- **Skew checks keep the build tag.** "Same binary?" and "has this code?"
  are build questions. The release name is for channels, floors, the
  registry's version filter and what a person reads.
- **Archives are copied into the final's release folder,** same bytes, so
  a final's page has its files and checkrelease keeps one URL base. The
  rc's release is not touched.
- **Provenance is extra.** minisign/websign stays the updater's trust root;
  SLSA attestations are for people and audits.
- **Increments 3 and 4 change release.yml** and get a review before they
  run on a real tag. Increment 2 ships in a final built the old way first,
  so the field reads release names before any promotion.
- **Known gap.** A final with no record (unpacked by hand, or by
  install.sh, which does not write one yet) follows beta (its tag is an
  rc) until its first check relabels it, or `--channel release`.

## Build once, promote: update.json names only the default channel (2026-12-29)

A review of increment 2 found the inference from `update.json` (staged
this rc, seen its final) naming an rc a final it never installed: a host
on v0.26.0-rc.2 with no record ran `--channel release` once v0.26.0, built
at its own tag, was out; `verified` saved version v0.26.0, judge read the
name as v0.26.0, and nothing was installed, for good.

- **Two functions.** `update.ReleaseName`: the record, else the build tag;
  judge, leaving, the replay floor, `Accepts`, the registry and displays
  read it. `update.ChannelName` adds the inference, and only the default
  channel (`ChannelOf`, `ReadChannel`) reads it. A promoted final still
  renames through sameBuild.
- **A relabel that cannot write its record fails the check** and names
  nothing (it relabelled on every check).
- **The gateway and the managed dun read ChannelName per call**
  (`Server.ChannelName`, `Managed.ChannelName`): an update renames the
  build in place.
- **`dun update`'s latest is the newest release's name** in a run as in
  `--check` (`Result.Latest`).
- **For increment 4:** the replay floor reads the build tag when the
  artifact is this build, and promotion republishes beta-channel in the
  same step (docs/notes/build-once-promote.md "Promotion").

## Watch and deadline: step fields, dund's own ask, a control for the switch (Carl 2026-12-29)

F23: "watches that check, status on things, and escalate or alternate on
deadlines". docs/notes/watch-and-deadline.md.

- **Step fields, not a record kind.** `deadline:`, `warn:`, `on
  deadline:`, `fallback:` beside `watch:`. The step is the ask's edge into
  the plan, the plan file the store, `.runs/<key>/state.json` the clock.
  A record kind would bring a store, owner rules and a desk view of its
  own.
- **One engine.** A deadline is an entry of Live's trigger engine with no
  gate. No new timer, no new loop.
- **The status line is dun's.** Written at each run, no model turn;
  listed on the ask, not kept on it.
- **Escalate is dund's own ask,** like the budget ask: the existing card,
  the one ask store, its answer applied by dund (switch, more time) or
  told to the owner (drop, go back). Not owner first: the deadline is the
  person's line.
- **Alternate is a plan edit by the engine** (control `plan-deadline`),
  never queue code: the queue reads the switch as any edit.
- **Known gaps.** The gateway's Live has neither hook (the owner is woken
  to do it); an ask with no step has no deadline; a watch is not fed by
  events.

## Build once, promote: a final promotes its rc (increment 4, 2026-12-29)

A final tag on an rc built since increment 1 ships that rc's bytes. Design
and flow: docs/notes/build-once-promote.md "Promotion". For review before
its first real tag.

- **One route.** `tools/release-route.sh` answers build or promote; `make
  tag` prints it before tagging, release.yml's route job follows it. An rc
  whose manifest names no commit (built before increment 1) is built from
  source. A draft rc, one with no signature, or one naming another commit
  is refused before a tag exists.
- **The verifier is the updater's.** `mkmanifest -promote` checks the rc's
  signature with `update.VerifyManifest` and each archive's sha256 and size
  against it, in Go; shell only downloads. It copies the archives hashed as
  written, so the bytes uploaded are the bytes checked.
- **The final's manifest is the rc's, renamed.** Top `version` the final,
  a new `published` (a beta client refuses one published before a manifest
  it saw), URLs in the final's folder; build tag, commit, sha256, size,
  tools and key_next unchanged. Carl signs it as any release.
- **No rebuild, no compare.** The rc's run built, reproduced and attested
  those bytes. The smoke runs again on the copies (the draft uploads what
  started). The promote run attests only the manifest it wrote.
- **The signing step checks the bytes itself.** sign-release.sh trusts
  neither the promote job nor the draft: for a promoted draft it downloads
  the rc's own release, checkrelease -rc verifies the rc's signature with
  the tag's key and requires every archive's sha256 and size, the build,
  the commit and the notices to be the rc's. Anyone with contents: write
  could otherwise swap the draft's archives and rewrite its manifest.
- **A way back.** release.yml's input `how=build` builds a final from
  source whatever its rc; `make stage` is the local one.
- **The notices stay out of the manifest.** A manifest artifact is a
  release version and per-platform files every client parses; one text
  file is not worth the schema change. Each archive's copy is signed by
  its sha256; the loose asset must equal the rc release's.
- **Beta-channel keeps one publisher,** sign-release.sh: the final, newer
  than every rc, goes there in the run that publishes it. A rerun on a
  published release whose signature verifies does that step only.
- **The replay floor is the build tag for a manifest of this very build.**
  A host renamed the final on beta meets beta-channel's rc manifest until
  the upload; by its release name it was a replay.
- **Old updaters.** v0.25.0 and v0.26.0-rc.2 install the rc's bytes once
  and stop. Their `--check-accepts` does not exist, so the promote job's
  check (release and rc) does not ask them. Dev builds between
  `--check-accepts` and increment 2 would refuse a promoted final on
  release; no channel's newest is one.
- This refines "Build once, promote (Carl 2026-12-29)": a final is no
  longer built again once its rc names a commit.

## Watch and deadline: the switch is answered (2026-12-29)

`plan-deadline` was fire-and-forget: a refused switch did nothing at the
deadline and told no one.

- **The engine answers** ok, or refused with the reason
  (`proto.PlanDeadlineOK`, `PlanDeadlineRefused`), in the control's event.
- **dund reads it on the session's log** (`deadlineSwitch`), the request
  named by its rid. No timer: the answer, the engine's state event
  (stopped, gave up, restarting: what the start and exit paths append) or
  dund's close ends the wait. A failed send or start, or no engine after
  the send (a plan owner's control queued for a slot), is no answer at
  once. No change to the session's event loop.
- **Refused or unanswered escalates**: the deadline's ask, the reason in
  its why, the owner woken, whatever `on deadline` names. With `escalate`
  too, the ask waits for the answer: after a switch it says so.


## The smoke: tree checks, tests that name a file, wider shards (2026-12-29)

CI's smoke ran 190-435 s on a 120 s budget; 8cbddd8d landed red because a
whole-tree test lived in cmd/dun, which the smoke did not run. The
numbers: test-times.md "The smoke's time".

- **Tree checks run on any Go change**: statelint, fmtcheck, testlint,
  composition, srclint, graphview. A test that reads every source file
  goes in one of them, never in a large package: cmd/dun's download-path
  walk is tools/srclint's now.
- **A test that names a repo file picks its package** when that file
  changes (tools/test-changed.sh: a `../` literal, a
  `filepath.Join("..", ...)`, or a root-relative literal of an existing
  file). Over-picking costs time; a miss lands red.
- **Shards**: harness 6, acpgw 6, cmd/dun 3, dund 2, listed in one
  `go test -list`. The same tests, split; the full suite uses them too.
- **The smoke's go test is `-vet=off`**: pre-commit's `go vet` beside it
  vets the same packages.
- **Reruns of the changed tests** run side by side, after the main run,
  never beside it (a test runs in one process at a time).
- **Nothing moved from the smoke to the full suite.** The importers were
  already the full suite's ("Three test tiers").
- **The guard**: test-changed ends with the 5 slowest packages and tests
  and the load; testbudget drops a cached package's replayed times.

## The work queue pulls (2026-12-29)

- **The engine asks, dund answers.** `proto.Next` from one call site in
  the engine's loop; dund answers with one item, a grant, or later. The
  slot is the queue's held mark only.
- **Why not push.** worker-queue (be43d274) pushed items and rebuilt the
  engine's turn from acks and events; two processes kept one lifecycle,
  and each review round found a new hang between them. Pull keeps it in
  the engine.
- **The ledger is the conversation.** An item's id rides the record line
  of the entry it became, in the same write. dund drops the item when a
  Next names it. At least once across a crash, once after a commit.
- **Push stays for an older engine.** Negotiated per attach by caps:
  `proto.CapPull` in the hello or Ready, then dund's control `next on`.
  Never a flag: an older engine refuses one and exits. dev's push path is
  unchanged.
- **A rollback to an older dund runs an item twice, at most one a
  session:** the item a pull engine committed and whose Next the newer
  dund never read is still in the registry's queue, and the older dund
  pushes it.
- Note: docs/notes/work-queue-pull.md. Graph: docs/graphs/work-queue.yaml.
- **A quiet item commits when the engine queues it.** It runs no turn, so
  its slot ends at the next Next; it waits in the harness queue for a
  turn, in memory, as a pushed quiet message does.
- **A parent's word to its own child always may wake it**, as a child's to
  its parent does (within 20 an hour): a step sent back by its done-when
  check must not wait for the child's next turn (trial s2d).
- **A turn waiting on a question keeps its slot; the asked session is
  admitted past the cap** (the coordinator's call after review rounds 4
  to 6, for Carl's veto). Giving the slot back during the wait (a `wait`
  Next) found a new bug in each of three rounds, all in that path.
  Instead a session an open ask waits on is Asked (OwnerNow.Asked, read
  from the asks at each kick): the queue starts it past plans.running and
  agents.max. The asker is blocked on the answer, and an answer a blocked
  turn needs never waits. Asked lifts the caps only: a pause, the Hold (an
  upgrade pending) and the folder lock still hold it back. Bound: one
  over the cap per session with a question waiting on it, while it is
  Asked; the asker uses no model while it waits.
  Round 7 replaced a one-shot Take at the ask (admitAsked): an exit, a
  failed start or a pause undid or leaked it. A one-time event standing
  in for durable state; the state is the asks, so decide reads them.
  Round 8: an ask counts only while its asker's turn is blocked on it
  (loaded, asking); an owner over the cap and not Asked gives its slot
  back at its Next; only a pause's turned-away work is queued again.
  Round 9 (the architecture review): the shared cause of rounds 7 to 9
  is a stored set (Queue.wait, then marks: admitAsked's Take, pausedOwed,
  extra) tracking facts that are derived (owed, Asked), so each edge (a
  pause, a failed start, an exit, a restart) needed a hand-written
  resync. Now who waits is derived at each kick (OwnerNow.Owed), the wait
  times are order only, and startFailed is the one mark (safe to lose:
  one retry). Past the cap, the latest come of the holders give back.
  Then the Asked lift went, superseding "the asking turn keeps its slot;
  past the cap" above: no turn blocks on a session's answer. planAsk
  addresses an ask to a session only with no Owner, and each such ask
  comes from askNode, which returns at once; an ask step's owner blocks,
  but asks the person. The deadlock of rounds 4 to 6 existed only in the
  test fake. No runtime guard: a real ask_user id is a message id, never
  an ask record's, so a check matching them could not fire; the
  invariant rests on askNode returning and an owner's ask having no To.

## `dun -p` goes through a running dund; it never starts one (A' increment 4, 2026-12-29)

`dun -p` runs as a client of the dund of its DUN_HOME when one answers
(docs/sessions-and-dund.md "Client-run sessions"). `DUN_P_DUND=0` runs it
standalone, the way back for one release: remove after v0.28.x.

- **It never starts a dund.** A dund a `-p` started would outlive it: in
  CI, cron or a systemd scope it never exits, and one started in the
  person's `~/.dun` resumes and adopts their sessions. The run dials
  (`dundcli.DialRunning`); with none answering it runs standalone and
  says nothing. The TUI's `dundcli.Dial` still starts one. This also
  drops the cold start's cost.
- **Inside a session it is standalone.** An agent's bash carries
  DUN_SESSION and DUN_CTL; through dund its `-p` would be the session's
  spawn, held by the folder lock while the parent's turn holds a slot (a
  hang until the bash timeout), or withheld by a spent budget (exit 1).
- **dund refuses a client run from inside a session too.** The
  environment check misses a hook, an MCP server or `env -i` in a
  session's tree. dund finds the session by the process tree
  (`callerSession`) and refuses a client-owned Create
  (`proto.ErrClientRunNested`); the run is standalone, silent.
- **An upgrade pending refuses a client run.** The upgrade waits for
  every client-owned session (waitsUpgrade), so a stream of `-p` runs
  would delay it without bound. dund refuses the Create
  (`proto.ErrClientRunUpgrade`), and the run is standalone. The run reads
  Hello's `upgrade` first, and an EOF at the Create (the drain) is a
  fallback too.
- **A wedged dund costs `dundcli.HelloWait` (15s).** One that accepts
  and never answers the hello: the run says so and is standalone.
- **`--key` is Create's Env.** The engine gets it as `DUN_LLM_KEY`: out
  of argv, and dund logs no Env.
- **The other fallbacks stay.** A flag the feed does not carry (the
  table); an older dund without `client_run` and `quiet_jobs`. Each
  fallback but a failed hello is silent; `DUN_P_DUND=1` says why. The
  version-skew line went silent rather than once per dund version: no
  marker file to keep.
- **A root `-p` lives in the person's dund**: the desk shows it, and a
  desk Stop all or a dund stop ends it.
- **The resume hint** of a failed `--worktree` run takes `--worktree`:
  the transcript is the workspace's either way, and the resume reuses
  the worktree its edits are in.
- **Scripts and tests.** tools/nightly.sh (its startup measure is one
  engine's), tools/plangate, bin/ux-round and tools/promptsize set
  `DUN_P_DUND=0`, with why; so do cmd/dun cli_test's runDun (the real
  HOME) and record_oldengine_test. TestHeadlessGolden is the standalone
  record. The through-dund tests start a dund for their HOME and stop it.
- **Measured** (2026-12-29, load 103 to 141, a scratch HOME), before
  the no-start rule. The stub model, `dun -p "say ok"`, 5 runs each,
  median wall time: standalone 655 ms, through a running dund 772 ms
  (+117), through a dund the run started 845 ms (+190, no longer a
  path). The coding lane: the model's time varies by seconds run to run,
  more than dund's cost; stdout and exit codes the same either way
  (plover, blue, started; exit 0). A nested `-p` in a session's bash
  under `--sandbox balanced`, coding lane: standalone, 11.3 s, no
  30 s wait.

## Decisions made for the person are one record kind (F13, 2026-12-29)

A call an agent made that the person could have made is a decision
record in the ask store, beside closed asks (docs/asks.md "Decided for
you", docs/notes/decisions.md).

- **Fields.** Who (session, step), what (question, choice), why, the
  evidence, when, the source, and, once reversed, by whom, when, their
  words.
- **Sources.** A question its asker closed with no answer (`ask`; the
  closed ask stays, `decided`); work started on a completed brief
  (`brief`, F22); a deadline's switch to the fallback (`alternate`,
  F23); `dunctl decide` (`agent`, new: nothing recorded an agent's own
  call before).
- **An engine records only its own `brief` and `agent`.** dund sets the
  session, id and time. `ask` and `deadline` are dund's.
- **Listed apart from answers.** PlanList and GET /plans give
  `decisions`, newest first.

## A decision's reversal is one step, the person's (F13, 2026-12-29)

Reverse (`reverseDecision {id, words}`) sends the person's words to the
deciding session as a work item naming the decision (PeerMsg
`reverses`), then marks the record reversed (by, at, words).

- **The person's only.** Refused from a process inside a session (the
  approval rule, insession.go, plus the engine's process tree) and for
  another principal's decision. An agent that wants a call undone asks.
- **Send first, then mark.** A reversal the session never got is not
  recorded: the person sees it unreversed and tries again.
- **The deciding session, not its parent.** It made the call and holds
  what it led to. A closed ask's discussion still messages the parent;
  that path changes nothing.
- **The mutation only.** No REST route beside it: the desk's calls are
  GraphQL (docs/notes/api-stack.md).

## Decided for you is a fold in Your asks, opened in place (F13, 2026-12-29)

Your asks gets a "Decided for you N" line per root session, above
Answered (docs/asks.md "Decided for you").

- **Opened in place, not a page.** A row opens its reasoning under it:
  four plain lines and one box. A page per decision would be a second
  view to learn for the same few lines.
- **Reverse needs words.** The deciding session acts on them; a bare
  "reversed" tells it nothing to do.
- **A decided question leaves Answered** once it has its record; a host
  that keeps none leaves it there.

## Decisions in their own file, a reversal claimed before it sends (F13 review, 2026-12-30)

- **decisions.json, not a field of plan-asks.json.** A dund rolled back
  to before F13 reads plan-asks.json into its own struct and writes it
  back: a field it does not know is gone. It never opens decisions.json.
  The file numbers its ids itself, so an index set aside (.bad) gives no
  id twice.
- **Claimed, then sent, then marked.** Two reversals at once both read
  "not reversed" and both reached the session. The record is now
  claimed under the store's lock first: the second is refused before
  anything goes. A claim whose message did not go is given back.
- **500 per principal, reversed first.** A global cap let one tree's
  loop evict another person's list. A reversed decision has been dealt
  with: it goes before an open one.
- **decide at the peer rate.** 6 a minute per session, the peer
  budget's shape. A reversal is exempt: the person's, once per decision.
## An approval is checked against dund's record, not the session's (2026-12-29)

The F20 review found the approval records in the plan dir (intake.json,
findings.json, answers/), which the session's model can write: a list
set approved there would start work no one approved. Decided:

- **dund keeps the hash of the text shown** on its decision of an approve
  ask (`DocHash`, "sha256:<hex>"), and names it in the control's line
  beside its copy. The decision is kept before the control goes, and taken
  back when the control does not go, so the engine acting on the control
  finds it.
- **dun starts an approved version only when dund's record says so**
  (`approvedText`): the ask the copy is of, approved, on that step, with
  the copy's hash, read through the proposal status. One helper, for
  intake's list and F20's pick.
- A record approved in the session and not in dund's is `refused`, and
  the person is told; dund not reached is tried again at the next turn.

## Improve the process: findings are a format dund reads (2026-12-29)

F20 (docs/notes/improve-process.md, docs/graphs/improve-process.yaml).
Decided:

- **One format in the report file**, not a second file or a tool call:
  `### f1: <claim>`, then `evidence:` (one or more), `fix:`, `measure:` (a
  command in backticks) and an optional `lesson:` slug. The report stays
  one file the person reads.
- **dund reads it**, in the Your asks store, when `--report` is set: a
  report with no findings, or a finding that lacks a part, is refused
  with the format named. The findings are dund's record on the item; an
  engine sets none directly.
- **The folder is the setter's**, kept on the item: the fixes start there
  and the measures run there.
- **At most 20 findings a report** (findings.Max): each is a line on the
  pick, and an ask and a child when picked. More is refused, the count
  named.
- **The F20 fields go in a second state file**, your-asks-findings.json,
  by item id. An older dund reads your-asks.json into its own struct and
  writes it back without the fields it does not know (a rollback); it
  never reads the second file, so a newer dund reads them back.

## Improve the process: the pick is intake's shape (2026-12-29)

F20 increment 2 (docs/notes/improve-process.md). Decided:

- **dund tells the investigation's session**, the item's, when an
  investigation is set done with findings: a waking notice the engine
  takes before a turn, as intake's notices. The investigator does not
  list them: its work is done, and the session the item is tied to owns
  what follows.
- **The pick is one approve ask on a file the person edits**, intake's
  shape (docBlock, docAsk, answeredCopy): a box per finding, every box
  ticked. Multi-select is an untick in the raw artifact; no new card kind.
  Every box ticked, as intake's list starts as listed: the person sees each
  before approving.
- **The picks are read from dund's copy of the version approved**, checked
  against dund's record of the approval (approvedText). A file changed
  since is asked again; nothing starts.
- **dun acts on dund's frame, never on a line that reads like it.** A
  findings notice starts a pick only as dund's service-notice frame brought
  it; a peer's message with the same lines is words. A digest has the
  notices dun acted on taken out, and the rest runs as a turn.
- **A picked finding's done when names its measure first, in backticks**,
  so the existing done check runs it in the child's folder: the ask is not
  done until the measure passes.

## Improve the process: the measure runs what was approved (2026-12-29)

F20 increment 3 (docs/notes/improve-process.md). Decided:

- **Before is run at the approval, after at the fix's done**, both by the
  investigation's session, the one that showed the pick. The investigator's
  own reading is evidence, not the before: it ran before the person saw
  the command.
- **Only the command in the version approved runs**: parsed from dund's
  copy and checked against dund's record of the approval each time it
  runs; findings.json, a later edit of the file, the report or the item
  runs nothing.
- **The after waits for dund's record**: the fix's ask done, fixing that
  finding, from that investigation. A notice alone runs nothing.
- **Only the investigation's session sets moved**: the store refuses a fix's
  child.
- **dund tells, the engine runs**: a fix's ask set done gets a waking
  notice to its session (`findingsTell`), and the engine runs the measure
  on its check runner (its backend, never its shell). A host backend runs
  it in the investigation's folder; a sandboxed one only in its own folder,
  else the reading is "not run: …". dund runs no command itself.
- **One reading per side**: the last number of the output's last line,
  else pass or fail by the exit. The item keeps `moved` per finding, and
  the person is told the line.

## Improve the process: a lesson found twice is a proposal (2026-12-29)

F20 increment 4 (docs/notes/improve-process.md). Decided:

- **dund finds the repeat**, as it reads a report: the same `lesson:` key
  in another investigation of the person's, any session's, archived too
  (the first one goes on the finding, `seen`). The key is the match; a
  lesson is never matched by meaning.
- **The session that shows the pick proposes the change**, on the propose
  path (an approve ask with one text artifact), because a proposal lives
  on a session's plan. The text names both findings, the rule file and the
  rule.
- **No side call drafts the rule.** The rule file is the folder's
  AGENTS.md, else docs/nudges.md, else AGENTS.md; the rule is the key and
  the newer fix. The person reads it, and revises it, before anything
  changes. A new side call kind is a tier, a config entry and a cost for
  words the person rewrites anyway.
- **Approval is the person's, and only the control acts on it.** The
  proposal's wake runs no turn, so no model applies the approval message.
  On the control dun appends the rule line itself, no child: the line and
  file from dund's record of the decision (the revision approved), the file
  AGENTS.md or docs/nudges.md under the investigation's folder. A child
  would write its own words, not the ones approved. Rejected: recorded,
  nothing changes.
- **Once per key for the person.** Proposed or applied, a key is not
  proposed again; rejected, again only with another fix (the other choice,
  never again after a rejection, would bury a lesson the next fix gets
  right). The outcome is on the investigation's item in dund's record, so
  every session of the person's reads it.

## What drives an act is dund's record, never the session's files (2026-12-29)

The F20 verification found the same class of bug again: acts driven by
fields in findings.json, which the session's model can write. Decided,
for intake and findings alike (docs/notes/improve-process.md "What is
trusted"):

- **findings.json, intake.json and answers/ hold nothing trusted.** They
  are a cache for the engine's own reading.
- **Every field that drives an act is read from dund's record at the
  act**: the item (this session's), its steps, the approval and its hash,
  the folder, whether a fix or a line's ask exists (internal/harness/
  trusted.go). A record reset or forged starts nothing twice and nothing
  unapproved.
- **No symlink on a rule file's path** from the folder down.
- **A refusal is on the item**, shown in the desk; a dund too old to check
  is named, and nothing starts until it is updated.
- **One digest rule**: dun's notices it acted on leave the digest, intake's
  and findings' through one helper (takeNotices), and the rest runs.

## An approval names its subject; the engine runs no command of its own (2026-12-30)

F20 (docs/notes/improve-process.md "What is trusted"). Three review rounds
found one class of bug, each round in a new place:

- round 1: a findings notice faked by a peer, an approval record in
  findings.json the model writes, a lesson approval not matched to its
  rule;
- round 2: every act driven by a field of findings.json or intake.json;
- round 3: `asks set B --step <A's step>` replayed A's approval on B, a
  fix child's `--report` reset the folder and findings, intake's extend
  lines sent twice, a symlink swapped under the rule file.

The shared cause: the engine, inside the model's reach, put together
"approved for what" at each act by joining three records it does not own:
the approval (no subject), the item's steps and folder (any agent writes
them through dund's ops), and its own files. Patching each join left the
next. Decided (an architecture review's design):

- **Bind**: the ask carries its subject, the item and folder; dund checks
  it at the ask (the asking session's item, the item's folder) and copies
  it onto its decision. The text names both, so the hash covers them. The
  engine reads the item and folder from the decision only.
- **Freeze**: a report is set once, by the item's own session or its
  agent. dund refuses a change to a decided item's steps, and the
  person's merge of it (meetings too).
- **Cut the engine's acts**: a pick is a fix ask whose done when is
  `<fix>; \`<measure>\` passes`, so the existing done check is the
  measure. The before/after runs, the second check runner and `moved` are
  deleted; no number moves on the item.
- **A lesson is a fix**: on approval, a fix ask with the approved line as
  its brief and `grep -qxF '<line>' <file>` as its done when. dun writes no
  rule file; the symlink check goes with the write.

## A fix's done when is the person's once its subject is decided (2026-12-30)

The same class again: an agent shapes what is checked. A fix's child
could rewrite its own ask's done when, and the measure the person
approved would never run. Decided: dund refuses any agent's change to
the done when of a decided item, or of an ask from one (`From`). Only
the person changes it (Your asks' done-when op).

## Who started what is the item's own session's; a rolled-back decision is asked again (2026-12-30)

The review of the subject-bound design (docs/notes/improve-process.md
"What is trusted") found a false "started" and a rollback dead end.
Decided:

- **A fix's ask with no child is unknown**, for the person to check: a
  lesson's as a pick's (`pickExisting`), never reported started.
- **Only an item's own session changes its agents**: it spawns them. dund
  has no record of which ask a spawn was for, so a child adding itself is
  refused too.
- **A fix of a finding starts only from a decided pick**: dund refuses an
  add with `fixes` whose investigation has no decision. The tool's
  words-quote rule is not repeated in dund: dund does not see the
  person's messages, and the caller supplies the message the words
  quote. Act records keyed by approval (next) close the words match.
- **A decision with no subject is asked again, once**: "dund was rolled
  back; approve again". A second is dund too old, named.
- **A lesson file with a symlink under the folder is not proposed**: the
  person never approves a write through a link. The child writes the file
  through its own tools, so its sandbox is the limit on where.

## dund makes each act from the person's decision; the engine only proposes (2026-12-30)

F20 (docs/notes/improve-process.md "What is trusted",
docs/graphs/improve-process.yaml). The fourth round found the same class
again: a fix child could set its own done when, add itself to an ask's
agents, add a fix of its own. The architecture review traced all four
rounds to one cause: the model's `dunctl` reaches dund on the engine's
own pipe, through the same `RecordAsks` the engine's acts use, so any
guard keyed on "which session" gets the engine's answer for the model
too. The pipe is no boundary either: the engine is dumpable, so a tool at
the same uid can open its file descriptors (filed separately). Decided:

- **No session op makes an act.** On the person's approval of an ask
  whose subject names a kind of acts (pick, lesson, intake), dund reads
  the text shown and, under the Your asks store's lock, per line records
  the act (keyed by approval and line), makes the ask, spawns the child
  under the item's session and records the child.
- **The proposal is complete**: every line's fix, done when and brief is
  in the text the person approves (the F22 check before the ask), so the
  hash covers them. Nothing is completed after the approval.
- **Replay is dund's**: lines with no act start after a restart; an act
  with no child is unknown, never started twice.
- **Sessions cannot** set `fixes` on any op, or `agents` on an ask with an
  act. Started is an act with a child.
- **The engine keeps** findings, the pick, lesson counting and its
  proposal, the intake list, and shows the acts. findings.json, its fix
  spawns and the dedupe by words go. Intake's extend and refine are acts
  too.
- **An older dund makes no acts**; the engine says "update dund to start
  these". F20 is held whole until this lands.

## dund's acts: no spawn under a lock; a restart finds the child by the act's key (2026-12-30)

The build notes on "dund makes each act from the person's decision"
(docs/notes/improve-process.md "What is trusted"; internal/dund/acts.go).
Decided:

- **No spawn under a lock.** The answer's hook records each act
  `recorded`, with its ask, under the Your asks store's lock, and returns.
  dund spawns once the control went, off the answer's call, outside every
  lock (plansvc's, the store's, a session's), then marks the act started
  or refused with a why. A slow spawn never delays the person's answer.
- **The act's key is on the child.** The spawn writes the key (approval,
  line) on the child's registry record in the same step that makes the
  child. After a restart a recorded act with a child of its key is
  started; one with none is started then. `unknown` is only for a key dund
  cannot check: the spawner gone from the registry, or a child made whose
  registry save failed.
- **A parse failure is visible.** A text dund cannot read leaves the
  decision kept, every act `refused` with the parser's reason, and the
  item's "refused: …". Never a silent no-op.
- **One fix per finding, one rule per lesson** on an item: a second
  approval asking for the same line is refused, naming the first's ask.
- **The child's brief is the act's** (`proto.Act.Task`), from the text
  approved: dund never reads the session's copy of it.

## dund's acts: only the person's client answers; the approval binds the text read (2026-12-30)

The adversarial review of dund's acts reproduced two ways work started
without the person: a peer's or the spawner's `dunctl answer --approve`
on a doc ask (the peer refusal was for proposals only), and a chat's
reading of quoted words (`interpret`); and a revision after the person
read the text (the version check was for proposals only). Decided:

- **An ask that makes acts is the person's only**, at the owner (the
  answer path, `plansvc.Asks.answer`): it waits on the person, never on
  a spawner (askHop), and any answer not from the person's own client
  (`AnswerTo.Person`, set by dund's PlanAnswer only) is refused, of any
  kind, as is a reading of their words. recordActs refuses a decision not
  the person's, the second check. Ordinary asks keep owner first.
- **An approval of a document names the hash of the text shown**
  (`PlanAnswer.DocHash`), from every client that shows it (the desk;
  the TUI's `/asks`, which approves a document only after `/asks show`
  printed it; `dunctl answer --hash`). Another hash is refused, "the text changed
  since you read it", for every approve ask with a document. None is
  refused on an ask that makes acts only, so an older desk still answers
  the rest.
- **A control not sent takes its acts back** with the decision, in the
  same step: the store's Undo puts each item the hook changed back,
  removes the asks it made, and drops the approval's acts from an item
  changed since. An answer again parses its own text.
- **A duplicate finding line** is refused by the parser and never
  proposed. **An expired approval** (its decision pruned) refuses its
  recorded acts with the reason. **The engine reads dund's control line
  whole**, never a substring.
- **The acts are pending until the control went.** The hook records them
  `pending`; Start marks them `recorded`, then spawns. A startActs in the
  window skips them, so an Undo never races a spawn. At dund's start,
  before it takes an answer, a pending approval whose step is still
  blocked is reopened: its acts go, its decision is taken back, its ask
  is open again, and the item says so once; the person answers again.
  One whose step is closed (the engine took the control) starts.
- **A subject is an approval's.** dund refuses `AskSubject` at ask time
  unless the ask is an approve ask with a document, or a proposal.
- **The desk approves the text on screen.** A revision while the ask is
  open is marked "revised" and Approve waits until the person opens what
  changed or scrolls it.


## Approvals: passkey and TOTP where they are asked today; no per-approval signing (2026-12-30)

- **Decided by Carl:** "I recommend isolation and the trust systems before
  'every approval' I don't want to fatigue the user."
- A proposal's approve or reject, an ask's answer, a withdraw and a
  reversal carry the gateway's token, and nothing more. dun does not sign
  each one with the device's passkey.
- Passkey or TOTP stays where it is asked today: membership, system
  changes, root runs, sandbox loosenings, scripts on any site.
- A process running as the person's uid can read the gateway's token. That
  is system security and out of dun's scope. Isolation (exec in a sandbox)
  and the trust systems close it, not dun's approval path.
- Declined: device-signed decide ops (aw4 i_1mb365byx6y5fmfctsbzsh).

## An ask is a card in the chat that asked (Carl 2026-12-30)

Carl: "what I sorta want is an in-conversation card that shows the ask,
and potentially its update history. And clicking on waiting on you,
navigates to the card in the conversation so the user can understand the
context that spawned it." "The 'Waiting on You' is an index page that is
sorta slow and often out of date that spans all of the sessions." Then:
"the full ask view is the expanded one, with a header on scroll down…
the 'Full Ask View' should basically be a lightly customized chat session
view."

- Supersedes "Asks and proposals render off the chat" (2026-12-18).
- One card, two variants: condensed in the asking chat, expanded the Full
  Ask View. The Full Ask View is a chat session view (SessionTile) of the
  ask's conversation, with a sticky header and the card collapsible at
  its top; it replaces AskFullView's column and the queue's item pane.
- A sub-agent's ask: the Full Ask View is the sub-agent's chat; the
  parent has the light card with its status. No go-line, no copy up.
- Waiting on you stays, as an index from the live data the cards read;
  no full listing on open.
- The rule: docs/asks.md "Where an ask renders". The change and its
  increments: docs/graphs/ask-card.yaml.

## Sub-agents fold under plan nodes; the plan is a card in the chat (Carl 2026-12-30)

Carl: "Yikes why do we get a persistent '6 sub-agents: 6 dropped' at the
bottom, shouldn't this be sorta next to the plan?" "by god, the plan
viewer on the composer sucks." "why do I need to interface with these
subagents directly? shouldn't they be about open asks/proposals/watches/plan
nodes?"

- The person works with plan nodes, asks, proposals and watches.
  Sub-agents are how a node gets done, shown only folded under it.
- Supersedes the sub-agent card of "An ask is a card in the chat that
  asked" (increment d) and the chat's sub-agent count line.
- The plan is one card in the chat, at the place the plan was made, not
  its last change: a card that moves on each change jumps under the
  reader, and the composer's button goes to it wherever it is.
- The composer's plan button goes to the card; its popover goes.
- The side bar's trees drop their sub-agent rows.
- The rule: docs/product.md "Conversations", docs/asks.md "The plan is one
  card in the chat". The change: docs/graphs/plan-card.yaml.

## CI runs wait for the last one; pushes batch (2026-12-30)

Carl: "I would prefer that a ci waits until the last ci is done, so it
auto batches." ci.yml's concurrency group no longer cancels in progress:
one run per ref at a time; a push during a run waits, and a later push
replaces the waiting one, so the next run tests every push since the
last. Why: a cancelled run had spent its minutes for nothing, and a busy
dev day stacked 17-24 runs an hour on the one self-hosted runner. The
cost: a commit between runs has no CI result of its own; `make tag`
reads a full run on the tagged commit (a vN.x push), which this leaves
as it was.

## The unstable publish survives a failed upload (2027-01-01)

On 2027-01-01 run 1006's publish-unstable.sh got a GitHub HTTP 500 during
`gh release upload --clobber`. --clobber deletes the old asset before it
uploads the new one, so the `unstable` release kept only build 1005's
manifest, naming archives that were gone. tools/check-accepts.sh fetches
the channel's current dun-acp before every publish; that fetch now 404ed,
so each later push's unstable job failed (10 pushes, about 4 hours) and
the channel could not publish again.

- **check-accepts.sh:** an archive a channel's manifest names that is gone
  (HTTP 404) is said ("archive is gone: not asked") and does not fail the
  check. No client can install a gone build; one already on it runs the
  updater the build before it was asked as. Any other fetch failure still
  exits 2.
- **publish-unstable.sh:** each upload is tried up to 3 times, 10 s then
  20 s apart, so a 5xx after --clobber's delete uploads again. The manifest
  still goes up only after every archive has.
