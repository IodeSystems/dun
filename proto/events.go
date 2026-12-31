package proto

// Event payloads, one struct per type. The field names are the engine's
// existing ones (cmd/dun engine.go), so moving the engine onto these structs
// changes no line a client reads.
//
// Diagnostic blocks that only /context reads (side_calls, surfacing, cache)
// stay open maps: their keys change with the counters behind them, and no
// client branches on them.

func init() {
	event[Token]("token")
	event[Reasoning]("reasoning")
	event[Message]("message")
	event[ToolCall]("tool_call")
	event[ToolResult]("tool_result")
	event[ToolStarted]("tool_started")
	event[Done]("done")
	event[Request]("request")
	event[Usage]("usage")
	event[ContextCost]("context_cost")
	event[Spend]("spend")
	event[SpendReport]("spend_report")
	event[Ask]("ask")
	event[Mount]("mount")
	event[Error]("error")
	event[Retry]("retry")
	event[Queued]("queued")
	event[Notification]("notification")
	event[Recap]("recap")
	event[Compaction]("compaction")
	event[Compacting]("compacting")
	event[Nudge]("nudge")
	event[Session]("session")
	event[History]("history")
	event[Workspace]("workspace")
	event[Ready]("ready")
	event[Phases]("phases")
	event[ServerEvent]("server")
	event[ControlEvent]("control")
	event[Catalog]("catalog")
	event[PromptText]("prompt")
	event[ResetEvent]("reset")
	event[Clearing]("clearing")
	event[ClearConfirm]("clear_confirm")
	event[Agents]("agents")
	event[Jobs]("jobs")
	event[AgentJobs]("agent_jobs")
	event[AgentTold]("agent_told")
	event[Suggestions]("suggestions")
	event[Exit]("exit")
	event[TreeSettled]("tree_settled")
	event[UserEcho]("user")
	event[Delivered]("delivered")
	event[Withdrawn]("withdrawn")
	event[TurnState]("turn_state")
	event[ImageRefused]("image_refused")
	event[Turn]("turn")
	event[Answered]("answered")
	event[Settings]("settings")
	event[Commands]("commands")
	event[Models]("models")
	event[McpTools]("mcp_tools")
	event[McpLogin]("mcp_login")
	event[Switches]("switches")
	event[RagProjects]("rag_projects")
	event[SkillFile]("skill_file")
	event[Extensions]("extensions")
	event[Plan]("plan")
	event[Effort]("effort")
	event[PlanAdvance]("plan_advance")
	event[PlanStep]("plan_step")
	event[Journal]("journal")
	event[Until]("until")
	// The protocol's own.
	event[Ack]("ack")
	event[Snapshot]("snapshot")
}

// --- a turn ---

// Token is a streamed fragment of the assistant's reply.
// Round is the model round it is from (docs/session-events.md, "Thinking
// rounds"); 0 from an engine before round ids.
type Token struct {
	Text  string `json:"text"`
	Round int    `json:"round,omitempty"`
}

// Reasoning is a streamed fragment of the model's reasoning — its thinking
// before the reply or the tool call of a round. Deltas, like Token, and only
// the turn's own: a sub-agent's or a side call's thinking is not sent. Round
// is the model round it is from; the round's thinking ends at its
// reasoning_end (rounds.go). Thinking from finished rounds comes back in
// history as items of kind "reasoning".
type Reasoning struct {
	Text  string `json:"text"`
	Round int    `json:"round,omitempty"`
}

// Message is a whole reply, sent when the turn's text is final. ID is the
// reply's entry, the id its history item carries; empty from an older
// engine.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	ID      string `json:"id,omitempty"`
}

// ToolCall: a tool call is in the session's record, sent at its write
// with its record_seq (agentkit writes a round's calls before it runs the
// first). Pending: it waits for its dispatch, which tool_started says; a
// release's engine sends no pending, and its call runs from this event.
// A replayed call (one an earlier engine wrote) is sent at its dispatch,
// not pending, with no record_seq. Done at its tool_result. CallID pairs
// it with that result and with history's items; empty only from an
// engine older than call ids, which sent the call with its result.
type ToolCall struct {
	CallID  string         `json:"call_id,omitempty"`
	Pending bool           `json:"pending,omitempty"`
	Tool    string         `json:"tool"`
	Args    map[string]any `json:"args"`
	Round   int            `json:"round,omitempty"` // the model round that asked for it
	// Agent is the sub-agent an agent call acts on (its args' id); 0 for
	// any other call, and for a spawn, whose number is known only at its
	// result.
	Agent int `json:"agent,omitempty"`
	// TitleForUser is the call's line for the person watching: the
	// title_for_user the model sent with it, taken out of Args. "" for none
	// (an older engine, a model that left it out, the switch off).
	TitleForUser string `json:"title_for_user,omitempty"`
}

// ToolResult: the call CallID returned. Result is what the person is shown
// (capped as the model's is); IsError says it failed (an error, ERROR, or
// exec's exit marker); ElapsedMS is how long it ran.
type ToolResult struct {
	CallID    string `json:"call_id,omitempty"`
	Tool      string `json:"tool"`
	Result    string `json:"result"`
	IsError   bool   `json:"is_error,omitempty"`
	ElapsedMS int64  `json:"elapsed_ms,omitempty"`
	// Agent is the sub-agent an agent call started or acted on; 0 for any
	// other call, and for one that reached no agent.
	Agent int `json:"agent,omitempty"`
	// Edits are the files the call changed, read by the engine before and
	// after it (docs/event-protocol.md, "File edits"); none for a call that
	// changed nothing, or for a tool that is not read (exec).
	Edits []FileEdit `json:"edits,omitempty"`
	// Ran is the call as the engine ran it, one line, `exec(command=…)`:
	// dun's own tool name and its arguments, each clipped. Set only for a
	// call whose tool reported its result; `dun -p` prints it.
	Ran string `json:"ran,omitempty"`
}

