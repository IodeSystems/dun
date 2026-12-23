package harness

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/testwait"
)

// refsLink is a PeerLink that resolves needs on other plans and starts
// owners, as dund does: plansvc.XNeeds over a fixed set of other plans
// (the task it spawns joins them).
type refsLink struct {
	ownerLink
	mu    sync.Mutex
	plans []plansvc.PlanNow
	calls int
}

func (l *refsLink) PlansOf(string) []plansvc.PlanNow {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.plans)
}

func (l *refsLink) ResolveRefs(_ context.Context, g *taskgraph.Graph) (*taskgraph.Graph, error) {
	l.mu.Lock()
	l.calls++
	l.mu.Unlock()
	b, _ := json.Marshal(g)
	var c taskgraph.Graph
	_ = json.Unmarshal(b, &c)
	x := &plansvc.XNeeds{Plans: l}
	if err := x.Resolve("carl", "me", &c); err != nil {
		return nil, err
	}
	return &c, nil
}

func (l *refsLink) SpawnOwner(ctx context.Context, req PlanSpawnRequest) (PlanSpawned, error) {
	got, err := l.ownerLink.SpawnOwner(ctx, req)
	g, _, _ := planfile.ParsePreamble(req.Text)
	l.mu.Lock()
	l.plans = append(l.plans, plansvc.PlanNow{ID: got.ID, Graph: planfile.Merge(nil, g)})
	l.mu.Unlock()
	return got, err
}

const xPlanOther = "# Plan: Write the parser\n\n## 1 [ ] Lex\ndone when: `true`\n\n## 2 [ ] Parse\ndone when: `true`\n"

func otherPlan(t *testing.T, done bool) plansvc.PlanNow {
	t.Helper()
	g, _, probs := planfile.ParsePreamble(xPlanOther)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	g = planfile.Merge(nil, g)
	if done {
		if err := planfile.SetStatus(g, "2", taskgraph.Done, "it parses"); err != nil {
			t.Fatal(err)
		}
	}
	return plansvc.PlanNow{ID: "20261217-150405", Name: "dun:150405", Graph: g}
}

const xOwnPlan = "# Plan: Summary\n\n## 1 [ ] Gather\nagent: main\ndone when: `true`\n\n## 2 [ ] Sum it up\ndone when: `true`\n"

// A needs: on <plan>#<step> written in the file: dund resolves it (the handle
// made the plan's id), the step is not ready while its sibling is, and
// auto-advance gives the parent the sibling. The control plan-xneed met
// makes it ready, its account a note in its body. Lost: blocked, not on
// the person.
func TestXNeeds_EngineWaitsAndWakes(t *testing.T) {
	parallel(t)
	link := &refsLink{plans: []plansvc.PlanNow{otherPlan(t, false)}}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true })
	tok := h.control.token
	if _, err := h.PlanImport(xOwnPlan, "", false); err != nil {
		t.Fatal(err)
	}
	resolved := func() bool { return len(planfile.Unresolved(h.currentPlan())) == 0 }
	if _, msg := planDo(t, h, "plan.needs", map[string]any{"id": "2", "on": []string{"write-the-parser#2"}}); msg != "" {
		t.Fatal(msg)
	}
	testwait.Until(t, "the need resolved", 0, resolved)
	if n := h.currentPlan().Get("2"); !slices.Equal(planfile.XNeeds(n), []string{"20261217-150405#2"}) {
		t.Fatalf("needs: %v", planfile.XNeeds(n))
	}
	if r := planfile.Ready(h.currentPlan()); !slices.Equal(r, []string{"1"}) {
		t.Fatalf("ready: %v", r)
	}
	// A need on a plan dund does not know is taken out once it says so.
	h.liftQueued("")
	if _, msg := planDo(t, h, "plan.needs", map[string]any{"id": "2", "on": []string{"nope#1"}}); msg != "" {
		t.Fatal(msg)
	}
	testwait.Until(t, "the unknown need taken out", 0, resolved)
	if n := h.currentPlan().Get("2"); !slices.Equal(planfile.XNeeds(n), []string{"20261217-150405#2"}) {
		t.Fatalf("needs after an unknown plan: %v", planfile.XNeeds(n))
	}
	var said string // the aside may follow the need's removal
	testwait.Until(t, "the unknown plan said", 0, func() bool {
		said += h.liftQueued("")
		return strings.Contains(said, `no plan "nope"`)
	})
	if _, msg := planDo(t, h, "plan.start", map[string]any{"id": "2"}); !strings.Contains(msg, "step 2 cannot start: needs 20261217-150405#2") {
		t.Fatalf("a start while it waits: %q", msg)
	}
	if b, _ := os.ReadFile(h.planPath()); !strings.Contains(string(b), "needs: 20261217-150405#2\n") {
		t.Fatalf("file:\n%s", b)
	}
	show, _ := ctlCall(t, h, tok, "plan.show", map[string]any{})
	if !strings.Contains(show, `needs: 20261217-150405#2 ("Write the parser" step 2: waiting)`) {
		t.Fatalf("show: %s", show)
	}
	// Waiting is not stopped short: no word to an originator.
	if !waitsOnPlans(h.currentPlan()) {
		t.Fatal("waits on plans")
	}

	out := h.PlanXNeedCmd(`{"step":"2","ref":"20261217-150405#2","title":"Write the parser","step_title":"Parse","state":"met","why":"go test ./parser passes"}`)
	if !strings.Contains(out, "is met") {
		t.Fatal(out)
	}
	if r := planfile.Ready(h.currentPlan()); !slices.Equal(r, []string{"1", "2"}) {
		t.Fatalf("ready: %v", r)
	}
	if d := h.currentPlan().Get("2").Details; !strings.Contains(d, `Note from step 20261217-150405#2 ("Write the parser", done): go test ./parser passes`) {
		t.Fatalf("note: %q", d)
	}
	if out := h.PlanXNeedCmd(`{"step":"2","ref":"20261217-150405#2","title":"Write the parser","step_title":"Parse","state":"met","why":"go test ./parser passes"}`); !strings.Contains(out, "already") {
		t.Fatalf("twice: %q", out)
	}
	h.PlanXNeedCmd(`{"step":"2","ref":"20261217-150405#2","title":"Write the parser","state":"lost","why":"was dropped: out of scope"}`)
	n := h.currentPlan().Get("2")
	if n.Status != taskgraph.Blocked || planfile.OnPerson(planfile.BlockedBy(n)) || !strings.Contains(n.Why, "was dropped: out of scope") {
		t.Fatalf("lost: %+v %v", n, n.Meta)
	}
	if out := h.PlanXNeedCmd(`{"step":"9","ref":"x#1","state":"met"}`); !strings.Contains(out, "no step 9") {
		t.Fatalf("no step: %q", out)
	}
}

