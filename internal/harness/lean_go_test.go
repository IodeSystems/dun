package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

// goPlan: 1 and 4 can go (ready, an effort, own files); 2 has no effort; 3
// needs 1; 5's files overlap 4's.
const goPlan = "# Plan: x\n\n" +
	"## 1 [ ] one\neffort: low · files: a/\ndone when: `true`\n\n" +
	"## 2 [ ] two\nfiles: b/\ndone when: `true`\n\n" +
	"## 3 [ ] three\neffort: low · needs: 1 · files: c/\ndone when: `true`\n\n" +
	"## 4 [ ] four\neffort: 2.5 · files: d/\ndone when: `true`\n\n" +
	"## 5 [ ] five\neffort: high · files: d/x.go\ndone when: `true`\n"

func goIDs(ns []*taskgraph.Node) string {
	var ids []string
	for _, n := range ns {
		ids = append(ids, n.ID)
	}
	return strings.Join(ids, ",")
}

// Eligibility: ready, an effort, no child; the step dun gave the parent
// counts until the parent has had more than one round on it; a step the
// model started never does.
func TestLean_GoEligible(t *testing.T) {
	g := newGate()
	h, _ := leanHarness(t, func(c *Config) { c.Client = g })
	if _, err := h.LeanPlanImport(goPlan, "", false); err != nil {
		t.Fatal(err)
	}
	pl := h.leanPlanNow()
	if s := pl.Get("1"); s.Status != taskgraph.Doing || s.Owner != leanParentOwner {
		t.Fatalf("step 1 not given to the parent: %+v", s)
	}
	if got := goIDs(h.leanGoEligible(pl, false)); got != "1,4,5" {
		t.Errorf("eligible: %s", got)
	}
	if got := goIDs(h.leanGoEligible(pl, true)); got != "4,5" {
		t.Errorf("todo only: %s", got)
	}
	h.lean.mu.Lock()
	h.lean.rootRounds += 2 // the parent worked step 1
	h.lean.mu.Unlock()
	if got := goIDs(h.leanGoEligible(pl, false)); got != "4,5" {
		t.Errorf("after the parent's rounds: %s", got)
	}
	// The model starts 4: it is the parent's, and 1 goes back to todo (ready).
	if _, msg := ctlCall(t, h, h.lean.token, "plan.start", map[string]any{"id": "4"}); msg != "" {
		t.Fatal(msg)
	}
	if got := goIDs(h.leanGoEligible(h.leanPlanNow(), false)); got != "1,5" {
		t.Errorf("after the model's start of 4: %s", got)
	}
}

// go --dry lists and starts nothing; go starts the picks through agent run,
// leaves an overlapping step and the ones over agents.max, and says why.
func TestLean_PlanGo(t *testing.T) {
	g := newGate()
	h, _ := leanHarness(t, func(c *Config) { c.Client = g })
	if _, err := h.LeanPlanImport(goPlan, "", false); err != nil {
		t.Fatal(err)
	}
	call := func(p map[string]any) string {
		t.Helper()
		out, msg := ctlCall(t, h, h.lean.token, "plan.go", p)
		if msg != "" {
			t.Fatal(msg)
		}
		return out
	}
	dry := call(map[string]any{"dry": true})
	for _, want := range []string{"Would start:", "step 1 · one · low → low (no model: child default): ",
		"step 4 · four · 2.5 → medium (no model: child default): ", ", effort high", // no client: the default ladder
		"step 5: files overlap step 4"} {
		if !strings.Contains(dry, want) {
			t.Errorf("dry: no %q in\n%s", want, dry)
		}
	}
	if len(h.agentList()) != 0 || h.leanPlanNow().Get("4").Status != taskgraph.Todo {
		t.Fatalf("dry started something:\n%s", dry)
	}
	out := call(map[string]any{})
	if !strings.Contains(out, "Started:") || !strings.Contains(out, "Started child 1 on step 1") || !strings.Contains(out, "on step 4") ||
		!strings.Contains(out, "step 5: files overlap step 4") {
		t.Errorf("go:\n%s", out)
	}
	pl := h.leanPlanNow()
	if !childOwned(pl.Get("1")) || !childOwned(pl.Get("4")) || pl.Get("5").Status != taskgraph.Todo {
		t.Errorf("after go: 1 %q, 4 %q, 5 %v", pl.Get("1").Owner, pl.Get("4").Owner, pl.Get("5").Status)
	}
	// Both slots (agents.max 2) are taken: nothing more starts; 2 (no effort)
	// is the parent's now.
	out = call(map[string]any{})
	if !strings.Contains(out, "step 5: files overlap busy step 4") || len(h.agentList()) != 2 {
		t.Errorf("second go:\n%s", out)
	}
	g.open(64)
}

