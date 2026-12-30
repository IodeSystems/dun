package harness

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/modelperm"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// lateAsker is a desk-like person: each question waits until the test
// answers it, or its ctx ends.
type lateAsker struct {
	asked   chan string
	answers chan string
}

func newLateAsker() *lateAsker {
	return &lateAsker{asked: make(chan string, 8), answers: make(chan string)}
}

func (a *lateAsker) ask(ctx context.Context, q string, _ []string, _, _ bool, _ []string) (string, error) {
	a.asked <- q
	select {
	case ans := <-a.answers:
		return ans, nil
	case <-ctx.Done():
		return "", context.Cause(ctx)
	}
}

func noticeText(h *Harness) string {
	t, _ := notice(h)
	return t
}

// notice is dun's notice item's text, and whether it wakes the session.
func notice(h *Harness) (string, bool) {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	for _, q := range h.queue {
		if q.key == noticeKey {
			return q.text, q.kind == queuedNotice
		}
	}
	return "", false
}

// dundLink is dund's spawn and its move_ask, on plansvc's real grants.
type dundLink struct {
	ownerLink
	asks   *plansvc.Asks
	grants *plansvc.ModelGrants
	mu     sync.Mutex
	moves  []proto.ModelMove
	old    bool // an older dund: no move_ask
}

func (l *dundLink) MoveAsk(_ context.Context, m proto.ModelMove) (string, string, string, error) {
	if l.old {
		return "", "", "", ErrNoMoveAsk
	}
	l.mu.Lock()
	l.moves = append(l.moves, m)
	l.mu.Unlock()
	v := l.grants.Check("alice", "s1", m, time.Now())
	return v.Verdict, v.Ask, v.Note, nil
}

// answer is the person's answer to ask id, told to the engine as dund
// tells it (control model-answer).
func (l *dundLink) answer(t *testing.T, h *Harness, id, choice, note string) {
	t.Helper()
	r, ok := l.asks.Get("alice", id)
	if !ok {
		t.Fatalf("no ask %s", id)
	}
	g, err := l.grants.Answer(r, choice, note, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(g.Answer())
	h.ModelAnswerCmd(string(b))
}

func dundGate(t *testing.T) (*Harness, *dundLink, *lateAsker) {
	t.Helper()
	dir := t.TempDir()
	asks := plansvc.OpenAsks(plansvc.DirState(dir), dir)
	link, a := &dundLink{asks: asks, grants: plansvc.OpenModelGrants(plansvc.DirState(dir), asks)}, newLateAsker()
	h, _ := harness(t, func(c *Config) {
		c.Peers, c.Ask, c.PriceOf, c.NonInteractive = link, a.ask, testPriceOf, false
		c.Endpoint = Endpoint{Model: "picked"}
	})
	return h, link, a
}

// clearNotice drops dun's notice item and a wake it gave.
func clearNotice(h *Harness) {
	h.noteMu.Lock()
	for i, q := range h.queue {
		if q.key == noticeKey {
			h.queue = append(h.queue[:i], h.queue[i+1:]...)
			break
		}
	}
	h.noteMu.Unlock()
	select {
	case <-h.wake:
	default:
	}
}

func agentRun(t *testing.T, h *Harness, brief string) string {
	t.Helper()
	_, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"brief": brief, "model": "gem"})
	return msg
}

var askIDIn = func(msg string) string {
	_, rest, ok := strings.Cut(msg, "ask:")
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(rest, ";")
	return id
}

// dund keeps a spawn's model question (docs/dun-acp.md "Model approvals
// (as built)"): the call returns at once with the ask's id, the engine asks
// nothing itself, a retry gets the same ask, the answer is told once and
// wakes the session, and an Allow once passes the next retry only.
func TestModelAsk_DundKeepsTheQuestion(t *testing.T) {
	parallel(t)
	h, link, a := dundGate(t)
	msg := agentRun(t, h, "do x")
	id := askIDIn(msg)
	if id == "" || !strings.Contains(msg, "waiting on the person to allow gem") || !strings.Contains(msg, "don't retry until told") {
		t.Fatalf("first call: %q", msg)
	}
	if again := agentRun(t, h, "do x"); askIDIn(again) != id {
		t.Fatalf("a retry: %q", again)
	}
	if other := agentRun(t, h, "do y"); askIDIn(other) == id || askIDIn(other) == "" {
		t.Fatalf("another brief: %q", other)
	}
	select {
	case q := <-a.asked:
		t.Fatalf("the engine asked itself: %q", q)
	default:
	}
	link.mu.Lock()
	m := link.moves[0]
	link.mu.Unlock()
	if m.Asker != BriefAsker("do x") || m.From != "/picked" || m.To != "/gem" || !strings.Contains(m.Question, "gem") {
		t.Fatalf("the move: %+v", m)
	}
	if spawns, _ := link.got(); len(spawns) != 0 {
		t.Fatalf("spawned before the answer: %+v", spawns)
	}

	link.answer(t, h, id, proto.ModelAllowOnce, "")
	text, wakes := notice(h)
	if !strings.Contains(text, "The person allowed a sub-agent on a brief on gem") || !wakes {
		t.Fatalf("the answer's notice: %q wakes %v", text, wakes)
	}
	b, _ := json.Marshal(proto.ModelAnswer{Ask: id, Choice: proto.ModelAllowOnce, To: "/gem"})
	clearNotice(h)
	h.ModelAnswerCmd(string(b)) // sent again at the engine's start
	if text := noticeText(h); text != "" {
		t.Fatalf("told twice: %q", text)
	}
	if msg := agentRun(t, h, "do x"); msg != "" {
		t.Fatalf("retry after the yes: %q", msg)
	}
	if spawns, _ := link.got(); len(spawns) != 1 || spawns[0].Model != "gem" {
		t.Fatalf("spawns %+v", spawns)
	}
	if msg := agentRun(t, h, "do x"); !strings.Contains(msg, "waiting on the person") || askIDIn(msg) == id {
		t.Fatalf("the once twice: %q", msg)
	}
}

