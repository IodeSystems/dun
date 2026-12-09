# Cues dun injects into a conversation

Inventory for the nudge registry (one table of every cue, one `nudges`
config section, `dun nudges`). Verified against base main@05003f710,
2026-11-29. Cues are advice the model hears on a signal; notices are facts
appended to events. "Off" semantics are each file's own (usually 0 or
negative, per the file's doc).

Precedence as it works today: flag > env > const default (plannudge.go
`nudgeSetting`, turnlimit.go, settle.go, asidettl.go). No existing config
file knobs for any of these: internal/dunconfig has no
PlanNudgeRounds/SettleDelay/TurnLimit. The `nudges` section is all-new
surface.

## Cues (16)

| # | Name | Trigger | Knobs (default · unit · env · flag) | On/off | File |
|---|------|---------|-------------------------------------|--------|------|
| 1 | plan-nudge (rounds) | N rounds in a turn with no open plan node | `rounds` (25 · rounds · DUN_PLAN_NUDGE_ROUNDS · --plan-nudge-rounds) | negative is off (0 = env, else 25) | plannudge.go; forces a plan call (tool_choice), aside key "plan-nudge", main agent + plan tools only |
| 2 | plan-nudge (fails) | K failed tool results in a row with no open plan node | `fails` (4 · failures · DUN_PLAN_NUDGE_FAILS · --plan-nudge-fails) | negative is off (0 = env, else 4) | plannudge.go; same force + aside |
| 3 | plan-nudge (stall) | K rounds with open nodes and none moved | `stall_rounds` (30 · rounds · DUN_PLAN_STALL_ROUNDS · --plan-stall-rounds) | negative is off (0 = env, else 30); at most 3 per turn (`planStallMax`) | plannudge.go; forces a plan update, aside key "plan-stall" |
| 4 | plan board line | Each turn start (user msg, wake, loop) while nodes are open | none | implicit: gone when plan is empty | plan.go `planTurnLine`/`planBoard`, aside key "plan", main agent only |
| 5 | asks line | Each turn start while asks are open (sent from planTurnLine) | `askBlockAsks` (12 · asks listed, "+N more" — const, no knob) | says "no open asks." once when they clear | asktool.go `asksTurnLine`, aside key "asks" |
| 6 | recap (repetition) | Same tool ≥3 in a row AND run cost ≥4000 chars | `repeatCalls` (3 · calls · const), `repeatWorthRemoving` (4000 · chars · const) | claimCue: same key never twice | recap.go |
| 7 | recap (superseded large result) | A ≥20000-char result arrives and the model moved on | `largeResultChars` (20000 · chars · const) | claimCue | recap.go |
| 8 | recap (window size) | Active context ≥ N tokens, and grew ≥15000 since last nudge, and a single entry ≥4000 chars | `recapNudgeTokens` (20000 · tokens · /context config --recap-nudge, recapNudgeAt), `recapNudgeGrowth` (15000 · tokens · const) | recapNudged state per session | recap.go `maybeNudgeRecap`, window.go `recapNudgeAt` |
| 9 | whole-read cue | Unranged file_read past room share: <5000 tokens silent; up to 1/4 of room left gets the cue; stronger cue past 1/4; past the room refused | `wholeSmallTokens` (5000 · tokens · const), `wholeRoomShare` (4 · of room · const) | claimCue per read id | wholeread.go (docs/reading.md §2) |
| 10 | turn-limit warning | At 80% of the turn's tool-call rounds, once | `turnLimit` (400; 2000 with --non-interactive; none with --non-interactive and --timeout · rounds · DUN_MAX_TURNS · --tool-call-turn-limit); warn share 0.8 const | 0/negative = env, else 400 (2000 with --non-interactive, none under its --timeout) | turnlimit.go, aside key "turn-limit" |
| 11 | budget notice | Turn budget spent (cmd/dun turnclock decides when) | clock: `--timeout` (30m), `--timeout-grace` (0 = 20% of timeout, 2–10m, negative = none); no env | grace then cut | budget.go (notice text), cmd/dun/turnclock.go (clock) |
| 12 | settle | Turn that used tools ended with work open (stalled or blocked plan nodes, unread news), person silent 2m (presence pings from the TUI, web client and ACP bridge reset it); interactive, main agent only | `settleDelay` (2m · duration · DUN_SETTLE_DELAY · --settle-delay) | negative is off; env 0 is off too; else 2m | settle.go |
| 13 | mid-turn reply | Person typed mid-turn and the following round wrote no text, only tool calls; once per delivered message | none | state set only by a delivery | midreply.go `midTurnNudge`, aside key "mid-turn-reply" |
| 14 | loop guard | Same tool + byte-identical args N consecutive (catches cross-round loops llm/repetition.go misses) | `defaultLoopRepeats` (3 · calls · DUN_LOOP_REPEATS · env only) | 0 disables | loopguard.go (refuses the call; after 2 more, escalates to the person) |
| 15 | cd nudge | exec whose command cds into the dir it already starts in | none (line on every redundant cd) | always on | execcd.go `withCdNudge`/`cdNudge` |
| 16 | memory trigger | After a turn: user clause-initial "remember/keep in mind/don't forget/from now on/going forward", or reply claims a save with no memory call; a turn that called memory fires nothing | OFF by default: DUN_MEMORY_TRIGGERS (=1 enables · bool · env only, cmd/dun/main.go); patterns `userRememberRx`/`assistantClaimRx` in internal/memory/trigger.go; `triggerMax` (1200 chars · const, memtrigger.go:19) caps the user message fed to the fork; `memoryMaxChars` (1200 chars · const, internal/memory/memory.go:75) caps a memory NOTE's text | env-gated off | memtrigger.go + internal/memory/trigger.go |

## Notices (facts, fixed — no knobs; marked in the registry as fixed)

overflow hint, exec clip, fold-restore note, clear-kept-work, docs
surfacing, tool-set delta, skills changed, index failure, restored agents,
job notices + heartbeats (escalation: `asideEscalate` 5s · ms ·
DUN_ASIDE_ESCALATE_MS · --aside-escalate-ms, negative is off; cap
`maxHeartbeatEscalations` = 3 · const, asidettl.go), child relays, aside
escalation, peers, server wake, retry/repair (retry.go: DUN_RETRY_BUDGET,
DUN_RETRY_5XX_ATTEMPTS, DUN_TURN_RETRY_BUDGET — transport, not conversation
advice), outbudget (DUN_MAX_OUTPUT_TOKENS, default 32768 — cap, not a cue).

## Adjacent, excluded from the nudges section

- Suggestions (`suggest.go`, --no-suggest, on by default): not
  conversation advice.
- Outbudget cap: a cap, not a cue.

Keeping the section about cues the model reads mid-turn is the point;
these are adjacent but do not belong in it (or should be marked fixed).
