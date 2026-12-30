package harness

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/std/testwait"

	"github.com/iodesystems/dun/internal/modelperm"
)

// Model approvals (modelgate.go): a move to a costlier model, or to one
// that cannot honour zero retention, waits on the person; same price or
// cheaper goes, nothing asked; nobody to ask is a refusal.

// testPrices are the gate's price table: the session is on "picked".
var testPrices = map[string]modelperm.Price{
	"picked": {Input: 1, Output: 5},
	"same":   {Input: 1, Output: 5},
	"small":  {Input: 0.1, Output: 0.5},
	"big":    {Input: 10, Output: 50},
	"f":      {Input: 0.1, Output: 0.5},
}

func testPriceOf(_, model string) (modelperm.Price, bool) {
	p, ok := testPrices[model]
	return p, ok
}

// gateAsker answers every question with answer and keeps the questions.
type gateAsker struct {
	answer string
	asked  []string
	opts   [][]string
}

func (a *gateAsker) ask(_ context.Context, q string, opts []string, _, _ bool, _ []string) (string, error) {
	a.asked = append(a.asked, q)
	a.opts = append(a.opts, opts)
	return a.answer, nil
}

// gateParent is startZDRParent with the price table and, with a, a person.
func gateParent(t *testing.T, asked *[]askedUnder, a *gateAsker) *Harness {
	t.Helper()
	h := startZDRParent(t, &scriptRunner{rounds: []roundFn{textRound("done"), textRound("done")}}, asked, true)
	h.cfg.PriceOf = testPriceOf
	if a != nil {
		h.cfg.Ask = a.ask
	}
	return h
}

// A side call's retry on the session's model after its cheap tier failed
// is a move up: asked; a no fails the call and is not asked again.
func TestModelGate_TierRetryAsked(t *testing.T) {
	parallel(t)
	for _, answer := range []string{modelperm.AllowOnce, modelperm.Deny} {
		tierR := &errRunner{}
		session := &scriptRunner{rounds: []roundFn{textRound("from the session"), textRound("again")}}
		a := &gateAsker{answer: answer}
		h := &Harness{cfg: Config{
			Endpoint:      Endpoint{Model: "picked"},
			Tiers:         []Tier{{Name: TierLow, Provider: "local", Model: "small"}},
			SideCallTiers: map[string]string{"journal": TierLow},
			ClientFor:     func(string, string) (ChildClient, error) { return ChildClient{Runner: tierR}, nil },
			PriceOf:       testPriceOf,
			Ask:           a.ask,
		}}
		for i := 0; i < 2; i++ {
			text, _, _, err := collectText(context.Background(), h.sideRunner("journal", session), []llm.Message{{Role: "user", Content: "x"}}, nil, nil)
			switch answer {
			case modelperm.AllowOnce:
				if err != nil || text == "" {
					t.Errorf("allowed: %q %v", text, err)
				}
			default:
				if !errors.Is(err, errMoveRefused) || len(session.sent) != 0 {
					t.Errorf("denied: %v, session asked %d times", err, len(session.sent))
				}
			}
		}
		if len(a.asked) != 2 && answer == modelperm.AllowOnce || len(a.asked) != 1 && answer == modelperm.Deny {
			t.Errorf("%s: asked %v", answer, a.asked)
		}
		if !strings.Contains(a.asked[0], "The journal side call wants a retry on picked (tier low (small) failed: 401 bad key)") {
			t.Errorf("question %q", a.asked[0])
		}
	}
}

// lateAsker is a desk-like person: each question waits until the test
// answers it, or its ctx ends.
type lateAsker struct {
	asked   chan string
	answers chan string
	stop    chan struct{} // closed: the engine stops (ErrSuspended)
}

func newLateAsker() *lateAsker {
	return &lateAsker{asked: make(chan string, 8), answers: make(chan string), stop: make(chan struct{})}
}

func (a *lateAsker) ask(ctx context.Context, q string, _ []string, _, _ bool, _ []string) (string, error) {
	a.asked <- q
	select {
	case ans := <-a.answers:
		return ans, nil
	case <-ctx.Done():
		return "", context.Cause(ctx)
	case <-a.stop:
		return "", ErrSuspended
	}
}

