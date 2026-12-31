package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/iodesystems/agentkit/agent"

	"github.com/iodesystems/dun/proto"
)

// Resumed reports how many entries were restored from an existing session file.
func (h *Harness) Resumed() int { return h.store.Loaded() }

// NonInteractive: the run is --non-interactive (Config.NonInteractive).
func (h *Harness) NonInteractive() bool { return h != nil && h.cfg.NonInteractive }

// HistoryItem is one replayable conversation entry for a resuming client — the
// neutral shape the --engine `history` event carries so a TUI can rebuild scrollback
// without re-running any turn. A tool_call and its result share a CallID so the
// client folds them into one block.
type HistoryItem struct {
	Kind    string         `json:"kind"`               // user|assistant|tool_call|tool_result|notification|meta_note|reasoning|command
	ID      string         `json:"id,omitempty"`       // a user message's id (the user event's, delivery.go); a reply's (the message event's)
	Queued  bool           `json:"queued,omitempty"`   // a user message a tool result carried mid-turn
	IsError bool           `json:"is_error,omitempty"` // a tool_result that failed (ToolFailed)
	Content string         `json:"content,omitempty"`
	Tool    string         `json:"tool,omitempty"`    // tool_call / tool_result
	CallID  string         `json:"call_id,omitempty"` // pairs a tool_call with its result
	Args    map[string]any `json:"args,omitempty"`    // decoded tool_call arguments
	// Agent is the sub-agent an agent tool_call / tool_result started or
	// acted on, or a notification is from or about; 0 otherwise. The same
	// number the live events carry (ToolStart, ToolEnd, NoticeAgent).
	Agent int `json:"agent,omitempty"`
	// Edits: a tool_result's, from the session's edits sidecar
	// (fileedits.go).
	Edits []FileEdit `json:"edits,omitempty"`
	// TitleForUser: a tool_call's line for the person watching, taken out of
	// its arguments as the live event's is (titleforuser.go).
	TitleForUser string `json:"title_for_user,omitempty"`
	// Tag: a notification's entry tag.
	Tag string `json:"tag,omitempty"`
	// RecordSeq: the seq of the item's entry in the session's record
	// (record.go); 0 when the record does not have it. SessionHistory's
	// items only (recordhistory.go).
	RecordSeq uint64 `json:"record_seq,omitempty"`
}

// History returns the loaded conversation as replayable items in chronological
// order, for a resuming client to render as scrollback. Empty for a fresh
// session. Compaction markers are dropped (a resumed client shows the surviving
// entries, not the fold marker) and empty assistant turns are skipped;
// tool-call arguments are decoded from the stored JSON so the client renders
// them like a live call. A model-only note (the turn-end check, a repair
// note) goes out as a meta_note item: a client shows it as a minor chip that
// opens to the note, never as a transcript row.
func (h *Harness) History() []HistoryItem {
	// An older engine's in-process children named on their spawning calls,
	// from their sidecars (agentSpawns), as SessionHistory reads them.
	spawns := agentSpawns(h.cfg.SessionFile)
	return withBrief(h.cfg.Brief, attachEdits(withSpawns(historyItems(h.store.History(), h.clientNames(h.planPath())), spawns), h.store.edits()))
}

// withBrief puts a discussion's brief (Config.Brief, in its system prompt,
// not its conversation) before its items, as a "brief" item: what a
// client shows folded at the top of its chat. None for "".
func withBrief(brief string, items []HistoryItem) []HistoryItem {
	if strings.TrimSpace(brief) == "" {
		return items
	}
	return append([]HistoryItem{{Kind: proto.NoticeBrief, Content: brief}}, items...)
}

// systemBriefOf is the brief a sub-agent's record says is in its system
// prompt (agentRecord.SystemBrief), "" for any other session file.
func systemBriefOf(sessionFile string) string {
	if rec := loadAgentState(sessionFile); rec.SystemBrief {
		return rec.Prompt
	}
	return ""
}

// RoundUsages is the saved cost of each model round in the conversation, in
// order: agentkit stamps one per round on the entry the round wrote. What an
// engine seeds its totals from when the session has no stats file (an older
// engine's session; cmd/dun/tally.go). A fold or recap removes the rounds
// it summarized.
func (h *Harness) RoundUsages() []agent.EntryUsage {
	var out []agent.EntryUsage
	for _, e := range h.store.History() {
		if e.Usage != nil {
			out = append(out, *e.Usage)
		}
	}
	return out
}

