package plansvc

import (
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

type fakeListing struct {
	plans []ListedPlan
	asks  []proto.StepAsk
	sched map[string]bool
}

func (f fakeListing) ListedPlans() []ListedPlan    { return f.plans }
func (f fakeListing) ListedAsks() []proto.StepAsk  { return f.asks }
func (f fakeListing) ScheduledIdle(id string) bool { return f.sched[id] }

// One listing for both hosts: the steps as the clients see them, the
// owner's run, the counts, the tracked steps nested across plans, a closed
// plan listed apart (Finished), plans with asks first.
func TestListing(t *testing.T) {
	parse := func(text string) ListedPlan {
		g, probs := planfile.Parse(text)
		if len(probs) > 0 {
			t.Fatal(probs)
		}
		return ListedPlan{Graph: *g}
	}
	coord := parse("# Plan: Site\n\n## 1 [!] Login\ntrack: Login\nblocked by: you\nreason: which?\nask: which?\ndone when: x\n\n" +
		"## 2 [ ] Hero copy\nneeds: o1#1\ndelegate: o1\ndone when: x\n\n## 3 [x] Done one\naccount: yes\ndone when: x\n")
	coord.Session, coord.Name, coord.At = "s1", "coord", time.Unix(100, 0)
	coord.Graph.Get("2").Owner = "parent"
	owner := parse("# Plan: Hero copy\n\n## 1 [>] Hero copy\nneeds: 2\ndone when: x\n\n## 2 [>] Draft\ntrack: Draft\ndone when: x\n")
	owner.Session, owner.SpawnedBy, owner.At = "o1", "s1", time.Unix(200, 0)
	owner.Graph.Get("2").Owner = "child 1"
	spent := 0.5
	owner.Owner, owner.Queued, owner.Budget = true, true, Budget{Limit: 2, Spent: &spent}
	done := parse("# Plan: Old\n\n## 1 [x] All\naccount: yes\ndone when: x\n")
	done.Session = "s0"
	l := Listing(fakeListing{plans: []ListedPlan{owner, done, coord},
		asks: []proto.StepAsk{{ID: "pa1", Session: "s1", Step: "1", Kind: proto.AskChoose, At: "2026-12-17T00:00:00Z"}}})
	if len(l.Plans) != 2 || l.Plans[0].Session != "s1" || l.Plans[1].Session != "o1" || len(l.Asks) != 1 {
		t.Fatalf("%+v", l.Plans)
	}
	if len(l.Finished) != 1 || l.Finished[0].Session != "s0" || l.Finished[0].Closed != 1 || len(l.Finished[0].Steps) != 1 || l.Finished[0].Steps[0].Status != "done" {
		t.Fatalf("the finished plan, apart: %+v", l.Finished)
	}
	c, o := l.Plans[0], l.Plans[1]
	if c.Asks != 1 || c.Closed != 1 || c.Total != 3 || c.Steps[0].Ask != proto.AskChoose || c.Steps[0].BlockedBy != "you" ||
		c.Steps[1].Owner != "" || len(c.Steps[1].XNeeds) != 1 || c.Steps[1].XNeeds[0].Plan != "o1" || c.At != "1970-01-01T00:01:40Z" {
		t.Fatalf("coordinator: %+v", c)
	}
	if !o.Queued || o.Budget != 2 || o.Spend == nil || *o.Spend != 0.5 || o.Steps[1].Owner != "child 1" {
		t.Fatalf("owner's run: %+v", o)
	}
	if len(c.Tracked) != 2 || c.Tracked[0].Move != proto.MoveYou || c.Tracked[1].Worker != "o1" || c.Tracked[1].Move != proto.MoveAgent {
		t.Fatalf("tracked: %+v", c.Tracked)
	}
	if len(o.Tracked) != 1 || o.Tracked[0].Parent != "s1#2" || o.Tracked[0].Worker != o.Session+".1" {
		t.Fatalf("the owner's tracked: %+v", o.Tracked)
	}
	if e := Listing(fakeListing{}); e.Plans == nil || e.Asks == nil {
		t.Fatal("empty lists, not null")
	}
}

// An ask that waits on a session (owner first) is listed, but its step is
// not the person's: no ask kind on it, no ask counted, and its step reads
// blocked by that session, as the engine re-blocked it.
func TestListing_AskWaitingOnASession(t *testing.T) {
	g, probs := planfile.Parse("# Plan: Site\n\n## 1 [!] Pick the db\nblocked by: dun:main\nreason: waiting on dun:main's answer\ndone when: x\n")
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	p := ListedPlan{Graph: *g}
	p.Session = "o1"
	l := Listing(fakeListing{plans: []ListedPlan{p},
		asks: []proto.StepAsk{{ID: "pa1", Session: "o1", Step: "1", Kind: proto.AskChoose, To: "s1", ToName: "dun:main"}}})
	if len(l.Asks) != 1 || len(l.Plans) != 1 {
		t.Fatalf("%+v", l)
	}
	if o := l.Plans[0]; o.Asks != 0 || o.Steps[0].Ask != "" || o.Steps[0].BlockedBy != "dun:main" {
		t.Fatalf("the step: %+v", o)
	}
}

// A running step's clock reaches the listing (planfile box.go): its start
// and its box's end, so a reader needs no default.
func TestListing_StepClock(t *testing.T) {
	g, probs := planfile.Parse("# Plan: x\n\n## 1 [>] Build\ntime: 20m\ndone when: x\n\n## 2 [ ] Test\ndone when: x\n")
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	t0 := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	planfile.StampBoxes(nil, g, t0, planfile.DefaultBox)
	l := Listing(fakeListing{plans: []ListedPlan{{Graph: *g, Session: "s1"}}})
	s := l.Plans[0].Steps
	if s[0].Started != "2026-01-01T09:00:00Z" || s[0].BoxAt != "2026-01-01T09:20:00Z" || s[1].Started != "" || s[1].BoxAt != "" {
		t.Fatalf("%+v", s)
	}
}
