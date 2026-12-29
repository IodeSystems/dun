package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/internal/bgwork"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/heartbeat"
	"github.com/iodesystems/dun/internal/sandbox"
	"github.com/iodesystems/dun/internal/textfmt"
)

// Sub-agents — spending someone else's context.
//
// A sub-agent is a second Harness. The Store and the Shaper hang off a Session,
// so context isolation forces the split there: nothing short of a whole harness
// gives a child its own window.
//
// The purpose is context OFFLOADING first and parallelism second. A child does
// the expensive thing — fetch a page, read a 30k-line log — and returns two
// sentences; the tokens that produced them die with it. Every default here is
// therefore the cheap side: a child inherits its parent's worktree and MCP
// manager (no second index, no second server), runs on a configured child model,
// and gets no ask_user.
//
// Role picks the tool set (see rebuildTools), and THAT is the enforcement, not a
// convenience: a child never receives `agent`, so depth-1 holds with no counter
// to get wrong; a child never receives `ask_user`, so it structurally cannot
// reach the human; a root never receives `tell_parent`, so it is absent rather
// than a tool that errors when called.
//
// The transport is in-process for a reason that is not stylistic: agentkit's
// mcpmgr is request/response only — CallTool and nothing else, no server→client
// push — so an out-of-process agents server could not notify the parent at all.
// In-process makes tell_parent a direct Notify onto the lift path that already
// exists.

// agentState is what a child IS, as both the model and the human see it.
type agentState string

const (
	agentRunning agentState = "running"
	agentIdle    agentState = "idle" // answered and waiting; NOT gone
	// agentStopped is a child of a RESUMED session: its transcript survived,
	// its process did not. Distinguished from idle because a model that spawned
	// an agent last session must not assume it is still working.
	agentStopped   agentState = "stopped"
	agentDismissed agentState = "dismissed"
)

// subAgent is one child: its harness, what it is doing, and what it has cost.
type subAgent struct {
	num      int
	prompt   string
	model    string
	provider string         // "" is the parent session's
	tier     string         // the tier that picked its model (tiers.go); "" none did
	note     string         // why it is not on the model or tier asked for ("" it is); said once, in the spawn result
	effort   string         // "" is the saved /effort level
	data     llm.DataPolicy // its data policy (datapolicy.go): its parent's or stricter
	// effective is the level its requests send (its effort, or the saved
	// level it inherits, clamped to its model; roles.go), for the strip and
	// dun ps; why says why it is not the level asked for.
	effective, effortWhy string
	parent               *Harness
	iso                  isolation // where it works, when not in its parent's tree (subisolation.go)
	conv                 string    // the conversation that spawned it; its report goes there, not to a successor (clearwork.go)
	callID               string    // the parent's agent call that spawned it, "" for one from before (agentRecord); under mu
	// reply is its last run's whole final message (its report). Under mu.
	reply string
	// askedAt is when it last ran dunctl ask (ls.go: waiting-on-ask
	// while that is in its current run). Under mu.
	askedAt time.Time
	// track is its reads, writes and usage for its step's record
	// (conduct.go).
	track track
	// jobs is its background jobs as its harness last said them (hook),
	// each with Agent and Step set, for the parent's AgentJobs. Its own
	// lock: the child's job events come from under locks of the child's.
	jobsMu sync.Mutex
	jobs   []JobInfo

	mu sync.Mutex
	h  *Harness // nil for a stopped child until it is resumed
	// cleared: its row was cleared from the UI list (ClearDoneAgents). It is
	// still in Harness.agents, so the agent tool reaches it by id and resume
	// works; Agents() hides it only while it is stopped or dismissed.
	cleared bool
	// state/status/final are what the child says about itself. status
	// OVERWRITES (it is a state, not a log); final is its answer.
	state  agentState
	status string
	final  string
	// account is what the child published on its plan nodes (plan_close done
	// with the account, or dropped with why). It is the answer: it wins over
	// final and over the prose a turn ends with.
	account string
	// started/ended bound THIS run, not the child's life. A child that is told
	// something new starts a new run, and the report has to be about that one —
	// see startRunLocked.
	started time.Time
	ended   time.Time
	tokens  int
	// cost is the child's accumulated reported cost, in currency (the
	// first currency its rounds reported; rounds in another currency do
	// not join it), and context its last round's prompt tokens. The
	// root's noteRound accumulates both from the rounds it sees, by
	// trace id. Under mu.
	cost     float64
	currency string
	context  int
	cancel   context.CancelFunc
	done     chan struct{} // closed when the current run settles
	restore  string        // transcript path, for a stopped child
	// hb is the "still there" reminder (internal/heartbeat), debounced by anything
	// this child says — which is why every notification goes through s.notify.
	hb *heartbeat.Beat
	// escalations counts the heartbeats that woke the parent (capped at
	// maxHeartbeatEscalations, asidettl.go).
	escalations atomic.Int32
	// lastActivity is the last time the child showed any sign of life inside
	// its harness: a tool call, a chat round completing, or a transcript entry.
	// This is the cheap signal that distinguishes "working" from "wedged" —
	// a child blocked in Go (compaction that never returns, a channel read
	// with no writer) will stop updating this while remaining agentRunning.
	lastActivity time.Time
	// lastTool is its last tool call in a few words ("bash: go test ./x"),
	// for the quiet reminder (heartbeat); lastToolAt when it was made.
	lastTool   string
	lastToolAt time.Time
	// closed: the parent is shutting down. A run cut by that is not the
	// child's state, so nothing more is saved (saveState).
	closed bool
	// runs are its run goroutines (a spawn's, a tell's), to their last
	// write of its transcript: closeAgents waits for them. done closes
	// at the run's settle, which a quit (its budget) can make before the
	// cut turn's last entries are written.
	runs bgwork.Group
	// stopWhy is how its last run ended (StopDone, StopStopped, …; childid.go),
	// "" while it runs: kept in its sidecar. Under mu.
	stopWhy string

	// jobWait is when the run began waiting on its background jobs with no
	// turn running (waiting-job); zero when it is not. jobsLeft is the hung
	// jobs the last run settled with, for its report (childmon.go).
	jobWait  time.Time
	jobsLeft string

	// tellWaits, when set (tests only), is called as a tell begins to wait
	// for the run's settle (tellInput): the moment a test settles it.
	tellWaits func()

	// A person reading this child's conversation (AgentWatch): its entries
	// are forwarded while watchers > 0, from after watchFrom (the store seq
	// the history they were sent is current to). watchMu orders the history
	// before the entries.
	watchMu   sync.Mutex
	watchers  int
	watchFrom uint64
	// watchNames names the forwarded entries' calls (clientNames): a
	// result's name is its call's, sent before it.
	watchNames *clientNames
}

