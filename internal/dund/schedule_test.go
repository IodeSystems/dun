package dund

import (
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/iodesystems/dun/internal/trigger"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// TestSchedCronLoop is the composition test for a cron loop: /loop's add
// through the Service asks dund for the first instant the expression names;
// the minute tick fires it at a named minute; the gate runs before the
// action and the action only when the gate exits 0; the next instant is
// recomputed from the expression after each run, keeping the expression's
// wall-clock minutes across a sleep and across a DST change.
func TestSchedCronLoop(t *testing.T) {
	// --- the engine's half: an add through the Service ---
	svc, sp, _ := newSvc(t)
	a, _ := svc.Create(alice, t.TempDir(), nil, "")
	rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now(), Cron: "42 * * * *", Text: "standup"})
	if rep.Error != "" {
		t.Fatalf("add: %s", rep.Error)
	}
	e := rep.Sched.Entry
	if e.Cron != "42 * * * *" || e.Every != 0 || !e.Loop() {
		t.Fatalf("entry %+v", e)
	}
	if e.At.Minute() != 42 || !e.At.After(time.Now()) {
		t.Errorf("first instant %v, want the next :42", e.At)
	}
	if rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now(), Cron: "42 * * * *", Every: time.Minute, Text: "both"}); rep.Error == "" {
		t.Errorf("an interval and a cron together were accepted")
	}
	if rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now(), Cron: "99 * * * *", Text: "bad"}); rep.Error == "" {
		t.Errorf("a bad expression was accepted")
	}
	// An expression that names no instant at all (February 30th) is
	// refused at add, not stored to be dropped at its first tick.
	if rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now(), Cron: "0 0 30 2 *", Text: "never"}); rep.Error == "" {
		t.Errorf("a cron naming no instant was accepted")
	}

	// --- dund's half: the tick, the gate, the recomputation ---
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err) // time/tzdata is imported, so a named zone is always there
	}
	// A minute before 01:30 on March 8 2026, the day New York's clocks jump
	// from 02:00 to 03:00: the expression below names a minute that does
	// not exist that day.
	clk := &fakeClock{t: time.Date(2026, 3, 8, 1, 29, 0, 0, ny)}
	sc, err := loadScheduler(filepath.Join(t.TempDir(), "schedule.json"), clk.now)
	if err != nil {
		t.Fatal(err)
	}
	var got []schedEntry
	sc.deliver = func(e schedEntry) error { got = append(got, e); return nil }
	pass := false
	runs := 0
	sc.spawn = func(f func()) { f() }
	sc.gate = func(e schedEntry, _ time.Duration) gateResult {
		runs++
		if pass {
			return gateResult{run: proto.GateRun{At: clk.now(), First: "ok"}, block: "Gate output (exit 0):\nok"}
		}
		return gateResult{run: proto.GateRun{At: clk.now(), Exit: 1, First: "no"}}
	}
	le := msg(alice, "s1", time.Date(2026, 3, 9, 2, 30, 0, 0, ny), "nightly report")
	le.Cron, le.Gate = "30 2 * * *", "make check"
	l := sc.add(le)

	// The tick reaches 02:30 on March 9 — the first named minute after the
	// gap swallowed March 8's. The gate runs (closed): the action is held,
	// counted, and the loop moves to the next named minute, not an interval.
	clk.t = time.Date(2026, 3, 9, 2, 30, 0, 0, ny)
	sc.fireDue() // runs the gate
	sc.fireDue() // the gate's answer is looked at
	if runs != 1 || len(got) != 0 {
		t.Fatalf("closed gate: gate runs %d, delivered %d", runs, len(got))
	}
	cur, _ := sc.get(alice, l.ID)
	if cur.Gated != 1 || cur.Iteration != 0 {
		t.Fatalf("after the closed gate: %+v", cur)
	}
	if want := time.Date(2026, 3, 10, 2, 30, 0, 0, ny); !cur.At.Equal(want) {
		t.Errorf("next %v, want %v", cur.At, want)
	}

	// An open gate fires the action, and the run recomputes the next
	// instant from the expression.
	pass = true
	clk.t = time.Date(2026, 3, 10, 2, 30, 0, 0, ny)
	sc.fireDue() // runs the gate
	if len(got) != 0 {
		t.Fatal("fired before the gate's result was looked at")
	}
	sc.fireDue() // fires
	if len(got) != 1 {
		t.Fatalf("open gate: delivered %d", len(got))
	}
	if cur, _ := sc.get(alice, l.ID); cur.Iteration != 1 || cur.Gated != 0 {
		t.Fatalf("after firing: %+v", cur)
	}

	// A sleep of two days: the tick finds the instant past, fires once —
	// no burst — and the next instant is still the expression's minute.
	clk.add(48 * time.Hour)
	if f := sc.fireDue(); len(f) != 0 {
		t.Fatalf("sleep: nothing was due to fire inline: %v", texts(f))
	}
	sc.fireDue() // runs the gate
	sc.fireDue() // fires
	if len(got) != 2 {
		t.Fatalf("after the sleep: delivered %d", len(got))
	}
	cur, _ = sc.get(alice, l.ID)
	if cur.Iteration != 2 {
		t.Fatalf("after the sleep: %+v", cur)
	}
	// March 10 02:30 EDT + 48h is March 12 02:30 EDT; the entry fired at
	// the first tick past its instant and moved to the next named minute,
	// March 13 02:30 — the expression's wall-clock minute kept across the
	// sleep, and across the DST change that began on March 8.
	if want := time.Date(2026, 3, 13, 2, 30, 0, 0, ny); !cur.At.Equal(want) {
		t.Errorf("after the sleep: next %v, want %v", cur.At, want)
	}
}