// SessionHistory is History read straight from a session file, with no
// harness: what a service sends a client that has fallen too far behind to
// replay. A missing file is an empty conversation.
func SessionHistory(sessionFile string) []HistoryItem {
	items, _ := SessionHistoryAt(sessionFile)
	return items
}

// SessionHistoryAt is SessionHistory and R, the newest record seq of the
// entries it read (0: no record). The transcript is read before the
// record, so an entry the record has after R was not read: its event
// goes after the read (docs/dun-acp.md "The incremental load", R3).
func SessionHistoryAt(sessionFile string) ([]HistoryItem, uint64) {
	st, err := openSessionStore(sessionFile)
	if err != nil {
		return nil, 0
	}
	plan := planFileOf(sessionFile)
	seqs, recv := st.withRecord(sessionFile) // recordhistory.go
	var r uint64
	for _, s := range seqs {
		r = max(r, s)
	}
	items, r := withReceived(historyItemsSeq(st.History(), newClientNames(plan), seqs), recv, seqs, r)
	return withBrief(systemBriefOf(sessionFile), attachEdits(withSpawns(items, agentSpawns(sessionFile)), st.edits())), r
}

// withSpawns names the child on each agent call that spawned one: the call
// has no id argument, so its number is the child sidecar's (agentRecord.CallID).
func withSpawns(items []HistoryItem, spawns map[string]int) []HistoryItem {
	if len(spawns) == 0 {
		return items
	}
	for i, it := range items {
		if it.Tool == "agent" && it.Agent == 0 && it.CallID != "" {
			items[i].Agent = spawns[it.CallID]
		}
	}
	return items
}

// clientNames gives each tool_call and its tool_result the client's name
// for the call (clientToolName): a result is named by its call's arguments.
type clientNames struct {
	plan   string
	byCall map[string]string
	// ask is askArgs: a bash call that is only `dunctl ask` is told to
	// clients as ask_user, as it was live (askClient), unless its result
	// says it asked no one (askRefused). From the call alone, so dund's
	// snapshot (SessionHistory, no harness) names it as the live event
	// did: before 2026-12-17 it said exec, a reloaded desk showed the
	// question's call as "bash: dunctl ask …" running, and its window
	// neither said no question was open nor offered Stop turn (Carl).
	// nil: none (a sub-agent's).
	ask func(tool, rawArgs string) (map[string]any, bool)
	// native are the tools that declare a title_for_user of their own
	// (titleforuser.go): theirs stays in the arguments. nil: none.
	native map[string]bool
}

// clientNames is newClientNames for this session's history.
func (h *Harness) clientNames(plan string) *clientNames {
	c := newClientNames(plan)
	c.native = h.show.nativeSet()
	return c
}

func newClientNames(plan string) *clientNames {
	return &clientNames{plan: plan, byCall: map[string]string{}, ask: askArgs}
}

func (c *clientNames) call(tool, id string, args map[string]any) string {
	n := clientToolName(tool, args, c.plan)
	if id != "" && n != tool {
		c.byCall[id] = n
	}
	return n
}

// result is a tool_result's name: its call's, else dun's name mapped as
// far as it can be without the arguments.
func (c *clientNames) result(tool, id string) string {
	if n, ok := c.byCall[id]; ok {
		delete(c.byCall, id)
		return n
	}
	return clientToolName(tool, nil, "")
}

func historyItems(entries []agent.Entry, names *clientNames) []HistoryItem {
	return historyItemsSeq(entries, names, nil)
}

