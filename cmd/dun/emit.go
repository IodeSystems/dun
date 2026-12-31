package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// usageEvent is the per-turn accounting event, built in ONE place because it is
// emitted from two turn paths that had already drifted apart once. It carries
// three groups: what the turn cost, how the pre-conversation context breaks
// down, and how the window is divided (see harness.WindowBudget) — the last of which
// /context has no other way to learn.
//
// The token counts are the session's, cumulative (agentkit's tally): a
// client sets them. A turn cut before its first round returns no tally, so
// the last one stands for it, or the totals would read 0. They include what
// the engines before this one counted on the session (tally.go), and the
// stats file is saved with the turn closed.
func usageEvent(h *harness.Harness, u agent.TokenUsage) *proto.Usage {
	u = lastUsage.at(u)
	defer tally.save(u)
	sysTokens, forcedCalls, notifLifted := h.SessionStats()
	return &proto.Usage{
		Total: u.Total, Active: u.Active, Cached: u.Cached, Processed: u.Processed,
		Generated: u.Generated, Turns: u.Turns,
		ForcedCalls: forcedCalls, NotificationsLifted: notifLifted,
		SystemCost: systemCost(h.SystemParts(), sysTokens),
		Window:     windowOf(h.Window()),
		// The non-turn LLM calls (suggest, rephrase, commit, rescue) — see
		// dun.sidecall.go. Per-kind totals, so /context can say where the money
		// went outside the conversation itself.
		SideCalls: h.SideCalls(),
		// Proactive RAG's cost — what it appended and what it has been re-sent
		// as. See dun.surfacing.go.
		Surfacing: h.Surfacing(),
		// Skill extraction: how often it ran, what came of it, what it
		// cost (dun/skillextract.go).
		Skills: h.SkillStatsMap(),
		// What the prompt cache did, by the kind of build before each round,
		// and how often the prefix was rewritten. See dun.cachestats.go.
		Cache: h.CacheStats(),
		// Money and limits. The turn is closed here, in the one place both
		// turn paths pass through, so "last turn" means the same on both.
		Spend: endTurnSpend(h),
		// What the turn cost in rounds, time, tokens and money, and the
		// endpoint's prefill speed (dun/roundstats.go).
		TurnStats: turnStatsProto(h),
	}
}

// usageTally is the last cumulative tally a usage event carried, and the
// seed: what the engines before this one counted on the session (tally.go).
type usageTally struct {
	mu            sync.Mutex
	base          agent.TokenUsage
	last          agent.TokenUsage
	emittedActive int // Active of the last usage event at() produced
}

var lastUsage usageTally

// seed sets the earlier engines' totals, before the first round.
func (t *usageTally) seed(b agent.TokenUsage) {
	t.mu.Lock()
	t.base = b
	t.mu.Unlock()
}

// active is the context figure of the last usage event emitted (its
// Active, the window now): the cleared conversation's figure, read at a
// /clear before the new conversation's first turn replaces it. It is
// recorded on every at, not just when the tally advances: a tally behind
// the last one (a fresh harness in this process) still emits its own
// Active, and that is what a surface last showed.
func (t *usageTally) active() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.emittedActive
}

// total is u (this process's tally) with the seed added.
func (t *usageTally) total(u agent.TokenUsage) agent.TokenUsage {
	t.mu.Lock()
	defer t.mu.Unlock()
	return addUsage(t.base, u)
}

// at is u, or the last tally when u is behind it (a turn with no round
// returns a zero one), with the seed added. Active is u's when it has one:
// the window now.
func (t *usageTally) at(u agent.TokenUsage) agent.TokenUsage {
	t.mu.Lock()
	defer t.mu.Unlock()
	if u.Turns >= t.last.Turns {
		t.last = u
		t.emittedActive = u.Active
		return addUsage(t.base, u)
	}
	out := t.last
	if u.Active > 0 {
		out.Active = u.Active
	}
	t.emittedActive = out.Active
	return addUsage(t.base, out)
}

// mcpInfoDays is how far back /mcp info totals what the schemas cost.
const mcpInfoDays = 7

