package planfile

import (
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

const xPlan = `# Plan: summary

## 1 [ ] Gather
done when: ` + "`true`" + `

## 2 [ ] Sum it up
needs: 1, parser#3 · effort: low
done when: ` + "`true`" + `

## 3 [ ] Elsewhere only
needs: 20261216-150405#1
done when: ` + "`true`" + `
`

// A need on another plan's step is read out of the needs line, kept in
// the step's meta, and written back on the same line; taskgraph sees only
// the plan's own steps.
func TestXNeeds_ParseAndWriteBack(t *testing.T) {
	g, probs := Parse(xPlan)
	if len(probs) > 0 {
		t.Fatal(Problems(probs))
	}
	two, three := g.Get("2"), g.Get("3")
	if !slices.Equal(two.Needs, []string{"1"}) || !slices.Equal(XNeeds(two), []string{"parser#3"}) {
		t.Fatalf("2: %v %v", two.Needs, XNeeds(two))
	}
	if len(three.Needs) != 0 || !slices.Equal(XNeeds(three), []string{"20261216-150405#1"}) {
		t.Fatalf("3: %v %v", three.Needs, XNeeds(three))
	}
	md := Markdown(Merge(nil, g))
	if !strings.Contains(md, "needs: 1, parser#3\n") || !strings.Contains(md, "needs: 20261216-150405#1\n") {
		t.Fatalf("written back:\n%s", md)
	}
	again, probs := Parse(md)
	if len(probs) > 0 || !slices.Equal(XNeeds(again.Get("2")), []string{"parser#3"}) {
		t.Fatalf("round trip: %v %v", probs, XNeeds(again.Get("2")))
	}
	if _, probs := Parse(strings.Replace(xPlan, "parser#3", "parser#", 1)); len(probs) == 0 || !strings.Contains(Problem(probs[0]), "<session>#<step>") {
		t.Fatalf("a bad ref: %v", probs)
	}
}

// An unmet external need holds its step, and only its step: the siblings
// are ready, Next skips it, a start is refused; met, it is ready. The
// state is dun's: a text that leaves it out keeps it.
func TestXNeeds_UnmetHoldsOnlyItsStep(t *testing.T) {
	g, _ := Parse(xPlan)
	g = Merge(nil, g)
	if r := Ready(g); !slices.Equal(r, []string{"1"}) {
		t.Fatalf("ready: %v", r)
	}
	if err := SetStatus(g, "3", taskgraph.Doing, ""); err == nil || !strings.Contains(err.Error(), "not resolved") {
		t.Fatalf("start: %v", err)
	}
	SetXState(g.Get("3"), "20261216-150405#1", XState{Title: "Write the parser", State: XWaiting})
	if ok, why := CanStart(g, "3"); ok || !strings.Contains(why[0], `"Write the parser" step 1`) {
		t.Fatalf("waiting: %v %v", ok, why)
	}
	eff, err := ApplyX(g, "3", "20261216-150405#1", XState{Title: "Write the parser", StepTitle: "Write it", State: XMet, Why: "go test passes"})
	if err != nil || !eff.Changed {
		t.Fatalf("met: %+v %v", eff, err)
	}
	if r := Ready(g); !slices.Equal(r, []string{"1", "3"}) {
		t.Fatalf("ready once met: %v", r)
	}
	if !strings.Contains(g.Get("3").Details, `Note from step 20261216-150405#1 ("Write the parser", done): go test passes`) {
		t.Fatalf("note: %q", g.Get("3").Details)
	}
	if eff, _ := ApplyX(g, "3", "20261216-150405#1", XState{Title: "Write the parser", StepTitle: "Write it", State: XMet, Why: "go test passes"}); eff.Changed {
		t.Fatal("the same delivery twice changed it")
	}
	// A text written without the state keeps it.
	next, _ := Parse(Markdown(g))
	kept := Merge(g, next)
	if st, ok := XStateOf(kept.Get("3"), "20261216-150405#1"); !ok || st.State != XMet {
		t.Fatalf("kept: %+v", kept.Get("3").Meta)
	}
	if !strings.Contains(Show(kept), `20261216-150405#1 ("Write the parser" step 1: met)`) {
		t.Fatalf("show: %s", Show(kept))
	}
	if NeedsChanged(g, kept) {
		t.Fatal("no needs changed")
	}
	if err := SetNeeds(kept, "3", []string{"1"}); err != nil {
		t.Fatal(err)
	}
	if !NeedsChanged(g, kept) || len(XNeeds(kept.Get("3"))) != 0 || kept.Get("3").Meta[MetaXState] != "" {
		t.Fatalf("set: %+v", kept.Get("3").Meta)
	}
}

// Lost: an open step is blocked for a decision, by the other step (not
// the person); met again, it is todo again. Reopened (waiting after met):
// a done step stays done.
func TestXNeeds_LostBlocksReopenedKeepsDone(t *testing.T) {
	g, _ := Parse(xPlan)
	g = Merge(nil, g)
	ref := "parser#3"
	SetXState(g.Get("2"), ref, XState{Title: "Parser", State: XWaiting})
	eff, err := ApplyX(g, "2", ref, XState{Title: "Parser", State: XLost, Why: "was dropped: not needed"})
	if err != nil || !eff.Blocked || g.Get("2").Status != taskgraph.Blocked {
		t.Fatalf("lost: %+v %v", eff, err)
	}
	if by := BlockedBy(g.Get("2")); by != `"Parser" step 3` || OnPerson(by) {
		t.Fatalf("blocked by: %q", by)
	}
	if eff, err := ApplyX(g, "2", ref, XState{Title: "Parser", State: XMet, Why: "done after all"}); err != nil || !eff.Unblocked {
		t.Fatalf("met again: %+v %v", eff, err)
	}
	if err := SetStatus(g, "1", taskgraph.Done, "ok"); err != nil {
		t.Fatal(err)
	}
	if err := SetStatus(g, "2", taskgraph.Done, "ok"); err != nil {
		t.Fatal(err)
	}
	if eff, err := ApplyX(g, "2", ref, XState{Title: "Parser", State: XWaiting, Why: "reopened"}); err != nil || !eff.Changed || eff.Status != taskgraph.Done {
		t.Fatalf("reopened: %+v %v", eff, err)
	}
	if _, err := ApplyX(g, "1", ref, XState{State: XMet}); err == nil {
		t.Fatal("a step that does not need it")
	}
}

// AddXNeeds adds other plans' steps beside the plan's own needs.
func TestXNeeds_AddOn(t *testing.T) {
	g, _ := Parse(xPlan)
	if err := AddXNeeds(g, "2", []string{"tasks#1"}); err != nil {
		t.Fatal(err)
	}
	if n := g.Get("2"); !slices.Equal(XNeeds(n), []string{"parser#3", "tasks#1"}) || !slices.Equal(n.Needs, []string{"1"}) {
		t.Fatalf("%v %v", n.Needs, XNeeds(n))
	}
	if err := AddXNeeds(g, "2", []string{"1"}); err == nil {
		t.Fatal("a step of this plan in --on")
	}
	if u := Unresolved(g); !slices.Equal(u, []string{"2: parser#3", "2: tasks#1", "3: 20261216-150405#1"}) {
		t.Fatalf("unresolved: %v", u)
	}
}

// An ask step (docs/asks.md): when its owner's root is done, the step is
// decided, done with the owner's account, and what needs it is ready.
func TestXNeeds_AskStepDecided(t *testing.T) {
	const owner = "20261217-170000"
	text := "# Plan: g\n\n## 1 [!] Cache store\nreason: the person decides; its owner briefs them\nask: SQLite or Postgres?\n" +
		"delegate: " + owner + "\nneeds: " + owner + "#1\ndone when: " + AskStepDoneWhen + "\n\n## 2 [ ] Build the cache\nneeds: 1\ndone when: built\n"
	g, probs := Parse(text)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	g = Merge(nil, g)
	if !IsAskStep(g.Get("1")) || !DecidedDoneWhen(g.Get("1").DoneWhen) {
		t.Fatalf("an ask step: %+v", g.Get("1"))
	}
	SetXState(g.Get("1"), owner+"#1", XState{Title: "Cache store", State: XWaiting})
	eff, err := ApplyX(g, "1", owner+"#1", XState{Title: "Cache store", State: XMet, Why: "SQLite: one writer is all the cache has"})
	if err != nil || !eff.Decided || eff.Status != taskgraph.Done {
		t.Fatalf("decided: %+v %v", eff, err)
	}
	if n := g.Get("1"); n.Account != "decided: SQLite: one writer is all the cache has" || BlockedBy(n) != "" {
		t.Fatalf("the step: %+v", n)
	}
	if r := Ready(g); !slices.Equal(r, []string{"2"}) {
		t.Fatalf("ready: %v", r)
	}
}
