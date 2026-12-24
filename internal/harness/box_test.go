package harness

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/planfile"
)

// boxHarness is a root with a plan file and a fake clock.
func boxHarness(t *testing.T) (*Harness, *time.Time) {
	t.Helper()
	h := newNoteHarness(t)
	t.Cleanup(h.box.close)
	now := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	h.cfg.DeadlineNow = func() time.Time { return now }
	return h, &now
}

func boxNotes(h *Harness) (out []string) {
	for _, q := range queuedTexts(h) {
		if strings.HasPrefix(q, "[box]") {
			out = append(out, q)
		}
	}
	return
}

// boxClock is step id's clock from the stored plan.
func boxClock(t *testing.T, h *Harness, id string) (started, at time.Time) {
	t.Helper()
	started, at, ok := planfile.Clock(h.currentPlan().Get(id))
	if !ok {
		t.Fatalf("step %s has no clock: %+v", id, h.currentPlan().Get(id))
	}
	return started, at
}

const boxPlan = "# Plan: ship it\n\n" +
	"## 1 [>] Build it\ntime: 20m\ndone when: it builds\n\n" +
	"## 2 [ ] Test it\ndone when: the tests pass\n"

// A step's box is its estimate; one with none gets box.default (30m),
// which /limits box sets for the session.
func TestBox_EstimateOrDefault(t *testing.T) {
	parallel(t)
	h, now := boxHarness(t)
	start := *now
	if err := h.planWrite(boxPlan); err != nil {
		t.Fatal(err)
	}
	if s, at := boxClock(t, h, "1"); !s.Equal(start) || !at.Equal(start.Add(20*time.Minute)) {
		t.Fatalf("step 1: started %v, box at %v; want %v and 20m on", s, at, start)
	}
	if _, _, ok := planfile.Clock(h.currentPlan().Get("2")); ok {
		t.Fatal("a todo step has no clock")
	}
	*now = start.Add(5 * time.Minute)
	b, _ := os.ReadFile(h.planPath())
	if err := h.planWrite(strings.Replace(string(b), "## 2 [ ] Test it", "## 2 [>] Test it", 1)); err != nil {
		t.Fatal(err)
	}
	if s, at := boxClock(t, h, "2"); !s.Equal(*now) || !at.Equal(now.Add(30*time.Minute)) {
		t.Fatalf("step 2 (no estimate): started %v, box at %v; want the default, 30m", s, at)
	}
	// The clock is dun's: the file does not hold it, and a write that
	// leaves it out keeps it.
	b, _ = os.ReadFile(h.planPath())
	if strings.Contains(string(b), planfile.MetaBoxAt) || !strings.Contains(string(b), "time: 20m") {
		t.Fatalf("the file: %s", b)
	}
	if _, err := h.LimitsCmd("box 10"); err != nil {
		t.Fatal(err)
	}
	if got := h.boxDefault(); got != 10*time.Minute {
		t.Fatalf("/limits box 10: %v", got)
	}
}

// At the box a main step's check-in reaches its parent (the main agent)
// once, not every round; more time is a new box, said again at its end.
func TestBox_CheckInOnceThenMoreTime(t *testing.T) {
	parallel(t)
	h, now := boxHarness(t)
	fired := 0
	h.cfg.OnNudge = func(name string, _ int) {
		if name == nudgeBox {
			fired++
		}
	}
	start := *now
	if err := h.planWrite(boxPlan); err != nil {
		t.Fatal(err)
	}
	*now = start.Add(19 * time.Minute)
	h.noteTurnRound()
	if n := boxNotes(h); len(n) != 0 || fired != 0 {
		t.Fatalf("before the box: %v", n)
	}
	*now = start.Add(21 * time.Minute)
	for range 4 {
		h.noteTurnRound()
	}
	n := boxNotes(h)
	if fired != 1 || len(n) != 1 || !strings.Contains(n[0], "Step 1 (Build it) has run 21m, past its 20m box") ||
		!strings.Contains(n[0], "dunctl plan box 1 20m") || !strings.Contains(n[0], "ask the person, as one question") {
		t.Fatalf("at the box: fired %d, %v", fired, n)
	}
	out, err := h.planBox("1", "15m")
	if err != nil || !strings.Contains(out, "a new box: 15m from now") {
		t.Fatalf("plan box: %q %v", out, err)
	}
	if _, at := boxClock(t, h, "1"); !at.Equal(now.Add(15 * time.Minute)) {
		t.Fatalf("the new box ends %v, want %v", at, now.Add(15*time.Minute))
	}
	if b, _ := os.ReadFile(h.planPath()); !strings.Contains(string(b), "time: 15m") {
		t.Fatalf("the file says the new box: %s", b)
	}
	*now = start.Add(30 * time.Minute)
	h.noteTurnRound()
	if fired != 1 {
		t.Fatalf("inside the new box: fired %d", fired)
	}
	*now = start.Add(37 * time.Minute)
	h.noteTurnRound()
	h.noteTurnRound()
	if fired != 2 {
		t.Fatalf("past the new box: fired %d, want 2", fired)
	}
	if _, err := h.planBox("2", "10m"); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("a todo step: %v", err)
	}
}

