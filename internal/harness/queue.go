package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/mcpmgr"

	"github.com/iodesystems/dun/internal/plansvc"
)

// queuedKind is what a buffered item IS, which decides how much it is worth.
//
// The distinction that matters is the last one: a notification or a user
// message is news the model has to act on, so if nothing else picks it up the
// driver runs a turn for it. An aside is context the model needs the next time
// it thinks — not a reason to think. Publishing an aside as an inbox arrival
// would spend a whole turn (and, for a tool-set change, a turn whose only
// content is "ok") on something that costs nothing to carry.
type queuedKind int

const (
	queuedNotification queuedKind = iota // a background job finished
	queuedUser                           // the user typed while the agent worked
	queuedAside                          // context worth knowing, never worth a turn
	queuedNotice                         // dun's notices, in their envelope (inbox.go): one that needs action
	queuedNoticeQuiet                    // the same, none needing action: rides a turn, starts none

	// queuedKindCount is a sentinel — keep it last. It exists so a test can
	// walk every kind and assert it has a queuedPolicies entry, since the
	// fallback for a missing one is silent by design.
	queuedKindCount
)

// queued is something buffered to reach the model at the cheapest moment: a
// background job's completion, a message the user typed while the agent was
// already working, or an aside about the session itself.
type queued struct {
	kind queuedKind
	text string
	// id is a person's message's id (queuedUser): the user event's, and the
	// entry's it becomes (delivery.go).
	id string
	// The rest is set only through AsideWith (asidettl.go): a key a newer
	// version replaces, when an undelivered aside becomes a notification
	// (escalateAt), and whether it is dropped when the next turn starts.
	key        string
	escalateAt time.Time
	turnScoped bool
	// onEscalate runs once when the aside becomes a notification.
	onEscalate func()
	// tag marks the history entry it becomes, so it can be dropped later
	// (settle.go).
	tag string
	// person: a person wrote it though it is not queuedUser (a `dun msg`
	// from a shell): the turn it starts is theirs (autoturn.go).
	person bool
	// afterCall: it frees no wait (userWaiting): the tool call in flight
	// ends on its own, and it follows that call's result (UserInput.AfterCall).
	afterCall bool
	// child is the sub-agent whose run's end this notice reports (0: not
	// one): agents.notice_chars bounds them per turn (foldChildNotices).
	child int
	// conv is the conversation that spawned child ("" for other news):
	// a report queued before a /clear still belongs to that conversation
	// when the drain after the clear would otherwise lift it into the
	// successor (drain diverts it, clearwork.go).
	conv string
}

// queuedPolicy is everything the drains need to know about a kind.
//
// A table rather than a switch per drain: this mapping used to live in four
// places (a prefix switch, an Entry-kind mapping, and two partition predicates
// that each spelled out `== queuedAside`), so adding a kind meant finding all
// four. Missing the partition is the dangerous one — the new kind silently
// starts costing a turn, or silently stops being delivered, and nothing errors.
type queuedPolicy struct {
	// prefix labels the item where it is lifted into a tool result, so the
	// model can tell the user talking from the machinery reporting.
	prefix string
	// enveloped: the text starts with the prefix already, dun's envelope
	// ("[dun] …", inbox.go), so it reads the same lifted as flushed; the
	// lift does not write the prefix again.
	enveloped bool
	// entryKind is how it is persisted once it reaches the conversation.
	entryKind agent.EntryKind
	// causesTurn is whether news of this kind is worth WAKING the model for.
	// False means it may only ride a turn that is already happening — see the
	// aside rationale on queuedKind. This field IS the flush partition; the
	// drains derive their predicates from it rather than naming kinds.
	causesTurn bool
}

var queuedPolicies = map[queuedKind]queuedPolicy{
	queuedNotification: {prefix: "[background] ", entryKind: agent.KindNotification, causesTurn: true},
	queuedUser:         {prefix: "[user] ", entryKind: agent.KindUser, causesTurn: true},
	queuedAside:        {prefix: "[session] ", entryKind: agent.KindNotification, causesTurn: false},
	// dun's notices: a plan's, a peer's message, dund's word on the service
	// (inbox.go). The text is the envelope ("[dun] …"), its prefix: it
	// reads the same lifted, flushed and carried silently, never as the
	// person's.
	queuedNotice:      {prefix: plansvc.NoticeMark, enveloped: true, entryKind: agent.KindNotification, causesTurn: true},
	queuedNoticeQuiet: {prefix: plansvc.NoticeMark, enveloped: true, entryKind: agent.KindNotification, causesTurn: false},
}

