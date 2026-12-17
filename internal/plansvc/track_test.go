package plansvc

import (
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// Whose move a step is, as the overview groups tracked steps.
func TestStepMove(t *testing.T) {
	node := func(st taskgraph.Status, meta map[string]string, owner string) *taskgraph.Node {
		return &taskgraph.Node{ID: "1", Status: st, Meta: meta, Owner: owner}
	}
	for _, c := range []struct {
		name  string
		n     *taskgraph.Node
		ask   string
		sched bool
		want  string
	}{
		{"done", node(taskgraph.Done, nil, ""), "", false, ""},
		{"dropped", node(taskgraph.Dropped, nil, ""), "", false, ""},
		{"an ask", node(taskgraph.Blocked, map[string]string{planfile.MetaBlockedBy: "you"}, ""), proto.AskApprove, false, proto.MoveYou},
		{"an ask on an open step", node(taskgraph.Todo, nil, ""), proto.AskChoose, true, proto.MoveYou},
		{"blocked on you", node(taskgraph.Blocked, map[string]string{planfile.MetaBlockedBy: "the person"}, ""), "", false, proto.MoveYou},
		{"blocked, no one named", node(taskgraph.Blocked, nil, ""), "", false, proto.MoveYou},
		{"blocked, a child's", node(taskgraph.Blocked, nil, "child 2"), "", false, proto.MoveAgent},
		{"blocked by a step", node(taskgraph.Blocked, map[string]string{planfile.MetaBlockedBy: "step 3"}, ""), "", false, proto.MoveAgent},
		{"blocked by someone", node(taskgraph.Blocked, map[string]string{planfile.MetaBlockedBy: "Dana"}, ""), "", false, proto.MoveSomeone},
		{"blocked on CI, watched", node(taskgraph.Blocked, map[string]string{planfile.MetaBlockedBy: "CI", planfile.MetaWatch: "gh run list"}, ""), "", false, proto.MoveChecking},
		{"watched, open", node(taskgraph.Todo, map[string]string{planfile.MetaWatch: "gh run list"}, ""), "", true, proto.MoveChecking},
		{"another plan's step", node(taskgraph.Todo, map[string]string{planfile.MetaXNeeds: "p#1"}, ""), "", false, proto.MoveSomeone},
		{"delegated, its owner's", node(taskgraph.Todo, map[string]string{planfile.MetaXNeeds: "owner-1#1", planfile.MetaDelegate: "owner-1"}, ""), "", false, proto.MoveAgent},
		{"scheduled", node(taskgraph.Todo, nil, ""), "", true, proto.MoveScheduled},
		{"a child works it", node(taskgraph.Doing, nil, "child 1"), "", true, proto.MoveAgent},
		{"the agent's", node(taskgraph.Doing, nil, "main"), "", false, proto.MoveAgent},
	} {
		if got := StepMove(c.n, c.ask, c.sched); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// Tracked lists the tracked steps in order, each under the nearest
// tracked step that needs it (through steps not tracked), with its worker:
// the plan's session, a child in it, or a delegated step's owner.
func TestTracked_WorkersAndNesting(t *testing.T) {
	text := "# Plan: Site\n\n" +
		"## 1 [>] Fix the login redirect\ntrack: Login\ndone when: x\n\n" +
		"## 2 [ ] Glue\nneeds: 1\ndone when: x\n\n" +
		"## 3 [ ] Launch the site\ntrack: Launch\nneeds: 2, 4\ndone when: x\n\n" +
		"## 4 [ ] Write the hero copy\nneeds: owner-7#1\ndelegate: owner-7\ndone when: x\n\n" +
		"## 5 [ ] Not tracked\ndone when: x\n\n" +
		"## 6 [ ] Ask about it\ndelegate: spawn\ndone when: x\n"
	g, probs := planfile.Parse(text)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	g.Get("1").Owner = "child 2"
	got := Tracked(g, TrackOpts{Plan: "s1", Asks: map[string]string{"3": proto.AskApprove},
		Scheduled: func(w string) bool { return w == "s1" }})
	want := []proto.TrackedStep{
		{Step: "1", Title: "Login", Status: "doing", Move: proto.MoveAgent, Worker: "s1", Child: "child 2", Parent: "s1#3"},
		{Step: "3", Title: "Launch", Status: "todo", Move: proto.MoveYou, Worker: "s1"},
		{Step: "4", Title: "Write the hero copy", Status: "todo", Move: proto.MoveAgent, Worker: "owner-7", Parent: "s1#3"},
		{Step: "6", Title: "Ask about it", Status: "todo", Move: proto.MoveAgent},
	}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if Tracked(&taskgraph.Graph{Nodes: []*taskgraph.Node{{ID: "1"}}}, TrackOpts{Plan: "s"}) != nil || Tracked(nil, TrackOpts{}) != nil {
		t.Fatal("nothing tracked")
	}

	// The owner's plan nests under the delegated step, its own nesting kept.
	owner := proto.OpenPlan{Session: "owner-7", Tracked: []proto.TrackedStep{
		{Step: "1", Title: "Hero", Worker: "owner-7"}, {Step: "2", Title: "Draft", Worker: "owner-7", Parent: "owner-7#1"}}}
	other := proto.OpenPlan{Session: "s9", Tracked: []proto.TrackedStep{{Step: "1", Title: "Mine", Worker: "s9"}}}
	plans := []proto.OpenPlan{owner, {Session: "s1", Tracked: got}, other}
	NestTracked(plans)
	if plans[0].Tracked[0].Parent != "s1#4" || plans[0].Tracked[1].Parent != "owner-7#1" || plans[2].Tracked[0].Parent != "" {
		t.Fatalf("%+v %+v", plans[0].Tracked, plans[2].Tracked)
	}
}
