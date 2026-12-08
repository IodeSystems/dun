package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// leanSpawnChild starts a sub-agent on a new step and returns its harness.
func leanSpawnChild(t *testing.T, h *Harness) *Harness {
	t.Helper()
	ctlCall(t, h, h.lean.token, "plan.add", map[string]any{"title": "child work", "effort": "low", "agent": "sub", "done_when": "ok"})
	if _, msg := ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	sa := h.agentByID(1)
	sa.mu.Lock()
	defer sa.mu.Unlock()
	return sa.h
}

// A child's tool list follows its parent's exposure at the spawn: a direct
// server's tools are in it and callable, through the parent's connection,
// or through the child's own with instance agent.
func TestLeanDirect_Child(t *testing.T) {
	parallel(t)
	for _, inst := range []string{"", mcpserver.InstanceAgent} {
		t.Run("instance="+inst, func(t *testing.T) {
			h, logPath := mcpxHarness(t, func(c *Config) {
				c.Servers[0].Via = mcpserver.ViaDirect
				c.Servers[0].Instance = inst
			})
			child := leanSpawnChild(t, h)
			if got := strings.Join(listedTools(child), ","); !strings.Contains(got, "fake__echo") || strings.Contains(got, "fake__hidden") {
				t.Fatalf("child tools: %s", got)
			}
			if out := leanCall(t, child, "c1", "fake__echo", map[string]any{"x": 3}); out != "x=3 s=<nil>" {
				t.Errorf("child fake__echo: %q", out)
			}
			starts := 0
			for _, l := range fakeLog(logPath) {
				if strings.HasPrefix(l, "initialize ") {
					starts++
				}
			}
			own := child.ownMgr != nil && child.own["fake"]
			if want := map[string]int{"": 1, mcpserver.InstanceAgent: 2}[inst]; starts != want || own != (inst == mcpserver.InstanceAgent) {
				t.Errorf("connections %d (want %d), child's own %v", starts, want, own)
			}
		})
	}
}