// policy returns the kind's entry in the table. An unregistered kind falls back
// to the notification policy — the failure leans toward DELIVERING news at the
// cost of a turn, because losing it outright is the worse of the two.
func (q queued) policy() queuedPolicy {
	if p, ok := queuedPolicies[q.kind]; ok {
		return p
	}
	return queuedPolicies[queuedNotification]
}

// Notify hands the model a proactive notification (a finished background job).
//
// The note is buffered rather than published straight into the inbox, because
// WHEN it reaches the model decides how much it costs:
//
//   - If a tool call is in flight, the note rides back inside that tool's
//     result (see liftNotes). The model is already waiting on that result, so
//     the news costs no extra turn and cannot land as a stray assistant message.
//   - Otherwise flushNotes publishes whatever is left when the turn ends, as
//     one inbox arrival per note, and wakes the driver ONCE for all of them.
//
// OnNotify still fires immediately so a UI shows the job finishing in real time.
func (h *Harness) Notify(text string) {
	kind := queuedNotification
	if h.stopQuiet.Load() > 0 { // Stop all's own ends start no turn (stopall.go)
		kind = queuedAside
	}
	h.noteMu.Lock()
	h.queue = append(h.queue, queued{kind: kind, text: text})
	h.noteMu.Unlock()
	if cb := h.store.notifyCallback(); cb != nil {
		cb(text)
	}
}

// Say hands the model a user message that arrived while it was already working.
//
// Same machinery as Notify, and for the same reason: the cheapest place for news
// is inside a tool result the model is already going to read. A message typed
// mid-turn therefore reaches it WITHIN the running turn — no extra round-trip, no
// waiting for the agent to finish, and no assistant message stacked on another.
//
// The buffer is a slice, so this composes without limit: tool call + message +
// message + tool call delivers both messages on the next result, and anything
// typed after that rides the one after. Nothing is dropped — whatever the turn
// does not pick up is published by flushQueued when it ends.
//
// A tool call blocked in a wait (exec's grace, agent wait:true) would hold the
// message for as long as it waits — an hour, for exec timeout:3600. So Say
// also releases those waits: see userWaiting.
func (h *Harness) Say(text string) { h.SayAs(NewMessageID(), text) }

// SayAs is Say for a message whose id the caller gave out already (the user
// event's): delivered and withdrawn name it.
func (h *Harness) SayAs(id, text string) { h.sayAs(id, text, false) }

// sayAs is SayAs; afterCall frees no wait (UserInput.AfterCall).
func (h *Harness) sayAs(id, text string, afterCall bool) {
	if PersonText(text) {
		h.settleCancel() // the user answered: no settle (settle.go)
		h.personMsgs.Add(1)
	}
	h.noteMu.Lock()
	h.queue = append(h.queue, queued{kind: queuedUser, text: text, id: id, afterCall: afterCall})
	if h.userWaitCh != nil && !afterCall {
		close(h.userWaitCh)
		h.userWaitCh = nil
	}
	h.noteMu.Unlock()
}

// closedCh is a channel that is always ready.
var closedCh = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

// userWaiting is ready once the user has a message waiting for the model, or
// a notice that needs action is in the inbox (inbox.go; any notice frees a
// wait already started). A
// tool that blocks adds it to its select and, when it fires, returns what it
// has, so the message rides that result (liftQueued) instead of waiting out
// the tool.
//
// Ready at once if a message is ALREADY queued: one typed while the model was
// still writing the call must not wait for it either. Checked and fetched under
// the same lock Say closes it under, so no message falls between the two.
func (h *Harness) userWaiting() <-chan struct{} {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	for _, q := range h.queue {
		if (q.kind == queuedUser || q.kind == queuedNotice) && !q.afterCall {
			return closedCh
		}
	}
	if h.userWaitCh == nil {
		h.userWaitCh = make(chan struct{})
	}
	return h.userWaitCh
}

// Aside hands the model context about the session itself — today, that the tool
// set changed under it (/rag on, /lsp off).
//
// It rides the same buffer as Notify and Say, and differs in exactly one way:
// it will never CAUSE a turn. The three ways it can reach the model, cheapest
// first:
//
//   - lifted into a tool result the model is already reading (liftQueued),
//   - published just before the next turn that was going to run anyway
//     (flushSilent, from prepareTurn) — including the turn a user message
//     starts, which is the "join with the user message" case,
//   - otherwise it waits. Indefinitely, and that is correct: a tool set the
//     model never gets to use costs nothing to leave unsaid.
//
// Why not just let the tool schemas speak for themselves? They do travel in
// every request, so the model CAN see the new set — but not that it changed
// mid-conversation, and a model that reasoned two turns ago about not having
// search will keep acting on that. The aside is the delta, not the schemas.
func (h *Harness) Aside(text string) { h.AsideWith(text, AsideOpts{}) }