// spawnGate is a session on "picked" with dund's spawn and a late person;
// its spawn calls return at once while the person has not answered.
func spawnGate(t *testing.T, opts ...func(*Config)) (*Harness, *ownerLink, *lateAsker) {
	t.Helper()
	link, a := &ownerLink{}, newLateAsker()
	h, _ := harness(t, append([]func(*Config){func(c *Config) {
		c.Peers, c.Ask, c.PriceOf, c.NonInteractive = link, a.ask, testPriceOf, false
		c.Endpoint = Endpoint{Model: "picked"}
	}}, opts...)...)
	h.moves.wait = time.Nanosecond // the person is slower than the call's wait
	return h, link, a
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

// Carl 2026-12-30, on beta: "I'm in a bad loop, asking for a more
// expensive model, and not being able to approve it." The spawn's question
// waited inside its dunctl call; bash made the call a background job at
// 30s, the turn ended, the bridge withdrew the form, and every retry asked
// again. Now the call returns "waiting on the person", the question stays
// open, a retry asks nothing, and the late answer passes the next retry.
func TestModelGate_SpawnWaitsOnTheLatePerson(t *testing.T) {
	parallel(t)
	for _, answer := range []string{modelperm.AllowOnce, modelperm.AllowSession} {
		h, link, a := spawnGate(t)
		tok := h.control.token
		run := func() string {
			_, msg := ctlCall(t, h, tok, "agent.run", map[string]any{"brief": "do x", "model": "gem"})
			return msg
		}
		if msg := run(); !strings.Contains(msg, "waiting on the person to allow gem") || !strings.Contains(msg, "don't retry until told") ||
			!strings.Contains(msg, "leave --model and --tier out") {
			t.Fatalf("%s: first call: %q", answer, msg)
		}
		q := testwait.Recv(t, "the question", 0, a.asked)
		if !strings.Contains(q, "a sub-agent on a brief on gem") {
			t.Fatalf("question %q", q)
		}
		if msg := run(); !strings.Contains(msg, "waiting on the person to allow gem") {
			t.Fatalf("%s: retry while open: %q", answer, msg)
		}
		select {
		case q := <-a.asked:
			t.Fatalf("%s: a retry asked again: %q", answer, q)
		default:
		}
		if spawns, _ := link.got(); len(spawns) != 0 {
			t.Fatalf("%s: spawned before the answer: %+v", answer, spawns)
		}
		a.answers <- answer
		testwait.Until(t, "the answer's notice", 0, func() bool {
			return strings.Contains(noticeText(h), "The person allowed a sub-agent on a brief on gem")
		})
		if msg := run(); msg != "" {
			t.Fatalf("%s: retry after the yes: %q", answer, msg)
		}
		if spawns, _ := link.got(); len(spawns) != 1 || spawns[0].Model != "gem" {
			t.Fatalf("%s: spawns %+v", answer, spawns)
		}
		// Once covers that retry only; for the session, every one.
		msg := run()
		switch answer {
		case modelperm.AllowOnce:
			if !strings.Contains(msg, "waiting on the person") {
				t.Fatalf("once, second retry: %q", msg)
			}
			testwait.Recv(t, "the question again", 0, a.asked)
		default:
			if msg != "" {
				t.Fatalf("session, second retry: %q", msg)
			}
		}
	}
}

// A late Deny is told to the model, and no retry this session asks again.
func TestModelGate_SpawnLateDenyIsKept(t *testing.T) {
	parallel(t)
	h, link, a := spawnGate(t)
	tok := h.control.token
	run := func() string {
		_, msg := ctlCall(t, h, tok, "agent.run", map[string]any{"brief": "do x", "model": "gem"})
		return msg
	}
	_ = run()
	testwait.Recv(t, "the question", 0, a.asked)
	a.answers <- modelperm.Deny
	testwait.Until(t, "the no's notice", 0, func() bool { return strings.Contains(noticeText(h), "the person said no") })
	if msg := run(); !strings.Contains(msg, "refused it earlier this session") || !strings.Contains(msg, "leave --model and --tier out") {
		t.Fatalf("retry after the no: %q", msg)
	}
	select {
	case q := <-a.asked:
		t.Fatalf("asked again after a no: %q", q)
	default:
	}
	if spawns, _ := link.got(); len(spawns) != 0 {
		t.Fatalf("spawned: %+v", spawns)
	}
}

// The person's Stop ends the open question: a refusal the model reads at
// its next turn. The Stop starts no turn.
func TestModelGate_SpawnQuestionEndsAtStop(t *testing.T) {
	parallel(t)
	h, _, a := spawnGate(t)
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"brief": "do x", "model": "gem"}); !strings.Contains(msg, "waiting on the person") {
		t.Fatalf("first call: %q", msg)
	}
	testwait.Recv(t, "the question", 0, a.asked)
	h.Interrupt("")
	testwait.Until(t, "the stop's notice", 0, func() bool { return strings.Contains(noticeText(h), "closed without an answer: the person stopped") })
	if _, wakes := notice(h); wakes {
		t.Error("the Stop's notice wakes the session")
	}
	select {
	case <-h.wake:
		t.Error("the Stop started a turn")
	default:
	}
}

