package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// The engine hosts its sub-agents' sessions (childhost.go): a child's
// events go out on the session's stdio tagged with its id <session>.<n>,
// and a command dund sends for that id reaches it, its answer included,
// never the session's own input.
func TestChildHost_TagsEventsAndRoutesCommands(t *testing.T) {
	evR, evW := io.Pipe()
	em := &emitter{w: evW, session: "s"}
	em.turn = newTurnTracker(em, func() *harness.Harness { return nil })
	inR, inW := io.Pipe()
	in := newInputStreamFrom(inR)
	var host harness.ChildHost = newChildHost(em, in, true)

	events := make(chan proto.Event, 64)
	go func() {
		sc := bufio.NewScanner(evR)
		for sc.Scan() {
			var ev proto.Event
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				events <- ev
			}
		}
	}()
	next := func(typ string) proto.Event {
		t.Helper()
		deadline := testwait.After(t)
		for {
			select {
			case ev := <-events:
				if ev.Type == typ {
					return ev
				}
			case <-deadline:
				t.Fatalf("no %s event", typ)
			}
		}
	}

	var cfg harness.Config
	host.Wire("s.2", &cfg)
	if cfg.OnToken == nil || cfg.OnToolStart == nil || cfg.Ask == nil || cfg.OnJobs == nil {
		t.Fatal("Wire left the child's callbacks unset")
	}
	cfg.OnJobs([]harness.JobInfo{{ID: 1, Command: "sleep 1", State: "running"}})
	if ev := next(proto.TypeOf(&proto.Jobs{})); ev.Session != "s.2" {
		t.Errorf("the child's jobs: session %q", ev.Session)
	} else if j, _ := ev.Payload.(*proto.Jobs); len(j.Jobs) != 1 || j.Jobs[0].Command != "sleep 1" || j.Jobs[0].Agent != 0 {
		t.Errorf("the child's jobs: %+v", j)
	}
	host.QueuedEcho("s.2", "m-queued", "steer it")
	if ev := next(proto.TypeOf(&proto.UserEcho{})); ev.Session != "s.2" {
		t.Errorf("the queued tell: session %q", ev.Session)
	} else if echo, _ := ev.Payload.(*proto.UserEcho); echo.ID != "m-queued" || echo.Content != "steer it" || !echo.Queued {
		t.Errorf("the queued tell: %+v", echo)
	}
	host.Brief("s.2", "Discuss one item with the person: home.html.")
	if ev := next(proto.TypeOf(&proto.Notification{})); ev.Session != "s.2" {
		t.Errorf("the child's brief: session %q", ev.Session)
	} else if n, _ := ev.Payload.(*proto.Notification); n.Kind != proto.NoticeBrief || n.Text != "Discuss one item with the person: home.html." {
		t.Errorf("the child's brief: %+v", n)
	}
	host.TurnBegan("s.2", "fix the build")
	if ev := next(proto.TypeOf(&proto.UserEcho{})); ev.Session != "s.2" {
		t.Errorf("the child's message: session %q", ev.Session)
	}
	if ev := next(proto.TypeOf(&proto.Turn{})); ev.Session != "s.2" {
		t.Errorf("the child's turn state: session %q", ev.Session)
	}
	cfg.OnToken("hel")
	if ev := next(proto.TypeOf(&proto.Token{})); ev.Session != "s.2" {
		t.Errorf("the child's token: session %q", ev.Session)
	}
	cfg.OnMetaNote("idle_check", "the turn is idle")
	if ev := next(proto.TypeOf(&proto.Notification{})); ev.Session != "s.2" {
		t.Errorf("the child's meta note: session %q", ev.Session)
	} else if n, _ := ev.Payload.(*proto.Notification); n.Kind != "meta" || n.Tag != "idle_check" {
		t.Errorf("the child's meta note: kind %q tag %q", n.Kind, n.Tag)
	}
	host.TurnEnded("s.2", nil, agent.TurnResult{Reply: "built"}, nil, harness.ChildSpend{})
	if ev := next(proto.TypeOf(&proto.Message{})); ev.Session != "s.2" || ev.Payload.(*proto.Message).Content != "built" {
		t.Errorf("the child's reply: %+v", ev)
	}
	next(proto.TypeOf(&proto.Done{}))
	em.emit(&proto.Notification{Text: "the parent's"})
	if ev := next(proto.TypeOf(&proto.Notification{})); ev.Session != "s" {
		t.Errorf("the parent's event: session %q", ev.Session)
	}

	// A command for the child's id goes to the child handler, not to the
	// session's users; its question is answered there.
	frames := make(chan childFrame, 4)
	in.setChildFn(func(f childFrame) {
		if f.typ == "answer" {
			host.(*childHost).command(nil, f.id, f.n, f.typ, f.msg, f.ans, f.ctl, f.action)
			return
		}
		frames <- f
	})
	write := func(c proto.Command) {
		t.Helper()
		b, _ := json.Marshal(c)
		if _, err := inW.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	c := proto.NewCommand("", &proto.User{Content: "go on"})
	c.Session = "s.2"
	write(c)
	select {
	case f := <-frames:
		if f.id != "s.2" || f.n != 2 || f.typ != "user" || f.msg.content != "go on" {
			t.Errorf("frame %+v", f)
		}
	case m := <-in.users:
		t.Fatalf("the child's message reached the session's input: %+v", m)
	case <-testwait.After(t):
		t.Fatal("no frame")
	}
	// Another agent's message to the child (dund deliver): its sender's
	// address and words reach the child handler.
	c = proto.NewCommand("", &proto.PeerMsg{From: "s9", FromName: "ops:9", Text: "is it built?", Wake: true})
	c.Session = "s.2"
	write(c)
	select {
	case f := <-frames:
		if f.id != "s.2" || f.n != 2 || f.typ != "peer" || f.peer.From != "s9" || f.peer.FromName != "ops:9" || f.peer.Text != "is it built?" {
			t.Errorf("peer frame %+v", f)
		}
	case <-testwait.After(t):
		t.Fatal("no peer frame")
	}

	got := make(chan string, 1)
	go func() {
		v, _ := cfg.Ask(context.Background(), "Which?", []string{"a", "b"}, false, true, nil)
		got <- v
	}()
	ask := next(proto.TypeOf(&proto.Ask{}))
	if ask.Session != "s.2" {
		t.Errorf("the child's question: session %q", ask.Session)
	}
	a := proto.NewCommand("", &proto.Answer{Value: "b", AskID: ask.Payload.(*proto.Ask).AskID})
	a.Session = "s.2"
	write(a)
	select {
	case v := <-got:
		if v != "b" {
			t.Errorf("answer %q", v)
		}
	case <-testwait.After(t):
		t.Fatal("the child's question got no answer")
	}
}