// historyItemsSeq is historyItems, each item with its entry's record seq
// from seqs (by recordKey; nil: none).
func historyItemsSeq(entries []agent.Entry, names *clientNames, seqs map[string]uint64) []HistoryItem {
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].CreatedAt != entries[j].CreatedAt {
			return entries[i].CreatedAt < entries[j].CreatedAt
		}
		return entries[i].ID < entries[j].ID
	})
	out := make([]HistoryItem, 0, len(entries))
	byCall := map[string]int{}   // an agent call's id argument, for its result
	refused := map[string]bool{} // a lone dunctl ask that asked no one (askRefused)
	for _, e := range entries {
		if e.Kind == agent.KindToolResult && askRefused(e.Content) {
			refused[e.ToolCallID] = true
		}
	}
	from, seq := 0, uint64(0) // the items of the entry before, and its seq
	stamp := func() {
		for i := from; seq > 0 && i < len(out); i++ {
			out[i].RecordSeq = seq
		}
	}
	for _, e := range entries {
		stamp()
		from, seq = len(out), seqs[recordKey(e.ID, string(e.Kind), e.CreatedAt)]
		// The round's reasoning rides the entry it produced (agentkit stamps it
		// on the reply, or on the first call of a round with no prose). It goes
		// out as its own item just BEFORE that entry — where it happened — so a
		// client that does not know the kind skips it and loses nothing else.
		if r := strings.TrimSpace(e.Reasoning); r != "" {
			out = append(out, HistoryItem{Kind: "reasoning", Content: r})
		}
		switch e.Kind {
		case agent.KindUser:
			// Queued: typed while the agent worked (midreply.go).
			out = append(out, HistoryItem{Kind: "user", ID: e.ID, Queued: e.Tag == midTurnTag, Content: e.Content})
		case kindDelivered:
			out = append(out, HistoryItem{Kind: "user", ID: e.ID, Queued: true, Content: e.Content})
		case agent.KindAssistant:
			if strings.TrimSpace(e.Content) == "" {
				continue
			}
			out = append(out, HistoryItem{Kind: "assistant", ID: e.ID, Content: e.Content})
		case agent.KindToolCall:
			raw, show := e.Content, ""
			if !names.native[e.ToolName] {
				raw, show = splitShow(raw) // as withTitleForUser took it off the live call
			}
			var args map[string]any
			_ = json.Unmarshal([]byte(raw), &args)
			if names.ask != nil && !refused[e.ToolCallID] {
				if a, ok := names.ask(e.ToolName, raw); ok {
					names.byCall[e.ToolCallID] = "ask_user"
					out = append(out, HistoryItem{Kind: "tool_call", Tool: "ask_user", CallID: e.ToolCallID, Args: a})
					continue
				}
			}
			out = append(out, HistoryItem{Kind: "tool_call", Tool: names.call(e.ToolName, e.ToolCallID, args), CallID: e.ToolCallID, Args: args,
				Agent: agentArgID(e.ToolName, args), TitleForUser: show})
			if n := out[len(out)-1].Agent; n > 0 {
				byCall[e.ToolCallID] = n
			}
		case agent.KindToolResult:
			tool := names.result(e.ToolName, e.ToolCallID)
			content := e.Content
			if tool == "ask_user" {
				content = askAnswerShown(content) // the person's row: their answer, not the model's wording
			}
			out = append(out, HistoryItem{Kind: "tool_result", Tool: tool, CallID: e.ToolCallID, Content: withMediaLabels(content, e.Parts),
				IsError: ToolFailed(tool, e.Content), Agent: byCall[e.ToolCallID]})
		case agent.KindNotification:
			// The model's own turn-end check and empty-reply repair: not
			// news for the person, and never a transcript row. They go out
			// as meta_note items, which a client shows as a minor chip
			// that opens to the note; the model still reads them
			// (docs/decisions.md "The person's message ends the prompt").
			if modelsNote(e.Tag) {
				out = append(out, HistoryItem{Kind: "meta_note", Tag: e.Tag, Content: e.Content})
				continue
			}
			content := e.Content
			out = append(out, HistoryItem{Kind: "notification", Content: content, Agent: NoticeAgent(content), Tag: e.Tag})
		case kindCommand:
			out = append(out, HistoryItem{Kind: "command", Content: e.Content})
		}
	}
	stamp()
	return out
}