// TestSchedIdleLoop is the composition test for the idle loop: /loop's add
// through the Service asks dund for a loop with no firing time of its own;
// the minute tick fires it once its session has been out of a turn for its
// after (nil or 0: as soon as a turn ends) and no child of it is running or
// waiting; the gate, if any, runs before the action, and the action only
// runs when the gate exits 0.
func TestSchedIdleLoop(t *testing.T) {
	// --- the predicate: the session's own idleness ---
	ses := &session{turnEndedAt: time.Now().Add(-5 * time.Minute)}
	if !ses.loopIdle(0, time.Time{}) {
		t.Error("a session out of a turn is idle at after 0")
	}
	if ses.loopIdle(10*time.Minute, time.Time{}) {
		t.Error("idle at after 10m, 5m out of a turn")
	}
	if !ses.loopIdle(5*time.Minute, time.Time{}) { // at, not past
		t.Error("not idle at exactly the after")
	}
	ses.inTurn = true
	if ses.loopIdle(0, time.Time{}) {
		t.Error("idle in a turn")
	}
	ses.inTurn, ses.asking = false, true
	if ses.loopIdle(0, time.Time{}) {
		t.Error("idle with a question open")
	}
	ses.asking = false
	ses.agents = []proto.AgentInfo{{ID: 2, State: "running", Prompt: "fix the build"}}
	if ses.loopIdle(0, time.Time{}) {
		t.Error("idle with a child running")
	}
	ses.agents = []proto.AgentInfo{{ID: 2, State: proto.AgentWaitingJob, Prompt: "fix the build"}}
	if ses.loopIdle(0, time.Time{}) {
		t.Error("idle with a child waiting on its jobs")
	}
	ses.agents = []proto.AgentInfo{{ID: 2, State: "idle", Prompt: "fix the build"}}
	if !ses.loopIdle(0, time.Time{}) {
		t.Error("not idle with a child that settled")
	}
	// A prompt loop's last firing started a turn: until a turn has ended
	// since that firing, the loop is not idle, however long ago the last
	// one ended (a slow engine start must not fire it twice).
	if ses.loopIdle(0, time.Now()) {
		t.Error("idle before the last firing's turn ended")
	}
	if !ses.loopIdle(0, time.Now().Add(-10*time.Minute)) {
		t.Error("not idle with a turn ended since the last firing")
	}
	// A session with no turn and no event — every session a restarted
	// dund loads — is not idle at the first look: the clock starts there.
	fresh := &session{}
	if fresh.loopIdle(0, time.Time{}) {
		t.Error("a freshly loaded session is idle at once: a restart fires every idle loop")
	}
	if fresh.turnEndedAt.IsZero() {
		t.Error("the first look started no clock")
	}
	if !fresh.loopIdle(0, time.Time{}) {
		t.Error("not idle once the clock has started, at after 0")
	}
	if fresh.loopIdle(time.Hour, time.Time{}) {
		t.Error("idle at after 1h, the clock just started")
	}

	// --- the tick: the predicate, the gate, the cooldown ---
	sc, clk, got := newSched(t)
	after := 10 * time.Minute
	idle := false
	var asked []time.Duration
	var endedAfter time.Time
	sc.idle = func(_ string, a time.Duration, ea time.Time) bool {
		asked = append(asked, a)
		endedAfter = ea
		return idle
	}
	pass := false
	runs := 0
	sc.spawn = func(f func()) { f() }
	sc.gate = func(e schedEntry, _ time.Duration) gateResult {
		runs++
		if pass {
			return gateResult{run: proto.GateRun{At: clk.now(), First: "ok"}, block: "Gate output (exit 0):\nok"}
		}
		return gateResult{run: proto.GateRun{At: clk.now(), Exit: 1, First: "no"}}
	}
	e := msg(alice, "s1", time.Time{}, "check the queue")
	e.Idle, e.Gate = &after, "test -s queue.txt"
	l := sc.add(e)

	// The session is not idle: nothing fires, and the after is the one asked.
	sc.fireDue()
	if len(*got) != 0 || len(asked) != 1 || asked[0] != after {
		t.Fatalf("not idle: delivered %q, asked %v", texts(*got), asked)
	}

	// Idle with the gate closed: the gate runs before the action, which is
	// held and counted, and the loop waits out its retry before the next
	// look (selfPaceDefault: an idle loop has no pace of its own).
	idle = true
	sc.fireDue() // runs the gate
	sc.fireDue() // the gate's answer is looked at
	if runs != 1 || len(*got) != 0 {
		t.Fatalf("closed gate: gate runs %d, delivered %d", runs, len(*got))
	}
	if cur, _ := sc.get(alice, l.ID); cur.Gated != 1 || cur.Iteration != 0 || !cur.At.Equal(clk.now().Add(selfPaceDefault)) {
		t.Fatalf("after the closed gate: %+v", cur)
	}

	// An open gate: the run goes only when the gate exits 0, and its
	// output rides in the firing.
	pass = true
	clk.add(selfPaceDefault)
	sc.fireDue() // the gate runs and passes
	if len(*got) != 0 {
		t.Fatal("fired before the gate's result was looked at")
	}
	sc.fireDue() // fires
	if len(*got) != 1 || (*got)[0].Iteration != 1 {
		t.Fatalf("open gate: delivered %d", len(*got))
	}
	f0 := (*got)[0]
	txt := scheduledText(f0, f0.Fired, true)
	if !strings.Contains(txt, "gate passed") || !strings.Contains(f0.gateBlock, "Gate output") {
		t.Errorf("firing carries no gate output: %q / %q", txt, f0.gateBlock)
	}
	if cur, _ := sc.get(alice, l.ID); cur.Gated != 0 || cur.Iteration != 1 {
		t.Errorf("after the firing: %+v", cur)
	}

	// The cooldown after the firing: the idleness is not looked at again
	// before it is up; once it is, an idle session fires the loop again.
	sc.fireDue()
	if len(*got) != 1 {
		t.Fatalf("fired inside the cooldown: %d", len(*got))
	}
	clk.add(schedRetry)
	sc.fireDue() // the gate runs again
	if !endedAfter.Equal(f0.Fired) {
		t.Errorf("a prompt loop's look after a firing asks for a turn ended after it (%v), got %v", f0.Fired, endedAfter)
	}
	sc.fireDue() // and the firing goes
	if len(*got) != 2 || (*got)[1].Iteration != 2 {
		t.Fatalf("after the cooldown: %d", len(*got))
	}

	// --- the add through the Service ---
	svc, sp, _ := newSvc(t)
	a, _ := svc.Create(alice, t.TempDir(), nil, "")
	zero := time.Duration(0)
	rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now(), Idle: &zero, Text: "check the queue"})
	if rep.Error != "" {
		t.Fatalf("add: %s", rep.Error)
	}
	if en := rep.Sched.Entry; en.Idle == nil || *en.Idle != 0 || !en.At.IsZero() || !en.Loop() {
		t.Fatalf("entry %+v", en)
	}
	ten, back := 10*time.Minute, -time.Minute
	for _, req := range []proto.SchedReq{
		{Action: "add", At: time.Now(), Idle: &ten, Every: time.Minute, Text: "both"},
		{Action: "add", At: time.Now(), Idle: &ten, Cron: "0 * * * *", Text: "both"},
		{Action: "add", At: time.Now(), Idle: &back, Text: "backwards"},
	} {
		if rep := schedReq(t, svc, sp, a, req); rep.Error == "" {
			t.Errorf("accepted %+v", req)
		}
	}
}

