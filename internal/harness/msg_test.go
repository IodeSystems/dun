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
