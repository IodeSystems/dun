package harness

import (
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// The control plan-field makes the person's edit of an inline command: a
// step's field, or the plan's own line in its notes; a bad value is
// refused and nothing changes.
func TestPlanField_EditsAnInlineCommand(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	plan := "# Plan: ship\n\nNotes.\nartifact: status.md · render: echo one\n\n## 1 [ ] wait\nwatch: date · every: 1h\ndone when: `true`\n"
	if _, err := h.PlanImport(plan, "", false); err != nil {
		t.Fatal(err)
	}
	if out := h.PlanFieldCmd(`{"key":"step-1","field":"watch","value":"date -u"}`); !strings.HasPrefix(out, "plan-field: step-1's watch") {
		t.Fatalf("%q", out)
	}
	if n := h.currentPlan().Get("1"); planfile.Meta(n, planfile.MetaWatch) != "date -u" {
		t.Fatalf("step 1: %+v", n.Meta)
	}
	if out := h.PlanFieldCmd(`{"key":"status.md","field":"render","value":"echo two"}`); !strings.HasPrefix(out, "plan-field: status.md's render") {
		t.Fatalf("%q", out)
	}
	b, _ := os.ReadFile(h.planPath())
	if !strings.Contains(string(b), "artifact: status.md · render: echo two") || !strings.Contains(string(b), "watch: date -u") {
		t.Fatalf("the plan file: %s", b)
	}
	if out := h.PlanFieldCmd(`{"key":"step-1","field":"every","value":"1s"}`); !strings.Contains(out, "too often") {
		t.Fatalf("a bad interval: %q", out)
	}
	if n := h.currentPlan().Get("1"); planfile.Meta(n, planfile.MetaEvery) != "1h" {
		t.Fatalf("changed anyway: %+v", n.Meta)
	}
}

// The control plan-deadline makes the switch at a deadline: the step
// drops with its reason, its fallback opens, what needed the step needs
// the fallback; the deadline is moved by plan-field; a closed step is
// refused.
func TestPlanDeadline_SwitchesToTheFallback(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	plan := "# Plan: ship\n\n## 1 [ ] wait for the build\ndeadline: 2099-01-02 17:00 · on deadline: alternate · fallback: 3\ndone when: `true`\n\n## 2 [ ] announce it\nneeds: 1\ndone when: `true`\n\n## 3 [!] build it by hand\nblocked by: step 1 · reason: the fallback of step 1\ndone when: `true`\n"
	if _, err := h.PlanImport(plan, "", false); err != nil {
		t.Fatal(err)
	}
	if out := h.PlanFieldCmd(`{"key":"deadline-1","field":"deadline","value":"2099-01-03 09:00"}`); !strings.HasPrefix(out, "plan-field: deadline-1's deadline") {
		t.Fatalf("%q", out)
	}
	if out := h.PlanDeadlineCmd(`{"step":"1","fallback":"3"}`); !strings.HasPrefix(out, proto.PlanDeadlineOK) || !strings.Contains(out, "step 3 opened") {
		t.Fatalf("%q", out)
	}
	g := h.currentPlan()
	if n := g.Get("1"); n.Status != "dropped" || !strings.Contains(n.Why, "switched to step 3") || planfile.Meta(n, planfile.MetaDeadline) != "2099-01-03 09:00" {
		t.Errorf("step 1: %+v", n)
	}
	if n := g.Get("3"); n.Status != "todo" || planfile.BlockedBy(n) != "" {
		t.Errorf("step 3: %+v", n)
	}
	if n := g.Get("2"); len(n.Needs) != 1 || n.Needs[0] != "3" {
		t.Errorf("step 2 needs %v", n.Needs)
	}
	if out := h.PlanDeadlineCmd(`{"step":"1","fallback":"3"}`); !strings.HasPrefix(out, proto.PlanDeadlineRefused) || !strings.Contains(out, "closed already") {
		t.Errorf("a closed step switched again: %q", out)
	}
}
