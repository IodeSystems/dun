package plansvc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// A step's listing carries its report's line and check from the outcome
// beside the report, never the report's text.
func TestListing_StepOutcome(t *testing.T) {
	dir := t.TempDir()
	rep := filepath.Join(dir, "1.report.md")
	if err := os.WriteFile(rep, []byte("Fixed the lookup.\n\nlong text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteOutcome(dir, "1", proto.StepOutcome{Summary: "Fixed the lookup.", Check: &proto.StepCheck{Command: "go test ./x", Exit: 0, OK: true}}); err != nil {
		t.Fatal(err)
	}
	g, probs := planfile.Parse("# Plan: x\n\n## 1 [>] Fix\ndone when: `go test ./x`\n\n## 2 [ ] Test\ndone when: x\n")
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	g.Get("1").Result = rep
	// Found by the plan's folder, else by the report's.
	for _, lp := range []ListedPlan{{Graph: *g, Session: "s1", PlanDir: dir}, {Graph: *g, Session: "s1"}} {
		s := Listing(fakeListing{plans: []ListedPlan{lp}}).Plans[0].Steps
		if s[0].Summary != "Fixed the lookup." || s[0].Check == nil || s[0].Check.Command != "go test ./x" || !s[0].Check.OK {
			t.Fatalf("step 1: %+v", s[0])
		}
		if s[1].Summary != "" || s[1].Check != nil {
			t.Fatalf("step 2 has no outcome: %+v", s[1])
		}
	}
}

func TestReportSummary(t *testing.T) {
	for in, want := range map[string]string{
		"\n# Done: fixed it\nmore":                "Done: fixed it",
		"```json\n{\"files_changed\": []}\n```\n": "",
		"": "",
	} {
		if got := ReportSummary(in); got != want {
			t.Errorf("ReportSummary(%q) = %q, want %q", in, got, want)
		}
	}
	if OutcomeFile("", "2") != "" || OutcomeFile("/a", "2") != "/a/2.outcome.json" {
		t.Error("OutcomeFile")
	}
}
