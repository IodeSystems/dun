package harness

import (
	"context"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/std/testwait"

	"github.com/iodesystems/dun/proto"
)

// A sub-agent is a hosted session (childid.go; docs/sessions.md "Sub-agents
// are sessions"): its id is <parent>.<n>, its host is told its turns, and
// its life follows its parent's session.

// fakeHost records what a ChildHost is told.
type fakeHost struct {
	mu     sync.Mutex
	wired  []string
	began  []string     // "<id> <text>"
	ended  []string     // "<id> <reply>"
	queued []string     // "<id> <msgID> <text>"
	spend  []ChildSpend // aligned with ended
	briefs []string     // "<id> <text>"
}

func (f *fakeHost) Wire(id string, _ *Config) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.wired = append(f.wired, id)
}

func (f *fakeHost) TurnBegan(id, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.began = append(f.began, id+" "+text)
}

func (f *fakeHost) TurnEnded(id string, _ *Harness, res agent.TurnResult, err error, spend ChildSpend) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ended = append(f.ended, id+" "+res.Reply)
	f.spend = append(f.spend, spend)
}

func (f *fakeHost) spends() []ChildSpend {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ChildSpend(nil), f.spend...)
}

func (f *fakeHost) QueuedEcho(id, msgID, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queued = append(f.queued, id+" "+msgID+" "+text)
}

func (f *fakeHost) Brief(id, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.briefs = append(f.briefs, id+" "+text)
}

func (f *fakeHost) briefsSaid() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.briefs...)
}

func (f *fakeHost) queuedEchoes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.queued...)
}

func (f *fakeHost) snapshot() (wired, began, ended []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.wired...), append([]string(nil), f.began...), append([]string(nil), f.ended...)
}

