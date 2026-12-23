package harness

import (
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
)

// A block in the plan file takes the blocker as fields (blocked by, ready
// when), not words stuffed into the reason, and a step its editor moves on
// from blocked without them has none (i_1m9y3x3xp65t1qjcac5hfs).
func Test_BlockWithBlocker(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	tok := h.control.token
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "review", "done_when": "`true`"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := planDo(t, h, "plan.block", map[string]any{"id": "1", "reason": "his review", "blocked_by": " vranovaz ", "ready_when": "he approves"}); msg != "" {
		t.Fatal(msg)
	}
	n := h.currentPlan().Get("1")
	if planfile.BlockedBy(n) != "vranovaz" || planfile.ReadyWhen(n) != "he approves" || n.Why != "his review" {
		t.Fatalf("blocked: %+v", n)
	}
	if r := h.Plan().Rows[0]; r.BlockedBy != "vranovaz" || r.ReadyWhen != "he approves" {
		t.Fatalf("the plan row: %+v", r)
	}
	if out, msg := ctlCall(t, h, tok, "plan.show", map[string]any{}); msg != "" || !strings.Contains(out, "blocked by: vranovaz") {
		t.Fatalf("show: %q %q", out, msg)
	}
	if _, msg := planDo(t, h, "plan.start", map[string]any{"id": "1"}); msg != "" {
		t.Fatal(msg)
	}
	if n := h.currentPlan().Get("1"); planfile.BlockedBy(n) != "" || planfile.ReadyWhen(n) != "" {
		t.Fatalf("started again, the blocker stays: %+v", n.Meta)
	}
}

// plan add takes --agent: a new step dun gives the parent at once can be a
// sub-agent's from the start; and one dun gave the parent can be handed to
// a sub-agent by editing its agent line, where it had to be dropped and
// added again (i_1m9y3z8c1dj5yz4p9czg1g). A step the model started itself
// keeps its dispatch fields for its duration, as before.
func Test_AddAgentAndHandBack(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "a", "done_when": "`true`", "agent": "Sub"}); msg != "" {
		t.Fatal(msg)
	}
	if n := h.currentPlan().Get("1"); planfile.Agent(n) != "sub" {
		t.Fatalf("plan add --agent sub: %+v", n.Meta)
	}
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "b", "done_when": "`true`"}); msg != "" {
		t.Fatal(msg)
	}
	stored := h.currentPlan()
	id := ""
	for _, n := range stored.Nodes {
		if n.Status == taskgraph.Doing && n.Owner == parentOwner {
			id = n.ID
		}
	}
	if id == "" {
		t.Fatalf("no step dun gave the parent: %s", planfile.Show(stored))
	}
	next := stored.Clone()
	planfile.SetMeta(next.Get(id), planfile.MetaAgent, map[string]string{"main": "sub", "sub": "main"}[planfile.Agent(stored.Get(id))])
	if err := guardEdit(stored, &next); err != nil {
		t.Fatalf("handing dun's step over: %v", err)
	}
	// Its effort is still the step's for its duration.
	next = stored.Clone()
	next.Get(id).Effort = "high"
	if err := guardEdit(stored, &next); err == nil {
		t.Fatal("an effort change on a [>] step was let through")
	}
	// A step the model started: its agent is set for its duration.
	_ = h.planEdit(func(p *taskgraph.Graph) error { p.Get(id).Owner = ""; return nil })
	stored = h.currentPlan()
	next = stored.Clone()
	planfile.SetMeta(next.Get(id), planfile.MetaAgent, "sub")
	if planfile.Agent(stored.Get(id)) != "sub" {
		if err := guardEdit(stored, &next); err == nil {
			t.Fatal("an agent change on a step the model started was let through")
		}
	}
}

// dunctl plan show right after a bash edit of the plan file reads the
// edit, not the plan before it: it printed the old reason until a second
// call (i_1m9y3zcy86t1bfjysv1tmp). An invalid edit is put back, and the
// command says so.
func Test_PlanCommandsReadTheFileFirst(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	tok := h.control.token
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "review", "done_when": "`true`"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := planDo(t, h, "plan.block", map[string]any{"id": "1", "reason": "old reason"}); msg != "" {
		t.Fatal(msg)
	}
	path := h.planPath()
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), "old reason") {
		t.Fatalf("the plan file: %v\n%s", err, b)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), "old reason", "new reason", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	out, msg := ctlCall(t, h, tok, "plan.show", map[string]any{})
	if msg != "" || !strings.Contains(out, "new reason") || strings.Contains(out, "old reason") {
		t.Fatalf("show after an edit: %q %q", out, msg)
	}
	// An edit that is not valid: put back, and said.
	b, _ = os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), "## 1 [!]", "## 1 [x]", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	out, msg = ctlCall(t, h, tok, "plan.show", map[string]any{})
	if msg != "" || !strings.Contains(out, "put back") || !strings.Contains(out, "1 [!] review") {
		t.Fatalf("show after an invalid edit: %q %q", out, msg)
	}
}

// guardEdit is the plan file's ratchet on next as a text, against stored.
func guardEdit(stored, next *taskgraph.Graph) error {
	if _, probs := plansvc.CheckText(stored, planfile.Markdown(next), plansvc.EditOpts{}); len(probs) > 0 {
		return plansvc.ProblemsError(probs)
	}
	return nil
}