// FileEdit is one file a tool call changed: its whole text before and after,
// what an ACP diff ({path, oldText, newText}) carries. Path is absolute.
// Created: there was no file before (OldText empty); Deleted: there is none
// after (NewText empty). Skipped names why the texts are left out (the file
// is still named): "too_large", "binary", "directory", "symlink",
// "unreadable", "call_cap", "history_cap".
type FileEdit struct {
	Path    string `json:"path"`
	OldText string `json:"old_text,omitempty"`
	NewText string `json:"new_text,omitempty"`
	Created bool   `json:"created,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
	Skipped string `json:"skipped,omitempty"`
}

// Done ends a turn. Reason is empty for a turn that finished,
// "interrupted" for one the user stopped (see Interrupt), and "held" for an
// automatic one that did not start (turn_state's notes_waiting). Detail, on an
// interrupted turn, lists the jobs it started that are still running and how
// to stop them ("still running: #3 go test ./... (2m) — /jobs kill 3 …").
type Done struct {
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Step is a step's child's run so far (6d; the engine dund started
	// with --step-of): dund puts it on the child's settle report to its
	// spawner (StepReport), whose join reads it. Nil for any other session.
	Step *StepRun `json:"step,omitempty"`
}

// StepRun is a step's child's run, counted by its own engine over its
// life: the tokens (In processed, Cached from the provider's cache, Out
// generated) and rounds of its turns, its file reads and rereads (a file
// read again), the files it read and wrote by the file tools, and the cost
// its responses reported (nil: none did, unknown, not $0), in Currency
// ("mixed" with a nil Cost), by CostRounds of its responses. Asked: its
// last turn asked its spawner something (its report is the question).
type StepRun struct {
	TokensIn     int      `json:"tokens_in,omitempty"`
	TokensCached int      `json:"tokens_cached,omitempty"`
	TokensOut    int      `json:"tokens_out,omitempty"`
	Rounds       int      `json:"rounds,omitempty"`
	Reads        int      `json:"reads,omitempty"`
	Rereads      int      `json:"rereads,omitempty"`
	Read         []string `json:"read,omitempty"`
	Written      []string `json:"written,omitempty"`
	Cost         *float64 `json:"cost,omitempty"`
	Currency     string   `json:"currency,omitempty"`
	CostRounds   int      `json:"cost_rounds,omitempty"`
	Asked        bool     `json:"asked,omitempty"`
}

// Request is one turn round's speed and size (dun/reqstats.go), for a status
// bar. Phase "start" when the request is sent, "live" while it streams (at
// most about 4 a second), "done" with the provider's figures, and "ctx" when
// a recap or compaction moved the context. The turn's own rounds only: side
// calls and sub-agents are not counted. A rate is 0 (absent) until measured;
// *_server says it is the server's own timing (llama.cpp). Exact: gen is the
// provider's count, not the live estimate. CacheReported: the provider sent
// the cached-tokens field, so cached 0 means 0% rather than unknown.
type Request struct {
	Phase         string  `json:"phase"`
	TTFTMS        int64   `json:"ttft_ms,omitempty"`
	Prompt        int     `json:"prompt,omitempty"`
	Cached        int     `json:"cached,omitempty"`
	CacheReported bool    `json:"cache_reported,omitempty"`
	PPS           float64 `json:"pp,omitempty"`
	PPSServer     bool    `json:"pp_server,omitempty"`
	Gen           int     `json:"gen,omitempty"`
	TGS           float64 `json:"tg,omitempty"`
	TGSServer     bool    `json:"tg_server,omitempty"`
	Exact         bool    `json:"exact,omitempty"`
	Ctx           int     `json:"ctx,omitempty"`
	Window        int     `json:"window,omitempty"`
	// Effort is the main role's reasoning level the request was sent with,
	// after the clamp; absent when none was set (the provider's default).
	Effort string `json:"effort,omitempty"`
	// ThinkBudget is the thinking budget (reasoning_budget_tokens) the
	// request was sent with: a plan step's; absent when none was set.
	ThinkBudget int `json:"thinkBudget,omitempty"`
	// ThinkPhase is what that budget was for: "step", "plan" (no step
	// started yet) or "between" (steps, none doing); absent with no budget.
	ThinkPhase string `json:"thinkPhase,omitempty"`
	// Finish, on "done": the provider's finish_reason ("stop", "tool_calls",
	// "length", ...), or "cancelled" (the turn was cut first) or "error" (the
	// stream failed); absent when the request ended without saying.
	Finish string `json:"finish,omitempty"`
	// Session is the engine's figures over the session so far, on every
	// request event, so the last one (a snapshot's) is the whole status bar:
	// a client shows it and adds nothing up. Nil from an older engine.
	Session *RequestSession `json:"session_stats,omitempty"`
}

// RequestSession is what the session's requests add up to
// (docs/session-events.md, "Request stats"). TTFTMS, PPS and TGS are the
// last value measured, kept across requests (a start does not clear them);
// TGS moves while a reply streams. PPAvg and TGAvg are averages over the
// finished requests, weighted by tokens: prompt tokens processed (prompt
// less cached) for pp, tokens generated for tg; 0 before one. CacheSeen:
// some request reported the cache field (an unreported cache is not 0%).
// CachePct is the last finished request's cached share of its prompt; nil
// until one with the cache field reported.
type RequestSession struct {
	TTFTMS    int64   `json:"ttft_ms,omitempty"`
	PPS       float64 `json:"pp,omitempty"`
	TGS       float64 `json:"tg,omitempty"`
	PPAvg     float64 `json:"pp_avg,omitempty"`
	TGAvg     float64 `json:"tg_avg,omitempty"`
	CacheSeen bool    `json:"cache_seen,omitempty"`
	CachePct  *int    `json:"cache_pct,omitempty"`
}

// SystemCost is what the context costs before the conversation.
type SystemCost struct {
	SystemTokens int           `json:"system_tokens"`
	SystemExact  bool          `json:"system_exact"`
	SystemPrompt int           `json:"system_prompt"`
	SystemShared int           `json:"system_shared"`
	SystemParts  []ContextPart `json:"system_parts"`
	// The project rules block's share of SystemPrompt, and its /rules mode.
	SystemRules     int    `json:"system_rules,omitempty"`
	SystemRulesMode string `json:"system_rules_mode,omitempty"`
	// SystemFiles are the context files in SystemRules, each estimated.
	SystemFiles []ContextPart `json:"system_files,omitempty"`
}

type ContextPart struct {
	Name   string `json:"name"`
	Tokens int    `json:"tokens"`
}

// Window is how the context window is divided (harness.WindowBudget).
type Window struct {
	Window         int     `json:"window"`
	WindowReserved int     `json:"window_reserved"`
	WindowCap      int     `json:"window_cap"`
	PromptBudget   int     `json:"prompt_budget"`
	PromptTokens   int     `json:"prompt_tokens"`
	PromptOverhead int     `json:"prompt_overhead"`
	CharsPerToken  float64 `json:"chars_per_token"`
	RatioMeasured  bool    `json:"ratio_measured"`
	RatioRounds    int     `json:"ratio_rounds"`
	WindowCuts     int     `json:"window_cuts"`
	WindowFolds    int     `json:"window_folds"`
}

// Usage is the session's accounting as of a turn's end, sent before done.
// Total, Cached, Processed, Generated and Turns (rounds) are CUMULATIVE over
// the session, across engine restarts and model switches (agentkit's
// TokenUsage plus what earlier engines counted), not the turn's: the last
// usage is the whole count, a snapshot keeps it, and a client sets them, it
// does not add them up (docs/session-events.md, "Usage"). Active is the
// window now. TurnStats is the turn's own share.
type Usage struct {
	Total               int `json:"total"`
	Active              int `json:"active"`
	Cached              int `json:"cached"`
	Processed           int `json:"processed"`
	Generated           int `json:"generated"`
	Turns               int `json:"turns"`
	ForcedCalls         int `json:"forced_calls"`
	NotificationsLifted int `json:"notifications_lifted"`
	SystemCost
	Window
	SideCalls map[string]map[string]any `json:"side_calls,omitempty"`
	Surfacing map[string]any            `json:"surfacing,omitempty"`
	Cache     map[string]any            `json:"cache,omitempty"`
	// Skills is skill extraction's session totals (harness SkillStats: mode,
	// episodes, fired, drafted, rejected, duplicate, skipped, failed,
	// approved, declined, tokens and reported cost); absent while it is off
	// and nothing happened.
	Skills map[string]any `json:"skills,omitempty"`
	// Spend is the session's money and limits as of this turn's end. Nil when
	// no meter is wired.
	Spend *Spend `json:"spend,omitempty"`
	// TurnStats is what this turn cost; nil from an engine that does not say.
	TurnStats *TurnStats `json:"turn_stats,omitempty"`
}

// TurnStats is one turn's cost: every model round between its start and its
// end, sub-agents and side calls included (dun/roundstats.go). The timings
// fields are llama.cpp's own report and are set only when Timed rounds had
// one; Cost only when Costed rounds reported one. PrefillTPS is the
// endpoint's measured prompt-processing speed (tokens a second, the median of
// PrefillRounds recent rounds), 0 when unmeasured.
type TurnStats struct {
	// Turn is the session's turn this figure is for, 1-based (harness
	// TurnStats.Turn); 0 when no turn was begun.
	Turn       int   `json:"turn,omitempty"`
	Rounds     int   `json:"rounds"`
	WallMS     int64 `json:"wall_ms"`
	ModelMS    int64 `json:"model_ms"`
	Prompt     int   `json:"prompt"`
	Cached     int   `json:"cached"`
	CacheWrite int   `json:"cache_write,omitempty"`
	Completion int   `json:"completion"`

	Timed    int     `json:"timed,omitempty"`
	PromptN  int     `json:"prompt_n,omitempty"`
	PromptMS float64 `json:"prompt_ms,omitempty"`
	GenN     int     `json:"gen_n,omitempty"`
	GenMS    float64 `json:"gen_ms,omitempty"`

	Cost     float64 `json:"cost,omitempty"`
	Currency string  `json:"cur,omitempty"`
	Costed   int     `json:"costed,omitempty"`
	Mixed    bool    `json:"mixed,omitempty"`

	SubAgents int `json:"sub_agents,omitempty"`

	PrefillTPS    float64 `json:"prefill_tps,omitempty"`
	PrefillRounds int     `json:"prefill_rounds,omitempty"`

	// AnsweredBy is the model that answered the turn when it is not the one
	// dun asked for: what the gateway said served it (X-Corrallm-Served,
	// through agentkit), compared past the provider prefix and case. Empty
	// when the turn was answered as asked, or nothing said.
	AnsweredBy string `json:"answered_by,omitempty"`
}

// Spend is what the gateway reported about money and limits: the session's
// total, the last turn's, the key's budget and the latest rate-limit windows.
// Sent with every usage event, and on its own as "spend" when a budget poll
// lands between turns.
//
// A value the endpoint did not report is ABSENT (a nil pointer, an empty list),
// never 0: a provider that says nothing about money must not read as free.
type Spend struct {
	// Currency of Session and LastTurn: "USD", "credits", or "" when the
	// source named none. Mixed: some costs came in another currency.
	Currency string `json:"currency,omitempty"`
	Mixed    bool   `json:"mixed,omitempty"`
	// Session is the summed cost of every response that reported one; nil when
	// none did. Calls / CostedCalls say how much of the session that covers.
	Session *float64 `json:"session_cost,omitempty"`
	// The session's spend this hour, today and over the interval (Interval);
	// nil when Session is.
	SessionHour     *float64 `json:"session_hour,omitempty"`
	SessionToday    *float64 `json:"session_today,omitempty"`
	SessionInterval *float64 `json:"session_interval,omitempty"`
	// Interval is the period the interval sums cover: the key budget's
	// ("30d") when the gateway states it (IntervalOfKey), else "7d".
	// IntervalStart is when it began, RFC 3339.
	Interval      string `json:"interval,omitempty"`
	IntervalStart string `json:"interval_start,omitempty"`
	IntervalOfKey bool   `json:"interval_of_key,omitempty"`
	Calls         int    `json:"calls"`
	CostedCalls   int    `json:"costed_calls"`
	// The session's tokens over all calls: the prompt, of it the cached part
	// (CacheReported: the provider said so at least once), and the completion.
	Prompt        int  `json:"prompt_tokens,omitempty"`
	Cached        int  `json:"cached_tokens,omitempty"`
	Completion    int  `json:"completion_tokens,omitempty"`
	CacheReported bool `json:"cache_reported,omitempty"`
	// LastTurn is the cost since the turn before it ended (side calls between
	// turns included); nil when none of those calls reported one.
	LastTurn       *float64 `json:"last_turn_cost,omitempty"`
	LastTurnCalls  int      `json:"last_turn_calls"`
	LastTurnCosted int      `json:"last_turn_costed"`
	// Key is the key's budget; nil when not known.
	Key *KeyBudget `json:"key,omitempty"`
	// KeyUnsupported: the endpoint exposes no key budget. KeyError: the last
	// read failed (the last good Key, if any, is still sent).
	KeyUnsupported bool   `json:"key_unsupported,omitempty"`
	KeyError       string `json:"key_error,omitempty"`
	// Limits are the rate-limit windows the latest response reported.
	Limits   []RateLimit `json:"limits,omitempty"`
	LimitsAt string      `json:"limits_at,omitempty"` // RFC 3339

	// Ledger is this machine's spend over time, every session and sub-agent
	// (dun/ledger.go); nil when no ledger is wired.
	Ledger *SpendLedger `json:"ledger,omitempty"`

	// Month is this machine's main rounds this calendar month (dun's stats
	// ledger), sent once at start: what the splash shows before the
	// session's first request. A later Spend without it keeps the last.
	Month *UsageMonth `json:"month,omitempty"`

	// Models is this machine's rounds this calendar month by model, every
	// role, the busiest first (/usage's Spend tab). Sent at start and with
	// each turn's end; a later Spend without it keeps the last.
	Models []ModelTokens `json:"models,omitempty"`

	// ModelSpend is this session's spend per model: model → currency →
	// amount, the session's whole history (seeded from the ledger's lines
	// for the session, joined by what the process spent), not this month's.
	// The /provider view reads this rather than re-deriving spend from
	// ledger lines. Absent when no model has spent.
	ModelSpend map[string]map[string]float64 `json:"model_spend,omitempty"`

	// ModelBudgets is each per-model spend budget set in /context config,
	// with the spend against it. Absent when no budget is set.
	ModelBudgets []ModelBudgetState `json:"model_budgets,omitempty"`

	// CostBudget is the session's cost budget in USD (/budget cost, else
	// the model's saved one; 0 none). dund checks a root's tree's spend
	// against it (docs/sessions.md "A tree's"). nil: an older engine.
	CostBudget *float64 `json:"cost_budget,omitempty"`
}

// ModelBudgetState is one model's per-model spend budget and its spend now
// (spendmeter/budget.go). Reached is whether the spend has reached the limit;
// the run stops on it, and the budget is the reason it reports.
type ModelBudgetState struct {
	Model    string  `json:"model"`
	Currency string  `json:"currency,omitempty"`
	Limit    float64 `json:"limit"`
	Spent    float64 `json:"spent"`
	Reached  bool    `json:"reached,omitempty"`
}

// ModelTokens is one model's tokens over a window. Prompt includes Cached,
// the ones reused from the provider's cache; what the model processed is the
// rest.
type ModelTokens struct {
	Model      string `json:"model"`
	Requests   int    `json:"requests"`
	Prompt     int    `json:"prompt_tokens"`
	Cached     int    `json:"cached_tokens"`
	CacheWrite int    `json:"cache_write_tokens,omitempty"`
	Completion int    `json:"completion_tokens"`
	// Closed is the plan items the model closed as done in the window.
	Closed int `json:"closed,omitempty"`
}

// UsageMonth is the main rounds since Since (RFC 3339): their prompt
// tokens, of them the cached ones, and the median prefill speed in tokens a
// second (0: no round had timings).
type UsageMonth struct {
	Since      string  `json:"since"`
	Rounds     int     `json:"rounds"`
	Prompt     int     `json:"prompt_tokens"`
	Cached     int     `json:"cached_tokens"`
	PrefillTPS float64 `json:"prefill_tps,omitempty"`
}

// KeyBudget is a key's spend against its budget.
type KeyBudget struct {
	Spend     float64  `json:"spend"`
	Limit     *float64 `json:"limit,omitempty"`     // nil: no limit, or not reported
	Remaining *float64 `json:"remaining,omitempty"` // nil: not reported
	ResetAt   string   `json:"reset_at,omitempty"`  // RFC 3339; "" not reported
	Interval  string   `json:"interval,omitempty"`  // "30d", "monthly"; "" not reported
	Currency  string   `json:"currency,omitempty"`
	Source    string   `json:"source"`          // litellm, litellm-headers, openrouter
	AsOf      string   `json:"as_of,omitempty"` // RFC 3339, when it was read
}

// RateLimit is one rate-limit window.
// SpendLedger is the ledger's totals, each by currency ("" = not stated).
type SpendLedger struct {
	Hour  map[string]float64 `json:"hour,omitempty"`
	Today map[string]float64 `json:"today,omitempty"`
	Week  map[string]float64 `json:"week,omitempty"`
	Month map[string]float64 `json:"month,omitempty"`
	Year  map[string]float64 `json:"year,omitempty"`
	Total map[string]float64 `json:"total,omitempty"` // all time
	// Interval is since Spend.IntervalStart, every key.
	Interval map[string]float64            `json:"interval,omitempty"`
	ByModel  map[string]map[string]float64 `json:"by_model,omitempty"` // this month
	// Last24h is the session key's trailing 24 hours: the rate its budget is
	// measured against.
	Last24h map[string]float64 `json:"last_24h,omitempty"`
	Entries bool               `json:"entries,omitempty"`
}

type RateLimit struct {
	Name      string `json:"name"`                // requests, tokens, input tokens, output tokens
	Limit     *int64 `json:"limit,omitempty"`     // nil: not reported
	Remaining *int64 `json:"remaining,omitempty"` // nil: not reported
	ResetAt   string `json:"reset_at,omitempty"`  // RFC 3339; "" not reported
}

// ContextCost is the system cost at startup, before any turn. The window is
// absent when the estimate lands before the harness exists.
type ContextCost struct {
	SystemCost
	*Window
}

// Ask is a question for the human; the answer command replies.
//
// AskID names this question: answered names it, an answer may.
//
// CallID is the ask_user call asking it (history's tool_call has it too),
// so a client shows one question row for both.
type Ask struct {
	AskID       string   `json:"ask_id,omitempty"`
	CallID      string   `json:"call_id,omitempty"`
	Question    string   `json:"question"`
	Options     []string `json:"options"`
	Multi       bool     `json:"multi"`
	Recommended string   `json:"recommended,omitempty"` // the first of RecommendedAll, for older clients
	// RecommendedAll is every option the model recommends: one, or for multi
	// the ones to check (any number).
	RecommendedAll []string `json:"recommended_all,omitempty"`
	// NoCustom: the answer must be one of the options, so a client offers no
	// field for the person's own words. Ignored when there are no options.
	NoCustom bool `json:"no_custom,omitempty"`
	// Fields, when set, make the question a form: a client that knows forms
	// asks for each field and answers with a JSON object of their values by
	// name. One that does not offers Options, which are then only a way out
	// ("cancel", NoCustom), so no client takes a field's value as typed text.
	// /login asks its address and key this way (cmd/dun/login.go).
	Fields []AskField `json:"fields,omitempty"`
	// Deadline is when the question's own timeout passes (dunctl ask
	// --timeout), RFC 3339; empty when it waits for as long as it takes.
	// Unanswered by then, the question closes (an answered event, By
	// "timeout") and the model is told to decide itself.
	Deadline string `json:"deadline,omitempty"`
	// Details line up with Options: each option's tradeoff, one short line
	// a client shows muted under it ("" for one with none; shorter than
	// Options when the last have none).
	Details []string `json:"details,omitempty"`
	// Skip: the person may skip the question (a client offers a Skip row;
	// the answer command's Skip). The model's questions have it: a skip
	// tells the model to decide itself. A question without it (the
	// file-access question, a form) has no skip.
	Skip bool `json:"skip,omitempty"`
	// Brief is the question's briefing (dunctl ask --tldr, --pros, --cons,
	// --risks, --why, --link, --file), and Owner who owns it when the
	// session owns an ask step (docs/asks.md).
	Brief *Brief    `json:"brief,omitempty"`
	Owner *AskOwner `json:"owner,omitempty"`
}

// AskField is one field of a form question (Ask.Fields).
type AskField struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Default     string `json:"default,omitempty"`
	Required    bool   `json:"required,omitempty"`
	// Secret: a key. A client masks it where it can and never shows, logs or
	// keeps it; the engine's answered event for a form with a secret field
	// carries AnsweredSecret, not the answer.
	Secret bool `json:"secret,omitempty"`
}

// AnsweredSecret is the answered event's value for a form with a secret
// field: the answer itself goes to the engine alone.
const AnsweredSecret = "(answered in a form)"

// HasSecret reports whether a's form has a secret field.
func (a *Ask) HasSecret() bool {
	for _, f := range a.Fields {
		if f.Secret {
			return true
		}
	}
	return false
}

// Mount asks to mount a host path into the container; answered yes or no.
type Mount struct {
	AskID  string `json:"ask_id,omitempty"`
	Source string `json:"source"`
	Name   string `json:"name"`
}

// Error is a failed turn, or a failed start when fatal. End is set on the
// error that ended a turn: how it ended (EndFailed, EndEndpoint, EndCut);
// empty on any other error (a start's, a command's).
type Error struct {
	Error string `json:"error"`
	Fatal bool   `json:"fatal"`
	End   string `json:"end,omitempty"`
}

// How a turn ended in failure: Error.End, and Exit.End for the run's last
// turn. An engine older than these sends none.
const (
	EndFailed   = "failed"   // any other error: dun itself broke (a 400 for a request dun built, max rounds)
	EndEndpoint = "endpoint" // the model endpoint failed, its retries spent (refused, unreachable, 401/403/404, a spent key budget)
	EndCut      = "cut"      // the --timeout cut: the run's own time limit
)

// Retry is a provider call being retried, recovered, or given up on.
type Retry struct {
	Scope       string `json:"scope"`
	Kind        string `json:"kind"`
	Attempt     int    `json:"attempt"`
	Status      int    `json:"status"`
	DelayMS     int64  `json:"delay_ms"`
	ElapsedMS   int64  `json:"elapsed_ms"`
	BudgetMS    int64  `json:"budget_ms"`
	Reason      string `json:"reason"`
	Detail      string `json:"detail"`
	Text        string `json:"text"`
	ServerAsked bool   `json:"server_asked"`
	// Only when the provider reported its queue.
	Capacity int    `json:"capacity,omitempty"`
	InFlight int    `json:"in_flight,omitempty"`
	Waiting  int    `json:"waiting,omitempty"`
	Queue    string `json:"queue,omitempty"`
}

// Queued is a user message taken mid-turn, for the model's next tool result.
type Queued struct {
	Text  string `json:"text"`
	Count int    `json:"count"`
}

// NoticeBrief is a Notification's kind for a sub-agent's brief that is
// in its system prompt, not its conversation (a discussion's): said once
// at its spawn, and as a history item of that kind on replay.
const NoticeBrief = "brief"

// Notification is a background note, or (kind "docs") what proactive search
// surfaced.
type Notification struct {
	Text      string   `json:"text,omitempty"`
	Kind      string   `json:"kind,omitempty"`
	Found     int      `json:"found,omitempty"`
	Surfaced  int      `json:"surfaced,omitempty"`
	Docs      []DocHit `json:"docs,omitempty"`
	Bytes     int      `json:"bytes,omitempty"`
	Tokens    int      `json:"tokens,omitempty"`
	LatencyMS int64    `json:"latency_ms,omitempty"`
	// Agent is the sub-agent the notice is from or about (its message, its
	// report, its reminder, its plan publish); 0 otherwise.
	Agent int `json:"agent,omitempty"`
	// Tag names a model-only note (kind "meta": the turn-end check, an
	// empty-reply or malformed-call repair) — which kind of note it is,
	// for the chip the UI draws (internal/tui metaNoteEntry).
	Tag string `json:"tag,omitempty"`
}

type DocHit struct {
	Title  string  `json:"title"`
	ID     string  `json:"id"`
	Line   string  `json:"line"`
	Score  float64 `json:"score"`
	Inline bool    `json:"inline"`
	// Where it came from and why it won; absent from an older engine.
	Kind       string  `json:"kind,omitempty"`  // skill, memory, rule, mcp-doc, doc, attached doc
	Path       string  `json:"path,omitempty"`  // ~ for $HOME, relative inside the workspace
	Index      string  `json:"index,omitempty"` // the raglit index
	Root       string  `json:"root,omitempty"`  // a skill's root
	Candidates int     `json:"candidates,omitempty"`
	RunnerUp   float64 `json:"runner_up,omitempty"`
	// What the surfacing rule read; absent from an engine before the
	// similarity floor, or for a raglit before e66a3df.
	Similarity  float64 `json:"similarity,omitempty"`    // the hit's cosine
	Matched     int     `json:"matched_terms,omitempty"` // query words it holds
	QueryTerms  int     `json:"query_terms,omitempty"`   // of this many
	RunnerUpSim float64 `json:"runner_up_sim,omitempty"` // the runner-up's cosine
	Source      string  `json:"source,omitempty"`        // the above on one line, for display
	// "sim 0.71 · 3/4 terms · +0.07 over runner-up (of 4)", "only candidate ·
	// sim 0.66 · 2/3 terms"; from an older engine "only candidate · score …"
	// or "N× the runner-up (of K) · score …"
	Why string `json:"why,omitempty"`
}

// Recap is a span of the conversation rewritten shorter.
type Recap struct {
	Entries int    `json:"entries"`
	Chars   int    `json:"chars"`
	Note    string `json:"note"`
	Detail  string `json:"detail"`
}

// Nudge is a cue or notice from dun's nudge registry given to an agent
// (harness/nudges.go, docs/nudges.md): Name is the registry's name, Agent
// the agent it went to (0: the root). For eval analysis to count what a
// run received; no client shows it.
type Nudge struct {
	Name string `json:"name"`
	// agent (an in-process child's nudge) went in 6g: never written since;
	// a v0.26.x reader takes its absence as the session's own nudge.
}

// Compaction is history folded into a summary.
type Compaction struct {
	Text          string `json:"text"`
	Subsumed      int    `json:"subsumed"`
	TokensBefore  int    `json:"tokens_before"`
	TokensAfter   int    `json:"tokens_after"`
	Turn          int    `json:"turn"`
	SinceLastSecs int    `json:"since_last_secs"`
	Cause         string `json:"cause"`
}

// Compacting is a fold in progress. PhaseStart: a fold has begun (its
// summary call is running). Every start ends with a Compaction (the fold
// applied) or a Compacting with PhaseEnd (it did not: Error says why, ""
// when there was nothing to fold).
type Compacting struct {
	Phase string `json:"phase"`
	Error string `json:"error,omitempty"`
}

const (
	CompactingStart = "start"
	CompactingEnd   = "end"
)

// --- the session ---

// Session names the conversation; resumed counts the entries loaded.
type Session struct {
	ID      string `json:"id"`
	Resumed int    `json:"resumed"`
}

// History is the conversation so far, for a client to render as scrollback.
// It REPLACES what the client shows rather than adding to it: a client that
// got a snapshot also gets the history a respawned engine sends.
//
// Reason is why it is sent (dund sets it: docs/session-events.md, "History
// reason"): HistoryResume, the conversation an engine resumed, shown with a
// "resumed" marker; HistoryRestart, a new engine on the conversation the
// clients already have (a crash, an idle stop, a dund restart): a client
// that shows it keeps what it has; HistoryModelSwitch, a new engine on
// another model: a client replaces what it shows, with no marker. "" from
// a dund before reasons: read as resume.
type History struct {
	Items  []HistoryItem `json:"items"`
	Reason string        `json:"reason,omitempty"`
}

const (
	HistoryResume      = "resume"
	HistoryRestart     = "restart"
	HistoryModelSwitch = "model_switch"
	// HistoryReattach: a restarted dund took back a running engine whose
	// buffered events overflowed while no dund was there; the conversation
	// from the transcript replaces what a client shows
	// (docs/engine-adoption.md).
	HistoryReattach = "reattach"
)

// HistoryItem mirrors harness.HistoryItem.
type HistoryItem struct {
	Kind string `json:"kind"`
	// ID is a user message's id, the one its user event carried, or a
	// reply's, the one its message event carried. Queued: a
	// tool result carried it to the model mid-turn (it shows after that
	// result); otherwise it was a turn's input. A log written before ids
	// has none for lifted messages: they are only inside the tool result.
	ID      string         `json:"id,omitempty"`
	Queued  bool           `json:"queued,omitempty"`
	IsError bool           `json:"is_error,omitempty"` // a tool_result that failed
	Content string         `json:"content,omitempty"`
	Tool    string         `json:"tool,omitempty"`
	CallID  string         `json:"call_id,omitempty"`
	Args    map[string]any `json:"args,omitempty"`
	// Agent: as the live tool_call, tool_result and notification events
	// carry it.
	Agent int `json:"agent,omitempty"`
	// Edits: a tool_result's, as its live event carried them (kept in the
	// session's edits sidecar; the newest within a cap).
	Edits []FileEdit `json:"edits,omitempty"`
	// TitleForUser: a tool_call's, as the live tool_call carries it.
	TitleForUser string `json:"title_for_user,omitempty"`
	// Tag: a notification's entry tag ("askfork": an ask fork's brief,
	// the point it was forked at).
	Tag string `json:"tag,omitempty"`
	// RecordSeq: the seq of the item's entry in the engine's record, as
	// its live committed event carried it; 0 when the record does not
	// have the entry (an older engine's session, or a line not yet
	// written).
	RecordSeq uint64 `json:"record_seq,omitempty"`
}

// Workspace is the worktree the session runs in.
type Workspace struct {
	Path   string `json:"path"`
	Branch string `json:"branch"`
}

// Ready is sent once the engine takes commands.
type Ready struct {
	Tools   []string      `json:"tools"`
	Servers []ServerState `json:"servers"`
	Hint    string        `json:"hint"`
	// Version is the engine's build: /upgrade says it beside the TUI's and
	// dund's, and a TUI knows which commands an older engine lacks.
	Version string `json:"version,omitempty"`
	// Startup is how long the engine took from its process start to this
	// event, by phase. A client says it when it is long (> 3s).
	Startup *Timing `json:"startup,omitempty"`
	// Caps are what this engine does that an older one does not
	// (CapPrivateTmp); the link hello lists the same. An older engine
	// lists none.
	Caps []string `json:"caps,omitempty"`
	// hosts_agents went in 6g: no engine of this build wrote it since 6f;
	// a dund of v0.26.x read it to route a hosted child's commands.
}

// Timing is how long an operation took, and where the time went: its
// phases in the order they ran. A phase not listed took no measurable time.
type Timing struct {
	TotalMS int64   `json:"total_ms"`
	Phases  []Phase `json:"phases,omitempty"`
	// Running is the phase in progress when the timing was read ("" when
	// none is).
	Running string `json:"running,omitempty"`
}

// Phase is one named step of a Timing.
type Phase struct {
	Name string `json:"name"`
	MS   int64  `json:"ms"`
	// StartMS is when the phase started, from the timing's start.
	StartMS int64 `json:"start_ms,omitempty"`
	// Bg: the phase ran beside the others (in the background), off the
	// path to ready; its time is not part of the total's.
	Bg bool `json:"bg,omitempty"`
}

// Phases is a timing as it runs: the engine's start, phase by phase, from
// its process start to ready (Scope "startup"), and a turn's work before
// its first model request (Scope "turn"). Sent when a phase starts or ends,
// so a client says what dun is doing ("Starting dun: tool servers… 0.4s")
// instead of a silent wait. Done: the last of its scope; Timing holds every
// phase.
type Phases struct {
	Scope string `json:"scope"`
	// Running is the phase in progress, "" when none is.
	Running   string  `json:"running,omitempty"`
	ElapsedMS int64   `json:"elapsed_ms"`
	Done      bool    `json:"done,omitempty"`
	Timing    *Timing `json:"timing,omitempty"`
}

// The scopes of a Phases event.
const (
	PhasesStartup = "startup"
	PhasesTurn    = "turn"
)

type ServerState struct {
	ID      string `json:"id"`
	Running bool   `json:"running"`
	Auto    bool   `json:"auto"`
	Tools   int    `json:"tools"`
	Err     string `json:"err,omitempty"`
	// Missing: Err says the command is not installed — a setup step, not a
	// failure.
	Missing bool `json:"missing,omitempty"`
	// Auth is a remote server's credentials: its OAuth login state
	// ("oauth: logged in as … until …", "oauth: needs login …"), "static
	// bearer", "static header" or "none".
	Auth string `json:"auth,omitempty"`
	// The switches (dun mcpscope.go): Global, Project and Session are "on",
	// "off" or "" (unset); From is the scope that decided Auto. Via is
	// "direct" or "shell" ("" for a built-in), ViaGlobal/ViaProject/
	// ViaSession its value at each scope, ViaFrom the deciding scope.
	// Detail is what it is doing now, as one line.
	Via        string `json:"via,omitempty"`
	Proto      string `json:"proto,omitempty"` // "stdio", "https" or "http"
	Global     string `json:"global,omitempty"`
	Project    string `json:"project,omitempty"`
	Session    string `json:"session,omitempty"`
	From       string `json:"from,omitempty"`
	ViaGlobal  string `json:"viaGlobal,omitempty"`
	ViaProject string `json:"viaProject,omitempty"`
	ViaSession string `json:"viaSession,omitempty"`
	ViaFrom    string `json:"viaFrom,omitempty"`
	ViaMCPX    bool   `json:"lean,omitempty"` // a session: servers are reached through mcpx, Via does not apply
	Mode       string `json:"mode,omitempty"` // a session's mode, "scripted" or "direct", read from the Via switches
	// Instance is "shared", "session" or "agent" (a built-in's fixed one,
	// "workspace" too); InstanceGlobal/InstanceProject/InstanceSession its
	// switch at each scope, InstanceFrom the deciding scope ("" for a
	// built-in).
	Instance        string `json:"instance,omitempty"`
	InstanceGlobal  string `json:"instanceGlobal,omitempty"`
	InstanceProject string `json:"instanceProject,omitempty"`
	InstanceSession string `json:"instanceSession,omitempty"`
	InstanceFrom    string `json:"instanceFrom,omitempty"`
	Detail          string `json:"detail,omitempty"`
	// Slash is the command that switches it ("raglit" for /rag), for a
	// server that has one.
	Slash string `json:"slash,omitempty"`
	// Starting is a start in flight (the session is ready without it; its
	// tools join when it is up), StartingSeconds how long it has been at it.
	Starting        bool    `json:"starting,omitempty"`
	StartingSeconds float64 `json:"startingSeconds,omitempty"`
	// What /mcp's detail says of it: its schemas' cost in every request
	// (Cost), dun's line for it (Description) and what it says of itself
	// while it runs (Title, Version, Instructions).
	Cost int `json:"cost,omitempty"`
	// DirectCost is what its tools' schemas would cost if the server were
	// direct; equal to Cost for a direct server. Cost is what is sent.
	DirectCost   int    `json:"directCost,omitempty"`
	Description  string `json:"description,omitempty"`
	Title        string `json:"title,omitempty"`
	Version      string `json:"version,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	// Log is the newest of its activity log, oldest first: dun's steps with
	// it and the lines it wrote on stderr.
	Log []ServerLogLine `json:"log,omitempty"`
}