func turnStatsProto(h *harness.Harness) *proto.TurnStats {
	t := h.EndTurnStats()
	speed, n := h.PrefillSpeed()
	return &proto.TurnStats{Turn: t.Turn, Rounds: t.Rounds, WallMS: t.WallMS, ModelMS: t.ModelMS,
		Prompt: t.Prompt, Cached: t.Cached, CacheWrite: t.CacheWrite, Completion: t.Completion,
		Timed: t.Timed, PromptN: t.PromptN, PromptMS: t.PromptMS, GenN: t.GenN, GenMS: t.GenMS,
		Cost: t.Cost, Currency: t.Currency, Costed: t.Costed, Mixed: t.Mixed, SubAgents: t.SubAgents,
		PrefillTPS: speed, PrefillRounds: n, AnsweredBy: t.AnsweredBy}
}

// monthUsage is the stats ledger's main rounds since the start of now's
// month; nil when there were none.
func monthUsage(h *harness.Harness, now time.Time) *proto.UsageMonth {
	since := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	s := h.StatsSummary(since)
	if s.Rounds == 0 {
		return nil
	}
	return &proto.UsageMonth{Since: since.UTC().Format(time.RFC3339), Rounds: s.Rounds,
		Prompt: s.Prompt, Cached: s.Cached, PrefillTPS: s.Speed}
}

// monthModels is the stats ledger's rounds since the start of now's month,
// by model.
func monthModels(h *harness.Harness, now time.Time) []proto.ModelTokens {
	since := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	var out []proto.ModelTokens
	for _, u := range h.ModelUsage(since) {
		out = append(out, proto.ModelTokens{Model: u.Model, Requests: u.Requests, Prompt: u.Prompt,
			Cached: u.Cached, CacheWrite: u.CacheWrite, Completion: u.Completion, Closed: u.Closed})
	}
	return out
}

func endTurnSpend(h *harness.Harness) *proto.Spend {
	h.EndTurnSpend()
	sp := spendProto(h.Spend(), time.Now())
	sp.Models = monthModels(h, time.Now())
	return sp
}

// windowOf is the window division for an event. Separate so context_cost can
// carry it at STARTUP too: the window and the reserve are known before the first
// turn, and a /context opened before anything has run should say so rather than
// look like a session with no window.
func windowOf(w harness.WindowBudget) proto.Window {
	return proto.Window{
		Window: w.Window, WindowReserved: w.Reserved, WindowCap: w.Cap,
		PromptBudget: w.PromptBudget, PromptTokens: w.Prompt, PromptOverhead: w.Overhead,
		CharsPerToken: w.CharsPerToken, RatioMeasured: w.Measured, RatioRounds: w.Rounds,
		WindowCuts: w.Cuts, WindowFolds: w.Folds,
	}
}

// retryEvent renders a RetryNote as an --engine event. Durations travel as milliseconds
// (JSON has no duration type, and a client that wants to count down needs the
// number, not a formatted string) alongside the ready-made one-liner in "text".
func retryEvent(n harness.RetryNote) *proto.Retry {
	ev := &proto.Retry{Scope: n.Scope, Kind: n.Kind, Attempt: n.Attempt, Status: n.Status,
		DelayMS: n.Delay.Milliseconds(), ElapsedMS: n.Elapsed.Milliseconds(),
		BudgetMS: n.Budget.Milliseconds(),
		Reason:   n.Reason, Detail: n.Detail, Text: n.String(), ServerAsked: n.ServerAsked,
		Queue: n.Queue}
	// Queue numbers only when the provider actually reported them: a plain 429
	// carries none, and emitting zeros claims a queue of no slots.
	if n.Queued() {
		ev.Capacity, ev.InFlight, ev.Waiting = n.Capacity, n.InFlight, n.Waiting
	}
	return ev
}

// retryGlyph marks the three states a retry note can be in, for the human stream.
func retryGlyph(n harness.RetryNote) string {
	switch n.Kind {
	case "recovered":
		return "✓"
	case "giveup":
		return "✗"
	}
	return "⏳"
}