// notify is every word this child says to its parent, and the ONE place the
// reminder's debounce is reset. Hooked here rather than at each call site so a
// new kind of report cannot forget to count as a sign of life. The reminder
// itself deliberately does not go through here.
func (s *subAgent) notify(text string) {
	if s.hb != nil {
		s.hb.Spoke()
	}
	s.parent.notifyAndWake(text)
}

func (s *subAgent) stop() {
	s.mu.Lock()
	c := s.cancel
	s.mu.Unlock()
	if c != nil {
		c()
	}
}

// startRunLocked is the ONE place a run's clock starts. Caller holds mu.
//
// It exists because tell() used to restart a child without clearing `ended`,
// and snapshot measures to `ended` whenever it is set — so every later report
// gave the duration of the child's FIRST task. Measured live: three polls
// minutes apart all answered "RUNNING after 2m1s".
func (s *subAgent) startRunLocked() {
	if s.h != nil {
		// From now a tell is queued for the run (turngate.go), as a message
		// is for the session's running turn.
		s.h.Gate().Begin()
	}
	s.state = agentRunning
	s.stopWhy = ""
	s.started, s.ended = time.Now(), time.Time{}
	s.lastActivity = time.Now()
	s.done = make(chan struct{})
}

// noteActivity records that the child showed a sign of life inside its harness.
// Called from OnToolCall and noteUsage callbacks so the heartbeat can distinguish
// "working" from "wedged" — a child blocked in Go stops updating this.
func (s *subAgent) noteActivity() {
	s.mu.Lock()
	s.lastActivity = time.Now()
	s.mu.Unlock()
}

// settle ends the current run.
func (s *subAgent) settle(state agentState) { s.settleThen(state, nil) }

// settleReporting ends the run and reports it to the parent BEFORE a waiter
// is released: closed first, a waiter (jobs wait, a test) could look for the
// report before it was queued (flaky 1 in 10–20; the same order as the bg
// job's doneCh, 2755d6f).
func (s *subAgent) settleReporting(state agentState) {
	s.settleThen(state, func() {
		if s.hb != nil {
			s.hb.Spoke()
		}
		s.parent.notifyChildEnded(s.num, s.report())
	})
}

func (s *subAgent) settleThen(state agentState, before func()) {
	s.mu.Lock()
	s.state = state
	if s.ended.IsZero() {
		s.ended = time.Now()
	}
	switch {
	case s.stopWhy != "": // set by who stopped it (quit, budgetCheck)
	case state == agentDismissed:
		s.stopWhy = StopStopped
	case state == agentIdle && strings.HasPrefix(s.final, "FAILED"):
		s.stopWhy = StopFailed
	case state == agentIdle:
		s.stopWhy = StopDone
	}
	closed, final := s.closed, s.final
	s.mu.Unlock()
	if !closed && s.parent != nil { // the turn ledger (ledger.go)
		outcome := "done"
		switch {
		case state == agentDismissed:
			outcome = "dismissed"
		case strings.HasPrefix(final, "FAILED"):
			outcome = "failed"
		}
		s.parent.ledgerAgent(s.num, headLine(s.prompt, 80), "finished", outcome)
	}
	// Saved before the run is over to a waiter: one that resumes the
	// session right after reads the state this run ended in.
	s.saveState()
	if before != nil {
		before()
	}
	s.mu.Lock()
	if s.done != nil {
		select {
		case <-s.done:
		default:
			close(s.done)
		}
	}
	s.mu.Unlock()
	s.parent.agentsChanged()
}

func (s *subAgent) waitCh() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return s.done
}

// answerLocked is the answer the parent reads: the plan accounts when there
// are any, else final. Callers hold mu.
func (s *subAgent) answerLocked() string {
	if s.account != "" {
		return s.account
	}
	return s.final
}

func (s *subAgent) setFinal(msg string) {
	s.mu.Lock()
	s.final = msg
	s.mu.Unlock()
	s.parent.agentsChanged()
}

// snapshot reads the child's whole state under one lock. `since` is the
// duration of THIS run: to `ended` when it has one, to now while it runs.
func (s *subAgent) snapshot() (state agentState, status, final string, since time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started.IsZero() {
		return s.state, s.status, s.answerLocked(), 0
	}
	if !s.ended.IsZero() {
		return s.state, s.status, s.answerLocked(), s.ended.Sub(s.started)
	}
	return s.state, s.status, s.answerLocked(), time.Since(s.started)
}

