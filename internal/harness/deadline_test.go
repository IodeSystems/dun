package harness

import (
	"strings"
	"testing"
	"time"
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
	step(91, 3, "stop exploring: make the deliverable pass its checks now and stop.")
	step(99, 3, "")
}

// A jump past two thresholds says the highest only.
func TestDeadline_JumpSaysTopOnly(t *testing.T) {
	h, now := deadlineHarness(t, 100*time.Minute)
	*now = now.Add(95 * time.Minute)
	h.noteTurnRound()
	h.noteTurnRound()
	if n := deadlineNotices(h); len(n) != 1 || !strings.Contains(n[0], "stop exploring") {
		t.Fatalf("%v", n)
	}
}

func TestDeadline_SystemLineOnlyWhenSet(t *testing.T) {
	h, _ := deadlineHarness(t, 45*time.Minute)
	if s := h.systemDeadline(); !strings.Contains(s, "You have 45m of wall time; check-ins will tell you what's left.") {
		t.Errorf("line: %q", s)
	}
	h.cfg.Deadline = time.Time{}
	if s := h.systemDeadline(); s != "" {
		t.Errorf("unset: %q", s)
	}
	if s := h.leanSystem(); strings.Contains(s, "wall time") {
		t.Errorf("lean unset: %q", s)
	}
	h.cfg.Deadline = h.cfg.DeadlineStart.Add(time.Hour)
	if s := h.leanSystem(); !strings.Contains(s, "You have 1h00m of wall time") {
		t.Errorf("lean set: %q", s)
	}
}

func TestDeadline_ChildInherits(t *testing.T) {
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
