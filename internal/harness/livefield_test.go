package harness

import (
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/planfile"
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