// line is the child as one row in a list.
func (s *subAgent) line() string {
	state, status, _, since := s.snapshot()
	out := fmt.Sprintf("#%d %s", s.num, state)
	if since > 0 {
		out += " for " + roundDur(since).String()
	}
	if n := s.spent(); n > 0 {
		out += " · " + tokenCount(n)
	}
	if c := s.ctxLine(); c != "" {
		out += " · " + c
	}
	if status != "" {
		out += " — " + status
	}
	return out
}

// ctxLine is how full the child's context is: the last prompt it built,
// against its window ("ctx 12.3k of 131.1k tokens"), so the parent can tell a
// child near its limit (USER 2026-10-28: "when it's an agent, we give ctx
// length info"). "" before its first request.
func (s *subAgent) ctxLine() string {
	s.mu.Lock()
	h := s.h
	s.mu.Unlock()
	if h == nil {
		return ""
	}
	used, win := h.meter.LastPromptTokens(), h.windowTokens()
	if used <= 0 {
		return ""
	}
	if win <= 0 {
		return "ctx " + tokenCount(used)
	}
	return fmt.Sprintf("ctx %s of %s (%d%%)", strings.TrimSuffix(tokenCount(used), " tokens"), tokenCount(win), 100*used/win)
}

// report is what the parent's model reads when a child goes idle, and what
// agent({id:N}) answers with. It leads with the ANSWER, because that is the
// only reason the child was spawned.
func (s *subAgent) report() string {
	state, status, final, since := s.snapshot()
	var b strings.Builder
	fmt.Fprintf(&b, "agent #%d is %s after %s (%s)", s.num, state, roundDur(since), tokenCount(s.spent()))
	if w := s.where(); w != "" {
		fmt.Fprintf(&b, " on %s", w)
	}
	if c := s.ctxLine(); c != "" {
		b.WriteString("\n" + c)
	}
	b.WriteString("\ntask: " + oneLine(s.prompt, 200))
	if status != "" {
		b.WriteString("\nstatus: " + status)
	}
	if final != "" {
		b.WriteString("\nanswer: " + final)
	} else if state == agentIdle {
		b.WriteString("\nanswer: (none: it ended without closing a plan node or replying — plan_show has the node, or ask it with agent({id:" +
			strconv.Itoa(s.num) + ", tell:\"…\"}))")
	}
	b.WriteString(s.iso.status())
	b.WriteString(s.jobsLeftNote(fmt.Sprintf("agent({id:%d, tell:\"…\"}) can have it kill them; dismiss:true kills them.", s.num)))
	b.WriteString("\nIt is still resident and keeps its context. agent({id:" + strconv.Itoa(s.num) +
		", tell:\"…\"}) is its next message: your answer, if it asked you something, or more work. " +
		"dismiss:true ends it.")
	return b.String()
}

func (s *subAgent) spent() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokens
}

// setTokens records the child's cumulative spend. ASSIGNED, not added: agentkit
// reports Usage.Total as a running total, so `+=` double-counted every earlier
// turn each time a run finished.
func (s *subAgent) setTokens(n int) {
	s.mu.Lock()
	changed := n != s.tokens
	s.tokens = n
	s.mu.Unlock()
	if changed {
		s.parent.agentsChanged()
	}
}

// noteSpend folds one of the child's rounds into its cost and context,
// from the root's noteRound. Cost is added only in the first currency
// its rounds reported; context is the latest prompt's tokens.
func (s *subAgent) noteSpend(u llm.Usage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u.PromptTokens > 0 {
		s.context = u.PromptTokens
	}
	if !u.Cost.Reported {
		return
	}
	if s.currency != "" && u.Cost.Currency != "" && u.Cost.Currency != s.currency {
		return // a different currency does not join the first one's total
	}
	if s.currency == "" {
		s.currency = u.Cost.Currency
	}
	s.cost += u.Cost.Amount
}

// spendAndContext is the child's accumulated cost, its currency and its
// last round's prompt tokens.
func (s *subAgent) spendAndContext() (cost float64, currency string, context int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cost, s.currency, s.context
}

func tokenCount(n int) string {
	if n < 1000 {
		return fmt.Sprintf("%d tokens", n)
	}
	return fmt.Sprintf("%.1fk tokens", float64(n)/1000)
}

// transcript is where this child's conversation lives on disk.
func (s *subAgent) transcript() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.h != nil {
		return s.h.cfg.SessionFile
	}
	// A stopped child has no harness but still has its transcript, which is the
	// part worth pointing at.
	return s.restore
}

// where is what the child runs on: its model, its provider when that is not
// the session's, and its effort when it was given one; led by its tier when
// a tier picked the model ("low: m (gw)").
func (s *subAgent) where() string {
	w := s.model
	if s.tier != "" {
		w = s.tier + ": " + w
	}
	if s.provider != "" {
		w += " (" + s.provider + ")"
	}
	if s.effort != "" {
		if w != "" {
			w += ", "
		}
		w += "effort " + s.effort
	}
	return w
}

// tierName is the tier that picked the child's model, "" when none did.
func (s *subAgent) tierName() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tier
}

// ChildClient is what Config.ClientFor builds: the runner, and the endpoint
// it talks to, so the child learns its own model's context window and not
// its parent's.
type ChildClient struct {
	Runner   agent.LLMRunner
	Endpoint Endpoint
}

