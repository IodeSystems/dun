package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/plansvc"
)

// The plan gate's rule is in the root's prompt only while it is on;
// always forces step 0 without the rule; a sub-agent never has it.
func TestPlanGate_PromptOnlyWhenOn(t *testing.T) {
	parallel(t)
	off, _ := harness(t)
	if strings.Contains(off.system(), "Plan approval") || strings.Contains(off.system(), plansvc.PlanGateRule) {
		t.Fatalf("the prompt has the plan gate while it is off: %s", off.system())
	}
	on, _ := harness(t, func(c *Config) { c.PlanGate = plansvc.PlanGateOn })
	if sys := on.system(); !strings.Contains(sys, plansvc.PlanGateRule) || !strings.Contains(sys, "Approve the plan") {
		t.Fatalf("on: the prompt lacks the rule: %s", sys)
	}
	always, _ := harness(t, func(c *Config) { c.PlanGate = plansvc.PlanGateAlways })
	if sys := always.system(); strings.Contains(sys, plansvc.PlanGateRule) || !strings.Contains(sys, "approves every plan") {
		t.Fatalf("always: %s", sys)
	}
	bad, _ := harness(t, func(c *Config) { c.PlanGate = "sometimes" })
	if strings.Contains(bad.system(), "Plan approval") {
		t.Fatal("an unknown mode added the section")
	}
}
