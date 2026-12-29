package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

// goPlan: 1 and 4 can go (ready, agent: sub, an effort, own files); 2 is
// the main agent's (no agent, no effort); 3 needs 1; 5's files overlap 4's.
const goPlan = "# Plan: x\n\n" +
	"## 1 [ ] one\neffort: low · agent: sub · files: a/\ndone when: `true`\n\n" +
	"## 2 [ ] two\nfiles: b/\ndone when: `true`\n\n" +
	"## 3 [ ] three\neffort: low · agent: sub · needs: 1 · files: c/\ndone when: `true`\n\n" +
	"## 4 [ ] four\neffort: 2.5 · agent: sub · files: d/\ndone when: `true`\n\n" +
	"## 5 [ ] five\neffort: high · agent: sub · files: d/x.go\ndone when: `true`\n"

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
func Test_GoEligible(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g })
	if _, err := h.PlanImport(goPlan, "", false); err != nil {
		t.Fatal(err)
	}
	pl := h.currentPlan()
	if s := pl.Get("1"); s.Status != taskgraph.Doing || s.Owner != parentOwner {
		t.Fatalf("step 1 not given to the parent: %+v", s)
	}
	if got := goIDs(h.goEligible(pl, false)); got != "1,4,5" {
		t.Errorf("eligible: %s", got)
	}
	if got := goIDs(h.goEligible(pl, true)); got != "4,5" {
		t.Errorf("todo only: %s", got)
	}
	h.control.mu.Lock()
	h.control.rootRounds += 2 // the parent worked step 1
	h.control.mu.Unlock()
	if got := goIDs(h.goEligible(pl, false)); got != "4,5" {
		t.Errorf("after the parent's rounds: %s", got)
	}
	// The model starts 4: it is the parent's, and 1 goes back to todo (ready).
	if _, msg := planDo(t, h, "plan.start", map[string]any{"id": "4"}); msg != "" {
		t.Fatal(msg)
	}
	if got := goIDs(h.goEligible(h.currentPlan(), false)); got != "1,5" {
		t.Errorf("after the model's start of 4: %s", got)
	}
}

// go --dry lists and starts nothing; go starts the picks through agent run
// (DAG order), notes a files: collision and starts both, and leaves the ones
// over agents.max with why.
func Test_PlanGo(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.Peers = &stepLink{} })
	if _, err := h.PlanImport(goPlan, "", false); err != nil {
		t.Fatal(err)
	}
	call := func(p map[string]any) string {
		t.Helper()
		out, msg := ctlCall(t, h, h.control.token, "plan.go", p)
		if msg != "" {
			t.Fatal(msg)
		}
		return out
	}
	// agents.max 3: 1, 4 and 5 all fit; 5 overlaps 4 and starts anyway.
	if out, msg := ctlCall(t, h, h.control.token, "plan.set-agent-max", map[string]any{"n": "3"}); msg != "" || !strings.Contains(out, "agents.max 3 (session)") {
		t.Fatalf("set-agent-max: %q %q", out, msg)
	}
	dry := call(map[string]any{"dry": true})
	for _, want := range []string{"Would start:", "step 1 · one · low → low (no model: child default): ",
		"step 4 · four · 2.5 → medium (no model: child default): ", ", effort high", // no client: the default ladder
		"step 5 · five", "Note: steps 4 and 5 both touch d/ and d/x.go"} {
		if !strings.Contains(dry, want) {
			t.Errorf("dry: no %q in\n%s", want, dry)
		}
	}
	if h.kidsRunning() != 0 || h.currentPlan().Get("4").Status != taskgraph.Todo {
		t.Fatalf("dry started something:\n%s", dry)
	}
	out := call(map[string]any{})
	if !strings.Contains(out, "Started child site:kid1 (kid1) on step 1") || !strings.Contains(out, "on step 4") || !strings.Contains(out, "on step 5") ||
		!strings.Contains(out, "Note: steps 4 and 5 both touch d/ and d/x.go") {
		t.Errorf("go:\n%s", out)
	}
	pl := h.currentPlan()
	if !childOwned(pl.Get("1")) || !childOwned(pl.Get("4")) || !childOwned(pl.Get("5")) || h.kidsRunning() != 3 {
		t.Errorf("after go: 1 %q, 4 %q, 5 %q", pl.Get("1").Owner, pl.Get("4").Owner, pl.Get("5").Owner)
	}
	// Step 3 needs 1 (not done): DAG order keeps it out.
	if pl.Get("3").Status != taskgraph.Todo || childOwned(pl.Get("3")) {
		t.Errorf("step 3 started before its needs")
	}
	g.open(64)
}

