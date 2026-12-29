package plansvc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
)

// A plan's open low-priority steps are counted apart: they are not in its
// total, so a plan whose other steps are closed is finished (they keep no
// ask from being done), and every one of them, finished plan or open, is
// on the low-priority list with its context, the newest plan's first.
func TestListing_LowPriorityCountedApartAndListed(t *testing.T) {
	parse := func(session, text string, at int64) ListedPlan {
		g, probs := planfile.Parse(text)
		if len(probs) > 0 {
			t.Fatal(probs)
		}
		return ListedPlan{Session: session, Name: session, Graph: *g, At: time.Unix(at, 0)}
	}
	site := parse("s1", "# Plan: Site\n\n## 1 [x] Add the Team tier\naccount: added\ndone when: x\n\n"+
		"## 2 [ ] Fix the date stamp\npriority: low\nfrom: m-41\nwhy: day and month swapped\nfiles: site/stamp.sh\ndone when: x\n", 100)
	api := parse("s2", "# Plan: API\n\n## 1 [ ] Paginate\ndone when: x\n\n## 2 [ ] Rename the flag\npriority: low\ndone when: x\n\n"+
		"## 3 [x] Old idea\npriority: low\naccount: done after all\ndone when: x\n", 200)
	l := Listing(fakeListing{plans: []ListedPlan{site, api}})
	if len(l.Finished) != 1 || l.Finished[0].Session != "s1" || l.Finished[0].Total != 1 || l.Finished[0].Low != 1 {
		t.Fatalf("finished: %+v", l.Finished)
	}
	if len(l.Plans) != 1 || l.Plans[0].Total != 2 || l.Plans[0].Closed != 1 || l.Plans[0].Low != 1 {
		t.Fatalf("open: %+v", l.Plans)
	}
	if len(l.Low) != 2 || l.Low[0].Session != "s2" || l.Low[0].Step.ID != "2" || l.Low[1].Session != "s1" {
		t.Fatalf("low list: %+v", l.Low)
	}
	s := l.Low[1].Step
	if s.Priority != "low" || s.From != "m-41" || s.Why != "day and month swapped" || len(s.Files) != 1 {
		t.Fatalf("its context: %+v", s)
	}
}

// A plan's step that needs another plan's low-priority step raises it:
// Sync sends that plan's engine the control plan-raise and wakes it with
// "raised from low: …", once while the step is low, and nothing for a need
// on a step of normal priority. A step of the same plan raises it as the
// plan is kept, the writer told.
func TestXNeeds_ANeedRaisesALowStep(t *testing.T) {
	svc, x, h := xSetup(t)
	ctx := context.Background()
	if err := svc.Plan("20261217-150405", "").Edit(ctx, func(g *taskgraph.Graph) error {
		_, err := planfile.Add(g, "Fix the date stamp", "", nil, "true", "", "")
		planfile.SetMeta(g.Get("3"), planfile.MetaPriority, planfile.PriorityLow)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sum := svc.Verbs("20261217-160000", "", "needs")
	if _, err := sum.NeedsOn(ctx, "2", []string{"20261217-150405#1"}); err != nil {
		t.Fatal(err)
	}
	x.Sync("carl")
	if c, w := h.took(); len(c)+len(w) > 0 {
		t.Fatalf("a need on a normal step raises nothing: %v %v", c, w)
	}
	if _, err := sum.NeedsOn(ctx, "1", []string{"20261217-150405#3"}); err != nil {
		t.Fatal(err)
	}
	x.Sync("carl")
	x.Sync("carl") // sent once
	c, w := h.took()
	if len(c) != 1 || c[0] != "20261217-150405 raise 3 20261217-160000#1" {
		t.Fatalf("control: %v", c)
	}
	if len(w) != 1 || !strings.Contains(w[0], "20261217-150405 from 20261217-160000: [dun] 20261217-150405 step 3: raised from low") ||
		!strings.Contains(w[0], `raised from low: step 3 ("Fix the date stamp") is normal priority now, since step 1 of "Summary"`) {
		t.Fatalf("word: %v", w)
	}
	// The engine raises it (as dun's does): Sync is quiet after.
	if err := svc.Plan("20261217-150405", "").Edit(ctx, func(g *taskgraph.Graph) error {
		planfile.RaiseStep(g, "3")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	x.Sync("carl")
	if c, w := h.took(); len(c)+len(w) > 0 {
		t.Fatalf("raised: %v %v", c, w)
	}
	// Same plan: a new step needing a low one raises it as it is kept.
	a := svc.ApplyText(ctx, "20261217-160000", "20261217-160000", summaryPlan+"\n## 3 [ ] Polish\npriority: low\ndone when: `true`\n\n## 4 [ ] Ship\nneeds: 3\ndone when: `true`\n", false)
	if len(a.Problems) > 0 || len(a.Errors) != 1 || !strings.Contains(a.Errors[0].Msg, "raised from low: step 3") {
		t.Fatalf("%+v", a)
	}
	d, _ := svc.Store.Load(ctx, "20261217-160000")
	if planfile.IsLow(d.Graph.Get("3")) {
		t.Fatal("not raised")
	}
}
