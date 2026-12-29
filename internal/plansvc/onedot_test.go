package plansvc

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// The tree of the one-dot tests: coordinator "root" launched "mid",
// which launched "kid" and "sib"; "other" is a second coordinator.
var dotParents = map[string]string{"mid": "root", "kid": "mid", "sib": "mid"}

func dotParent(plan string) string { return dotParents[plan] }

// dotSetup is a Service whose plans are the tree's, each parserPlan.
func dotSetup(t *testing.T) *Service {
	t.Helper()
	store := &MapStore{}
	x := &XNeeds{Plans: StorePlans{Store: store, IDs: store.IDs}}
	svc := &Service{Store: store, Refs: x.For("carl"), Parent: dotParent}
	for _, id := range []string{"root", "mid", "kid", "sib", "other"} {
		if _, err := svc.Import(context.Background(), id, "", parserPlan, false); err != nil {
			t.Fatal(err)
		}
	}
	return svc
}

func title(t *testing.T, svc *Service, plan, step string) string {
	t.Helper()
	d, _ := svc.Store.Load(context.Background(), plan)
	return d.Graph.Get(step).Title
}

// Who may change kid's plan: kid, its parent mid, the person; never its
// sibling sib, its grandparent root, or another coordinator. A refusal
// names the step, its owner, and that the actor can message it.
func TestOneDot_Edit(t *testing.T) {
	svc := dotSetup(t)
	ctx := context.Background()
	for _, c := range []struct {
		actor string
		ok    bool
	}{{"kid", true}, {"mid", true}, {Person, true}, {"", true}, {"sib", false}, {"root", false}, {"other", false}} {
		err := svc.Plan("kid", c.actor).Edit(ctx, func(g *taskgraph.Graph) error {
			g.Get("1").Title = "Lex, by " + c.actor
			return nil
		})
		got := title(t, svc, "kid", "1")
		if c.ok {
			if err != nil || got != "Lex, by "+c.actor {
				t.Fatalf("%q: %v, title %q", c.actor, err, got)
			}
			continue
		}
		var e *NotYoursError
		if !errors.As(err, &e) || got == "Lex, by "+c.actor {
			t.Fatalf("%q changed kid's step: %v, title %q", c.actor, err, got)
		}
		want := "kid#1 is kid's, not " + c.actor + "'s: you change only your own plan and your direct children's. Message kid"
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: %v\nwant %q", c.actor, err, want)
		}
	}
}

// A need is a change of the waiter's own node: a step of another
// coordinator's plan may be needed from one's own, asking no one; the
// other plan is not changed.
func TestOneDot_NeedOntoOwnNode(t *testing.T) {
	svc := dotSetup(t)
	ctx := context.Background()
	before, _ := svc.Store.Load(ctx, "other")
	if err := svc.Plan("kid", "kid").Edit(ctx, func(g *taskgraph.Graph) error {
		return planfile.AddXNeeds(g, "2", []string{"other#1"})
	}); err != nil {
		t.Fatal(err)
	}
	d, _ := svc.Store.Load(ctx, "kid")
	if xs := planfile.XNeeds(d.Graph.Get("2")); len(xs) != 1 || xs[0] != "other#1" {
		t.Fatalf("needs: %v", xs)
	}
	after, _ := svc.Store.Load(ctx, "other")
	if len(ChangedSteps(&before.Graph, &after.Graph)) != 0 {
		t.Fatal("the needed plan changed")
	}
	// The need on another's plan is not a way to change it.
	if err := svc.Plan("other", "kid").Edit(ctx, func(g *taskgraph.Graph) error {
		return planfile.AddXNeeds(g, "2", []string{"kid#1"})
	}); err == nil {
		t.Fatal("kid added a need to other's step")
	}
}

// A plan file's save by one who may not change the plan applies none of
// it, and names each step it changed at its line; the parent's applies.
func TestOneDot_ApplyTextAllOrNone(t *testing.T) {
	svc := dotSetup(t)
	ctx := context.Background()
	text := strings.NewReplacer("Lex", "Lex it", "Parse", "Parse it").Replace(parserPlan)
	for _, actor := range []string{"sib", "root"} {
		res := svc.ApplyText(ctx, "kid", actor, text, false)
		if len(res.Problems) != 2 || res.Changed {
			t.Fatalf("%s: %+v", actor, res)
		}
		for i, st := range []string{"1", "2"} {
			p := res.Problems[i]
			if p.Step != st || p.Line == 0 || !strings.Contains(p.Msg, "kid#"+st+" is kid's, not "+actor+"'s") {
				t.Fatalf("%s: problem %d: %+v", actor, i, p)
			}
		}
		if title(t, svc, "kid", "1") != "Lex" || title(t, svc, "kid", "2") != "Parse" {
			t.Fatalf("%s: applied in part", actor)
		}
	}
	if res := svc.ApplyText(ctx, "kid", "mid", text, false); len(res.Problems) > 0 || !res.Changed {
		t.Fatalf("parent: %+v", res)
	}
	if title(t, svc, "kid", "1") != "Lex it" || title(t, svc, "kid", "2") != "Parse it" {
		t.Fatal("the parent's save did not apply")
	}
}

// Every other write of the Service is checked the same way: an import
// over the plan, a preamble edit (Update).
func TestOneDot_ImportAndUpdate(t *testing.T) {
	svc := dotSetup(t)
	ctx := context.Background()
	if _, err := svc.Import(ctx, "kid", "sib", summaryPlan, true); err == nil {
		t.Fatal("a sibling replaced the plan")
	}
	if err := svc.Update(ctx, "root", "kid", func(d *Data) error { d.Preamble = "x"; return nil }); err == nil {
		t.Fatal("the grandparent changed the preamble")
	}
	if err := svc.Update(ctx, Person, "kid", func(d *Data) error { d.Preamble = "x"; return nil }); err != nil {
		t.Fatal(err)
	}
	if title(t, svc, "kid", "1") != "Lex" {
		t.Fatal("replaced")
	}
}
