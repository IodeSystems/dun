package harness

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/agent"
)

// A sub-agent is a session (Carl 2026-12-17; docs/sessions.md "Sub-agents
// are sessions"). Its session id is its parent's and its number,
// `<parent>.<n>` (the address `[<agent>#]<session>[.<sub>][@<host>]`,
// docs/multi-host.md), and its transcript the file every child has had,
// `<parent>.sub<n>.jsonl` beside its parent's: a child from before the
// change is a session by the same id, with no file moved.
//
// One level: a sub-agent does not spawn, so an id has at most one dot.

// ChildSessionID is child n of session parent.
func ChildSessionID(parent string, n int) string {
	return parent + "." + strconv.Itoa(n)
}

// ParseChildID splits a sub-agent's session id into its parent's and its
// number; ok is false for a session that is no sub-agent. Only the dot
// form: the desk's old alias `<owner>#N` is read where an address is
// taken (proto.ParseAddress), apart from the agent's `<agent>#`.
func ParseChildID(id string) (parent string, n int, ok bool) {
	i := strings.LastIndexByte(id, '.')
	if i <= 0 || i == len(id)-1 {
		return "", 0, false
	}
	n, err := strconv.Atoi(id[i+1:])
	if err != nil || n < 1 || strings.ContainsAny(id[:i], ".#/") {
		return "", 0, false
	}
	return id[:i], n, true
}

// sessionFileName is id's transcript's name in its sessions directory.
func sessionFileName(id string) string {
	if p, n, ok := ParseChildID(id); ok {
		return p + ".sub" + strconv.Itoa(n) + ".jsonl"
	}
	return id + ".jsonl"
}

// ChildHost carries hosted sub-agents' sessions to their clients: cmd/dun's
// engine under dund, which tags each child's events with its session id on
// the parent's stdio and routes the commands dund sends for that id to it
// (decisions.md "A sub-agent is a hosted session"). The child stays a
// harness in the parent's process: its MCP servers, tree and client are
// the parent's. nil: no dund, and a child is no session of its own.
// ChildSpend is what one hosted turn cost, from the child's own track
// (conduct.go): the reported costs of the rounds that turn ran through
// the reasoning tee, summed by currency. Amount is nil when no round in
// the turn reported a cost, or when costs came in more than one currency
// (Currency "mixed"): an unreported cost is never $0, and mixed money is
// never folded into one figure. It is a delta for the turn, not a
// cumulative total, and it is not the parent's meter: the shared meter
// stays the session's aggregate and ledger writer.
type ChildSpend struct {
	Amount   *float64
	Currency string
	Mixed    bool
	Costed   int // rounds in the turn that reported a cost
	// By is this turn's cost by currency, for every currency it
	// touched: a mixed turn has no single Amount, but its per-currency
	// amounts are still real and fold into the child's cumulative
	// total. Nil when no round in the turn reported a cost (or a
	// single-currency caller filled only Amount/Currency).
	By map[string]float64
}

// childSpendDelta reduces the track's cost map after a turn minus before
// it to a ChildSpend. Callers snapshot under track.mu.
func childSpendDelta(before, after map[string]float64, costedBefore, costedAfter int) ChildSpend {
	out := ChildSpend{Costed: costedAfter - costedBefore}
	if out.Costed <= 0 {
		return out
	}
	delta := map[string]float64{}
	for cur, v := range after {
		if d := v - before[cur]; d != 0 {
			delta[cur] = d
		}
	}
	if len(delta) > 0 {
		out.By = delta
	}
	switch len(delta) {
	case 0:
		out.Costed = 0
	case 1:
		for cur, v := range delta {
			v := v
			out.Amount, out.Currency = &v, cur
		}
	default:
		out.Currency, out.Mixed = "mixed", true
	}
	return out
}

type ChildHost interface {
	// Wire gives child id's Config the callbacks of a session: its tokens,
	// tool calls, notices and asks go to its own session's clients.
	Wire(id string, cfg *Config)
	// TurnBegan is a turn of child id: text is the message it takes ("" a
	// turn on its own news); TurnEnded its end, with the child's harness
	// and the turn's own spend (ChildSpend, from its track).
	TurnBegan(id, text string)
	TurnEnded(id string, h *Harness, res agent.TurnResult, err error, spend ChildSpend)
	// QueuedEcho is a tell queued for child id's running turn, on
	// acceptance: echo it live (proto.UserEcho, Queued) with msgID, the
	// id the queue carries it by, so a later Delivered names the same
	// row. The continuation turn that takes it does not echo again.
	QueuedEcho(id, msgID, text string)
	// Brief is child id's brief, said once at its spawn before its first
	// turn: a discussion's, which is in its system prompt, not its
	// conversation (discuss.go). Its clients show it folded.
	Brief(id, text string)
}

