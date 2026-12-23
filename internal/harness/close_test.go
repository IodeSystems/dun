package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

// Closing a todo step starts it, then closes it: still with an account,
// still only when its needs are done; a step a child owns is refused.
func Test_CloseTodoStarts(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	add := func(title string, needs ...string) {
		if _, msg := planDo(t, h, "plan.add", map[string]any{"title": title, "needs": needs, "done_when": "ok"}); msg != "" {
			t.Fatal(msg)
		}
	}
	add("a")
	add("b", "1")
	add("c")
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1"}); !strings.Contains(msg, "needs an account") {
		t.Errorf("no account: %q", msg)
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "2", "account": "x"}); !strings.Contains(msg, "cannot start") {
		t.Errorf("needs not done: %q", msg)
	}
	if out, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "did it"}); msg != "" || !strings.Contains(out, "Step 1 is [x] done") {
		t.Errorf("close a todo: %q %q", out, msg)
	}
	if s := h.currentPlan().Get("1"); s.Status != taskgraph.Done || s.Account != "did it" {
		t.Errorf("step 1: %+v", s)
	}
	if out, msg := planDo(t, h, "plan.block", map[string]any{"id": "2", "reason": "waits on a key"}); msg != "" || h.currentPlan().Get("2").Status != taskgraph.Blocked {
		t.Errorf("block a todo: %q %q", out, msg)
	}
	_ = h.planEdit(func(p *taskgraph.Graph) error { p.Get("3").Owner = "child 4"; return nil })
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "3", "account": "x"}); !strings.Contains(msg, "child 4") {
		t.Errorf("a child's step: %q", msg)
	}
}