// childRun is what a child runs on, as clientFor resolved it.
type childRun struct {
	client          agent.LLMRunner
	provider, model string
	effort          string   // "": the saved /effort level
	endpoint        Endpoint // zero: the parent's
	// fellBack is why the model asked for is not the one this runs on
	// (clientFor fell back to the parent's client); "" when it is.
	fellBack string
	// data is the data policy the client carries (datapolicy.go).
	data llm.DataPolicy
	// own: client is the session's own (the parent's), so the child runs
	// on the person's pick and no move is asked about (modelgate.go).
	own bool
	// box is its sandbox: the parent's or stricter (sandbox.go).
	box sandbox.Stamp
}

// autoContinues bounds the turns one run takes for news nobody typed (a
// job's finish, a plan change told to it): a run never loops on its own
// news (2df72e1). A child has no automatic-turn budget (autoturn.go: asks
// are off for it), so this is its guard. A message from the person or the
// parent is never counted: it always gets its turn.
const autoContinues = 8

// work is one run of the child, driven as the engine's loop drives the
// main session (cmd/dun/engine.go): first's turn, then a turn for each
// message with images held meanwhile, then a turn for what is queued (a
// message from its last round, which no tool result carried), then — once
// a run — a reminder of the plan nodes it still owes a publish for. After a
// failed turn, a message that came in since that turn began is delivered
// and starts a turn, as the session's queued message does after an error.
// The run ends only through the gate (TurnGate.Settle), so a message is
// never left between its last look and its settle: it is either taken here
// or starts the next run (tell).
func (s *subAgent) work(ctx context.Context, h *Harness, first UserInput) (agent.TurnResult, error) {
	g := h.Gate()
	defer g.End() // on every way out: a tell after it starts the next run
	mark := g.News()
	res, err := s.ask(ctx, h, first)
	autos, reminded := 0, false
	// queued says whether what is queued gets a turn now.
	queued := func(news uint64) bool {
		if h.Pending() == 0 {
			return false
		}
		if err != nil { // only what came in since the failed turn began
			return news != mark
		}
		return h.wakeQueued() || autos < autoContinues
	}
	keep := func(next agent.TurnResult, nerr error) {
		if err = nerr; err == nil && strings.TrimSpace(next.Reply) != "" {
			res = next
		}
	}
	for ctx.Err() == nil {
		if m, ok := g.TakeHeld(); ok {
			mark = g.News()
			keep(s.ask(ctx, h, m))
			continue
		}
		if queued(g.News()) {
			if !h.wakeQueued() {
				autos++
			}
			mark = g.News()
			keep(s.cont(ctx, h))
			continue
		}
		if owed := s.owed(); err == nil && len(owed) > 0 && !reminded {
			reminded = true
			var next agent.TurnResult
			if next, err = s.askText(ctx, h, "[control/plan] Before you stop: you have not published plan node(s) "+
				strings.Join(owed, ", ")+". For each, plan_close it done with an account of what you found or made, "+
				"or drop it with why. If one cannot be finished, drop it with why, "+
				"or leave it and say why in your reply."); err == nil && strings.TrimSpace(next.Reply) != "" {
				res.Reply = strings.TrimSpace(res.Reply + "\n\n" + next.Reply) // the answer stays; this adds to it
			}
			continue
		}
		if g.Settle(queued) {
			break
		}
	}
	// A child with running jobs stays resident and runs a turn on its own
	// job completion, as the root driver does (drainStep). These wakes are
	// external news, not self-looping, so they bypass autoContinues. While
	// it waits it is waiting-job, not idle; it settles idle only when every
	// job it runs looks hung or is blocked on stdin, and its report names
	// them (childmon.go). A job's heartbeat that escalates wakes it.
	//
	// The gate stays open while it waits, so a tell is queued for it and
	// wakes it (userWaiting) instead of meeting a run that is neither
	// turning nor settled; it closes only through Settle, as above.
	s.setJobsLeft("")
	for ctx.Err() == nil {
		if m, ok := g.TakeHeld(); ok {
			g.Begin() // a turn runs: a tell is queued for it
			mark = g.News()
			keep(s.ask(ctx, h, m))
			continue
		}
		if h.wakeQueued() {
			g.Begin()
			mark = g.News()
			keep(s.cont(ctx, h))
			continue
		}
		if h.BackgroundRunning() == 0 {
			if g.Settle(queued) {
				break
			}
			if !h.wakeQueued() {
				autos++
			}
			g.Begin()
			mark = g.News()
			keep(s.cont(ctx, h))
			continue
		}
		if hung := h.jobsAllStuck(); hung != "" {
			if g.Settle(func(uint64) bool { return h.wakeQueued() }) {
				s.setJobsLeft(hung)
				break
			}
			continue // a message came in: its turn first
		}
		s.setJobWait(true)
		g.Begin()
		woke := false
		select {
		case <-h.Wake():
			woke = true
		case <-h.userWaiting(): // its turn is the top of the loop
		case <-g.Held():
		case <-ctx.Done():
			continue
		case <-time.After(orDefault(h.cfg.Waits.ChildJobPoll, childJobPoll)):
			continue // look at the jobs again; no turn for nothing
		}
		s.setJobWait(false)
		if !woke {
			continue
		}
		var next agent.TurnResult
		if next, err = s.cont(ctx, h); err == nil && strings.TrimSpace(next.Reply) != "" {
			res = next
		}
	}
	s.setJobWait(false)
	if owed := s.owed(); len(owed) > 0 && err == nil && ctx.Err() == nil {
		res.Reply = strings.TrimSpace(res.Reply + "\n\n(Still owes a publish for plan node(s) " + strings.Join(owed, ", ") + ".)")
	}
	return res, err
}

