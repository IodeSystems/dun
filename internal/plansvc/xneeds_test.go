package plansvc

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// xHost is a host of plans in a MapStore, as the gateway keeps
// them: its Plans (StorePlans), and the deliveries it was asked to make.
type xHost struct {
	store *MapStore
	mu    sync.Mutex
	ctls  []string // "<plan> <state> <step> <ref>"
	wakes []string // "<to> from <from>: <text>"
}

func (h *xHost) WriteCommands(plan string, cmds ...proto.Command) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range cmds {
		ctl := c.Payload.(*proto.ControlCmd)
		if ctl.ID == "plan-raise" {
			var r proto.PlanRaiseCtl
			_ = json.Unmarshal([]byte(ctl.Action), &r)
			h.ctls = append(h.ctls, plan+" raise "+r.Step+" "+r.By)
			continue
		}
		var x proto.PlanXNeedCtl
		_ = json.Unmarshal([]byte(ctl.Action), &x)
		h.ctls = append(h.ctls, plan+" "+x.State+" "+x.Step+" "+x.Ref)
	}
	return nil
}

func (h *xHost) Tell(_, to, from string, n Notice) error {
	text := n.Text()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.wakes = append(h.wakes, to+" from "+from+": "+text)
	return nil
}

func (h *xHost) took() (ctls, wakes []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ctls, wakes = h.ctls, h.wakes
	h.ctls, h.wakes = nil, nil
	return ctls, wakes
}

const parserPlan = "# Plan: Write the parser\n\n## 1 [ ] Lex\ndone when: it lexes\n\n## 2 [ ] Parse\nneeds: 1\ndone when: it parses\n"
const summaryPlan = "# Plan: Summary\n\n## 1 [ ] Gather\ndone when: it is gathered\n\n## 2 [ ] Sum it up\nneeds: 1\ndone when: it is summed up\n"

// xSetup is a Service over a MapStore with two plans, "20261217-150405"
// (Write the parser) and "20261217-160000" (Summary), linked by XNeeds.
func xSetup(t *testing.T) (*Service, *XNeeds, *xHost) {
	t.Helper()
	h := &xHost{store: &MapStore{}}
	x := &XNeeds{Plans: StorePlans{Store: h.store, IDs: h.store.IDs}, Writer: h, Waker: h}
	svc := &Service{Store: h.store, Refs: x.For("carl")}
	ctx := context.Background()
	for id, text := range map[string]string{"20261217-150405": parserPlan, "20261217-160000": summaryPlan} {
		if _, err := svc.Import(ctx, id, "", text, false); err != nil {
			t.Fatal(err)
		}
	}
	return svc, x, h
}