// A Deny is told with the person's words; a retry is refused with them,
// and asks nothing. An answer dund marks quiet (the person pressed Stop
// after the spawn asked) starts no turn.
func TestModelAsk_DenyAndStop(t *testing.T) {
	parallel(t)
	h, link, _ := dundGate(t)
	id := askIDIn(agentRun(t, h, "do x"))
	link.answer(t, h, id, proto.ModelDeny, "too dear")
	if text := noticeText(h); !strings.Contains(text, "The person refused a sub-agent on a brief on gem: too dear") {
		t.Fatalf("the no's notice: %q", text)
	}
	if msg := agentRun(t, h, "do x"); !strings.Contains(msg, "the person said no: too dear") || !strings.Contains(msg, "leave --model and --tier out") {
		t.Fatalf("retry after the no: %q", msg)
	}

	clearNotice(h)
	sid := askIDIn(agentRun(t, h, "do y"))
	link.grants.Stopped("s1") // the person's Stop, as dund keeps it with the ask
	link.answer(t, h, sid, proto.ModelAllowSession, "")
	text, wakes := notice(h)
	if !strings.Contains(text, "The person allowed") || wakes {
		t.Fatalf("after Stop: %q wakes %v", text, wakes)
	}
	select {
	case <-h.wake:
		t.Error("the answer after Stop started a turn")
	default:
	}
}

// An older dund (no move_ask): the engine asks the person itself, in the
// call, and a no lasts the session.
func TestModelAsk_OldDundAsksInTheEngine(t *testing.T) {
	parallel(t)
	h, link, a := dundGate(t)
	link.old = true
	done := make(chan string, 1)
	go func() { done <- agentRun(t, h, "do x") }()
	if q := testwait.Recv(t, "the engine's question", 0, a.asked); !strings.Contains(q, "a sub-agent on a brief on gem") {
		t.Fatalf("question %q", q)
	}
	a.answers <- modelperm.AllowOnce
	if msg := testwait.Recv(t, "the call", 0, done); msg != "" {
		t.Fatalf("after the yes: %q", msg)
	}
	if spawns, _ := link.got(); len(spawns) != 1 {
		t.Fatalf("spawns %+v", spawns)
	}
	go func() { done <- agentRun(t, h, "do x") }()
	testwait.Recv(t, "asked again: once was for one spawn", 0, a.asked)
	a.answers <- modelperm.Deny
	if msg := testwait.Recv(t, "the call", 0, done); !strings.Contains(msg, "the person said no") {
		t.Fatalf("after the no: %q", msg)
	}
	if msg := agentRun(t, h, "do x"); !strings.Contains(msg, "refused it earlier this session") {
		t.Fatalf("a retry after the no: %q", msg)
	}
}

// An engine restart keeps nothing of the move: the next engine asks dund,
// which has the open ask (the same id) and, once answered, the Allow once
// for it.
func TestModelAsk_EngineRestart(t *testing.T) {
	parallel(t)
	h, link, a := dundGate(t)
	id := askIDIn(agentRun(t, h, "do x"))
	h.Close()
	h2, _ := harness(t, func(c *Config) {
		c.Peers, c.Ask, c.PriceOf, c.NonInteractive = link, a.ask, testPriceOf, false
		c.Endpoint = Endpoint{Model: "picked"}
	})
	if again := agentRun(t, h2, "do x"); askIDIn(again) != id {
		t.Fatalf("after a restart: %q", again)
	}
	link.answer(t, h2, id, proto.ModelAllowOnce, "")
	if text := noticeText(h2); !strings.Contains(text, "The person allowed a sub-agent on a brief on gem") {
		t.Fatalf("an answer to the last engine's ask: %q", text)
	}
	if msg := agentRun(t, h2, "do x"); msg != "" {
		t.Fatalf("the once after a restart: %q", msg)
	}
}