// emitter writes one JSON event per line to stdout, serialized (tokens stream
// from the same goroutine as turns today, but the mutex keeps it safe if that
// changes).
type emitter struct {
	mu      sync.Mutex
	w       io.Writer // nil → stdout; a test points this at a buffer
	enc     *json.Encoder
	session string
	// onReply sees every event after it is written: what keeps the person's
	// commands in the session (recordReplies).
	onReply func(payload any)
	// turn follows the events into turn_state (turnstate.go); nil outside --engine.
	turn *turnTracker
	// rounds stamps reasoning, token and tool_call with their model round
	// and sends reasoning_end where a round's thinking ends (proto.StepRound),
	// in the order the events are written.
	rounds proto.RoundState
	// fs is the editor_fs requests waiting for the ACP bridge (editorfs.go).
	fs *editorFS
	// ctx counts what shaped the context, for the bare /context (contextview.go).
	ctx ctxTally
	// stepRun is a step's child's run (harness StepRun), put on each Done:
	// dund's settle report carries it to the spawner. Nil: none.
	stepRun func() *proto.StepRun
	// sink, when set, takes each event in place of the JSON writer: `dun
	// -p`'s printer (headless.go), in this process.
	sink func(proto.Event)
	// end is how the last turn ended, read off the events as they pass: a
	// turn event clears it, the error that ended a turn (Error.End) sets
	// it, and the exit event carries it (Exit.End).
	end string
	// halts: a failed turn halts the run (halted): `--non-interactive`
	// and `-p`, which have no one to fix the failure.
	halts bool
}

func (e *emitter) emit(payload any) { e.emitSeq(payload, 0) }

// emitCommit sends the committed event for an entry the record took, its
// record seq on the envelope (docs/event-protocol.md "committed").
func (e *emitter) emitCommit(c harness.Commit) {
	e.emitSeq(&proto.Committed{Kind: c.Kind, ID: c.ID, CallID: c.CallID}, c.RecordSeq)
}

// emitRecorded sends an entry's event from its write, with its record
// seq (docs/event-protocol.md "record_seq"): a user entry's delivered, a
// reply's message, a tool call, a tool result with its dispatch's notes.
// One per item the history makes of the entry, so the live event and the
// replayed item agree. A reasoning item is none: it streamed as reasoning.
func (e *emitter) emitRecorded(r harness.Recorded) {
	for _, it := range r.Items {
		switch it.Kind {
		case "user":
			e.emitSeq(&proto.Delivered{IDs: []string{it.ID}, CallID: r.CallID}, r.RecordSeq)
		case "assistant":
			e.emitSeq(&proto.Message{Role: "assistant", Content: it.Content, ID: it.ID}, r.RecordSeq)
		case "tool_call":
			e.emitSeq(&proto.ToolCall{CallID: it.CallID, Tool: it.Tool, Args: it.Args, Agent: it.Agent, TitleForUser: it.TitleForUser}, r.RecordSeq)
		case "tool_result":
			e.emitSeq(toolResultOf(it, r.End), r.RecordSeq)
		}
	}
}

// toolResultOf is a result item's event: the dispatch's notes when it
// made some (the shown text, the time, the edits, the call as it ran),
// else the item's.
func toolResultOf(it harness.HistoryItem, end *harness.ToolEnd) *proto.ToolResult {
	r := &proto.ToolResult{CallID: it.CallID, Tool: it.Tool, Result: it.Content, IsError: it.IsError, Agent: it.Agent, Edits: editsProto(it.Edits)}
	if end == nil {
		return r
	}
	r.Result, r.IsError, r.ElapsedMS, r.Edits = end.Result, end.IsError, end.Elapsed.Milliseconds(), editsProto(end.Edits)
	if end.Agent != 0 {
		r.Agent = end.Agent
	}
	if end.Ran != "" {
		r.Ran = end.Ran + "(" + shortArgs(end.RanArgs) + ")"
	}
	return r
}

