package harness

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/modelperm"
)

// loopFireHarness is a harness with a counting client (the gate), dund's
// spawn (stepLink) and no plan auto-advance, so added steps stay todo
// until a firing starts them.
func loopFireHarness(t *testing.T) (*Harness, *gateRunner) {
	t.Helper()
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true; c.Peers = &stepLink{} })
	pinAgentsMax(t, h, 2) // the firings below count to 2 (the default is 4)
	return h, g
}

// addSubStep adds one ready sub step: agent: sub, an effort, files: so the
// plan says what may run at once (plan.add, as a person's dunctl does).
func addSubStep(t *testing.T, h *Harness, title, files string) {
	t.Helper()
	p := map[string]any{"title": title, "effort": "low", "agent": "sub", "files": []string{files}, "done_when": "`true`"}
	if _, msg := planDo(t, h, "plan.add", p); msg != "" {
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
	parallel(t)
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
	if _, msg := planDo(t, h2, "plan.add", map[string]any{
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
	if _, msg := planDo(t, h2, "plan.add", map[string]any{"title": "main", "done_when": "`true`"}); msg != "" {
		t.Fatal(msg)
	}
	h2.notes()
	if res := h2.LoopFire("3", ""); !res.Skipped || !strings.Contains(res.Why, "agent:") {
		t.Errorf("a non-sub step started: %+v", res)
	}

	// --- conduct on: conduct gives every ready step to a sub-agent itself ---
	h3, _, _ := stepHarness(t, func(c *Config) { c.Conduct = true })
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
	parallel(t)
	h, _ := loopFireHarness(t)
	addSubStep(t, h, "one", "a/")
	h.notes() // drain plan.add's own notice

	// A person starts the step: the child runs (the gate is closed, so it
	// stays running).
	if out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" || !strings.Contains(out, "Started child") {
		t.Fatalf("agent.run: %q %q", out, msg)
	}
	before := h.kidsRunning()

	res := h.LoopFire("1", "")
	if !res.Skipped || !strings.Contains(res.Why, "already has a sub-agent") {
		t.Fatalf("a running step's firing: %+v", res)
	}
	if n := h.kidsRunning(); n != before {
		t.Errorf("a second agent started on the step: %d children, want %d", n, before)
	}
	if s := h.currentPlan().Get("1"); s.Status != taskgraph.Doing || !h.stepHasChild("1") {
		t.Errorf("step 1 after the skip: %+v", s)
	}
	if n := h.notes(); len(n) != 0 {
		t.Errorf("the skip queued %d note(s) for the model: %v", len(n), n)
	}
}

// TestPlanLoopGateOutputInBrief is the composition test for a plan loop's
// gate output (F7): the loop's gate passed — dund ran it, the firing
// carries its output — and the step's sub-agent's brief carries it as
// "Gate output", ahead of the report request, which stays the brief's
// end. A bare output (no block of its own) is headed as such. A dispatch
// no loop fired carries no gate.
func TestPlanLoopGateOutputInBrief(t *testing.T) {
	parallel(t)
	h, _ := loopFireHarness(t)
	addSubStep(t, h, "one", "a/")
	addSubStep(t, h, "two", "b/")
	h.notes() // drain plan.add's own notice: the firing must add none

	// dund carries the gate's output as a block that already says "Gate
	// output (exit 0)" (schedgate.go's gateBlock): it rides as it is.
	gate := "Gate output (exit 0):\n```\n$ make check\nok\n```"
	res := h.LoopFire("1", gate)
	if res.Skipped || len(res.Started) != 1 || res.Started[0] != "1" {
		t.Fatalf("plan <step> with a gate: %+v", res)
	}
	brief := spawnedBrief(t, h, 1)
	for _, want := range []string{"Gate output", "$ make check", "ok"} {
		if !strings.Contains(brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, brief)
		}
	}
	if i, j := strings.Index(brief, "Gate output"), strings.Index(brief, "When it is done,"); i < 0 || j < 0 || i > j {
		t.Errorf("the gate is not in the brief ahead of the report request:\n%s", brief)
	}

	// A bare gate output is headed as such.
	if res := h.LoopFire("2", "all green"); res.Skipped {
		t.Fatalf("plan <step> with a bare gate: %+v", res)
	}
	brief2 := spawnedBrief(t, h, 2)
	if !strings.Contains(brief2, "Gate output:\nall green") {
		t.Errorf("a bare gate output lacks its heading:\n%s", brief2)
	}

	// The absence: a dispatch no loop fired (a person's agent run) carries
	// no gate.
	h2, _ := loopFireHarness(t)
	addSubStep(t, h2, "one", "a/")
	h2.notes()
	if out, msg := ctlCall(t, h2, h2.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" || !strings.Contains(out, "Started child") {
		t.Fatalf("agent.run: %q %q", out, msg)
	}
	brief3 := spawnedBrief(t, h2, 1)
	if strings.Contains(brief3, "Gate output") {
		t.Errorf("a person's dispatch carries a gate:\n%s", brief3)
	}
}

// TestPlanLoopEndsWhenStepDone is the composition test for a loop bound
// to a step (F7): the engine holds the binding from dund's LoopFire
// (BindPlanLoop — a skipped firing binds too), the step's child works it,
// its run ends in a join, and the join's conformance pass — done-when
// passed, the join conforms — ends the loop through the engine's LoopEnd
// (wired to dund's sched cancel by cmd/dun). The binding goes with the
// loop: nothing ends it twice. A join whose done-when fails does not end
// it: the step goes back, its loop goes on.
func TestPlanLoopEndsWhenStepDone(t *testing.T) {
	parallel(t)
	// --- the step's done-when passes at its join: the loop ends ---
	rec := &stepRec{}
	var mu sync.Mutex
	var ended []string
	h, _, _ := stepHarness(t, rec.opt, func(c *Config) { c.Conduct = true })
	h.SetLoopEnd(func(loop int, step string) {
		mu.Lock()
		ended = append(ended, fmt.Sprintf("%d:%s", loop, step))
		mu.Unlock()
	})
	h.BindPlanLoop(7, "1")
	if _, err := h.PlanImport("# Plan: x\n\n## 1 [ ] a\neffort: low · agent: sub\ndone when: `true`\n", "", false); err != nil {
		t.Fatal(err)
	}
	reportStep(t, h, "1", "done", nil)
	waitUntil(t, "the loop to end at step 1's join", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(ended) == 1
	})
	mu.Lock()
	got := append([]string(nil), ended...)
	mu.Unlock()
	if got[0] != "7:1" {
		t.Errorf("the loop bound to step 1 ended as %v, want [7:1]", got)
	}
	if j, _ := rec.last(stepJoined); j.OK == nil || !*j.OK {
		t.Errorf("the join did not conform: %+v", j)
	}
	// The binding went with the loop: the step's done moment does not end
	// it again.
	h.loopStepDone("1")
	mu.Lock()
	got = append([]string(nil), ended...)
	mu.Unlock()
	if len(got) != 1 {
		t.Errorf("an ended loop ended again: %v", got)
	}

	// --- the step's done-when fails at its join: the loop goes on ---
	rec2 := &stepRec{}
	var mu2 sync.Mutex
	var ended2 []string
	h2, _, _ := stepHarness(t, rec2.opt, func(c *Config) { c.Conduct = true })
	h2.SetLoopEnd(func(loop int, step string) {
		mu2.Lock()
		ended2 = append(ended2, fmt.Sprintf("%d:%s", loop, step))
		mu2.Unlock()
	})
	h2.BindPlanLoop(8, "1")
	if _, err := h2.PlanImport("# Plan: x\n\n## 1 [ ] a\neffort: low · agent: sub\ndone when: `test -f nope.txt`\n", "", false); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= doneRetries; i++ { // the check sends it back twice, then the report goes
		reportStep(t, h2, "1", "done", nil)
	}
	waitUntil(t, "the join of step 1", func() bool { _, ok := rec2.last(stepJoined); return ok })
	if j, _ := rec2.last(stepJoined); j.OK != nil && *j.OK {
		t.Fatalf("the join conformed with a failing done-when: %+v", j)
	}
	mu2.Lock()
	got2 := append([]string(nil), ended2...)
	mu2.Unlock()
	if len(got2) != 0 {
		t.Errorf("a failing done-when ended the loop: %v", got2)
	}
}

