package harness

// F17, scenario "fields lock on doing": a plan step whose agent, effort and
// isolation fields are set, moved to [>] doing, refuses changes to those
// fields for the step's duration — by write and by bash alike — and the
// fields are changeable again once the step ends.

import (
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

func TestPlanFields_LockedWhileDoing(t *testing.T) {
	parallel(t)
	// The model's own start (a [>] it writes) locks the fields; a step dun
	// gave it (owner: parent) does not, so no auto-advance here.
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	if _, msg := planDo(t, h, "plan.add", map[string]any{
		"title": "the lock", "effort": "high", "agent": "sub", "isolation": "worktree", "done_when": "ok",
	}); msg != "" {
		t.Fatal(msg)
	}
	path := h.planPath()
	if _, msg := planDo(t, h, "plan.start", map[string]any{"id": "1"}); msg != "" {
		t.Fatal(msg)
	}
	if status(h, "1") != taskgraph.Doing {
		t.Fatalf("step 1 is not [>] doing: %v", status(h, "1"))
	}

	// While doing: each dispatch field is refused, and the refusal is whole —
	// the plan is as it was.
	for _, edit := range [][2]string{
		{"agent: sub", "agent: main"},
		{"effort: high", "effort: low"},
		{"isolation: worktree", "isolation: shared"},
	} {
		out := fileCall(t, h, "write", map[string]any{"path": path, "old": edit[0], "new": edit[1]})
		if !strings.Contains(out, "set for the step's duration") {
			t.Errorf("write %q -> %q while doing: %s", edit[0], edit[1], out)
		}
	}
	b, _ := os.ReadFile(path)
	for _, want := range []string{"agent: sub", "effort: high", "isolation: worktree"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("the plan lost %q while the step is doing:\n%s", want, b)
		}
	}
	if status(h, "1") != taskgraph.Doing {
		t.Error("a refused write changed the step")
	}

	// By bash: refused, put back with the message.
	out := bash(t, h, "sed -i 's/agent: sub/agent: main/' "+path, "set for the step's duration")
	if !strings.Contains(out, "set for the step's duration") || status(h, "1") != taskgraph.Doing {
		t.Errorf("bash agent while doing: %s (%s)", out, status(h, "1"))
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "agent: sub") {
		t.Errorf("not put back:\n%s", b)
	}

	// Once the step ends, the fields are changeable again: the step is
	// dropped, and the same edit is kept.
	if _, msg := planDo(t, h, "plan.drop", map[string]any{"id": "1", "reason": "tested"}); msg != "" {
		t.Fatal(msg)
	}
	if status(h, "1") != taskgraph.Dropped {
		t.Fatalf("step 1 is not [-]: %v", status(h, "1"))
	}
	if out := fileCall(t, h, "write", map[string]any{"path": path, "old": "agent: sub", "new": "agent: main"}); strings.Contains(out, "set for the step's duration") {
		t.Errorf("the agent change after the step ended: %s", out)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "agent: main") {
		t.Errorf("the edit was not kept:\n%s", b)
	}
}