// Stop reasons, in a child's sidecar (agentRecord.Stop): what a restart of
// its parent reads (Carl 2026-12-17). Done, stopped and budget stay as they
// are; none (a run cut by its parent's end, a crash) restarts with it.
const (
	StopDone    = "done"    // its run ended with its report
	StopFailed  = "failed"  // its run ended on an error; not restarted (it would fail again)
	StopStopped = "stopped" // the person or the parent ended it: a decision
	StopBudget  = "budget"  // its budget ended it: as stopped
)

// childID is h's session id as a sub-agent; "" for a root or in memory.
func (h *Harness) childID() string {
	if h == nil || h.parent == nil {
		return ""
	}
	p := h.parent.SessionID()
	if p == "" {
		return ""
	}
	return ChildSessionID(p, h.cfg.AgentID)
}

// hostedID is child s's session id when its parent hosts its session
// (Config.Host), else "".
// address is the child's address, <parent>.<n> (ChildSessionID): what
// dunctl msg takes to reach it.
func (s *subAgent) address() string {
	if s.parent == nil {
		return ""
	}
	return sessionAddress(s.parent.SessionID()) + "." + fmt.Sprint(s.num)
}

// sessionAddress is a session's address in a prompt: its id, or a
// placeholder for a session with no file (tests, in memory).
func sessionAddress(id string) string {
	if id == "" {
		return "<session>"
	}
	return id
}

// hostedID is the child's session id when it is hosted as a session of its
// own (under dund), else "".
func (s *subAgent) hostedID() string {
	if s.parent == nil || s.parent.cfg.Host == nil {
		return ""
	}
	p := s.parent.SessionID()
	if p == "" {
		return ""
	}
	return ChildSessionID(p, s.num)
}

// budgetCheck stops the child at its spawn's budget (dunctl agent run
// --budget): its reported cost in one currency at or past it. Off the
// child's turn: the stop closes its harness, whose round is the caller.
// Once: a stop under way is not asked again.
func (s *subAgent) budgetCheck() {
	if s.budget <= 0 {
		return
	}
	s.track.mu.Lock()
	c := s.track.stepCost()
	s.track.mu.Unlock()
	if c.Amount == nil || *c.Amount < s.budget {
		return
	}
	s.mu.Lock()
	if s.stopWhy != "" || s.state != agentRunning {
		s.mu.Unlock()
		return
	}
	s.stopWhy = StopBudget
	s.mu.Unlock()
	spent := *c.Amount
	// In the parent's bg: its Close waits for the stop's writes (the
	// child's state, its transcript, the parent's notice). Refused, the
	// parent is closing, and its closeAgents stops the child.
	s.parent.bg.Go(func() {
		defer RecoverSide("agent_budget")
		step := s.step
		if step != "" {
			s.parent.stepEnded(step)
		}
		out := s.quit()
		what := fmt.Sprintf("agent #%d", s.num)
		if step != "" {
			what = fmt.Sprintf("step %s: child %d", step, s.num)
		}
		s.parent.notifyAndWake(fmt.Sprintf("%s stopped at its budget: %.4g %s spent of %.4g. %s",
			what, spent, c.Currency, s.budget, out))
	})
}

// AgentMessage is a message to child n's own session (a hosted child: the
// person in its chat, or a peer): it is resumed first when it is stopped
// or parked, since a word to a session is what starts it, then told as
// AgentTellImages tells it. The answer is the tell's.
func (h *Harness) AgentMessage(n int, text string, imgs []ImageInput) string {
	sa := h.agentByID(n)
	if sa == nil {
		return fmt.Sprintf("no agent #%d", n)
	}
	if sa.harness() == nil {
		if out := h.resumeAgent(sa); sa.harness() == nil {
			return out
		}
	}
	return h.AgentTellImages(n, text, imgs)
}

// AgentInterrupt stops child n's turn in flight, as an interrupt stops a
// session's: its run ends, stopped by the person (StopStopped), and its
// harness stays, so a next message goes on in the same conversation.
// false: no turn was running.
func (h *Harness) AgentInterrupt(n int) bool {
	sa := h.agentByID(n)
	if sa == nil {
		return false
	}
	ch := sa.harness()
	if ch == nil {
		return false
	}
	sa.mu.Lock()
	if sa.state == agentRunning && sa.stopWhy == "" {
		sa.stopWhy = StopStopped
	}
	sa.mu.Unlock()
	return ch.Interrupt("")
}

// HostsChildren: this session's sub-agents are sessions of their own
// (Config.Host), for the engine's ready (proto.Ready.HostsAgents).
func (h *Harness) HostsChildren() bool { return h.cfg.Host != nil }
