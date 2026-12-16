package planfile

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

// The step contract's lines (risks, files, provides) parse into Meta, write
// back, and survive a merge from the text.
func TestContractFields(t *testing.T) {
	text := "# Plan: g\n\n## 1 [ ] a\neffort: low · files: a.go, docs/\nprovides: a.go · risks: slow\ndone when: `go test ./...` passes\n\nbody\n"
	g, probs := Parse(text)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	n := g.Get("1")
	if strings.Join(Files(n), "|") != "a.go|docs/" || strings.Join(Provides(n), "|") != "a.go" || Risks(n) != "slow" || n.Effort != "low" {
		t.Errorf("node: %+v", n)
	}
	md := Markdown(g)
	for _, want := range []string{"risks: slow\n", "files: a.go, docs/\n", "provides: a.go\n"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	again, err := Check(g, md)
	if err != nil || Risks(again.Get("1")) != "slow" {
		t.Errorf("round trip: %v %+v", err, again.Get("1"))
	}
	if CheckCommand(n.DoneWhen) != "go test ./..." || CheckCommand("tests pass") != "" || CheckCommand("`open") != "" {
		t.Error("CheckCommand")
	}
}

// The skills field (the skills a sub-agent on the step wears) parses into
// a list, writes back, and survives a merge from the text.
func TestSkillsField(t *testing.T) {
	text := "# Plan: g\n\n## 1 [ ] a\neffort: low · agent: sub · Skills: tdd, plug:review\ndone when: `true`\n"
	g, probs := Parse(text)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	if got := strings.Join(Skills(g.Get("1")), "|"); got != "tdd|plug:review" {
		t.Errorf("skills: %q", got)
	}
	md := Markdown(g)
	if !strings.Contains(md, "\nskills: tdd, plug:review\n") {
		t.Errorf("markdown:\n%s", md)
	}
	again, err := Check(g, md)
	if err != nil || len(Skills(again.Get("1"))) != 2 {
		t.Errorf("round trip: %v %+v", err, again.Get("1"))
	}
	if Skills(&taskgraph.Node{}) != nil {
		t.Error("none given")
	}
}

// Every problem of a text at once, each with its line.
func TestParse_AllProblemsWithLines(t *testing.T) {
	text := "# Plan: g\n\n## 1 [ ] a\n\n## 2 [x] b\ndone when: y\n\n## 3 [ ] c\nneeds: 7\ndone when: z\n"
	_, probs := Parse(text)
	got := Problems(probs).Error()
	for _, want := range []string{"line 3: step 1", "line 5: step 2", "line 8: step 3"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
}