// ServerLogLine is one line of a server's activity log. At is unix
// milliseconds.
type ServerLogLine struct {
	At     int64  `json:"at"`
	Text   string `json:"text"`
	Stderr bool   `json:"stderr,omitempty"`
}

// ServerEvent reports a server command's outcome and the new server set.
type ServerEvent struct {
	ID      string        `json:"id"`
	Action  string        `json:"action"`
	Message string        `json:"message"`
	Servers []ServerState `json:"servers"`
	Tools   []string      `json:"tools"`
	// Builtins is a row per group of dun's own tools ("dun:files"), for
	// /mcp's table only: switchable like a server, never started or
	// stopped. Sent with the replies to /mcp and the server commands.
	Builtins []ServerState `json:"builtins,omitempty"`
	// Background: no command asked for this — an autostart server that came
	// up (or did not) after the session was ready.
	Background bool `json:"background,omitempty"`
}

// SpendReport is month-to-date spend in words, the answer to control "spend"
// with no action: Anthropic's billed figure when this account can read it,
// else the ledger's estimate, with the budget left (cmd/dun/spendcmd.go). A
// read of the billing report is a network call, so it arrives after the
// request, not with a usage event.
type SpendReport struct {
	Text string `json:"text"`
}

// ControlEvent reports a control command's outcome.
type ControlEvent struct {
	ID      string `json:"id"`
	Action  string `json:"action,omitempty"`
	Message string `json:"message"`
}

