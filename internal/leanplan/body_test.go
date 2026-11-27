package leanplan

import (
	"strings"
	"testing"
)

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
