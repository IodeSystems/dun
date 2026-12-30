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

// A saved report keeps its line in the step's outcome; a check of done
// when adds itself; a new report starts over; a close completes it: the
// account's line for a step with no report, "no check" when done when
// names no command (plansvc.ReadOutcome, the listing's).
func Test_StepOutcome(t *testing.T) {
	parallel(t)
	h := guardPlan(t)
	dir := h.planDir()
	h.saveStepReport("1", "Fixed the lookup.\n\nmore\n\n```json\n{\"files_changed\": [], \"deviations\": []}\n```")
	if o, ok := plansvc.ReadOutcome(dir, "1"); !ok || o.Summary != "Fixed the lookup." || o.Check != nil {
		t.Fatalf("after the report: %+v %v", o, ok)
	}
	two := 2
	h.noteCheck("1", stepCheck{Command: "go test ./x", Exit: &two})
	if o, _ := plansvc.ReadOutcome(dir, "1"); o.Summary != "Fixed the lookup." || o.Check == nil || o.Check.Exit != 2 || o.Check.OK {
		t.Fatalf("after the check: %+v", o)
	}
	h.saveStepReport("1", "Fixed it again.")
	if o, _ := plansvc.ReadOutcome(dir, "1"); o.Summary != "Fixed it again." || o.Check != nil {
		t.Fatalf("a new report: %+v", o)
	}
	// The main session's close: no report, its account; done when here names no command.
	if err := h.planEdit(func(p *taskgraph.Graph) error {
		p.Get("2").Account = "Checked it by hand.\nmore"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h.noteClosed("2")
	if o, _ := plansvc.ReadOutcome(dir, "2"); o.Summary != "Checked it by hand." || o.Check == nil || o.Check.Command != "" {
		t.Fatalf("a main close: %+v (done when %q)", o, h.currentPlan().Get("2").DoneWhen)
	}
	h.noteCheck("3", stepCheck{Command: "x"}) // never ran: nothing kept
	if _, ok := plansvc.ReadOutcome(dir, "3"); ok {
		t.Fatal("an outcome of a check that did not run")
	}
}

// The main session's close by the verb: its account's line and the
// check that ran at the close.
func Test_StepOutcomeOfAMainClose(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "one", "effort": "low", "done_when": "`true` passes"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "Ran true."}); msg != "" {
		t.Fatal(msg)
	}
	o, ok := plansvc.ReadOutcome(h.planDir(), "1")
	if !ok || o.Summary != "Ran true." || o.Check == nil || o.Check.Command != "true" || o.Check.Exit != 0 || !o.Check.OK {
		t.Fatalf("%+v %v", o, ok)
	}
}
