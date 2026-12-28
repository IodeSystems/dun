package harness

import (
	"strings"
	"sync"
)

// autoturn.go — turns nobody asked for (USER 2026-11-18: "don't stop work
// on asks; stop senseless unrequested work").
//
// Every turn has an origin: the person's (a message they typed, or one
// they typed mid-turn that a Continue carries), user-set (a [loop] or
// [scheduled] firing: the person set it earlier), or automatic (anything
// else that starts a turn: a job's finish or report, a heartbeat that
// escalated, a child's report, a server's or a peer's wake, the settle, an
// upgrade's "[automatic] continue").
//
//   - No questions in a round dun added (autoRound): the rounds after the
//     turn-end check (idlecheck.go). dunctl ask there is not shown to the
//     person, and a file-access question is refused with the command.

// turnOrigin is who started a turn.
type turnOrigin int

const (
	originPerson  turnOrigin = iota // the person typed it (zero: a direct call)
	originUserSet                   // a [loop] or [scheduled] firing
	originAuto                      // dun's or dund's own
)

// autoState is the session's automatic-turn bookkeeping.
type autoState struct {
	mu     sync.Mutex
	origin turnOrigin // the turn running now, or the last one
	// gen counts turns begun; calls is the tool calls as the turn began.
	gen   uint64
	calls uint64
	// presence: the person was seen (control "presence") since the last
	// turn began.
	presence bool
}

// userSetText is a [loop] or [scheduled] firing (dund schedule.go).
func userSetText(t string) bool {
	return strings.HasPrefix(t, "[loop ") || strings.HasPrefix(t, "[scheduled ")
}

// PersonText reports whether text is a message the person typed: not one
// dun or dund sent in their place (a bracketed lowercase tag) and not a
// loop's or a schedule's firing.
func PersonText(text string) bool {
	t := strings.TrimSpace(text)
	return t != "" && !autoTag.MatchString(t) && !userSetText(t)
}

// textOrigin is the origin of a turn a message starts.
func textOrigin(text string) turnOrigin {
	t := strings.TrimSpace(text)
	switch {
	case userSetText(t):
		return originUserSet
	case PersonText(t):
		return originPerson
	}
	return originAuto
}

// turnBegin notes a turn starting: its origin, the tool calls so far, and
// the turn-end check's state (once per turn, not per attempt: a retried
// turn keeps its checks, retry.go).
func (h *Harness) turnBegin(o turnOrigin) {
	var calls uint64
	if h.store != nil {
		calls = h.store.toolCallsNow()
	}
	h.auto.mu.Lock()
	h.auto.origin, h.auto.calls, h.auto.presence = o, calls, false
	h.auto.gen++
	h.auto.mu.Unlock()
	h.tdTurn(o == originPerson) // the task-driver nudges' turn (taskdriver.go)
	h.idle.reset()
	// A new turn begins with nothing signaled (signal.go).
	h.signal.reset()
	// A turn's first signal_state is no repeat of the last turn's
	// (loopguard.go, signalRepeat). Other tools' runs go on across turns.
	h.loop.resetSignal()
	if h.store != nil { // a reply from before the turn is not this turn's (textcall.go)
		if e, ok := h.store.lastRoundEntry(); ok {
			h.idle.textCallSeen(e.ID)
		}
	}
	h.untilTurnBegin()
}

// turnOriginNow is the running (or last) turn's origin and its tool calls
// so far.
func (h *Harness) turnOriginNow() (turnOrigin, uint64) {
	h.auto.mu.Lock()
	o, c := h.auto.origin, h.auto.calls
	h.auto.mu.Unlock()
	var now uint64
	if h.store != nil {
		now = h.store.toolCallsNow()
	}
	return o, now - c
}

// notePresence: the person is here (control "presence").
func (h *Harness) notePresence() {
	h.auto.mu.Lock()
	h.auto.presence = true
	h.auto.mu.Unlock()
}

// queuedPersonText returns the first message the person wrote in the buffer
// (typed mid-turn, or a `dun msg` from a shell), and true if one exists.
func (h *Harness) queuedPersonText() (string, bool) {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	for _, q := range h.queue {
		if q.kind == queuedUser && PersonText(q.text) || q.person {
			return q.text, true
		}
	}
	return "", false
}