// emitSeq is emit with recordSeq on the payload's envelope (0: none).
func (e *emitter) emitSeq(payload any, recordSeq uint64) {
	e.mu.Lock()
	if d, ok := payload.(*proto.Done); ok && e.stepRun != nil && d.Step == nil {
		run := e.stepRun
		e.mu.Unlock()
		d.Step = run()
		e.mu.Lock()
	}
	switch p := payload.(type) {
	case *proto.Turn:
		e.end = ""
		enginePull.turnRuns(true)
	case *proto.Done:
		enginePull.turnRuns(false)
	case *proto.Error:
		if p.End != "" {
			e.end = p.End
		}
	case *proto.Exit:
		if p.End == "" {
			p.End = e.end
		}
	}
	now := time.Now()
	if e.enc == nil && e.sink == nil {
		w := e.w
		if w == nil {
			w = os.Stdout
		}
		e.enc = json.NewEncoder(w)
	}
	var out []proto.Event
	if end := proto.StepRound(&e.rounds, payload); end != nil {
		ee := proto.NewEvent(end)
		ee.Session, ee.TS = e.session, now
		out = append(out, ee)
	}
	ev := proto.NewEvent(payload)
	ev.Session, ev.TS, ev.RecordSeq = e.session, now, recordSeq
	out = append(out, ev)
	// In the lock, in order, as the JSON lines are: the printer never
	// emits, and never blocks (it reads an answer off this path).
	for _, ev := range out {
		if e.sink != nil {
			e.sink(ev)
		} else {
			_ = e.enc.Encode(ev)
		}
	}
	onReply, turn := e.onReply, e.turn
	e.mu.Unlock()
	// After the lock: keeping a command appends to the session, which may
	// emit an event of its own.
	if onReply != nil {
		onReply(payload)
	}
	e.ctx.observe(payload)
	if turn != nil {
		turn.observe(payload)
	}
}

// recordReplies keeps the person's commands, and what dun answered, in the
// session (dun/usercommand.go): the replies to what they typed or toggled,
// spelled as typed. Views, pickers and the engine's own server starts are
// not commands.
func recordReplies(h *harness.Harness) func(payload any) {
	slashOf := map[string]string{"skilldrafts": "skill", "providers": "provider", "sessionreview": "session-review", "ragprojects": "rag projects", "spend": "usage spend", "files": "file", "ctxconfig": "context config", "loops": "context config loops", mcpserver.ServerDocs: "rag"}
	kindSlash := map[string]string{"indexes": "rag", "paths": "file", "skills": "skill", "rules": "rules"}
	commands := map[string]bool{"slash": true, "files": true, "switches": true, "mcp": true, "ext": true, "jobs": true,
		"schedule": true, "loop": true, "remember": true, "rules": true, "effort": true, "retry": true, "loops": true, "spend": true, "suggest": true,
		"journal": true, "plan": true, "until": true, "media": true, "limits": true, "budget": true, "memories": true, "interrupt": true, "ctxconfig": true, "repaint": true, "skilldrafts": true, "sessionreview": true,
		"skill": true, "login": true, "providers": true}
	return func(payload any) {
		switch p := payload.(type) {
		case *proto.ControlEvent:
			if !commands[p.ID] || strings.TrimSpace(p.Message) == "" || (p.ID == "ext" && p.Action == "view") {
				return
			}
			line := "/" + p.Action
			switch {
			case p.ID == "switches":
				kind, rest, _ := strings.Cut(p.Action, " ")
				if s := kindSlash[kind]; s != "" {
					kind = s
				}
				line = "/" + kind + " " + rest
			case p.ID != "slash":
				id := p.ID
				if s := slashOf[id]; s != "" {
					id = s
				}
				line = strings.TrimSpace("/" + id + " " + p.Action)
			}
			h.RecordCommand(line, p.Message)
		case *proto.ServerEvent:
			switch p.Action {
			case "", "start", "index", "setup", "activity":
				return
			}
			if p.Background || strings.TrimSpace(p.Message) == "" {
				return
			}
			id := p.ID
			if s := slashOf[id]; s != "" {
				id = s
			}
			h.RecordCommand("/"+id+" "+p.Action, p.Message)
		}
	}
}

