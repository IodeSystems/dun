package leanplan

import (
	"strings"
	"testing"
)

// report and result are field lines kept in Meta, and round-trip.
func TestReportResult(t *testing.T) {
	g, probs := Parse("# Plan: x\n\n## 1 [>] a\ndone when: ok · report: the diff\nresult: .dun/plans/s/1.report.md\n")
	if len(probs) > 0 || Report(g.Get("1")) != "the diff" || Result(g.Get("1")) != ".dun/plans/s/1.report.md" {
		t.Fatalf("%v %+v", probs, g.Get("1"))
	}
	md := Markdown(g)
	if !strings.Contains(md, "done when: ok\nreport: the diff\nresult: .dun/plans/s/1.report.md\n") {
		t.Errorf("markdown:\n%s", md)
	}
	h, _ := Parse(md)
	if Markdown(h) != md {
		t.Error("not stable")
	}
}

// "## Notes" in a body is body (agentkit v0.44.1); a rules line after it is
// body text, not a field.
func TestParse_BodyHeading(t *testing.T) {
	g, probs := Parse("# Plan: x\n\n## 1 [ ] a\ndone when: ok\nrules: workspace\n\n## Notes\nrules: none here\n")
	if len(probs) > 0 || !strings.Contains(g.Get("1").Details, "## Notes\nrules: none here") || Rules(g.Get("1")) != "workspace" {
		t.Errorf("%v %+v", probs, g.Get("1"))
	}
	if md := Markdown(g); strings.Count(md, "rules: workspace") != 1 {
		t.Errorf("rules written twice:\n%s", md)
	}
}
