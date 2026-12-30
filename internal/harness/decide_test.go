package harness

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// decideLink is dund's side of decide for a test: the decisions handed
// to it.
type decideLink struct {
	fakePeers
	mu   sync.Mutex
	kept []proto.Decision
}

func (l *decideLink) Decide(_ context.Context, d proto.Decision) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.kept = append(l.kept, d)
	return "pad" + string(rune('0'+len(l.kept))), nil
}

func (l *decideLink) got() []proto.Decision {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]proto.Decision(nil), l.kept...)
}

// dunctl decide hands dund the agent's call, of source agent, with its
// why and evidence; one with no question, choice or why is refused, and
// a session without dund says nothing keeps it.
func TestDecide_TheAgentsOwnCall(t *testing.T) {
	parallel(t)
	link := &decideLink{}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true })
	if _, msg := ctlCall(t, h, h.control.token, "decide", map[string]any{"question": "Which format?", "choice": "ISO"}); !strings.Contains(msg, "--why") {
		t.Fatalf("no why taken: %q", msg)
	}
	out, msg := ctlCall(t, h, h.control.token, "decide", map[string]any{"question": "Which date format?", "choice": "ISO 8601",
		"why": "the importer parses ISO", "evidence": []string{"internal/export/csv.go"}, "step": "2"})
	if msg != "" || !strings.Contains(out, "Decision pad1 recorded") {
		t.Fatalf("%q %q", out, msg)
	}
	d := link.got()
	if len(d) != 1 || d[0].Source != proto.DecisionAgent || d[0].Why != "the importer parses ISO" || d[0].Step != "2" || d[0].Evidence[0] != "internal/export/csv.go" {
		t.Fatalf("%+v", d)
	}
	alone, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	if _, msg := ctlCall(t, alone, alone.control.token, "decide", map[string]any{"question": "q?", "choice": "c", "why": "w"}); !strings.Contains(msg, "without dund") {
		t.Fatalf("standalone: %q", msg)
	}
}

// Work started on a completed brief (F22) is recorded as a decision of
// source brief: what was filled in, the rewrite's file as evidence.
func TestCompleteAsk_TheRewriteIsADecision(t *testing.T) {
	parallel(t)
	link := &decideAskLink{}
	h, _ := harness(t, func(c *Config) {
		c.Peers = link
		c.Client = &cannedRephraseRunner{reply: missingReply}
		c.NonInteractive, c.NoPlanAdvance = false, true
	})
	link.list = []PeerSession{{ID: "me", You: true}}
	h.CompleteAsk(context.Background(), "add a json flag to tally")
	testwait.Until(t, "the brief's decision", 0, func() bool { return len(link.decisions()) == 1 })
	d := link.decisions()[0]
	if d.Source != proto.DecisionBrief || !strings.Contains(d.Choice, "done-when, out of scope") || len(d.Evidence) != 1 || d.Evidence[0] != h.askRewriteDoc() || d.Why == "" {
		t.Fatalf("%+v", d)
	}
}

// decideAskLink keeps asks and decisions: a root session under dund.
type decideAskLink struct {
	askLink
	d decideLink
}

func (l *decideAskLink) Decide(ctx context.Context, d proto.Decision) (string, error) {
	return l.d.Decide(ctx, d)
}

func (l *decideAskLink) decisions() []proto.Decision { return l.d.got() }