// Without dund nothing knows the other plans: the need is refused.
func TestXNeeds_NoDundRefuses(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	if _, err := h.PlanImport(xOwnPlan, "", false); err != nil {
		t.Fatal(err)
	}
	if _, msg := planDo(t, h, "plan.needs", map[string]any{"id": "2", "on": []string{"parser#2"}}); !strings.Contains(msg, "knows the other plans") {
		t.Fatalf("%q", msg)
	}
	if _, err := h.PlanImport(strings.Replace(xOwnPlan, "## 2 [ ] Sum it up\n", "## 2 [ ] Sum it up\nneeds: parser#2\n", 1), "", true); err == nil {
		t.Fatal("an import with a need on another plan, and no dund")
	}
}

// A need written in the plan file, or imported (dund's plan-import of a
// spawned plan, on the command reader), is kept unresolved and resolved
// after, off the lock: the handle becomes the plan's id; a need on a step
// done already is met at once, its account a note. A bad one is taken
// out, with a word.
func TestXNeeds_FileEditResolvedAfter(t *testing.T) {
	parallel(t)
	link := &refsLink{plans: []plansvc.PlanNow{otherPlan(t, true)}}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true })
	text := strings.Replace(xOwnPlan, "## 2 [ ] Sum it up\n", "## 2 [ ] Sum it up\nneeds: 1, write-the-parser#2\n", 1)
	if _, err := h.PlanImport(text, "", false); err != nil {
		t.Fatal(err)
	}
	if !testwait.Within(10*time.Second, func() bool {
		st, ok := planfile.XStateOf(h.currentPlan().Get("2"), "20261217-150405#2")
		return ok && st.State == planfile.XMet
	}) {
		t.Fatalf("not resolved: %+v", h.currentPlan().Get("2").Meta)
	}
	if d := h.currentPlan().Get("2").Details; !strings.Contains(d, "it parses") {
		t.Fatalf("note: %q", d)
	}
	if !testwait.Within(10*time.Second, func() bool {
		b, _ := os.ReadFile(h.planPath())
		return strings.Contains(string(b), "needs: 1, 20261217-150405#2\n")
	}) {
		b, _ := os.ReadFile(h.planPath())
		t.Fatalf("file:\n%s", b)
	}
	b, _ := os.ReadFile(h.planPath())
	if err := h.planWrite(strings.Replace(string(b), "needs: 1, 20261217-150405#2", "needs: 1, 20261217-150405#2, nope#4", 1)); err != nil {
		t.Fatal(err)
	}
	if !testwait.Within(10*time.Second, func() bool {
		return !slices.Contains(planfile.XNeeds(h.currentPlan().Get("2")), "nope#4")
	}) {
		t.Fatalf("a bad need kept: %v", planfile.XNeeds(h.currentPlan().Get("2")))
	}
	if !testwait.Within(10*time.Second, func() bool {
		a, _ := kinds(h)
		return slices.ContainsFunc(a, func(s string) bool {
			return strings.Contains(s, "was taken out") && strings.Contains(s, `no plan "nope"`)
		})
	}) {
		a, _ := kinds(h)
		t.Fatalf("no word: %q", a)
	}
}

