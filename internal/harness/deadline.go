package harness

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// deadline.go — the wall-time deadline (--deadline, DUN_DEADLINE): the agent
// is told how much time it has and, at each warn percentage of it, how much
// is left. Timeouts are the biggest separable loss in a benchmark run; an
// agent that does not know the clock does not hurry.
//
// Off when unset. The `deadline` nudge's knobs are the three percentages.

// deadlineChildMargin is the share of the parent's remaining time a child
// does not get, so the parent has time to read the report.
const deadlineChildMargin = 10 // percent

// ParseDeadline reads spec as an RFC3339 time or a duration counted from
// now. "" and "0" are unset (zero time, nil error).
func ParseDeadline(spec string, now time.Time) (time.Time, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" || spec == "0" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, spec); err == nil {
		return t, nil
	}
	if d, err := time.ParseDuration(spec); err == nil && d > 0 {
		return now.Add(d), nil
	}
	if n, err := strconv.ParseFloat(spec, 64); err == nil && n > 0 { // bare seconds
		return now.Add(time.Duration(n * float64(time.Second))), nil
	}
	return time.Time{}, fmt.Errorf("deadline %q: want an RFC3339 time or a duration such as 45m", spec)
}

// deadlineState is a harness's deadline bookkeeping.
type deadlineState struct {
	fired atomic.Uint32 // bit i: warn threshold i was said
}

func (h *Harness) deadlineNow() time.Time {
	if h.cfg.DeadlineNow != nil {
		return h.cfg.DeadlineNow()
	}
	return time.Now()
}

// deadlineOn reports whether a deadline is set and its nudge is on.
func (h *Harness) deadlineOn() bool {
	return h != nil && !h.cfg.Deadline.IsZero() && h.nudgeAt(nudgeDeadline).On
}

// deadlineTotal is D: the time from the session's start to the deadline.
func (h *Harness) deadlineTotal() time.Duration {
	return h.cfg.Deadline.Sub(h.cfg.DeadlineStart)
}

// deadlineLeft is the time left; negative when past.
func (h *Harness) deadlineLeft() time.Duration {
	return h.cfg.Deadline.Sub(h.deadlineNow())
}

// fmtDeadline is d as "1h05m", "12m" or "40s".
func fmtDeadline(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d >= time.Hour:
		d = d.Round(time.Minute)
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	case d >= 2*time.Minute:
		return fmt.Sprintf("%dm", int(d.Round(time.Minute).Minutes()))
	}
	return fmt.Sprintf("%ds", int(d.Round(time.Second).Seconds()))
}

// systemDeadline is the system prompt's line; "" when no deadline is set.
func (h *Harness) systemDeadline() string {
	if !h.deadlineOn() {
		return ""
	}
	return fmt.Sprintf("\n\nYou have %s of wall time; check-ins will tell you what's left.", fmtDeadline(h.deadlineTotal()))
}

// deadlineTimeLeft is " (<X> of wall time left)" for a notice that carries
// the time; "" when no deadline is set.
func (h *Harness) deadlineTimeLeft() string {
	if !h.deadlineOn() {
		return ""
	}
	return fmt.Sprintf(" (%s of wall time left)", fmtDeadline(h.deadlineLeft()))
}

// deadlineAdvice is the notice's advice at pct percent of the time used.
func deadlineAdvice(pct int) string {
	switch {
	case pct >= 90:
		return "stop exploring: make the deliverable pass its checks now and stop."
	case pct >= 75:
		return "finish the current step; skip optional work."
	}
	return "keep to the plan; start nothing you cannot finish."
}

// noteDeadline says, at a round boundary, the highest warn threshold the
// clock has crossed that was not said yet; once per threshold.
func (h *Harness) noteDeadline() {
	if !h.deadlineOn() {
		return
	}
	total := h.deadlineTotal()
	if total <= 0 {
		return
	}
	st := h.nudgeAt(nudgeDeadline)
	used := int(float64(total-h.deadlineLeft()) / float64(total) * 100)
	crossed := -1
	for i, k := range []string{"warn1", "warn2", "warn3"} {
		if p := st.Knob(k); p > 0 && used >= p {
			crossed = i
		}
	}
	if crossed < 0 {
		return
	}
	// Every threshold up to the crossed one is spent; say the top one only.
	mask := uint32(1)<<(crossed+1) - 1
	for {
		old := h.deadline.fired.Load()
		if old&(1<<crossed) != 0 {
			return
		}
		if h.deadline.fired.CompareAndSwap(old, old|mask) {
			break
		}
	}
	h.fired(nudgeDeadline)
	pct := st.Knob([]string{"warn1", "warn2", "warn3"}[crossed])
	h.AsideWith(fmt.Sprintf("[deadline] %s left of %s. %s", fmtDeadline(h.deadlineLeft()), fmtDeadline(total), deadlineAdvice(pct)),
		AsideOpts{Key: "deadline", Tag: "deadline"})
}

// deadlineForChild is the deadline a child gets: the parent's remaining
// time less the margin, from now. Zero when the parent has none.
func deadlineForChild(parent *Harness) (deadline, start time.Time) {
	if parent == nil || parent.cfg.Deadline.IsZero() {
		return time.Time{}, time.Time{}
	}
	now := parent.deadlineNow()
	rem := parent.cfg.Deadline.Sub(now)
	if rem < time.Second {
		rem = time.Second
	}
	return now.Add(rem * (100 - deadlineChildMargin) / 100), now
}
