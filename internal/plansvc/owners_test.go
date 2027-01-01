package plansvc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// ── the queue ──────────────────────────────────────────────────────────

// fakeHost is a host's engines and feed in memory.
type fakeHost struct {
	mu      sync.Mutex
	owners  map[string]*OwnerNow
	started []string
	stopped map[string]string
	fail    map[string]bool
	// work: the owner has work queued (OwnerNow.Owed with no engine); its
	// start takes it. failed: its last start failed.
	work, failed map[string]bool
}

func newFakeHost() *fakeHost {
	return &fakeHost{owners: map[string]*OwnerNow{}, stopped: map[string]string{}, fail: map[string]bool{},
		work: map[string]bool{}, failed: map[string]bool{}}
}

func (f *fakeHost) OwnersNow() []OwnerNow {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []OwnerNow
	for id, o := range f.owners {
		c := *o
		c.Owed = f.work[id] && !o.Loaded && !o.Paused && !f.failed[id]
		out = append(out, c)
	}
	return out
}

func (f *fakeHost) StartOwner(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail[id] {
		f.failed[id] = true
		return errors.New("no engine")
	}
	f.work[id] = false
	f.started = append(f.started, id)
	f.owners[id].Loaded = true
	return nil
}

func (f *fakeHost) StopOwner(id, why string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped[id] = why
}

func (f *fakeHost) add(id, folder string, wt bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.owners[id] = &OwnerNow{ID: id, Folder: folder, Worktree: wt}
	f.work[id] = true
}

// give queues work for id again.
func (f *fakeHost) give(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.work[id] = true
}

func (f *fakeHost) set(id string, fn func(o *OwnerNow)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f.owners[id])
}

func (f *fakeHost) startedNow() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.started)
}

func (f *fakeHost) stoppedNow(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stopped[id]
}

func newQueue(f *fakeHost, running int) *Queue {
	return &Queue{Feed: f, Engines: f, Running: func() int { return running }, NoYieldWait: true}
}

// Admission: at most plans.running start, oldest first; one owner per
// folder, unless one of the two is in a worktree of its own.
func TestQueue_AdmitsOldestFirstUnderTheCapAndTheFolderLock(t *testing.T) {
	f := newFakeHost()
	q := newQueue(f, 2)
	for i, id := range []string{"a", "b", "c", "d"} {
		f.add(id, "/w"+string(rune('0'+i)), false)
	}
	f.add("e", "/w0", false) // a's folder
	f.add("g", "/w0", true)  // a's folder, in a worktree of its own
	q.Load([]string{"a", "b", "c", "d", "e", "g"})
	q.Kick()
	if !testwait.Eventually(t, func() bool { return len(f.startedNow()) == 2 }) {
		t.Fatalf("started %v", f.startedNow())
	}
	got := f.startedNow()
	slices.Sort(got)
	if !slices.Equal(got, []string{"a", "b"}) || !q.Queued("c") || q.Queued("a") {
		t.Fatalf("started %v; %s", got, q)
	}
	if n := q.WaitNote("c", "/w2"); !strings.Contains(n, "2 spawned sessions are running (plans.running 2)") {
		t.Fatalf("note: %q", n)
	}

	// Room for more: c and d start; e waits on a's folder, g does not.
	q.Running = func() int { return 6 }
	q.Kick()
	if !testwait.Eventually(t, func() bool { return len(f.startedNow()) == 5 }) {
		t.Fatalf("started %v; %s", f.startedNow(), q)
	}
	if !q.Queued("e") || q.Queued("g") || !strings.Contains(q.WaitNote("e", "/w0"), "another plan owner works in /w0") {
		t.Fatalf("%s", q)
	}

	// a's engine exits: e takes the folder.
	f.set("a", func(o *OwnerNow) { o.Loaded = false })
	q.Held("a", false)
	q.Kick()
	if !testwait.Eventually(t, func() bool { return slices.Contains(f.startedNow(), "e") }) {
		t.Fatalf("e did not start: %s", q)
	}
}

// A start that fails gives the slot back, not the owner's place: the
// next kick retries it before a waiter stamped after it. Dropping its
// stamp re-stamped it behind every later waiter, so the oldest owner
// starved behind the whole queue (the SixteenOwners flake's cascade).
func TestQueue_FailedStartKeepsItsPlace(t *testing.T) {
	f := newFakeHost()
	q := newQueue(f, 1)
	f.add("a", "/a", false)
	f.add("b", "/b", false)
	f.add("c", "/c", false)
	q.Load([]string{"a", "b", "c"})
	f.mu.Lock()
	f.fail["a"] = true
	f.mu.Unlock()
	q.Kick()
	if !testwait.Eventually(t, func() bool { return !q.Holds("a") }) {
		t.Fatalf("a's failed start kept its slot: %s", q)
	}
	// a's start is fixed; the next kick must retry a, not start b.
	f.mu.Lock()
	f.fail["a"] = false
	f.failed["a"] = false
	f.mu.Unlock()
	q.Kick()
	if !testwait.Eventually(t, func() bool { return len(f.startedNow()) == 1 }) {
		t.Fatalf("nobody retried: %s", q)
	}
	if got := f.startedNow(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("started %v, want [a]: the failed start lost its place", got)
	}
}

// A held owner that gives its slot back (Held false: its engine went,
// a yield) keeps its place: the next kick retries it before a waiter
// stamped after it, not behind it. Dropping its stamp re-stamped it
// at the back of the queue.
func TestQueue_HeldFalseKeepsItsPlace(t *testing.T) {
	f := newFakeHost()
	q := newQueue(f, 1)
	f.add("a", "/a", false)
	f.add("b", "/b", false)
	f.add("c", "/c", false)
	q.Load([]string{"a", "b", "c"})
	q.Kick()
	if !testwait.Eventually(t, func() bool { return len(f.startedNow()) == 1 }) {
		t.Fatalf("a did not start: %s", q)
	}
	// a's engine goes with work still owed; b and c wait, stamped later.
	f.set("a", func(o *OwnerNow) { o.Loaded = false })
	f.give("a")
	q.Held("a", false)
	q.Kick()
	if !testwait.Eventually(t, func() bool { return len(f.startedNow()) == 2 }) {
		t.Fatalf("nobody retried: %s; started %v", q, f.startedNow())
	}
	if got := f.startedNow(); !slices.Equal(got, []string{"a", "a"}) {
		t.Fatalf("started %v, want [a a]: the slot's loss lost a's place", got)
	}
}

