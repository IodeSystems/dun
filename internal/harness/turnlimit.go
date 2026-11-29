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

// turnLimit is the cap: --tool-call-turn-limit (Config.TurnLimit), else
// DUN_MAX_TURNS, else 400.
func (h *Harness) turnLimit() int {
	if h != nil && h.cfg.TurnLimit > 0 {
		return h.cfg.TurnLimit
	}
	if v := os.Getenv("DUN_MAX_TURNS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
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

// systemTurnLimit is the system prompt's line for it, at the default share.
func systemTurnLimit(limit int) string { return systemTurnLimitAt(limit, turnLimitWarnPct, true) }

// systemTurnLimitAt is the line with the warning at pct percent, or with no
// warning when warn is false (the turn-limit-warn nudge off).
func systemTurnLimitAt(limit, pct int, warn bool) string {
	if !warn {
		return fmt.Sprintf("\n\nA turn may make at most %d rounds of tool calls; at %d the turn is cut off.", limit, limit)
	}
	return fmt.Sprintf("\n\nA turn may make at most %d rounds of tool calls; at %d you are warned, and at %d the turn is cut off.",
		limit, turnLimitWarnRoundAt(limit, pct), limit)
}

// systemTurnLimit is h's line, the turn-limit-warn nudge in force.
func (h *Harness) systemTurnLimit() string {
	st := h.nudgeAt(nudgeTurnLimit)
	return systemTurnLimitAt(h.turnLimit(), st.Knob("warn_pct"), st.On)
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