// lastEnd is how the last turn ended: proto.Exit's End.
func (e *emitter) lastEnd() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.end
}

// halted reports whether a run that halts on a failed turn (halts) has
// one: nothing but the script's next message starts another turn, not a
// background job's report, a wake, or the drain after input closed. A
// turn's start clears it, so the check is made before one: a no-op turn
// with nothing new to read made a run whose last real turn spent its 429
// retries exit 0, not 3 (2026-12-08, write-compressor: five empty drain
// turns after the failure). No one is left to fix the failure, and the
// work would fail the same way again.
func (e *emitter) halted() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.halts && e.end != ""
}

// setSession stamps every later event with the session id. Events before it
// (a fatal start error) carry none: there is no session yet.
func (e *emitter) setSession(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.session = id
}
func shortArgs(args map[string]any) string {
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, textfmt.Clip(fmt.Sprint(args[k]), 40)))
	}
	return strings.Join(parts, ", ")
}

// jobsProto is the whole list every time. Times cross as unix seconds so the UI can tick a running job's clock
// without the engine pushing a row per second.
func jobsProto(js []harness.JobInfo) []proto.JobInfo {
	out := make([]proto.JobInfo, 0, len(js))
	for _, j := range js {
		out = append(out, proto.JobInfo{ID: j.ID, Command: j.Command, Log: j.Log, State: j.State,
			Bytes: j.Bytes, Started: j.Started, Ended: j.Ended, Code: j.Code, Muted: j.Muted, PGID: j.PGID})
	}
	return out
}
func docsProto(docs []harness.DocHitInfo) []proto.DocHit {
	out := make([]proto.DocHit, 0, len(docs))
	for _, d := range docs {
		out = append(out, proto.DocHit{Title: d.Title, ID: d.DocID, Line: d.Line, Score: d.Score, Inline: d.Inline,
			Kind: d.Kind, Path: d.Path, Index: d.Index, Root: d.Root, Candidates: d.Candidates, RunnerUp: d.RunnerUp,
			Similarity: d.Similarity, Matched: d.Matched, QueryTerms: d.QueryTerms, RunnerUpSim: d.RunnerUpSim,
			Source: d.Source(), Why: d.Why()})
	}
	return out
}

// historyProto is a conversation as replayable items.
func historyProto(items []harness.HistoryItem) []proto.HistoryItem {
	out := make([]proto.HistoryItem, 0, len(items))
	for _, it := range items {
		out = append(out, proto.HistoryItem{Kind: it.Kind, ID: it.ID, Queued: it.Queued, IsError: it.IsError, Content: it.Content, Tool: it.Tool,
			CallID: it.CallID, Args: it.Args, Agent: it.Agent, Edits: editsProto(it.Edits), TitleForUser: it.TitleForUser})
	}
	return out
}

// editsProto is a tool result's file edits for the event stream; nil for none.
func editsProto(edits []harness.FileEdit) []proto.FileEdit {
	if len(edits) == 0 {
		return nil
	}
	out := make([]proto.FileEdit, len(edits))
	for i, e := range edits {
		out[i] = proto.FileEdit(e)
	}
	return out
}

// systemCost renders the context breakdown for the event stream. The TUI
// is fed by events rather than holding the harness, so the parts travel as
// plain maps beside the totals they add up to.
func systemCost(bd harness.SystemBreakdown, total int) proto.SystemCost {
	parts := make([]proto.ContextPart, 0, len(bd.Parts))
	for _, p := range bd.Parts {
		parts = append(parts, proto.ContextPart{Name: p.Name, Tokens: p.Tokens})
	}
	files := make([]proto.ContextPart, 0, len(bd.Files))
	for _, p := range bd.Files {
		files = append(files, proto.ContextPart{Name: p.Name, Tokens: p.Tokens})
	}
	return proto.SystemCost{SystemTokens: total, SystemExact: bd.Exact, SystemPrompt: bd.Prompt,
		SystemShared: bd.Shared, SystemParts: parts, SystemRules: bd.Rules, SystemRulesMode: bd.RulesMode,
		SystemFiles: files}
}
