package harness

import (
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

func TestPlanAdvanceOff(t *testing.T) {
	parallel(t)
	for env, off := range map[string]bool{"": false, "1": false, "0": true, "false": true, "OFF": true, "no": true, "yes": false} {
		if PlanAdvanceOff(env) != off {
			t.Errorf("%q: want off=%v", env, off)
		}
	}
}

// The wording rule: low or medium with a done when leads with the
// hand-off; high (or no effort) says work on it here.
func TestAdvanceNotice(t *testing.T) {
	parallel(t)
	low := &taskgraph.Node{ID: "3", Title: "add the flag", Effort: "low", DoneWhen: "go test ./cmd passes"}
	text, rec := advanceNotice(low, true)
	want := "[plan] step 3 is now yours: add the flag · effort: low\ndone when: go test ./cmd passes\n" +
		"Self-contained (clear done when, few files)? Hand it off: dunctl agent run --step 3. Otherwise work on it here."
	if text != want || rec != recommendHandoff {
		t.Errorf("low:\n%s\n%s", text, rec)
	}
	high := &taskgraph.Node{ID: "4", Title: "redesign", Effort: "high", DoneWhen: "the bench is 2x"}
	text, rec = advanceNotice(high, true)
	want = "[plan] step 4 is now yours: redesign · effort: high\ndone when: the bench is 2x\n" +
		"Work on it here; hand off sub-steps if they are self-contained."
	if text != want || rec != recommendHere {
		t.Errorf("high:\n%s\n%s", text, rec)
	}
	if _, rec := advanceNotice(&taskgraph.Node{ID: "5", Title: "x", Effort: "medium", DoneWhen: "y"}, true); rec != recommendHandoff {
		t.Errorf("medium: %s", rec)
	}
	if _, rec := advanceNotice(&taskgraph.Node{ID: "6", Title: "x", DoneWhen: "y"}, true); rec != recommendHere {
		t.Errorf("no effort: %s", rec)
	}
	if got := waitingNotice([][2]string{{"2", "1"}}); got != "[plan] waiting on step 2 (child 1); nothing else is ready." {
		t.Errorf("waiting: %s", got)
	}
	if got := waitingNotice([][2]string{{"2", "1"}, {"5", "3"}}); got != "[plan] waiting on steps 2 (child 1), 5 (child 3); nothing else is ready." {
		t.Errorf("waiting, two: %s", got)
	}
}

// advanceRec records a harness's effort and plan_advance events.
type advanceRec struct {
	mu      sync.Mutex
	efforts []EffortNote
	adv     []PlanAdvanceNote
}

func (a *advanceRec) opt(c *Config) {
	c.Effort = EffortXHigh
	c.OnEffort = func(n EffortNote) { a.mu.Lock(); a.efforts = append(a.efforts, n); a.mu.Unlock() }
	c.OnPlanAdvance = func(n PlanAdvanceNote) { a.mu.Lock(); a.adv = append(a.adv, n); a.mu.Unlock() }
}

// take is the events since the last take, as "source:step" and "step:recommend".
func (a *advanceRec) take() (eff, adv []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, e := range a.efforts {
		eff = append(eff, e.Source+":"+e.Step)
	}
	for _, p := range a.adv {
		adv = append(adv, p.Step+":"+p.Recommend)
	}
	a.efforts, a.adv = nil, nil
	return eff, adv
}

func eqs(a []string, b ...string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }

// The whole sequence: the first add assigns step 1 (its effort, a notice);
// a hand-off restores the level and advances to the next ready step that
// does not need the child's; a close restores and advances; nothing ready
// while a child works says so; the model's dunctl plan start wins over dun's
// step; a step-up resets on the step change.
func Test_PlanAdvance(t *testing.T) {
	rec := &advanceRec{}
	h, _ := harness(t, rec.opt, func(c *Config) { c.Peers = &stepLink{} })
	tok := h.control.token
	call := func(method string, p map[string]any) string {
		t.Helper()
		out, msg := planOrCtl(t, h, tok, method, p)
		if msg != "" {
			t.Fatalf("%s %v: %s", method, p, msg)
		}
		return out
	}
	// Planning (no step): the session's level.
	if w := h.requestEffort(h.base()); w != "" {
		t.Errorf("no step: %q", w)
	}
	// Points whose decimal hits the level each check names (USER
	// 2026-12-01: the parent's step is its decimal on the model's ladder,
	// low, medium, high, xhigh here; low-low .0 low, 2.3 medium, high .5).
	call("plan.add", map[string]any{"title": "flag", "effort": "low-low", "agent": "sub", "done_when": "go test ./cmd passes"})
	eff, adv := rec.take()
	if !eqs(eff, "step:1") || !eqs(adv, "1:handoff") {
		t.Fatalf("first add: %v %v", eff, adv)
	}
	if s := h.currentPlan().Get("1"); s.Status != taskgraph.Doing || s.Owner != "parent" {
		t.Errorf("step 1: %+v", s)
	}
	if note := h.liftQueued("", ""); !strings.Contains(note, "[plan] step 1 is now yours: flag · effort: low-low") ||
		!strings.Contains(note, "Hand it off: dunctl agent run --step 1") {
		t.Errorf("notice: %q", note)
	}
	if w := h.requestEffort(h.base()); w != "low" {
		t.Errorf("step 1's effort: %q", w)
	}
	call("plan.add", map[string]any{"title": "design", "effort": "high", "done_when": "the doc is written"})
	call("plan.add", map[string]any{"title": "wire", "effort": "2.3", "needs": []string{"1"}, "done_when": "it runs"})
	if eff, adv := rec.take(); len(eff)+len(adv) != 0 {
		t.Errorf("adds while the parent has a step: %v %v", eff, adv)
	}
	// Hand-off: the child takes 1; the parent's level is back, then step 2.
	call("agent.run", map[string]any{"step": "1"})
	eff, adv = rec.take()
	if !eqs(eff, "restore:", "step:2") || !eqs(adv, "2:here") {
		t.Fatalf("hand-off: %v %v", eff, adv)
	}
	if w := h.requestEffort(h.base()); w != "high" {
		t.Errorf("step 2's effort: %q", w)
	}
	// Close 2: restore; 3 needs the child's 1: waiting.
	h.liftQueued("", "")
	call("plan.close", map[string]any{"id": "2", "account": "written"})
	eff, adv = rec.take()
	if !eqs(eff, "restore:") || len(adv) != 0 {
		t.Errorf("close 2: %v %v", eff, adv)
	}
	if note := h.liftQueued("", ""); !strings.Contains(note, "[plan] waiting on step 1 (child site:kid1); nothing else is ready.") {
		t.Errorf("waiting: %q", note)
	}
	if w := h.requestEffort(h.base()); w != "" {
		t.Errorf("waiting: the session's level, got %q", w)
	}
	// The parent closes the child's step: 3 is next.
	call("plan.close", map[string]any{"id": "1", "account": "the child's report checked"})
	if eff, adv := rec.take(); !eqs(eff, "step:3") || !eqs(adv, "3:handoff") {
		t.Errorf("close 1: %v %v", eff, adv)
	}
	// The model starts 4: dun's 3 goes back to todo; 4 is the parent's.
	call("plan.add", map[string]any{"title": "docs", "effort": "low-low", "done_when": "docs updated"})
	call("plan.start", map[string]any{"id": "4"})
	if s := h.currentPlan().Get("3"); s.Status != taskgraph.Todo || s.Owner != "" {
		t.Errorf("dun's step 3 after the model's start: %+v", s)
	}
	if eff, _ := rec.take(); !eqs(eff, "step:4") {
		t.Errorf("start 4: %v", eff)
	}
	// Step-up on 4, reset when the step changes.
	h.noteResult(true)
	h.noteResult(true)
	// It raises the thinking rung: the level and its event stay (USER
	// 2026-12-07).
	if w := h.requestEffort(h.base()); w != "low" || h.control.bump != 1 {
		t.Errorf("step-up: %q, rung %d", w, h.control.bump)
	}
	if eff, _ := rec.take(); len(eff) != 0 {
		t.Errorf("step-up event: %v", eff)
	}
	call("plan.close", map[string]any{"id": "4", "account": "done"})
	if eff, _ := rec.take(); !eqs(eff, "restore:", "step:3") {
		t.Errorf("close 4: %v", eff)
	}
	if w := h.requestEffort(h.base()); w != "medium" {
		t.Errorf("step 3 after the step-up on 4: %q (want its own medium)", w)
	}
	// Starting the step dun gave is taking it: no error, and dun keeps off it.
	call("plan.start", map[string]any{"id": "3"})
	// The person's /effort wins; its event is the only one.
	if err := h.SetEffort("1.0"); err != nil {
		t.Fatal(err)
	}
	if w := h.requestEffort(h.base()); w != "" {
		t.Errorf("/effort: %q", w)
	}
	if eff, _ := rec.take(); !eqs(eff, "user:") {
		t.Errorf("/effort event: %v", eff)
	}
}

// DUN_PLAN_ADVANCE=0: no step is given; the model starts its own.
func Test_PlanAdvanceOff(t *testing.T) {
	parallel(t)
	rec := &advanceRec{}
	h, _ := harness(t, rec.opt, func(c *Config) { c.NoPlanAdvance = true })
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "a", "effort": "low", "done_when": "x"}); msg != "" {
		t.Fatal(msg)
	}
	if s := h.currentPlan().Get("1"); s.Status != taskgraph.Todo {
		t.Errorf("step 1: %+v", s)
	}
	if eff, adv := rec.take(); len(eff)+len(adv) != 0 {
		t.Errorf("events: %v %v", eff, adv)
	}
	if _, msg := planDo(t, h, "plan.start", map[string]any{"id": "1"}); msg != "" {
		t.Fatal(msg)
	}
	if eff, adv := rec.take(); !eqs(eff, "step:1") || len(adv) != 0 {
		t.Errorf("start: %v %v", eff, adv)
	}
}

// handoff off (DUN_PLAN_HANDOFF=0): the notice has no hand-off sentence and
// recommends working on the step.
func TestAdvanceNotice_HandoffOff(t *testing.T) {
	parallel(t)
	low := &taskgraph.Node{ID: "3", Title: "add the flag", Effort: "low", DoneWhen: "go test ./cmd passes"}
	text, rec := advanceNotice(low, false)
	if strings.Contains(text, "Hand it off") || strings.Contains(text, "dunctl agent run") || rec != recommendHere {
		t.Errorf("handoff off:\n%s\n%s", text, rec)
	}
	d, _ := nudgeDef(nudgePlanAdvance)
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "DUN_PLAN_HANDOFF" {
				return v
			}
			return ""
		}
	}
	for v, want := range map[string]int{"": 1, "1": 1, "0": 0, "off": 0} {
		if got := ResolveNudge(d, NudgeInput{Getenv: env(v), DefaultPreset: true}).Knob("handoff"); got != want {
			t.Errorf("DUN_PLAN_HANDOFF=%q: handoff %d, want %d", v, got, want)
		}
	}
}
