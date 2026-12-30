package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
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
