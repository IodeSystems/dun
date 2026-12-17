package harness

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// deadline.go — the wall-time deadline, beside the turn limit
// (turnlimit.go): the person's time budget for the session (--deadline,
// DUN_DEADLINE, /limits deadline). The model is told the budget and, at each
// warn percentage of it, how much is left (noteDeadline runs at the same
// round boundary as the turn limit's warning; the percentages are the
// `deadline` nudge's knobs). At the deadline the session stops the way a
// turn stops: the call running finishes, one more round carries the notice
// and the model writes what is done and what is left, and calls after that
// are not run (withDeadline); a model that keeps calling is interrupted.
//
// Kept apart from the turn limit: that one counts a turn's rounds and
// resets each turn; this is a clock over the whole session, set at run
// time, inherited by children.
//
// Off when unset: no prompt line, no notice, no refusal.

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

	// Session override (/limits deadline), on the root: set is true when
	// the override is in force; at is its time (zero: off), start its start.
	mu    sync.Mutex
	set   bool
	at    time.Time
	start time.Time

	// This turn: stopRound is the round the stop notice was said after (0:
	// not said); refused counts calls not run since.
	stopRound atomic.Int64
	refused   atomic.Int64
}

func (d *deadlineState) resetTurn() { d.stopRound.Store(0); d.refused.Store(0) }

// deadlineRefusalCap is how many calls past the deadline are refused in a
// turn before the turn is interrupted.
const deadlineRefusalCap = 6

// window is the deadline and its start in force for h: the root's /limits
// override if set, else the config's (a child's is its own, from its parent).
func (h *Harness) deadlineWindow() (at, start time.Time) {
	if h == nil {
		return
	}
	if !h.isChild() {
		d := &h.deadline
		d.mu.Lock()
		set, a, s := d.set, d.at, d.start
		d.mu.Unlock()
		if set {
			return a, s
		}
	}
	return h.cfg.Deadline, h.cfg.DeadlineStart
}

func (h *Harness) deadlineNow() time.Time {
	if h.cfg.DeadlineNow != nil {
		return h.cfg.DeadlineNow()
	}
	return time.Now()
}

// deadlineOn reports whether a deadline is set and its nudge is on.
func (h *Harness) deadlineOn() bool {
	if h == nil {
		return false
	}
	at, _ := h.deadlineWindow()
	return !at.IsZero() && h.nudgeAt(nudgeDeadline).On
}

// deadlineTotal is D: the time from the session's start to the deadline.
func (h *Harness) deadlineTotal() time.Duration {
	at, start := h.deadlineWindow()
	return at.Sub(start)
}

// deadlineLeft is the time left; negative when past.
func (h *Harness) deadlineLeft() time.Duration {
	at, _ := h.deadlineWindow()
	return at.Sub(h.deadlineNow())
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
	return fmt.Sprintf("\n\nThe person set a wall-time budget of %s for this session; notices will tell you what is left. At the deadline you stop: write what is done and what is left.", fmtDeadline(h.deadlineTotal()))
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
		return "wrap up: stop exploring, make what you have work, and be ready to say what is left."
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
	if h.deadlineLeft() <= 0 {
		h.noteDeadlinePast(total)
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
	text := fmt.Sprintf("[deadline] %s left of %s. %s", fmtDeadline(h.deadlineLeft()), fmtDeadline(total), deadlineAdvice(pct))
	if jobs := h.jobsLs(); jobs != noJobsLine {
		text += "\n" + jobs
	}
	h.AsideWith(text, AsideOpts{Key: "deadline", Tag: "deadline"})
}

// noteDeadlinePast says the deadline has passed, once a turn, at the round
// boundary: finish the call running, write the status, end the turn.
func (h *Harness) noteDeadlinePast(total time.Duration) {
	round := h.turnRounds.n.Load() + 1 // the round that just ended; noteTurnRound counts it next
	if !h.deadline.stopRound.CompareAndSwap(0, round) {
		return
	}
	h.fired(nudgeDeadline)
	text := fmt.Sprintf("[deadline] The %s time budget is spent. Tool calls from here on are not run. "+
		"Write a short status now: what is done, what is left, and where it stands; then end the turn.", fmtDeadline(total))
	if jobs := h.jobsLs(); jobs != noJobsLine {
		text += "\nStill running:\n" + jobs
	}
	h.AsideWith(text, AsideOpts{Key: "deadline", Tag: "deadline", TurnScoped: true})
}

// withDeadline is the dispatcher inside withInterrupt: after the deadline's
// notice round, a call is not run and says why; a model that keeps calling
// is interrupted.
func (h *Harness) withDeadline(inner agent.ToolDispatcher) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if r := h.deadline.stopRound.Load(); r > 0 && h.turnRounds.n.Load() > r {
			if h.deadline.refused.Add(1) > deadlineRefusalCap {
				h.Interrupt("the time budget was spent")
			}
			return llm.TextResult("ERROR: not run — the time budget is spent. Write a short status (done, left) and end the turn."), nil
		}
		return inner(ctx, tc)
	}
}

// DeadlineCmd is /limits deadline: "<duration|RFC3339>" sets the budget for
// this session (a duration counts from now), "off" clears it, "default"
// goes back to --deadline / DUN_DEADLINE.
func (h *Harness) DeadlineCmd(arg string) (string, error) {
	r := h.root()
	d := &r.deadline
	now := r.deadlineNow()
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "default", "reset":
		d.mu.Lock()
		d.set = false
		d.mu.Unlock()
	case "off", "none":
		d.mu.Lock()
		d.set, d.at, d.start = true, time.Time{}, time.Time{}
		d.mu.Unlock()
	default:
		at, err := ParseDeadline(arg, now)
		if err != nil {
			return "", err
		}
		if at.IsZero() {
			return "", fmt.Errorf("deadline %q: want a duration such as 45m, an RFC3339 time, off or default", arg)
		}
		d.mu.Lock()
		d.set, d.at, d.start = true, at, now
		d.mu.Unlock()
	}
	d.fired.Store(0) // the warnings are said again for the new clock
	d.resetTurn()
	r.budgetSave() // the session budget's wall time (sessionbudget.go)
	return "deadline " + r.deadlineLine(), nil
}

// deadlineLine is the deadline in force, "none (default)" or "35m left of 1h (session)".
func (h *Harness) deadlineLine() string {
	at, start := h.deadlineWindow()
	src := "default"
	h.deadline.mu.Lock()
	if h.deadline.set {
		src = "session"
	} else if !at.IsZero() {
		src = "flag or env"
	}
	h.deadline.mu.Unlock()
	if at.IsZero() {
		return "none (" + src + ")"
	}
	return fmt.Sprintf("%s left of %s (%s)", fmtDeadline(at.Sub(h.deadlineNow())), fmtDeadline(at.Sub(start)), src)
}

// deadlineForChild is the deadline a child gets: the parent's remaining
// time less the margin, from now. Zero when the parent has none.
func deadlineForChild(parent *Harness) (deadline, start time.Time) {
	at, _ := parent.deadlineWindow()
	if parent == nil || at.IsZero() {
		return time.Time{}, time.Time{}
	}
	now := parent.deadlineNow()
	rem := at.Sub(now)
	if rem < time.Second {
		rem = time.Second
	}
	return now.Add(rem * (100 - deadlineChildMargin) / 100), now
}