// fakeClock is a settable now.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// newSched is a scheduler on a fake clock that records what it delivers.
func newSched(t *testing.T) (*scheduler, *fakeClock, *[]schedEntry) {
	t.Helper()
	clk := &fakeClock{t: time.Date(2026, 10, 27, 14, 0, 0, 0, time.Local)}
	sc, err := loadScheduler(filepath.Join(t.TempDir(), "schedule.json"), clk.now)
	if err != nil {
		t.Fatal(err)
	}
	var got []schedEntry
	sc.deliver = func(e schedEntry) error { got = append(got, e); return nil }
	return sc, clk, &got
}

func msg(owner, session string, at time.Time, text string) schedEntry {
	return schedEntry{Owner: owner, Entry: trigger.Entry{At: at}, Session: session, Text: text}
}

func texts(es []schedEntry) string {
	var out []string
	for _, e := range es {
		out = append(out, e.Text)
	}
	return strings.Join(out, ",")
}

// Due entries fire earliest first, ties in the order they were made; a
// one-shot goes once; nothing fires early.
func TestSchedFiresInOrder(t *testing.T) {
	sc, clk, got := newSched(t)
	t0 := clk.now()
	sc.add(msg(alice, "s1", t0.Add(3*time.Minute), "c"))
	sc.add(msg(alice, "s1", t0.Add(time.Minute), "a"))
	sc.add(msg(alice, "s2", t0.Add(3*time.Minute), "d"))
	sc.add(msg(alice, "s1", t0.Add(2*time.Minute), "b"))
	if f := sc.fireDue(); len(f) != 0 {
		t.Fatalf("fired early: %v", texts(f))
	}
	if at, _ := sc.earliest(); !at.Equal(t0.Add(time.Minute)) {
		t.Errorf("earliest %v", at)
	}
	clk.add(5 * time.Minute)
	sc.fireDue()
	if g := texts(*got); g != "a,b,c,d" {
		t.Fatalf("fired %s; want a,b,c,d", g)
	}
	if sc.fireDue() != nil || len(sc.list(alice)) != 0 {
		t.Errorf("a one-shot fired twice or stayed: %v", sc.list(alice))
	}
}

