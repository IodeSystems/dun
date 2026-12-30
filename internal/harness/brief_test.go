package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/plansvc"
)

// A step with no report: the brief asks for the default one; the short form
// of a long report is capped.
func Test_BriefDefaultReport(t *testing.T) {
	parallel(t)
	g := &taskgraph.Graph{Nodes: []*taskgraph.Node{{ID: "3", Title: "t", Status: taskgraph.Doing, DoneWhen: "d"}}}
	// Its first line is its resolution, before the block: a report is never only the block.
	if b := brief(g, "3"); !strings.HasSuffix(b, "\nReport back: "+defaultReport) || !strings.Contains(b, "## 3 [>] t\ndone when: d") ||
		strings.Index(b, resolutionLine) < 0 || strings.Index(b, resolutionLine) > strings.Index(b, structuredBlock) {
		t.Errorf("brief:\n%s", b)
	}
	long := strings.Repeat("line\n", 20)
	if s := shortReport(long); strings.Count(s, "\n") != reportLines-1 || !strings.HasSuffix(s, " …") {
		t.Errorf("short: %q", s)
	}
	if s := shortReport(strings.Repeat("x", 2000)); len(s) > reportChars+5 {
		t.Errorf("short of one long line: %d", len(s))
	}
}

// A saved report keeps its line beside it; a check of done when adds
// itself; a new report starts over (plansvc.ReadOutcome, the listing's).
func Test_StepOutcomeBesideTheReport(t *testing.T) {
	parallel(t)
	h := guardPlan(t)
	abs := h.saveStepReport("1", "Fixed the lookup.\n\nmore\n\n```json\n{\"files_changed\": [], \"deviations\": []}\n```")
	if o, ok := plansvc.ReadOutcome(abs); !ok || o.Summary != "Fixed the lookup." || o.Check != nil {
		t.Fatalf("after the report: %+v %v", o, ok)
	}
	two := 2
	h.noteCheck("1", stepCheck{Command: "go test ./x", Exit: &two})
	if o, _ := plansvc.ReadOutcome(abs); o.Summary != "Fixed the lookup." || o.Check == nil || o.Check.Exit != 2 || o.Check.OK {
		t.Fatalf("after the check: %+v", o)
	}
	h.saveStepReport("1", "Fixed it again.")
	if o, _ := plansvc.ReadOutcome(abs); o.Summary != "Fixed it again." || o.Check != nil {
		t.Fatalf("a new report: %+v", o)
	}
	h.noteCheck("2", stepCheck{Command: "x", Exit: &two}) // no report: nothing kept
	if _, ok := plansvc.ReadOutcome(h.reportPath("2")); ok {
		t.Fatal("an outcome with no report")
	}
}
