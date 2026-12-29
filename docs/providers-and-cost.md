# Providers, cost and context shaping

Why providers, the spend meter and the prompt-size machinery work as they do.
Related: `surfacing.md` (what is injected), `decisions.md` ("Bounding what the
model reads").

## Providers are logins

(USER 2026-10-22.) Code: `cmd/dun/config.go`, `cmd/dun/model.go`,
`cmd/dun/login.go`, `cmd/dun/nologin.go`.

- **There is no built-in provider.** A hard-coded fallback endpoint was removed.
  Logged out, or with no model, the engine still starts, so a client can log in
  through it, and it refuses a turn with what to do. It contacts nothing.
- `config.json` holds `providers: [{name, url, key, kind}]` and `provider`. The
  top-level `url`/`key`/`model` stay the active provider's and are rewritten on
  every save, so an old config means the same thing and an old binary still
  runs. A legacy top-level url/key counts as one logged-in provider. `kind`
  exists for later; `openai` is the only one. Every provider is assumed to be
  OpenAI-compatible with a Bearer key, so a gateway needing other headers
  (Azure `api-key`, an org header) will not list models or chat.
- `/model` asks every provider for `/v1/models` at once and filters as you
  type; every word must appear in "provider model". A failing provider shows
  one line with the HTTP status and body or the network error. `/model use
  <p> <id>` saves a model typed by hand, for a gateway with no list.
- **One implementation for all clients.** `applyProviderOp` does add, edit,
  remove and use. The TUI calls it directly because the reason it exists was a
  bad provider entry on a corporate gateway that stopped the engine, and with
  it `/model`. Web and phone go through the engine (control `provider`). Edit
  keeps the saved key unless a new one is typed. Removing the default moves it
  to the next provider; only the last provider is refused. Keys never leave the
  machine: events carry "key set", not the key, and a typed line containing a
  key is refused on the web. Provider ops and listings run under one lock, or a
  stale listing could land after an edit.
- Sub-agents use the parent's provider unless the spawn names another
  logged-in one (`agent{provider, model}`, `--child-provider`; USER
  2026-10-30). `clientCache` keys its clients by endpoint and model, so
  children on one model share one client and one rate limit. A named provider
  that is not logged in fails the spawn: there is no fallback to the parent's
  client, which would run, and bill, where nobody asked. The child gets its own
  `Endpoint`, so its context window is its model's, not its parent's. Its
  usage counts in the session's spend, but its key's budget and limits are
  dropped (`NoteAs`): they are not the session key's.
- `dun doctor` is read-only and prints a fix per finding: providers (logged in,
  model chosen, each model list with its real failure), git on PATH and on
  the service's PATH, dun's own tools (pinned, your build, missing, and unused
  copies left on PATH or beside dun), the media tools agentkit scales images,
  audio and video with (`cmd/dun/doctor_media.go`: magick, else convert if it
  is ImageMagick, ffmpeg, vipsthumbnail, in that lookup order; which one
  scales images, whether audio/video can scale, a per-OS install command;
  `--fix` runs it only on macOS with brew, elsewhere it is printed, not run),
  whether dund's socket answers this user (tests peer
  credentials), the service, a self-updating build's Go version.

## Model facets