// push (absolute, and +shift past the current time), edit and cancel, and
// only on one's own entries.
func TestSchedPushEditCancel(t *testing.T) {
	sc, clk, got := newSched(t)
	t0 := clk.now()
	a := sc.add(msg(alice, "s1", t0.Add(time.Minute), "first"))
	b := sc.add(msg(alice, "s1", t0.Add(2*time.Minute), "second"))
	if _, err := sc.push(alice, a.ID, time.Time{}, time.Hour); err != nil {
		t.Fatal(err)
	}
	if e, _ := sc.get(alice, a.ID); !e.At.Equal(t0.Add(61 * time.Minute)) {
		t.Errorf("+1h: at %v", e.At)
	}
	if _, err := sc.push(alice, a.ID, t0.Add(10*time.Minute), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.edit(alice, b.ID, "second, edited", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.edit(bob, b.ID, "bob's", nil); !errors.Is(err, errNoEntry) {
		t.Errorf("bob edited alice's: %v", err)
	}
	if _, err := sc.cancel(bob, a.ID); !errors.Is(err, errNoEntry) {
		t.Errorf("bob cancelled alice's: %v", err)
	}
	clk.add(5 * time.Minute)
	sc.fireDue()
	if g := texts(*got); g != "second, edited" {
		t.Fatalf("at +5m fired %q", g)
	}
	if _, err := sc.cancel(alice, a.ID); err != nil {
		t.Fatal(err)
	}
	clk.add(time.Hour)
	if f := sc.fireDue(); len(f) != 0 {
		t.Errorf("a cancelled entry fired: %v", texts(f))
	}
}

// A fixed loop counts its runs and comes back every interval, measured from
// the run that went: a dund down for an hour does not fire a burst.
func TestSchedFixedLoop(t *testing.T) {
	sc, clk, got := newSched(t)
	e := msg(alice, "s1", clk.now(), "check the deploy")
	e.Every = 10 * time.Minute
	l := sc.add(e)
	sc.fireDue()
	clk.add(10 * time.Minute)
	sc.fireDue()
	clk.add(time.Hour)
	sc.fireDue()
	if len(*got) != 3 || (*got)[0].Iteration != 1 || (*got)[2].Iteration != 3 {
		t.Fatalf("runs %+v", *got)
	}
	if cur, _ := sc.get(alice, l.ID); !cur.At.Equal(clk.now().Add(10 * time.Minute)) {
		t.Errorf("next %v, want now+10m", cur.At)
	}
}

// A loop whose session is in a turn waits for it (schedRetry), not stacked
// onto it; a one-shot goes anyway — the engine queues it into the turn.
func TestSchedLoopWaitsForTheTurn(t *testing.T) {
	sc, clk, got := newSched(t)
	busy := true
	sc.busy = func(string) bool { return busy }
	e := msg(alice, "s1", clk.now(), "loop")
	e.Every = 5 * time.Minute
	sc.add(e)
	sc.add(msg(alice, "s1", clk.now(), "once"))
	sc.fireDue()
	if g := texts(*got); g != "once" {
		t.Fatalf("busy: fired %q", g)
	}
	busy = false
	clk.add(schedRetry)
	sc.fireDue()
	if g := texts(*got); g != "once,loop" || (*got)[1].Iteration != 1 {
		t.Fatalf("after the turn: %q %+v", g, *got)
	}
}

// A self-paced loop has no next time while its turn runs; loop_ctl gives it
// one (clamped), the turn's end without loop_ctl gives it the default, and
// stop ends it.
func TestSchedSelfPaced(t *testing.T) {
	sc, clk, got := newSched(t)
	e := msg(alice, "s1", clk.now(), "watch the queue")
	e.Every = proto.SelfPaced
	l := sc.add(e)
	sc.fireDue()
	if cur, _ := sc.get(alice, l.ID); !cur.Awaiting || !cur.At.IsZero() {
		t.Fatalf("after firing: %+v", cur)
	}
	if out := sc.turnEnded("s1"); len(out) != 1 || !out[0].At.Equal(clk.now().Add(selfPaceDefault)) {
		t.Fatalf("turn ended without loop_ctl: %+v", out)
	}
	clk.add(selfPaceDefault)
	sc.fireDue()
	if _, err := sc.loopCtl(alice, "s1", 10*time.Second, false, nil); err != nil {
		t.Fatal(err)
	}
	if cur, _ := sc.get(alice, l.ID); !cur.At.Equal(clk.now().Add(loopMin)) || cur.Awaiting {
		t.Errorf("next_in 10s not clamped to %s: %+v", loopMin, cur)
	}
	if out := sc.turnEnded("s1"); len(out) != 0 {
		t.Errorf("default applied after loop_ctl: %+v", out)
	}
	if _, err := sc.loopCtl(alice, "s2", time.Hour, false, nil); err == nil {
		t.Error("loop_ctl in a session with no loop")
	}
	if _, err := sc.loopCtl(alice, "s1", 0, true, nil); err != nil || sc.loops("s1") != 0 {
		t.Errorf("stop: %v, %d loops left", err, sc.loops("s1"))
	}
	if len(*got) != 2 || (*got)[1].Iteration != 2 {
		t.Errorf("runs %+v", *got)
	}
}

// The entries survive a restart; a self-paced loop that was mid-turn gets
// its default, since the new dund will never see that turn end.
func TestSchedPersists(t *testing.T) {
	sc, clk, _ := newSched(t)
	a := sc.add(msg(alice, "s1", clk.now().Add(time.Hour), "later\nwith a second line"))
	e := msg(alice, "s1", clk.now(), "paced")
	e.Every = proto.SelfPaced
	sc.add(e)
	sc.fireDue()
	re, err := loadScheduler(sc.path, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(re.list(alice)); n != 2 {
		t.Fatalf("reloaded %d entries", n)
	}
	if m, _ := re.get(alice, a.ID); m.Text != "later\nwith a second line" || !m.At.Equal(a.At) || m.Owner != alice {
		t.Errorf("message reloaded as %+v", m)
	}
	if p, _ := re.get(alice, a.ID+1); p.Awaiting || !p.At.Equal(clk.now().Add(selfPaceDefault)) || p.Iteration != 1 {
		t.Errorf("mid-turn loop reloaded as %+v", p)
	}
	if n := re.add(msg(alice, "s1", clk.now(), "x")); n.ID <= a.ID+1 {
		t.Errorf("an id reused: %d", n.ID)
	}
}

// A firing whose engine would not start comes back schedRetry later; one
// whose session is not in the registry is held schedHold, not dropped.
func TestSchedDeliveryFailure(t *testing.T) {
	sc, clk, _ := newSched(t)
	sc.deliver = func(e schedEntry) error {
		if e.Session == "gone" {
			return ErrNoSession
		}
		return errors.New("engine would not start")
	}
	sc.add(msg(alice, "gone", clk.now(), "a"))
	b := sc.add(msg(alice, "s1", clk.now(), "b"))
	a := sc.list(alice)[0]
	sc.fireDue()
	es := sc.list(alice)
	if len(es) != 2 {
		t.Fatalf("after failures: %+v", es)
	}
	for _, e := range es {
		want := clk.now().Add(schedRetry)
		if e.ID == a.ID {
			want = clk.now().Add(schedHold)
		}
		if e.ID != a.ID && e.ID != b.ID || !e.At.Equal(want) {
			t.Errorf("entry %d (%s) at %v, want %v", e.ID, e.Session, e.At, want)
		}
	}
}

// After a dund that was down, every loop is due at once: one look fires
// schedBurst of them and staggers the rest schedStagger apart, and a loop
// many runs late fires once, its next run an interval after.
func TestSchedOverdueLoopsAreStaggered(t *testing.T) {
	sc, clk, got := newSched(t)
	sc.busy = func(string) bool { return false }
	t0 := clk.now()
	for i := 0; i < 10; i++ {
		e := msg(alice, "s"+strconv.Itoa(i), t0.Add(time.Minute), "loop"+strconv.Itoa(i))
		e.Every = 5 * time.Minute
		sc.add(e)
	}
	clk.add(3 * time.Hour) // dund was down: 36 runs of each missed
	now := clk.now()
	if f := sc.fireDue(); len(f) != schedBurst {
		t.Fatalf("one look fired %d", len(f))
	}
	var next []time.Time
	for _, e := range sc.list(alice) {
		next = append(next, e.At)
	}
	slices.SortFunc(next, func(a, b time.Time) int { return a.Compare(b) })
	want := []time.Duration{schedStagger, schedStagger, schedStagger, schedStagger, 2 * schedStagger, 2 * schedStagger,
		5 * time.Minute, 5 * time.Minute, 5 * time.Minute, 5 * time.Minute}
	for i, at := range next {
		if d := at.Sub(now); d != want[i] {
			t.Errorf("entry %d next in %v, want %v", i, d, want[i])
		}
	}
	clk.add(schedStagger)
	sc.fireDue()
	clk.add(schedStagger)
	sc.fireDue()
	if len(*got) != 10 {
		t.Fatalf("after the stagger %d fired, want each once", len(*got))
	}
	for _, e := range *got {
		if e.Iteration != 1 {
			t.Errorf("%s: iteration %d (missed runs caught up?)", e.Text, e.Iteration)
		}
	}
}

// --- through the Service, with the fake engine ---

// schedReq makes session from's engine ask dund for op, as /schedule does,
// and returns dund's reply.
func schedReq(t *testing.T, svc *Service, sp *fakeSpawner, from string, req proto.SchedReq) proto.PeerReply {
	t.Helper()
	before := len(sp.received())
	js, _ := json.Marshal(proto.PeerRequest{RID: "r", Op: "sched", Sched: &req})
	if err := svc.Send(alice, from, proto.NewCommand("", &proto.User{Content: "peer-request " + string(js)})); err != nil {
		t.Fatal(err)
	}
	var rep proto.PeerReply
	if !testwait.Eventually(t, func() bool {
		for _, r := range sp.received()[before:] {
			if b, ok := strings.CutPrefix(r, "reply "+from+": "); ok {
				_ = json.Unmarshal([]byte(b), &rep)
				return true
			}
		}
		return false
	}) {
		t.Fatalf("no reply among %q", sp.received())
	}
	return rep
}

// A message scheduled into a session in a turn is delivered as a user
// message anyway — the engine queues it into the turn, as it does one typed
// — marked as scheduled; a loop into a busy session waits.
func TestSchedDeliversToABusySession(t *testing.T) {
	svc, sp, _ := newSvc(t)
	a, _ := svc.Create(alice, t.TempDir(), nil, "")
	ses, _ := svc.Get(alice, a)
	_, sub, _ := ses.log.Subscribe(ses.log.Last(), 100)
	defer sub.Close()
	_ = svc.Send(alice, a, proto.NewCommand("", &proto.User{Content: "slow"}))
	next(t, sub, "turn")
	rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now().Add(-time.Second), Text: "the deploy is done?"})
	if rep.Error != "" || rep.Sched.Entry.Session != a {
		t.Fatalf("add: %+v", rep)
	}
	svc.sched.fireDue()
	got := waitRecord(t, sp, "user "+a+": [scheduled ")
	if !strings.HasSuffix(got, "] the deploy is done?") || strings.Contains(got, "from session") {
		t.Errorf("delivered %q", got)
	}
	// The fake engine answers it as a turn of its own (the real one queues
	// it into the running turn): back into a long turn.
	next(t, sub, "done")
	_ = svc.Send(alice, a, proto.NewCommand("", &proto.User{Content: "slow"}))
	next(t, sub, "turn")
	rep = schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now().Add(-time.Second), Every: proto.SelfPaced, Text: "poll"})
	svc.sched.fireDue() // delivers what it fires before it returns
	engineSynced(t, svc, sp, a)
	for _, r := range sp.received() {
		if strings.Contains(r, "[loop ") {
			t.Fatalf("a loop fired into a busy session: %q", r)
		}
	}
	// Deferred while the turn runs: still scheduled, not run. Read before
	// the turn ends: its end makes the loop due at once, and the
	// scheduler's goroutine fires it (Iteration 1) whenever it gets there
	// (i_1ma243c7heaaq1hk3rm1mp: read after the done, under load it had).
	if e, _ := svc.sched.get(alice, rep.Sched.Entry.ID); e.At.IsZero() || e.Iteration != 0 {
		t.Errorf("deferred loop: %+v", e)
	}
	_ = svc.Send(alice, a, proto.NewCommand("", &proto.User{Content: "finish"}))
	next(t, sub, "done")
	waitRecord(t, sp, "user "+a+": [loop ") // and the turn's end runs it
}