// Catalog is the skills and MCP prompts in reach.
type Catalog struct {
	Skills  []Skill  `json:"skills"`
	Prompts []Prompt `json:"prompts"`
}

type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	UserOnly    bool   `json:"userOnly,omitempty"`
	// Off: switched off (/skill off): the model may not load it, and an
	// ACP editor does not offer it.
	Off bool `json:"off,omitempty"`
	// Worn: the session wears it (dunctl skill use): its text is in the
	// system prompt until dunctl skill drop.
	Worn bool `json:"worn,omitempty"`
}

type Prompt struct {
	Server      string           `json:"server"`
	Name        string           `json:"name"`
	Description string           `json:"description,omitempty"`
	Arguments   []PromptArgument `json:"arguments,omitempty"`
}

type PromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// PromptText is a rendered MCP prompt, for the client to send as the user.
type PromptText struct {
	Text string `json:"text"`
}

// ResetEvent: the conversation was cleared. Timing is how long the clear
// took from the command: a turn that had to stop first is a phase of it.
// Conversation is the id of the conversation the clear started, which
// the session now carries: a surface names it as the one it is showing.
// Context is the cleared conversation's context figure, tokens in the
// window at the clear (the last usage's Active): it resets with the
// conversation, so this is the last figure the old one had. Spend is the
// session's lifetime spend, the cost figure usage carries: it does not
// reset, and the successor conversation's usage carries the same total.
// Both are absent when nothing has been measured yet.
type ResetEvent struct {
	Timing       *Timing `json:"timing,omitempty"`
	Conversation string  `json:"conversation,omitempty"`
	Context      int     `json:"context,omitempty"`
	Spend        *Spend  `json:"spend,omitempty"`
}

