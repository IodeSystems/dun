package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/std/testwait"
)

// pauseClock is nil-safe when no turn is running: it must not panic and must
// return a callable no-op resume.
func TestPauseClock_NoTurnRunning(t *testing.T) {
	curClock.Store(nil)
	defer curClock.Store(nil)
	resume := pauseClock()
	if resume == nil {
		t.Fatal("resume func must not be nil")
	}
	resume() // must not panic
}

// pauseClock stops the running turn's budget clock for the duration of the
// fold and resumes it after. A fold that takes longer than the remaining
// budget must NOT cancel the turn's context while paused.
func TestPauseClock_StopsBudgetForFold(t *testing.T) {
	k := useFakeTime(t)
	parent := context.Background()
	c := newTurnClock(parent, 100*time.Millisecond, 0)
	curClock.Store(c)
	defer curClock.Store(nil)
	defer c.Stop()

	resume := pauseClock()
	// While paused, burning well past the (100ms) budget must not cancel the ctx.
	k.advance(150 * time.Millisecond)
	if c.ctx.Err() != nil {
		t.Fatalf("turn clock canceled while the fold was paused: %v", c.ctx.Err())
	}
	resume()
	// After resume, the budget left at the pause (all of it) burns again.
	k.advance(99 * time.Millisecond)
	if c.ctx.Err() != nil {
		t.Fatalf("turn clock canceled before its budget was spent: %v", c.ctx.Err())
	}
	k.advance(time.Millisecond)
	if c.ctx.Err() == nil {
		t.Fatal("turn clock did not resume burning its budget after the fold")
	}
	if c.ctx.Err() != context.Canceled {
		t.Fatalf("expected context.Canceled after budget expiry, got %v", c.ctx.Err())
	}
}

// shortBudget sets a per-turn budget with no grace, so a test that wants the
// cut gets it at the budget.
func shortBudget(t *testing.T, budget time.Duration) {
	t.Helper()
	turnTimeout, turnGrace = budget, -1
	t.Cleanup(func() { turnTimeout, turnGrace = 0, 0 })
}

// markLog counts the clock's marks.
type markLog struct{ spent, cut atomic.Int32 }

func watchMarks(t *testing.T) *markLog {
	t.Helper()
	m := &markLog{}
	budgetHooks.Store(&budgetMarks{
		spent: func(time.Duration, time.Duration) { m.spent.Add(1) },
		cut:   func(time.Duration, time.Duration) { m.cut.Add(1) },
	})
	t.Cleanup(func() { budgetHooks.Store(nil) })
	return m
}

// The budget running out does not cancel: it marks "spent" once, and the turn
// runs on through the grace. Only the end of the grace cuts it, with the
// budget as the cause.
func TestTurnClock_SoftThenCut(t *testing.T) {
	k := useFakeTime(t)
	m := watchMarks(t)
	c := newTurnClock(context.Background(), 30*time.Millisecond, 150*time.Millisecond)
	defer c.Stop()

	k.advance(30 * time.Millisecond)
	if m.spent.Load() != 1 {
		t.Fatal("no spent mark at the budget")
	}
	if c.ctx.Err() != nil {
		t.Fatal("the budget running out cancelled the turn; it must only warn")
	}
	k.advance(149 * time.Millisecond)
	if m.cut.Load() != 0 || c.ctx.Err() != nil {
		t.Fatal("cut before the grace ran out")
	}
	k.advance(time.Millisecond)
	if c.ctx.Err() == nil {
		t.Fatal("not cut at the end of the grace")
	}
	var cut harness.BudgetCut
	if !errors.As(context.Cause(c.ctx), &cut) || cut.Budget != 30*time.Millisecond || cut.Grace != 150*time.Millisecond {
		t.Fatalf("cause = %v, want the budget cut", context.Cause(c.ctx))
	}
	if m.spent.Load() != 1 || m.cut.Load() != 1 {
		t.Fatalf("marks: spent %d, cut %d; want one each", m.spent.Load(), m.cut.Load())
	}
}

// A paused clock (ask_user, compaction) reaches neither mark, in the budget or
// in the grace; resumed, it reaches them.
func TestTurnClock_PausedDoesNotExpire(t *testing.T) {
	k := useFakeTime(t)
	m := watchMarks(t)
	c := newTurnClock(context.Background(), 30*time.Millisecond, 300*time.Millisecond)
	defer c.Stop()

	c.Pause()
	k.advance(120 * time.Millisecond)
	if m.spent.Load() != 0 || c.ctx.Err() != nil {
		t.Fatal("a paused budget expired")
	}
	c.Resume()
	k.advance(30 * time.Millisecond)
	if m.spent.Load() != 1 {
		t.Fatal("no spent mark once the resumed budget ran out")
	}

	c.Pause() // now in the grace
	k.advance(400 * time.Millisecond)
	if m.cut.Load() != 0 || c.ctx.Err() != nil {
		t.Fatal("a paused grace cut the turn")
	}
	c.Resume()
	k.advance(300 * time.Millisecond)
	if c.ctx.Err() == nil {
		t.Fatal("the resumed grace did not cut the turn")
	}
	if m.spent.Load() != 1 || m.cut.Load() != 1 {
		t.Fatalf("marks: spent %d, cut %d; want one each", m.spent.Load(), m.cut.Load())
	}
}

