package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/mcpserver"
)

const testSettle = 60 * time.Millisecond

// noSettleFire is a settle delay no test outlasts: the timer is armed but
// never fires on its own. A test that checks the armed state uses it, or
// fires the timer itself (fireSettle); with testSettle, a check later than
// 60ms after Ask returned saw it fired and failed in the full suite
// (i_1m7wrk2258xqmd21et9g32, 2026-12-07).
func noSettleFire(c *Config) { c.SettleDelay = time.Hour }

// fireSettle runs the armed timer's callback now, as if its delay ran out.
func fireSettle(h *Harness) {
	h.settle.mu.Lock()
	g := h.settle.gen
	h.settle.mu.Unlock()
	h.settleFire(g)
}

// startSettle starts a scripted root harness with a short settle delay.
func startSettle(t *testing.T, r *scriptRunner, sessionFile string, mut func(*Config)) *Harness {
	t.Helper()
	testHome(t)
	dir := t.TempDir()
	if sessionFile == "" {
		sessionFile = testSessionFile(t, dir)
	}
	cfg := Config{Workspace: dir, Servers: []mcpserver.Server{}, Client: r, SessionFile: sessionFile, SettleDelay: testSettle}
	if mut != nil {
		mut(&cfg)
	}
	h, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h
}

func settleArmed(h *Harness) bool {
	h.settle.mu.Lock()
	defer h.settle.mu.Unlock()
	return h.settle.armed
}

func settleQueued(h *Harness) int {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	n := 0
	for _, q := range h.queue {
		if q.tag == settleTag {
			n++
		}
	}
	return n
}

