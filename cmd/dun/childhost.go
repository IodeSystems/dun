package main

import (
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/agent"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// Hosted sub-agents (docs/sessions.md "Sub-agents are sessions";
// decisions.md "A sub-agent is a hosted session"). Under dund every child
// of this session is a session of its own, <parent>.<n>, and stays a
// harness in this process: its MCP servers, tree and client are ours. Its
// events go out on our stdio tagged with its session id (emit's Session),
// so dund numbers and keeps them in that session's log; the commands dund
// sends for that id come back to it here (inputStream.childCmd). No
// second process: a child costs a harness, not an engine and its servers.

// childHost is harness.ChildHost for this engine.
type childHost struct {
	out *emitter     // the session's: one writer, so lines never interleave
	in  *inputStream // the session's: its quit ends a child's wait too
	ask bool         // the session asks the person (not --non-interactive)

	mu   sync.Mutex
	kids map[string]*hostedChild
	// Per-child accounting, kept off the parent's globals on purpose:
	// lastUsage is the child's last cumulative tally (usageEvent's
	// global lastUsage and tally.save are the parent session's), and
	// spendBy/spendCosted accumulate the child's own track costs
	// (ChildSpend deltas) so its spend event is its own, never a
	// snapshot of the shared meter, which stays the parent's
	// aggregate and is not EndTurn-closed by a child's turn.
	lastUsage   map[string]agent.TokenUsage
	spendBy     map[string]map[string]float64
	spendCosted map[string]int
}

// hostedChild is one child's session ends: its emitter (tagged with its
// id, its own turn_state) and the answers to its questions.
type hostedChild struct {
	em      *emitter
	answers *inputStream
}

func newChildHost(out *emitter, in *inputStream, ask bool) *childHost {
	return &childHost{out: out, in: in, ask: ask, kids: map[string]*hostedChild{},
		lastUsage: map[string]agent.TokenUsage{}, spendBy: map[string]map[string]float64{}, spendCosted: map[string]int{}}
}

var _ harness.ChildHost = (*childHost)(nil)

// sharedOut writes a child's lines through the session's emitter's writer,
// under its lock: one line at a time on the one stdout.
type sharedOut struct{ e *emitter }

func (s sharedOut) Write(b []byte) (int, error) {
	s.e.mu.Lock()
	defer s.e.mu.Unlock()
	var w io.Writer = os.Stdout
	if s.e.w != nil {
		w = s.e.w
	}
	return w.Write(b)
}

// child is id's ends, made at its first use.
func (c *childHost) child(id string) *hostedChild {
	c.mu.Lock()
	defer c.mu.Unlock()
	if k := c.kids[id]; k != nil {
		return k
	}
	em := &emitter{w: sharedOut{c.out}, session: id}
	em.turn = newTurnTracker(em, nil)
	k := &hostedChild{em: em, answers: &inputStream{answers: make(chan proto.Answer, keptAnswers), quit: c.in.quit}}
	c.kids[id] = k
	return k
}

// Wire gives child id's Config a session's callbacks, on its emitter.
func (c *childHost) Wire(id string, cfg *harness.Config) {
	em := c.child(id).em
	cfg.OnToken = func(s string) { em.emit(&proto.Token{Text: s}) }
	cfg.OnReasoning = func(s string) { em.emit(&proto.Reasoning{Text: s}) }
	cfg.OnToolStart = func(t harness.ToolStart) {
		em.emit(&proto.ToolCall{CallID: t.CallID, Tool: t.Tool, Args: t.Args, TitleForUser: t.TitleForUser})
	}
	cfg.OnToolEnd = func(r harness.ToolEnd) {
		em.emit(&proto.ToolResult{CallID: r.CallID, Tool: r.Tool, Result: r.Result,
			IsError: r.IsError, ElapsedMS: r.Elapsed.Milliseconds(), Edits: editsProto(r.Edits)})
	}
	cfg.OnNotify = func(text string) { em.emit(&proto.Notification{Text: text}) }
	cfg.OnMetaNote = func(tag, text string) { em.emit(&proto.Notification{Kind: "meta", Tag: tag, Text: text}) }
	// Its own jobs, on its own session: the harness hook chains this
	// before forwarding the list to the parent's AgentJobs.
	cfg.OnJobs = func(js []harness.JobInfo) { em.emit(&proto.Jobs{Jobs: jobsProto(js)}) }
	cfg.OnRetry = func(n harness.RetryNote) { em.emit(retryEvent(n)) }
	if c.ask {
		// Its questions and approvals are its own session's: asked there,
		// answered there (routed by its id, inputStream.childCmd).
		cfg.Ask = engineAsk(em, c.child(id).answers)
	}
}

// TurnBegan says a turn of child id: the message it takes, then the turn.
func (c *childHost) TurnBegan(id, text string) {
	em := c.child(id).em
	if strings.TrimSpace(text) != "" {
		em.emit(&proto.UserEcho{ID: harness.NewMessageID(), Content: text})
	}
	em.emit(&proto.Turn{Kind: "user"})
}

// QueuedEcho echoes a tell queued for child id's running turn, live and
// tagged with its id: as a session's mid-turn echo, Queued and under the
// message's own id, so the continuation's TurnBegan (empty text) is not
// a second echo of it.
func (c *childHost) QueuedEcho(id, msgID, text string) {
	em := c.child(id).em
	if strings.TrimSpace(text) != "" {
		em.emit(&proto.UserEcho{ID: msgID, Content: text, Queued: true})
	}
}

// Brief says child id's brief once, before its first turn: a
// discussion's, in its system prompt and not its conversation
// (harness discuss.go). Its clients show it folded (internal/acp).
func (c *childHost) Brief(id, text string) {
	if strings.TrimSpace(text) != "" {
		c.child(id).em.emit(&proto.Notification{Kind: proto.NoticeBrief, Text: text})
	}
}

// TurnEnded says how it ended, as endTurn says a session's — and the
// child's own usage and spend, on its own session, before the done or
// error: a turn cut before its first round (no usage, no costed round)
// reports neither, as emitFailedUsage does for the parent.
func (c *childHost) TurnEnded(id string, h *harness.Harness, res agent.TurnResult, err error, spend harness.ChildSpend) {
	em := c.child(id).em
	sp := c.childSpend(id, spend)
	emitUsage := func() {
		em.emit(c.childUsageEvent(id, h, res.Usage, spend, sp))
		if sp.CostedCalls > 0 {
			em.emit(sp)
		}
	}
	switch {
	case errors.Is(err, harness.ErrInterrupted):
		emitUsage()
		em.emit(&proto.Done{Reason: "interrupted"})
	case err != nil:
		if res.Usage.Turns > 0 || spend.Costed > 0 {
			emitUsage()
		}
		em.emit(&proto.Error{Error: err.Error()})
	default:
		if strings.TrimSpace(res.Reply) != "" {
			em.emit(&proto.Message{Role: "assistant", Content: res.Reply})
		}
		emitUsage()
		em.emit(&proto.Done{})
	}
}

// childSpend folds this turn's ChildSpend into the child's own
// cumulative cost and shapes it as a proto.Spend. The shared meter is
// not consulted and its EndTurn is not called: a child's turn must not
// close the parent's turn. Only costed rounds are known (the track
// skips unreported costs), so Calls stays 0 and CostedCalls is the
// child's costed-round count; Session is nil while nothing costed, or
// while costs came in more than one currency.
func (c *childHost) childSpend(id string, delta harness.ChildSpend) *proto.Spend {
	c.mu.Lock()
	defer c.mu.Unlock()
	by := c.spendBy[id]
	if by == nil {
		by = map[string]float64{}
		c.spendBy[id] = by
	}
	// Fold every currency this turn touched: By when the delta carries
	// it (a mixed turn has no single Amount to fold), else the single
	// Amount/Currency a caller filled directly.
	if len(delta.By) > 0 {
		for cur, v := range delta.By {
			by[cur] += v
		}
	} else if delta.Amount != nil && delta.Currency != "" {
		by[delta.Currency] += *delta.Amount
	}
	c.spendCosted[id] += delta.Costed
	sp := &proto.Spend{CostedCalls: c.spendCosted[id]}
	switch len(by) {
	case 0:
		if delta.Currency != "" && !delta.Mixed {
			sp.Currency = delta.Currency
		}
	case 1:
		for cur, v := range by {
			v := v
			sp.Currency, sp.Session = cur, &v
		}
	default:
		sp.Currency, sp.Mixed = "mixed", true
	}
	if delta.Mixed {
		// A mixed turn is never a single-currency Session total, even
		// when the fold above still held one currency from earlier
		// turns (a delta built without By): clear the figure rather
		// than present one currency's amount as the mixed total.
		sp.Currency, sp.Mixed, sp.Session = "mixed", true, nil
	}
	if delta.Amount != nil {
		v := *delta.Amount
		sp.LastTurn = &v
	}
	sp.LastTurnCosted = delta.Costed
	return sp
}

// childUsageEvent is usageEvent for a child: its own cumulative tally
// (res.Usage, no parent seed), its own window and system parts, and
// its own spend — never the parent's lastUsage, tally file or meter.
func (c *childHost) childUsageEvent(id string, h *harness.Harness, u agent.TokenUsage, spend harness.ChildSpend, sp *proto.Spend) *proto.Usage {
	c.mu.Lock()
	prev := c.lastUsage[id]
	if u.Turns >= prev.Turns {
		c.lastUsage[id] = u
	} else {
		active := u.Active // a cut turn's window is still the window now
		u = prev
		if active > 0 {
			u.Active = active
		}
	}
	c.mu.Unlock()
	turnRounds := u.Turns - prev.Turns
	if turnRounds < 0 {
		turnRounds = 0
	}
	ev := &proto.Usage{
		Total: u.Total, Active: u.Active, Cached: u.Cached, Processed: u.Processed,
		Generated: u.Generated, Turns: u.Turns,
		Spend:     sp,
		TurnStats: &proto.TurnStats{Rounds: turnRounds, Costed: spend.Costed, Mixed: spend.Mixed},
	}
	if spend.Amount != nil {
		ev.TurnStats.Cost, ev.TurnStats.Currency = *spend.Amount, spend.Currency
	} else if spend.Currency != "" {
		ev.TurnStats.Currency = spend.Currency
	}
	if h == nil {
		return ev
	}
	sysTokens, forcedCalls, notifLifted := h.SessionStats()
	ev.ForcedCalls, ev.NotificationsLifted = forcedCalls, notifLifted
	ev.SystemCost = systemCost(h.SystemParts(), sysTokens)
	ev.Window = windowOf(h.Window())
	ev.SideCalls, ev.Surfacing, ev.Skills, ev.Cache = h.SideCalls(), h.Surfacing(), h.SkillStatsMap(), h.CacheStats()
	ev.TurnStats.WallMS = h.EndTurnStats().WallMS
	return ev
}

// command is dund's command for child n's session (id): a message, an
// interrupt or an answer; the rest are its parent's to take.
// plan emits child n's own plan on its session: its spawning step and
// owned nodes in its parent's plan, never the parent's whole plan.
func (c *childHost) plan(h *harness.Harness, id string, n int) {
	k := c.child(id)
	s, ok := h.ChildPlan(n)
	if !ok {
		k.em.emit(&proto.Error{Error: "sub-agent #" + strconv.Itoa(n) + " has no live session yet"})
		return
	}
	k.em.emit(childPlanEvent(s, ""))
}

func (c *childHost) command(h *harness.Harness, id string, n int, typ string, msg userMsg, a proto.Answer, ctl, action string) {
	k := c.child(id)
	switch {
	case typ == "control" && ctl == "plan" && action == "view":
		c.plan(h, id, n)
		return
	case typ == "control" && ctl == "plan":
		// A /plan change (approve, tell, clear, mode, summary, …) is the
		// parent's: the child's session shows its own plan, it does not
		// mutate the parent's. Decline, as for any other parent command.
		parent, _, _ := proto.ParseChildSession(id)
		k.em.emit(&proto.Error{Error: "/plan " + action + " is its parent session's (" + parent + "): a sub-agent's session only shows its own plan"})
		return
	}
	switch typ {
	case "user":
		if k.answers.replyAsk(msg) {
			return // the answer to the question its turn waits on
		}
		out := h.AgentMessage(n, msg.content, dunImages(msg.images))
		if !strings.HasPrefix(out, "Told agent") && !strings.HasPrefix(out, "Queued for agent") {
			k.em.emit(&proto.Notification{Text: out})
		}
	case "interrupt":
		h.AgentInterrupt(n)
	case "answer":
		k.answers.answer(a)
	default:
		parent, _, _ := proto.ParseChildSession(id)
		k.em.emit(&proto.Error{Error: "a sub-agent's session takes messages, interrupts and answers; " + typ + " is its parent session's (" + parent + ")"})
	}
}

// peer is another agent's message to child n's own session (dund deliver):
// every client of its session shows it, as a session's (peerIn), and the
// child takes it as its next input (harness AgentPeerMessage).
func (c *childHost) peer(h *harness.Harness, id string, n int, m proto.PeerMsg) {
	k := c.child(id)
	k.em.emit(&proto.Notification{Kind: "peer", Text: m.FromName + " (" + m.From + "): " + m.Text})
	if out := h.AgentPeerMessage(n, m.From, m.FromName, m.Text); !strings.HasPrefix(out, "Told agent") && !strings.HasPrefix(out, "Queued for agent") {
		k.em.emit(&proto.Notification{Text: out})
	}
}

// stopAll is Stop all from child n's own session (id): its turn, its
// commands and its calls end (harness AgentStopAll); the answer goes on
// its session, as the session's own Stop all's does.
func (c *childHost) stopAll(h *harness.Harness, id string, n int) {
	ev := stopAllCmd(h, "agent "+strconv.Itoa(n))
	ev.Action = ""
	c.child(id).em.emit(ev)
}