// A self-paced loop's turn ending without loop_ctl sets the default and
// says so in the session.
func TestSchedLoopFiringAndDefault(t *testing.T) {
	svc, sp, _ := newSvc(t)
	a, _ := svc.Create(alice, t.TempDir(), nil, "")
	ses, _ := svc.Get(alice, a)
	_, sub, _ := ses.log.Subscribe(ses.log.Last(), 100)
	defer sub.Close()
	rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now(), Every: proto.SelfPaced, Text: "poll"})
	id := rep.Sched.Entry.ID
	svc.sched.fireDue()
	waitRecord(t, sp, "user "+a+": [loop ")
	ev := next(t, sub, "notification")
	if n := ev.Payload.(*proto.Notification); n.Kind != "schedule" || !strings.Contains(n.Text, "loop_ctl was not called") {
		t.Errorf("notice %+v", n)
	}
	if e, _ := svc.sched.get(alice, id); e.Awaiting || e.At.IsZero() || e.Iteration != 1 {
		t.Errorf("after the default: %+v", e)
	}
}

// TestSchedPlanLoop is the dund half of a loop's plan action (F7): the
// firing is delivered as a LoopFire command, not a user message — the
// engine picks the work with no model call (its half is TestPlanLoopFire
// in internal/harness/loopfire_test.go) — and a run the engine skipped
// answers LoopFireDone saying so, which counts as a gated one of the loop.
func TestSchedPlanLoop(t *testing.T) {
	svc, sp, _ := newSvc(t)
	a, _ := svc.Create(alice, t.TempDir(), nil, "")
	ses, _ := svc.Get(alice, a)
	_, sub, _ := ses.log.Subscribe(ses.log.Last(), 100)
	defer sub.Close()

	// A plan alone: the firing carries no step.
	rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now(), Every: time.Minute, Plan: true, Text: "plan"})
	if rep.Error != "" {
		t.Fatalf("add: %+v", rep)
	}
	id := rep.Sched.Entry.ID
	svc.sched.fireDue()
	waitRecord(t, sp, "loopfire "+a+": loop ")
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "user "+a+":") && !strings.Contains(r, "peer-request") {
			t.Errorf("a plan firing delivered a user message: %q", r)
		}
	}
	// The engine started a step: the run is not a gated one.
	ev := next(t, sub, "loopfire_done")
	if d := ev.Payload.(*proto.LoopFireDone); d.Loop != id || d.Skipped || len(d.Started) != 1 {
		t.Errorf("done: %+v", d)
	}
	if e, _ := svc.sched.get(alice, id); e.Gated != 0 || e.Iteration != 1 {
		t.Errorf("after the firing: %+v", e)
	}

	// A named step the engine skips: the skipped run counts as gated.
	rep = schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now(), Every: time.Minute, Plan: true, Step: "skip", Text: "plan skip"})
	if rep.Error != "" {
		t.Fatalf("add: %+v", rep)
	}
	id2 := rep.Sched.Entry.ID
	svc.sched.fireDue()
	waitRecord(t, sp, "loopfire "+a+": loop "+strconv.Itoa(id2)+" step \"skip\"")
	ev = next(t, sub, "loopfire_done")
	if d := ev.Payload.(*proto.LoopFireDone); !d.Skipped || d.Why == "" {
		t.Errorf("done: %+v", d)
	}
	if e, _ := svc.sched.get(alice, id2); e.Gated != 1 {
		t.Errorf("the skipped run was not counted: %+v", e)
	}

	// A step is for a plan action; a plan action is for a loop.
	if rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now(), Every: time.Minute, Step: "1", Text: "x"}); rep.Error == "" {
		t.Errorf("a step without a plan action was accepted")
	}
	if rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now(), Plan: true, Text: "plan"}); rep.Error == "" {
		t.Errorf("a plan action without a pace was accepted")
	}
	// Self-paced waits for the model's loop next, which a plan firing
	// (no turn) never brings: refused.
	if rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now(), Every: proto.SelfPaced, Plan: true, Text: "plan"}); !strings.Contains(rep.Error, "needs a trigger") {
		t.Errorf("a self-paced plan action: %+v", rep)
	}
	// A run the engine carried out starts the held-back count again, as a
	// passed gate does; one with none held back is left as it is.
	svc.sched.noteSkipped(a, id2)
	if e, _ := svc.sched.get(alice, id2); e.Gated != 2 {
		t.Fatalf("skips: %+v", e)
	}
	svc.sched.noteRan(a, id2)
	if e, _ := svc.sched.get(alice, id2); e.Gated != 0 {
		t.Errorf("a run that went kept its held-back count: %+v", e)
	}
}