// set-agent-max: no argument shows the limit; a number sets it for the
// session; junk and 0 are refused.
func Test_SetAgentMax(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.Client = newGate() })
	call := func(n string) (string, string) {
		p := map[string]any{}
		if n != "" {
			p["n"] = n
		}
		return ctlCall(t, h, h.control.token, "plan.set-agent-max", p)
	}
	if out, _ := call(""); !strings.Contains(out, "agents.max 4 (default)") {
		t.Errorf("show: %q", out)
	}
	if out, msg := call("5"); msg != "" || !strings.Contains(out, "agents.max 5 (session)") || h.agentsMax() != 5 {
		t.Errorf("set: %q %q max %d", out, msg, h.agentsMax())
	}
	if out, _ := call(""); !strings.Contains(out, "agents.max 5 (session)") {
		t.Errorf("show after set: %q", out)
	}
	for _, bad := range []string{"0", "x", "-1"} {
		if _, msg := call(bad); msg == "" {
			t.Errorf("%q accepted", bad)
		}
	}
}

// No needs: and no files: anywhere: no information on what may run at once.
// One child, a message, the rest left; a second go starts none while it runs.
func Test_PlanGoNoInfo(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true; c.Peers = &stepLink{} })
	plan := "# Plan: x\n\n"
	for _, n := range []string{"1", "2", "3"} {
		plan += "## " + n + " [ ] s" + n + "\neffort: low · agent: sub\ndone when: `true`\n\n"
	}
	if _, err := h.PlanImport(plan, "", false); err != nil {
		t.Fatal(err)
	}
	if _, msg := ctlCall(t, h, h.control.token, "plan.set-agent-max", map[string]any{"n": "4"}); msg != "" {
		t.Fatal(msg)
	}
	out, msg := ctlCall(t, h, h.control.token, "plan.go", map[string]any{})
	if msg != "" {
		t.Fatal(msg)
	}
	if !strings.Contains(out, "on step 1") || h.kidsRunning() != 1 ||
		!strings.Contains(out, "started 1 sub-agent: the plan has no needs:/files: to order or separate steps; raise with `dunctl plan set-agent-max <n>`") ||
		!strings.Contains(out, "step 2: no needs:/files:") {
		t.Errorf("no info:\n%s", out)
	}
	out, _ = ctlCall(t, h, h.control.token, "plan.go", map[string]any{})
	if h.kidsRunning() != 1 {
		t.Errorf("second go started more:\n%s", out)
	}
	g.open(64)
}

// agents.max caps go: the rest are left, named.
func Test_PlanGoCap(t *testing.T) {
	t.Setenv("DUN_AGENTS_MAX", "1")
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true; c.Peers = &stepLink{} })
	if _, err := h.PlanImport(goPlan, "", false); err != nil {
		t.Fatal(err)
	}
	out, msg := ctlCall(t, h, h.control.token, "plan.go", map[string]any{})
	if msg != "" {
		t.Fatal(msg)
	}
	if !strings.Contains(out, "on step 1") || !strings.Contains(out, "step 4: agents.max 1 reached") || h.kidsRunning() != 1 {
		t.Errorf("go at max 1:\n%s", out)
	}
	g.open(64)
}

// The notice: said when a todo step can go that the last notice did not
// name; not again for the same set, nor for a set that only shrank; off
// under conduct.
func Test_GoNotice(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g })
	add := func(title, effort string) {
		t.Helper()
		p := map[string]any{"title": title, "done_when": "`true`", "files": []string{title + "/"}, "agent": "sub"}
		if effort != "" {
			p["effort"] = effort
		}
		if _, msg := planDo(t, h, "plan.add", p); msg != "" {
			t.Fatal(msg)
		}
	}
	add("a", "low") // the parent's: the advance notice names it, not this one
	if note := h.liftQueued("", ""); strings.Contains(note, "can go to sub-agents") {
		t.Errorf("first add: %q", note)
	}
	add("b", "low")
	if note := h.liftQueued("", ""); !strings.Contains(note, "[plan] step 2 can go to sub-agents; none runs them until `dunctl plan go`") {
		t.Errorf("second add: %q", note)
	}
	add("c", "") // no effort: not eligible, the set is the same
	if note := h.liftQueued("", ""); strings.Contains(note, "can go") {
		t.Errorf("same set: %q", note)
	}
	add("d", "medium")
	if note := h.liftQueued("", ""); !strings.Contains(note, "[plan] steps 2, 4 can go to sub-agents") {
		t.Errorf("new step: %q", note)
	}
	if _, msg := planDo(t, h, "plan.drop", map[string]any{"id": "4", "reason": "not needed"}); msg != "" {
		t.Fatal(msg)
	}
	if note := h.liftQueued("", ""); strings.Contains(note, "can go") {
		t.Errorf("shrunk set: %q", note)
	}
	if got := goNoticeText([]string{"3", "5"}); got != "[plan] steps 3, 5 can go to sub-agents; none runs them until `dunctl plan go` (--dry: the list)." {
		t.Errorf("text: %s", got)
	}
}

func Test_GoNoticeConductOff(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.Conduct = true; c.ConductMax = 1 })
	addSteps(t, h, "a", "b")
	if note := h.liftQueued("", ""); strings.Contains(note, "can go to sub-agents") {
		t.Errorf("conduct: %q", note)
	}
	if out, _ := ctlCall(t, h, h.control.token, "plan.go", map[string]any{}); !strings.Contains(out, "Conduct is on") {
		t.Errorf("go under conduct: %q", out)
	}
	g.open(64)
}