// ForceToolCall queues a tool call to be injected into the next LLM response's
// tool_calls before they are persisted or dispatched. The call appears as if
// the model made it: it is persisted as assistant(tool_calls) → tool(result),
// and the Turn loop dispatches it normally.
//
// This is the mechanism for host-initiated actions that must look like the
// model's own decisions — a forced call makes
// the exchange a proper tool call/result pair, not a disembodied
// Aside notification.
func (h *Harness) ForceToolCall(tc llm.ToolCall) {
	h.noteMu.Lock()
	h.forcedToolCalls = append(h.forcedToolCalls, tc)
	h.noteMu.Unlock()
}

// mergeForcedToolCalls is the OnToolCalls callback installed on the Session.
// It drains any host-queued tool calls (from ForceToolCall) and prepends them
// to the model's own tool calls, so the Turn loop persists and dispatches all
// of them as if the model had generated them.
func (h *Harness) mergeForcedToolCalls(tcs []llm.ToolCall) []llm.ToolCall {
	h.settle.tools.Add(int64(len(tcs))) // the turn used tools (settle.go)
	h.midRound(len(tcs))                // a reply owed to the person (midreply.go)
	h.tdRound(len(tcs))                 // the task-driver nudges (taskdriver.go)
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	if len(h.forcedToolCalls) == 0 {
		return tcs
	}
	h.forcedCallsTotal += len(h.forcedToolCalls)
	merged := make([]llm.ToolCall, 0, len(h.forcedToolCalls)+len(tcs))
	merged = append(merged, h.forcedToolCalls...)
	merged = append(merged, tcs...)
	h.forcedToolCalls = nil
	return merged
}