// A message to another session by name goes there, says where it came
// from, wakes a stopped engine, and keeps an empty session from being
// forgotten meanwhile.
func TestSchedToAnotherSession(t *testing.T) {
	svc, sp, _ := newSvc(t)
	a, _ := svc.Create(alice, t.TempDir(), nil, "")
	b, _ := svc.Create(alice, t.TempDir(), nil, "")
	name := svc.sessionNames(alice)[b]
	rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now().Add(-time.Second), To: name, Text: "rebase on main"})
	if rep.Error != "" || rep.Sched.Entry.Session != b || rep.Sched.Entry.Name != name {
		t.Fatalf("add: %+v", rep)
	}
	if err := svc.Stop(alice, b); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(alice, b); err != nil {
		t.Fatalf("a session with a message on its way was forgotten: %v", err)
	}
	// The scheduler's own look may have fired it during the stop: saved for
	// the next engine (enqueue). Else brought forward here, once that
	// look is over; delivered either way.
	id := rep.Sched.Entry.ID
	testwait.Until(t, "the firing under way", 0, func() bool { return !svc.sched.eng.InFlight(id) })
	_, _ = svc.sched.push(alice, id, time.Now(), 0)
	svc.sched.fireDue()
	got := waitRecord(t, sp, "user "+b+": [scheduled ")
	if !strings.Contains(got, "from session ") || !strings.HasSuffix(got, "] rebase on main") {
		t.Errorf("delivered %q", got)
	}
	if rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now(), To: "nobody", Text: "x"}); !strings.Contains(rep.Error, `no agent "nobody": an address is`) {
		t.Errorf("unknown target: %+v", rep)
	}
}

// A user message put after a stop's stop line would be lost: the engine
// that reads the stop never reads it. It is saved for the next engine
// (enqueue), in the registry before the send returns, and the exit
// starts that engine, which reads it.
func TestSendWhileStoppingIsKept(t *testing.T) {
	svc, sp, dir := newSvc(t)
	b, _ := svc.Create(alice, t.TempDir(), nil, "")
	ses, _ := svc.Get(alice, b)
	// The engine reads the stop and goes on (stuck) until the test ends it.
	sp.stuck.Store(true)
	t.Cleanup(func() { sp.stuck.Store(false) })
	readyRead(t, ses) // an older engine, on push
	ses.mu.Lock()
	ses.stopping = true
	_ = ses.writer().put(engLine{b: []byte(`{"type":"stop"}` + "\n"), kind: "Stop"})
	eng := ses.eng
	ses.mu.Unlock()
	if err := ses.send(proto.NewCommand("", &proto.User{Content: "x"})); err != nil {
		t.Fatal(err)
	}
	saved := false
	for _, c := range recordOf(t, dir, b).Held {
		if u, ok := c.Payload.(*proto.User); ok && u.Content == "x" {
			saved = true
		}
	}
	if !saved {
		t.Fatal("the message is not in the registry")
	}
	sp.stuck.Store(false)
	eng.Kill() // the stop's end
	waitRecord(t, sp, "user "+b+": x")
	testwait.Until(t, "the queue empty", 0, func() bool {
		ses.actMu.Lock()
		defer ses.actMu.Unlock()
		return len(ses.queued) == 0
	})
}

// An engine stopped mid-turn sends no done; the session is not left "in a
// turn" for the scheduler (or dun_list) to wait on.
func TestStopMidTurnIsNotBusy(t *testing.T) {
	svc, _, _ := newSvc(t)
	a, _ := svc.Create(alice, t.TempDir(), nil, "")
	ses, _ := svc.Get(alice, a)
	_, sub, _ := ses.log.Subscribe(ses.log.Last(), 100)
	defer sub.Close()
	_ = svc.Send(alice, a, proto.NewCommand("", &proto.User{Content: "slow"}))
	next(t, sub, "turn")
	_ = svc.Stop(alice, a)
	if err := ses.ensureRunning(); err != nil {
		t.Fatal(err)
	}
	if ses.busy() || svc.sched.busy(a) {
		t.Error("still in the turn the stop cut")
	}
}

func TestScheduledText(t *testing.T) {
	now := time.Date(2026, 10, 27, 15, 0, 0, 0, time.Local)
	e := schedEntry{ID: 3, Session: "s1", By: "s1", Created: now.Add(-time.Hour), Entry: trigger.Entry{At: now}, Text: "go"}
	if got := scheduledText(e, now, true); got != "[scheduled 14:00 for 15:00] go" {
		t.Errorf("here: %q", got)
	}
	e.ByName = "dun:120000"
	if got := scheduledText(e, now.Add(42*time.Minute), false); got != "[scheduled 14:00 from session dun:120000, due 15:00, sent 15:42] go" {
		t.Errorf("late, from elsewhere: %q", got)
	}
	e.Every, e.Iteration = 10*time.Minute, 2
	if got := scheduledText(e, now, true); got != "[loop 3, run 2, every 10m: `dunctl loop stop` ends it] go" {
		t.Errorf("loop: %q", got)
	}
	e.Every = proto.SelfPaced
	if got := scheduledText(e, now, true); got != "[loop 3, run 2, self-paced: `dunctl loop next <interval>` sets the next run (else 20m), `dunctl loop stop` ends it] go" {
		t.Errorf("self-paced: %q", got)
	}
}

// The model's own gate (dunctl loop gate → loop_ctl carrying a Gate from
// the asking session), on the loop the model set itself (loop_set,
// dunctl loop set): it is recorded against that session's own last-fired
// loop with gate_by model, and the scheduler's list shows it. A session
// with no loop is refused, and nothing is recorded.
func TestModelGateRecordedAgainstOwnLoop(t *testing.T) {
	svc, sp, _ := newSvc(t)
	a, _ := svc.Create(alice, t.TempDir(), nil, "")
	g := "make check"
	if rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "loop_ctl", Gate: &g}); !strings.Contains(rep.Error, "no loop") {
		t.Fatalf("gate with no loop: %q", rep.Error)
	}
	if es := svc.sched.list(alice); len(es) != 0 {
		t.Errorf("refused and yet recorded: %s", texts(es))
	}
	rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "loop_set", Every: 10 * time.Minute, Text: "poll"})
	id := rep.Sched.Entry.ID
	svc.sched.fireDue()
	waitRecord(t, sp, "user "+a+": [loop ")
	if rep = schedReq(t, svc, sp, a, proto.SchedReq{Action: "loop_ctl", Gate: &g}); rep.Error != "" {
		t.Fatalf("loop_ctl gate: %s", rep.Error)
	}
	if e, _ := svc.sched.get(alice, id); e.Gate != g || e.GateBy != gateByModel {
		t.Errorf("gate %q by %q, want %q by %q", e.Gate, e.GateBy, g, gateByModel)
	}
	if es := svc.sched.list(alice); len(es) != 1 || es[0].ID != id || es[0].Gate != g || es[0].GateBy != gateByModel {
		t.Errorf("list: %+v", es)
	}
}