// Waiters first stamped by decide (no Wait, no Load) get distinct
// stamps, so the order survives the next kick: one shared `now` fell
// back to the id, and ids sort out of spawn order ("-10" < "-2").
func TestQueue_DecideStampsUnstampedWaitersDistinctly(t *testing.T) {
	f := newFakeHost()
	q := newQueue(f, 1)
	for _, id := range []string{"s-2", "s-3", "s-10"} {
		f.add(id, "/"+id, false)
	}
	q.Kick() // stamps all three, admits one
	if !testwait.Eventually(t, func() bool { return len(f.startedNow()) == 1 }) {
		t.Fatalf("nothing started: %s", q)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	seen := map[time.Time]string{}
	for id, at := range q.wait {
		if prev, dup := seen[at]; dup {
			t.Fatalf("waiters %s and %s share stamp %v", prev, id, at)
		}
		seen[at] = id
	}
	if len(q.wait) != 2 {
		t.Fatalf("waiters %v, want the two unadmitted ones: %s", q.wait, q)
	}
}

// The yield rule: an idle owner gives its slot back at once when another
// waits; with nobody waiting it keeps it, unless it is paused.
func TestQueue_YieldRule(t *testing.T) {
	f := newFakeHost()
	q := newQueue(f, 1)
	f.add("a", "/a", false)
	f.add("b", "/b", false)
	f.mu.Lock()
	f.work["b"] = false // no work yet: it waits for nothing
	f.mu.Unlock()
	q.Load([]string{"a"})
	q.Kick()
	if !testwait.Eventually(t, func() bool { return len(f.startedNow()) == 1 }) {
		t.Fatal("a did not start")
	}
	// a idle, nobody waits: it keeps its slot.
	f.set("a", func(o *OwnerNow) { o.Idle = true })
	q.Kick()
	if f.stoppedNow("a") != "" {
		t.Fatal("a yielded with nobody waiting")
	}
	// b waits: a yields.
	f.give("b")
	q.Kick()
	if !testwait.Eventually(t, func() bool { return f.stoppedNow("a") == YieldQueued }) {
		t.Fatalf("a did not yield: %q", f.stoppedNow("a"))
	}

	// Paused: it yields with nobody waiting.
	g := newFakeHost()
	p := newQueue(g, 3)
	g.add("c", "/c", false)
	p.Load([]string{"c"})
	p.Kick()
	if !testwait.Eventually(t, func() bool { return len(g.startedNow()) == 1 }) {
		t.Fatal("c did not start")
	}
	g.set("c", func(o *OwnerNow) { o.Idle, o.Paused = true, true })
	p.Kick()
	if !testwait.Eventually(t, func() bool { return g.stoppedNow("c") == YieldPaused }) {
		t.Fatalf("paused c did not yield: %q", g.stoppedNow("c"))
	}

	// Idle not long enough: it keeps its slot for now, and the queue
	// looks again then.
	h := newFakeHost()
	r := &Queue{Feed: h, Engines: h, Running: func() int { return 1 }, YieldIdle: time.Hour}
	h.add("d", "/d", false)
	h.add("e", "/e", false)
	r.Load([]string{"d"})
	r.Kick()
	if !testwait.Eventually(t, func() bool { return len(h.startedNow()) == 1 }) {
		t.Fatal("d did not start")
	}
	h.set("d", func(o *OwnerNow) { o.Idle, o.IdleFor = true, time.Minute })
	r.Wait("e")
	r.mu.Lock()
	eo := *h.owners["e"]
	eo.Owed = true
	dec := r.decide(map[string]*OwnerNow{"d": h.owners["d"], "e": &eo}, false)
	r.mu.Unlock()
	if len(dec.Yield) != 0 || dec.Later != time.Hour-time.Minute {
		t.Fatalf("decision: %+v", dec)
	}
}

// A paused owner is not owed a start (it waits for the pause, not a
// slot), and starts once it lifts; one that does not start gives its slot
// back and is not tried again until it has new work.
func TestQueue_PausedWaitsAndAFailedStartFrees(t *testing.T) {
	f := newFakeHost()
	q := newQueue(f, 1)
	f.add("a", "/a", false)
	f.add("b", "/b", false)
	f.set("a", func(o *OwnerNow) { o.Paused = true })
	f.fail["b"] = true
	q.Load([]string{"a", "b"})
	q.Kick()
	if !testwait.Eventually(t, func() bool {
		q.mu.Lock()
		defer q.mu.Unlock()
		return len(q.held) == 0
	}) {
		t.Fatalf("%s", q)
	}
	if q.Queued("a") || !q.Queued("b") || len(f.startedNow()) != 0 {
		t.Fatalf("%s; started %v", q, f.startedNow())
	}
	// a's wait begins at the unpause, b's at Load. Oldest waiting
	// first: b is retried before a (its failed start kept its stamp),
	// so a still does not start while b holds the one slot.
	f.set("a", func(o *OwnerNow) { o.Paused = false })
	delete(f.fail, "b")
	f.mu.Lock()
	f.failed["b"] = false
	f.mu.Unlock()
	q.Kick()
	if !testwait.Eventually(t, func() bool { return slices.Contains(f.startedNow(), "b") }) {
		t.Fatalf("b did not start first once its failure lifted: %s", q)
	}
	if slices.Contains(f.startedNow(), "a") {
		t.Fatalf("a started ahead of the older waiter b: %s; started %v", q, f.startedNow())
	}
}

// The idle rule, and what the events say of the work.
func TestActivity_IdleRule(t *testing.T) {
	var a Activity
	if !a.Idle(IdleInputs{}) {
		t.Fatal("nothing at all: idle")
	}
	a.Wrote(true)
	if a.Idle(IdleInputs{}) {
		t.Fatal("a message unread: not idle")
	}
	a.Work(true)
	a.Work(false)
	if !a.Idle(IdleInputs{}) {
		t.Fatal("a turn read it: idle")
	}
	a.Until(true, false)
	if a.Idle(IdleInputs{}) || !a.Idle(IdleInputs{Paused: true}) {
		t.Fatal("a run under way: idle only when paused")
	}
	for _, in := range []IdleInputs{{Occupied: true}, {Flushing: true}, {Tripping: true}, {Queued: 1}} {
		if (Activity{}).Idle(in) {
			t.Fatalf("%+v: not idle", in)
		}
	}
	a.Reset()
	if a != (Activity{}) {
		t.Fatalf("reset: %+v", a)
	}
}

// ── the budget ─────────────────────────────────────────────────────────

func usd(v float64) *proto.Spend {
	return &proto.Spend{Session: &v, Currency: "USD", Calls: 2, CostedCalls: 2}
}

// The trip only on reported cost; spend unknown otherwise; the three
// options and what each does.
func TestBudget_TripAskAndAnswers(t *testing.T) {
	b := NewBudget(1)
	if b.Note(&proto.Spend{Calls: 3}) || !b.SpendUnknown {
		t.Fatalf("no cost reported: %+v", b)
	}
	if b.Note(usd(0.5)) || b.SpendUnknown || b.Paused != "" {
		t.Fatalf("under: %+v", b)
	}
	if !b.Note(usd(1.5)) || b.Paused != PausedBudget || b.Note(usd(1.5)) {
		t.Fatalf("at the budget: one trip: %+v", b)
	}
	ask := b.Ask("s1", "ship it", time.Now())
	if !ask.Budget || ask.Step != proto.BudgetStep || len(ask.Options) != 3 || ask.Options[0].Label != "Add $1" ||
		ask.Options[1].Label != BudgetStop || ask.Options[2].Label != BudgetOnce || !strings.Contains(ask.Question, "spent $1.50 of its $1 budget") {
		t.Fatalf("ask: %+v", ask)
	}
	if err := b.CheckChoice("more"); err == nil {
		t.Fatal("not a choice")
	}
	add := b
	out, err := add.Answer("Add $1")
	if err != nil || out.Stop || add.Limit != 2 || add.Paused != "" || !strings.Contains(out.Message, "the budget is $2 now") {
		t.Fatalf("add: %+v %v %+v", out, err, add)
	}
	once := b
	out, _ = once.Answer(BudgetOnce)
	if out.Stop || !once.Once || once.Paused != "" || once.Note(usd(3)) {
		t.Fatalf("once: %+v %+v", out, once)
	}
	once.Released()
	if !once.Note(usd(3)) {
		t.Fatal("once ends as it gives its slot back: the next spend trips it")
	}
	stop := b
	out, _ = stop.Answer(BudgetStop)
	if !out.Stop || stop.Paused != PausedStopped || !strings.Contains(out.StopWord, "stopped by the person at its budget ($1.50 of $1 spent)") {
		t.Fatalf("stop: %+v %+v", out, stop)
	}
	if nb := NewBudget(0); nb.Note(usd(100)) {
		t.Fatal("no budget: no trip")
	}
}

func TestParseBudget(t *testing.T) {
	for in, want := range map[string]float64{"$2": 2, "2.50": 2.5, "0": 0, "none": 0, "off": 0} {
		if v, err := ParseBudget(in); err != nil || v == nil || *v != want {
			t.Fatalf("ParseBudget(%q): %v %v", in, v, err)
		}
	}
	if v, err := ParseBudget(""); v != nil || err != nil {
		t.Fatalf("empty: %v %v", v, err)
	}
	for _, bad := range []string{"-1", "lots", "NaN", "Inf"} {
		if _, err := ParseBudget(bad); err == nil {
			t.Fatalf("%q", bad)
		}
	}
	if Money(2) != "2" || Money(0.425) != "0.42" && Money(0.425) != "0.43" {
		t.Fatalf("money: %s %s", Money(2), Money(0.425))
	}
}

// ── the asks ───────────────────────────────────────────────────────────

func TestAsks_StoreOutlivesARestart(t *testing.T) {
	dir := t.TempDir()
	a := OpenAsks(DirState(dir), dir)
	k := a.Put("alice", proto.StepAsk{Session: "s1", Step: "2", Kind: proto.AskClarify, Question: "why?"})
	if k.ID != "pa1" {
		t.Fatalf("id %q", k.ID)
	}
	again := a.Put("alice", proto.StepAsk{Session: "s1", Step: "2", Kind: proto.AskClarify, Question: "why now?"})
	if len(a.All()) != 1 || again.ID != "pa2" {
		t.Fatalf("one ask a step: %+v", a.All())
	}
	a.PrincipalOf = func(string) string { return "bob" }
	id, err := a.KeepAsk(context.Background(), "s9", Ask{Step: "1", Kind: proto.AskClarify, Question: "q"})
	if err != nil || id != "pa3" {
		t.Fatalf("keep: %q %v", id, err)
	}
	b := OpenAsks(DirState(dir), dir)
	if r, ok := b.Get("bob", "pa3"); !ok || r.Session != "s9" || r.At == "" {
		t.Fatalf("after a restart: %+v %v", r, ok)
	}
	if _, ok := b.Get("alice", "pa3"); ok {
		t.Fatal("another principal's ask")
	}
	r, ok := b.Take("alice", "pa2")
	if !ok {
		t.Fatal("take")
	}
	b.Restore(r)
	if _, ok := b.Get("alice", "pa2"); !ok {
		t.Fatal("restored")
	}
	b.DropSession("s1")
	if _, ok := b.Get("alice", "pa2"); ok || len(b.All()) != 1 {
		t.Fatalf("dropped: %+v", b.All())
	}

	// An index that does not read is kept aside, and the store starts empty.
	if err := os.WriteFile(filepath.Join(dir, AsksState), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := OpenAsks(DirState(dir), dir); len(c.All()) != 0 {
		t.Fatal("a bad index")
	}
	if _, err := os.Stat(filepath.Join(dir, AsksState+".bad")); err != nil {
		t.Fatal(err)
	}
}

func TestStillOpen(t *testing.T) {
	g := &taskgraph.Graph{Nodes: []*taskgraph.Node{{ID: "1", Status: taskgraph.Blocked}, {ID: "2", Status: taskgraph.Todo}}}
	decided := &taskgraph.Graph{Nodes: []*taskgraph.Node{
		{ID: "1", Status: taskgraph.Todo, DoneWhen: planfile.AskStepDoneWhen},
		{ID: "2", Status: taskgraph.Done, DoneWhen: planfile.AskStepDoneWhen},
	}}
	step := func(s string) Rec { return Rec{StepAsk: proto.StepAsk{Step: s}} }
	budget := Rec{StepAsk: proto.StepAsk{Step: proto.BudgetStep, Budget: true}}
	for _, c := range []struct {
		r    Rec
		v    PlanView
		want bool
	}{
		{step("1"), PlanView{}, false},
		{step("1"), PlanView{Known: true}, true}, // another principal's
		{step("1"), PlanView{Known: true, Mine: true, Graph: g}, true},
		{step("2"), PlanView{Known: true, Mine: true, Graph: g}, false},
		{step("1"), PlanView{Known: true, Mine: true}, false},
		{budget, PlanView{Known: true, Mine: true, Paused: PausedBudget}, true},
		{budget, PlanView{Known: true, Mine: true}, false},
		{step("1"), PlanView{Known: true, Mine: true, Graph: decided}, true},  // ask-root: [ ] until answered
		{step("2"), PlanView{Known: true, Mine: true, Graph: decided}, false}, // ask-root closed
	} {
		if got := StillOpen(c.r, c.v); got != c.want {
			t.Fatalf("%+v %+v: %v", c.r, c.v, got)
		}
	}
}

// An agent that closes the person's question itself ([x] with account:,
// i_1mamp6na61p9ep3thss6mc) is not refused, and the decision is not lost:
// the ask leaves the open ones and is kept closed, decided for the person,
// its account the decision, across a restart. A question the person
// answered, a step dropped and a proposal are not "decided".
func TestAsks_PruneKeepsAQuestionItsAgentClosedAsDecided(t *testing.T) {
	dir := t.TempDir()
	a := OpenAsks(DirState(dir), dir)
	q := a.Put("alice", proto.StepAsk{Session: "s1", Step: "2", Kind: proto.AskChoose, Question: "cards or a list?",
		Options: []proto.StepAskOption{{Label: "cards"}, {Label: "a list"}}})
	answered := a.Put("alice", proto.StepAsk{Session: "s1", Step: "3", Kind: proto.AskClarify, Question: "which port?"})
	dropped := a.Put("alice", proto.StepAsk{Session: "s1", Step: "4", Kind: proto.AskClarify, Question: "which name?"})
	prop := a.Put("alice", proto.StepAsk{Session: "s1", Step: "5", Kind: proto.AskApprove, Question: "post it",
		Artifacts: []proto.Artifact{{Name: "note", Text: "hi"}}, Use: "post it"})
	g := taskgraph.Graph{Nodes: []*taskgraph.Node{
		{ID: "2", Status: taskgraph.Done, Account: "cards on wide screens, a list on narrow ones"},
		{ID: "3", Status: taskgraph.Done, Account: "8080", Details: planfile.AnswerPrefix + "(asked \"which port?\"): you answered: 8080."},
		{ID: "4", Status: taskgraph.Dropped},
		{ID: "5", Status: taskgraph.Done, Account: "posted"},
	}}
	view := func(Rec) PlanView { return PlanView{Known: true, Mine: true, Graph: &g} }
	if !a.Prune(view) || len(a.All()) != 0 {
		t.Fatalf("every step moved on, so no ask waits: %+v", a.All())
	}
	byID := map[string]Rec{}
	for _, r := range OpenAsks(DirState(dir), dir).Closed() {
		byID[r.ID] = r
	}
	if r := byID[q.ID]; r.Status != proto.AskDecided || r.Account != "cards on wide screens, a list on narrow ones" || r.Question != "cards or a list?" {
		t.Fatalf("the question its agent closed is decided for the person, with the account: %+v", r)
	}
	if r := byID[answered.ID]; r.Status != proto.AskAnswered || r.Answer == nil || !strings.Contains(r.Answer.Words, "you answered: 8080") {
		t.Fatalf("the question the person answered is kept answered, with the step's words: %+v", r)
	}
	if r := byID[dropped.ID]; r.Status != proto.ProposalDropped {
		t.Fatalf("the question whose step was dropped is kept dropped: %+v", r)
	}
	if r := byID[prop.ID]; r.Status == proto.AskDecided {
		t.Fatalf("a proposal's approval is the person's alone, never decided by its agent: %+v", r)
	}
	if a.Prune(view) {
		t.Fatal("nothing more to prune")
	}
}

// writerFunc is a Writer.
type writerFunc func(string, ...proto.Command) error

func (f writerFunc) WriteCommands(s string, c ...proto.Command) error { return f(s, c...) }

// The answer: the control and the message, through the Writer; kept when
// they do not go; the version answered copied.
func TestAsks_Answer(t *testing.T) {
	dir := t.TempDir()
	a := OpenAsks(DirState(dir), dir)
	doc := filepath.Join(dir, "draft.md")
	if err := os.WriteFile(doc, []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	k := a.Put("alice", proto.StepAsk{Session: "s1", Step: "3", Kind: proto.AskApprove, Question: "ok?", Doc: doc, DocText: "v1", Subject: &proto.AskSubject{Item: "ya3", Folder: "/w"}})
	r, _ := a.Get("alice", k.ID)
	yes := true
	fail := writerFunc(func(string, ...proto.Command) error { return errors.New("gone") })
	if _, err := a.Answer("alice", r, proto.PlanAnswer{ID: k.ID, Approve: &yes}, AnswerTo{Writer: fail}); err == nil || !strings.Contains(err.Error(), "kept, answer again") {
		t.Fatalf("not delivered: %v", err)
	}
	if _, ok := a.Get("alice", k.ID); !ok {
		t.Fatal("kept")
	}
	if st := a.Status("s1", k.ID, nil); st.Status != proto.ProposalUnknown {
		t.Fatalf("a decision kept for an answer that did not go: %+v", st)
	}
	var sent []proto.Command
	var during proto.ProposalStatus // dund's record as the engine reads it when the control arrives
	planDir := filepath.Join(dir, "s1.plan")
	if err := os.WriteFile(doc, []byte("v2, edited after the ask"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := a.Answer("alice", r, proto.PlanAnswer{ID: k.ID, Approve: &yes}, AnswerTo{
		Writer: writerFunc(func(s string, c ...proto.Command) error {
			sent, during = append(sent, c...), a.Status("s1", k.ID, nil)
			return nil
		}),
		PlanDir: func(string) string { return planDir },
	})
	if err != nil || !strings.HasPrefix(got.Sent, "step 3: you approved draft.md (the version answered: ") || !strings.Contains(got.Sent, " "+DocHash("v1")+")") {
		t.Fatalf("answered: %+v %v", got, err)
	}
	if len(sent) != 2 {
		t.Fatalf("sent %d", len(sent))
	}
	ctl := sent[0].Payload.(*proto.ControlCmd)
	var pa proto.PlanAnswerCtl
	if ctl.ID != "plan-answer" || json.Unmarshal([]byte(ctl.Action), &pa) != nil || pa.Step != "3" || !strings.Contains(pa.Line, "): you approved draft.md") {
		t.Fatalf("control: %+v", ctl)
	}
	// The decision is kept before the control goes: its step, the hash of
	// the text shown and the ask's subject, what an engine checks its copy
	// against; the subject is decided (its item's steps stay).
	if during.Status != proto.ProposalApproved || during.Step != "3" || during.Hash != DocHash("v1") || during.Subject == nil || *during.Subject != (proto.AskSubject{Item: "ya3", Folder: "/w"}) {
		t.Fatalf("dund's record as the control went: %+v", during)
	}
	if !a.Decided("ya3") || a.Decided("ya4") {
		t.Fatal("Decided is the decision's subject")
	}
	if u := sent[1].Payload.(*proto.User); !strings.Contains(u.Content, "[dun] step 3 ") || !strings.Contains(u.Content, "The text as the person saw it:\n\nv1") {
		t.Fatalf("message: %q", u.Content)
	}
	if _, ok := a.Get("alice", k.ID); ok {
		t.Fatal("gone once answered")
	}
	if b, err := os.ReadFile(filepath.Join(planDir, "answers", k.ID+"-r0-draft.md")); err != nil || string(b) != "v1" {
		t.Fatalf("the version answered is the one shown: %q %v", b, err) // not the file as it is now
	}
	// A second answer, from another surface, finds it gone.
	if _, err := a.Answer("alice", r, proto.PlanAnswer{ID: k.ID, Approve: &yes}, AnswerTo{Writer: fail}); !errors.Is(err, ErrNoAsk) {
		t.Fatalf("answered twice: %v", err)
	}
}

// An answered ask is kept closed with its answer (docs/asks.md "Closed
// asks"): as it was shown, who answered, the words, the pick; across a
// restart, with no cut by age; its outcome is its step now; it goes with
// its session.
func TestAsks_AnsweredKeptClosed(t *testing.T) {
	dir := t.TempDir()
	a := OpenAsks(DirState(dir), dir)
	k := a.Put("alice", proto.StepAsk{Session: "s1", Step: "18", Kind: proto.AskChoose, Question: "push the branch?",
		Options: []proto.StepAskOption{{Label: "push"}, {Label: "wait"}}, At: "2026-01-01T00:00:00Z"})
	r, _ := a.Get("alice", k.ID)
	ok := writerFunc(func(string, ...proto.Command) error { return nil })
	got, err := a.Answer("alice", r, proto.PlanAnswer{ID: k.ID, Choice: "push", Note: "after CI"}, AnswerTo{Writer: ok})
	if err != nil {
		t.Fatal(err)
	}
	cl := OpenAsks(DirState(dir), dir).Closed()
	if len(cl) != 1 {
		t.Fatalf("closed: %+v", cl)
	}
	c := cl[0]
	if c.ID != k.ID || c.Status != proto.AskAnswered || c.Question != "push the branch?" || len(c.Options) != 2 || c.Answer == nil ||
		c.Answer.Words != got.Sent || c.Answer.Choice != "push" || c.Answer.Note != "after CI" || c.Answer.By != "" || c.Answer.At == "" || c.Answer.Rejected {
		t.Fatalf("the record: %+v %+v", c, c.Answer)
	}
	g := taskgraph.Graph{Nodes: []*taskgraph.Node{{ID: "18", Status: taskgraph.Dropped, Account: "push failed: rejected, non-fast-forward"}}}
	if o := Outcome(c.StepAsk, &g); o == nil || o.Status != "dropped" || o.Account != "push failed: rejected, non-fast-forward" {
		t.Fatalf("outcome: %+v", o)
	}
	if o := Outcome(c.StepAsk, nil); o != nil {
		t.Fatalf("no plan, no outcome: %+v", o)
	}
	a.DropSession("s1")
	if cl := a.Closed(); len(cl) != 0 {
		t.Fatalf("a deleted session's closed asks go with it: %+v", cl)
	}
}

func TestAnswerWords(t *testing.T) {
	ans := proto.StepAsk{Kind: proto.AskChoose, Options: []proto.StepAskOption{{Label: "A"}, {Label: "B"}}}
	if w, err := AnswerWords(ans, proto.PlanAnswer{Choice: "B", Note: "fine"}); err != nil || w != `you chose "B", and wrote: fine` {
		t.Fatalf("%q %v", w, err)
	}
	if _, err := AnswerWords(ans, proto.PlanAnswer{Choice: "C"}); err == nil {
		t.Fatal("not an option")
	}
	// Reject replaces "changes", on every kind: a reason is optional.
	no := false
	if w, err := AnswerWords(proto.StepAsk{Kind: proto.AskApprove, Doc: "d.md"}, proto.PlanAnswer{Approve: &no}); err != nil || w != "you rejected d.md, with no reason" {
		t.Fatalf("reject, no reason: %q %v", w, err)
	}
	if w, _ := AnswerWords(ans, proto.PlanAnswer{Reject: true, Note: "neither"}); w != "you rejected it: neither" {
		t.Fatalf("reject with a reason: %q", w)
	}
	// A choose of images is picked by index; of options, by label.
	p := 1
	imgs := proto.StepAsk{Kind: proto.AskChoose, Picks: []string{"/a.png", "/b.png"}}
	if w, _ := AnswerWords(imgs, proto.PlanAnswer{Pick: &p}); w != "you chose image 2 of 2, b.png" {
		t.Fatalf("%q", w)
	}
	if _, err := AnswerWords(imgs, proto.PlanAnswer{Choice: "A"}); err == nil {
		t.Fatal("images are picked, not named")
	}
	// No step: the message alone, no plan-answer control to record it on.
	cmds := AnswerCommands(Rec{StepAsk: imgs}, "w", "", proto.PlanAnswer{Pick: &p})
	if len(cmds) != 1 {
		t.Fatalf("a step-less answer sent %d commands, want the message alone", len(cmds))
	}
	if m := cmds[0].Payload.(*proto.User).Content; !strings.Contains(m, "use the version given") {
		t.Fatalf("an image's: %s", m)
	}
	if m := AnswerCommands(Rec{StepAsk: ans}, "w", "", proto.PlanAnswer{Choice: "A"})[0].Payload.(*proto.User).Content; !strings.HasSuffix(m, "carry on with it.") {
		t.Fatalf("an option's: %s", m)
	}
	// A rejected step-less pick is not told to use the version given,
	// and a step-less clarify passed on is told to ask the person named.
	if m := AnswerCommands(Rec{StepAsk: imgs}, "you rejected it", "", proto.PlanAnswer{Reject: true})[0].Payload.(*proto.User).Content; strings.Contains(m, "use the version given") {
		t.Fatalf("a rejected pick's: %s", m)
	}
	cl := proto.StepAsk{Kind: proto.AskClarify, Question: "Which archive?", Options: []proto.StepAskOption{{Label: "delete"}}}
	if m := AnswerCommands(Rec{StepAsk: cl}, "you want Dana asked", "", proto.PlanAnswer{Ask: "Dana"})[0].Payload.(*proto.User).Content; !strings.Contains(m, "passed to Dana") || !strings.Contains(m, "ask Dana the question") {
		t.Fatalf("a passed-on clarify's: %s", m)
	}
	// A clarify with no readings is a plain question: the person's words.
	plain := proto.StepAsk{Kind: proto.AskClarify}
	if w, err := AnswerWords(plain, proto.PlanAnswer{Note: "Tuesday"}); err != nil || w != "you answered: Tuesday" {
		t.Fatalf("%q %v", w, err)
	}
	if _, err := AnswerWords(plain, proto.PlanAnswer{}); err == nil {
		t.Fatal("no words")
	}
}

// An ask kept before the three kinds (answer, text; a fork's fields) still
// loads, reads as its kind now, and answers as it did.
func TestAsks_OldKindsMigrate(t *testing.T) {
	dir := t.TempDir()
	old := `{"next": 2, "asks": [
	  {"owner": "alice", "rev_hash": "abc", "id": "pa1", "session": "s1", "step": "1", "kind": "answer", "question": "Which?",
	   "options": [{"label": "A"}, {"label": "B"}], "recommend": "B", "fork": "f9", "work": "/x/asks/pa1", "rev": 2},
	  {"owner": "alice", "id": "pa2", "session": "s1", "step": "2", "kind": "text", "question": "Why?"}
	]}`
	if err := os.WriteFile(filepath.Join(dir, AsksState), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	a := OpenAsks(DirState(dir), dir)
	r1, ok1 := a.Get("alice", "pa1")
	r2, ok2 := a.Get("alice", "pa2")
	if !ok1 || !ok2 || r1.Kind != proto.AskChoose || r2.Kind != proto.AskClarify {
		t.Fatalf("kinds: %+v %+v", r1, r2)
	}
	var sent []proto.Command
	to := AnswerTo{Writer: writerFunc(func(_ string, c ...proto.Command) error { sent = append(sent, c...); return nil })}
	if got, err := a.Answer("alice", r1, proto.PlanAnswer{ID: "pa1", Choice: "B"}, to); err != nil || got.Sent != `step 1: you chose "B"` {
		t.Fatalf("the old answer ask: %+v %v", got, err)
	}
	if got, err := a.Answer("alice", r2, proto.PlanAnswer{ID: "pa2", Note: "because"}, to); err != nil || got.Sent != "step 2: you answered: because" {
		t.Fatalf("the old text ask: %+v %v", got, err)
	}
	if len(sent) != 4 || a.Put("alice", proto.StepAsk{Session: "s1", Step: "3", Kind: "answer", Question: "q"}).Kind != proto.AskChoose {
		t.Fatalf("sent %d", len(sent))
	}
}

// A proposal's approval names it and its artifacts, closes its step
// (done; a rejection drops it), and gives the texts word for word. A
// clarify's routes: a reading, the person's own, or someone asked, which
// keeps the step blocked by them; deciding someone else's call is said so.
func TestAnswerWords_ProposalAndClarify(t *testing.T) {
	yes := true
	pr := proto.StepAsk{ID: "pa1", Kind: proto.AskApprove, Step: "3", Question: "reply in #eng", Use: "reply in #eng",
		Artifacts: []proto.Artifact{{Link: "https://github.com/o/r/pull/12", Version: "3f2a9c1"}, {Name: "reply", Text: "hi all"}}}
	p := proto.PlanAnswer{ID: "pa1", Approve: &yes}
	w, err := AnswerWords(pr, p)
	if err != nil || w != "you approved proposal pa1 (reply in #eng): the draft https://github.com/o/r/pull/12 at version 3f2a9c1, the text reply" {
		t.Fatalf("%q %v", w, err)
	}
	cmds := AnswerCommands(Rec{StepAsk: pr}, w, "", p)
	msg := cmds[1].Payload.(*proto.User).Content
	if !strings.Contains(msg, "its id is pa1") || !strings.HasSuffix(msg, "reply, as approved, word for word:\n\nhi all") {
		t.Fatalf("the owner's message: %s", msg)
	}
	var oc proto.PlanAnswerCtl
	_ = json.Unmarshal([]byte(cmds[0].Payload.(*proto.ControlCmd).Action), &oc)
	if oc.Closes != "done" {
		t.Fatalf("an approval closes the proposal's step: %+v", oc)
	}
	no := proto.PlanAnswer{ID: "pa1", Reject: true, Note: "not yet"}
	w, _ = AnswerWords(pr, no)
	cmds = AnswerCommands(Rec{StepAsk: pr}, w, "", no)
	_ = json.Unmarshal([]byte(cmds[0].Payload.(*proto.ControlCmd).Action), &oc)
	if oc.Closes != "dropped" || w != "you rejected proposal pa1 (reply in #eng): not yet" {
		t.Fatalf("a rejection drops it: %q %+v", w, oc)
	}
	cl := proto.StepAsk{Kind: proto.AskClarify, Step: "4", Question: "Which archive?", Decides: "requester",
		Options: []proto.StepAskOption{{Label: "delete", Detail: "drops rows"}, {Label: "cold", Detail: "moves them"}}}
	if w, _ := AnswerWords(cl, proto.PlanAnswer{Choice: "cold"}); w != `you chose the reading "cold" (the call was requester's, you judged: you decided it yourself)` {
		t.Fatalf("%q", w)
	}
	a := proto.PlanAnswer{Ask: "Dana"}
	w, _ = AnswerWords(cl, a)
	cmds = AnswerCommands(Rec{StepAsk: cl}, w, "", a)
	var ctl proto.PlanAnswerCtl
	_ = json.Unmarshal([]byte(cmds[0].Payload.(*proto.ControlCmd).Action), &ctl)
	if ctl.BlockedBy != "Dana" || !strings.Contains(cmds[1].Payload.(*proto.User).Content, "ask Dana the question") || strings.Contains(cmds[1].Payload.(*proto.User).Content, "outbox") {
		t.Fatalf("asked of Dana: %+v %s", ctl, cmds[1].Payload.(*proto.User).Content)
	}
}

// A link's approval names the draft at its version, and the message says
// a newer version is a new proposal (no text to send word for word).
func TestAnswerWords_ProposalLink(t *testing.T) {
	yes := true
	dr := proto.StepAsk{ID: "pa1", Kind: proto.AskApprove, Step: "5", Question: "merge it", Use: "merge it",
		Artifacts: []proto.Artifact{{Link: "https://github.com/o/r/pull/12", Version: "3f2a9c1d00"}}}
	p := proto.PlanAnswer{ID: "pa1", Approve: &yes}
	w, err := AnswerWords(dr, p)
	if err != nil || w != "you approved proposal pa1 (merge it): the draft https://github.com/o/r/pull/12 at version 3f2a9c1d00" {
		t.Fatalf("%q %v", w, err)
	}
	msg := AnswerCommands(Rec{StepAsk: dr}, w, "", p)[1].Payload.(*proto.User).Content
	if !strings.Contains(msg, "A changed draft or text is a new proposal") || strings.Contains(msg, "word for word") {
		t.Fatalf("the owner's message: %s", msg)
	}
}

// ── owners and tasks ───────────────────────────────────────────────────

func TestOwners_SpawnPieces(t *testing.T) {
	if !Worktree([]string{"--worktree"}) || Worktree(nil) {
		t.Fatal("worktree")
	}
	for _, bad := range []*proto.PlanSpawnReq{nil, {Folder: "/x"}, {Text: "x"}, {Text: "x", Folder: "/x", Budget: ptr(-1.0)}} {
		if CheckSpawn(bad) == nil {
			t.Fatalf("%+v", bad)
		}
	}
	cmds := StartCommands(OwnerControl{By: "s1", ByName: "dun:1", Root: DelegatedStep}, "# Plan: x\n", "plan turns 20")
	var ids []string
	for _, c := range cmds {
		switch p := c.Payload.(type) {
		case *proto.ControlCmd:
			ids = append(ids, p.ID)
		case *proto.User:
			ids = append(ids, p.Content)
		}
	}
	if !slices.Equal(ids, []string{"plan-owner", "plan-import", "until", Kickoff(true)}) || !IsKickoff(ids[3]) || !strings.HasPrefix(ids[3], "[dun] your plan step 1: delegated to you by its originator\nStep 1 of this session's plan") ||
		!IsKickoff("[dun] your plan step 1: your task by its originator\nYour task is step 1 …") {
		t.Fatalf("%q", ids)
	}
	if text, ok := QueuedPlan(cmds); !ok || text != "# Plan: x\n" {
		t.Fatalf("queued plan %q", text)
	}
	if OwnerTurns(1) != 20 || OwnerTurns(12) != 48 || OwnerTurns(100) != 200 {
		t.Fatal("turns")
	}
}

func ptr[T any](v T) *T { return &v }

func TestReportTo(t *testing.T) {
	if _, _, err := ReportTo("", "x"); err == nil || !strings.Contains(err.Error(), "not spawned") {
		t.Fatalf("%v", err)
	}
	if _, _, err := ReportTo("s1", " "); err == nil {
		t.Fatal("nothing to say")
	}
	if to, send, err := ReportTo(Person, "done"); err != nil || to != Person || send {
		t.Fatalf("the person: %q %v %v", to, send, err)
	}
	if to, send, err := ReportTo("s1", "done"); err != nil || to != "s1" || !send {
		t.Fatalf("a session: %q %v %v", to, send, err)
	}
	if got := ReportText(" [plan] done "); got != "done" {
		t.Fatalf("ReportText %q", got)
	}
	if n := ReportNotice("o1", "[plan] budget"); n.Text() != "[dun] o1: report by its owner\nbudget" || !n.Wake {
		t.Fatalf("ReportNotice %+v", n)
	}
}

// A delegated step's plan, and the root rule on a real Service: a
// done-when with a command is the close's check; one with none closes only
// once the person approved, and only at the root. Deeper steps, and a plan
// nobody handed over, close on their owner's account.
func TestRootRule_DelegatedPlan(t *testing.T) {
	if _, err := DelegatedPlan("", "", ""); err == nil {
		t.Fatal("no title")
	}
	text, err := DelegatedPlan("Answer the vendor", "", "Their email is in mail.txt.")
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: &MapStore{}, Guard: Guard(func(plan string) string {
		if plan == "t1" {
			return DelegatedStep
		}
		return ""
	})}
	ctx := context.Background()
	if _, err := svc.Import(ctx, "t1", "t1", text, false); err != nil {
		t.Fatal(err)
	}
	d, _ := svc.Store.Load(ctx, "t1")
	n := d.Graph.Get(DelegatedStep)
	if d.Graph.Goal != "Answer the vendor" || n == nil || n.DoneWhen != DefaultDoneWhen || !strings.Contains(n.Details, "mail.txt") {
		t.Fatalf("plan: %+v %+v", d.Graph, n)
	}
	close := func(plan, id string) error {
		_, err := svc.Verbs(plan, plan, "close").SetStatus(ctx, StatusArgs{ID: id, To: taskgraph.Done, Why: "replied"})
		return err
	}
	if err := close("t1", DelegatedStep); err == nil || !strings.Contains(err.Error(), "the person judges it") || !strings.Contains(err.Error(), "root") {
		t.Fatalf("unapproved: %v", err)
	}
	// Asked for changes: still not approved.
	if _, err := svc.Answer(ctx, "t1", DelegatedStep, `(asked "done?"): you asked for changes to account.md: shorter.`); err != nil {
		t.Fatal(err)
	}
	if err := close("t1", DelegatedStep); err == nil {
		t.Fatal("changes asked: not approved")
	}
	if _, err := svc.Answer(ctx, "t1", DelegatedStep, `(asked "done?"): you approved account.md.`); err != nil {
		t.Fatal(err)
	}
	if err := close("t1", DelegatedStep); err != nil {
		t.Fatalf("approved: %v", err)
	}
	// A plan nobody handed over has no root rule.
	if _, err := svc.Import(ctx, "p1", "p1", text, false); err != nil {
		t.Fatal(err)
	}
	if err := close("p1", DelegatedStep); err != nil {
		t.Fatalf("not owned: %v", err)
	}
	// A done-when with a command: the rule leaves it to the check.
	if RootRule(&taskgraph.Node{ID: "1", DoneWhen: "`true` passes"}, false) != nil {
		t.Fatal("a command's rule is the check")
	}
}

// A plan spawned whole: its root is the one step no other step needs, and
// only that one waits for the person; a deeper step closes on its owner's
// account. With two such steps there is no one goal step.
func TestRootRule_SpawnedPlanRoot(t *testing.T) {
	const text = "# Plan: Ship\n\n## 1 [ ] Build\ndone when: it builds\n\n## 2 [ ] Ship it\nneeds: 1\ndone when: the person is happy\n"
	g, _, probs := planfile.ParsePreamble(text)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	if r := RootStep(g); r != "2" {
		t.Fatalf("root %q", r)
	}
	if OwnedRoot("1", g) != "1" || OwnedRoot("", g) != "2" || OwnedRoot("", nil) != "" {
		t.Fatal("owned root")
	}
	two, _, _ := planfile.ParsePreamble("# Plan: x\n\n## 1 [ ] A\n\n## 2 [ ] B\n")
	if RootStep(two) != "" {
		t.Fatal("two sinks: no one root")
	}
	// A dropped step's needs do not count, nor the dropped step.
	two.Nodes[1].Status = taskgraph.Dropped
	if RootStep(two) != "1" {
		t.Fatalf("dropped: %q", RootStep(two))
	}
	svc := &Service{Store: &MapStore{}}
	svc.Guard = Guard(func(plan string) string {
		d, _ := svc.Store.Load(context.Background(), plan)
		return OwnedRoot("", &d.Graph)
	})
	ctx := context.Background()
	if _, err := svc.Import(ctx, "s1", "s1", text, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Verbs("s1", "s1", "close").SetStatus(ctx, StatusArgs{ID: "1", To: taskgraph.Done, Why: "built"}); err != nil {
		t.Fatalf("a deeper step closes on the owner's account: %v", err)
	}
	if _, err := svc.Verbs("s1", "s1", "close").SetStatus(ctx, StatusArgs{ID: "2", To: taskgraph.Done, Why: "shipped"}); err == nil || !strings.Contains(err.Error(), "the person judges it") {
		t.Fatalf("the root waits for the person: %v", err)
	}
}

// overview.md: one line a plan, its state, its steps, the asks.
func TestOverviewMarkdown(t *testing.T) {
	sp := 0.5
	l := proto.PlanListing{Plans: []proto.OpenPlan{
		{Session: "s1", Name: "a", Goal: "ship", Total: 2, Queued: true, Steps: []proto.OpenPlanStep{{ID: "1", Status: "todo", Title: "Build", DoneWhen: "`true`"}},
			Tracked: []proto.TrackedStep{{Step: "1", Title: "Build it", Status: "todo", Move: proto.MoveAgent, Worker: "s1.2"},
				{Step: "2", Title: "Copy", Status: "todo", Move: proto.MoveSomeone, Worker: "s7", Parent: "s1#1"}}},
		{Session: "s2", Name: "b", Goal: "mail", Total: 1, Paused: PausedBudget, Spend: &sp, Budget: 2, Asks: 1},
		{Session: "s3", Name: "c", Goal: "local", Total: 1, SpendUnknown: true},
	}, Asks: []proto.StepAsk{{ID: "pa1", Session: "s2", Step: proto.BudgetStep, Kind: proto.AskChoose, Question: "go on?",
		Options: []proto.StepAskOption{{Label: "Add $2"}}}}}
	md := OverviewMarkdown(l)
	if !strings.Contains(md, "## s1 a\nship · 0 of 2 steps closed · queued") || !strings.Contains(md, "- 1 [todo] Build") ||
		!strings.Contains(md, "paused · $0.50 of $2") || !strings.Contains(md, "local · 0 of 1 steps closed · spend unknown") ||
		!strings.Contains(md, "- pa1 (s2 step budget, choose): go on?") || strings.Contains(strings.ToLower(md), "task") ||
		!strings.Contains(md, "Tracked:\n- Build it (step 1, todo): agent's move · worked by s1.2\n- Copy (step 2, todo): someone's move · worked by s7 · under s1#1\n") {
		t.Fatalf("%s", md)
	}
	if md := OverviewMarkdown(proto.PlanListing{}); !strings.Contains(md, "No open plans.") {
		t.Fatalf("%s", md)
	}
}

// One text: the MCP instructions are plansvc's strategies and the owner's
// part; the system prompt's section is the same text in dunctl's words.
func TestOwnerPrompt_IsTheInstructions(t *testing.T) {
	if !strings.HasPrefix(OwnerInstructions, Strategies) || !strings.HasSuffix(OwnerInstructions, OwnerStrategies) {
		t.Fatal("instructions")
	}
	p := OwnerPrompt(DelegatedStep)
	if !strings.Contains(p, "# You own the step handed to you, step 1") || strings.Contains(p, "Spawned by") ||
		!strings.Contains(p, DunctlWords.Replace(OwnerInstructions)) || strings.Contains(p, "plan_close") || !strings.Contains(p, "$DUN_PLAN") {
		t.Fatalf("%s", p)
	}
	if p := OwnerPrompt(""); !strings.Contains(p, "# You own this session's plan") || !strings.Contains(p, "go to whoever spawned you first") {
		t.Fatalf("%s", p)
	}
}

// A host's ask ids start with its prefix, so two hosts' asks listed side
// by side never share an id.
func TestAsks_Prefix(t *testing.T) {
	dir := t.TempDir()
	a := OpenAsks(DirState(dir), dir)
	if got := a.Put("", proto.StepAsk{Session: "s", Step: "1"}); got.ID != "pa1" {
		t.Fatalf("default: %s", got.ID)
	}
	a.Prefix = "pag"
	if got := a.Put("", proto.StepAsk{Session: "s", Step: "2"}); got.ID != "pag2" {
		t.Fatalf("prefixed: %s", got.ID)
	}
}

// gatedHost is fakeHost whose starts wait for release.
type gatedHost struct {
	*fakeHost
	entered chan string
	release chan struct{}
}

func (g gatedHost) StartOwner(id string) error {
	g.entered <- id
	<-g.release
	return g.fakeHost.StartOwner(id)
}

// Stop waits for the starts under way, and nothing starts after it: the
// host closes behind it with no engine starting past its stops
// (i_1ma14cjed9pg41rrvaxzef).
func TestQueue_StopWaitsForStartsAndStartsNoMore(t *testing.T) {
	f := newFakeHost()
	g := gatedHost{fakeHost: f, entered: make(chan string, 4), release: make(chan struct{})}
	q := &Queue{Feed: f, Engines: g, Running: func() int { return 1 }, NoYieldWait: true}
	f.add("a", "/a", false)
	f.add("b", "/b", false)
	q.Load([]string{"a", "b"})
	q.Kick()
	if id := <-g.entered; id != "a" {
		t.Fatalf("started %s first", id)
	}
	stopped := make(chan struct{})
	go func() { q.Stop(); close(stopped) }()
	testwait.Never(t, "Stop returned with a start under way", 100*time.Millisecond, func() bool {
		select {
		case <-stopped:
			return true
		default:
			return false
		}
	})
	close(g.release)
	<-stopped
	if got := f.startedNow(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("started %v", got)
	}
	q.Running = func() int { return 6 }
	q.Kick()
	if len(g.entered) != 0 || !slices.Equal(f.startedNow(), []string{"a"}) {
		t.Fatalf("a Kick after Stop started %v", f.startedNow())
	}
}

// agents.max (PerSpawner): one session's children running at once. Five
// children of one spawner at a cap of 4: one waits, says why, and starts
// on the event that frees a slot (an exit), not on a timer. Another
// spawner's child and the person's are not held by it. A brief's child
// (Beside) is not held by the folder lock, nor holds it.
func TestQueue_PerSpawnerCap(t *testing.T) {
	f := newFakeHost()
	q := newQueue(f, 16)
	q.PerSpawner = func() int { return 4 }
	var ids []string
	for i := range 5 {
		id := "c" + string(rune('1'+i))
		ids = append(ids, id)
		f.add(id, "/w", false)
		f.set(id, func(o *OwnerNow) { o.Spawner, o.Beside = "root", true })
	}
	f.add("other", "/w", false)
	f.set("other", func(o *OwnerNow) { o.Spawner, o.Beside = "root2", true })
	f.add("mine", "/v", false)
	f.set("mine", func(o *OwnerNow) { o.Spawner = Person })
	q.Load(append(ids, "other", "mine"))
	q.Kick()
	if !testwait.Eventually(t, func() bool { return len(f.startedNow()) == 6 }) {
		t.Fatalf("started %v; %s", f.startedNow(), q)
	}
	if !q.Queued("c5") || q.Queued("other") || q.Queued("mine") {
		t.Fatalf("%s", q)
	}
	if n := q.WaitNote("c5", "/w"); !strings.Contains(n, "its spawner has 4 children running (agents.max 4)") {
		t.Fatalf("note: %q", n)
	}
	// Nothing changes, nothing starts: a kick with no event starts no one.
	q.Kick()
	if !q.Queued("c5") {
		t.Fatalf("c5 started with no slot freed: %s", q)
	}
	// c1's engine exits: c5 starts.
	f.set("c1", func(o *OwnerNow) { o.Loaded = false })
	q.Held("c1", false)
	q.Kick()
	if !testwait.Eventually(t, func() bool { return slices.Contains(f.startedNow(), "c5") }) {
		t.Fatalf("c5 did not start: %s", q)
	}
}

// blockingStartHost holds each StartOwner until released, so a test can
// read the queue while a start is under way.
type blockingStartHost struct {
	*fakeHost
	entered chan string
	release chan struct{}
}

func (b *blockingStartHost) StartOwner(id string) error {
	b.entered <- id
	<-b.release
	return b.fakeHost.StartOwner(id)
}

// An admitted owner is held and starting until StartOwner returns: it is
// out of the wait set, so Queued is false, but Starting is true (and a
// root starting, holding no slot, is not). Once the start returns,
// Starting clears.
func TestQueue_StartingHeldUntilStartReturns(t *testing.T) {
	f := newFakeHost()
	bh := &blockingStartHost{fakeHost: f, entered: make(chan string, 2), release: make(chan struct{})}
	q := &Queue{Feed: bh, Engines: bh, Running: func() int { return 2 }, NoYieldWait: true}
	f.add("a", "/a", false)
	f.add("r", "/r", false)
	f.set("r", func(o *OwnerNow) { o.Root = true })
	q.Load([]string{"a", "r"})
	q.Kick()
	if !testwait.Eventually(t, func() bool { return q.Starting("a") }) {
		t.Fatalf("admitted a is not starting: %s", q)
	}
	if q.Starting("r") || q.Queued("a") || q.Queued("r") || !q.Holds("a") || q.Holds("r") {
		t.Fatalf("a held+starting, r starting without a slot: starting a=%v r=%v queued a=%v r=%v holds a=%v r=%v; %s",
			q.Starting("a"), q.Starting("r"), q.Queued("a"), q.Queued("r"), q.Holds("a"), q.Holds("r"), q)
	}
	if !testwait.Eventually(t, func() bool { return len(bh.entered) == 2 }) {
		t.Fatalf("both starts under way: entered %d", len(bh.entered))
	}
	if !q.Starting("a") {
		t.Fatalf("a stopped reading as starting while its start was under way: %s", q)
	}
	close(bh.release)
	if !testwait.Eventually(t, func() bool { return !q.Starting("a") && len(f.startedNow()) == 2 }) {
		t.Fatalf("starting did not clear when the starts returned: %s; started %v", q, f.startedNow())
	}
	if q.Starting("r") {
		t.Fatalf("root reads as starting after its start returned: %s", q)
	}
}

// The cap answers count in the right number: one child, one session.
func TestQueue_CapWordsCount(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{spawnerWhy(1, 1), "its spawner has 1 child running (agents.max 1)"},
		{spawnerWhy(4, 4), "its spawner has 4 children running (agents.max 4)"},
		{capWhy(1, 1), "1 spawned session is running (plans.running 1)"},
		{capWhy(2, 2), "2 spawned sessions are running (plans.running 2)"},
	} {
		if !strings.HasPrefix(c.got, c.want) {
			t.Errorf("%q, want %q…", c.got, c.want)
		}
	}
}

// dund.log says a queueing (who, which cap), once per reason, and a start
// from the queue (Queue.Log). Until 2026-12-29 it said neither.
func TestQueue_LogsQueuedAndStarted(t *testing.T) {
	f := newFakeHost()
	q := newQueue(f, 1)
	var mu sync.Mutex
	var lines []string
	q.Log = func(l string) { mu.Lock(); lines = append(lines, l); mu.Unlock() }
	got := func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(lines) }
	f.add("a", "/a", false)
	f.add("b", "/b", false)
	q.Load([]string{"a", "b"})
	q.Kick()
	q.Kick() // the same reason again: said once
	if !testwait.Eventually(t, func() bool { return slices.Contains(got(), "queue: a started from the queue") }) {
		t.Fatalf("lines %q", got())
	}
	n := 0
	for _, l := range got() {
		if strings.HasPrefix(l, "queue: b queued: 1 spawned session is running (plans.running 1)") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("b's queueing said %d times: %q", n, got())
	}
}

// An ask that makes acts: only the person's own client answers it (a
// session's answer, owner first or a reading of words, is refused before
// anything); its approval names the hash of the text shown (none, or
// another, is refused: the text changed); the hook records the acts after
// the decision; a hook error, or a control not sent, takes the decision
// and the acts back (Undo); Start runs once the control went.
func TestAsks_AnswerActsHook(t *testing.T) {
	dir := t.TempDir()
	a := OpenAsks(DirState(dir), dir)
	k := a.Put("alice", proto.StepAsk{Session: "s1", Step: "3", Kind: proto.AskApprove, Question: "ok?", Doc: filepath.Join(dir, "pick.md"), DocText: "v1",
		Subject: &proto.AskSubject{Item: "ya3", Folder: "/w", Acts: proto.ActsPick}})
	r, _ := a.Get("alice", k.ID)
	yes := true
	v1 := DocHash("v1")
	ok := writerFunc(func(string, ...proto.Command) error { return nil })
	var started, undone int
	hook := func(err error) func(ProposalDecision, string) (DecidedActs, error) {
		return func(d ProposalDecision, shown string) (DecidedActs, error) {
			if !a.Approved(d.ID) || shown != "v1" || d.Subject.Acts != proto.ActsPick || d.DocHash != v1 || !d.Person || d.By != "" {
				t.Errorf("the hook got %+v %q", d, shown)
			}
			return DecidedActs{Start: func() { started++ }, Undo: func() { undone++ }}, err
		}
	}
	person := func(w Writer, err error) AnswerTo { return AnswerTo{Writer: w, Person: true, Decided: hook(err)} }
	approve := proto.PlanAnswer{ID: k.ID, Approve: &yes, DocHash: v1}
	for name, to := range map[string]AnswerTo{
		"a session owner first":   {Writer: ok, By: "parent", Person: true, Decided: hook(nil)},
		"not the person's client": {Writer: ok, Decided: hook(nil)},
	} {
		if _, err := a.Answer("alice", r, approve, to); err == nil || !strings.Contains(err.Error(), "only the person answers it") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := a.Interpret("alice", "s1", k.ID, proto.Interpretation{As: proto.InterpretApproved, Words: "yes", Message: "m1"}, person(ok, nil)); err == nil || !strings.Contains(err.Error(), "only the person answers it") {
		t.Fatalf("read from words: %v", err)
	}
	for name, h := range map[string]string{"no hash (an older desk)": "", "another text": DocHash("v0")} {
		p := approve
		p.DocHash = h
		if _, err := a.Answer("alice", r, p, person(ok, nil)); !errors.Is(err, ErrTextChanged) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := a.Answer("alice", r, approve, person(ok, errors.New("disk full"))); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("a hook error: %v", err)
	}
	if _, kept := a.Get("alice", k.ID); !kept || a.Approved(k.ID) || started != 0 {
		t.Fatalf("taken back: kept %v approved %v started %d", kept, a.Approved(k.ID), started)
	}
	fail := writerFunc(func(string, ...proto.Command) error { return errors.New("gone") })
	if _, err := a.Answer("alice", r, approve, person(fail, nil)); err == nil || started != 0 || undone != 1 || a.Known(k.ID) {
		t.Fatalf("a control not sent: %v, started %d, undone %d, known %v", err, started, undone, a.Known(k.ID))
	}
	if _, err := a.Answer("alice", r, approve, person(ok, nil)); err != nil || started != 1 || undone != 1 {
		t.Fatalf("answered: %v, started %d, undone %d", err, started, undone)
	}
}

// An approval of a document binds the text shown, whatever the ask: a
// revision since (the same id, the next version) is refused; a client that
// says no hash is taken at the ask's text, on an ask that makes no acts.
func TestAsks_ADocsApprovalBindsTheTextShown(t *testing.T) {
	dir := t.TempDir()
	a := OpenAsks(DirState(dir), dir)
	k := a.Put("alice", proto.StepAsk{Session: "s1", Step: "3", Kind: proto.AskApprove, Question: "ok?", Doc: filepath.Join(dir, "d.md"), DocText: "v2"})
	r, _ := a.Get("alice", k.ID)
	yes := true
	ok := writerFunc(func(string, ...proto.Command) error { return nil })
	if _, err := a.Answer("alice", r, proto.PlanAnswer{ID: k.ID, Approve: &yes, DocHash: DocHash("v1")}, AnswerTo{Writer: ok, Person: true}); !errors.Is(err, ErrTextChanged) {
		t.Fatalf("v1 approved while v2 is the text: %v", err)
	}
	if _, err := a.Answer("alice", r, proto.PlanAnswer{ID: k.ID, Approve: &yes}, AnswerTo{Writer: ok, Person: true}); err != nil || !a.Approved(k.ID) {
		t.Fatalf("no hash, no acts: %v", err)
	}
}
