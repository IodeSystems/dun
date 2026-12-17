package plansvc

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

const editBase = `# Plan: ship

## 1 [x] build
done when: it builds
account: it built

## 2 [ ] test
needs: 1
done when: ` + "`true`" + ` passes
`

func problemsText(ps []Problem) string {
	var b strings.Builder
	for _, p := range ps {
		b.WriteString(p.String() + "\n")
	}
	return b.String()
}

// CheckEdit's refusals, each said with its line; a valid edit passes.
func TestCheckEdit_Ratchet(t *testing.T) {
	cases := []struct {
		name, new, want string
		line            int
	}{
		{"close with no account", strings.Replace(editBase, "## 2 [ ] test", "## 2 [x] test", 1), "needs an account", 7},
		{"done account edited", strings.Replace(editBase, "account: it built", "account: something else", 1), "account stays as it was", 3},
		{"deleted step", editBase[:strings.Index(editBase, "## 2")], "never deleted", 0},
		{"blocked by you with no ask", strings.Replace(editBase, "## 2 [ ] test\nneeds: 1", "## 2 [!] test\nneeds: 1\nreason: which?\nblocked by: you", 1), "no ask", 7},
		{"ask on an open step", strings.Replace(editBase, "needs: 1\n", "needs: 1\nask: which?\n", 1), "goes on a [!] step", 7},
		{"ask options with no recommend", strings.Replace(editBase, "## 2 [ ] test\nneeds: 1",
			"## 2 [!] test\nneeds: 1\nreason: which?\nblocked by: you\nask: which?\noptions: a, b", 1), "recommend", 7},
		{"an answer by the agent", editBase + "\nAnswer from you (the desk): b\n", "the person's to write", 7},
		{"a cycle", strings.Replace(editBase, "## 1 [x] build\n", "## 1 [x] build\nneeds: 2\n", 1), "cycle", 0},
		{"delegate not spawn", strings.Replace(editBase, "needs: 1\n", "needs: 1\ndelegate: owner-9\n", 1), "write delegate: spawn", 7},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ps := CheckEdit([]byte(editBase), []byte(c.new))
			got := problemsText(ps)
			if !strings.Contains(got, c.want) {
				t.Fatalf("want %q in:\n%s", c.want, got)
			}
			if c.line > 0 && ps[0].Line != c.line {
				t.Errorf("line %d, want %d: %s", ps[0].Line, c.line, got)
			}
		})
	}
	ok := []string{
		strings.Replace(editBase, "## 2 [ ] test", "## 2 [x] test", 1) + "account: true passed\n",
		strings.Replace(editBase, "## 2 [ ] test\nneeds: 1", "## 2 [!] test\nneeds: 1\nreason: which?\nblocked by: you\nask: which?\noptions: a, b\nrecommend: a", 1),
		strings.Replace(editBase, "needs: 1\n", "needs: 1\ndelegate: spawn\nagent: codex\nbudget: $2\n", 1),
		strings.Replace(editBase, "needs: 1\n", "needs: 1\ndelegate: task\n", 1), // the word before tasks went
		editBase + "\n## 3 [ ] more\ndone when: x\n",
	}
	for i, n := range ok {
		if ps := CheckEdit([]byte(editBase), []byte(n)); len(ps) > 0 {
			t.Errorf("valid edit %d refused:\n%s", i, problemsText(ps))
		}
	}
}

// A dropped step stays dropped, and the reopen cap is the host's count.
func TestCheckText_DropAndCap(t *testing.T) {
	stored, _, _ := parseForTest(editBase)
	dropped := strings.Replace(editBase, "## 2 [ ] test\nneeds: 1", "## 2 [-] test\nneeds: 1\nreason: not needed", 1)
	ck, ps := CheckText(stored, dropped, EditOpts{})
	if len(ps) > 0 {
		t.Fatal(problemsText(ps))
	}
	if _, ps := CheckText(ck.Graph, editBase, EditOpts{}); !strings.Contains(problemsText(ps), "dropped and stays so") {
		t.Errorf("undrop: %s", problemsText(ps))
	}
	reopen := strings.Replace(editBase, "## 1 [x] build", "## 1 [ ] build", 1)
	if _, ps := CheckText(stored, reopen, EditOpts{Reopens: func(string) int { return MaxReopens }}); !strings.Contains(problemsText(ps), "the cap") {
		t.Errorf("past the cap: %s", problemsText(ps))
	}
	if ck, ps := CheckText(stored, reopen, EditOpts{Reopens: func(string) int { return 0 }}); len(ps) > 0 || len(ck.Moves) != 1 || ck.Moves[0].ID != "1" {
		t.Errorf("a reopen: %+v %s", ck.Moves, problemsText(ps))
	}
}

// The contents block is ignored by the check: edits in it change nothing.
func TestCheckEdit_IgnoresContents(t *testing.T) {
	g, _, _ := parseForTest(editBase)
	with := withContentsForTest(editBase, g)
	edited := strings.Replace(with, "| 2 | todo |", "| 2 | done |", 1)
	if ps := CheckEdit([]byte(editBase), []byte(edited)); len(ps) > 0 {
		t.Errorf("a block edit refused: %s", problemsText(ps))
	}
}