Code: `internal/dunconfig/facets.go`. Every model dun uses is a role in
`facets` in `config.json`: `main` (the session), `child` (sub-agents),
`vision` (describes chat images for a model that cannot read them, and OCRs
pages for dund), `embed`, `segment`, `identity` (dund's retrieval,
`rag.md`). Each is `{provider, model, effort}`: `provider` is a saved
provider's name (empty: the active one; for `child`, the session's), `effort`
an effort level (empty: the saved level; the levels are under "Roles and
effort" below).

```json
"facets": {
  "main":   {"provider": "work", "model": "chat-standard"},
  "child":  {"provider": "fast", "model": "chat-fast", "effort": "low"},
  "vision": {"provider": "openrouter", "model": "qwen2.5-vl-7b-instruct"},
  "embed":  {"provider": "corrallm", "model": "local-nomic-embed-text"}
}
```

- **One resolver.** The engine, dund's retrieval (`ragd.Resolve`), `/model`
  and `dun doctor` all call `DunConfig.Resolve`. Precedence, field by field
  (a layer that names only a model keeps the endpoint of the layer below):
  CLI flag > env > `facets.<role>` > the old top-level fields > the role's
  default. Flags: `--url`/`--model`/`--key` (main), `--child-provider`/
  `--child-model`/`--child-effort` (child). Env: `DUN_URL`/`DUN_MODEL`/
  `DUN_LLM_KEY` (main only). Old fields: `model` (main), `vision_model`/
  `vision_provider` (vision). Defaults: embed is `local-nomic-embed-text` on
  the active provider only if it lists that model (else off, search is
  full-text only); child is main's model; the rest are off.
- **Old configs keep working.** Loading reads the old fields as fallbacks
  and never rewrites the file. `/model use`, the picker, `dun --setup` and
  the web's provider `use` write `facets.main`; they also write the old
  `model` and make the provider active, so an older binary on the same
  config runs the same model. Logout of main's provider clears `facets.main`
  (as it cleared `model`); rename moves every facet on it.
- `facets.main.effort` applies only when `/effort` has saved no value
  (`effort.json`), so `/effort` keeps working as before. Both are on the
  effort scale (1.0-3.9, `docs/sessions.md` "The main session's effort"); a
  provider level word there from before is migrated on load.
- Bare `/model` opens the roles window (`tui/roles.go`): one row per role,
  its model on its provider and where it came from (`flag`, `env`, `config`,
  `config, old field`, `default`, or `session` for a `--session` pick), and
  the highlighted role's purpose. Keys: `enter` opens the picker for that
  role (main switches the session as before; another role is saved to
  `facets.<role>`, and `alt+enter`, the session-only pick, is refused for
  it), `esc` in that picker comes back to the window, `p` runs the role's
  probe, `x` resets it (removes `facets.<role>`; the row then shows its
  fallback), `esc` closes. What a save or a reset did is said on the
  window's hint row and put in the conversation at the close, into the rows
  the window gives back, so no row above the window moves (no bounce). The
  retrieval roles (`embed`, `vision`, `segment`, `identity`) take effect
  when dund restarts; there is no reload.
  The external raglit server has its own roles (`/rag setup`). Typing
  `/model ` completes `use`, `probe`, `caps`; after `use` the roles and
  `<provider>/<model>` (models from the picker's rows when fetched); after
  `probe` the roles. `/model use <facet>
  <provider>/<model>` sets one role; `/model use <provider>/<model>` and
  `/model use <provider> <id>` set main. The text before the first `/` is a
  provider only when one of that name is saved, so `anthropic/claude-x` on
  OpenRouter is a model id. `/model probe <facet>` runs the probes: chat
  probes for main and child, OCR for vision (`ragd/probe.go`). `dun doctor`
  prints one line per role.

## Model tiers

Code: `internal/dunconfig/tiers.go`; the decision is "Model tiers" in
`decisions.md`. Sub-agents and side calls run on one of three tiers, low,
medium and high (before 2026-12-01 fast, work and think; the old names are
read everywhere, a save writes the new ones), set in `config.json` beside
`facets`, and in `/model` (a row per tier: enter its model, e its default
effort, x reset). A tier's effort is the thinking decimal within the tier
(`.0` its model's lowest level … `.9` its highest; a provider word there is
legacy, written as a decimal on save; `sessions.md`):

```json
"tiers": {
  "low":  {"provider": "local", "model": "chat-fast", "effort": ".0"},
  "high": {"provider": "work", "model": "chat-big", "effort": ".5"}
},
"default_tier": "medium",
"side_calls": {"suggest": "low"}
```

- A plan step's effort (the scale 1.0-3.9, or low 1.5, medium 2.5, high
  3.5 …) picks its child's tier and the level on it: `sessions.md` "Which model a step's child runs on");
  `dunctl agent run --tier`, `--model` override it. A tier with no model
  (here: medium) is the child default: `facets.child` (legacy: no longer a
  `/model` row, still read), `--child-model` (legacy), else the session's
  model.
- `use` (the agent tool's guidance per tier) and `default_tier` may also be
  set in a repo's dun.json; a provider, model or effort there is ignored
  and doctor warns. A repo's `default_tier` decides which of this
  machine's tiers a spawn that names none uses.
- The engine resolves the tiers at its start: a change in config.json
  applies from the next engine start. A tier on a provider that is not
  logged in is warned about then; its spawns run on the child default and
  say so in the result.
- Flags `--tier-low`/`--tier-medium`/`--tier-high` (`[provider/]model`) and
  `--default-tier`; env `DUN_TIER_LOW`… and `DUN_DEFAULT_TIER`.
- `side_calls` maps a side call (suggest, fold, remember, rescue,
  plan_summary, journal, commit, rephrase, rules, learn, repaint, until, complete,
  review, transcripts) to a tier or `session`. The defaults keep the calls sized from the
  session's window (suggest, remember) and `/session-review`'s (review) on
  the session's model; fold and
  rescue default to low, at its lowest thinking (the session's model when
  low has none), and keep a summary cut at the length limit (decisions.md,
  "Summarizers run at 1.0"). One put on a tier runs there only when the tier model's window
  (its capability record, else its model list) holds the input; otherwise
  on the session's model, logged. A tier call refused before it replies is
  asked once more on the session's model. Spend from a side call on a tier
  is filed under the role `model`, as a child's is. `learn` (skill
  extraction, `sessions.md` "Skill extraction") defaults to low; `complete`
  (the completeness check of an ask or a brief, `sessions.md` "A complete
  ask") to medium, and `intake` (a meeting's notes listed as obligations,
  `sessions.md` "Intake") to medium. Each side
  call's row in the usage event carries the cost the endpoint reported
  (`cost`, `cur`, `cost_calls`).
- `/model` shows each tier as config.json has it (the rows) and the tiers
  the engine runs (a note, from its settings event); `dun doctor` the tiers,
  each configured tier's effort scale, the side calls and the warnings.

## Roles and effort

Code: `internal/harness/roles.go` (resolver), `rolemodel.go` (a role's
model: `RoleModel`, `RoleModelOf`; "model profiles" until 2026-12-17),
`effortclamp.go` (the clamp, over agentkit's `EffortFor`); the
decision is "Roles and model profiles" in `decisions.md`.

- Every request is for a role: `main`, `child:low|medium|high`, or a side
  call kind. Each resolves to a model and a wanted effort by one order:
  the call's argument > a flag or env var > the repo's dun.json (only
  `use`, `default_tier`) > `$DUN_HOME` (tiers, facets, side_calls,
  `/effort`) > the role's default.
- Defaults: main unset (nothing sent), low `lowest`, medium unset (the
  child takes the saved `/effort` value's decimal on its model), high `high`, fold and rescue
  `lowest`, every other side call unset. A tier's default applies with or
  without a model (a tier with none runs on the child default at it).
- Levels: `default`, `none` (`off` is read as it), `minimal`, `low`,
  `medium`, `high`, `xhigh`, `max`; config and flags also take `lowest`,
  the lowest level the model accepts (none, or minimal and up on a model
  that cannot turn thinking off).
- Main's wanted effort is a scale value (`/effort 2.5`, a named point, or
  `default`); its decimal is a level on main's model. The wanted level is
  clamped to the model it runs on (agentkit's `Client.Effective`):
  `/effort`'s picker shows each point's tier and the level it sends;
  `/status` shows the saved value and what is sent.
- `/model` and `dun doctor` show the role table: role, model, wanted,
  sent, reason, sources. A spawned child is a session: its own `/status`
  shows its level as sent.

## Spend meter

Code: `internal/harness/spend.go`, `ledger.go`. Source: agentkit reads what a gateway reports
(`Usage.Cost`, `Limits`, `KeyBudget`) and calls `Client.OnUsage` per response.

- `SpendMeter.Note` is attached to the main client **and every client the
  per-model cache builds**, so the session total covers turn rounds, side calls
  that borrow the session's runner (suggest, rephrase, complete, commit, rescue, memory
  fork) and sub-agents, on whatever model. A runner that is not an
  `*llm.Client` is not seen. "Last turn" means since the previous turn ended.
- **"Not reported" is never $0.** A provider that says nothing about money must
  not read as free; this holds in the meter, the ledger and the wire
  (`proto.Spend`, absent = not reported).
- Limits are one latest snapshot across models. Key budget merges per-response
  LiteLLM headers with a poll; only the poll supplies the reset time. Stream
  headers carry key spend from before the call.
- Poll rules (`PollBudget`): at start, every 5 min, and after a turn when the
  last read is at least 30 s old; it stops once the endpoint has no budget.
- The status line warns under 10% left (dim) and colours under 2% or empty.
- Rollups in /usage (USER 2026-10-28; a screen since 2026-11-04): the
  Usage tab has the session's spend this hour, today and over the interval;
  the Spend tab has the machine's (the ledger, every key) this hour, today,
  this week, this month, this year, over the interval, all time, and this
  month by model, then this month's tokens by model (requests, cached,
  processed, generated; every role, from the stats ledger, `spend.models`).
  It opens on the month's billed spend and the budget left (/spend, folded
  into the tab 2026-11-20): the engine answers `control spend` with a
  `spend_report` event, detached because the billing report is a network
  read; `/usage spend reconcile <usd>` and `/usage spend budget <usd>|off`
  are the same control with an action (the reconciled figure is state,
  kept in `$DUN_HOME/state.json`; the budget is a setting, in config.json). The
  **interval** is the key budget's period (one `Interval` back from
  `ResetAt`) when the gateway states both, else the last 7 days. Hour
  buckets, so an interval counts from the start of its first hour. "key
  spend" is the budget period's when a reset is stated, else all time
  (agentkit's `KeyBudget.Spend`).

- **Where a price comes from.** dun has no price table: a cost is what the
  gateway put on the response (`llm.Usage.Cost`; agentkit's Claude shim marks
  one it computed from its own list as "USD estimate"). One in-tree consumer
  per view, same figure: the session total and ledger (spend meter), `/usage`
  Spend tab (this month by model in dollars from the ledger, and tokens by
  model; nothing to add there), and a plan step run (`stepRun.Cost`, summed from the
  child's rounds in its runner tee, `reasoning.go`). A model whose gateway
  reports nothing has tokens and no cost: unknown, never $0. A step run
  records its model, provider, tier and effort beside its cost (docs/sessions.md,
  plan-format.md), so a mixed-model run reads per model. The Harbor adapter
  takes `spend.session_cost` from the last usage event when every call
  reported one, else prices per model from `DUN_PRICES` and leaves the cost
  unset for a model with no price (`examples/harbor/dun_agent.py`).

## Tracing a request

Code: `internal/harness/trace.go`, `cmd/dun/tracecmd.go`. The question
behind it (Carl, 2026-11-20): a provider log showed a request whose input
was "word word word…", and nothing said it was raglit's context probe.

- **The id.** `dun-<session>-<run>-<role>-<seq>`, e.g.
  `dun-20261120-150405-7f3a-main-12`. `<session>` is the session file's id
  (its start time), `<run>` four random hex digits per engine start, `<role>`
  `main`, a side call's kind (`fold`, `rescue`, `suggest`, `vision`, …) or
  `child#N` for a sub-agent's rounds (`child#N.<kind>` for its side calls),
  `<seq>` the session tree's request count. dund's own probes send
  `dund-<facet>-probe:caps-<seq>`, its search embedder `dund-search-embed-<n>`.
  No name, path or prompt text: the id goes to external providers.
- **Transport.** `ChatOpts.TraceID`, which agentkit v0.39.0 sends as the
  `X-Trace-Id` header. The engine's clients also send the session as an
  `X-Session-Id` header (`dun-<session>`) everywhere, and as the OpenAI
  `user` field only to OpenRouter (its host or the openrouter dialect) and
  api.openai.com: a strict server may refuse a body field it does not know,
  and ignores a header. OpenRouter files these on the generation as `external_user` and
  `session_id` (its generation API lists both; the activity page is not
  verified). OpenRouter does not read `X-Trace-Id`.
- **Where it is logged.** One engine log line per request:
  `dun: trace <id> <role>: finish=… prompt=… completion=… <ms> provider_id=…`,
  where `provider_id` is the response's request id header
  (`llm.Usage.RequestID`: X-Corrallm-Request-Id, X-Request-Id, Request-Id,
  X-Litellm-Call-Id). The round's line in `$DUN_HOME/stats/rounds-*.jsonl`
  has `trace` and `provider_id`; a turn error in `<session>.errors.jsonl` has
  the trace of the session's last request; the token meter's
  "prompt N chars → M tokens" line ends with `[trace <id>]`.
- **Finding it.** `dun trace <id>` prints the session and role the id names
  and every line under `$DUN_HOME` that has it (round stats, turn errors,
  engine logs, `dund.log`). Under systemd, dund logs to the journal.
- **Rounds meet ids by their usage.** Round stats arrive through the spend
  meter, which has no context. Since agentkit v0.46.0 the client stamps the
  request's id on the usage (`llm.Usage.TraceID`), and the round is written
  with it at once. A usage without one falls back: agentkit calls `OnUsage`
  before it closes the stream, so while a traced stream is open a round is
  parked and the stream claims it at close by its usage (latency, tokens,
  finish, provider id); a round nobody claims is written without an id
  after 2 s.
- **Not covered yet.** raglit's own clients (OCR, segment, embed for
  ingest, the chat-input-limit probe that sent "word word word…") take no
  header: they need a raglit hook. agentkit sends no trace on
  `DiscoverContext`, `Embed` or `Transcribe` except through `Client.Header`,
  and does not expose the response body's `id` (OpenRouter's `gen-…`).
  Requests for both owners: 2026-11-20.