// A sub-agent's step: the running child is told to check in with its
// parent (its dunctl ask), once; the parent's own queue gets nothing.
func TestBox_ChildIsToldToCheckIn(t *testing.T) {
	parallel(t)
	h, now := boxHarness(t)
	start := *now
	if err := h.planWrite(boxPlan); err != nil {
		t.Fatal(err)
	}
	child := newNoteHarness(t)
	sa := &subAgent{num: 3, step: "1", parent: h, h: child, state: agentRunning}
	h.agMu.Lock()
	h.agents = map[int]*subAgent{3: sa}
	h.agMu.Unlock()
	h.control.mu.Lock()
	h.control.steps = map[string]int{"1": 3}
	h.control.mu.Unlock()
	*now = start.Add(25 * time.Minute)
	h.noteTurnRound()
	child.noteTurnRound() // a child's round looks at the root's plan too
	got := boxNotes(child)
	if len(got) != 1 || !strings.Contains(got[0], "Your step 1 has run 25m, past its 20m box") || !strings.Contains(got[0], "dunctl ask") {
		t.Fatalf("the child: %v", got)
	}
	if n := boxNotes(h); len(n) != 0 {
		t.Fatalf("the parent hears it from the child's ask, not here: %v", n)
	}
}

// The hard deadline is apart: past it calls are refused, with or without a
// box past too.
func TestBox_HardDeadlineStillRefuses(t *testing.T) {
	parallel(t)
	h, now := boxHarness(t)
	start := *now
	h.cfg.DeadlineStart, h.cfg.Deadline = start, start.Add(time.Hour)
	if err := h.planWrite(boxPlan); err != nil {
		t.Fatal(err)
	}
	d := h.withDeadline(okDispatch)
	*now = start.Add(61 * time.Minute)
	h.noteTurnRound()
	if len(deadlineNotices(h)) != 1 || len(boxNotes(h)) != 1 {
		t.Fatalf("both said: %v", queuedTexts(h))
	}
	h.turnRounds.n.Store(5)
	if r, _ := d(context.Background(), llm.ToolCall{}); !strings.Contains(r.Text, "not run") {
		t.Fatalf("past the deadline: %q", r.Text)
	}
}

// A background job past its box: the session is told once, and its line
// shows its time against its box.
func TestBox_JobPastItsBox(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	j := testJob(h, 4, "make release")
	start := time.Now()
	j.started = start.Add(-10 * time.Minute)
	j.armBox(30 * time.Minute) // its box ends 20m from now
	t.Cleanup(func() {
		j.mu.Lock()
		j.stopBoxLocked()
		j.mu.Unlock()
	})
	j.boxDue(start) // inside it: nothing
	later := start.Add(30 * time.Minute)
	j.boxDue(later)
	j.boxDue(later.Add(time.Minute))
	var n []string
	for _, q := range h.notes() {
		if strings.HasPrefix(q, "[box]") {
			n = append(n, q)
		}
	}
	if len(n) != 1 || !strings.Contains(n[0], "Job 4 (`make release`) has run 40m, past its 30m box") || !strings.Contains(n[0], "--box 20m") {
		t.Fatalf("notes: %v", n)
	}
	j.mu.Lock()
	past := j.boxPartLocked(later)
	j.mu.Unlock()
	if past != "box past its 30m" {
		t.Fatalf("past: %q", past)
	}
	if l := j.line(); !strings.Contains(l, "box 10m of 30m") {
		t.Fatalf("line: %q", l)
	}
	j.armBox(20 * time.Minute) // a new box from now: 30m from the start
	if l := j.line(); !strings.Contains(l, "box 10m of 30m") {
		t.Fatalf("a new box from now: %q", l)
	}
}

func TestBoxLine(t *testing.T) {
	parallel(t)
	s := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	if got := boxLine(s, s.Add(20*time.Minute), s.Add(12*time.Minute)); got != "12m of 20m" {
		t.Errorf("inside: %q", got)
	}
	if got := boxLine(s, s.Add(20*time.Minute), s.Add(25*time.Minute)); got != "past its 20m" {
		t.Errorf("past: %q", got)
	}
}