func startHosted(t *testing.T, ws, sessionFile string, runners map[string]*scriptRunner, host ChildHost) *Harness {
	t.Helper()
	var mu sync.Mutex
	h, err := Start(context.Background(), Config{
		Workspace: ws, Servers: []mcpserver.Server{}, Client: &scriptRunner{}, Exec: &HostShell{Dir: ws},
		ClientFor: func(_, model string) (ChildClient, error) {
			mu.Lock()
			defer mu.Unlock()
			return ChildClient{Runner: runners[model]}, nil
		},
		SessionFile: sessionFile, Host: host,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestChildID_Address(t *testing.T) {
	if got := proto.ChildSession("20261217-010203", 5); got != "20261217-010203.5" {
		t.Errorf("ChildSessionID = %q", got)
	}
	for _, c := range []struct {
		id     string
		parent string
		n      int
		ok     bool
	}{
		{"20261217-010203.5", "20261217-010203", 5, true},
		{"20261217-010203-2.12", "20261217-010203-2", 12, true},
		{"20261217-010203", "", 0, false},
		{"20261217-010203.0", "", 0, false},    // children count from 1
		{"a.1.2", "", 0, false},                // one level
		{"dun#3.5", "", 0, false},              // an address, not a session id (proto.ParseAddress)
		{"20261217-010203#5", "", 0, false},    // the old alias is the address parser's
		{"20261217-010203.sub5", "", 0, false}, // the file's name, not the id
	} {
		p, n, ok := proto.ParseChildSession(c.id)
		if p != c.parent || n != c.n || ok != c.ok {
			t.Errorf("proto.ParseChildSession(%q) = %q %d %v, want %q %d %v", c.id, p, n, ok, c.parent, c.n, c.ok)
		}
	}
	// A child's transcript is the file children have always had.
	if got := filepath.Base(SessionFile(t.TempDir(), "s.3")); got != "s.sub3.jsonl" {
		t.Errorf("SessionFile(s.3) = %q, want s.sub3.jsonl", got)
	}
}

// Its host is told who it is and each turn it takes.
func TestChildHost_WiredAndTurns(t *testing.T) {
	testHome(t)
	ws := t.TempDir()
	sf := testSessionFile(t, t.TempDir())
	runners := map[string]*scriptRunner{"a": {rounds: []roundFn{textRound("found it")}}}
	host := &fakeHost{}
	h := startHosted(t, ws, sf, runners, host)
	defer h.Close()
	sa := spawnKidOn(t, h, "find the config", "a")
	waitIdle(t, sa)
	if got := sa.harness().SessionID(); got != "s.1" {
		t.Errorf("the child's session id = %q, want s.1", got)
	}
	wired, began, ended := host.snapshot()
	if len(wired) != 1 || wired[0] != "s.1" {
		t.Errorf("wired %v, want [s.1]", wired)
	}
	if len(began) == 0 || !strings.HasPrefix(began[0], "s.1 find the config") {
		t.Errorf("turns began %v", began)
	}
	if len(ended) == 0 || ended[len(ended)-1] != "s.1 found it" {
		t.Errorf("turns ended %v", ended)
	}
	if rec := loadAgentState(sa.transcript()); rec.Stop != StopDone {
		t.Errorf("a child that reported: stop %q, want %q", rec.Stop, StopDone)
	}
}

// costedRound is a model round that replies with text and reports a cost.
func costedRound(text string, amount float64, currency string) roundFn {
	return func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
		out <- llm.StreamChunk{Content: text}
		out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{Cost: llm.Cost{Amount: amount, Currency: currency, Reported: true}}}
	}
}

func TestHostedChildTurn_ReportsItsOwnSpendDelta(t *testing.T) {
	testHome(t)
	ws := t.TempDir()
	sf := testSessionFile(t, t.TempDir())
	runners := map[string]*scriptRunner{"a": {rounds: []roundFn{costedRound("found it", 0.25, "USD")}}}
	host := &fakeHost{}
	h := startHosted(t, ws, sf, runners, host)
	defer h.Close()
	sa := spawnKidOn(t, h, "find the config", "a")
	waitIdle(t, sa)

	_, _, ended := host.snapshot()
	spends := host.spends()
	if len(ended) != len(spends) {
		t.Fatalf("ended %v, spends %v: not aligned", ended, spends)
	}
	idx := -1
	for i, e := range ended {
		if e == "s.1 found it" {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatalf("no turn ended with the child's reply: %v", ended)
	}
	first := spends[idx]
	if first.Amount == nil || *first.Amount != 0.25 || first.Currency != "USD" || first.Costed != 1 ||
		first.By["USD"] != 0.25 || first.Mixed {
		t.Errorf("first hosted turn spend = %+v, want delta 0.25 USD costed 1", first)
	}

	// A second turn through hostTurn, noting a further cost on the
	// child's track: the host must see only this turn's delta, not the
	// track's cumulative 0.35.
	if _, err := sa.hostTurn("again", func() (agent.TurnResult, error) {
		sa.track.noteCost(llm.Usage{Cost: llm.Cost{Amount: 0.10, Currency: "USD", Reported: true}})
		return agent.TurnResult{Reply: "again"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	spends = host.spends()
	last := spends[len(spends)-1]
	if last.Amount == nil || math.Abs(*last.Amount-0.10) > 1e-9 || last.Currency != "USD" || last.Costed != 1 || math.Abs(last.By["USD"]-0.10) > 1e-9 {
		t.Errorf("second hosted turn spend = %+v, want delta 0.10 USD costed 1, not cumulative 0.35", last)
	}
	if cum, n := sa.track.snapshotCost(); math.Abs(cum["USD"]-0.35) > 1e-9 || n != 2 {
		t.Errorf("track cumulative = %v costed %d, want 0.35 costed 2", cum, n)
	}

	// A turn noting no cost reports no spend at all.
	if _, err := sa.hostTurn("nothing", func() (agent.TurnResult, error) {
		return agent.TurnResult{Reply: "nothing"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	last = host.spends()[len(host.spends())-1]
	if last.Amount != nil || last.Currency != "" || last.Costed != 0 || len(last.By) != 0 || last.Mixed {
		t.Errorf("costless hosted turn spend = %+v, want zero", last)
	}
}

// A hosted sub-agent's plan is its own: a step child sees only its
// spawning step (and nodes it owns), a brief child sees none, and the
// parent's plan still shows every step.
func TestChildHost_PlanIsChildStepNotParentPlan(t *testing.T) {
	testHome(t)
	ws := t.TempDir()
	sf := testSessionFile(t, t.TempDir())
	runners := map[string]*scriptRunner{"a": {rounds: []roundFn{textRound("done"), textRound("brief done")}}}
	h := startHosted(t, ws, sf, runners, &fakeHost{})
	defer h.Close()
	planCall(t, h, "plan_add", `{"title":"first step","done_when":"x"}`)
	planCall(t, h, "plan_add", `{"title":"second step","done_when":"y"}`)

	ctx := context.WithValue(context.Background(), spawnKey{}, stepSpawn{step: "1"})
	sa, err := h.spawnAgentFor(ctx, "do the first step", "", "", "a", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, sa)
	if got := h.Plan(); len(got.Rows) != 2 {
		t.Fatalf("parent plan rows = %+v, want both steps", got.Rows)
	}
	child, ok := h.ChildPlan(sa.num)
	if !ok {
		t.Fatal("no live child plan")
	}
	if len(child.Rows) != 1 || child.Rows[0].ID != "1" || child.Total != 1 {
		t.Errorf("step child's plan = %+v, want only step 1", child)
	}
	brief := spawnKidOn(t, h, "a brief task", "a")
	waitIdle(t, brief)
	if got, ok := h.ChildPlan(brief.num); !ok || len(got.Rows) != 0 || got.Total != 0 {
		t.Errorf("brief child's plan = %+v (ok %v), want empty, never the parent's", got, ok)
	}
	// The owned-node half: a node owned by child 1 (agent:1) belongs in
	// child 1's plan beside its spawning step, and a node owned by the
	// sibling (child 2) belongs in the sibling's — neither leaks to the
	// other, and the child: form joins the same way agent: does.
	planCall(t, h, "plan_add", `{"title":"owned by first","done_when":"z"}`)
	planCall(t, h, "plan_add", `{"title":"owned by sibling","done_when":"w"}`)
	_ = h.planNow().store.Update(context.Background(), func(g *taskgraph.Graph) error {
		g.Get("3").Owner = planOwner(sa.num)     // "agent:1"
		g.Get("4").Owner = childOwner(brief.num) // "child 2"
		return nil
	})
	got, ok := h.ChildPlan(sa.num)
	if !ok || len(got.Rows) != 2 || got.Total != 2 || got.Rows[0].ID != "1" || got.Rows[1].ID != "3" {
		t.Errorf("step child's plan with owned node = %+v (ok %v), want steps 1 and 3 only", got, ok)
	}
	if got, ok := h.ChildPlan(brief.num); !ok || len(got.Rows) != 1 || got.Total != 1 || got.Rows[0].ID != "4" {
		t.Errorf("brief child's plan with owned node = %+v (ok %v), want step 4 only", got, ok)
	}
	if got := h.Plan(); len(got.Rows) != 4 {
		t.Errorf("parent plan rows = %+v, want all four steps", got.Rows)
	}
}

// A hosted sub-agent's life follows its session (Carl 2026-12-17): the
// parent's restart restarts the one its end cut, and leaves the one that
// was done and the one that was stopped as they were.
func TestChildHost_ParentRestart_DoneRunningStopped(t *testing.T) {
	testHome(t)
	ws := t.TempDir()
	sf := testSessionFile(t, t.TempDir())
	runners := map[string]*scriptRunner{
		"a": {rounds: []roundFn{textRound("done it")}},
		"b": {rounds: []roundFn{textRound("half")}},
		"c": {rounds: []roundFn{cancellableBlock}},
	}
	h := startHosted(t, ws, sf, runners, &fakeHost{})
	done := spawnKidOn(t, h, "write the parser", "a")
	waitIdle(t, done)
	stopped := spawnKidOn(t, h, "count the lines", "b")
	waitIdle(t, stopped)
	stopped.quit() // the parent's (or the person's) decision
	running := spawnKidOn(t, h, "read the whole log", "c")
	waitRunning(t, runners["c"])
	h.Close() // the parent's engine ends: an upgrade, a crash, a stop

	for path, want := range map[string]string{done.transcript(): StopDone, stopped.transcript(): StopStopped, running.transcript(): ""} {
		if rec := loadAgentState(path); rec.Stop != want {
			t.Errorf("%s: stop %q, want %q", filepath.Base(path), rec.Stop, want)
		}
	}

	host := &fakeHost{}
	h2 := startHosted(t, ws, sf, runners, host)
	defer h2.Close()
	one, two, three := h2.agentByID(1), h2.agentByID(2), h2.agentByID(3)
	if one.harness() != nil {
		t.Error("#1 was done: it must not restart")
	}
	if st, _, _, _ := two.snapshot(); st != agentDismissed || two.harness() != nil {
		t.Errorf("#2 was stopped: it stays parked, is %s", st)
	}
	if three.harness() == nil {
		t.Fatal("#3 was cut by its parent's end: it restarts with it")
	}
	waitIdle(t, three)
	sent := runners["c"].sent[len(runners["c"].sent)-1]
	if !strings.Contains(llmText(sent), "Your session was restarted while you were working") {
		t.Errorf("#3 was not told to go on: %s", llmText(sent))
	}
	if wired, _, _ := host.snapshot(); !slices.Contains(wired, "s.3") || slices.Contains(wired, "s.1") || slices.Contains(wired, "s.2") {
		t.Errorf("hosted again: %v, want s.3 alone", wired)
	}
	// dund's own continue for the same cut is not a second one.
	if out := h2.AgentContinue(3, "go on"); !strings.Contains(out, "restarted with its session") {
		t.Errorf("a second continue: %s", out)
	}
	// A message to the done one's session starts it again, in its conversation.
	runners["a"].rounds = append(runners["a"].rounds, textRound("again"))
	if out := h2.AgentMessage(1, "once more", nil); !strings.Contains(out, "Told agent #1") {
		t.Fatalf("message to #1: %s", out)
	}
	waitIdle(t, one)
	if last := runners["a"].sent[len(runners["a"].sent)-1]; !strings.Contains(llmText(last), "write the parser") {
		t.Errorf("#1 lost its conversation: %s", llmText(last))
	}
}

// Without a host (no dund) nothing restarts on its own, as before.
func TestChildHost_NoHostNoRestart(t *testing.T) {
	testHome(t)
	ws := t.TempDir()
	sf := testSessionFile(t, t.TempDir())
	runners := map[string]*scriptRunner{"c": {rounds: []roundFn{cancellableBlock}}}
	h := startWith(t, ws, sf, runners, false)
	spawnKidOn(t, h, "read the whole log", "c")
	waitRunning(t, runners["c"])
	h.Close()
	h2 := startWith(t, ws, sf, runners, false)
	defer h2.Close()
	if st, _, _, _ := h2.agentByID(1).snapshot(); st != agentStopped {
		t.Errorf("no host: the cut child comes back stopped, is %s", st)
	}
}

// An interrupt in its session ends its turn as stopped by the person, and
// keeps it: its next message goes on in the same conversation.
func TestChildHost_InterruptParks(t *testing.T) {
	testHome(t)
	ws := t.TempDir()
	sf := testSessionFile(t, t.TempDir())
	runners := map[string]*scriptRunner{"c": {rounds: []roundFn{cancellableBlock}}}
	h := startHosted(t, ws, sf, runners, &fakeHost{})
	defer h.Close()
	sa := spawnKidOn(t, h, "read the whole log", "c")
	waitRunning(t, runners["c"])
	testwait.Until(t, "the child's turn to be interruptible", 0, func() bool { return h.AgentInterrupt(1) })
	waitIdle(t, sa)
	if rec := loadAgentState(sa.transcript()); rec.Stop != StopStopped {
		t.Errorf("interrupted: stop %q, want %q", rec.Stop, StopStopped)
	}
	if sa.harness() == nil {
		t.Error("an interrupt keeps the child's harness")
	}
}

// A sub-agent's spawn is refused with the way on: a sub-plan.
func TestChildHost_SpawnRefusedSaysSubPlan(t *testing.T) {
	if r := depthRefusal(); !strings.Contains(r, "does not launch sub-agents") || !strings.Contains(r, "Write a sub-plan instead") {
		t.Errorf("refusal: %s", r)
	}
}

// A tell told mid-turn echoes live on the child's session: QueuedEcho
// fires on queue acceptance, before the running turn ends, under the
// id the queue carries the tell by — and the continuation turn that
// takes it does not echo it a second time.
func TestChildHost_QueuedTellEchoesLiveDuringTurn(t *testing.T) {
	testHome(t)
	ws := t.TempDir()
	sf := testSessionFile(t, t.TempDir())
	started, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var second []llm.Message
	child := &scriptRunner{rounds: []roundFn{
		gated(textRound("the first answer"), started, release),
		seen(&mu, &second, textRound("the steered answer")),
	}}
	host := &fakeHost{}
	h := startHosted(t, ws, sf, map[string]*scriptRunner{"a": child}, host)
	defer h.Close()
	sa := spawnKidOn(t, h, "do the first thing", "a")
	<-started // the child's turn is running
	if out := h.AgentTell(1, "do the other thing"); !strings.HasPrefix(out, "Queued for agent #1") {
		t.Fatalf("a working child queues the tell: %s", out)
	}
	// Live: the echo is already there, with the turn still gated.
	queued := host.queuedEchoes()
	if len(queued) != 1 {
		t.Fatalf("queued echoes while the turn runs: %v, want exactly one", queued)
	}
	parts := strings.SplitN(queued[0], " ", 3)
	if len(parts) != 3 || parts[0] != "s.1" || parts[1] == "" || parts[2] != "do the other thing" {
		t.Fatalf("queued echo %q, want s.1 <msgID> do the other thing", queued[0])
	}
	msgID := parts[1]

	close(release)
	waitIdle(t, sa)
	if got := host.queuedEchoes(); len(got) != 1 {
		t.Errorf("queued echoes after the continuation: %v, want exactly one (no duplicate at TurnBegan)", got)
	}
	_, began, _ := host.snapshot()
	if len(began) != 2 || began[1] != "s.1 " {
		t.Errorf("turns began %v, want the continuation with empty text", began)
	}
	mu.Lock()
	got := llmText(second)
	mu.Unlock()
	if !strings.Contains(got, "do the other thing") {
		t.Errorf("the continuation turn must read the tell: %s", got)
	}
	if r := sa.report(); !strings.Contains(r, "the steered answer") {
		t.Errorf("the report must be the answer to the steer: %s", r)
	}
	// The echo's id is the id the conversation carries the tell by.
	var found bool
	for _, it := range sa.harness().History() {
		if it.Content == "do the other thing" {
			found = true
			if it.ID != msgID {
				t.Errorf("history tell id %q, want the echo's %q", it.ID, msgID)
			}
		}
	}
	if !found {
		t.Error("the tell is not in the child's history")
	}
}

// Its spawn's budget stops it, budget-stopped: parked like a stop.
func TestChildHost_BudgetStops(t *testing.T) {
	testHome(t)
	ws := t.TempDir()
	sf := testSessionFile(t, t.TempDir())
	costly := func(ctx context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
		out <- llm.StreamChunk{Content: "spent"}
		out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{Cost: llm.Cost{Reported: true, Amount: 0.5, Currency: "USD"}}}
	}
	runners := map[string]*scriptRunner{"a": {rounds: []roundFn{costly, cancellableBlock}}}
	h := startHosted(t, ws, sf, runners, &fakeHost{})
	defer h.Close()
	ctx := context.WithValue(context.Background(), spawnKey{}, stepSpawn{budget: 0.25})
	sa, err := h.spawnAgentFor(ctx, "spend it", "", "", "a", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the budget to stop it", 0, func() bool {
		st, _, _, _ := sa.snapshot()
		return st == agentDismissed
	})
	// The sidecar is written after the state turns (settleThen): wait for
	// it, not the moment the state is seen.
	if !testwait.Eventually(t, func() bool { return loadAgentState(sa.transcript()).Stop == StopBudget }) {
		t.Errorf("stop %q, want %q", loadAgentState(sa.transcript()).Stop, StopBudget)
	}
}