// Continue runs a turn with NO new user message — to process pending
// notifications (e.g. a background job's completion). This is the converge
// point: the notification (+ any queued messages) coalesce into one turn.
func (h *Harness) Continue(ctx context.Context) (agent.TurnResult, error) {
	ctx, end := h.interruptible(ctx)
	defer end()
	h.clearBudgetNotes()
	// The person's message typed mid-turn makes this their turn; anything
	// else is automatic (autoturn.go). Read before prepareTurn flushes it.
	origin := originAuto
	if h.untilTakeNext() { // a stop condition's run (until.go): the person set it
		origin = originUserSet
	}
	if t, ok := h.queuedPersonText(); ok {
		origin = originPerson
		h.appendTurnOutcome(t) // the previous turn's outcome, with this message as the reaction
		h.tdPerson(t)          // did it skip the questions (taskdriver.go)
	}
	// The person's message makes this their turn for the settle too: one
	// delivered here, or one typed during it and lifted into a tool result,
	// arms it as an Ask would (settle.go; i_1m6wcq3zqank88eyxjjnbp).
	person := origin == originPerson
	msgs := h.personMsgs.Load()
	st := h.settleBegin(person)
	// Publish anything a tool result did not already carry (and pair off any
	// interrupted tool call), so the turn below has it — and so several jobs
	// finishing at once become ONE turn.
	h.prepareTurn(ctx)
	if h.store.pending() == 0 {
		// Nothing new to react to. Running the model anyway appends an assistant
		// message directly after the previous one, which providers reject on the
		// following request. A duplicate wake is a no-op, not a turn.
		h.settleEnd(false, st, nil) // no turn ran: nothing to arm for
		return agent.TurnResult{}, nil
	}
	if origin == originPerson {
		h.netWaitCancel() // the person's message, typed mid-turn or by dun msg
	}
	h.turnBegin(origin)
	h.ledgerBegin()
	res, err := h.turnThenTriggers(ctx)
	h.settleEnd(person || h.personMsgs.Load() != msgs, st, err)
	res, err = h.finishInterrupt(ctx, res, err)
	h.untilTurnEnd(res, err)
	h.ledgerEnd(ctx, err)
	h.netWaitAfter(err)
	return res, err
}

// prepareTurn readies the store for a turn (or a retry of one).
//
// Two jobs, in this order because the first constrains the second:
//
//  1. Pair off any tool call that never got a result. A turn killed between
//     persisting a call and recording its result leaves the history structurally
//     invalid — providers deserialize historical tool_calls, and an
//     assistant(tool_calls) with no matching tool message is rejected before the
//     model is reached — so every later request fails identically. Healing it is
//     what makes "just send another message" actually resume the session.
//  2. Deliver everything buffered. When step 1 wrote a result, the buffer rides
//     INSIDE it, which is the whole point: the user's message and the recovery
//     from the dropped connection travel together, in one batch, costing no extra
//     turn. Otherwise the buffer is published as ordinary inbox arrivals.
//
// The caller calls it once as the turn begins, before the person's message
// (if any) is published. runTurn calls prepareAttempt before every attempt,
// so a message typed during a backoff wait joins the retry rather than
// queuing behind it.
func (h *Harness) prepareTurn(ctx context.Context) { h.prepare(ctx, true) }

// prepareAttempt is prepareTurn for an attempt of a turn already prepared:
// no asks or plan block (planTurnLine). The turn's block went in once, before
// the person's message. A second one after the message ended the prompt on a
// status block (Gemini 4, 2026-11-19: every round came back empty; see
// docs/decisions.md "The person's message ends the prompt").
func (h *Harness) prepareAttempt(ctx context.Context) { h.prepare(ctx, false) }

func (h *Harness) prepare(ctx context.Context, first bool) {
	// A hint from a cut in a PREVIOUS turn is stale by definition: it is written
	// in the present tense about the last response, and the last response is now
	// the one that recovered. See clearOverflowHints.
	h.clearOverflowHints()
	h.turnRounds.reset()   // the turn limit counts this turn's rounds (turnlimit.go)
	h.deadline.resetTurn() // the deadline's stop is per turn (deadline.go)
	h.mid.reset()          // no reply owed from a turn before (midreply.go)
	if first {
		h.near.reset() // a turn's near-copies are its own (nearloop.go)
	}
	// The end-of-turn checks are reset once per turn, not per attempt
	// (turnBegin, autoturn.go): a retried turn keeps its caps.
	h.dropTurnScoped()    // asides about the turn that ended (asidettl.go)
	h.settleResumeAside() // once, on the first user turn after a resume (settle.go)
	healed := h.healOrphanToolCalls(ctx) > 0
	// Asides ride whatever turn is about to run — including the one a user
	// message starts, which is where "the tool set changed" most often lands.
	// Healing already lifted them into the interrupted call's result.
	if first {
		h.planTurnLine() // before flushSilent: it rides this turn (plan.go)
	}
	// the plan file as the turn begins; a change that does not
	// validate (a job's) is put back, and the turn hears it.
	if note := h.planCheck(); note != "" {
		h.Aside(note)
	}
	h.writeHarnessInfo() // $DUN_HARNESS: the branch may have moved since
	// The asides before the inbox arrivals: a message of the person's that
	// was queued is then the last thing the model reads before its round.
	h.flushSilent()
	if !healed {
		h.flushQueued()
	}
}