// liftQueued drains the buffer into a tool result, so news that arrived mid-turn
// is reported inside the result the model is already reading. Returns result
// unchanged when nothing is buffered.
func (h *Harness) liftQueued(result string) string {
	// Not into a turn the user interrupted: the buffer is what starts the next
	// turn (see interruptState.interrupting).
	if h.interrupting.Load() {
		return result
	}
	// Everything, regardless of policy: a result is already on its way to the
	// model, so even an aside rides it for free.
	items := h.foldChildNotices(h.drain(func(queued) bool { return true }))
	if len(items) == 0 {
		return result
	}
	// Track notifications that were smuggled into this tool result.
	h.noteMu.Lock()
	h.stashLiftedLocked(items) // recorded after the result (deliverLifted)
	for _, q := range items {
		if q.kind == queuedNotification {
			h.notificationsLifted++
		}
	}
	h.noteMu.Unlock()
	var b strings.Builder
	// Trailing newlines on the tool's own output would compound with the separator
	// below into a run of blank lines.
	b.WriteString(strings.TrimRight(result, "\n"))
	for _, q := range items {
		// Not the person's words: once the result is stored they become a
		// user message after it (deliverLifted, midreply.go).
		if q.kind == queuedUser {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		if p := q.policy(); !p.enveloped {
			b.WriteString(p.prefix)
		}
		b.WriteString(q.text)
	}
	return b.String()
}

// drain removes every buffered item matching pred and returns it, leaving the
// rest for a later delivery. One partition under one lock, so an item is never
// taken by two drains nor missed by both.
func (h *Harness) drain(pred func(queued) bool) []queued {
	current := h.ConversationID()
	h.noteMu.Lock()
	var taken, keep, stale []queued
	for _, q := range h.queue {
		if q.child != 0 && q.conv != "" && q.conv != current {
			stale = append(stale, q)
			continue
		}
		if pred(q) {
			taken = append(taken, q)
		} else {
			keep = append(keep, q)
		}
	}
	h.queue = keep
	h.noteMu.Unlock()
	for _, q := range stale {
		h.holdChildReport(q.conv, q.child, q.text)
	}
	return taken
}

// flushQueued publishes whatever the turn did not pick up, as real inbox
// arrivals — user messages as user turns, notifications as notifications.
// Returns how many were flushed so the caller can decide whether a follow-up turn
// is worth running.
//
// Takes exactly the kinds whose policy says causesTurn, because publishing as an
// inbox arrival is what makes a driver run a turn. The rest stay buffered until
// a turn happens for some other reason (flushSilent) or a tool result carries
// them.
func (h *Harness) flushQueued() int {
	items := h.foldChildNotices(h.drain(func(q queued) bool { return q.policy().causesTurn }))
	var ids []string
	for _, q := range items {
		id := q.id
		if id == "" {
			id = uuid.New().String()
		} else {
			ids = append(ids, id)
		}
		h.store.publish(agent.Entry{
			ID: id, Kind: q.policy().entryKind,
			Tag: q.tag, Content: q.text, CreatedAt: time.Now().UnixNano(),
		})
	}
	// The person's messages are the turn's input now: read by the model.
	h.delivered(Delivery{IDs: ids})
	return len(items)
}

// HoldPending is flushQueued for an engine dund told to hold its own wakes
// (proto.UpgradeHold, USER 2026-11-17): the news that would start a turn is
// written into the conversation now — persisted, so a restart keeps it —
// and no turn runs for it. The next turn reads it: dund's wake after the
// restart, or the one that runs when the hold ends. Returns how many items.
func (h *Harness) HoldPending() int { return h.flushQueued() }

// flushSilent appends the buffered items that must never CAUSE a turn to the
// conversation, without marking them inbox arrivals, immediately before a turn
// about to run for some other reason. The model reads them in that turn's
// context; nothing schedules a turn on their account (that is the whole point —
// see Aside, today the only such kind).
//
// The exact complement of flushQueued's partition, by construction: both read
// causesTurn off the same table.
func (h *Harness) flushSilent() int {
	items := h.drain(func(q queued) bool { return !q.policy().causesTurn })
	for _, q := range items {
		content := q.text
		if q.tag != "" { // rendered "[<tag>] …" (AsideOpts.Tag)
			content = strings.TrimPrefix(content, "["+q.tag+"] ")
		}
		h.store.appendSilent(agent.Entry{
			ID: uuid.New().String(), Kind: q.policy().entryKind,
			Tag: q.tag, Content: content, CreatedAt: time.Now().UnixNano(),
		})
	}
	return len(items)
}

// Pending reports whether a Continue turn has anything new to process —
// unclaimed inbox arrivals, buffered messages, or forced tool calls.
// Asides do not count: they are carried by a turn, never a reason to run one.
func (h *Harness) Pending() int {
	h.noteMu.Lock()
	buffered := 0
	for _, q := range h.queue {
		if q.policy().causesTurn {
			buffered++
		}
	}
	forced := len(h.forcedToolCalls)
	h.noteMu.Unlock()
	return h.store.pending() + buffered + forced
}

// Unqueue takes back the person's messages the running turn has not taken
// yet and returns them, oldest first (USER 2026-10-27: up with queued
// messages loads them back into the composer, merged, to fix: "enter oops
// fix"). One the turn already took stays where it is.
func (h *Harness) Unqueue() []QueuedMsg {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	var out []QueuedMsg
	kept := h.queue[:0]
	for _, q := range h.queue {
		if q.kind == queuedUser {
			out = append(out, QueuedMsg{ID: q.id, Text: q.text})
			continue
		}
		kept = append(kept, q)
	}
	h.queue = kept
	return out
}

// QueuedUser is the person's messages waiting for the model, oldest first:
// turn_state's queue.
func (h *Harness) QueuedUser() []QueuedMsg {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	var out []QueuedMsg
	for _, q := range h.queue {
		if q.kind == queuedUser {
			out = append(out, QueuedMsg{ID: q.id, Text: q.text})
		}
	}
	return out
}

// Queued reports how many buffered messages are waiting to reach the model, so a
// UI can say "1 queued" rather than leaving the user wondering whether what they
// typed went anywhere.
func (h *Harness) Queued() int {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	n := 0
	for _, q := range h.queue {
		if q.policy().causesTurn { // an aside: the user did not type it; do not count it
			n++
		}
	}
	return n
}

// Wake fires when a background job finishes, so the driver runs a Continue turn.
func (h *Harness) Wake() <-chan struct{} { return h.wake }

// BackgroundRunning is how many background jobs are still in flight.
func (h *Harness) BackgroundRunning() int {
	h.bgMu.Lock()
	defer h.bgMu.Unlock()
	return h.bgRun
}

// noteServerNotification lifts an unsolicited MCP notification into the
// conversation.
//
// Notify, not a log line: the whole point is that the MODEL learns of it. A
// merge conflict appearing under a running agent is the motivating case —
// from that moment every symbol in the file may combine both sides and an
// edit can corrupt the merge, and the agent would otherwise find out only if
// it happened to ask again.
//
// Runs on the MCP client's read goroutine, so it hands off and returns:
// Notify appends to a queue under a mutex and never blocks on a turn.
//
// Only notifications/message is lifted. The other MCP notification methods
// are protocol bookkeeping (tool/resource list changes, progress) that the
// manager already acts on or that mean nothing to a conversation, and
// forwarding them would train the model to skim what it sees here.
func (h *Harness) noteServerNotification(n mcpmgr.Notification) {
	// a server's tools changed; mcpx lists them again (mcpctl.go).
	if n.Method == toolsListChanged {
		h.control.listChanged.kick(n.ServerID, func() { h.mCPListChanged(n.ServerID) })
		return
	}
	if n.Method != "notifications/message" {
		return
	}
	// An index report is the server's state, not news for the model: dun
	// acts on it and says what it did (indexstate.go).
	if in, ok := parseIndexNote(n.Params); ok {
		h.noteIndex(n.ServerID, in)
		return
	}
	// So is an install-hint report: kept, and said once, quietly.
	if rep, ok := parseSetupNote(n.Params); ok {
		if line := h.noteSetup(n.ServerID, rep); line != "" && h.cfg.OnServerSetup != nil {
			h.cfg.OnServerSetup(n.ServerID, line)
		}
		return
	}
	// A server's daemon upgrading, upgraded or failing (poly-lsp-mcp/daemon)
	// is for the person, one quiet line, not the model: it changes nothing
	// the model can act on.
	if msg, ok := parseDaemonNote(n.Params); ok {
		if h.cfg.OnServerSetup != nil {
			h.cfg.OnServerSetup(n.ServerID, msg)
		}
		return
	}
	text := strings.TrimSpace(n.Text())
	if text == "" {
		return
	}
	// A notice that is JSON is a server's state for a program to read
	// not news:
	// it goes to the server's activity log, which /mcp shows, not into the
	// conversation (USER 2026-10-27: spurious, keep it available, off by
	// default).
	if (strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[")) && json.Valid([]byte(text)) {
		h.noteServer(n.ServerID, "notice: %s", oneLine(text, 400))
		return
	}
	// Name the server. Several are usually running, and "a merge conflict
	// appeared" is a different fact depending on which workspace said it.
	h.Notify(fmt.Sprintf("[%s] %s", n.ServerID, text))
	h.wakeForServer(n.ServerID)
}

// withLiftedQueue appends anything buffered during a tool call to that tool's
// result — a background job that finished, a message the user typed. The model is
// already reading the result, so the news costs no extra turn and, critically, no
// assistant message is appended after another assistant message.
func withLiftedQueue(inner agent.ToolDispatcher, h *Harness) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		out, err := inner(ctx, tc)
		if err != nil || byHand(ctx) { // a notice is the model's (byhand.go)
			return out, err
		}
		out.Text = h.liftQueued(out.Text)
		return out, nil
	}
}

