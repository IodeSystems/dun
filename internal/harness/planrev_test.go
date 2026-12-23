package harness

import (
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// M1: a whole-file write made from an older read is refused with the steps
// changed since; a write of one step goes on while that step is unchanged.
func Test_StaleWholeWriteRefused(t *testing.T) {
	parallel(t)
	h := guardPlan(t)
	path := h.planPath()
	one := "## 1 [" + planfile.Box(status(h, "1")) + "] one" // auto-advance may have started it
	old, _ := os.ReadFile(path)
	if r, ok := planfile.TextRev(string(old)); !ok || r != planfile.Rev(h.currentPlan()) {
		t.Fatalf("the file's rev line: %d %v\n%s", r, ok, old)
	}
	// someone else changes step 2's done when.
	if err := h.planEdit(func(p *taskgraph.Graph) error { p.Get("2").DoneWhen = "it ships"; return nil }); err != nil {
		t.Fatal(err)
	}
	stale := strings.Replace(string(old), one, one+" renamed", 1)
	out := fileCall(t, h, "write", map[string]any{"path": path, "content": stale})
	for _, want := range []string{"ERROR", "step 2 (rev", "- done when: ok", "+ done when: it ships"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in %s", want, out)
		}
	}
	if strings.Contains(out, "step 1 (rev") {
		t.Errorf("step 1 did not change since: %s", out)
	}
	if p := h.currentPlan(); p.Get("1").Title != "one" || p.Get("2").DoneWhen != "it ships" {
		t.Error("the stale write changed the plan")
	}
	// old/new on step 1 (the file as it is now): kept, and step 2 keeps its change.
	if out := fileCall(t, h, "write", map[string]any{"path": path, "old": one, "new": one + " renamed"}); strings.HasPrefix(out, "ERROR") {
		t.Fatalf("old/new: %s", out)
	}
	if p := h.currentPlan(); p.Get("1").Title != "one renamed" || p.Get("2").DoneWhen != "it ships" {
		t.Errorf("after old/new: %q %q", p.Get("1").Title, p.Get("2").DoneWhen)
	}
	// the file's rev line follows the store.
	b, _ := os.ReadFile(path)
	if r, _ := planfile.TextRev(string(b)); r != planfile.Rev(h.currentPlan()) {
		t.Errorf("rev line %d, plan rev %d", r, planfile.Rev(h.currentPlan()))
	}
	// a fresh whole write is kept.
	fresh := strings.Replace(string(b), two(h), two(h)+" b", 1)
	if out := fileCall(t, h, "write", map[string]any{"path": path, "content": fresh}); strings.HasPrefix(out, "ERROR") {
		t.Errorf("fresh write: %s", out)
	}
}