// agents.max caps go: the rest are left, named.
func TestLean_PlanGoCap(t *testing.T) {
	t.Setenv("DUN_AGENTS_MAX", "1")
	g := newGate()
	h, _ := leanHarness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	if _, err := h.LeanPlanImport(goPlan, "", false); err != nil {
		t.Fatal(err)
	}
	out, msg := ctlCall(t, h, h.lean.token, "plan.go", map[string]any{})
	if msg != "" {
		t.Fatal(msg)
	}
	if !strings.Contains(out, "on step 1") || !strings.Contains(out, "step 4: agents.max 1 reached") || len(h.agentList()) != 1 {
		t.Errorf("go at max 1:\n%s", out)
	}
	g.open(64)
}

// The notice: said when a todo step can go that the last notice did not
// name; not again for the same set, nor for a set that only shrank; off
// under conduct.
func TestLean_GoNotice(t *testing.T) {
	g := newGate()
	h, _ := leanHarness(t, func(c *Config) { c.Client = g })
	add := func(title, effort string) {
		t.Helper()
		p := map[string]any{"title": title, "done_when": "`true`", "files": []string{title + "/"}}
		if effort != "" {
			p["effort"] = effort
		}
		if _, msg := ctlCall(t, h, h.lean.token, "plan.add", p); msg != "" {
			t.Fatal(msg)
		}
	}
	add("a", "low") // the parent's: the advance notice names it, not this one
	if note := h.liftQueued(""); strings.Contains(note, "can go to sub-agents") {
		t.Errorf("first add: %q", note)
	}
	add("b", "low")
	if note := h.liftQueued(""); !strings.Contains(note, "[plan] step 2 can go to sub-agents; none runs them until `dunctl plan go`") {
		t.Errorf("second add: %q", note)
	}
	add("c", "") // no effort: not eligible, the set is the same
	if note := h.liftQueued(""); strings.Contains(note, "can go") {
		t.Errorf("same set: %q", note)
	}
	add("d", "medium")
	if note := h.liftQueued(""); !strings.Contains(note, "[plan] steps 2, 4 can go to sub-agents") {
		t.Errorf("new step: %q", note)
	}
	if _, msg := ctlCall(t, h, h.lean.token, "plan.drop", map[string]any{"id": "4", "reason": "not needed"}); msg != "" {
		t.Fatal(msg)
	}
	if note := h.liftQueued(""); strings.Contains(note, "can go") {
		t.Errorf("shrunk set: %q", note)
	}
	if got := leanGoNoticeText([]string{"3", "5"}); got != "[plan] steps 3, 5 can go to sub-agents; none runs them until `dunctl plan go` (--dry: the list)." {
		t.Errorf("text: %s", got)
	}
}

func TestLean_GoNoticeConductOff(t *testing.T) {
	g := newGate()
	h, _ := leanHarness(t, func(c *Config) { c.Client = g; c.Conduct = true; c.ConductMax = 1 })
	addSteps(t, h, "a", "b")
	if note := h.liftQueued(""); strings.Contains(note, "can go to sub-agents") {
		t.Errorf("conduct: %q", note)
	}
	if out, _ := ctlCall(t, h, h.lean.token, "plan.go", map[string]any{}); !strings.Contains(out, "Conduct is on") {
		t.Errorf("go under conduct: %q", out)
	}
	g.open(64)
}
