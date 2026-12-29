package harness

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// loopDeliver is dund's last hop for one engine, for the tests: a message
// from the root or one of its sub-agents (agent) to the root or one of its
// sub-agents is delivered as dund delivers it (PeerMessage on the session,
// AgentPeerMessage on its parent's engine for a sub-agent). The address
// resolution itself is dund's (internal/dund peer_test.go).
func loopDeliver(h *Harness, agent int, to, text string, wake bool) (PeerSent, error) {
	root := h.SessionID()
	from := root
	if agent > 0 {
		from = proto.ChildSession(root, agent)
	}
	if to == from {
		return PeerSent{}, errors.New("that is you")
	}
	if to == root {
		h.PeerMessage(from, from, text, wake)
		return PeerSent{ID: root, Name: root, Started: wake}, nil
	}
	if p, n, ok := proto.ParseChildSession(to); ok && p == root {
		if out := h.AgentPeerMessage(n, from, from, text); strings.HasPrefix(out, "no agent") {
			return PeerSent{}, errors.New(out)
		}
		return PeerSent{ID: to, Name: to}, nil
	}
	return PeerSent{}, fmt.Errorf("no agent %q", to)
}

// loopPeers is a fakePeers that delivers, bound to its harness once it
// starts (bindLoop).
type loopPeers struct {
	mu sync.Mutex
	fakePeers
}

func (l *loopPeers) Send(ctx context.Context, agent int, to, text string, wake bool) (PeerSent, error) {
	l.mu.Lock()
	f := l.fakePeers
	l.mu.Unlock()
	out, err := (&f).Send(ctx, agent, to, text, wake)
	l.mu.Lock()
	l.sent, l.agents = append(l.sent, f.sent[len(f.sent)-1]), append(l.agents, agent)
	l.mu.Unlock()
	return out, err
}

func withLoop(l *loopPeers) func(*Config) { return func(c *Config) { c.Peers = l } }

func bindLoop(l *loopPeers, h *Harness) {
	l.mu.Lock()
	l.loop = h
	l.mu.Unlock()
}

// sends is what went through the link, "<agent>><to>|<text>|<wake>".
func (l *loopPeers) sends() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for i, s := range l.sent {
		out = append(out, fmt.Sprint(l.agents[i])+">"+s)
	}
	return out
}

// The verb needs dund and words; without dund it says what delivers.
func TestMsg_Refusals(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	if _, msg := ctlCall(t, h, h.control.token, "msg", map[string]any{"to": "x", "message": "hi"}); !strings.Contains(msg, "without dund") {
		t.Errorf("no dund: %q", msg)
	}
	l := &loopPeers{}
	h2, _ := harness(t, withLoop(l))
	bindLoop(l, h2)
	for _, p := range []map[string]any{{"to": "", "message": "hi"}, {"to": "x", "message": "  "}} {
		if _, msg := ctlCall(t, h2, h2.control.token, "msg", p); !strings.Contains(msg, `dunctl msg <address> "<words>"`) {
			t.Errorf("%v: %q", p, msg)
		}
	}
	if _, msg := ctlCall(t, h2, h2.control.token, "msg", map[string]any{"to": "nope", "message": "hi"}); !strings.Contains(msg, `no agent "nope"`) {
		t.Errorf("unknown: %q", msg)
	}
}

// agent tell's old cases, through the one route: the parent to its
// in-process child (a step's; a brief's is a session of its own since
// 6c), the child to its parent; each send is the
// link's, and the receiver's notice names the sender and the reply.
func TestMsg_ParentAndChildThroughTheOneRoute(t *testing.T) {
	parallel(t)
	l := &loopPeers{}
	h, _ := harness(t, withLoop(l))
	bindLoop(l, h)
	run := h.cfg.Client.(*scriptRunner)
	addSteps(t, h, "Fix the flaky parse test.")
	if out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatalf("run: %q %q", out, msg)
	}
	sa := h.agentByID(1)
	if sa == nil {
		t.Fatal("no child 1")
	}
	waitIdle(t, sa)
	child := sa.address()
	if child != h.SessionID()+".1" {
		t.Fatalf("the child's address %q", child)
	}
	// Parent → child.
	out, msg := ctlCall(t, h, h.control.token, "msg", map[string]any{"to": child, "message": "also run the build"})
	if msg != "" || !strings.HasPrefix(out, "Sent to "+child) {
		t.Fatalf("to the child: %q %q", out, msg)
	}
	wait(t, "the child gets the message", func() bool {
		return strings.Contains(llmText(run.lastSent()), "Your parent ("+h.SessionID()+") says:\nalso run the build")
	})
	waitIdle(t, sa)
	if s := l.sends(); len(s) != 1 || s[0] != "0>"+child+"|also run the build|wake" {
		t.Fatalf("sent %q", s)
	}
	// Child → parent: the parent's notice names the child by what it does,
	// and how to reply.
	ch := sa.harness()
	out, msg = ctlCall(t, h, ch.control.token, "msg", map[string]any{"to": h.SessionID(), "message": "the build is red on main"})
	if msg != "" || !strings.Contains(out, "Sent to "+h.SessionID()) {
		t.Fatalf("to the parent: %q %q", out, msg)
	}
	if s := l.sends(); len(s) != 2 || s[1] != "1>"+h.SessionID()+"|the build is red on main|wake" {
		t.Fatalf("sent %q", s)
	}
	var q queued
	wait(t, "the parent is told", func() bool { var ok bool; q, ok = inboxNotice(h); return ok })
	for _, want := range []string{"[dun] Step 1: child 1 (" + child + ") says:\nthe build is red on main", `Reply: dunctl msg ` + child + ` "…"`} {
		if !strings.Contains(q.text, want) {
			t.Errorf("the parent's notice lacks %q:\n%s", want, q.text)
		}
	}
	// The reply, from the notice's words, reaches the child.
	if _, msg := ctlCall(t, h, h.control.token, "msg", map[string]any{"to": child, "message": "then fix main first"}); msg != "" {
		t.Fatal(msg)
	}
	wait(t, "the reply reaches the child", func() bool { return strings.Contains(llmText(run.lastSent()), "then fix main first") })
	// No such child: refused, the child untouched.
	if _, msg := ctlCall(t, h, h.control.token, "msg", map[string]any{"to": h.SessionID() + ".9", "message": "x"}); !strings.Contains(msg, "no agent #9") {
		t.Errorf("child 9: %q", msg)
	}
}

// Another agent's message to a child tells its parent: the parent is in
// charge of it.
func TestMsg_AnotherAgentToAChildTellsItsParent(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	run := h.cfg.Client.(*scriptRunner)
	addSteps(t, h, "Watch the deploy.")
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	waitIdle(t, h.agentByID(1))
	if out := h.AgentPeerMessage(1, "20261228-101010", "work:101010", "is the deploy done?"); !strings.HasPrefix(out, "Told agent #1") && !strings.HasPrefix(out, "Queued for agent #1") {
		t.Fatalf("told: %q", out)
	}
	wait(t, "the child gets it", func() bool {
		got := llmText(run.lastSent())
		return strings.Contains(got, "work:101010 (20261228-101010) says:\nis the deploy done?") &&
			strings.Contains(got, `Reply: dunctl msg 20261228-101010 "…"`)
	})
	if a := strings.Join(asides(h), "\n"); !strings.Contains(a, "work:101010 (20261228-101010) messaged agent #1 directly") {
		t.Errorf("the parent was not told: %q", a)
	}
}
