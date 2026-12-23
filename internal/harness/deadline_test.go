package harness

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
)

func deadlineHarness(t *testing.T, total time.Duration) (*Harness, *time.Time) {
	t.Helper()
	h := newNoteHarness(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h.cfg.DeadlineStart = now
	h.cfg.Deadline = now.Add(total)
	h.cfg.DeadlineNow = func() time.Time { return now }
	return h, &now
}

func deadlineNotices(h *Harness) (out []string) {
	for _, q := range queuedTexts(h) {
		if strings.Contains(q, "[deadline]") {
			out = append(out, q)
		}
	}
	return
}

func TestDeadline_OncePerThreshold(t *testing.T) {
	parallel(t)
	h, now := deadlineHarness(t, 100*time.Minute)
	fired := 0
	h.cfg.OnNudge = func(name string, _ int) {
		if name == "deadline" {
			fired++
		}
	}
	start := *now
	// A notice not yet delivered is replaced by the next one (one key), so
	// the queue holds the latest; fired counts what was said.
	step := func(min, wantFired int, wantText string) {
		t.Helper()
		*now = start.Add(time.Duration(min) * time.Minute)
		h.noteTurnRound()
		h.noteTurnRound() // a second round at the same time says nothing more
		n := deadlineNotices(h)
		if fired != wantFired || (wantText != "" && (len(n) != 1 || !strings.Contains(n[0], wantText))) {
			t.Fatalf("at %dm: fired %d (want %d), queue %v, want %q", min, fired, wantFired, n, wantText)
		}
	}
	step(10, 0, "")
	step(50, 1, "50m left of 1h40m")
	step(76, 2, "finish the current step; skip optional work")
	step(91, 3, "wrap up: stop exploring")
	step(99, 3, "")
}

// With a background job running, the warn notice carries its line from
// jobsLs; with none, it does not.
func TestDeadline_NoticeNamesRunningJobs(t *testing.T) {
	parallel(t)
	h, now := deadlineHarness(t, 100*time.Minute)
	j := testJob(h, 1, "make test")
	h.bgMu.Lock()
	h.bgJobs = map[int]*bgJob{1: j}
	h.bgMu.Unlock()
	*now = now.Add(60 * time.Minute) // past warn1 (50%)
	h.noteTurnRound()
	n := deadlineNotices(h)
	if len(n) != 1 {
		t.Fatalf("want 1 notice, got %d: %v", len(n), n)
	}
	if !strings.Contains(n[0], "make test") {
		t.Fatalf("notice should name the running job: %q", n[0])
	}
	if !strings.Contains(n[0], "running") {
		t.Fatalf("notice should show the job state: %q", n[0])
	}
	// Absence case: no jobs, notice has no job table.
	h2, now2 := deadlineHarness(t, 100*time.Minute)
	*now2 = now2.Add(60 * time.Minute)
	h2.noteTurnRound()
	n2 := deadlineNotices(h2)
	if len(n2) != 1 {
		t.Fatalf("want 1 notice, got %d: %v", len(n2), n2)
	}
	if strings.Contains(n2[0], "No background jobs") || strings.Contains(n2[0], "monitor:") {
		t.Fatalf("no-jobs notice must not carry a job table: %q", n2[0])
	}
}

// A jump past two thresholds says the highest only.
func TestDeadline_JumpSaysTopOnly(t *testing.T) {
	parallel(t)
	h, now := deadlineHarness(t, 100*time.Minute)
	*now = now.Add(95 * time.Minute)
	h.noteTurnRound()
	h.noteTurnRound()
	if n := deadlineNotices(h); len(n) != 1 || !strings.Contains(n[0], "wrap up") {
		t.Fatalf("%v", n)
	}
}

func TestDeadline_SystemLineOnlyWhenSet(t *testing.T) {
	parallel(t)
	h, _ := deadlineHarness(t, 45*time.Minute)
	if s := h.systemDeadline(); !strings.Contains(s, "wall-time budget of 45m") {
		t.Errorf("line: %q", s)
	}
	h.cfg.Deadline = time.Time{}
	if s := h.systemDeadline(); s != "" {
		t.Errorf("unset: %q", s)
	}
	if s := h.system(); strings.Contains(s, "wall-time budget") {
		t.Errorf("unset: %q", s)
	}
	h.cfg.Deadline = h.cfg.DeadlineStart.Add(time.Hour)
	if s := h.system(); !strings.Contains(s, "wall-time budget of 1h00m") {
		t.Errorf("set: %q", s)
	}
}

func TestDeadline_ChildInherits(t *testing.T) {
	parallel(t)
	h, now := deadlineHarness(t, 100*time.Minute)
	*now = now.Add(40 * time.Minute) // 60m left
	cfg := childConfig(h, 1, childRun{}, isolation{})
	if got := cfg.Deadline.Sub(*now); got != 54*time.Minute {
		t.Errorf("child has %v, want 54m", got)
	}
	if !cfg.DeadlineStart.Equal(*now) {
		t.Errorf("child start %v", cfg.DeadlineStart)
	}
	h.cfg.Deadline = time.Time{}
	if c := childConfig(h, 1, childRun{}, isolation{}); !c.Deadline.IsZero() {
		t.Errorf("no parent deadline, child has %v", c.Deadline)
	}
}

func TestParseDeadline(t *testing.T) {
	parallel(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for spec, want := range map[string]time.Time{
		"":                     {},
		"0":                    {},
		"90m":                  now.Add(90 * time.Minute),
		"600":                  now.Add(600 * time.Second),
		"2026-01-01T03:00:00Z": now.Add(3 * time.Hour),
	} {
		got, err := ParseDeadline(spec, now)
		if err != nil || !got.Equal(want) {
			t.Errorf("%q: %v %v", spec, got, err)
		}
	}
	if _, err := ParseDeadline("soon", now); err == nil {
		t.Error("soon parsed")
	}
}

func okDispatch(context.Context, llm.ToolCall) (llm.ToolResult, error) {
	return llm.TextResult("ran"), nil
}

// At the deadline: one notice, the round that carries it still runs its
// calls, later calls are refused; a new turn starts the same way.
func TestDeadline_StopsAtDeadline(t *testing.T) {
	parallel(t)
	h, now := deadlineHarness(t, 60*time.Minute)
	d := h.withDeadline(okDispatch)
	call := func() string {
		r, _ := d(context.Background(), llm.ToolCall{})
		return r.Text
	}
	*now = now.Add(30 * time.Minute)
	h.noteTurnRound()
	if call() != "ran" {
		t.Fatal("refused before the deadline")
	}
	*now = now.Add(31 * time.Minute) // past
	h.noteTurnRound()                // round 2 ends past the deadline: notice
	h.noteTurnRound()                // a second boundary says nothing more
	n := deadlineNotices(h)
	if len(n) != 1 || !strings.Contains(n[0], "time budget is spent") {
		t.Fatalf("notice: %v", n)
	}
	// The notice came after round 2; its calls run (the call running finishes)...
	h.turnRounds.n.Store(2)
	if call() != "ran" {
		t.Fatal("the notice round's call was refused")
	}
	// ...the next round's are not.
	h.turnRounds.n.Store(3)
	if got := call(); !strings.Contains(got, "not run") {
		t.Fatalf("after the notice round: %q", got)
	}
	// A new turn: the notice is said again.
	h.turnRounds.reset()
	h.deadline.resetTurn()
	h.dropTurnScoped()
	h.noteTurnRound()
	if n := deadlineNotices(h); len(n) != 1 {
		t.Fatalf("new turn: %v", n)
	}
}

// No deadline: nothing is said, nothing is refused.
func TestDeadline_UnsetIsSilent(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	for i := 0; i < 5; i++ {
		h.noteTurnRound()
	}
	if n := deadlineNotices(h); len(n) != 0 {
		t.Fatalf("%v", n)
	}
	h.turnRounds.n.Store(9)
	r, _ := h.withDeadline(okDispatch)(context.Background(), llm.ToolCall{})
	if r.Text != "ran" || h.systemDeadline() != "" {
		t.Fatalf("%q", r.Text)
	}
}

// /limits deadline sets, shows, clears and reverts the session's budget; a
// child gets the override's remaining time.
func TestDeadline_LimitsCmd(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h.cfg.DeadlineNow = func() time.Time { return now }
	out, err := h.LimitsCmd("deadline 100m")
	if err != nil || !strings.Contains(out, "1h40m") || !strings.Contains(out, "session") {
		t.Fatalf("%q %v", out, err)
	}
	if !h.deadlineOn() {
		t.Fatal("not on")
	}
	now = now.Add(40 * time.Minute)
	if cfg := childConfig(h, 1, childRun{}, isolation{}); cfg.Deadline.Sub(now) != 54*time.Minute {
		t.Errorf("child %v", cfg.Deadline.Sub(now))
	}
	if s, _ := h.LimitsCmd(""); !strings.Contains(s, "deadline") {
		t.Errorf("/limits: %s", s)
	}
	if _, err := h.LimitsCmd("deadline off"); err != nil || h.deadlineOn() {
		t.Fatalf("off: %v", err)
	}
	if _, err := h.LimitsCmd("deadline soon"); err == nil {
		t.Error("soon accepted")
	}
	h.cfg.Deadline, h.cfg.DeadlineStart = now.Add(time.Hour), now
	if _, err := h.LimitsCmd("deadline default"); err != nil || !h.deadlineOn() {
		t.Fatalf("default: %v", err)
	}
}
