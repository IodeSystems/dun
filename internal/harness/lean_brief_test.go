package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

// A step with no report: the brief asks for the default one; the short form
// of a long report is capped.
func TestLean_BriefDefaultReport(t *testing.T) {
	g := &taskgraph.Graph{Nodes: []*taskgraph.Node{{ID: "3", Title: "t", Status: taskgraph.Doing, DoneWhen: "d"}}}
	if b := leanBrief(g, "3"); !strings.HasSuffix(b, "\nReport back: "+leanDefaultReport) || !strings.Contains(b, "## 3 [>] t\ndone when: d") {
		t.Errorf("brief:\n%s", b)
	}
	long := strings.Repeat("line\n", 20)
	if s := shortReport(long); strings.Count(s, "\n") != leanReportLines-1 || !strings.HasSuffix(s, " …") {
		t.Errorf("short: %q", s)
	}
	if s := shortReport(strings.Repeat("x", 2000)); len(s) > leanReportChars+5 {
		t.Errorf("short of one long line: %d", len(s))
	}
}
