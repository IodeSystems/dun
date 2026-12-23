package harness

import (
	"strings"
	"testing"
)

// A brief spawns a sub-agent with no plan step: the child carries the
// brief, has no step, and is reached by --child for tell and stop.
func TestAgentRun_BriefWithNoStep(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })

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

	out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"brief": "Fix the flaky parse test and report what changed."})
	if msg != "" || !strings.Contains(out, "Started child 1 on a brief") {
		t.Fatalf("brief run: %q %q", out, msg)
	}
	if n := len(h.agentList()); n != 1 {
		t.Fatalf("%d children, want 1", n)
	}
	sa := h.agentByID(1)
	if sa == nil {
		t.Fatal("no child 1")
	}
	if sa.step != "" {
		t.Errorf("child step %q, want none", sa.step)
	}
	if !strings.Contains(sa.prompt, "Fix the flaky parse test") {
		t.Errorf("child prompt does not carry the brief:\n%s", sa.prompt)
	}
	// No step registry, and the running child counts toward the drain.
	h.control.mu.Lock()
	_, registered := h.control.steps[""]
	nSteps := len(h.control.steps)
	h.control.mu.Unlock()
	if registered || nSteps != 0 {
		t.Errorf("control.steps %v, want empty", h.control.steps)
	}
	if n := h.ChildrenRunning(); n != 1 {
		t.Errorf("ChildrenRunning %d, want 1 for a running brief child", n)
	}

	// Reached by --child, not by a step.
	if out, msg := ctlCall(t, h, h.control.token, "agent.tell", map[string]any{"child": "1", "message": "also run the build"}); msg != "" || !strings.Contains(out, "agent #1") {
		t.Errorf("tell --child: %q %q", out, msg)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.tell", map[string]any{"step": "1", "message": "x"}); !strings.Contains(msg, "no child on step 1") {
		t.Errorf("tell by step for a brief child: %q", msg)
	}
	if out, msg := ctlCall(t, h, h.control.token, "agent.stop", map[string]any{"child": "1"}); msg != "" || !strings.Contains(out, "Dismissed agent #1") {
		t.Errorf("stop --child: %q %q", out, msg)
	}
}