// TestPlanLoopFire_MoveRefusedNotAsked: a plan firing has no person
// behind it. A step whose sub-agent needs a costlier model (here tier
// high, "big") is refused and reported skipped; the person is never
// asked — the ask would wait on nobody, holding the engine's reader.
func TestPlanLoopFire_MoveRefusedNotAsked(t *testing.T) {
	parallel(t)
	var built []askedUnder
	a := &gateAsker{answer: modelperm.AllowOnce} // a yes, were it asked
	h := gateParent(t, &built, a)
	h.cfg.Tiers = []Tier{{Name: TierHigh, Provider: "local", Model: "big"}}
	h.cfg.Peers = &stepLink{}
	if _, msg := planDo(t, h, "plan.add", map[string]any{
		"title": "costly", "effort": "3", "agent": "sub", "files": []string{"a/"}, "done_when": "`true`",
	}); msg != "" {
		t.Fatal(msg)
	}
	res := h.LoopFire("1", "")
	if !res.Skipped || !strings.Contains(res.Why, "plan firing") {
		t.Fatalf("firing: %+v", res)
	}
	if len(a.asked) != 0 {
		t.Errorf("the person was asked: %v", a.asked)
	}
	if h.stepHasChild("1") {
		t.Error("a child started")
	}
}

// spawnedBrief is the brief of h's n-th spawn request to dund (1-based).
func spawnedBrief(t *testing.T, h *Harness, n int) string {
	t.Helper()
	sp := h.cfg.Peers.(*stepLink).got()
	if len(sp) < n {
		t.Fatalf("%d spawns, want %d", len(sp), n)
	}
	return sp[n-1].Brief
}