// A hosted sub-agent's turn carries its own usage and spend on its own
// session — not only in the parent's meter — and a turn with no usage
// and no costed round carries neither.
func TestChildHost_TurnEndedEmitsChildUsageAndSpend(t *testing.T) {
	var buf bytes.Buffer
	em := &emitter{w: &buf, session: "s"}
	inR, inW := io.Pipe()
	defer inW.Close()
	host := newChildHost(em, newInputStreamFrom(inR), true)
	_ = inR

	lastUsage.mu.Lock()
	parentLast := lastUsage.last
	lastUsage.mu.Unlock()

	collect := func() []proto.Event {
		t.Helper()
		var out []proto.Event
		sc := bufio.NewScanner(&buf)
		for sc.Scan() {
			var ev proto.Event
			if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
				t.Fatalf("decode event: %v", err)
			}
			out = append(out, ev)
		}
		buf.Reset()
		return out
	}
	amount := func(v float64) *float64 { return &v }
	host.TurnEnded("s.2", nil, agent.TurnResult{Reply: "built",
		Usage: agent.TokenUsage{Total: 150, Active: 120, Cached: 50, Processed: 70, Generated: 30, Turns: 2}},
		nil, harness.ChildSpend{Amount: amount(0.25), Currency: "USD", Costed: 1})
	evs := collect()
	if len(evs) != 4 || evs[0].Type != proto.TypeOf(&proto.Message{}) ||
		evs[1].Type != proto.TypeOf(&proto.Usage{}) || evs[2].Type != proto.TypeOf(&proto.Spend{}) ||
		evs[3].Type != proto.TypeOf(&proto.Done{}) {
		t.Fatalf("events = %v, want message, usage, spend, done", evs)
	}
	for _, ev := range evs {
		if ev.Session != "s.2" {
			t.Errorf("%s: session %q, want s.2", ev.Type, ev.Session)
		}
	}
	u := evs[1].Payload.(*proto.Usage)
	if u.Total != 150 || u.Turns != 2 || u.Generated != 30 || u.TurnStats == nil ||
		u.TurnStats.Cost != 0.25 || u.TurnStats.Costed != 1 || u.Spend == nil ||
		u.Spend.LastTurn == nil || *u.Spend.LastTurn != 0.25 || u.Spend.Session == nil || *u.Spend.Session != 0.25 {
		t.Errorf("child usage = %+v (spend %+v)", u, u.Spend)
	}
	sp := evs[2].Payload.(*proto.Spend)
	if sp.Currency != "USD" || sp.LastTurn == nil || *sp.LastTurn != 0.25 || sp.Session == nil || *sp.Session != 0.25 ||
		sp.LastTurnCosted != 1 || sp.CostedCalls != 1 {
		t.Errorf("child spend = %+v", sp)
	}
	// The parent's tally is untouched: the child's turn did not move it.
	lastUsage.mu.Lock()
	if lastUsage.last != parentLast {
		t.Errorf("parent lastUsage moved by child turn: %+v -> %+v", parentLast, lastUsage.last)
	}
	lastUsage.mu.Unlock()

	// A second turn accumulates the child's own spend, last turn apart.
	host.TurnEnded("s.2", nil, agent.TurnResult{Reply: "again",
		Usage: agent.TokenUsage{Total: 200, Active: 150, Cached: 60, Processed: 90, Generated: 50, Turns: 3}},
		nil, harness.ChildSpend{Amount: amount(0.10), Currency: "USD", Costed: 2})
	evs = collect()
	if len(evs) != 4 {
		t.Fatalf("second turn events = %v", evs)
	}
	sp = evs[2].Payload.(*proto.Spend)
	if sp.Session == nil || *sp.Session != 0.35 || sp.LastTurn == nil || *sp.LastTurn != 0.10 ||
		sp.LastTurnCosted != 2 || sp.CostedCalls != 3 {
		t.Errorf("second child spend = %+v, want session 0.35 last 0.10", sp)
	}

	// A failed turn with no round and no costed round: error only.
	host.TurnEnded("s.2", nil, agent.TurnResult{}, errors.New("boom"), harness.ChildSpend{})
	evs = collect()
	if len(evs) != 1 || evs[0].Type != proto.TypeOf(&proto.Error{}) || evs[0].Session != "s.2" {
		t.Fatalf("failed empty turn events = %v, want one error", evs)
	}
}