// A delegated step (delegate: spawn on step N): the owner is made, step
// N needs its root, and the delegate line names the owner. A step not
// there is refused before anything is spawned.
func TestXNeeds_DelegateStep(t *testing.T) {
	parallel(t)
	link := &refsLink{}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true })
	if _, err := h.PlanImport(xOwnPlan, "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := h.delegateStep("9"); err == nil || !strings.Contains(err.Error(), "no step 9") {
		t.Fatalf("no such step: %v", err)
	}
	if _, err := h.delegateSpawn(context.Background(), plansvc.DelegateOpts{Title: "Reply to Bo", For: "9"}); err == nil || !strings.Contains(err.Error(), "no step 9") {
		t.Fatalf("for a step not there: %v", err)
	}
	if spawns, _ := link.got(); len(spawns) != 0 {
		t.Fatal("a refused delegation spawned an owner")
	}
	out, err := h.delegateStep("2")
	if err != nil || !strings.Contains(out, "Spawned") || !strings.Contains(out, "Step 2 needs: 20261216-120000#1") {
		t.Fatalf("%q %v", out, err)
	}
	n := h.currentPlan().Get("2")
	if !slices.Equal(planfile.XNeeds(n), []string{"20261216-120000#1"}) || planfile.Delegate(n) != "20261216-120000" {
		t.Fatalf("needs %v, delegate %q", planfile.XNeeds(n), planfile.Delegate(n))
	}
	if r := planfile.Ready(h.currentPlan()); !slices.Equal(r, []string{"1"}) {
		t.Fatalf("ready: %v", r)
	}
}

// Auto-advance passes a step waiting on another plan over, and gives the
// parent its sibling; once the need is met, the step is the parent's next.
func TestXNeeds_AdvancePassesItOver(t *testing.T) {
	parallel(t)
	link := &refsLink{plans: []plansvc.PlanNow{otherPlan(t, false)}}
	h, _ := harness(t, func(c *Config) { c.Peers = link })
	text := "# Plan: Summary\n\n## 1 [ ] Sum it up\nneeds: write-the-parser#2\ndone when: `true`\n\n## 2 [ ] Gather\ndone when: `true`\n"
	if _, err := h.PlanImport(text, "", false); err != nil {
		t.Fatal(err)
	}
	if !testwait.Within(10*time.Second, func() bool {
		return len(planfile.Unresolved(h.currentPlan())) == 0 && h.currentPlan().Get("2").Status == taskgraph.Doing
	}) {
		t.Fatalf("the sibling is not the parent's: %s", planfile.Show(h.currentPlan()))
	}
	if h.currentPlan().Get("1").Status != taskgraph.Todo {
		t.Fatalf("the waiting step moved: %s", planfile.Show(h.currentPlan()))
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "2", "account": "gathered"}); msg != "" {
		t.Fatal(msg)
	}
	if h.currentPlan().Get("1").Status != taskgraph.Todo {
		t.Fatal("given while it waits")
	}
	h.PlanXNeedCmd(`{"step":"1","ref":"20261217-150405#2","title":"Write the parser","state":"met","why":"it parses"}`)
	if n := h.currentPlan().Get("1"); n.Status != taskgraph.Doing || n.Owner != parentOwner {
		t.Fatalf("not given once met: %s", planfile.Show(h.currentPlan()))
	}
}

// engineRefs, the engine's plansvc.Refs, asks dund's link and takes its
// answer into the plan: the handle made the id, its state, the note.
func TestXNeeds_EngineRefsAdopts(t *testing.T) {
	parallel(t)
	link := &refsLink{plans: []plansvc.PlanNow{otherPlan(t, true)}}
	var r plansvc.Refs = engineRefs{link}
	g := &taskgraph.Graph{Goal: "Summary", Nodes: []*taskgraph.Node{{ID: "1", Title: "Sum", Status: taskgraph.Todo, DoneWhen: "x"}}}
	planfile.SetXNeeds(g.Nodes[0], []string{"write-the-parser#2"})
	if err := r.ResolveNeeds(context.Background(), "", g); err != nil {
		t.Fatal(err)
	}
	if got := planfile.XNeeds(g.Nodes[0]); !slices.Equal(got, []string{"20261217-150405#2"}) || !strings.Contains(g.Nodes[0].Details, "it parses") {
		t.Fatalf("%v %q", got, g.Nodes[0].Details)
	}
}