// A person's gate stands against the model's loop_ctl: changing it or
// removing it is refused saying the gate stands, the entry is left as it
// is, and the loop still fires on its pace. On a model-set gate the same
// requests succeed, and gate_by stays the model's.
func TestLoopCtlRefusesToTouchPersonGate(t *testing.T) {
	pass := true
	sc, clk, got, _ := gatedSched(t, &pass)
	e := msg(alice, "s1", clk.now(), "report")
	e.Every, e.Gate, e.GateBy = 10*time.Minute, "make check", gateByPerson
	l := sc.add(e)
	at := clk.now()
	other := "sleep 1"
	if _, err := sc.loopCtl(alice, "s1", 0, false, &other); err == nil || !strings.Contains(err.Error(), "stands") {
		t.Fatalf("model changing the person's gate: %v", err)
	}
	empty := ""
	if _, err := sc.loopCtl(alice, "s1", 0, false, &empty); err == nil || !strings.Contains(err.Error(), "stands") {
		t.Fatalf("model removing the person's gate: %v", err)
	}
	if cur, _ := sc.get(alice, l.ID); cur.Gate != "make check" || cur.GateBy != gateByPerson || !cur.At.Equal(at) {
		t.Errorf("the person's gate moved: %+v", cur)
	}
	// The loop still fires on its pace, gate and all.
	clk.add(10 * time.Minute)
	sc.fireDue() // the gate runs and passes
	sc.fireDue() // and the run goes
	if len(*got) != 1 || !strings.Contains(texts(*got), "report") {
		t.Fatalf("after the refusals: delivered %q", texts(*got))
	}
	// Once the person clears it, the model's own gate is the model's: the
	// same requests succeed, and clearing leaves no provenance.
	if _, err := sc.edit(alice, l.ID, "", &empty); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.loopCtl(alice, "s1", 0, false, &other); err != nil {
		t.Fatal(err)
	}
	if cur, _ := sc.get(alice, l.ID); cur.Gate != "sleep 1" || cur.GateBy != gateByModel {
		t.Errorf("the model's gate: %+v", cur)
	}
	changed := "make test"
	if _, err := sc.loopCtl(alice, "s1", 0, false, &changed); err != nil {
		t.Errorf("the model changing its own gate: %v", err)
	}
	if cur, _ := sc.get(alice, l.ID); cur.Gate != "make test" || cur.GateBy != gateByModel {
		t.Errorf("changed its own gate: %+v", cur)
	}
	if _, err := sc.loopCtl(alice, "s1", 0, false, &empty); err != nil {
		t.Fatal(err)
	}
	if cur, _ := sc.get(alice, l.ID); cur.Gate != "" || cur.GateBy != "" {
		t.Errorf("cleared: %+v", cur)
	}
}

// sched_list (a client's, no session: the desk's Scheduled section through
// dun-acp) is every entry of the caller's, named, and none of another's.
func TestSchedListIsTheCallersEntries(t *testing.T) {
	svc, sp, _ := newSvc(t)
	a, _ := svc.Create(alice, t.TempDir(), nil, "")
	if l := svc.SchedList(alice); l == nil || len(l) != 0 {
		t.Fatalf("before any: %#v, want an empty list", l)
	}
	gate := "gh run list | grep -q failure"
	rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now().Add(time.Hour), Every: 10 * time.Minute, Text: "check CI", Gate: &gate})
	if rep.Error != "" {
		t.Fatalf("add: %+v", rep)
	}
	l := svc.SchedList(alice)
	if len(l) != 1 || l[0].Session != a || l[0].Name == "" || l[0].Text != "check CI" || l[0].Every != 10*time.Minute || l[0].Gate != gate {
		t.Fatalf("alice's: %+v", l)
	}
	if l := svc.SchedList(bob); len(l) != 0 {
		t.Errorf("bob's: %+v, want none", l)
	}
}

// TestModelLoopRecordedAgainstSession is the composition test for the
// model's own loop (dunctl loop set → loop_set): dund records the loop
// against the asking session with set_by the model's, and it fires as any
// loop's. A model-set loop never replaces a person's loop — the person's
// stands beside it — and the model's stop and next work on its own loop.
func TestModelLoopRecordedAgainstSession(t *testing.T) {
	svc, sp, _ := newSvc(t)
	a, _ := svc.Create(alice, t.TempDir(), nil, "")
	// A person's loop, made with /loop: it stands.
	rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now().Add(time.Hour), Every: time.Hour, Text: "the user's poll"})
	if rep.Error != "" {
		t.Fatalf("add: %s", rep.Error)
	}
	pid := rep.Sched.Entry.ID
	if rep.Sched.Entry.SetBy != setByPerson {
		t.Errorf("the person's loop recorded %q", rep.Sched.Entry.SetBy)
	}
	// The model sets its own, and it fires as any loop's.
	rep = schedReq(t, svc, sp, a, proto.SchedReq{Action: "loop_set", Every: 10 * time.Minute, Text: "the model's watch", Reason: "following the build"})
	if rep.Error != "" {
		t.Fatalf("loop_set: %s", rep.Error)
	}
	e := rep.Sched.Entry
	if e.Session != a || e.SetBy != setByModel || e.Every != 10*time.Minute || e.Text != "the model's watch" {
		t.Fatalf("recorded %+v", e)
	}
	if !e.At.After(time.Now().Add(-time.Minute)) {
		t.Errorf("first run %v, want now", e.At)
	}
	svc.sched.fireDue()
	waitRecord(t, sp, "user "+a+": [loop ")
	// The person's loop stands beside it: still there, still the person's.
	if cur, _ := svc.sched.get(alice, pid); cur.Text != "the user's poll" || cur.SetBy != setByPerson {
		t.Errorf("the person's loop moved: %+v", cur)
	}
	// The model paces its own loop, and stops it.
	if rep = schedReq(t, svc, sp, a, proto.SchedReq{Action: "loop_ctl", NextIn: 15 * time.Minute}); rep.Error != "" || !rep.Sched.Entry.At.After(time.Now()) {
		t.Errorf("next on its own loop: %+v", rep)
	}
	if rep = schedReq(t, svc, sp, a, proto.SchedReq{Action: "loop_ctl", Stop: true}); rep.Error != "" {
		t.Fatalf("stop on its own loop: %s", rep.Error)
	}
	if _, err := svc.sched.get(alice, e.ID); err == nil {
		t.Error("its own loop still stands after stop")
	}
	// The person's loop is untouched by all of it.
	if cur, _ := svc.sched.get(alice, pid); cur.Text != "the user's poll" {
		t.Errorf("the person's loop moved: %+v", cur)
	}

	// One model-set loop per session: a second loop_set replaces the
	// model's first, never the person's.
	r1 := schedReq(t, svc, sp, a, proto.SchedReq{Action: "loop_set", Every: 10 * time.Minute, Text: "first"})
	r2 := schedReq(t, svc, sp, a, proto.SchedReq{Action: "loop_set", Every: 20 * time.Minute, Text: "second"})
	if r1.Error != "" || r2.Error != "" {
		t.Fatalf("loop_set: %q %q", r1.Error, r2.Error)
	}
	if _, err := svc.sched.get(alice, r1.Sched.Entry.ID); err == nil {
		t.Error("the model's first loop stands beside its second: the model can set loops without bound")
	}
	if cur, err := svc.sched.get(alice, r2.Sched.Entry.ID); err != nil || cur.Text != "second" {
		t.Errorf("the model's second loop: %+v %v", cur, err)
	}
	if cur, _ := svc.sched.get(alice, pid); cur.Text != "the user's poll" {
		t.Errorf("the person's loop was replaced: %+v", cur)
	}
	if n := svc.sched.loops(a); n != 2 {
		t.Errorf("%d loops, want the person's and the model's one", n)
	}
	// loop_set makes a loop: no trigger at all (not even self-paced) is
	// refused, not stored as a one-shot message.
	if rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "loop_set", Text: "once"}); !strings.Contains(rep.Error, "makes a loop") {
		t.Errorf("loop_set with no trigger: %+v", rep)
	}
}