// Clearing: a /clear waits for the running turn to stop before it clears
// the conversation. Waiting names what the turn is doing ("exec", "the
// model's reply"). The ResetEvent that follows ends it. A message sent
// meanwhile is queued, and runs in the cleared conversation.
type Clearing struct {
	Waiting string `json:"waiting,omitempty"`
}

// ClearConfirm: a /clear was not done, because something would outlive the
// conversation and the person did not say what becomes of it: background
// jobs still running (Jobs), open asks or plan items (Plan). A category
// already answered on the line, or with nothing in it, is not listed. The
// client asks and sends the answer as the slash line
// "clear jobs=keep|stop plan=keep|drop" (a category not asked left out);
// sending nothing cancels. Message says the same in words, naming that
// form: what a client that does not ask shows.
type ClearConfirm struct {
	Jobs    []JobInfo   `json:"jobs,omitempty"`
	Plan    []ClearItem `json:"plan,omitempty"`
	Message string      `json:"message"`
}

// ClearItem is one open ask or plan item a /clear asks about. Kind is
// "ask" or "node".
type ClearItem struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Agents is every in-process sub-agent, the whole list each time.
// Rollback (6g): no engine of this build sends it; an engine of v0.26.x
// does, and this dund reads its busy list (dund session.go track, the
// upgrade's and a move's hold; legacychild.go) while it runs adopted.
// Agents, AgentInfo, AgentWaitingJob and AgentBusy go after v0.27.x.
type Agents struct {
	Agents []AgentInfo `json:"agents"`
}

type AgentInfo struct {
	ID    int    `json:"id"`
	Model string `json:"model"`
	// Tier is the model tier that picked Model (fast, work, think); "" when
	// none did, and from an engine older than tiers.
	Tier string `json:"tier,omitempty"`
	// Effort is the level its requests send (its effort, or the /effort
	// level it inherits, clamped to its model); "" from an older engine.
	Effort  string `json:"effort,omitempty"`
	State   string `json:"state"`
	Status  string `json:"status"`
	Prompt  string `json:"prompt"`
	Tokens  int    `json:"tokens"`
	Seconds int    `json:"seconds"`
	// Cost is the child's accumulated reported cost, in Currency (its
	// first currency; 0 when no round reported one), and Context its
	// last round's prompt tokens (0 before its first round).
	Cost     float64 `json:"cost,omitempty"`
	Currency string  `json:"currency,omitempty"`
	Context  int     `json:"context,omitempty"`
	// Dir is the tree an isolated child works in ("" its parent's).
	Dir string `json:"dir,omitempty"`
	// Blocked is why the child is stuck: the reason on a plan node it owns
	// that it closed as blocked. "" none is, and from an older engine.
	Blocked string `json:"blocked,omitempty"`
	// WaitSince is when a waiting-job child (State AgentWaitingJob) began
	// waiting on its background jobs, unix seconds; 0 otherwise.
	WaitSince int64 `json:"wait_since,omitempty"`
}

// AgentWaitingJob is AgentInfo.State for a running child with no turn in
// flight while its background jobs run: it is still working.
const AgentWaitingJob = "waiting-job"

// AgentBusy reports whether a child in state is working: running a turn,
// or waiting on its jobs.
func AgentBusy(state string) bool { return state == "running" || state == AgentWaitingJob }

// Jobs is every background job, the whole list each time. Times are unix
// seconds.
type Jobs struct {
	Jobs []JobInfo `json:"jobs"`
	// Quiet: jobs run, and every one printed nothing for the one-shot
	// run's quiet end (harness.QuietJobEnd, 30s) and none is busy or has
	// news pending. The engine says it again when it turns. dund's tree
	// check (tree_settled) counts a quiet session's jobs as nothing left
	// (CapQuietJobs). An older engine never says it: its jobs hold.
	Quiet bool `json:"quiet,omitempty"`
}

type JobInfo struct {
	ID      int    `json:"id"`
	Command string `json:"command"`
	Log     string `json:"log"`
	State   string `json:"state"`
	Bytes   int64  `json:"bytes"`
	Started int64  `json:"started"`
	Ended   int64  `json:"ended"`
	Code    int    `json:"code"`
	Muted   bool   `json:"muted"`
	PGID    int    `json:"pgid,omitempty"` // its process group, for job_usage; 0 unknown
	// Agent is the child whose job it is and Step the plan step that child
	// works ("" none): set in AgentJobs only. Rollback (6g): written by an
	// engine of v0.26.x, read by this build's ACP bridge (internal/acp
	// jobs.go); go after v0.27.x with AgentJobs.
	Agent int    `json:"agent,omitempty"`
	Step  string `json:"step,omitempty"`
}

// AgentJobs is every sub-agent's background jobs, the whole list each time
// one child's changes (Jobs is the session's own). Each has Agent set.
// Rollback (6g): no engine of this build sends it; an adopted engine of
// v0.26.x does, and this build's ACP bridge shows those jobs (internal/acp
// jobs.go). Goes after v0.27.x.
type AgentJobs struct {
	Jobs []JobInfo `json:"jobs"`
}

// AgentTold answers an agent tell. Rollback (6g): this engine sends it to
// refuse an older client's or dund's tell to an in-process child (cmd/dun
// engine.go); a TUI of v0.26.x reads it. Goes after v0.27.x with AgentCmd.
type AgentTold struct {
	Agent   int    `json:"agent"`
	Message string `json:"message"`
}

type Suggestions struct {
	Items []Suggestion `json:"items"`
}

type Suggestion struct {
	Text string  `json:"text"`
	Prob float64 `json:"prob"`
}

// Exit: the engine is ending. End is how its last turn ended when it
// failed (Error.End's values), empty when it did not: a headless run's
// exit status is read from it (cmd/dun headless_exit.go exitStatus).
type Exit struct {
	Reason string `json:"reason"`
	End    string `json:"end,omitempty"`
}

// TreeSettled is dund's word on a client-owned session (proto.Create's
// ClientOwned): its turn is over, no session under it runs or waits for a
// slot, and no child's settle report is on its way. Sent once each time
// that turns true after work was written to its engine, never on a timer.
// A client run through dund ends at it, as a standalone one ends at Exit.
type TreeSettled struct{}

// --- what one client did, for every other ---

// UserEcho is a user message the engine took, sent to every client so each
// renders it — not just the one that typed it. Queued says it went into the
// running turn rather than starting one.
//
// ID names the message from here on: delivered and withdrawn list it, and
// history's user item carries it. Empty only from an engine older than ids.
type UserEcho struct {
	ID      string `json:"id,omitempty"`
	Content string `json:"content"`
	Queued  bool   `json:"queued,omitempty"`
}

// ToolStarted: a written tool call's dispatch began; it runs until its
// tool_result. Live only, no record_seq.
type ToolStarted struct {
	CallID string `json:"call_id"`
}

// Delivered: a user entry is in the record. IDs are the queued messages
// that reached the model (a turn's input, or lifted by a tool result);
// Entry is a user entry that was not queued (a turn's own message, an
// answer): a release's bridge reads IDs only, so it says no delivery for
// those. CallID is the tool call whose result carried them (the event
// follows that tool_result, the order history has); empty when a turn
// took them as its input. A client turns each queued row into a delivered
// one, after what it shows so far.
type Delivered struct {
	IDs    []string `json:"ids"`
	Entry  string   `json:"entry,omitempty"`
	CallID string   `json:"call_id,omitempty"`
}