- **Round events.** Besides each round, `rounds-*.jsonl` has lines with a
  `kind` (readers of rounds skip them). Each round line has `finish` and
  `native_finish`, verbatim. The kinds are in "Repairs in the stats ledger"
  below.
- **Round roles.** A round line's `role` is the client that sent it
  (`main`, `model`, `vision`), except a side call, whose role is its kind
  (`fold`, `commit`, `suggest`, `rephrase`, `rescue`, `learn`, `rules`,
  `until`, `repaint`, …) whatever client sent it. The trace id names the
  kind (`<kind>`, or `child#N.<kind>` for a sub-agent's side call). A
  sub-agent's own rounds (`child#N`) stay `main`. Side calls on the
  session's own client (a fold on the prefix path, a commit message, a
  suggestion) were `main` rounds: they wrote `shrink` lines with no cause
  and moved the shrink baseline to their prompt (2026-12-08). Only `main`
  rounds have `prefix`, `schemas` and `recaps`, write `shrink` lines, set
  the shrink baseline, and count as main rounds (`StatsLedger.Summary`'s
  hit rate and schema cost, `dun --usage`'s recap rounds). A turn's
  totals, the spend ledger, `/usage`'s side calls and the by-model and
  by-role views count every role, side calls included.

## Repairs in the stats ledger

Code: `internal/harness/repairs.go` (recording), `internal/repairs`
(reader and renderer), `/usage repairs`, `/usage perf`,
`dun --usage --repairs [--json]`. The question (Carl, 2026-11-25): which
workarounds dun and agentkit run against which model and provider, how
often they work, and what they cost.

Every event line has `kind`, `t`, `session`, `provider` and `model` (the
harness the event happened in: a sub-agent's events go to its root's
ledger under the sub-agent's own model). The kinds:

| kind | written | fields |
|---|---|---|
| `repair` | agentkit appended a repair notice (the store's `onRecord` hook) | `cause`: the notice tag: `empty-reply`, `reasoning-cut`, `malformed-call`, `repetition`, `tool_loop`, `idle_check` |
| `repair_outcome` | the agentkit Turn ended (`OnTurnEnd`), one per cause it repaired | `cause` (a repair tag, `provider_fail`, `length_cut`), `outcome` `repaired` or `failed`, `attempt` the count. Failed: the Turn ended in the error the cause repairs (empty_reply, reasoning_cut, repetition, tool_loop, overflow). A cancelled Turn writes none; `idle_check` has no outcome |
| `provider_fail_retry` | agentkit resent a round the provider ended with a failure finish | `attempt`, `max`, `wait_ms`, `finish`, `native_finish` |
| `empty_reply` | the turn ended on an empty reply | `finish`, `native_finish` |
| `retry` | the client waited to retry a request (`scope` request: transport, 429, 5xx, stream, stall) or dun re-ran a turn (`scope` turn: interrupted) | `cause` the kind, `status`, `attempt`, `wait_ms`; the end of one has `outcome` `recovered` or `gave_up` |
| `length_cut` | the provider cut a round for room (`onOverflow`) | `cause` `reply` or `tool_call`, `attempt`, `before` the prompt tokens |
| `fold` | a fold (shaper, overflow, boundary, rescue) | `cause`, `before`, `after` (the Shaper's token estimate); `prompt`, `cached`, `completion` the fold's summary calls (stages and retries) summed as the provider reported them, so `cached`/`prompt` is the fold's cache reuse; `trace` the last call's id. A rescue or a records summary has none of these (its call is a `rescue` side call, or there is none). Each call is also a round of role `fold` |
| `fold_failed` | a begun fold ended in an error (a rescue's summarize call) | `reason`; `prompt`, `cached`, `completion`, `trace` as on `fold`, for the calls it made |
| `fold_fallback` | a build whose fold failed was built anyway (`harness/foldfallback.go`): with a summary from dun's records, or unshaped | `reason` `records summary: …` or `unshaped: …` |
| `cap_clamp` | the client changed a field from what dun asked (`OnTranslate`); once per model, field and values per process | `key`, `sent`, `wanted`, `reason`; `provider` is the endpoint URL |
| `server_restart` | an MCP server exited during a call | `server`, `outcome` `restarted`, `restart_failed` or `gave_up`, `attempt` |
| `cancel` | a turn was stopped before it finished | `cause` `user` (TUI, web and ACP session/cancel all reach `Interrupt("")`), `budget`, `restart`, `other`; `reason` |
| `turn_cap` | the Turn hit MaxTurns | `attempt` rounds, `max` |
| `tool_error` | a tool result was an error | `tool`, `cause` `error`, `malformed_json`, `truncated`, `unknown_tool`, `warned` (node_edit landed incomplete or unvalidated). A call an interrupt cut or skipped is not one |
| `skill_extract` | a skill extraction call ended (`sessions.md` "Skill extraction") | `cause` the trigger (`churn`, `task`), `outcome` (`drafted`, `rejected`, `duplicate`, `skipped`, `failed`), `key` the draft's name, `reason`, `prompt`, `completion`, `cost`, `cur` |
| `skill_review` | a draft was approved or rejected | `outcome` (`approved`, `rejected`), `key`, `cause` `user` (only the person reviews: `/skill`) |
| `cmd_time` | a command finished | `cmd`, `ms`, `surface`: `tui` is keypress to the first frame that shows the result (`internal/tui/cmdtime.go`); `engine` is the control line's arrival to the first event that answers it (`cmd/dun/cmdtime.go`) |
| `media` | a media limit applied to a file_read (agentkit `OnMedia`, `harness/mediapolicy.go`): scaled, or not sent | `outcome` `scaled`, `unscaled` (sent as is, the scaler failed), `off` or `refused`; `tool` the scaler (`magick`, `convert`, `ffmpeg`, `vipsthumbnail`, `stdlib`, `host` = dun's x/image, `none`); `cause` the kind (`image`, `audio`, `video`, `pdf`); `key` the file's type, `sent` what was sent; `before`, `after` bytes; `reason` |

Older kinds still in the files: `malformed_call_repair` (before
`repair`/`malformed-call`; the reader counts it as that), `shrink`,
`outcome`.

A round after a resend or a repair (provider_fail_retry, repair,
length_cut, a retry wait) has `repair` set to its cause: those rounds'
tokens and cost, plus the events' `wait_ms`, are "the cost of repairs".
Rounds are not told apart by who asked, so a sub-agent's round can take
the tag.

Not recorded: agentkit's RepairLooseJSON successes (a loose tool-call
argument repaired before dispatch) are only a `log.Printf` in agentkit
(`agent/session.go` checkArgs); counting them needs an agentkit hook.
`/until` stop reasons are not events.

The Repairs tab groups the month's lines by kind, then provider and
model, with count, today, ok, failed and wait; the top lines are the cost
of repairs this month and today; then tool errors by tool. The Perf tab
has this session's frame times by stage (`perf.go`: p50, p95, max, slow
frames, the slow-frame dump's path), this session's command times (a ring
of 64 a command), the month's command times by surface (over 300 ms
flagged `!`), and round latency by model (latency_ms p50/p95, and
llama.cpp's prefill and generation tokens a second where reported). The
read runs off the UI's goroutine: 13 ms for 2.4k lines (2026-11-25), again
at most every 3 s while either tab is open.

### Wire dump: `AGENTKIT_WIRE_DUMP=<dir>`

agentkit writes one plain-text file per HTTP attempt into `<dir>`: the
request line, headers, the full body (tools included), and every raw
response line with its time offset. Header and query values named
authorization, key, token or secret are redacted. **Bodies are not
redacted: the files hold full prompts, file contents and tool results. Treat
`<dir>` as sensitive; delete it after use, and send nobody its files without
reading them.** Use it where `finish`/`native_finish` or a reply cannot be
explained from the ledger alone (the Gemini through OpenRouter
MALFORMED_FUNCTION_CALL case).

Engines inherit the environment of the dund that starts them
(`internal/dund/engine.go`, `cmd.Env = os.Environ() + ...`); nothing filters
it. Set the variable where dund starts, not only in the TUI's shell: a dund
that is already running keeps its own environment, so restart it
(`AGENTKIT_WIRE_DUMP=/path dund serve`, or the unit's `Environment=`).
`DUN_DUMP_PROMPT=<dir>` is the older, dun-side dump of the message list
(`shaping.go`).

## Cache statistics

Code: `internal/harness/cachestats.go`. The question behind it (USER 2026-10-20): was a cache
miss ours (we rewrote the prefix) or the server's (the slot was taken)?

- Each build is compared with the previous one: leading byte-identical messages
  kept, append-only or rewrite, and the rewrite cause (fold, rehead, recap,
  tools, other). Each round's usage delta is filed under the build before it:
  first, back-to-back append (under 1 s since the last response), append after
  a gap, rewrite. The 1 s line comes from aw4's measurement: 68% of next
  requests leave within 0.1 s, 78.8% of gaps are under 1 s, under 2% end past
  about 0.75 s.
- Tools are compared by hash; the kept prefix is measured over messages only,
  because where tools land in the rendered prompt is the chat template's
  business.
- Measured live (llama.cpp behind corrallm): append rounds hit 98.5%, even
  after a 70 s gap with no other traffic. **Toggling `/rag on` mid-session was
  a full re-read** (tool set changed, message 0 changed because the system
  prompt names the tool families; 0 of 5049 chars kept). Tool-family toggles
  therefore cost a whole prompt; keep them rare. aw4 found name-sorted tools
  broke its cache for the same reason: keep tool order stable and order the
  prefix most-shared to least-shared.
- Usage `Cached` depends on the provider reporting it. The prefix comparison
  costs one sha256 per message per build (not measured).

## Token meter

- The meter (`tokencal.go`, `promptMeter`) maps chars to tokens by fitting
  prompt chars against reported prompt tokens. **Before the fit has three
  points it counts the tool-schema bytes too** (`noteToolChars`): the one-point
  ratio is (message + schema chars) / prompt tokens, and the pre-fit overhead is
  schema chars over that ratio. Why: the first live round read 4910 chars ->
  4830 tokens = 1.02 chars per token, because about 2500 of those tokens were
  schemas, and every early estimate (shaping budget, `/context`, surfacing stats)
  ran about 4x high. Asking the endpoint for an exact count was not an option:
  this endpoint does not count exactly (`system_exact` false in every run). The
  schema bytes are known, so they are used.
- Without a context window (no `DUN_CONTEXT_TOKENS` and none stated by the
  server) dun does no shaping at all.

## Shaper policy

- `shaperPolicy(window)` (`internal/harness/harness.go`) builds the policy by hand instead of
  using agentkit's `PolicyFor`: `PolicyFor(0)` is an empty policy, and dun
  builds its Shaper before the window is known, which would drop the
  LOD (truncate old results) rung for sessions that start without a window.
  `TestShaperPolicy_CoversPolicyFor` fails when `PolicyFor` sets a field dun
  leaves at zero, so a new agentkit knob is noticed. Reason for the guard: aw4
  blew its window twice in one day by forgetting one field.
- `MaxToolResultChars` (64k) is the backstop for one result wherever it sits.
  LOD skips the preserved tail, so a huge recent result would ride every round
  until it aged out (aw4: one 191 623-char read). exec clips at 20k itself;
  `node_read` and MCP results did not.
- `ToolLOD`: exec uses `LODEnds` (head and tail), because a head-only stub
  drops the verdict line of a test run. The map is keyed by real tool names and
  a test fails on a rename. `PinFirstUser` is set for sub-agents only: their
  first message is the brief, while a root session's may be "hi" or a pasted
  log, and a pinned entry rides every round.
- `FoldUserIntoToolResult` comes from the provider:
  `providers: [{…, "fold_user_into_tool_result": true}]`. Default off. A
  message the person types while a tool runs is a user message after that
  round's tool results (`midreply.go`). Some chat templates (some llama.cpp
  ones) reject a user message right after tool results; for such a
  provider, turn this on: the words then go at the end of the last tool
  result, as `[the user wrote, while this ran] <text>`. Read when the
  engine starts, for the endpoint it starts on (`foldUserIntoToolResult`,
  `cmd/dun/config.go`).

## Reasoning replay within the turn (`internal/harness/replayreasoning.go`)

Whether the turn's earlier reasoning goes back to the model inside one
turn's tool loop: `ShaperPolicy.ReplayReasoning` is agentkit's `ReplayTurn`
when the model's capability says yes, `ReplayNone` otherwise. Across user
turns reasoning is not sent (decisions.md "Reasoning replay within the
turn"), with one exception: DeepSeek V3.2+ gets `ReplayAll`, because with
tools in thinking mode its API 400s ("Missing `reasoning_content`") unless
every earlier turn's reasoning comes back (Carl 2026-12-08). The capability is the record's
`reasoning.replay` key (agentkit `llm.CapReasoningReplay`); the decision,
first that answers:

| Source | What | Recorded |
|---|---|---|
| learned | a 4xx naming the replayed field (`reasoning_content`, a message's `reasoning`, a bad thinking signature). agentkit records `refused`, resends without it, skips it after; dun stores it and the session's policy turns to none before the next build. It also beats the override: the field cannot be sent | `refused`, source `refused` |
| override | `DUN_REPLAY_REASONING=turn\|none`, for A/B runs | no |
| template | the server's `chat_template_caps.supports_preserve_reasoning` when it says one (it outranks the template: basalt renders prompts in Python, its `chat_template` is the string "qwen4 encoder (…)", and it reports `true`; llama.cpp's caps carry the same flag), else the chat template reads `reasoning_content` off a message (Qwen's `message.reasoning_content` after `ns.last_query_index`, GLM's `m.reasoning_content`, `message['reasoning_content']`). Read from `GET /props?model=<id>` (corrallm's passthrough), `/upstream/<id>/props`, then `/props`; an HTML page or a 404 is no answer. A template read that does not render it removes an older template claim | `wanted`, source `declared` |
| declared | the family table, by model id | no: recomputed each start |
| unknown | none of the above: none, requests unchanged | no |

The family table (`replayFamilies`): Anthropic `claude` yes (signed
thinking blocks are required with tool use); DeepSeek R1 no (its API rejects
`reasoning_content` in input; first, since an R1 distill is named for its
Qwen or Llama base); any other `deepseek` id (deepseek-chat,
deepseek-reasoner, V3.2, V4) yes and all turns
(api-docs.deepseek.com/guides/thinking_mode: "must be fully passed back to
the API in all subsequent requests"); Qwen3+/Qwen4 yes (template renders reasoning after the
last user query); Kimi K2 Thinking yes; MiniMax M2 yes; GLM 4.5, 4.6, 4.7,
5 yes (template renders it after the last user message). Everything else is
unknown. A template answer beats the table: it is what the server renders.

The startup stderr line says the decision once per endpoint+model:
`dun: reasoning replay within the turn: turn (template: GET …/props:
chat_template renders reasoning_content)`. `/model` shows the recorded fact
with its source.

## Re-heading (`internal/harness/rehead.go`)

Measured first, over dun's own sessions (`tools/rereads.py`, 99 sessions,
3 530 read calls: exec `cat/head/tail/sed/nl`, `node_read`, `get_document`):

- A path already read in the session: 63% of calls (overstated: two
  `node_read` symbols of one file count).
- The exact same target again: 42% of calls and 46% of read bytes (9.5 of
  20.7 MB); `node_read` repeated 60% of the time, exec 8%.

Some repeats follow an edit, so the older copy is stale as well as large. The
older copy becomes a one-line stub, the original goes to a sidecar beside the
session file (nothing is destroyed; a sidecar that cannot be written aborts the
stub), and the newest copy stays whole. It runs through `Shaper.Rehead`, only
when the prompt is still over budget after LOD and just before a fold, because
rewriting earlier context breaks the cache from that point and the fold breaks
it anyway. Only plain reads count: `node_read`, or one `cat/head/tail/nl/sed -n`
with no pipe, chain or redirect, and results of at least 1000 chars. Live check:
over budget with two reads of an 18k file in the preserved tail, re-heading
stubbed the older copy and the prompt fit with no fold.