// A mixed-currency turn must not present one currency's cumulative
// amount as a mixed Session total, and its per-currency amounts must
// still fold into the child's cumulative total.
func TestChildHost_ChildSpendMixedKeepsNoSingleSession(t *testing.T) {
	var buf bytes.Buffer
	em := &emitter{w: &buf, session: "s"}
	inR, inW := io.Pipe()
	defer inW.Close()
	host := newChildHost(em, newInputStreamFrom(inR), true)
	_ = inR
	collect := func() []proto.Event {
		t.Helper()
		var out []proto.Event
		sc := bufio.NewScanner(&buf)
		for sc.Scan() {
			var ev proto.Event
			if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
				t.Fatalf("decode event: %v", err)
			}
			out = append(out, ev)
		}
		buf.Reset()
		return out
	}
	amount := func(v float64) *float64 { return &v }
	usage := func(turns int) agent.TokenUsage { return agent.TokenUsage{Total: turns * 100, Turns: turns} }
	lastSpend := func(evs []proto.Event) *proto.Spend {
		t.Helper()
		for i := len(evs) - 1; i >= 0; i-- {
			if evs[i].Type == proto.TypeOf(&proto.Spend{}) {
				return evs[i].Payload.(*proto.Spend)
			}
		}
		t.Fatalf("no spend in %v", evs)
		return nil
	}

	host.TurnEnded("s.2", nil, agent.TurnResult{Reply: "one", Usage: usage(1)}, nil,
		harness.ChildSpend{Amount: amount(0.25), Currency: "USD", Costed: 1, By: map[string]float64{"USD": 0.25}})
	if sp := lastSpend(collect()); sp.Session == nil || *sp.Session != 0.25 || sp.Currency != "USD" || sp.Mixed {
		t.Fatalf("single-currency spend = %+v, want USD session 0.25", sp)
	}

	host.TurnEnded("s.2", nil, agent.TurnResult{Reply: "two", Usage: usage(2)}, nil,
		harness.ChildSpend{Currency: "mixed", Mixed: true, Costed: 2,
			By: map[string]float64{"USD": 0.10, "EUR": 0.50}})
	evs := collect()
	sp := lastSpend(evs)
	if sp.Currency != "mixed" || !sp.Mixed || sp.Session != nil || sp.LastTurn != nil ||
		sp.CostedCalls != 3 || sp.LastTurnCosted != 2 {
		t.Fatalf("mixed spend = %+v, want mixed, no session/last turn, costed 3", sp)
	}
	for _, ev := range evs {
		if ev.Type == proto.TypeOf(&proto.Usage{}) {
			if u := ev.Payload.(*proto.Usage); u.TurnStats == nil || !u.TurnStats.Mixed || u.TurnStats.Cost != 0 {
				t.Errorf("mixed usage TurnStats = %+v, want mixed with no single cost", u.TurnStats)
			}
		}
	}

	host.TurnEnded("s.2", nil, agent.TurnResult{Reply: "three", Usage: usage(3)}, nil,
		harness.ChildSpend{Amount: amount(0.05), Currency: "USD", Costed: 1, By: map[string]float64{"USD": 0.05}})
	if sp := lastSpend(collect()); sp.Currency != "mixed" || !sp.Mixed || sp.Session != nil ||
		sp.LastTurn == nil || *sp.LastTurn != 0.05 || sp.CostedCalls != 4 {
		t.Fatalf("post-mixed spend = %+v, want still mixed, last 0.05, costed 4", sp)
	}

	host.TurnEnded("s.3", nil, agent.TurnResult{Reply: "one", Usage: usage(1)}, nil,
		harness.ChildSpend{Amount: amount(0.25), Currency: "USD", Costed: 1})
	host.TurnEnded("s.3", nil, agent.TurnResult{Reply: "two", Usage: usage(2)}, nil,
		harness.ChildSpend{Currency: "mixed", Mixed: true, Costed: 1})
	if sp := lastSpend(collect()); sp.Currency != "mixed" || !sp.Mixed || sp.Session != nil || sp.CostedCalls != 2 {
		t.Fatalf("legacy mixed spend = %+v, want mixed with no session, costed 2", sp)
	}
}