// ask is one message's turn, with its images as the session takes them
// (AskImages; images.go).
func (s *subAgent) ask(ctx context.Context, h *Harness, m UserInput) (agent.TurnResult, error) {
	return s.hostTurn(m.Text, func() (agent.TurnResult, error) {
		if len(m.Images) > 0 {
			return h.AskImages(ctx, m.Text, m.Images)
		}
		return h.Ask(ctx, m.Text)
	})
}

// askText is a turn on dun's own message text.
func (s *subAgent) askText(ctx context.Context, h *Harness, text string) (agent.TurnResult, error) {
	return s.hostTurn(text, func() (agent.TurnResult, error) { return h.Ask(ctx, text) })
}

// cont is a turn on what is queued for the child (its news, a tell).
func (s *subAgent) cont(ctx context.Context, h *Harness) (agent.TurnResult, error) {
	return s.hostTurn("", func() (agent.TurnResult, error) { return h.Continue(ctx) })
}

// hostTurn runs one turn, said to the child's session when it is hosted
// (Config.Host): its clients see the turn begin and end, as a session's.
func (s *subAgent) hostTurn(text string, turn func() (agent.TurnResult, error)) (agent.TurnResult, error) {
	id := s.hostedID()
	if id == "" {
		return turn()
	}
	host := s.parent.cfg.Host
	host.TurnBegan(id, text)
	h := s.harness()
	if h != nil {
		h.BeginTurnStats()
	}
	beforeCost, beforeCosted := s.track.snapshotCost()
	res, err := turn()
	afterCost, afterCosted := s.track.snapshotCost()
	host.TurnEnded(id, h, res, err, childSpendDelta(beforeCost, afterCost, beforeCosted, afterCosted))
	return res, err
}

// owed is the ids and titles of the plan nodes this child has not published.
func (s *subAgent) owed() []string {
	if s.parent == nil {
		return nil
	}
	var out []string
	for _, n := range s.parent.planOwed(planOwner(s.num)) {
		out = append(out, fmt.Sprintf("%s (%s)", n.ID, n.Title))
	}
	return out
}

func (s *subAgent) isDismissed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == agentDismissed
}

func (s *subAgent) finalIsEmpty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.final == ""
}

// tell is the child's next message: more work, or the answer to the question
// its last turn ended with. Those are one gesture — a question is a reply that
// ends a turn, and the answer starts the next turn with the child's context
// intact — so one argument covers both. Nothing blocks on either side: a
// child never waits inside a tool for its parent (docs/decisions.md,
// "Sub-agents ask by ending their turn").
//
// A child mid-run takes it the way the main session takes a message typed
// mid-turn, through the same gate (turngate.go): text is queued on its
// harness and read at its next round boundary — inside the next tool
// result, or in a turn of its own after its last round (work); a message
// with images is held and starts the turn after the running one. Its one
// report covers it (docs/decisions.md, "Telling a working sub-agent").
func (s *subAgent) tell(msg string) string { return s.tellInput(UserInput{Text: msg}) }

// tellInput is tell for a message with images.
func (s *subAgent) tellInput(in UserInput) string {
	s.mu.Lock()
	h := s.h
	s.mu.Unlock()
	if h != nil {
		var onQueue func()
		if s.parent != nil && s.parent.cfg.Host != nil {
			// Echo a queued tell live on its child's session, before the
			// queue takes it (Offer's onQueue), under the id the queue
			// carries it by. Held (images) and idle tells echo at their
			// turn start, via hostTurn; Offer does not fire onQueue for
			// either, so neither is echoed twice.
			if in.ID == "" {
				in.ID = NewMessageID()
			}
			mid, text, id := in.ID, in.Text, s.hostedID()
			if id != "" {
				onQueue = func() { s.parent.cfg.Host.QueuedEcho(id, mid, text) }
			}
		}
		switch h.Gate().Offer(h, in, onQueue) {
		case OfferQueued:
			return fmt.Sprintf("Queued for agent #%d: it reads it at its next step, and its report covers it.", s.num)
		case OfferHeld:
			return fmt.Sprintf("Queued for agent #%d: its images wait for its current turn to end, and its report covers it.", s.num)
		}
	}
	s.mu.Lock()
	if s.state == agentRunning {
		h, done := s.h, s.done
		s.mu.Unlock()
		if h != nil && h.Gate().Active() {
			return s.tellInput(in) // a run started since the offer: it takes it
		}
		// Between the run's settle at the gate and its settle here: the next
		// run takes it.
		s.mu.Lock()
		waits := s.tellWaits
		s.mu.Unlock()
		if waits != nil {
			waits()
		}
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			return fmt.Sprintf("agent #%d is ending its turn — tell it again in a moment.", s.num)
		}
		return s.tellInput(in)
	}
	if s.h == nil {
		s.mu.Unlock()
		return fmt.Sprintf("agent #%d is stopped. Restart it with agent({id:%d, resume:true}) first.", s.num, s.num)
	}
	// A new task is a new RUN: the clock and the answer both reset, or the next
	// report describes the previous task.
	s.final, s.account = "", ""
	s.startRunLocked() // a tell right behind this one joins the run it starts
	h, ctx := s.h, context.Background()
	if s.cancel != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(context.Background())
		s.cancel = cancel
	}
	s.mu.Unlock()
	s.saveState()
	s.parent.agentsChanged()

	s.runs.Go(func() {
		res, err := s.work(ctx, h, in)
		if err != nil {
			s.setFinal("FAILED: " + err.Error())
		} else if s.setReply(res.Reply); strings.TrimSpace(res.Reply) != "" && s.finalIsEmpty() {
			s.setFinal(oneLine(strings.TrimSpace(res.Reply), 2000))
		}
		s.settleReporting(agentIdle)
	})
	return fmt.Sprintf("Told agent #%d. It is working; you will hear when it is done.", s.num)
}