// TurnState is where the session's turn is, sent on every change and kept
// as state (a snapshot carries the latest): a client reads busy, the open
// question, an interrupt under way, a provider wait and the queue from it,
// and infers none of them.
//
// Phase: idle (no turn), working, waiting_answer (Ask or Mount is open),
// interrupting (an interrupt reached the turn; its done ends it), retrying
// (Retry is the provider wait; Discard: the round's streamed text is thrown
// away and streams again), waiting_other (the turn ended on the session's
// own waiting_on_other signal). Since is when the turn began (Unix ms),
// 0 idle.
// Tool and CallID are the call running now. Queued is every message waiting
// for the model, oldest first, with its text, so a client that arrives late
// shows them. The engine sends it; dund sends idle when the engine stops or
// dies, and waiting_answer for a question it restored after a restart.
type TurnState struct {
	Phase   string      `json:"phase"`
	Since   int64       `json:"since,omitempty"`
	Queued  []QueuedMsg `json:"queued"`
	Ask     *Ask        `json:"ask,omitempty"`
	Mount   *Mount      `json:"mount,omitempty"`
	Retry   *Retry      `json:"retry,omitempty"`
	Discard bool        `json:"discard,omitempty"`
	Tool    string      `json:"tool,omitempty"`
	CallID  string      `json:"call_id,omitempty"`
	// NotesWaiting is the news that came while idle and started no turn:
	// no ask was open and the hour's automatic turns were used (harness
	// autoturn.go). The person's next message reads them. Clients show
	// "idle: N notes waiting".
	NotesWaiting int `json:"notes_waiting,omitempty"`
	// NetWait: a turn ended on a network fault with an ask open, and the
	// engine waits for the network to continue it (harness netwait.go).
	// Clients show "waiting for network · since 14:02 · next try 30s".
	NetWait *NetWait `json:"net_wait,omitempty"`
	// Signaled is the state the session signaled this turn through the
	// built-in interactivity tool (ToolSignalState): SignalDone or
	// SignalWaitingOther; the empty string when the turn ended without
	// the model signaling. The idle decision keys on it rather than on the bare
	// finish_reason: a turn that ends on a stop with waiting_on_other
	// signaled does not go idle — its phase is PhaseWaitingOther until
	// the next turn.
	Signaled string `json:"signaled,omitempty"`
}

// The built-in interactivity tool and the states it signals. The model
// calls the tool to declare how its turn ends; dun records the state
// (harness signal.go, TurnState.Signaled) and the idle decision keys on
// it instead of on the bare finish_reason.
const (
	ToolSignalState    = "signal_state"
	SignalDone         = "done"
	SignalWaitingOther = "waiting_on_other"
)

// NetWait is the wait for the network: since when it is down and when the
// next probe is (Unix ms). The person's message ends it.
type NetWait struct {
	Since int64 `json:"since"`
	Next  int64 `json:"next"`
}

// The phases of a TurnState.
const (
	PhaseIdle          = "idle"
	PhaseWorking       = "working"
	PhaseWaitingAnswer = "waiting_answer"
	PhaseInterrupting  = "interrupting"
	PhaseRetrying      = "retrying"
	// PhaseWaitingOther: the turn ended on the model's own signal that it
	// waits on something else (Signaled, SignalWaitingOther), not on a
	// bare stop. The session is not idle: the phase stays out of idle
	// until the next turn begins.
	PhaseWaitingOther = "waiting_other"
)

