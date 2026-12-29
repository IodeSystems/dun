package harness

import (
	"strings"
	"testing"
)

// A brief starts a spawned session (increment 6c): the engine checks the
// call and sends dund the one spawn request, which carries the brief and
// the child's start settings; no in-process child starts. Without dund it
// is refused in words.
func TestAgentRun_BriefIsASpawnRequest(t *testing.T) {
	parallel(t)
	link := &ownerLink{}
	h, _ := harness(t, func(c *Config) { c.Client = newGate(); c.NoPlanAdvance = true; c.Peers = link })

	// Neither --step nor --brief, and both, are refused.
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{}); !strings.Contains(msg, "give --step") {
		t.Errorf("neither: %q", msg)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1", "brief": "do x"}); !strings.Contains(msg, "not both") {
		t.Errorf("both: %q", msg)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"brief": "  "}); !strings.Contains(msg, "give --step") {
		t.Errorf("empty brief: %q", msg)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"brief": "do x", "tier": "huge"}); !strings.Contains(msg, "tier") {
		t.Errorf("bad tier: %q", msg)
	}

	out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"brief": "Fix the flaky parse test and report what changed.", "effort": "high"})
	if msg != "" || !strings.Contains(out, "Started child site:120000 (20261216-120000) on a brief") ||
		!strings.Contains(out, "site:120000 finished: …") {
		t.Fatalf("brief run: %q %q", out, msg)
	}
	spawns, _ := link.got()
	if len(spawns) != 1 {
		t.Fatalf("%d spawn requests, want 1", len(spawns))
	}
	r := spawns[0]
	if !strings.HasPrefix(r.Brief, "Fix the flaky parse test") || r.Text != "" || r.Effort == "" || r.Folder != h.Workspace() ||
		r.Budget == nil || *r.Budget != 0 { // no --budget: none of its own (not plans.budget)
		t.Errorf("the spawn request: %+v", r)
	}
	if n := len(h.agentList()); n != 0 {
		t.Errorf("%d in-process children, want none", n)
	}

	// No dund: refused, nothing started.
	h2, _ := harness(t, func(c *Config) { c.Client = newGate() })
	if _, msg := ctlCall(t, h2, h2.control.token, "agent.run", map[string]any{"brief": "do x"}); !strings.Contains(msg, "needs dund") {
		t.Errorf("without dund: %q", msg)
	}
}