// healOrphanToolCalls answers every persisted tool call that has no result with
// one that says a restart cut it off, and returns how many it wrote. A
// replayable call with its question pending is replayed before this runs
// (Harness.Replay), so it has its result by then.
//
// The result tells the model to try again, and to CHECK first when the call
// changes something: an interrupted exec or edit may well have taken effect. Anything buffered is lifted into the last result, so
// the model reads the interruption and the user's follow-up in the same breath.
func (h *Harness) healOrphanToolCalls(ctx context.Context) int {
	return h.healOrphans(ctx, restartedCall, false)
}

// restartedCall is the failed result of a call that was in flight when the
// engine stopped (a crash, a kill, a restart) and is not replayable
// (replay.go): agentkit answers every call while the engine runs, so an
// unanswered one is always a stop's.
func restartedCall(name string) string {
	return fmt.Sprintf(
		"ERROR: this %s call was cut off by a restart of dun's engine before its result was "+
			"recorded. Try it again; if it changes something, check first whether it already took effect.", name)
}

// healOrphans answers every unanswered call with result(name).
//
// Normally (silent false) the results are inbox arrivals and the buffer rides
// the last one. For an interrupt (silent true) they are neither: the cut turn
// is over, nothing in it is a reason to run another, and the buffer is what
// starts the next turn.
func (h *Harness) healOrphans(ctx context.Context, result func(name string) string, silent bool) int {
	entries, err := h.store.Context(ctx, "dun")
	if err != nil {
		return 0
	}
	answered := map[string]bool{}
	for _, e := range entries {
		if e.Kind == agent.KindToolResult && e.ToolCallID != "" {
			answered[e.ToolCallID] = true
		}
	}
	var orphans []agent.Entry
	for _, e := range entries {
		if e.Kind == agent.KindToolCall && e.ToolCallID != "" && !answered[e.ToolCallID] {
			orphans = append(orphans, e)
		}
	}
	for i, o := range orphans {
		name := o.ToolName
		if name == "" {
			name = "the tool"
		}
		content := result(name)
		e := agent.Entry{
			ID: uuid.New().String(), Kind: agent.KindToolResult,
			ToolCallID: o.ToolCallID, ToolName: o.ToolName,
			CreatedAt: time.Now().UnixNano(),
		}
		if silent {
			e.Content = content
			told := h.tellOrphanEnd(o, content)
			h.store.appendSilent(e)
			told()
			continue
		}
		if i == len(orphans)-1 {
			content = h.liftQueued(o.ToolCallID, content)
		}
		e.Content = content
		told := h.tellOrphanEnd(o, content)
		h.store.publish(e)
		told()
	}
	return len(orphans)
}

// tellOrphanEnd tells the clients that call o, answered by a heal with
// result, has ended. A client saw it start in the engine that ran it; the
// engine that heals it never dispatched it, so before 2026-12-18 no end
// came, and the desk showed the call running for good: an ask_user
// ("Asking approval to merge …") whose window said no question was open,
// after a restart that did not ask it again (Carl). As the clients were
// told it: a lone dunctl ask is ask_user (askClient). Called before the
// result's write, which takes the end's notes (recorded.go); the func it
// returns calls OnToolEnd, after the write.
func (h *Harness) tellOrphanEnd(o agent.Entry, result string) func() {
	end := h.cfg.OnToolEnd
	if end == nil && h.cfg.OnRecorded == nil {
		return func() {}
	}
	raw, _ := splitShow(o.Content)
	var args map[string]any
	_ = json.Unmarshal([]byte(raw), &args)
	tool := clientToolName(o.ToolName, args, h.planPath())
	if _, ok := askArgs(o.ToolName, raw); ok {
		tool = "ask_user"
	}
	te := ToolEnd{CallID: o.ToolCallID, Tool: tool, Result: result, IsError: true}
	if h.cfg.OnRecorded != nil {
		h.noteEnd(te)
	}
	return func() {
		if end != nil {
			end(te)
		}
	}
}