// planNode adds a plan node and sets it as set says: open work a settle
// reviews (settleOpen). It returns the node's id.
func planNode(t *testing.T, h *Harness, set func(n *taskgraph.Node) taskgraph.Status) string {
	t.Helper()
	var id string
	err := planStore{h}.Update(context.Background(), func(g *taskgraph.Graph) error {
		n, err := g.Add(taskgraph.Node{Title: "the step", DoneWhen: "x"})
		if err != nil {
			return err
		}
		id = n.ID
		if to := set(n); to != "" {
			return g.SetStatus(id, to, "which database?")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// openWork leaves a blocked node: open, and not listed by the turn-end
// check (idlecheck.go), so it adds no round to a script.
func openWork(t *testing.T, h *Harness) string {
	t.Helper()
	return planNode(t, h, func(*taskgraph.Node) taskgraph.Status { return taskgraph.Blocked })
}

// A user turn with a tool call arms the timer when work is open; a turn
// that only answers does not.
func TestSettle_ArmsOnlyAfterToolTurn(t *testing.T) {
	r := &scriptRunner{rounds: []roundFn{textRound("hi"), toolRound("c1", "x"), textRound("done")}}
	h := startSettle(t, r, "", noSettleFire)
	openWork(t, h)
	if _, err := h.Ask(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	if settleArmed(h) {
		t.Error("armed after a turn with no tool call")
	}
	if _, err := h.Ask(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	if !settleArmed(h) {
		t.Error("not armed after a turn that used a tool")
	}
}

// A user message cancels the timer and takes back a queued prompt.
func TestSettle_UserMessageCancels(t *testing.T) {
	r := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done")}}
	h := startSettle(t, r, "", nil)
	openWork(t, h)
	if _, err := h.Ask(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	h.Say("one more thing")
	if settleArmed(h) {
		t.Fatal("Say left the timer armed")
	}
	time.Sleep(3 * testSettle)
	if n := settleQueued(h); n != 0 {
		t.Errorf("a cancelled timer queued %d prompts", n)
	}
	if _, err := os.Stat(settleFile(h.cfg.SessionFile)); err == nil {
		t.Error("the owed-settle sidecar survived the user's reply")
	}
}

// /clear (Reset) cancels an armed settle: it must not prompt the empty session.
func TestSettle_ResetCancels(t *testing.T) {
	r := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done")}}
	h := startSettle(t, r, "", nil)
	openWork(t, h)
	if _, err := h.Ask(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	h.Reset()
	if settleArmed(h) {
		t.Fatal("Reset left the timer armed")
	}
	time.Sleep(3 * testSettle)
	if n := settleQueued(h); n != 0 {
		t.Errorf("a timer armed before Reset queued %d prompts", n)
	}
	if _, err := os.Stat(settleFile(h.cfg.SessionFile)); err == nil {
		t.Error("the owed-settle sidecar survived Reset")
	}
}

// Presence restarts the delay: with pings the prompt comes later than without.
func TestSettle_PresenceRestartsTimer(t *testing.T) {
	r := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done")}}
	h := startSettle(t, r, "", func(c *Config) { c.SettleDelay = 150 * time.Millisecond })
	openWork(t, h)
	start := time.Now()
	if _, err := h.Ask(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		time.Sleep(70 * time.Millisecond)
		h.SettlePresence()
	}
	if settleQueued(h) != 0 {
		t.Fatalf("fired %v after the turn, despite pings every 70ms of a 150ms delay", time.Since(start))
	}
	select {
	case <-h.Wake():
	case <-time.After(2 * time.Second):
		t.Fatal("never fired after the pings stopped")
	}
	if got := time.Since(start); got < 300*time.Millisecond {
		t.Errorf("fired at %v: the pings did not move it", got)
	}
}

// The walk-away, end to end at the harness level: a person turn that used
// tools leaves open work, no presence follows, and the settle prompt is
// queued when the delay runs out — not a moment before. The delay is longer
// than the 60ms testSettle so the not-yet check (at a quarter of the window)
// cannot be overtaken on a loaded machine: a stall would have to outlast
// three quarters of the window, more room than the 150ms pings test above.
// The wait for the fire is bounded at ten times the delay, so a settle that
// never fires fails the test instead of hanging it.
func TestSettle_DelayPrecision(t *testing.T) {
	const delay = 400 * time.Millisecond
	r := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done")}}
	h := startSettle(t, r, "", func(c *Config) { c.SettleDelay = delay })
	openWork(t, h)
	if _, err := h.Ask(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	// Not queued before the delay runs out.
	time.Sleep(delay / 4)
	if n := settleQueued(h); n != 0 {
		t.Fatalf("queued %d settle prompt(s) before the %v delay ran out", n, delay)
	}
	if n := len(h.Wake()); n != 0 {
		t.Fatalf("%d wake(s) before the %v delay ran out, want 0", n, delay)
	}
	// Queued, and the driver woken, once it has.
	select {
	case <-h.Wake():
	case <-time.After(10 * delay):
		t.Fatal("the delay ran out and the driver was never woken")
	}
	if n := settleQueued(h); n != 1 {
		t.Errorf("queued %d settle prompts, want 1", n)
	}
}

// Firing queues exactly one prompt and wakes; the settle turn reads it, answers,
// and does not arm another.
func TestSettle_FiresOnceAndDoesNotRearm(t *testing.T) {
	r := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done"), toolRound("c2", "x"), textRound("status: done")}}
	h := startSettle(t, r, "", nil)
	openWork(t, h)
	if _, err := h.Ask(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.Wake():
	case <-time.After(2 * time.Second):
		t.Fatal("no wake")
	}
	if n := settleQueued(h); n != 1 {
		t.Fatalf("queued %d settle prompts, want 1", n)
	}
	if h.Pending() == 0 {
		t.Error("the prompt would not start a turn")
	}
	res, err := h.Continue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Reply != "status: done" {
		t.Errorf("reply %q", res.Reply)
	}
	r.mu.Lock()
	sent := sentText(r.sent[2])
	r.mu.Unlock()
	if !strings.Contains(sent, "[settle] The user has been away") || !strings.Contains(sent, "Open now: blocked node(s) 1.") {
		t.Errorf("the settle turn's request lacks the prompt:\n%s", sent)
	}
	// That turn used a tool too; it must not arm.
	time.Sleep(3 * testSettle)
	if settleArmed(h) || settleQueued(h) != 0 || len(h.Wake()) != 0 {
		t.Error("the settle turn armed another settle")
	}
	if _, err := os.Stat(settleFile(h.cfg.SessionFile)); err == nil {
		t.Error("the sidecar says a settle is owed after it finished")
	}
}

// A person's message delivered by a Continue (typed mid-turn, published by
// the continuation) makes that Continue the person's turn: one that used
// tools arms the settle, as an Ask would. i_1m6wcq3zqank88eyxjjnbp gap 1.
func TestSettle_ContinueDeliveredMessageArms(t *testing.T) {
	r := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done")}}
	h := startSettle(t, r, "", noSettleFire)
	openWork(t, h)
	h.Say("one more thing") // typed while a turn ran; this Continue delivers it
	if _, err := h.Continue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !settleArmed(h) {
		t.Error("not armed after the person's Continue-delivered turn used a tool")
	}
	if _, err := os.Stat(settleFile(h.cfg.SessionFile)); err != nil {
		t.Error("no owed-settle sidecar after arming")
	}
}

// A person's message lifted into a tool result of an automatic Continue (a
// job's wake turn) was delivered by that turn: it arms too.
func TestSettle_MessageLiftedIntoAutoContinueArms(t *testing.T) {
	var h *Harness
	say := func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
		h.Say("also fix the docs") // typed mid-turn: rides the tool result
		tc := &llm.ToolCall{ID: "c1", Type: "function"}
		tc.Function.Name, tc.Function.Arguments = "bash", `{"command":"true"}`
		out <- llm.StreamChunk{ToolCall: tc}
		out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	}
	r := &scriptRunner{rounds: []roundFn{say, textRound("done")}}
	h = startSettle(t, r, "", noSettleFire)
	openWork(t, h)
	h.Notify("[job 1 finished]")
	if _, err := h.Continue(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	lifted := strings.Contains(sentText(r.sent[1]), "also fix the docs")
	r.mu.Unlock()
	if !lifted {
		t.Fatal("the message did not ride the turn")
	}
	if !settleArmed(h) {
		t.Error("not armed after an automatic turn delivered the person's message")
	}
}

// The settle turn that the person's message reaches mid-turn arms the next
// settle, and that one stays owed: finishing the settle turn does not
// clear the sidecar the new one wrote.
func TestSettle_MessageDuringSettleTurnRearms(t *testing.T) {
	var h *Harness
	say := func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
		h.Say("I'm back: and the tests?")
		tc := &llm.ToolCall{ID: "c2", Type: "function"}
		tc.Function.Name, tc.Function.Arguments = "bash", `{"command":"true"}`
		out <- llm.StreamChunk{ToolCall: tc}
		out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	}
	r := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done"), say, textRound("status")}}
	h = startSettle(t, r, "", nil)
	openWork(t, h)
	if _, err := h.Ask(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.Wake():
	case <-time.After(2 * time.Second):
		t.Fatal("no wake")
	}
	h.settle.mu.Lock()
	h.cfg.SettleDelay = time.Hour // the settle this turn arms must not fire before the check
	h.settle.mu.Unlock()
	if _, err := h.Continue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !settleArmed(h) {
		t.Error("the person's message in the settle turn did not arm the next settle")
	}
	if _, err := os.Stat(settleFile(h.cfg.SessionFile)); err != nil {
		t.Error("the settle turn's end cleared the sidecar the new settle wrote")
	}
}

// An automatic Continue with no message of the person's does not arm.
func TestSettle_AutoContinueDoesNotArm(t *testing.T) {
	r := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done")}}
	h := startSettle(t, r, "", noSettleFire)
	openWork(t, h)
	h.Notify("[job 1 finished]")
	if _, err := h.Continue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if settleArmed(h) {
		t.Error("an automatic turn armed the settle")
	}
}

// Never on top of a running turn: the timer starts again instead.
func TestSettle_NotDuringATurn(t *testing.T) {
	r := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done")}}
	h := startSettle(t, r, "", noSettleFire)
	openWork(t, h)
	if _, err := h.Ask(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	h.settle.mu.Lock()
	h.settle.turns++ // a job's wake turn is running
	h.settle.mu.Unlock()
	fireSettle(h)
	if settleQueued(h) != 0 || !settleArmed(h) {
		t.Fatalf("fired during a turn (queued %d, armed %v)", settleQueued(h), settleArmed(h))
	}
	h.settle.mu.Lock()
	h.settle.turns--
	h.settle.mu.Unlock()
	fireSettle(h) // the restarted timer's delay ran out
	if settleQueued(h) != 1 || settleArmed(h) {
		t.Fatalf("did not fire once the turn ended (queued %d, armed %v)", settleQueued(h), settleArmed(h))
	}
	select {
	case <-h.Wake():
	default:
		t.Fatal("fired without waking the driver")
	}
}

// Only the main agent, only interactive.
func TestSettle_NeverForChildOrNonInteractive(t *testing.T) {
	ask := func(h *Harness) {
		t.Helper()
		if _, err := h.Ask(context.Background(), "work"); err != nil {
			t.Fatal(err)
		}
	}
	tools := func() *scriptRunner {
		return &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done")}}
	}
	ni := startSettle(t, tools(), "", func(c *Config) { c.NonInteractive = true })
	openWork(t, ni)
	ask(ni)
	if settleArmed(ni) {
		t.Error("armed under --non-interactive")
	}
	child := startSettle(t, tools(), "", nil)
	openWork(t, child)
	setParent(child, &Harness{})
	ask(child)
	if settleArmed(child) {
		t.Error("armed for a child")
	}
	off := startSettle(t, tools(), "", func(c *Config) { c.SettleDelay = -1 })
	openWork(t, off)
	ask(off)
	if settleArmed(off) {
		t.Error("armed with the delay off")
	}
}

func TestSettleDelay_FlagEnvDefault(t *testing.T) {
	t.Setenv("DUN_SETTLE_DELAY", "")
	h := &Harness{}
	if got := h.settleDelay(); got != 2*time.Minute {
		t.Errorf("default %v", got)
	}
	t.Setenv("DUN_SETTLE_DELAY", "45s")
	if got := h.settleDelay(); got != 45*time.Second {
		t.Errorf("env %v", got)
	}
	t.Setenv("DUN_SETTLE_DELAY", "0")
	if got := h.settleDelay(); got != 0 {
		t.Errorf("env 0 %v", got)
	}
	h.cfg.SettleDelay = 5 * time.Second
	if got := h.settleDelay(); got != 5*time.Second {
		t.Errorf("config %v", got)
	}
	h.cfg.SettleDelay = -1
	if got := h.settleDelay(); got != 0 {
		t.Errorf("off %v", got)
	}
}

// The settle prompt leaves the history at the next user turn; the settle
// turn's own reply stays.
func TestSettle_PromptDroppedReplyStays(t *testing.T) {
	r := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done"), textRound("status: all done")}}
	h := startSettle(t, r, "", nil)
	openWork(t, h)
	if _, err := h.Ask(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	<-h.Wake()
	if _, err := h.Continue(context.Background()); err != nil {
		t.Fatal(err)
	}
	has := func(f func(agent.Entry) bool) bool {
		for _, e := range entries(t, h) {
			if f(e) {
				return true
			}
		}
		return false
	}
	if !has(func(e agent.Entry) bool { return e.Tag == settleTag }) {
		t.Fatal("the prompt is not in the history during its own turn")
	}
	if _, err := h.Ask(context.Background(), "next"); err != nil {
		t.Fatal(err)
	}
	if has(func(e agent.Entry) bool { return e.Tag == settleTag || strings.Contains(e.Content, "has been away") }) {
		t.Error("the settle prompt survived the next user turn")
	}
	if !has(func(e agent.Entry) bool { return e.Kind == agent.KindAssistant && e.Content == "status: all done" }) {
		t.Error("the settle report was dropped with its prompt")
	}
}

// A settle owed when the session stopped: the first user turn after the
// resume carries one line, once, and costs no request of its own.
func TestSettle_OwedAcrossResume(t *testing.T) {
	sf := filepath.Join(t.TempDir(), "s.jsonl")
	r1 := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done")}}
	h1 := startSettle(t, r1, sf, func(c *Config) { c.SettleDelay = time.Hour })
	openWork(t, h1)
	if _, err := h1.Ask(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	h1.Close()
	if _, err := os.Stat(settleFile(sf)); err != nil {
		t.Fatalf("no sidecar after stopping with a settle owed: %v", err)
	}

	r2 := &scriptRunner{}
	h2 := startSettle(t, r2, sf, func(c *Config) { c.SettleDelay = time.Hour })
	if _, err := h2.Ask(context.Background(), "back again"); err != nil {
		t.Fatal(err)
	}
	if n := r2.calls(); n != 1 {
		t.Errorf("the note cost %d requests, want the turn's one", n)
	}
	r2.mu.Lock()
	first := sentText(r2.sent[0])
	r2.mu.Unlock()
	if strings.Count(first, settleResumeNote) != 1 {
		t.Errorf("the first turn has the note %d times:\n%s", strings.Count(first, settleResumeNote), first)
	}
	if _, err := h2.Ask(context.Background(), "and again"); err != nil {
		t.Fatal(err)
	}
	// The note is queued once: nothing is owed after the first turn.
	if h2.settle.resumeOwed || h2.settle.resumeNow {
		t.Error("the note is still owed after the first turn")
	}
	if _, err := os.Stat(settleFile(sf)); err == nil {
		t.Error("the sidecar outlived the user's reply")
	}
}

// Two edits of one node leave one queued board ("plan", the latest state) and
// one queued event note (the user's latest edit), not a pile of either.
func TestPlanBoard_OneKeyedAside(t *testing.T) {
	h := planHarness(t, false)
	planCall(t, h, "plan_add", `{"title":"parse the file","done_when":"x"}`)
	ctx := context.Background()
	h.queue = nil
	if _, err := h.PlanCmd(ctx, "edit 1 title Parse it"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.PlanCmd(ctx, "edit 1 title Parse it fast"); err != nil {
		t.Fatal(err)
	}
	q := queuedTexts(h)
	if len(q) != 2 || !strings.HasPrefix(q[0], "[plan] ") || !strings.Contains(q[0], "Parse it fast") {
		t.Fatalf("queued: %q", q)
	}
	if h.queue[0].key != "plan" || h.queue[0].kind != queuedAside {
		t.Errorf("the board is not a keyed aside: %+v", h.queue[0])
	}
	if !strings.Contains(q[1], "The user changed node 1's title to: Parse it fast") || h.queue[1].kind != queuedAside {
		t.Errorf("the user's edit is not said, or not the latest: %q", q[1])
	}
}

// A drop is an event the board cannot show (the node just disappears from
// it): the main agent is told, with what waits on the dropped node.
func TestPlanBoard_DropSaysWhatWaits(t *testing.T) {
	h := planHarness(t, false)
	planCall(t, h, "plan_add", `{"title":"a","done_when":"x"}`)
	planCall(t, h, "plan_add", `{"title":"b","done_when":"x","needs":["1"]}`)
	h.queue = nil
	if _, err := h.PlanCmd(context.Background(), "drop 1 wrong way"); err != nil {
		t.Fatal(err)
	}
	q := strings.Join(queuedTexts(h), "\n")
	if !strings.Contains(q, "The user dropped node 1 (wrong way). 1 node(s) wait on it") {
		t.Errorf("the drop and what waits on it are not said: %q", q)
	}
}

// A tool turn that leaves nothing open arms no settle (Carl 2026-12-09):
// no plan, then a plan whose nodes are all closed.
func TestSettle_NothingOpenArmsNothing(t *testing.T) {
	r := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done"), toolRound("c2", "x"), textRound("done")}}
	h := startSettle(t, r, "", noSettleFire)
	if _, err := h.Ask(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	if settleArmed(h) {
		t.Error("armed after a tool turn with no plan and nothing queued")
	}
	planNode(t, h, func(*taskgraph.Node) taskgraph.Status { return taskgraph.Dropped })
	if _, err := h.Ask(context.Background(), "more"); err != nil {
		t.Fatal(err)
	}
	if settleArmed(h) {
		t.Error("armed with every plan node closed")
	}
	if _, err := os.Stat(settleFile(h.cfg.SessionFile)); err == nil {
		t.Error("a settle is owed with nothing open")
	}
}

// A stalled plan (a node doing whose child is gone) arms the settle, and its
// prompt says what is open.
func TestSettle_StalledPlanFires(t *testing.T) {
	r := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done")}}
	h := startSettle(t, r, "", noSettleFire)
	planNode(t, h, func(n *taskgraph.Node) taskgraph.Status {
		n.Owner = planOwner(7) // no such child: no one works it
		return taskgraph.Doing
	})
	if _, err := h.Ask(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	if !settleArmed(h) {
		t.Fatal("not armed with a stalled node")
	}
	fireSettle(h)
	q := queuedTexts(h)
	if settleQueued(h) != 1 || !strings.Contains(strings.Join(q, "\n"), "Open now: plan node(s) 1 with no one working them.") {
		t.Fatalf("queued: %q", q)
	}
}

// Open work is checked again as the timer fires: closed meanwhile, no
// wake and nothing owed; still eligible, so a later turn that leaves work
// open arms it again.
func TestSettle_FireChecksAgain(t *testing.T) {
	r := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done"), textRound("noted")}}
	h := startSettle(t, r, "", noSettleFire)
	id := openWork(t, h)
	if _, err := h.Ask(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	if !settleArmed(h) {
		t.Fatal("not armed")
	}
	if err := (planStore{h}).Update(context.Background(), func(g *taskgraph.Graph) error {
		return g.SetStatus(id, taskgraph.Dropped, "decided")
	}); err != nil {
		t.Fatal(err)
	}
	fireSettle(h)
	if settleQueued(h) != 0 || settleArmed(h) || len(h.Wake()) != 0 {
		t.Fatal("fired with nothing open")
	}
	if _, err := os.Stat(settleFile(h.cfg.SessionFile)); err == nil {
		t.Error("still owed after standing down")
	}
	openWork(t, h)
	if err := wakeTurn(h, "[job 1 finished]"); err != nil {
		t.Fatal(err)
	}
	if !settleArmed(h) {
		t.Error("an eligible session's turn left work open and did not arm")
	}
}

// News queued that no turn has read is open work.
func TestSettle_UnreadIsOpen(t *testing.T) {
	h := startSettle(t, &scriptRunner{}, "", noSettleFire)
	if got := h.settleOpen(); got != "" {
		t.Fatalf("open with nothing: %q", got)
	}
	h.Notify("[job 1 finished]")
	if got := h.settleOpen(); got != "1 report(s) not read yet" {
		t.Errorf("open: %q", got)
	}
}

// A settle turn starts no /until run (Carl 2026-12-09); the person's next
// message does.
func TestSettle_TurnStartsNoUntilRun(t *testing.T) {
	r := &scriptRunner{rounds: []roundFn{toolRound("c1", "x"), textRound("done"), textRound("status"), textRound("ok")}}
	h := startSettle(t, r, "", noSettleFire)
	openWork(t, h)
	if _, err := h.Ask(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.UntilCmd("turns 3"); err != nil {
		t.Fatal(err)
	}
	fireSettle(h)
	if settleQueued(h) != 1 {
		t.Fatal("no settle")
	}
	if _, err := h.Continue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if u := h.Until(); u.Running {
		t.Fatalf("the settle turn started a run: %+v", u)
	}
	if _, err := h.Ask(context.Background(), "next"); err != nil {
		t.Fatal(err)
	}
	if u := h.Until(); !u.Running {
		t.Errorf("the person's message started no run: %+v", u)
	}
}

// The ask node (proto.AskTag), doing until someone closes it, is not open
// work: the quiet wake does not fire on it, and /until's plan counts skip it
// (Carl 2026-12-09: every session ended "left open: Current ask (doing)").
func TestSettle_AskNodeIsNotOpen(t *testing.T) {
	h := startSettle(t, &scriptRunner{}, "", noSettleFire)
	h.planAsk(context.Background(), foldAsk{id: "m1", text: "fix the build"})
	if got := h.settleOpen(); got != "" {
		t.Errorf("settleOpen with only the ask node: %q", got)
	}
	if open, ready := h.untilPlanCounts(context.Background()); open != 0 || ready != 0 {
		t.Errorf("untilPlanCounts = %d, %d; want 0, 0", open, ready)
	}
}