// QueuedMsg is a message waiting for the running turn.
type QueuedMsg struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Withdrawn: queued messages taken back before the model read them (the
// control command "unqueue"), to every client: each drops those rows. The
// client that asked puts their text in its composer, from the user events it
// has; the texts are not repeated here.
type Withdrawn struct {
	IDs []string `json:"ids"`
}

// ImageRefused: a user message with images was not sent, because the model
// cannot read images and no vision model is configured to describe them.
// Content and Images are the message as the client sent it, so the client
// can put it back in the composer; Message says why and what to configure.
type ImageRefused struct {
	Message string  `json:"message"`
	Content string  `json:"content"`
	Images  []Image `json:"images,omitempty"`
}

// Turn: a turn started. Kind is "user" (a message started it) or "continue"
// (background work did).
type Turn struct {
	Kind string `json:"kind"`
}

// Answered: the open ask (or mount) AskID got its answer, Value, from By
// (the principal dund saw send it; empty from an older dund).
type Answered struct {
	Value string `json:"value"`
	AskID string `json:"ask_id,omitempty"`
	By    string `json:"by,omitempty"`
}

// Settings is the session's shared toggles, sent at ready and on each change.
type Settings struct {
	Model    string `json:"model"`
	Provider string `json:"provider,omitempty"`
	URL      string `json:"url"`
	Rephrase bool   `json:"rephrase"`
	Suggest  string `json:"suggest"` // on | off | auto
	// Context is /context config's settings in force.
	Context *ContextSettings `json:"context,omitempty"`
	// Effort is /effort's level; EffortWords says what it does (for
	// default, what the server does when its model list says).
	Effort      string `json:"effort,omitempty"`
	EffortWords string `json:"effortWords,omitempty"`
	// Tiers are the model tiers this engine resolved at its start (a
	// config.json change applies from the next start), fast, work, think in
	// order; DefaultTier is the one a spawn that names none runs on. Absent
	// from an engine older than tiers.
	//
	// After the tiers, the role table (rows with Role set; harness/roles.go):
	// every role (main, child:fast|work|think, each side call) as it resolves
	// now: model, wanted and effective effort, why they differ, and where
	// each came from. Sent again when the session's effort or a capability
	// changes (agentkit OnLearn, OnTranslate). Clients render it as sent.
	Tiers       []TierInfo `json:"tiers,omitempty"`
	DefaultTier string     `json:"defaultTier,omitempty"`
	// Data is the session's data policy (its --data flag): no_train or
	// zdr; absent is off. Every request its engine sends carries it, its
	// sub-agents' too (docs/dun-acp.md "The data policy").
	Data string `json:"data,omitempty"`
	// Box is the session's sandbox (its --sandbox, one of
	// agentkit's: docs/dun-acp.md "Sandboxes"), exactly: name,
	// revision and hash. Absent: no sandbox.
	Box *SandboxStamp `json:"box,omitempty"`
	// Profile is the session's work-style profile (internal/workstyle),
	// fixed for the session; Mode its mode now, one of the profile's
	// (absent: the profile has none). A hint: it hides nothing. The
	// control "mode" with a mode's id as its action switches it.
	Profile string `json:"profile,omitempty"`
	Mode    string `json:"mode,omitempty"`
}

// SandboxStamp names an agentkit sandbox exactly
// (isolation.ProfileStamp's fields).
type SandboxStamp struct {
	Name     string `json:"name"`
	Revision string `json:"revision"`
	Hash     string `json:"hash"`
}

// TierInfo is one model tier as the engine serves it, or one row of the
// role table (Role set). No Model: its spawns run on the child default (a
// role row: the session's model). Off: why it cannot be served. Source:
// where Model came from (flag, env, config; a role row: its layer).
type TierInfo struct {
	Name     string `json:"name"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	Source   string `json:"source,omitempty"`
	Off      string `json:"off,omitempty"`
	// The role table's columns. Role is the role (main, child:fast, fold…);
	// Wanted the level asked for ("" unset), Effective what its requests
	// send, Reason why they differ (or why the model is not the one its
	// layers name), EffortSource where Wanted came from.
	Role         string `json:"role,omitempty"`
	Wanted       string `json:"wanted,omitempty"`
	Effective    string `json:"effective,omitempty"`
	Reason       string `json:"reason,omitempty"`
	EffortSource string `json:"effortSource,omitempty"`
}

// ContextSettings is /context config's settings in force: the window (0
// unknown) and where it came from, the reply's buffer, the tool-result stub
// length, the recap reminder's size and the quality ceiling (0 = not set).
type ContextSettings struct {
	Max           int     `json:"max"`
	MaxFrom       string  `json:"maxFrom,omitempty"`
	CompactBuffer int     `json:"compactBuffer"`
	ToolLOD       int     `json:"toolLod"`
	RecapNudge    int     `json:"recapNudge"`
	Ceiling       int     `json:"ceiling"`
	CacheTTL      int     `json:"cacheTtl,omitempty"`
	Budget        float64 `json:"budget,omitempty"` // per-model spend budget (money), 0 = not set
}

// Commands is the slash commands a session takes, as data, for every client:
// a palette, argument completion, and toggles that show the current state.
// A client sends a line as the control command "slash" with the line (no
// leading /) as its action; the engine routes it. Skills and MCP prompts are
// in the catalog event, not here.
type Commands struct {
	Items []CommandSpec `json:"items"`
}

type CommandSpec struct {
	Name        string `json:"name"`
	Usage       string `json:"usage,omitempty"`
	Description string `json:"description"`
	// Group sorts commands for a panel: tools, git, memory, session.
	Group string `json:"group"`
	// Choices are the values the first argument takes.
	Choices []CommandChoice `json:"choices,omitempty"`
	// Text: free text follows (or is) the argument.
	Text bool `json:"text,omitempty"`
	// State is the current value for a toggle ("on", "off", a mode); empty
	// for an action.
	State string `json:"state,omitempty"`
	// Detail qualifies the state, e.g. "autostart".
	Detail string `json:"detail,omitempty"`
	// Help is the command in full, in plain words: what it does and how to
	// use it, for /help <name>. Empty: the description says it.
	Help string `json:"help,omitempty"`
}

type CommandChoice struct {
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
}

// Models answers control "models": every saved provider's models, fetched
// by the engine (the keys never leave it). A client switches with dund's
// switchModel (the provider's URL and a model id).
type Models struct {
	Providers []ModelProvider `json:"providers"`
}

type ModelProvider struct {
	Name  string   `json:"name"`
	URL   string   `json:"url"`
	IDs   []string `json:"ids"`
	Error string   `json:"error,omitempty"`
	// Default marks the saved default provider; Key says whether one is
	// saved (the key itself stays on the machine dun runs on).
	Default bool `json:"default,omitempty"`
	Key     bool `json:"key,omitempty"`
	// Data is the data policies other than off this provider's models can
	// be asked under (no_train, zdr; internal/datapolicy.Can).
	Data []string `json:"data,omitempty"`
	// NoZDR says its models cannot honour zero data retention: each is
	// marked "no ZDR", and a switch to one needs the person's confirmation
	// (docs/dun-acp.md "The data policy"). An engine older than it says
	// nothing, and nothing is marked.
	NoZDR bool `json:"noZdr,omitempty"`
	// NoZDRIDs are the models of a provider that honours zero retention
	// which its gateway's list says cannot (corrallm's per-model `zdr`
	// false): each is marked as a NoZDR provider's models are. Absent when
	// the list says nothing; the gateway's 403 zdr_unavailable is then the
	// refusal.
	NoZDRIDs []string `json:"noZdrIds,omitempty"`
	// Blessed says the person blessed the whole provider for zero data
	// retention, BlessedIDs the models blessed one by one (here, or by a
	// sharing owner's person): a model of it that cannot honour ZDR
	// (NoZDR, NoZDRIDs) is marked "no ZDR · blessed" and runs without the
	// confirmation; one that can is not marked (docs/dun-acp.md "The data
	// policy").
	Blessed    bool     `json:"blessed,omitempty"`
	BlessedIDs []string `json:"blessedIds,omitempty"`
	// DataNote says how it honours zero retention ("gateway: serves ZDR
	// models only", "local: a model server on your own machines", "shared:
	// its owner decides", "OpenRouter: ZDR endpoints only"), or of its
	// blessing when it cannot ("blessed: runs without ZDR, without
	// asking"); "" it cannot and is not blessed.
	DataNote string `json:"dataNote,omitempty"`
}

// McpTools answers control "mcptools": every tool one server discovered,
// hidden ones included, with what each costs. Action "<id>" asks; "toggle
// <id> <tool> on|off" turns one on or off and answers with the new list.
// Message says what happened (the file written, or why not).
type McpTools struct {
	Server  string    `json:"server"`
	Tools   []McpTool `json:"tools"`
	Message string    `json:"message,omitempty"`
}

type McpTool struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Schema      string `json:"schema,omitempty"` // the input schema, indented JSON
	Tokens      int    `json:"tokens"`
	Enabled     bool   `json:"enabled"`
	HiddenBy    string `json:"hiddenBy,omitempty"` // the Disable entry hiding it
	// The switch at each scope ("on", "off", "" unset) and the deciding one.
	Global  string `json:"global,omitempty"`
	Project string `json:"project,omitempty"`
	Session string `json:"session,omitempty"`
	From    string `json:"from,omitempty"`
}

// McpLogin is an OAuth MCP server's login (docs/session-events.md, "MCP
// login"). Phase "started": the person is to open URL in a browser (the
// engine may run where no browser is, so this is the way the login reaches
// them); URL "" means a login another session started is being waited on.
// "done": the login went through. "failed": it did not, Error says why. An
// engine or dund before phases sends only the start, with no phase.
type McpLogin struct {
	Server string `json:"server"`
	URL    string `json:"url,omitempty"`
	Phase  string `json:"phase,omitempty"`
	Error  string `json:"error,omitempty"`
}

const (
	LoginStarted = "started"
	LoginDone    = "done"
	LoginFailed  = "failed"
)

// LoginEnd is the mcp_login that ends server's login: done, or failed with err.
func LoginEnd(server string, err error) *McpLogin {
	if err != nil {
		return &McpLogin{Server: server, Phase: LoginFailed, Error: err.Error()}
	}
	return &McpLogin{Server: server, Phase: LoginDone}
}

// --- the protocol's own ---

// Ack answers the command whose cid is the event's re. An empty Error is
// success.
type Ack struct {
	Error string `json:"error,omitempty"`
	// Reused: a create with ReuseIdle handed back an existing session.
	Reused bool `json:"reused,omitempty"`
	// Queued: an automatic message (User.Auto) was not delivered, because an
	// upgrade is pending; dund keeps it in its registry and sends it after
	// the restart. The text says so, for the caller to show. Sent also for
	// a command without a cid.
	Queued string `json:"queued,omitempty"`
}

// Snapshot replaces a replay the log can no longer give: a client that
// subscribed from before the oldest kept event, past the newest, or from
// another epoch (a seq numbered before the service restarted) gets the
// conversation so far and the latest state events, then the live stream
// from After+1. The snapshot event's epoch is the one After belongs to.
type Snapshot struct {
	After uint64        `json:"after"`
	Items []HistoryItem `json:"items"`
	State []Event       `json:"state"`
	// RecordAfter: the items are only the record's entries after this
	// record seq (Subscribe.RecordAfter). Dropped are the entries, at or
	// below it, dropped from the session since. OpenCalls
	// are the tool calls at or below it with no result: the client has
	// them as running (its bridge ends them when no turn runs). 0: the
	// items are the whole conversation.
	RecordAfter uint64         `json:"record_after,omitempty"`
	Dropped     []DroppedEntry `json:"dropped,omitempty"`
	OpenCalls   []string       `json:"open_calls,omitempty"`
}

// DroppedEntry is an entry dropped from a session (Snapshot.Dropped), by
// its record seq: a client removes the line that carries the seq and the
// message that line names.
type DroppedEntry struct {
	Seq uint64 `json:"seq"`
}

// Switches is a kind of scoped switches (skills; dun/switches.go): every item
// with its switch at each scope, the kind's mode at each scope and in force,
// what each mode means, and the answer to the command that asked (Message).
// A client asks with the control command "switches" and the kind as its
// action, optionally followed by "on|off|unset <name or glob> [--scope]" or
// "mode <mode|unset> [--scope]".
type Switches struct {
	Kind     string            `json:"kind"`
	Items    []SwitchItem      `json:"items"`
	Mode     string            `json:"mode"`
	ModeFrom string            `json:"modeFrom,omitempty"`
	Modes    map[string]string `json:"modes,omitempty"`
	About    map[string]string `json:"about,omitempty"`
	Order    []string          `json:"order,omitempty"` // the modes, the default first
	Note     string            `json:"note,omitempty"`
	Message  string            `json:"message,omitempty"`
	Slash    string            `json:"slash,omitempty"`  // the command: "skill", "rules"
	Status   []string          `json:"status,omitempty"` // facts for the status pane
	// Search is where the kind looks, a line each, for a pane under the
	// list (the rules: the root files' names, the import rule, the caps).
	Search []string `json:"search,omitempty"`
}

// RagProjects is /rag projects for a TUI: the control command "ragprojects"
// with the action "view" (then an operation, if any: "pin|unpin|index
// <project>", "keep <days|unset> [--global|--project]") answers with it.
// Message is the operation's outcome. Every other client gets the same
// facts as text in a ControlEvent.
type RagProjects struct {
	// Down: dund did not answer (Rows empty); Note says why.
	Down    bool            `json:"down,omitempty"`
	Note    string          `json:"note,omitempty"`
	Message string          `json:"message,omitempty"`
	Current string          `json:"current,omitempty"` // this session's project
	Rows    []RagProjectRow `json:"rows"`
	// The caps, read-only: set in the user file (CapsFile).
	Open      int    `json:"open"`
	MaxOpen   int    `json:"max_open"`
	IdleMin   int    `json:"idle_close_min"`
	BudgetPct int    `json:"rss_budget_pct"`
	RSSMB     int64  `json:"rss_mb"`
	BudgetMB  int64  `json:"budget_mb"`
	EveryMin  int    `json:"autoload_every_min"`
	AutoMaxMB int    `json:"autoload_max_mb"`
	CapsFile  string `json:"caps_file"`
	// Retention: days a closed session's folded history is kept, as set at
	// each scope (0 unset) and in force.
	KeepGlobal  int `json:"keep_global,omitempty"`
	KeepProject int `json:"keep_project,omitempty"`
	Keep        int `json:"keep"`
	// Stages are the model stages (embed, segment, identity, vision), each
	// with its state and model: explicit, never a fallback to a tier.
	Stages     []RagStage `json:"stages,omitempty"`
	StagesFile string     `json:"stages_file,omitempty"` // the file whose "facets" sets them
	// Boosts are shown, not edited: they are not config keys.
	Boosts []string `json:"boosts,omitempty"`
	// SourcesGlobal is the user file's setting per source (absent: unset).
	SourcesGlobal map[string]bool `json:"sources_global,omitempty"`
}

// RagProjectRow is one project of RagProjects. Root is "" when no pinned
// entry or session of this machine names the project's directory. Files and
// LastIndex as ProcRagProject (Files -1: closed, not counted; LastIndex is
// Unix seconds, 0 never).
type RagProjectRow struct {
	Project   string `json:"project"`
	Root      string `json:"root,omitempty"`
	Pinned    bool   `json:"pinned,omitempty"`
	State     string `json:"state"`
	Files     int64  `json:"files"`
	Bytes     int64  `json:"bytes"`
	LastIndex int64  `json:"last_index,omitempty"`
	// Sources are the project's four sources, in order: code, docs,
	// sessions, memory.
	Sources []RagSourceRow `json:"sources,omitempty"`
}

// RagSourceRow is one source of a project: On says dund ingests and search
// reads it. Scope is where that is set: "project", "global" or "default".
// Bytes is its index on disk, which stays when the source is off until it is
// dropped.
type RagSourceRow struct {
	Name  string `json:"name"`
	On    bool   `json:"on"`
	Scope string `json:"scope"`
	Bytes int64  `json:"bytes,omitempty"`
}

// SkillFile answers the control command "skillfile", whose action is JSON
// {"skill": name, "file": path}: one file of a skill, for a person to read
// (the /skill browser). File "" is SKILL.md, whose front matter comes apart
// (Name, Description) from its body (Text). The path is confined to the
// skill's folder; Error says why a file was not read. Files is every file
// in the folder, to tell a link from a broken one; Includes is the text of
// each file an @path in it includes, to depth 3, by its path.
type SkillFile struct {
	Skill       string            `json:"skill"`
	File        string            `json:"file"`
	Name        string            `json:"name,omitempty"`
	Description string            `json:"description,omitempty"`
	Text        string            `json:"text"`
	Clipped     bool              `json:"clipped,omitempty"`
	Error       string            `json:"error,omitempty"`
	Files       []string          `json:"files,omitempty"`
	Includes    map[string]string `json:"includes,omitempty"`
}

// SwitchItem is one item of a Switches event.
type SwitchItem struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source,omitempty"`
	Detail      string `json:"detail,omitempty"`
	Tokens      int    `json:"tokens"`
	On          bool   `json:"on"`
	From        string `json:"from,omitempty"`
	Global      string `json:"global,omitempty"`
	Project     string `json:"project,omitempty"`
	Session     string `json:"session,omitempty"`
	// Parent names the row this one sits under (an index under its rag
	// provider, a rules file under the one that imports it).
	Parent string `json:"parent,omitempty"`
}

// Extensions is every extension, for a UI's /ext list: the control command
// "ext" with the action "view" asks for it. Each one's server state is in
// the server events, by its id.
type Extensions struct {
	Items []ExtItem `json:"items"`
	// Errors are the manifests that did not load, and the parts refused.
	Errors []string `json:"errors,omitempty"`
	// AddPath is where a user's own extension goes.
	AddPath string `json:"addPath,omitempty"`
}

// ExtItem is one extension.
type ExtItem struct {
	ID          string    `json:"id"`
	Source      string    `json:"source"` // bundled, user or project
	Path        string    `json:"path,omitempty"`
	Description string    `json:"description,omitempty"`
	Slash       string    `json:"slash,omitempty"` // its command, without the /
	Commands    []ExtVerb `json:"commands,omitempty"`
	Roles       []string  `json:"roles,omitempty"` // "search:<tool>", "index:<tool>/<forget>"
	Hooks       []string  `json:"hooks,omitempty"` // the dun hooks it subscribes to
}

// ExtVerb is one of an extension's slash commands.
type ExtVerb struct {
	Name string `json:"name"`
	Help string `json:"help,omitempty"`
}

// Plan is the session's task plan (dun/plan.go), as the tree a person reads:
// answering the control command "plan" with the action "view", and sent again
// whenever the plan changes, whoever changed it (the model's plan tool or a
// person). Rows are in tree order; a node with several parents has a row
// under each, the later ones with Repeat set.
// Effort: dun changed the main role's reasoning level (docs/sessions.md
// "Effort follows the step"). Level is the level sent, clamped to
// the levels the model takes; Asked is the level asked for;
// Source is why: "step" (a step was assigned), "restore" (the parent's step
// was handed off or ended: the level from before it), "stepup" (failed
// results in a row), "user" (/effort). Step is the step it is for, "" none.
type Effort struct {
	Level  string `json:"level"`
	Asked  string `json:"asked,omitempty"`
	Source string `json:"source"`
	Step   string `json:"step,omitempty"`
}

// PlanAdvance: the session's auto-advance gave the parent a step (docs/sessions.md
// "Auto-advance"). Recommend is "handoff" or "here"; Text is the notice the
// model gets with its next tool result.
type PlanAdvance struct {
	Step      string `json:"step"`
	Recommend string `json:"recommend"`
	Text      string `json:"text,omitempty"`
}

// PlanStep: a plan step's sub-agent work moved (docs/plan-format.md
// "Events"). Kind: dispatch (a child started on it), done (the child's run
// ended), join (dun's join of that run: merge, conformance, deviations),
// reopen (sent back to a sub-agent), block (reopened too often), finish
// (every step closed). The rest are set where they apply.
type PlanStep struct {
	Kind string `json:"kind"`
	Step string `json:"step,omitempty"`
	// ChildSession is the child's session id (6d: a step's child is a
	// spawned session). Not "session": that is the envelope's key.
	ChildSession string `json:"child_session,omitempty"`
	Attempt      int    `json:"attempt,omitempty"`
	// Context is the sub-agent's context mode (DUN_SUB_CONTEXT), Isolation
	// its isolation (shared, worktree, copy).
	Context   string `json:"context,omitempty"`
	Isolation string `json:"isolation,omitempty"`
	Conduct   bool   `json:"conduct,omitempty"`
	// dispatch, reopen, done: what the child runs on.
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"`
	Tier     string `json:"tier,omitempty"`
	Effort   string `json:"effort,omitempty"`
	// done: the sum of the costs the gateway reported for the child's
	// responses (absent: none did, so unknown, not $0), their currency and
	// how many responses had one.
	Cost         *float64 `json:"cost,omitempty"`
	CostCurrency string   `json:"cost_currency,omitempty"`
	CostRounds   int      `json:"cost_rounds,omitempty"`
	// done: the child's run, cumulative over its life.
	TokensIn     int `json:"tokens_in,omitempty"`
	TokensCached int `json:"tokens_cached,omitempty"`
	TokensOut    int `json:"tokens_out,omitempty"`
	Rounds       int `json:"rounds,omitempty"`
	Reads        int `json:"reads,omitempty"`
	Rereads      int `json:"rereads,omitempty"`
	// join: the check (done when's command), its exit and output's tail;
	// OK is the conformance verdict and Problems why not.
	Command      string   `json:"command,omitempty"`
	Exit         *int     `json:"exit,omitempty"`
	Output       string   `json:"output,omitempty"`
	OK           *bool    `json:"ok,omitempty"`
	Problems     []string `json:"problems,omitempty"`
	FilesChanged []string `json:"files_changed,omitempty"`
	Deviations   []string `json:"deviations,omitempty"`
	// reopen, block: why.
	Reason string `json:"reason,omitempty"`
}

type Plan struct {
	Mode     bool       `json:"mode,omitempty"`     // plan mode is on
	Approved bool       `json:"approved,omitempty"` // the person approved the plan
	Total    int        `json:"total"`
	Done     int        `json:"done"`
	Rows     []PlanNode `json:"rows"`
	// Note is a quiet line for the UI alone, on an event no command asked for
	// ("archived 2 trees"); never part of the model's context.
	Note string `json:"note,omitempty"`
	// Message answers the command that asked, when it was not the view.
	Message string `json:"message,omitempty"`
	// Summary is the last /plan summary, or the one being made; nil before
	// the first.
	Summary *PlanSummary `json:"summary,omitempty"`
	// Asks are the person's asks, oldest first, and Intake the messages not
	// yet acknowledged (nil with none): the clients' ask list.
	Asks   []PlanAsk   `json:"asks,omitempty"`
	Intake *PlanIntake `json:"intake,omitempty"`
}

// Until is the session's stop conditions and their run (/until;
// harness/until.go), sent whenever either changes. No conditions: one turn
// per message. Running: the engine starts the next turn itself until a
// condition or a safety stop fires; Stopped then says why the last run
// stopped. Paused (with Running): a question to the person is open, and
// the run goes on when it is answered. Line is the whole of it in one short
// line, for a status bar, idle too: "until: plan · turns 15", "until: turn
// 3/15 · plan 4 open, 2 ready", "until: paused (question) · turn 3/15".
type Until struct {
	Conds   []UntilCond `json:"conds,omitempty"`
	Cap     int         `json:"cap,omitempty"` // the run's turn cap
	Turn    int         `json:"turn,omitempty"`
	Running bool        `json:"running,omitempty"`
	Paused  bool        `json:"paused,omitempty"`
	Stopped string      `json:"stopped,omitempty"`
	Line    string      `json:"line,omitempty"`
}

// UntilCond is one stop condition: kind turns (N), goal (Goal, and Check:
// a command whose exit 0 is "met"), or plan (drained). Progress is its
// state in words ("3/10", "4 open, 2 ready", "not met: …").
type UntilCond struct {
	Kind     string `json:"kind"`
	N        int    `json:"n,omitempty"`
	Goal     string `json:"goal,omitempty"`
	Check    string `json:"check,omitempty"`
	Progress string `json:"progress,omitempty"`
}

// PlanNode is one row of a Plan.
type PlanNode struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Details  string   `json:"details,omitempty"`
	Status   string   `json:"status"` // todo, doing, done, blocked, dropped
	DoneWhen string   `json:"done_when,omitempty"`
	Needs    []string `json:"needs,omitempty"`
	Owner    string   `json:"owner,omitempty"`
	Replaces string   `json:"replaces,omitempty"`
	Why      string   `json:"why,omitempty"` // why it is blocked or dropped
	// BlockedBy is who or what a blocked node waits on ("you": the person;
	// a name, "step N", "child N"); ReadyWhen, what unblocks it.
	BlockedBy string `json:"blocked_by,omitempty"`
	ReadyWhen string `json:"ready_when,omitempty"`
	Account   string `json:"account,omitempty"` // how done_when was met
	// Waiting is why a todo node cannot start, from its edges.
	Waiting []string `json:"waiting,omitempty"`
	Ready   bool     `json:"ready,omitempty"`
	Depth   int      `json:"depth,omitempty"`
	Repeat  bool     `json:"repeat,omitempty"`
	// By is who wrote the node when not the agent: "suggest" for a done node
	// the idle suggestion call recorded from the last turn.
	By string `json:"by,omitempty"`
	// Ask is the number of the ask the node serves (Plan.Asks); 0 for none.
	Ask int `json:"ask,omitempty"`
}