// planChildRunner drives one parent turn that writes two sub steps to
// $DUN_PLAN and spawns a child on step 1 via dunctl; every later call
// (the parent's close and the child's turn) answers text. Calls are
// sequential in the parent turn, and the child starts only after the
// spawn returns, so the first two calls are the parent's.
type planChildRunner struct {
	mu sync.Mutex
	n  int
}

func (r *planChildRunner) ChatStream(context.Context, []llm.Message, []llm.ToolDef, *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.mu.Lock()
	r.n++
	n := r.n
	r.mu.Unlock()
	out := make(chan llm.StreamChunk, 2)
	call := func(name, args string) {
		tc := &llm.ToolCall{ID: "c" + strconv.Itoa(n), Type: "function"}
		tc.Function.Name, tc.Function.Arguments = name, args
		out <- llm.StreamChunk{ToolCall: tc}
	}
	switch n {
	case 1:
		call("bash", `{"command":"printf '\\n## 1 [ ] first step\\nagent: sub\\ndone when: x\\n## 2 [ ] second step\\nagent: sub\\ndone when: y\\n' >> \"$DUN_PLAN\""}`)
	case 2:
		call("bash", `{"command":"dunctl agent run --step 1"}`)
	default:
		out <- llm.StreamChunk{Content: "done"}
	}
	out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	close(out)
	return out, nil
}