// foldChildNotices bounds the sub-agent report notices a parent turn reads
// to agents.notice_chars (agentlimits.go; 0: no bound): in order, each that
// fits is kept (the turn's first always is), and the rest become one line
// where the first of them was, "K more sub-agents finished: …". Their
// reports stay where they are (the step's result file, dunctl agent ls,
// agent({id})). The count is the turn's (prepare resets it).
func (h *Harness) foldChildNotices(items []queued) []queued {
	budget := h.noticeChars()
	if budget <= 0 {
		return items
	}
	var out []queued
	var folded []int
	at := -1
	h.noteMu.Lock()
	for _, q := range items {
		if q.child == 0 {
			out = append(out, q)
			continue
		}
		if h.childNoticeUsed == 0 || h.childNoticeUsed+len(q.text) <= budget {
			h.childNoticeUsed += len(q.text)
			out = append(out, q)
			continue
		}
		if at < 0 {
			at = len(out)
			out = append(out, queued{kind: queuedNotification})
		}
		folded = append(folded, q.child)
	}
	h.noteMu.Unlock()
	if at >= 0 {
		out[at].text = h.foldLine(folded)
		h.fired(nudgeAgents)
	}
	return out
}

// foldLine is the line folded notices become.
func (h *Harness) foldLine(nums []int) string {
	ids := make([]string, len(nums))
	for i, n := range nums {
		ids[i] = "#" + strconv.Itoa(n)
	}
	return fmt.Sprintf("%d more sub-agents finished: dunctl agent ls (children %s; each report is its step's result file)",
		len(nums), strings.Join(ids, ", "))
}