// NoStart (dun's conductor mode): the editor's start of a todo step is
// refused, with its line; a blocked step it may start, and a sub-agent's
// edit is the child guard's, not this one's.
func TestCheckText_NoStart(t *testing.T) {
	stored, _, _ := planfile.ParsePreamble(editBase)
	start := strings.Replace(editBase, "## 2 [ ] test", "## 2 [>] test", 1)
	_, ps := CheckText(stored, start, EditOpts{NoStart: true})
	if got := problemsText(ps); !strings.Contains(got, "step 2 cannot start here: conductor mode") || ps[0].Line != 7 {
		t.Fatalf("a start under NoStart: %s", got)
	}
	if _, ps := CheckText(stored, start, EditOpts{}); len(ps) > 0 {
		t.Errorf("a start without NoStart: %s", problemsText(ps))
	}
	added := editBase + "\n## 3 [>] more\ndone when: x\n"
	if _, ps := CheckText(stored, added, EditOpts{NoStart: true}); !strings.Contains(problemsText(ps), "step 3 cannot start here") {
		t.Errorf("a new step started under NoStart: %s", problemsText(ps))
	}
	blocked := strings.Replace(editBase, "## 2 [ ] test\nneeds: 1", "## 2 [!] test\nneeds: 1\nreason: a key", 1)
	stored2, _, _ := planfile.ParsePreamble(blocked)
	if _, ps := CheckText(stored2, strings.Replace(blocked, "## 2 [!] test\nneeds: 1\nreason: a key", "## 2 [>] test\nneeds: 1", 1), EditOpts{NoStart: true}); len(ps) > 0 {
		t.Errorf("a blocked step's start under NoStart: %s", problemsText(ps))
	}
}

// A step a child works: the parent may close it, drop it or send it back
// (todo with a reason); any other change of its status or owner is dun's.
func TestCheckText_ChildOwnedStep(t *testing.T) {
	stored, _, _ := planfile.ParsePreamble(editBase)
	stored.Get("2").Status, stored.Get("2").Owner = taskgraph.Doing, "child 1"
	cur := planfile.Markdown(stored)
	head := "## 2 [>] test"
	if !strings.Contains(cur, head) {
		t.Fatalf("no %q in\n%s", head, cur)
	}
	for name, c := range map[string]struct {
		box, extra string
		ok         bool
	}{
		"close":           {"[x]", "account: checked\n", true},
		"drop":            {"[-]", "reason: not needed\n", true},
		"send back":       {"[ ]", "reason: the test is missing\n", true},
		"todo, no reason": {"[ ]", "", false},
		"block":           {"[!]", "reason: a key\n", false},
	} {
		text := strings.Replace(cur, head+"\n", "## 2 "+c.box+" test\n"+c.extra, 1)
		ck, ps := CheckText(stored, text, EditOpts{})
		if c.ok && len(ps) > 0 {
			t.Errorf("%s: %s", name, problemsText(ps))
		}
		if !c.ok && !strings.Contains(problemsText(ps), "child 1 works it") {
			t.Errorf("%s: want the child's refusal, got %q", name, problemsText(ps))
		}
		if c.ok && (len(ck.Moves) != 1 || ck.Moves[0].From != taskgraph.Doing) {
			t.Errorf("%s: moves %+v", name, ck.Moves)
		}
	}
	if _, ps := CheckText(stored, strings.Replace(cur, head+"\n", "## 2 [x] test\naccount: x\n", 1), EditOpts{Child: true, Step: "2"}); len(ps) == 0 {
		t.Error("a child closed its own step")
	}
}

// A step that leaves [!] drops its blocker fields and its ask's.
func TestCheckText_UnblockClearsTheBlock(t *testing.T) {
	blocked := strings.Replace(editBase, "## 2 [ ] test\nneeds: 1", "## 2 [!] test\nneeds: 1\nreason: which db\nblocked by: you\nready when: they pick\nask: Which db?\noptions: pg, sqlite", 1)
	stored, _, _ := planfile.ParsePreamble(blocked)
	if planfile.Ask(stored.Get("2")) == "" {
		t.Fatalf("no ask stored:\n%s", blocked)
	}
	text := strings.Replace(blocked, "## 2 [!] test", "## 2 [>] test", 1)
	ck, ps := CheckText(stored, text, EditOpts{})
	if len(ps) > 0 {
		t.Fatal(problemsText(ps))
	}
	n := ck.Graph.Get("2")
	for _, k := range []string{planfile.MetaBlockedBy, planfile.MetaReadyWhen, planfile.MetaAsk, planfile.MetaOptions} {
		if v := planfile.Meta(n, k); v != "" {
			t.Errorf("%s: %q stays", k, v)
		}
	}
	if !Unblocked(stored, ck.Graph) {
		t.Error("Unblocked: false")
	}
}