// PlanAsk is one of the person's asks (harness asktool.go): a ledger of
// its own, not a plan node. State: open, blocked, done, filed, dropped,
// gone. Working: the one ask the turn works (one at most, or the intake).
type PlanAsk struct {
	N       int      `json:"n"`
	Title   string   `json:"title"`
	State   string   `json:"state"`
	Why     string   `json:"why,omitempty"` // blocked: the question
	At      int64    `json:"at"`            // unix seconds, when the person wrote it
	Working bool     `json:"working,omitempty"`
	Nodes   []string `json:"nodes,omitempty"` // the plan nodes that serve it
}

// PlanIntake is the person's messages the model has not acknowledged yet:
// one ask that grows until it does.
type PlanIntake struct {
	Messages []PlanMessage `json:"messages"`
	Working  bool          `json:"working,omitempty"`
}

// PlanMessage is one message on the intake.
type PlanMessage struct {
	At   int64  `json:"at"` // unix seconds
	Text string `json:"text"`
}

// PlanSummary is the last /plan summary (dun/plansummary.go): Done / Doing /
// Next as markdown, from one side call. Running while one is being made;
// Error is the last attempt's failure, the previous Text kept.
type PlanSummary struct {
	Text     string  `json:"text,omitempty"`
	At       int64   `json:"at,omitempty"`   // unix seconds
	Made     string  `json:"made,omitempty"` // "made 14:02:11 · 3.1k tok · $0.0021"
	Running  bool    `json:"running,omitempty"`
	Error    string  `json:"error,omitempty"`
	Tokens   int     `json:"tokens,omitempty"`
	Cost     float64 `json:"cost,omitempty"`
	Currency string  `json:"currency,omitempty"`
}

// Journal is the session's /journal (dun/journal.go), oldest first, answering
// the control command "journal" with the action "screen".
type Journal struct {
	Entries []JournalItem `json:"entries"`
}

// JournalItem is one journal entry. N is its number for /journal view.
type JournalItem struct {
	N      int    `json:"n"`
	At     int64  `json:"at"`   // unix seconds
	Kind   string `json:"kind"` // fold, now, ask, turn
	Title  string `json:"title"`
	Tokens int    `json:"tokens,omitempty"`
	Line   string `json:"line"` // the entry as /journal lists it
	Text   string `json:"text"` // the entry: its own, or its file's
	Path   string `json:"path,omitempty"`
	// Outcome is an ask entry's: done, filed, dropped, gone; "" open.
	Outcome string `json:"outcome,omitempty"`
}