// A turn that ends before its budget reaches no mark.
func TestTurnClock_StopBeforeBudget(t *testing.T) {
	k := useFakeTime(t)
	m := watchMarks(t)
	c := newTurnClock(context.Background(), 20*time.Millisecond, 20*time.Millisecond)
	c.Stop()
	k.advance(80 * time.Millisecond)
	if m.spent.Load() != 0 || m.cut.Load() != 0 {
		t.Fatal("a stopped clock reached a mark")
	}
}

func TestGraceFor(t *testing.T) {
	defer func() { turnGrace = 0 }()
	for _, tc := range []struct {
		budget, flag, want time.Duration
	}{
		{30 * time.Minute, 0, 6 * time.Minute},
		{5 * time.Minute, 0, 2 * time.Minute}, // floor
		{2 * time.Hour, 0, 10 * time.Minute},  // ceiling
		{30 * time.Minute, 45 * time.Second, 45 * time.Second},
		{30 * time.Minute, -1, 0}, // none
		{0, 0, 0},                 // no budget, no grace
	} {
		turnGrace = tc.flag
		if got := graceFor(tc.budget); got != tc.want {
			t.Errorf("graceFor(%s) with --timeout-grace %s = %s, want %s", tc.budget, tc.flag, got, tc.want)
		}
	}
}

// A budget cut arrives from the harness as ErrInterrupted, and is reported as
// the budget; a user's interrupt on a live turn stays an interrupt.
func TestTurnErr_BudgetCutIsNotTheUser(t *testing.T) {
	tctx, cancel := context.WithCancelCause(context.Background())
	cancel(harness.BudgetCut{Budget: 30 * time.Minute, Grace: 6 * time.Minute})
	got := turnErr(tctx, harness.ErrInterrupted)
	if errors.Is(got, harness.ErrInterrupted) || !strings.Contains(got.Error(), "30m budget plus 6m grace") {
		t.Fatalf("got %v, want the budget named", got)
	}
	if got := turnErr(context.Background(), harness.ErrInterrupted); !errors.Is(got, harness.ErrInterrupted) {
		t.Fatalf("a user's interrupt became %v", got)
	}
}

// fakeTime is the turn clock's time in a test (clockNow, clockAfter): it
// moves only when the test advances it, and a timer whose time comes fires
// then, on the test's goroutine, so what the clock does at a mark is done
// when advance returns.
type fakeTime struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	at  time.Time
	f   func()
	off bool // fired or stopped
}

func useFakeTime(t *testing.T) *fakeTime {
	t.Helper()
	k := &fakeTime{now: time.Unix(1_000_000_000, 0)}
	now, after := clockNow, clockAfter
	clockNow, clockAfter = k.Now, k.after
	t.Cleanup(func() { clockNow, clockAfter = now, after })
	return k
}

func (k *fakeTime) Now() time.Time {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.now
}

func (k *fakeTime) after(d time.Duration, f func()) func() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	tm := &fakeTimer{at: k.now.Add(d), f: f}
	k.timers = append(k.timers, tm)
	return func() bool {
		k.mu.Lock()
		defer k.mu.Unlock()
		was := !tm.off
		tm.off = true
		return was
	}
}

// advance moves time on by d, firing each timer whose time comes, earliest
// first, with the time at its own.
func (k *fakeTime) advance(d time.Duration) {
	k.mu.Lock()
	end := k.now.Add(d)
	for {
		var next *fakeTimer
		for _, tm := range k.timers {
			if !tm.off && !tm.at.After(end) && (next == nil || tm.at.Before(next.at)) {
				next = tm
			}
		}
		if next == nil {
			break
		}
		next.off = true
		if next.at.After(k.now) {
			k.now = next.at
		}
		k.mu.Unlock()
		next.f()
		k.mu.Lock()
	}
	k.now = end
	k.mu.Unlock()
}

// A client run's engine's clock (runClock) is the run's, as a standalone
// one-shot's: every turn spends from it, a turn's end leaves it running,
// an ask pauses it, and its cut ends the turn then running with the
// budget as the cause, and every turn after.
func TestRunClock_SpansTheTurns(t *testing.T) {
	k := useFakeTime(t)
	runClock = newTurnClock(context.Background(), 100*time.Millisecond, 0)
	curClock.Store(runClock)
	t.Cleanup(func() { runClock.Stop(); runClock = nil; curClock.Store(nil) })

	t1, end1 := beginTurn(context.Background())
	k.advance(60 * time.Millisecond)
	end1()
	if t1.Err() == nil {
		t.Fatal("the turn's end did not end its context")
	}
	if curClock.Load() != runClock {
		t.Fatal("a turn's end let go of the run's clock")
	}
	t2, end2 := beginTurn(context.Background())
	defer end2()
	resume := pauseClock() // an ask: the person's time is not the run's
	k.advance(time.Second)
	resume()
	if t2.Err() != nil {
		t.Fatal("cut while an ask waited")
	}
	k.advance(40 * time.Millisecond)                                                         // 60 + 40: the run's budget
	testwait.Until(t, "the cut reaches the turn", 0, func() bool { return t2.Err() != nil }) // context.AfterFunc's goroutine
	var cut harness.BudgetCut
	if !errors.As(context.Cause(t2), &cut) || cut.Budget != 100*time.Millisecond {
		t.Fatalf("cause = %v, want the budget cut", context.Cause(t2))
	}
	t3, end3 := beginTurn(context.Background())
	defer end3()
	testwait.Until(t, "a turn after the cut ends", 0, func() bool { return t3.Err() != nil })
}
