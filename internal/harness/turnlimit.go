package harness

import (
	"fmt"
	"os"
	"strconv"
	"sync/atomic"
)

// turnlimit.go — the cap on tool-call rounds in one turn, said up front and
// warned of before it cuts (USER 2026-11-07). Without the warning the cut
// came mid-loop with nothing written: TB2.1 polyglot-rust-c spent its 150
// rounds adding one "*/" per edit and ended with no file that compiled.

// defaultTurnLimit suits a coding agent working through a large task.
const defaultTurnLimit = 400

// turnLimitWarnPct is the share of the limit, in percent, at which the
// model is warned (the turn-limit-warn nudge's warn_pct).
const turnLimitWarnPct = 80

// unattendedTurnLimit is the default for a --non-interactive run (a script,
// a benchmark). Such a run is ONE turn under an outside clock (--timeout,
// whose budget warns the model and then gives it a grace: budget.go), so
// the round cap only cut work short: Terminal-Bench 2026-12-05, three trials
// ended at 400 rounds after ~45 minutes of a 3-hour budget. Here it is only a
// guard against a runaway that the clock would take hours to stop.
const unattendedTurnLimit = 2000

// clockedTurnLimit is the cap of a --non-interactive run under a --timeout:
// none that binds. The clock already warns and stops the run (budget.go), and
// the model answering ends it; a round count is a second, worse clock — at
// ~9 rounds a minute, 2000 rounds is under 4 hours, short of a long task's
// limit (Carl 2026-12-07: "doesn't a result end the run?"). Not zero: the
// agent loop reads 0 as its own default of 100.
const clockedTurnLimit = 1 << 30

// turnLimit is the cap: --tool-call-turn-limit (Config.TurnLimit), else
// DUN_MAX_TURNS, else no cap in a --non-interactive run under a --timeout,
// 2000 in one without, and 400 otherwise.
func (h *Harness) turnLimit() int {
	if h != nil && h.cfg.TurnLimit > 0 {
		return h.cfg.TurnLimit
	}
	if v := os.Getenv("DUN_MAX_TURNS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	if h != nil && h.cfg.NonInteractive {
		if at, _ := h.deadlineWindow(); !at.IsZero() {
			return clockedTurnLimit
		}
		return unattendedTurnLimit
	}
	return defaultTurnLimit
}

// turnLimitWarnRound is the round at which the warning is given, at the
// default share.
func turnLimitWarnRound(limit int) int { return turnLimitWarnRoundAt(limit, turnLimitWarnPct) }

// turnLimitWarnRoundAt is the round at pct percent of limit, at least 1.
func turnLimitWarnRoundAt(limit, pct int) int {
	n := limit * pct / 100
	if n < 1 {
		n = 1
	}
	return n
}

// turnRounds counts this turn's rounds; prepareTurn resets it.
type turnRounds struct {
	n      atomic.Int64
	warned atomic.Bool
}

func (r *turnRounds) reset() { r.n.Store(0); r.warned.Store(false) }

// turnLimitTag starts the warning's text.
const turnLimitTag = "[turn limit] "

// noteTurnRound counts one round (noteUsage) and warns once at the 80% mark.
func (h *Harness) noteTurnRound() {
	h.noteDeadline()
	h.noteBoxes() // a running step past its time box (box.go)
	limit := h.turnLimit()
	n := int(h.turnRounds.n.Add(1))
	st := h.nudgeAt(nudgeTurnLimit)
	if !st.On || n < turnLimitWarnRoundAt(limit, st.Knob("warn_pct")) || !h.turnRounds.warned.CompareAndSwap(false, true) {
		return
	}
	h.fired(nudgeTurnLimit)
	h.AsideWith(fmt.Sprintf(turnLimitTag+"%d of this turn's %d tool-call rounds are used; %d are left before the turn is cut off. "+
		"Write your result now (the file, the answer, the fix), check it once, and end the turn. Do not start a new approach.",
		n, limit, limit-n), AsideOpts{Key: "turn-limit", TurnScoped: true})
}
