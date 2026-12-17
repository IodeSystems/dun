package plansvc

import (
	"strings"
	"testing"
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
