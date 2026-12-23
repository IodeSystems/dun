package harness

import (
	"strings"
	"testing"
	"time"
)

// A brief child is listed, counted and reachable: agent ls names it by
// its brief's first line and its child number, session show counts it,
// the heartbeat tells and stops it by --child, and --child addressing
// reaches it for tell and stop — the composition TestAgentRun_BriefWithNoStep
// leaves unproved.
func TestBriefChild_VisibleAndAddressable(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })

	// Absence case: with no children, ls says so and the count is zero.
	if out, _ := ctlCall(t, h, h.control.token, "agent.ls", nil); !strings.HasPrefix(out, "No sub-agents.") {
		t.Errorf("empty ls: %q", out)
	}
	if out, _ := ctlCall(t, h, h.control.token, "session.show", nil); !strings.Contains(out, "sub-agents: 0") {
		t.Errorf("empty session show: %q", out)
	}

	out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{
		"brief": "Fix the flaky parse test\nand report what changed.",
	})
	if msg != "" || !strings.Contains(out, "Started child 1 on a brief") {
		t.Fatalf("brief run: %q %q", out, msg)
	}

	// Visible: listed under its child number, labelled by the brief's
	// first line (not its second).
	out, _ = ctlCall(t, h, h.control.token, "agent.ls", nil)
	if !strings.Contains(out, "brief · child 1 ·") || !strings.Contains(out, "Fix the flaky parse test") ||
		strings.Contains(out, "and report what changed") {
		t.Errorf("ls must list the brief child by its first line: %q", out)
	}
	// Counted: in session show, and running for the drain.
	if out, _ := ctlCall(t, h, h.control.token, "session.show", nil); !strings.Contains(out, "sub-agents: 1") {
		t.Errorf("session show must count the brief child: %q", out)
	}
	if n := h.ChildrenRunning(); n != 1 {
		t.Errorf("ChildrenRunning %d, want 1 for the running brief child", n)
	}

	// Reachable by --child, not by a step.
	if out, msg := ctlCall(t, h, h.control.token, "agent.tell", map[string]any{"child": "1", "message": "also run the build"}); msg != "" || !strings.Contains(out, "agent #1") {
		t.Errorf("tell --child: %q %q", out, msg)
	}
	if out, msg := ctlCall(t, h, h.control.token, "agent.stop", map[string]any{"child": "1"}); msg != "" || !strings.Contains(out, "Dismissed agent #1") {
		t.Errorf("stop --child: %q %q", out, msg)
	}
}

// The heartbeat's step-less branches name the real CLI: a step-less
// (brief) child is told and stopped with --child, not with the gone
// agent({id:…}) tool.
func TestBriefChild_HeartbeatNamesChildFlag(t *testing.T) {
	parallel(t)
	h, sa := testAgent(t, 4, "summarize the build log")
	sa.mu.Lock()
	sa.startRunLocked()
	sa.mu.Unlock()
	sa.settle(agentIdle)

	go sa.heartbeat()
	defer sa.settle(agentDismissed)

	var seen string
	waitFor(t, 3*time.Second, func() bool {
		for _, n := range h.notes() {
			if strings.Contains(n, "#4") && strings.Contains(n, "idle") {
				seen = n
				return true
			}
		}
		return false
	})
	for _, want := range []string{`dunctl agent tell --child 4`, `dunctl agent stop --child 4`} {
		if !strings.Contains(seen, want) {
			t.Errorf("heartbeat must name %q: %q", want, seen)
		}
	}
	if strings.Contains(seen, "agent({id:") {
		t.Errorf("heartbeat must not name the gone agent tool: %q", seen)
	}
}