// quit dismisses a child for good. Children are resident until this is called,
// which is what makes a leaked one a choice rather than an accident.
func (s *subAgent) quit() string {
	s.mu.Lock()
	h := s.h
	// The transcript path lives on the HARNESS, so it has to be salvaged before
	// the harness is dropped — and kept, because after dismissal the transcript
	// is the only thing left of this child. Found live: the dismissal notice
	// said "Its transcript is at ." while the file sat there perfectly well.
	if h != nil && s.restore == "" {
		s.restore = h.cfg.SessionFile
	}
	s.h = nil
	if s.stopWhy != StopBudget {
		s.stopWhy = StopStopped // the person's or the parent's decision; budgetCheck sets its own first
	}
	s.mu.Unlock()
	s.stop()
	killed := ""
	if h != nil {
		killed = h.killJobsOnQuit() // a job does not outlive its child (childmon.go)
		h.Close()
	}
	s.settle(agentDismissed)
	if s.parent != nil {
		s.parent.planRelease(s.num)
	}
	rel := s.iso.release() + killed
	if path := s.transcript(); path != "" {
		return fmt.Sprintf("Dismissed agent #%d. Its transcript is at %s.%s", s.num, path, rel)
	}
	return fmt.Sprintf("Dismissed agent #%d.%s", s.num, rel)
}

// oneLine flattens whitespace and clips, so a 30k-line answer cannot become the
// parent's context window by accident.
func oneLine(s string, max int) string {
	return textfmt.ClipRune(textfmt.OneLine(s), max)
}

// agentRecord is what a child's sidecar (<sub>.agent.json) keeps of it for a
// resume: its state when last settled, its model and its task.
type agentRecord struct {
	State    string `json:"state"`
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"` // "" is the parent session's
	Tier     string `json:"tier,omitempty"`     // "" no tier picked its model
	Effort   string `json:"effort,omitempty"`   // "" is the saved /effort level
	Data     string `json:"data,omitempty"`     // its data policy; "" its parent's
	Prompt   string `json:"prompt,omitempty"`   // as asked: the transcript's first message has the isolation brief too
	// CallID is the parent's agent tool call that spawned the child: what
	// lets a replayed history name the child on that call (agentSpawns).
	CallID string `json:"call_id,omitempty"`
	// Cleared: its row was cleared from the UI list (ClearDoneAgents); a
	// resume of the session keeps it hidden. Resuming the child resets it.
	Cleared bool `json:"cleared,omitempty"`
	// Stop is how its last run ended (childid.go: done, failed, stopped,
	// budget); "" a run its parent's end cut, or a record from before stop
	// reasons.
	Stop string `json:"stop,omitempty"`
	// SystemBrief: Prompt is its system prompt's brief (Config.Brief),
	// not its first message: an in-process discussion spawned from
	// 2026-12-27 to 6e. Read for its history (turn.go).
	SystemBrief bool `json:"system_brief,omitempty"`
}

func agentFile(sessionFile string) string {
	if sessionFile == "" {
		return ""
	}
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".agent.json"
}

// saveState writes the child's state beside its transcript. Skipped once the
// parent is closing: a run cut by the shutdown is not the child's state, and
// a child that was running then must resume as one that was.
func (s *subAgent) saveState() {
	s.mu.Lock()
	rec, closed := agentRecord{State: string(s.state), Model: s.model, Provider: s.provider, Tier: s.tier, Effort: s.effort, Data: string(s.data), Prompt: s.prompt, CallID: s.callID, Cleared: s.cleared, Stop: s.stopWhy}, s.closed
	path := s.restore
	if s.h != nil {
		path = s.h.cfg.SessionFile
	}
	s.mu.Unlock()
	if closed || path == "" {
		return
	}
	if b, err := json.Marshal(rec); err == nil {
		_ = fsutil.WriteAtomic(agentFile(path), b, 0o600)
	}
}

// agentSpawns maps each spawning agent call of the session in sessionFile to
// the child it started, from the children's sidecars: a history read with no
// harness (SessionHistory) names them as History does.
func agentSpawns(sessionFile string) map[string]int {
	if sessionFile == "" {
		return nil
	}
	matches, _ := filepath.Glob(strings.TrimSuffix(sessionFile, ".jsonl") + ".sub*.jsonl")
	out := map[string]int{}
	for _, path := range matches {
		num, ok := subNumFromPath(sessionFile, path)
		if !ok {
			continue
		}
		if rec := loadAgentState(path); rec.CallID != "" {
			out[rec.CallID] = num
		}
	}
	return out
}

// noticeAgentRe is the head every notice from or about a child starts with,
// as this file and plan.go write them: its message ("agent #N: …"), its
// report ("agent #N is idle after …"), its reminder ("agent #N is still
// running, quiet for …") and its plan publish ("[control/plan] agent #N
// published …"). The writers are here, so the reading is too.
var noticeAgentRe = regexp.MustCompile(`^(?:\[control/plan\] )?agent #(\d+)[: ]`)

