---
question: What does an engine ask its provider before it is ready, what is shared, and why is none of it kept on disk?
source: Carl 2026-12-11 ("it takes quite a while for me" to start; "Perhaps a shared dun?")
---
An engine against a fake gateway that adds 50 ms a request was ready after
0.83 s, and 0.12-0.2 s with no latency: the start was 15 provider requests
made one after another. The window: agentkit's four `/props` candidates
(`/props?model=`, `/v1/props?model=`, `/upstream/<m>/props`, `/props`), then
`/v1/models`. The reasoning-replay decision: its own three `/props` reads,
the same URLs again. The tokenizer: four probes (`/tokenize`,
`/upstream/<m>/tokenize`, `/v1/tokenize`, `/v1/messages/count_tokens`),
run on the setup path under `turnMu`, because
`go h.setSystemBreakdown(measureSystem(...))` evaluates `measureSystem`
before the `go`. `/key/info` and `/v1/key` come after ready (the spend meter)
and are not on the path.

What changed (`internal/harness/probes.go`):

- **One `/props` walk a process** (`endpointProps`). The window and the
  replay decision are both read off it, each by its own rule: agentkit's
  (`windowRule`, the first body that states a window, a template or caps,
  over all four candidates) and the replay's (`templateRule`, the first body
  holding `chat_template`, over three). Same URL, same key, same answer, so
  one read serves both. dun reads `/props` itself and no longer calls
  agentkit's `ContextWindow` for its own client: agentkit walks the
  candidates one at a time and cannot be told to do otherwise.
  `TestWindowRule_AgreesWithAgentkit` serves the same answers to both and
  fails when agentkit's rule moves.
- **The candidates are asked at once and decided in order.** A candidate's
  answer counts only after every candidate before it has said no, so the
  choice is the sequential walk's; the ones after the decision are
  cancelled. Each request keeps the window's 10 s bound, and a template read
  slower than `propsTimeout` (5 s) counts as none, as when it was read alone
  under that bound.
- **Kept for the process as agentkit kept it**: an answer, or every
  candidate definitively absent (404/405/501, HTML, not props). A transport
  fault, a 401 or a 5xx is not kept and the next caller walks again. The key
  is the URL, the model and the API key. agentkit drops its read when the
  client re-reads the model list (`LoadDeclared`); dun never calls that, so
  agentkit's read was never dropped either. A child on its parent's
  endpoint asks nothing.
- **Started early, not waited for.** Start begins the window ask, the
  replay decision and the tokenizer's discovery before the servers' grace.
  Since 2026-12-27 it does not wait for any of them: the window and the
  replay decision are adopted when they answer (`adoptProbes`), and the
  first prompt build waits for them (`awaitProbes`, the turn ledger's
  phase "model's context window") before `ensureWindow`. The first request
  is the first thing that needs the window: the prompt's budget and the
  response's cap. A slow `/props` (4.8 s on one of Carl's starts) delays
  the first request, not the session's open. Until the answer, `/context`
  says no window; when it lands the engine sends its settings again
  (`Config.OnWindow`). An answer that lands after Close has begun is
  dropped: no window adopted, the engine not told. Close does not wait
  for the asks or cancel them: a cancelled walk would fix a wrong replay
  decision for the process (`resolveReplay` keeps its first). The asks
  write no file. The startup ledger keeps both as spans beside the
  path. The model list, the window's fallback, is asked
  beside `/props` and used only when `/props` states no window. On a direct
  llama.cpp that is one `/v1/models` request more, usually cancelled; at a
  gateway it is the answer, which used to wait behind four failed reads.
- **The exact system-prompt count is off the setup path.** It waits for the
  tokenizer's discovery, so the candidates are walked once. A later tool
  build's count replaces it (`systemGen`), and a count that lands after a
  newer build's is dropped.

Measured with `engine.sh` against `fakellm.py` (it answers `{}` to
`/props`, a model list with a window): a cold home, base and new
interleaved, median of 7 on a loaded shared box.

| | LAT=0 ready | LAT=0.05 ready | LAT=0.05 phases (window, replay, tools) |
|---|---|---|---|
| before | 0.40 s | 0.87 s | 263, 152, 268 ms |
| after | 0.39 s | 0.33 s | 56, 0, 130 ms |

`/props` requests a start: 8 before, 4 after. With no latency the start is
CPU, mostly the tools phase, and the change makes no difference there.

**Not built: a disk cache under DUN_HOME** ("a shared dun"). dund starts an
engine process per session, so only a file would carry these answers from
one start to the next. After the above, the provider costs a start one round
trip: the slowest of the parallel candidates, plus `/v1/models` beside them.
That round trip is all a cache could save. In exchange it would serve a
window or a chat template read before a router swapped the model behind the
same name, for as long as the TTL. A window that is too large overflows; a
stale template changes whether reasoning goes back. The tokenizer's route
is kept in agentkit's process-local map, which dun cannot seed, so it would
be asked again anyway (off the ready path now). Revisit if a gateway's round
trip is measured at several hundred ms and starts are frequent.
