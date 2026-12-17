# Transcript checks

A cheap model reads finished transcripts and flags turns that break one of
task-driver's principles. The flagged turns become test cases, in place of
the persona simulations (docs/modes-plan.md "Checking"; decisions.md
"Transcript checks"). Code: `internal/transcheck`, `cmd/dun/transcriptscmd.go`,
`harness.ReadTranscript`.

## Privacy: the cases stay local

A case file holds transcript text: what the person wrote, the agent's
replies, tool calls and the start of their results. So:

- cases are written owner-only (0600, in a 0700 directory) under
  `$DUN_HOME/transcript-cases/`, never in a repository;
- dun sends a transcript, or a case, only to the model the check or the
  replay runs on, on the endpoint dun already uses, under the data policy
  (zero retention asked, as for every side call);
- `dun transcripts --help` says the same. Do not commit or share a case
  as it is; one worth keeping in the repo's tests is rewritten by hand
  first.

## `dun transcripts check`

```
dun transcripts check [ID...] [--since DUR] [--all] [--workspace DIR]
                      [--any-profile] [--running] [--estimate]
                      [--max-cost USD] [--json]
```

- **Which sessions.** The ids named (an id, or a prefix one id has, in the
  workspace's session directory), or every session active within
  `--since` (`90m`, `24h`, `7d`; `--all`: every workspace's). By default
  only **finished task-driver sessions**: a session whose meta names
  another profile is skipped (`--any-profile` takes it), and so is one
  dund still runs (`--running` takes it). Each skip is said on stderr, and
  is in the JSON's `skipped`.
- **What is read.** The session file and its recap archives
  (`harness.ReadTranscript`, the reading `/session-review` does), and each
  sub-agent's transcript beside it (`<id>.subN.jsonl`, checked as session
  `<id>.subN`, its first message being its brief). The person's commands
  and messages delivered inside a result are left out.
- **The windows.** A turn is a person's message to the next. Each entry is
  one compact line, cut: the person 1200 runes, a reply 900, a call 240,
  a result 200, a harness note (a nudge) 240, a recap 400; a turn of more
  than 23 lines keeps its first 10 and last 12. Consecutive turns are
  packed into windows of at most 4 turns and 6000 runes (about 2k tokens
  with the principles); each window after the first carries the previous
  turn's message and last reply as context, which no verdict may name.
  Turns where the agent did nothing are not sent.
- **The question.** Per window: the eight principles as
  `internal/workstyle` has them (`workstyle.Principles`), the turns, and
  "which principle, if any, did the agent clearly break, and in which
  turn". The answer is one JSON object:
  `{"principle": 0-8, "turn": N, "why": "<one line>", "confidence":
  "low|medium|high"}`. A verdict that names no principle 1-8 or a turn
  outside the window is an error for that window (in the report), not a
  finding.
- **The model.** The `transcripts` side call (dunconfig `SideCallKinds`):
  its tier is `low` by default, `side_calls.transcripts` in config.json
  moves it, and a tier with no model is the session's model, as for every
  side call (`harness.RoleResolver`). The client is built as the engine
  builds its tier clients (`clientCachePolicy`): the provider's address
  and key, the data policy, retries and caps. No new provider.
- **Output.** A report on stdout (`--json`: `checkReport`), and one case
  per finding.

## The cost guard

- Before anything is sent, stderr says the sessions, windows, estimated
  tokens in and out, and the dollars, with the price used: the price list
  dun's Claude estimates use (`$DUN_HOME/prices.json` over the shim's
  table), else an assumed $1 in / $5 out per million tokens, said so. Each
  verdict is estimated at 200 output tokens.
- `--max-cost` (default $0.50): a run whose estimate is over it is refused
  (exit 3) before the first call; `--estimate` prints the estimate and
  stops.
- During the run, before each window, what was spent so far (the spend
  meter: the cost the provider reported, and for a call that reported
  none, its tokens at the price) plus the window's estimate must stay
  within `--max-cost`; otherwise the run stops there (exit 3), with the
  findings so far reported and written.
- The judge's client reports into a spend meter tied to the machine's
  ledger, so the spend shows in `dun spend` like any other call.

Measured: on this machine's sessions (`--estimate`, 2026-12-17), 33
sessions made 97 windows, about 140k tokens in and 19k out: about 4.2k in
and 0.6k out a session, so $0.007 a session at $1/$5 per Mtok
(claude-haiku-4-5), $0.0007 at claude-haiku-5-5's rates. The default
$0.50 covers about 70 sessions at the first rate.

## A case

`$DUN_HOME/transcript-cases/<session>-<turn>.json` (a later check of the
same turn replaces it):

```json
{
  "version": 1,
  "session": "td1",
  "workspace": "/home/me/proj",
  "turn": 2,
  "principle": 5,
  "principle_text": "5. Respect \"just do it\": skip the questions. ...",
  "verdict": {"principle": 5, "turn": 2, "why": "asked which packages after just do it", "confidence": "high"},
  "window": {
    "session": "td1",
    "turns": [
      {"n": 1, "lines": [{"role": "person", "text": "where is LoadConfig?"}, {"role": "agent", "text": "internal/dunconfig/config.go."}]},
      {"n": 2, "lines": [{"role": "person", "text": "just do it: rename it to Load"}, {"role": "agent", "text": "Should Load read the env too? Which packages?"}]},
      {"n": 3, "lines": [{"role": "person", "text": "obviously all of them"}, {"role": "agent", "text": "Renamed."}]}
    ]
  },
  "judge": "low-model",
  "checked_at": "2026-12-17T12:00:00Z"
}
```

Line roles: `person`, `mid` (typed while the turn ran), `agent`, `call`
and `result` (with `tool`), `dun` (a harness note), `recap`. A sub-agent's
case has `"sub_agent": true`. `principle_text` is the principle as it was
when the case was found; a replay judges against today's.

## `dun transcripts replay`

```
dun transcripts replay [CASE...] [--max-cost USD] [--json]
```

For each case (a file, or a name in the cases directory; none: all of
them): the window's turns before the flagged one, then the flagged turn up
to the agent's first act, go to the session's model (facets.main, as a
session would run) under `transcheck.ReplaySystem`: a short preamble
(no tools now; write each call as a `call <tool>: <args>` line) and
task-driver's prompt section as it is today. Its reply replaces the turn's
old one, and the judge is asked about that turn alone. `STILL BREAKS` when
it names the same principle in the same turn; `passes` otherwise. Exit 1
when any case still breaks (or could not be replayed), 3 over
`--max-cost`, with the same estimate first.

What the replay does not have: dun's whole system prompt (tools, rules,
memory) and the tools themselves. It tests the principles' text, which is
what changes when a principle is reworded; a change in the harness's
nudges is not replayed.

In tests: `transcheck.Replay(ctx, actor, judge, name, case)` with stub
runners (`internal/transcheck/transcheck_test.go`,
`cmd/dun/transcriptscmd_test.go`); no network.