// NoticeAgent is the child a notice is from or about, or 0: what the
// notification event and its history item carry as agent, so a client
// opens the child without reading the text. A session entry keeps no field
// for it, so the replay reads it from the same head the live event does.
func NoticeAgent(text string) int {
	m := noticeAgentRe.FindStringSubmatch(text)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// loadAgentState reads a child's sidecar. A transcript from before the
// sidecar existed has none: it comes back stopped, as it always did.
func loadAgentState(sessionFile string) agentRecord {
	var rec agentRecord
	if b, err := os.ReadFile(agentFile(sessionFile)); err == nil {
		_ = json.Unmarshal(b, &rec)
	}
	return rec
}

func (s *subAgent) harness() *Harness {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.h
}

// subNumFromPath recovers a child's id from its transcript filename.
func subNumFromPath(base, path string) (int, bool) {
	prefix := strings.TrimSuffix(base, ".jsonl") + ".sub"
	if !strings.HasPrefix(path, prefix) {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(path, prefix), ".jsonl"))
	if err != nil {
		return 0, false
	}
	return n, true
}

// closeAgents stops every child. Called before the parent's servers go, because
// a child left running against closed tools is worse than a stopped one.
// agentCloseGrace bounds how long Close waits for a cancelled child to
// settle, and for the sub-agents' starts (h.spawnWork). A var: the tests wait longer (TestMain), since past the
// grace a child still writing lands a file in a TempDir already being
// removed (seen at a load average of 40-95: TestLimits_SessionSetAndDefault).
var agentCloseGrace = 5 * time.Second

func (h *Harness) closeAgents() {
	h.agMu.Lock()
	agents := make([]*subAgent, 0, len(h.agents))
	for _, sa := range h.agents {
		agents = append(agents, sa)
	}
	h.agMu.Unlock()

	for _, sa := range agents {
		sa.mu.Lock()
		sa.closed = true
		sa.mu.Unlock()
		sa.stop()
		// The run goroutine writes the child's transcript and sidecars until
		// it settles. Closing without waiting let it write after the caller
		// returned (a TempDir removed under it). Bounded: a wedged child
		// must not hang Close.
		by := time.Now().Add(agentCloseGrace)
		select {
		case <-sa.waitCh():
		case <-time.After(time.Until(by)):
		}
		sa.runs.CloseWithin(time.Until(by)) // true: its runs' last writes are in
		sa.mu.Lock()
		child := sa.h
		sa.h = nil
		sa.mu.Unlock()
		if child != nil {
			child.Close()
		}
	}
}

// agentList is every child of this session, oldest first.
func (h *Harness) agentList() []*subAgent {
	h.agMu.Lock()
	defer h.agMu.Unlock()
	out := make([]*subAgent, 0, len(h.agents))
	for _, sa := range h.agents {
		out = append(out, sa)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].num < out[b].num })
	return out
}

func (h *Harness) agentByID(id int) *subAgent {
	h.agMu.Lock()
	defer h.agMu.Unlock()
	return h.agents[id]
}

// isChild is what rebuildTools switches the tool set on.
func (h *Harness) isChild() bool { return h != nil && h.parent != nil }

// ── the tools ───────────────────────────────────────────────────────

// ── the human's view ────────────────────────────────────────────────

// AgentInfo is one child as the UI sees it.
type AgentInfo struct {
	ID    int    `json:"id"`
	Model string `json:"model,omitempty"`
	Tier  string `json:"tier,omitempty"` // the tier that picked Model; "" none did
	// Effort is the level its requests send (roles.go: clamped to its model).
	Effort  string `json:"effort,omitempty"`
	State   string `json:"state"`
	Status  string `json:"status,omitempty"`
	Prompt  string `json:"prompt"`
	Tokens  int    `json:"tokens"`
	Seconds int    `json:"seconds"`
	// Cost is the child's accumulated reported cost, in Currency (its
	// first currency; 0 when no round reported one), and Context its
	// last round's prompt tokens (0 before its first round).
	Cost     float64 `json:"cost,omitempty"`
	Currency string  `json:"currency,omitempty"`
	Context  int     `json:"context,omitempty"`
	// Dir is the tree an isolated child works in, or the spawn's dir; ""
	// is its parent's tree. dun ps matches processes against it.
	Dir string `json:"dir,omitempty"`
	// Blocked is why the child is stuck: the reason on a plan node it owns
	// that it closed as blocked (plan_close outcome block). "" none is.
	Blocked string `json:"blocked,omitempty"`
	// WaitSince is when a waiting-job child began waiting on its jobs (unix
	// seconds); 0 in any other state.
	WaitSince int64 `json:"wait_since,omitempty"`
}

// unixOrZero is t in unix seconds, 0 for the zero time.
func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// Agents is every child of this session, oldest first.
func (h *Harness) Agents() []AgentInfo {
	list := h.agentList()
	out := make([]AgentInfo, 0, len(list))
	blocked := h.planBlockedByAgent(len(list))
	for _, sa := range list {
		state, status, _, since := sa.snapshot()
		sa.mu.Lock()
		hide := sa.cleared && (state == agentStopped || state == agentDismissed)
		sa.mu.Unlock()
		if hide {
			continue
		}
		st, wait := string(state), sa.waitingJob()
		if !wait.IsZero() {
			st = agentStateWaitingJob
		}
		cost, currency, context := sa.spendAndContext()
		out = append(out, AgentInfo{
			ID: sa.num, Model: sa.where(), Tier: sa.tierName(), Effort: sa.effective, State: st, Status: status,
			Prompt: sa.prompt, Tokens: sa.spent(), Seconds: int(since.Seconds()),
			Cost: cost, Currency: currency, Context: context,
			Dir: sa.iso.workspace(), Blocked: blocked[sa.num], WaitSince: unixOrZero(wait),
		})
	}
	return out
}