// Two spawns at once on the same move ask one question.
func TestModelGate_ParallelSpawnsAskOnce(t *testing.T) {
	parallel(t)
	h, _, a := spawnGate(t)
	msgs := make(chan string, 2)
	for range 2 {
		go func() {
			_, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"brief": "do x", "model": "gem"})
			msgs <- msg
		}()
	}
	for range 2 {
		if m := testwait.Recv(t, "a spawn's reply", 0, msgs); !strings.Contains(m, "waiting on the person") {
			t.Fatalf("reply %q", m)
		}
	}
	testwait.Recv(t, "the question", 0, a.asked)
	select {
	case q := <-a.asked:
		t.Fatalf("asked twice: %q", q)
	default:
	}
	a.answers <- modelperm.AllowSession
	testwait.Until(t, "the answer's notice", 0, func() bool { return strings.Contains(noticeText(h), "The person allowed") })
	h.moves.mu.Lock()
	n := len(h.moves.open)
	h.moves.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d questions still open", n)
	}
}

// An Allow once is for the move it answered: what asked for it, and who.
// A step's sub-agent on the same model asks its own question.
func TestModelGate_AllowOnceIsForItsMove(t *testing.T) {
	parallel(t)
	h, _, a := spawnGate(t)
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"brief": "do x", "model": "gem"}); !strings.Contains(msg, "waiting on the person") {
		t.Fatalf("first call: %q", msg)
	}
	testwait.Recv(t, "the question", 0, a.asked)
	a.answers <- modelperm.AllowOnce
	testwait.Until(t, "the answer's notice", 0, func() bool { return strings.Contains(noticeText(h), "The person allowed") })
	err := h.approveMove(context.Background(), moveReq{who: "The main agent", what: "a sub-agent", model: "gem", detach: true})
	if err == nil || !strings.Contains(err.Error(), "waiting on the person") {
		t.Fatalf("a step's sub-agent took the brief's yes: %v", err)
	}
	testwait.Recv(t, "the step's own question", 0, a.asked)
}

// The engine's stop loses the open question: the next engine on the
// session tells the model, which was told not to retry until told.
func TestModelGate_SpawnQuestionLostOnRestart(t *testing.T) {
	parallel(t)
	h, _, a := spawnGate(t)
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"brief": "do x", "model": "gem"}); !strings.Contains(msg, "waiting on the person") {
		t.Fatalf("first call: %q", msg)
	}
	testwait.Recv(t, "the question", 0, a.asked)
	close(a.stop)
	f := MovesFile(h.cfg.SessionFile)
	testwait.Until(t, "the question closed", 0, func() bool { return firstOpen(h) == "" })
	if _, err := os.Stat(f); err != nil {
		t.Fatalf("no record of the lost question: %v", err)
	}
	if text := noticeText(h); text != "" {
		t.Fatalf("told in the stopping engine: %q", text)
	}
	next, _, _ := spawnGate(t, func(c *Config) { c.SessionFile = h.cfg.SessionFile })
	if text := noticeText(next); !strings.Contains(text, "The question to allow a sub-agent on a brief on gem was lost on restart; ask again if still needed") {
		t.Fatalf("next engine's notice %q", text)
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatalf("the record stays: %v", err)
	}
}

// firstOpen is an open question's key, or "".
func firstOpen(h *Harness) string {
	h.moves.mu.Lock()
	defer h.moves.mu.Unlock()
	for k := range h.moves.open {
		return k
	}
	return ""
}
