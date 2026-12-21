package plansvc

import (
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/planfile"
)

func TestParsePlanGate(t *testing.T) {
	for in, want := range map[string]string{"": PlanGateOff, " OFF ": PlanGateOff, "0": PlanGateOff, "on": PlanGateOn, "rule": PlanGateOn, "1": PlanGateOn, "Always": PlanGateAlways} {
		if got, err := ParsePlanGate(in); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	if _, err := ParsePlanGate("sometimes"); err == nil {
		t.Error("an unknown mode was read")
	}
}

// The section: none while off; the rule (and the outbox's part only with
// the outbox on) when on; no rule when always; step 0 made by dunctl
// propose with exec and by hand without.
func TestPlanGateSection(t *testing.T) {
	if s := PlanGateSection(PlanGateOff, true, true); s != "" {
		t.Fatalf("off: %q", s)
	}
	on := PlanGateSection(PlanGateOn, true, false)
	if !strings.Contains(on, PlanGateRule) || !strings.Contains(on, "dunctl propose") || strings.Contains(on, "outbox") {
		t.Fatalf("on: %s", on)
	}
	s := PlanGateSection(PlanGateOn, false, true)
	if !strings.Contains(s, "## 0 [!] Approve the plan") || strings.Contains(s, "dunctl") {
		t.Fatalf("on, no exec, outbox: %s", s)
	}
	// The outbox's exception comes first, before the rule's list.
	if o, r := strings.Index(s, "the outbox is on"), strings.Index(s, PlanGateRule); o < 0 || r < 0 || o > r {
		t.Fatalf("the outbox's exception is not before the rule: %s", s)
	}
	if strings.Contains(PlanGateRule, "6 or more") {
		t.Fatal("v2 has no step count")
	}
	if s := PlanGateSection(PlanGateAlways, true, false); strings.Contains(s, PlanGateRule) || !strings.Contains(s, "every plan") {
		t.Fatalf("always: %s", s)
	}
}

// A plan written as the no-exec rule says is valid: it parses with no
// problem, and GateStep finds step 0 with every other step reaching it.
// A step that skips it is reported; a plan with no step 0 has none.
func TestGateStep_StepZeroPlanIsValid(t *testing.T) {
	gated := "# Plan: rename websign to trust\n\n" +
		"## 0 [!] Approve the plan\nreason: the person approves the plan\nblocked by: you · ask: Approve this plan?\nwhy: it spans other repos\ndone when: the person approved the plan\n\n" +
		"## 1 [ ] Rename the module\nneeds: 0\ndone when: `go build ./...`\n\n" +
		"## 2 [ ] Update the importers\nneeds: 1\ndone when: each importer builds\n\n" +
		"## 3 [ ] Release it\nneeds: 0, 2\ndone when: the tag is out\n"
	g, probs := planfile.Parse(gated)
	if len(probs) > 0 {
		t.Fatalf("step 0's plan does not parse: %v", probs)
	}
	if id, missing := GateStep(g); id != "0" || len(missing) > 0 {
		t.Fatalf("GateStep: %q missing %v", id, missing)
	}
	skips := gated + "\n## 4 [ ] Tell the team\ndone when: they know\n"
	g, probs = planfile.Parse(skips)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	if id, missing := GateStep(g); id != "0" || !slices.Equal(missing, []string{"4"}) {
		t.Fatalf("a step that skips it: %q %v", id, missing)
	}
	g, _ = planfile.Parse("# Plan: fix it\n\n## 1 [ ] Fix the test\ndone when: `go test ./x`\n")
	if id, _ := GateStep(g); id != "" {
		t.Fatalf("an ungated plan: %q", id)
	}
}