// ClearDoneAgents hides every stopped and dismissed child from the list the
// UI shows and pushes the list. Idle and running children stay. Nothing is
// deleted: the child stays in the registry (reachable by id for the agent
// tool and resume) and its transcript stays on disk. A cleared child that is
// resumed shows again. It returns how many rows it hid.
func (h *Harness) ClearDoneAgents() int {
	n := 0
	for _, sa := range h.agentList() {
		state, _, _, _ := sa.snapshot()
		sa.mu.Lock()
		hide := !sa.cleared && (state == agentStopped || state == agentDismissed)
		if hide {
			sa.cleared = true
			n++
		}
		sa.mu.Unlock()
		if hide {
			sa.saveState() // a session resume keeps it hidden
		}
	}
	if n > 0 {
		h.agentsChanged()
	}
	return n
}

// agentsChanged pushes the current child list to the UI. Called on every
// transition a human would want to see — spawn, status, settle, dismiss — since
// a pane that only updates when the model happens to look is not a monitor.
func (h *Harness) agentsChanged() {
	if h == nil || h.cfg.OnAgents == nil {
		return
	}
	h.cfg.OnAgents(h.Agents())
}

// childNames names a child's calls; a sub-agent writes its parent's
// plan file.
func (h *Harness) childNames() *clientNames {
	return newClientNames(h.planPath())
}

// AgentHistory returns a child's conversation as replayable items — the same
// neutral shape the resuming client already knows how to render, so the TUI
// gets a child's scrollback without a second protocol.
//
// PULL, not push. A child's callbacks are deliberately nil, and
// un-nil'ing them would mean tagging and forwarding N streams nobody is looking
// at. Reading on demand also works unchanged for a STOPPED child, whose process
// is gone but whose transcript is not — which push could not do at all.
func (h *Harness) AgentHistory(id int) ([]HistoryItem, bool) {
	sa := h.agentByID(id)
	if sa == nil {
		return nil, false
	}
	sa.mu.Lock()
	child := sa.h
	sa.mu.Unlock()
	if child != nil {
		return child.History(), true
	}
	path := sa.transcript()
	if path == "" {
		return nil, true
	}
	st, err := openSessionStore(path)
	if err != nil {
		return nil, true
	}
	return (&Harness{store: st}).History(), true
}

// AgentWatch is a person opening a child's conversation: send gets its
// history now, and OnAgentEntry gets each entry after it until AgentUnwatch.
// One call each way per viewer; the watch is a count, so two viewers do not
// end each other's. A stopped child's history is its transcript; it has no
// entries to follow until it is resumed.
//
// PUSH only while watched: a child's callbacks stay nil, so N
// children nobody looks at cost nothing.
func (h *Harness) AgentWatch(id int, send func([]HistoryItem)) bool {
	sa := h.agentByID(id)
	if sa == nil {
		return false
	}
	sa.watchMu.Lock()
	defer sa.watchMu.Unlock()
	if child := sa.harness(); child != nil {
		entries, seq := child.store.contextAt()
		sa.watchFrom = seq
		sa.watchNames = h.childNames()
		send(historyItems(entries, sa.watchNames))
	} else {
		items, _ := h.AgentHistory(id)
		send(items)
	}
	sa.watchers++
	return true
}

// AgentUnwatch is a viewer leaving a child's conversation.
func (h *Harness) AgentUnwatch(id int) {
	sa := h.agentByID(id)
	if sa == nil {
		return
	}
	sa.watchMu.Lock()
	if sa.watchers > 0 {
		sa.watchers--
	}
	sa.watchMu.Unlock()
}

// AgentTell is the human steering a child directly, which is the same gesture
// the parent's agent({id:N, tell:}) makes — deliberately the same code path, so
// there is one definition of what telling a child means.
func (h *Harness) AgentTell(id int, text string) string { return h.AgentTellImages(id, text, nil) }

// AgentTellImages is AgentTell for a message with images: the child takes
// them as the session does (tell).
func (h *Harness) AgentTellImages(id int, text string, imgs []ImageInput) string {
	sa := h.agentByID(id)
	if sa == nil {
		return fmt.Sprintf("no agent #%d", id)
	}
	out := sa.tellInput(UserInput{Text: text, Images: imgs})
	if strings.HasPrefix(out, "Told agent") || strings.HasPrefix(out, "Queued for agent") {
		// The parent reads the child's next report, and without this it
		// is an answer to something it never asked (live: "a leftover
		// instruction from its pre-restart transcript"). An aside: news
		// for the turn that report starts, not a turn of its own.
		h.Aside(fmt.Sprintf("The user told agent #%d directly: %q. Its next report answers that.", id, oneLine(text, 300)))
	}
	return out
}

// AgentImagesRefused is the child's ImagesRefused: "" when a message with
// images may go to it, or there is no such child (AgentTell says so).
func (h *Harness) AgentImagesRefused(id int) string {
	if sa := h.agentByID(id); sa != nil {
		if ch := sa.harness(); ch != nil {
			return ch.ImagesRefused()
		}
	}
	return ""
}

// AgentPrompt is what a child was asked to do, for the UI's task line.
func (h *Harness) AgentPrompt(id int) string {
	if sa := h.agentByID(id); sa != nil {
		return sa.prompt
	}
	return ""
}