// Composition: a /plan view on a hosted child's session goes through the
// input stream's child frame into childHost.command and comes back as a
// Plan event tagged with the child's id, carrying only the child's
// scoped plan; a non-view /plan action on the same session is declined
// on the child's session, never run against the parent's plan.
func TestChildHost_PlanViewThroughCommandIsChildScoped(t *testing.T) {
	evR, evW := io.Pipe()
	em := &emitter{w: evW, session: "s"}
	em.turn = newTurnTracker(em, func() *harness.Harness { return nil })
	inR, inW := io.Pipe()
	in := newInputStreamFrom(inR)
	host := newChildHost(em, in, false)

	events := make(chan proto.Event, 64)
	go func() {
		sc := bufio.NewScanner(evR)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var ev proto.Event
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				events <- ev
			}
		}
	}()
	next := func(typ string) proto.Event {
		t.Helper()
		deadline := testwait.After(t)
		for {
			select {
			case ev := <-events:
				if ev.Type == typ {
					return ev
				}
			case <-deadline:
				t.Fatalf("no %s event", typ)
			}
		}
	}

	// dunctl on PATH as this test binary (TestMain's argv0 guard), so
	// the parent's bash spawn reaches the harness's control socket.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	if err := os.Symlink(self, filepath.Join(binDir, "dunctl")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	ws := t.TempDir()
	h, err := harness.Start(context.Background(), harness.Config{
		Workspace: ws, Servers: []mcpserver.Server{}, Client: &planChildRunner{},
		Exec:        &harness.HostShell{Dir: ws},
		SessionFile: filepath.Join(t.TempDir(), "s.jsonl"), Host: host,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	// As main.go: every frame for a child id reaches childHost.command.
	in.setChildFn(func(f childFrame) {
		host.command(h, f.id, f.n, f.typ, f.msg, f.ans, f.ctl, f.action)
	})

	askDone := make(chan error, 1)
	go func() { _, err := h.Ask(context.Background(), "plan it"); askDone <- err }()
	// The spawn registers the child before dunctl's call returns, and
	// the parent's turn ends after it: the turn's end is the child's.
	if err := testwait.Recv(t, "the parent's turn", 0, askDone); err != nil {
		t.Fatalf("parent turn: %v", err)
	}
	if _, ok := h.ChildPlan(1); !ok {
		t.Fatalf("the child never spawned: agents=%+v plan=%+v tools=%v", h.Agents(), h.Plan(), h.ToolNames())
	}
	if got := h.Plan(); len(got.Rows) != 2 {
		t.Fatalf("parent plan rows = %+v, want both steps", got.Rows)
	}

	send := func(line string) {
		t.Helper()
		if _, err := inW.Write([]byte(line + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	send(`{"type":"control","id":"plan","action":"view","session":"s.1"}`)
	ev := next(proto.TypeOf(&proto.Plan{}))
	if ev.Session != "s.1" {
		t.Errorf("plan event session %q, want s.1", ev.Session)
	}
	if p, _ := ev.Payload.(*proto.Plan); p == nil || len(p.Rows) != 1 || p.Rows[0].ID != "1" || p.Total != 1 {
		t.Errorf("child plan event = %+v, want only step 1", ev.Payload)
	}

	send(`{"type":"control","id":"plan","action":"approve","session":"s.1"}`)
	ev = next(proto.TypeOf(&proto.Error{}))
	if ev.Session != "s.1" {
		t.Errorf("decline session %q, want s.1", ev.Session)
	}
	if e, _ := ev.Payload.(*proto.Error); e == nil || !strings.Contains(e.Error, "/plan approve is its parent") {
		t.Errorf("decline = %+v, want the parent-session refusal", ev.Payload)
	}
	if got := h.Plan(); len(got.Rows) != 2 || got.Approved {
		t.Errorf("parent plan after a child's /plan approve = %+v, want unchanged", got)
	}
}