// TestPersonLoopStandsAgainstModel is the composition test for the
// person's loop standing against the model: a loop the person set (/loop,
// set_by the person's) is not the model's to stop or pace — dunctl loop
// stop and next on it are refused saying the loop stands, the entry is
// left as it is, and the loop still fires on its own pace.
func TestPersonLoopStandsAgainstModel(t *testing.T) {
	svc, sp, _ := newSvc(t)
	a, _ := svc.Create(alice, t.TempDir(), nil, "")
	rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now().Add(-time.Second), Every: 10 * time.Minute, Text: "the user's poll"})
	if rep.Error != "" {
		t.Fatalf("add: %s", rep.Error)
	}
	id := rep.Sched.Entry.ID
	svc.sched.fireDue()
	waitRecord(t, sp, "user "+a+": [loop ")
	// The model's stop and next on it are refused, saying the loop stands.
	if rep = schedReq(t, svc, sp, a, proto.SchedReq{Action: "loop_ctl", NextIn: 15 * time.Minute}); !strings.Contains(rep.Error, "stands") {
		t.Errorf("next on the person's loop: %+v", rep)
	}
	if rep = schedReq(t, svc, sp, a, proto.SchedReq{Action: "loop_ctl", Stop: true}); !strings.Contains(rep.Error, "stands") {
		t.Errorf("stop on the person's loop: %+v", rep)
	}
	// The loop stands: still there, on its own pace.
	cur, err := svc.sched.get(alice, id)
	if err != nil || cur.Text != "the user's poll" || cur.SetBy != setByPerson {
		t.Fatalf("the person's loop moved: %+v %v", cur, err)
	}
	if !cur.At.After(time.Now()) {
		t.Errorf("next %v, want the pace's own", cur.At)
	}
}

// A queued command pushed to an engine without CapPull that its writer
// fails late (the put went, the write did not) stays at the head of the
// queue (its push mark cleared) and is offered again: the engine is
// pushed it once.
func TestFlushKeepsWhatTheWriterFailed(t *testing.T) {
	svc, sp, _ := newSvc(t)
	b, _ := svc.Create(alice, t.TempDir(), nil, "")
	ses, _ := svc.Get(alice, b)
	readyRead(t, ses) // an older engine, on push
	c := proto.NewCommand("", &proto.User{Content: "late", Auto: true})
	c.WorkItem = newWorkItem()
	ses.actMu.Lock()
	ses.queued = []proto.Command{c}
	ses.actMu.Unlock()
	pr, pw := io.Pipe()
	ses.mu.Lock()
	ew := ses.ew
	ses.ew = newEngWriter(pw, ses.id) // holds the line until the pipe breaks
	bad := ses.ew
	ses.mu.Unlock()
	ses.flushQueued()
	ses.mu.Lock()
	ses.ew = ew
	ses.mu.Unlock()
	_ = pr.CloseWithError(io.ErrClosedPipe) // the write fails in the writer, after the put went
	bad.close(errEngineGone)
	// Still queued, and offered again (offer): the working writer pushes it.
	waitRecord(t, sp, "user "+b+": late")
	if n := countRec(sp, "user "+b+": late"); n != 1 {
		t.Fatalf("sent %d times", n)
	}
}

// A flush with nothing owed starts no engine: an older engine's Ready
// flush that runs after its stop leaves the session stopped.
func TestFlushWithNothingOwedStartsNothing(t *testing.T) {
	svc, sp, _ := newSvc(t)
	b, _ := svc.Create(alice, t.TempDir(), nil, "")
	ses, _ := svc.Get(alice, b)
	readyRead(t, ses)
	if err := svc.Stop(alice, b); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the engine gone", 0, func() bool { return !ses.loaded() })
	ses.flushQueued()
	if n := len(sp.spawnArgs()); n != 1 || ses.loaded() {
		t.Fatalf("%d spawns, loaded %v: want 1, false", n, ses.loaded())
	}
}

// Two commands pushed to an older engine whose writer fails both late
// stay queued in send order, and the late failure offers them again
// (offer): the engine is pushed both, in order, once.
func TestFlushLateFailureKeepsOrderAndIsOffered(t *testing.T) {
	svc, sp, _ := newSvc(t)
	b, _ := svc.Create(alice, t.TempDir(), nil, "")
	ses, _ := svc.Get(alice, b)
	readyRead(t, ses) // an older engine, on push
	c1 := proto.NewCommand("", &proto.User{Content: "one", Auto: true})
	c1.WorkItem = newWorkItem()
	c2 := proto.NewCommand("", &proto.User{Content: "two", Auto: true})
	c2.WorkItem = newWorkItem()
	ses.actMu.Lock()
	ses.queued = []proto.Command{c1, c2}
	ses.actMu.Unlock()
	pr, pw := io.Pipe()
	ses.mu.Lock()
	ew := ses.ew
	ses.ew = newEngWriter(pw, ses.id) // holds both lines until the pipe breaks
	bad := ses.ew
	ses.mu.Unlock()
	ses.flushQueued()
	ses.mu.Lock()
	ses.ew = ew // the next flush goes to the working writer
	ses.mu.Unlock()
	_ = pr.CloseWithError(io.ErrClosedPipe) // both fail late, in send order
	bad.close(errEngineGone)
	testwait.Until(t, "both pushed again", 0, func() bool {
		return countRec(sp, "user "+b+": one") == 1 && countRec(sp, "user "+b+": two") == 1
	})
	var order []string
	for _, r := range sp.received() {
		if r == "user "+b+": one" || r == "user "+b+": two" {
			order = append(order, r)
		}
	}
	if len(order) != 2 || order[0] != "user "+b+": one" {
		t.Fatalf("pushed %q, want one then two", order)
	}
}