// A need on another plan's step, by its address (<session>#<step>; the
// old dun# prefix read and dropped): its state waiting, the step not ready while its
// sibling is. An unknown plan or step, the plan itself, a dropped step and
// a cycle through the plans are refused, each naming what is wrong.
func TestXNeeds_ResolveAndRefuse(t *testing.T) {
	svc, _, _ := xSetup(t)
	ctx := context.Background()
	v := svc.Verbs("20261217-160000", "", "needs")
	out, err := v.NeedsOn(ctx, "2", []string{"20261217-150405#2"})
	if err != nil || !strings.Contains(out, `20261217-150405#2 ("Write the parser" step 2, waiting)`) {
		t.Fatalf("%q %v", out, err)
	}
	if !strings.Contains(out, "Ready: 1.") {
		t.Fatalf("the sibling is ready, the step is not: %q", out)
	}
	show, _ := v.Show("2")
	if !strings.Contains(show, `20261217-150405#2 · "Write the parser" step 2: Parse · not done yet (waiting)`) {
		t.Fatalf("show: %s", show)
	}
	if _, err := v.NeedsOn(ctx, "1", []string{"dun#20261217-150405#1"}); err != nil {
		t.Fatalf("the old dun# prefix: %v", err)
	}
	if n := svc.Plan("20261217-160000", "").Stored().Get("1"); !slices.Equal(planfile.XNeeds(n), []string{"20261217-150405#1"}) {
		t.Fatalf("written as its address: %v", planfile.XNeeds(n))
	}
	for ref, want := range map[string]string{
		"nope#1":               `no plan "nope": a need names the plan's session id (plans: 20261217-150405 "Write the parser")`,
		"write-the-parser#1":   `no plan "write-the-parser"`, // a title's slug names no plan
		"150405#1":             `no plan "150405"`,           // nor an id's tail
		"20261217-150405#9":    `has no step 9 (its steps: 1, 2)`,
		"20261217-160000#1":    "is this plan",
		"ask:ya3":              "--on ask:ya3",
		"20261217-150405#1@hz": "no @host",
	} {
		if _, err := v.NeedsOn(ctx, "2", []string{ref}); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", ref, err)
		}
	}
	// A cycle: the parser's step 1 needing the summary's step 2, which
	// needs the parser's step 2, which needs its step 1.
	pv := svc.Verbs("20261217-150405", "", "needs")
	if _, err := pv.NeedsOn(ctx, "1", []string{"20261217-160000#2"}); err == nil || !strings.Contains(err.Error(), "a cycle through the plans: step 1 needs \"Summary\" step 2 needs") {
		t.Fatalf("cycle: %v", err)
	}
	if _, err := pv.SetStatus(ctx, StatusArgs{ID: "1", To: taskgraph.Dropped, Why: "not needed"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Plan("20261217-160000", "").Edit(ctx, func(g *taskgraph.Graph) error {
		_, err := planfile.Add(g, "x", "", []string{"20261217-150405#1"}, "true", "", "")
		return err
	}); err == nil ||
		!strings.Contains(err.Error(), "is dropped (not needed)") {
		t.Fatalf("dropped: %v", err)
	}
	// A host with no Refs refuses the need.
	bare := &Service{Store: &MapStore{}}
	if _, err := bare.Import(ctx, "p", "", summaryPlan, false); err != nil {
		t.Fatal(err)
	}
	if _, err := bare.Verbs("p", "", "needs").NeedsOn(ctx, "2", []string{"x#1"}); err == nil || !strings.Contains(err.Error(), "knows the other plans") {
		t.Fatalf("no refs: %v", err)
	}
}

// The other step's close is the wake: Sync tells the dependent plan (the
// control, then the word, with the account) once, and nothing while it
// waits. Dropped: lost, the step blocked for a decision. Reopened after
// met: the owner is told, its done step stays done. Its plan deleted
// without it: lost.
func TestXNeeds_SyncDeliversOnce(t *testing.T) {
	svc, x, h := xSetup(t)
	ctx := context.Background()
	sum := svc.Verbs("20261217-160000", "", "needs")
	if _, err := sum.NeedsOn(ctx, "2", []string{"20261217-150405#1"}); err != nil {
		t.Fatal(err)
	}
	if errs := x.Sync("carl"); len(errs) > 0 {
		t.Fatal(errs)
	}
	if c, w := h.took(); len(c)+len(w) > 0 {
		t.Fatalf("nothing moved, nothing said: %v %v", c, w)
	}
	parser := svc.Verbs("20261217-150405", "", "close")
	if _, err := parser.SetStatus(ctx, StatusArgs{ID: "1", To: taskgraph.Done, Why: "the lexer passes its tests"}); err != nil {
		t.Fatal(err)
	}
	x.Sync("carl")
	x.Sync("carl") // made once
	c, w := h.took()
	if len(c) != 1 || c[0] != "20261217-160000 met 2 20261217-150405#1" {
		t.Fatalf("control: %v", c)
	}
	if len(w) != 1 || !strings.Contains(w[0], "20261217-160000 from 20261217-150405: [dun] 20261217-160000 step 2: need met by \"Write the parser\" step 1 (Lex)\n\"Write the parser\" step 1 (Lex) is done, which your step 2 needs") ||
		!strings.Contains(w[0], "the lexer passes its tests") {
		t.Fatalf("word: %v", w)
	}
	// The engine records it (as dun's does, planfile.ApplyX): Sync is quiet.
	apply := func(plan, step, ref string, s planfile.XState) {
		t.Helper()
		if err := svc.Plan(plan, "").Edit(ctx, func(g *taskgraph.Graph) error {
			_, err := planfile.ApplyX(g, step, ref, s)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	apply("20261217-160000", "2", "20261217-150405#1", planfile.XState{Title: "Write the parser", StepTitle: "Lex", State: planfile.XMet, Why: "the lexer passes its tests"})
	x.Sync("carl")
	if c, w := h.took(); len(c)+len(w) > 0 {
		t.Fatalf("recorded, nothing to say: %v %v", c, w)
	}
	// Reopened after it was used: the owner is told.
	if _, err := parser.Reopen(ctx, "1", "the lexer drops comments"); err != nil {
		t.Fatal(err)
	}
	x.Sync("carl")
	c, w = h.took()
	if len(c) != 1 || !strings.HasPrefix(c[0], "20261217-160000 waiting 2") || len(w) != 1 || !strings.Contains(w[0], "was reopened after you used it") {
		t.Fatalf("reopened: %v %v", c, w)
	}
	apply("20261217-160000", "2", "20261217-150405#1", planfile.XState{Title: "Write the parser", StepTitle: "Lex", State: planfile.XWaiting, Why: "it was reopened (todo)"})
	// Dropped: lost.
	if _, err := parser.SetStatus(ctx, StatusArgs{ID: "1", To: taskgraph.Dropped, Why: "out of scope"}); err != nil {
		t.Fatal(err)
	}
	x.Sync("carl")
	c, w = h.took()
	if len(c) != 1 || !strings.HasPrefix(c[0], "20261217-160000 lost 2") || len(w) != 1 || !strings.Contains(w[0], "was dropped: out of scope") || !strings.Contains(w[0], "blocked for your decision") {
		t.Fatalf("lost: %v %v", c, w)
	}
}

// A plan gone: a need not met is lost; one met stays met. A restart's
// State keeps what was sent, so it is not sent twice.
func TestXNeeds_GoneAndRestart(t *testing.T) {
	dep := &taskgraph.Graph{Goal: "Dep", Nodes: []*taskgraph.Node{{ID: "1", Title: "Wait", Status: taskgraph.Todo, DoneWhen: "true"}}}
	planfile.SetXNeeds(dep.Nodes[0], []string{"a#1", "b#1"})
	planfile.SetXState(dep.Nodes[0], "a#1", planfile.XState{Title: "A", State: planfile.XWaiting})
	planfile.SetXState(dep.Nodes[0], "b#1", planfile.XState{Title: "B", State: planfile.XMet, Why: "did"})
	plans := fixedPlans{{ID: "dep", Graph: dep}}
	h := &xHost{}
	dir := t.TempDir()
	x := &XNeeds{Plans: plans, Writer: h, Waker: h, State: DirState(dir)}
	x.Sync("carl")
	c, w := h.took()
	if len(c) != 1 || c[0] != "dep lost 1 a#1" || len(w) != 1 || !strings.Contains(w[0], "is gone: its plan was deleted") {
		t.Fatalf("gone: %v %v", c, w)
	}
	again := &XNeeds{Plans: plans, Writer: h, Waker: h, State: DirState(dir)}
	again.Sync("carl")
	if c, w := h.took(); len(c)+len(w) > 0 {
		t.Fatalf("sent again after a restart: %v %v", c, w)
	}
}

type fixedPlans []PlanNow

func (f fixedPlans) PlansOf(string) []PlanNow { return f }

// A need names its plan by id alone: no name, slug or id tail.
func TestXNeeds_FindByIDOnly(t *testing.T) {
	plans := []PlanNow{
		{ID: "20261217-150405", Name: "dun:150405", Graph: &taskgraph.Graph{Goal: "Write the parser"}},
		{ID: "20261217-160000", Graph: &taskgraph.Graph{Goal: "Reply to Bo"}},
	}
	if p, err := find(plans, "", "20261217-150405"); err != nil || p.ID != "20261217-150405" {
		t.Fatalf("by id: %+v %v", p, err)
	}
	for _, h := range []string{"dun:150405", "150405", "Write the parser", "write-the-parser"} {
		if _, err := find(plans, "", h); err == nil {
			t.Fatalf("%s: found", h)
		}
	}
	if DelegatedRef("x") != "x#1" {
		t.Fatal(DelegatedRef("x"))
	}
	g := &taskgraph.Graph{Nodes: []*taskgraph.Node{{ID: "1", Status: taskgraph.Todo}}}
	planfile.SetXNeeds(g.Nodes[0], []string{"p#1"})
	planfile.SetXState(g.Nodes[0], "p#1", planfile.XState{Title: "Write the parser", State: planfile.XWaiting})
	if WaitingOn(g) != "Write the parser" {
		t.Fatal(WaitingOn(g))
	}
}

// refsFor, the Refs XNeeds gives a Service, resolves as Resolve
// does for its principal.
func TestXNeeds_RefsForResolves(t *testing.T) {
	plans := fixedPlans{{ID: "20261217-150405", Graph: &taskgraph.Graph{Goal: "Write the parser",
		Nodes: []*taskgraph.Node{{ID: "1", Title: "Lex", Status: taskgraph.Done, Account: "it lexes"}}}}}
	var r Refs = refsFor{&XNeeds{Plans: plans}, "carl"}
	g := &taskgraph.Graph{Goal: "Summary", Nodes: []*taskgraph.Node{{ID: "1", Title: "Sum", Status: taskgraph.Todo, DoneWhen: "x"}}}
	planfile.SetXNeeds(g.Nodes[0], []string{"20261217-150405#1"})
	if err := r.ResolveNeeds(context.Background(), "me", g); err != nil {
		t.Fatal(err)
	}
	if st, ok := planfile.XStateOf(g.Nodes[0], "20261217-150405#1"); !ok || st.State != planfile.XMet {
		t.Fatalf("%+v", g.Nodes[0].Meta)
	}
}
