package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

// loopFireHarness is a harness with a counting client (the gate) and no
// plan auto-advance, so added steps stay todo until a firing starts them.
func loopFireHarness(t *testing.T) (*Harness, *gateRunner) {
	t.Helper()
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	return h, g
}

// addSubStep adds one ready sub step: agent: sub, an effort, files: so the
// plan says what may run at once (plan.add, as a person's dunctl does).
func addSubStep(t *testing.T, h *Harness, title, files string) {
	t.Helper()
	p := map[string]any{"title": title, "effort": "low", "agent": "sub", "files": []string{files}, "done_when": "`true`"}
	if _, msg := ctlCall(t, h, h.control.token, "plan.add", p); msg != "" {
		t.Fatal(msg)
	}
}

// TestPlanLoopFire is the composition test for a loop's plan action (F7):
// dund delivers the firing to the engine as a LoopFire command — no user
// message, so the engine's own turn loop is not involved (the dund half,
// command delivery and the gated count of a skipped run, is
// TestSchedPlanLoop in internal/dund/schedule_test.go) — and the engine
// picks the work with no model call: nothing is queued for the main
// session's model, and the steps start through the same agent-run path a
// person's dunctl uses. plan <step> starts that step's sub-agent when the
// step is ready; plan alone starts every ready agent: sub step up to
// agents.max; a firing with nothing to start is skipped, and dund counts
// the skipped run as a gated one.
func TestPlanLoopFire(t *testing.T) {
	// --- plan alone: every ready agent: sub step, up to agents.max ---
	h, _ := loopFireHarness(t)
	addSubStep(t, h, "one", "a/")
	addSubStep(t, h, "two", "b/")
	addSubStep(t, h, "three", "c/") // steps 1, 2, 3, all ready
	h.notes()                       // drain plan.add's own notice: the firing must add none

	res := h.LoopFire("", "")
	if res.Skipped || len(res.Started) != 2 || res.Started[0] != "1" || res.Started[1] != "2" {
		t.Fatalf("plan alone: %+v", res)
	}
	if n := h.notes(); len(n) != 0 {
		t.Errorf("the firing queued %d note(s) for the model: %v", len(n), n)
	}
	pl := h.currentPlan()
	if pl.Get("1").Status != taskgraph.Doing || !h.stepHasChild("1") || !h.stepHasChild("2") {
		t.Errorf("steps 1, 2 not started: %+v %+v", pl.Get("1"), pl.Get("2"))
	}
	if s := pl.Get("3"); s.Status != taskgraph.Todo || h.stepHasChild("3") {
		t.Errorf("step 3 started over agents.max: %+v", s)
	}

	// --- plan <step>: that step's sub-agent, when the step is ready ---
	h2, _ := loopFireHarness(t)
	addSubStep(t, h2, "one", "a/")
	if _, msg := ctlCall(t, h2, h2.control.token, "plan.add", map[string]any{
		"title": "two", "effort": "low", "agent": "sub", "needs": []string{"1"}, "done_when": "`true`",
	}); msg != "" {
		t.Fatal(msg)
	}
	h2.notes() // drain plan.add's own notice
	// Step 2 needs 1, which is todo: not ready, so the firing skips.
	if res := h2.LoopFire("2", ""); !res.Skipped || !strings.Contains(res.Why, "not ready") {
		t.Errorf("plan <step> on an unready step: %+v", res)
	}
	res = h2.LoopFire("1", "")
	if res.Skipped || len(res.Started) != 1 || res.Started[0] != "1" {
		t.Fatalf("plan <step>: %+v", res)
	}
	if s := h2.currentPlan().Get("1"); s.Status != taskgraph.Doing || !h2.stepHasChild("1") {
		t.Errorf("step 1: %+v", s)
	}
	if n := h2.notes(); len(n) != 0 {
		t.Errorf("the firing queued %d note(s) for the model: %v", len(n), n)
	}
	// Nothing can go now: step 1 has its child, step 2 waits on it.
	if res := h2.LoopFire("", ""); !res.Skipped || !strings.Contains(res.Why, "no step can go") {
		t.Errorf("nothing can go: %+v", res)
	}
	// An unknown step, and a step that is not the sub-agent's, skip.
	if res := h2.LoopFire("9", ""); !res.Skipped || !strings.Contains(res.Why, "no step 9") {
		t.Errorf("unknown step: %+v", res)
	}
	if _, msg := ctlCall(t, h2, h2.control.token, "plan.add", map[string]any{"title": "main", "done_when": "`true`"}); msg != "" {
		t.Fatal(msg)
	}
	h2.notes()
	if res := h2.LoopFire("3", ""); !res.Skipped || !strings.Contains(res.Why, "agent:") {
		t.Errorf("a non-sub step started: %+v", res)
	}

	// --- conduct on: conduct gives every ready step to a sub-agent itself ---
	h3, _ := harness(t, func(c *Config) { c.Client = newGate(); c.Conduct = true })
	addSubStep(t, h3, "one", "a/")
	if res := h3.LoopFire("", ""); !res.Skipped || !strings.Contains(res.Why, "conduct") {
		t.Errorf("conduct on: %+v", res)
	}
}

// TestPlanLoopRunningStepSkips is the composition test for a plan <step>
// loop on a step a child already works: the firing skips — a second agent
// on a running step would break node ownership (AB2) — and the skipped
// run counts as a gated one at dund (TestSchedPlanLoop).
func TestPlanLoopRunningStepSkips(t *testing.T) {
	h, _ := loopFireHarness(t)
	addSubStep(t, h, "one", "a/")
	h.notes() // drain plan.add's own notice

	// A person starts the step: the child runs (the gate is closed, so it
	// stays running).
	if out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" || !strings.Contains(out, "Started child") {
		t.Fatalf("agent.run: %q %q", out, msg)
	}
	before := len(h.agentList())

	res := h.LoopFire("1", "")
	if !res.Skipped || !strings.Contains(res.Why, "already has a sub-agent") {
		t.Fatalf("a running step's firing: %+v", res)
	}
	if n := len(h.agentList()); n != before {
		t.Errorf("a second agent started on the step: %d children, want %d", n, before)
	}
	if s := h.currentPlan().Get("1"); s.Status != taskgraph.Doing || !h.stepHasChild("1") {
		t.Errorf("step 1 after the skip: %+v", s)
	}
	if n := h.notes(); len(n) != 0 {
		t.Errorf("the skip queued %d note(s) for the model: %v", len(n), n)
	}
}
