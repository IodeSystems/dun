package planfile

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

// The contents block: first in the file, every step's row with its lines
// (lines of the whole file), the summary, the errors at their file lines;
// the block is not part of the plan, and an edit in it is ignored.
func TestContents_Block(t *testing.T) {
	g := &taskgraph.Graph{Goal: "g"}
	for _, ti := range []string{"one", "two"} {
		var needs []string
		if ti == "two" {
			needs = []string{"1"}
		}
		if _, err := Add(g, ti, "low", needs, "`true`", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	rest := Markdown(g)
	text := ContentsFor(rest, g, []ContentsError{{Line: 3, Msg: "a problem"}})
	if !strings.HasPrefix(text, ContentsOpen) {
		t.Fatalf("not first:\n%s", text)
	}
	lines := strings.Split(text, "\n")
	for _, sp := range Spans(text) {
		if !strings.HasPrefix(lines[sp.Start-1], "## "+sp.ID+" [") {
			t.Errorf("step %s's line %d is %q", sp.ID, sp.Start, lines[sp.Start-1])
		}
	}
	for _, want := range []string{"| 1 | todo | one |", "| 2 | todo | two | 1 |", "ready: 1 · errors: 1 · rev", "- line "} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	back, _, _ := SplitContents(text)
	if back != rest {
		t.Errorf("the rest:\n%s", back)
	}
	// An edit in the block: the plan parses the same.
	edited := strings.Replace(text, "| 1 | todo | one |", "| 1 | done | one |", 1)
	a, _, pa := ParsePreamble(text)
	b, _, pb := ParsePreamble(edited)
	if len(pa)+len(pb) != 0 || a.Get("1").Status != b.Get("1").Status {
		t.Errorf("the block read as the plan: %v %v", pa, pb)
	}
	// The error's line is the file's: the block's size added to the rest's.
	_, errs := RestErrors(text, []ContentsError{{Line: len(strings.Split(strings.SplitN(text, ContentsClose, 2)[0], "\n")) + 3, Msg: "x"}})
	if len(errs) != 1 || errs[0].Line != 2 {
		t.Errorf("rest-relative: %+v", errs)
	}
}

// The ask and delegate fields: read, kept in Meta, and their rules.
func TestFields_AskAndDelegate(t *testing.T) {
	text := "# Plan: g\n\n## 1 [!] Name\nreason: which\nblocked by: you\nask: Which name?\noptions: A, B\nrecommend: A\ndone when: `true`\n\n" +
		"## 2 [ ] Logo\ndelegate: task\nagent: codex\nbudget: $2\ndone when: `true`\n"
	g, _, probs := ParsePreamble(text)
	if len(probs) != 0 {
		t.Fatalf("%v", probs)
	}
	if Ask(g.Get("1")) != "Which name?" || Meta(g.Get("1"), MetaOptions) != "A, B" || Meta(g.Get("1"), MetaRecommend) != "A" {
		t.Errorf("ask: %+v", g.Get("1").Meta)
	}
	if Delegate(g.Get("2")) != DelegateTask || DelegateAgent(g.Get("2")) != "codex" || Meta(g.Get("2"), MetaBudget) != "$2" {
		t.Errorf("delegate: %+v", g.Get("2").Meta)
	}
	// agent: is main or sub on a step that is not delegated.
	if _, _, probs := ParsePreamble(strings.Replace(text, "delegate: task\n", "", 1)); len(probs) == 0 {
		t.Error("agent: codex on a step that is not delegated")
	}
	if out := Markdown(g); !strings.Contains(out, "ask: Which name?") || !strings.Contains(out, "delegate: task") {
		t.Errorf("written back:\n%s", out)
	}
}
