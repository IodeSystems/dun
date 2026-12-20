package planfile

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

// three is a stored plan: 1 todo, 2 todo needing 1, 3 todo needing 2.
func three(t *testing.T) *taskgraph.Graph {
	t.Helper()
	g := &taskgraph.Graph{Goal: "g"}
	for _, s := range []struct{ title, need string }{{"one", ""}, {"two", "1"}, {"three", "2"}} {
		var needs []string
		if s.need != "" {
			needs = []string{s.need}
		}
		if _, err := Add(g, s.title, "low", needs, "it works", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	return g
}

// edit is stored's file with each line old replaced by new.
func edit(stored *taskgraph.Graph, pairs ...string) string {
	text := Markdown(stored)
	for i := 0; i+1 < len(pairs); i += 2 {
		text = strings.Replace(text, pairs[i], pairs[i+1], 1)
	}
	return text
}

// GAP a: a hand edit cannot start or close a step whose needs are open.
func TestCheck_RefusesStartWithOpenNeed(t *testing.T) {
	stored := three(t)
	_, err := Check(stored, edit(stored, "## 2 [ ] two", "## 2 [>] two"))
	if err == nil || !strings.Contains(err.Error(), "step 2 cannot start: needs 1 (todo)") {
		t.Fatalf("want the CLI's refusal, got %v", err)
	}
}

func TestCheck_RefusesCloseWithOpenNeed(t *testing.T) {
	stored := three(t)
	_, err := Check(stored, edit(stored, "## 2 [ ] two\n", "## 2 [x] two\naccount: did it\n"))
	if err == nil || !strings.Contains(err.Error(), "step 2 cannot start: needs 1 (todo)") {
		t.Fatalf("want a refusal, got %v", err)
	}
}

// todo → done in one edit is what a close of a todo step does
// (it starts it first): allowed when the needs are done.
func TestCheck_TodoToDoneLikeTheCLI(t *testing.T) {
	stored := three(t)
	g, err := Check(stored, edit(stored, "## 1 [ ] one\n", "## 1 [x] one\naccount: did it\n"))
	if err != nil {
		t.Fatal(err)
	}
	if g.Get("1").Status != taskgraph.Done {
		t.Fatalf("step 1: %s", g.Get("1").Status)
	}
}

// Order in the file does not matter: closing 1 and starting 2 (needs 1) in
// one edit is fine, and so is 2 then 1 in the replay.
func TestCheck_ChainInOneEdit(t *testing.T) {
	stored := three(t)
	g, err := Check(stored, edit(stored, "## 1 [ ] one\n", "## 1 [x] one\naccount: did it\n", "## 2 [ ] two", "## 2 [>] two"))
	if err != nil {
		t.Fatal(err)
	}
	if g.Get("2").Status != taskgraph.Doing {
		t.Fatalf("step 2: %s", g.Get("2").Status)
	}
}

// A blocked step closed in the text closes in one edit, as a close of
// a blocked step does: it passes through todo.
func TestCheck_BlockedToDoneLikeTheCLI(t *testing.T) {
	stored := three(t)
	if err := SetStatus(stored, "1", taskgraph.Blocked, "waiting on a key"); err != nil {
		t.Fatal(err)
	}
	g, err := Check(stored, edit(stored, "## 1 [!] one\n", "## 1 [x] one\naccount: did it\n", "reason: waiting on a key\n", ""))
	if err != nil {
		t.Fatal(err)
	}
	if n := g.Get("1"); n.Status != taskgraph.Done || n.Account != "did it" {
		t.Fatalf("step 1: status %s account %q", n.Status, n.Account)
	}
}

// A transition the table has no edge for (done → doing) is refused.
func TestCheck_RefusesDoneToDoing(t *testing.T) {
	stored := three(t)
	if err := SetStatus(stored, "1", taskgraph.Doing, ""); err != nil {
		t.Fatal(err)
	}
	if err := SetStatus(stored, "1", taskgraph.Done, "ok"); err != nil {
		t.Fatal(err)
	}
	_, err := Check(stored, edit(stored, "## 1 [x] one", "## 1 [>] one"))
	if err == nil || !strings.Contains(err.Error(), "cannot go to doing") {
		t.Fatalf("want a refusal, got %v", err)
	}
}

// A child's todo step cannot be closed by hand, as with the CLI.
func TestCheck_RefusesClosingChildsTodo(t *testing.T) {
	stored := three(t)
	stored.Get("1").Owner = "child 1"
	_, err := Check(stored, edit(stored, "## 1 [ ] one\n", "## 1 [x] one\naccount: did it\n"))
	if err == nil || !strings.Contains(err.Error(), "child 1's") {
		t.Fatalf("want a refusal, got %v", err)
	}
}

// A new step written as [>] with an open need is refused too.
func TestCheck_RefusesNewStepStartedWithOpenNeed(t *testing.T) {
	stored := three(t)
	text := Markdown(stored) + "\n## 4 [>] four\nneeds: 3\ndone when: x\n"
	_, err := Check(stored, text)
	if err == nil || !strings.Contains(err.Error(), "step 4 cannot start") {
		t.Fatalf("want a refusal, got %v", err)
	}
}

// GAP b and c: StuckSteps names steps a dropped or blocked need holds
// forever, and a [>] step whose need was reopened.
func TestStuckSteps(t *testing.T) {
	g := three(t)
	if s := StuckSteps(g); len(s) != 0 {
		t.Fatalf("fresh plan: %v", s)
	}
	if err := SetStatus(g, "1", taskgraph.Dropped, "not needed"); err != nil {
		t.Fatal(err)
	}
	s := StuckSteps(g)
	if len(s) != 1 || s[0].ID != "2" || s[0].Need != "1" {
		t.Fatalf("stuck: %+v", s)
	}
	want := "[plan] step 2 waits on dropped step 1: change step 2's needs: or drop it."
	if got := s[0].Line(""); got != want {
		t.Errorf("line:\n got %q\nwant %q", got, want)
	}

	// Reopen: 1 done, 2 doing, then 1 back to todo.
	g = three(t)
	for _, st := range []struct {
		id string
		to taskgraph.Status
	}{{"1", taskgraph.Doing}, {"1", taskgraph.Done}, {"2", taskgraph.Doing}, {"1", taskgraph.Todo}} {
		if err := SetStatus(g, st.id, st.to, "ok"); err != nil {
			t.Fatalf("%s → %s: %v (taskgraph allows reopening done → todo)", st.id, st.to, err)
		}
	}
	s = StuckSteps(g)
	if len(s) != 1 || !s[0].Doing || s[0].Need != "1" {
		t.Fatalf("stuck: %+v", s)
	}
	if got := s[0].Line("child 2"); !strings.HasPrefix(got, "[plan] child 2 works step 2, but its need 1 was reopened (todo)") {
		t.Errorf("line: %q", got)
	}
}
