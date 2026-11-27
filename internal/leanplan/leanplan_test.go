package leanplan

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

const good = Header + `# Plan: ship it

## 1 [x] read the code
effort: low
done when: the entry points are listed
account: main.go and server.go

Notes about the code.

## 2 [>] write the fix
effort: high · needs: 1
done when: go test ./... passes
rules: workspace

` + "```" + `
## not a heading, in a fence
` + "```" + `

## 3 [-] old idea
done when: never
reason: superseded by 4

## 4 [ ] new idea
needs: 2
done when: the demo runs
replaces: 3
`

func TestParse_Good(t *testing.T) {
	p, probs := ParseMarkdown(good)
	if len(probs) > 0 {
		t.Fatalf("problems: %v", probs)
	}
	if v := Validate(nil, p); len(v) > 0 {
		t.Fatalf("invalid: %v", v)
	}
	if len(p.Steps) != 4 || p.Goal() != "ship it" {
		t.Fatalf("steps %d goal %q", len(p.Steps), p.Goal())
	}
	s := p.Get("2")
	if s.Effort != "high" || strings.Join(s.Needs, ",") != "1" || s.Rules != "workspace" || !strings.Contains(s.Body, "not a heading") {
		t.Errorf("step 2: %+v", s)
	}
	if p.Get("1").Body != "Notes about the code." || p.Get("1").Line != 11 {
		t.Errorf("step 1: %+v", p.Get("1"))
	}
	if d := p.Doing(); len(d) != 1 || d[0].ID != "2" {
		t.Errorf("doing: %v", d)
	}
}

// Render, parse, render: the same text, and the canonical text parses to
// the same plan.
func TestRoundTrip(t *testing.T) {
	p, _ := ParseMarkdown(good)
	once := p.Markdown()
	if once != good {
		t.Errorf("render differs from canonical input:\n--- got\n%s\n--- want\n%s", once, good)
	}
	q, probs := ParseMarkdown(once)
	if len(probs) > 0 || q.Markdown() != once {
		t.Errorf("second round: %v\n%s", probs, q.Markdown())
	}
	// A hand-written plan with fields on separate lines renders the same
	// each time after the first.
	hand := "# Plan: x\n\n## 1 [ ] a\neffort: low\nneeds:\ndone when: ok\n\nbody\n"
	h1, _ := ParseMarkdown(hand)
	h2, _ := ParseMarkdown(h1.Markdown())
	if h1.Markdown() != h2.Markdown() {
		t.Errorf("not stable:\n%s\n%s", h1.Markdown(), h2.Markdown())
	}
}

func TestValidate_Rules(t *testing.T) {
	base := "# Plan: g\n\n"
	for _, c := range []struct {
		name, text, want string
	}{
		{"duplicate id", "## 1 [ ] a\ndone when: x\n\n## 1 [ ] b\ndone when: y\n", "line 6: step id 1 is used again (first at line 3)"},
		{"need missing", "## 1 [ ] a\nneeds: 9\ndone when: x\n", "line 3: step 1 needs 9, which is not a step"},
		{"cycle", "## 1 [ ] a\nneeds: 2\ndone when: x\n\n## 2 [ ] b\nneeds: 1\ndone when: y\n", "the needs make a cycle: 1 → 2 → 1"},
		{"done when", "## 1 [ ] a\neffort: low\n", `line 3: step 1 has no "done when:" — add "done when: <a check>"`},
		{"account", "## 1 [x] a\ndone when: x\n", `line 3: step 1 is [x] without "account:" — add "account: <what was done>"`},
		{"block reason", "## 1 [!] a\ndone when: x\n", `step 1 is [!] without "reason:"`},
		{"drop reason", "## 1 [-] a\ndone when: x\n", `step 1 is [-] without "reason:"`},
		{"replaces", "## 1 [ ] a\ndone when: x\nreplaces: 7\n", "step 1 replaces 7, which is not another step"},
		{"effort", "## 1 [ ] a\neffort: huge\ndone when: x\n", `effort "huge"`},
		{"box", "## 1 [?] a\ndone when: x\n", "box [?] is not one of"},
		{"heading", "## one two\n", `a step heading is "## <id> [ ] <title>"`},
		{"field", "## 1 [ ] a\ndone when: x\nowner: me\n", `"owner: me" is not a field`},
	} {
		_, err := Check(nil, base+c.text)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
}

// All problems at once, not the first.
func TestValidate_AllAtOnce(t *testing.T) {
	_, err := Check(nil, "## 1 [x] a\n\n## 2 [!] b\nneeds: 5\n")
	probs, _ := err.(Problems)
	if len(probs) < 4 {
		t.Errorf("want every problem, got %v", err)
	}
}

func TestValidate_NoDelete(t *testing.T) {
	prev, _ := ParseMarkdown("## 1 [ ] a\ndone when: x\n\n## 2 [ ] b\ndone when: y\n")
	_, err := Check(prev, "## 1 [ ] a\ndone when: x\n")
	if err == nil || !strings.Contains(err.Error(), "step 2 (b) was deleted — steps are dropped, never deleted") {
		t.Errorf("got %v", err)
	}
	if _, err := Check(prev, "## 1 [ ] a\ndone when: x\n\n## 2 [-] b\ndone when: y\nreason: not needed\n"); err != nil {
		t.Errorf("drop refused: %v", err)
	}
}

func TestOps(t *testing.T) {
	p := New("goal")
	s, err := p.Add("first", "low", nil, "it runs", "body text")
	if err != nil || s.ID != "1" {
		t.Fatalf("add: %v %v", s, err)
	}
	if _, err := p.Add("second", "medium", []string{"1"}, "it passes", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Add("bad", "low", []string{"9"}, "x", ""); err == nil || !strings.Contains(err.Error(), "needs 9") {
		t.Errorf("bad need: %v", err)
	}
	if _, err := p.Add("no check", "low", nil, "", ""); err == nil {
		t.Error("no done when accepted")
	}
	if err := p.SetStatus("2", taskgraph.Doing, ""); err == nil || !strings.Contains(err.Error(), "step 2 cannot start") {
		t.Errorf("start before need: %v", err)
	}
	if err := p.SetStatus("1", taskgraph.Doing, ""); err != nil {
		t.Fatal(err)
	}
	if err := p.SetStatus("1", taskgraph.Done, ""); err == nil {
		t.Error("done without account")
	}
	if err := p.SetStatus("1", taskgraph.Done, "ran it"); err != nil {
		t.Fatal(err)
	}
	if err := p.SetStatus("2", taskgraph.Blocked, "waiting on a key"); err != nil {
		t.Fatal(err)
	}
	if err := p.SetStatus("2", taskgraph.Doing, ""); err != nil {
		t.Fatalf("restart a blocked step: %v", err)
	}
	if got := p.Get("2"); got.Box != Doing || got.Reason != "" {
		t.Errorf("step 2: %+v", got)
	}
	if _, err := Check(nil, p.Markdown()); err != nil {
		t.Errorf("ops made an invalid plan: %v\n%s", err, p.Markdown())
	}
	if sh := p.Show(); !strings.Contains(sh, "1 [x] first") || !strings.Contains(sh, "2 [>] second · effort: medium · needs: 1") {
		t.Errorf("show:\n%s", sh)
	}
	g := p.Graph()
	if g.Get("1").Status != taskgraph.Done || g.Get("1").Account != "ran it" || g.Seq != 2 {
		t.Errorf("graph: %+v", g.Get("1"))
	}
}
