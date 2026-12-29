package hostmodel

import (
	"slices"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A parent is not done while any node under it, at any depth, has normal
// work open (docs/product.md "Done is an act"; docs/notes/stream-children.md,
// phase e): the ask reads Working, its signal names the path to the deepest
// open node, and its AskView lists that path, top-down (Waits).

const (
	api       = "/home/sam/api"
	fixSignup = "/home/sam/api/fix-signup"
	addTests  = "/home/sam/api/fix-signup/add-tests"
)

// rollup derives the ask "Ship" (r1, its plan done) over the rows and plans
// given beside it, and returns its AskView.
func rollup(t *testing.T, rows []proto.ModelSession, plans []proto.OpenPlan) *proto.AskView {
	t.Helper()
	in := proto.ModelInput{
		Sessions: append([]proto.ModelSession{row("r1", api, func(r *proto.ModelSession) { r.Title, r.Last = "Ship", "Handed off." })}, rows...),
		Listing:  proto.PlanListing{Plans: plans, Finished: []proto.OpenPlan{plan("r1", api, steps("done"), nil)}},
	}
	v := asks(t, Derive(dundIn(in), Options{}))["Ship"].Ask
	if v == nil {
		t.Fatal("no ask Ship")
	}
	return v
}

func spawnedBy(by string, f func(*proto.ModelSession)) func(*proto.ModelSession) {
	return func(r *proto.ModelSession) {
		r.SpawnedBy = by
		if f != nil {
			f(r)
		}
	}
}

func finished(p proto.OpenPlan) proto.OpenPlan { p.Steps = steps("done"); return p }

func TestAnAskWaitsOnItsGrandchildAlone(t *testing.T) {
	// r1 → o1 (fix-signup, its plan done) → o2 (add-tests, a step open).
	rows := []proto.ModelSession{
		row("o1", fixSignup, spawnedBy("r1", nil)),
		row("o2", addTests, spawnedBy("o1", nil)),
	}
	v := rollup(t, rows, []proto.OpenPlan{finished(plan("o1", fixSignup, nil, nil)), plan("o2", addTests, steps("done", "todo"), nil)})
	if v.State != proto.AskWorking || v.Signal != "waiting on fix-signup › add-tests" || !slices.Equal(v.Waits, []string{"o1", "o2"}) {
		t.Fatalf("%+v", v)
	}
	// Its last step done: the ask is Done, as before.
	v = rollup(t, rows, []proto.OpenPlan{finished(plan("o1", fixSignup, nil, nil)), finished(plan("o2", addTests, nil, nil))})
	if v.State != proto.AskDone || v.Waits != nil {
		t.Fatalf("all done: %+v", v)
	}
}

func TestTheDeepestOpenNodeIsNamed(t *testing.T) {
	// Both open: the line goes to the grandchild, through its parent.
	rows := []proto.ModelSession{row("o1", fixSignup, spawnedBy("r1", nil)), row("o2", addTests, spawnedBy("o1", nil))}
	v := rollup(t, rows, []proto.OpenPlan{plan("o1", fixSignup, steps("doing"), nil), plan("o2", addTests, steps("todo"), nil)})
	if v.State != proto.AskWorking || v.Signal != "waiting on fix-signup › add-tests" || !slices.Equal(v.Waits, []string{"o1", "o2"}) {
		t.Fatalf("%+v", v)
	}
}

func TestALowPriorityGrandchildDoesNotHoldTheAsk(t *testing.T) {
	low := steps("done", "todo")
	low[1].Priority = "low"
	rows := []proto.ModelSession{row("o1", fixSignup, spawnedBy("r1", nil)), row("o2", addTests, spawnedBy("o1", nil))}
	v := rollup(t, rows, []proto.OpenPlan{finished(plan("o1", fixSignup, nil, nil)), plan("o2", addTests, low, nil)})
	if v.State != proto.AskDone || v.Waits != nil {
		t.Fatalf("%+v", v)
	}
}

func TestALoopInTheTreeIsWalkedOnce(t *testing.T) {
	// o1 and o2 name each other: neither reaches a root, so neither is
	// the ask's (rootOf refuses a loop), and the ask is Done; o3 under
	// r1, reached through o1's loop-free branch, is counted once.
	rows := []proto.ModelSession{
		row("o1", fixSignup, spawnedBy("o2", nil)),
		row("o2", addTests, spawnedBy("o1", nil)),
		row("o3", fixSignup, spawnedBy("r1", func(r *proto.ModelSession) { r.Outcome = proto.OutcomeActive })),
		row("o4", addTests, spawnedBy("o3", func(r *proto.ModelSession) { r.Outcome = proto.OutcomeDone })),
	}
	v := rollup(t, rows, nil)
	if v.State != proto.AskWorking || !slices.Equal(v.Waits, []string{"o3"}) || slices.Contains(v.Tree, "o1") {
		t.Fatalf("%+v", v)
	}
	// A tree whose nodes name each other below the root (o5 ↔ o6, o5 also
	// the root's): the walk stops at a node it has seen.
	n := map[string]*node{
		"r1": {id: "r1", cwd: api},
		"o5": {id: "o5", parent: "r1", cwd: fixSignup, row: &proto.ModelSession{ID: "o5", Outcome: proto.OutcomeDone}},
		"o6": {id: "o6", parent: "o5", cwd: addTests, row: &proto.ModelSession{ID: "o6", Outcome: proto.OutcomeOpen}},
	}
	tree := []*node{n["r1"], n["o5"], n["o6"], n["o5"]} // o5 twice
	if p := waitPath(n["r1"], tree); len(p) != 2 || p[0] != n["o5"] || p[1] != n["o6"] {
		t.Fatalf("path %v", idsOf(p))
	}
	n["o5"].parent = "o6" // and a loop: o5 → o6 → o5, no way down from r1
	if p := waitPath(n["r1"], tree); p != nil {
		t.Fatalf("a loop: %v", idsOf(p))
	}
}

func TestAChildWithNoPlanIsOpenUntilItsOutcomeIsTold(t *testing.T) {
	for _, c := range []struct {
		outcome string
		closed  bool
		want    string
	}{
		{proto.OutcomeActive, false, proto.AskWorking}, // none told yet
		{proto.OutcomeOpen, false, proto.AskWorking},
		{proto.OutcomeBlocked, false, proto.AskWorking},
		{proto.OutcomeDone, false, proto.AskDone},
		{proto.OutcomeActive, true, proto.AskDone}, // the person closed it
		{"", false, proto.AskDone},                 // started for no subproject, or a gateway from before: not counted
	} {
		v := rollup(t, []proto.ModelSession{row("s1", fixSignup, spawnedBy("r1", func(r *proto.ModelSession) {
			r.Outcome = c.outcome
			if c.closed {
				r.Archived = &proto.ChatClosed{Reason: "done", At: t0}
			}
		}))}, nil)
		if v.State != c.want {
			t.Errorf("%q closed=%v: %+v, want %s", c.outcome, c.closed, v, c.want)
		}
		if c.want == proto.AskWorking && (v.Signal != "waiting on fix-signup" || !slices.Equal(v.Waits, []string{"s1"})) {
			t.Errorf("%q: %+v", c.outcome, v)
		}
	}
}

func TestAHostedSubAgentIsTheAsksOwnSteps(t *testing.T) {
	// r1.1, hosted, idle with a plan open: its work is r1's steps, which
	// are done: not counted, the ask is Done (as before).
	v := rollup(t, []proto.ModelSession{row("r1.1", api, func(r *proto.ModelSession) { r.SpawnedBy = "r1" })},
		[]proto.OpenPlan{plan("r1.1", api, steps("todo"), nil)})
	if v.State != proto.AskDone {
		t.Fatalf("%+v", v)
	}
}

func TestAClosedAskIsDoneWhateverItsChildrenHold(t *testing.T) {
	in := proto.ModelInput{Sessions: []proto.ModelSession{
		row("r1", api, func(r *proto.ModelSession) { r.Title, r.Archived = "Ship", &proto.ChatClosed{Reason: "done", At: t0} }),
		row("s1", fixSignup, spawnedBy("r1", func(r *proto.ModelSession) { r.Outcome = proto.OutcomeActive })),
	}}
	if v := asks(t, Derive(dundIn(in), Options{}))["Ship"].Ask; v == nil || v.State != proto.AskDone || v.Waits != nil {
		t.Fatalf("%+v", v)
	}
}
