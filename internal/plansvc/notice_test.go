package plansvc

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

func routeGraph(mod func(g *taskgraph.Graph)) *taskgraph.Graph {
	g := &taskgraph.Graph{Goal: "g", Nodes: []*taskgraph.Node{
		{ID: "1", Title: "worked", Status: taskgraph.Doing, Owner: "child 2", DoneWhen: "`true`"},
		{ID: "2", Title: "open", Status: taskgraph.Todo, DoneWhen: "`true`"},
		{ID: "3", Title: "done", Status: taskgraph.Done, Account: "did", DoneWhen: "`true`"},
		{ID: "4", Title: "delegated", Status: taskgraph.Todo, DoneWhen: "`true`", Meta: map[string]string{planfile.MetaDelegate: "task-7"}},
	}}
	if mod != nil {
		mod(g)
	}
	return g
}

// Route, row by row: who works a changed step is told, except the writer.
func TestRoute_Table(t *testing.T) {
	stored := routeGraph(nil)
	next := routeGraph(func(g *taskgraph.Graph) {
		for _, n := range g.Nodes {
			n.Details = "more"
		}
	})
	to := func(ns []Notice, who string) []Notice {
		var out []Notice
		for _, n := range ns {
			if n.To == who {
				out = append(out, n)
			}
		}
		return out
	}
	// The person: each worker hears it, and the session agent.
	ns := Route(stored, next, RouteOpts{Plan: "site", By: "you", Self: "main"})
	if c := to(ns, "child 2"); len(c) != 1 || !c[0].Wake || c[0].Step != "1" || !strings.HasPrefix(c[0].Text(), "[dun] site step 1: changed while you work it by you\n(- before, + now)") {
		t.Errorf("the child: %+v", c)
	}
	sess := to(ns, ToSession)
	wakes := map[string]bool{}
	for _, n := range sess {
		wakes[n.Step] = n.Wake
	}
	// A step a child works is the child's to act on; a done one is news only.
	if len(sess) != 4 || wakes["1"] || !wakes["2"] || wakes["3"] || !wakes["4"] {
		t.Errorf("the session agent: %+v", sess)
	}
	if d := to(ns, ToOwner+"task-7"); len(d) != 1 || !d[0].Wake || !strings.Contains(d[0].Text(), "contract changed by you") || !strings.Contains(d[0].Text(), "+ more") {
		t.Errorf("the task: %+v", d)
	}
	// The session agent's own edit: not told; the child and the task are.
	ns = Route(stored, next, RouteOpts{By: "main", Self: "main"})
	if len(to(ns, ToSession)) != 0 || len(to(ns, "child 2")) != 1 || len(to(ns, ToOwner+"task-7")) != 1 {
		t.Errorf("its own edit: %+v", ns)
	}
	// The child's edit of its own step: the session agent hears it (no
	// wake), the child does not.
	own := routeGraph(func(g *taskgraph.Graph) { g.Get("1").Details = "notes" })
	ns = Route(stored, own, RouteOpts{By: "child 2", Self: "main", Skip: "1"})
	if len(ns) != 1 || ns[0].To != ToSession || ns[0].Wake {
		t.Errorf("the child's own: %+v", ns)
	}
	// The host (answers, check results, another plan's word): only the
	// child, whose brief it changes.
	ns = Route(stored, next, RouteOpts{Self: "main"})
	if len(ns) != 1 || ns[0].To != "child 2" || ns[0].By != "" {
		t.Errorf("the host's: %+v", ns)
	}
	// A need of a [>] step reopened: its worker hears it.
	stored2 := routeGraph(func(g *taskgraph.Graph) { g.Get("1").Needs = []string{"3"} })
	next2 := routeGraph(func(g *taskgraph.Graph) {
		g.Get("1").Needs = []string{"3"}
		g.Get("3").Status, g.Get("3").Account = taskgraph.Todo, ""
	})
	ns = Route(stored2, next2, RouteOpts{By: "main", Self: "main"})
	if c := to(ns, "child 2"); len(c) != 1 || !strings.Contains(c[0].Text(), "step 3, which your step needs, was reopened") {
		t.Errorf("a need reopened: %+v", ns)
	}
}

// The envelope, a digest, and the inbox that merges what waits.
func TestNotice_DigestAndInbox(t *testing.T) {
	a := Notice{Plan: "p", Step: "1", Event: "changed", By: "you", Body: []string{"- x", "+ y"}}
	if a.Text() != "[dun] p step 1: changed by you\n- x\n+ y" {
		t.Errorf("%q", a.Text())
	}
	if (Notice{Plan: "p", Event: "report", By: "its owner"}).Text() != "[dun] p: report by its owner" {
		t.Error("a plan's notice")
	}
	var b Inbox
	b.Put("s", a)
	if b.Wakes("s") || !b.Has("s") {
		t.Error("informational")
	}
	b.Put("s", a, Notice{Plan: "p", Step: "2", Event: "need met", By: "q", Wake: true})
	text, wake := b.Take("s")
	if !wake || strings.Count(text, "[dun] ") != 2 || !IsNotice(text) {
		t.Errorf("one message, the same one once: %q %v", text, wake)
	}
	if b.Has("s") {
		t.Error("taken")
	}
}
