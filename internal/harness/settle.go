package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// settle.go — the quiet wake (docs/attention.md, "Delayed settle").
// Interactive mode has no end-of-turn check: the person reads the last
// message. TB2.1 at GLM-5.3 low effort (2026-11-07) showed models in dun
// and pi declaring victory after a few steps; dun's immediate check turned
// some failing trials into passes, but only with no one to ask.
//
// So: when a turn the person started has used tools and ended, the session
// may settle. The timer runs only while there is open work to review
// (settleOpen; Carl 2026-12-09, narrowing USER 2026-11-07): a plan node
// that is ready or doing with no child working it, a blocked node, or news
// queued that no turn has read. A tool turn that leaves none arms nothing.
// The person replying (Say, a new turn) cancels it: they are the check. A
// presence ping (control "presence": the TUI, the web client, the ACP
// bridge) restarts it. If it runs out and the work is still open, ONE wake
// carries the settle prompt with what is open; the model compares what it
// did with what was asked, finishes what needs no one, and ends with a
// status.
//
// Decisions (USER 2026-11-07): the delay is 2 minutes, --settle-delay or
// DUN_SETTLE_DELAY (0 is off); a settle is a dun-originated wake and may
// start a turn; its report stays in the context like any entry; its PROMPT
// is dropped when the next turn starts (it is about the turn that ran it);
// only the main agent, only interactive.
//
// Rules the code keeps:
//   - Only the person's turn (Ask with their message; not a [scheduled],
//     [loop] or [automatic] one: USER 2026-11-18) makes the session
//     eligible. A Continue that delivers their message (typed mid-turn,
//     published by the continuation, or lifted into one of its tool
//     results) is their turn too (i_1m6wcq3zqank88eyxjjnbp). Firing ends
//     the eligibility, so the settle turn can never arm another: once per
//     user message, by construction.
//   - Open work is checked at both ends: as any turn ends while eligible
//     (a job's wake turn may leave a node stalled), and as the timer fires
//     (a child may have taken the node meanwhile). Nothing open at the
//     fire: no wake, still eligible.
//   - The timer never starts a turn on top of a running one. If it runs out
//     during a turn (a job's wake turn), it starts again: the turn that ends
//     is when the person could first have read, so the delay is counted anew.
//   - "Used tools" is counted where the model's tool calls arrive
//     (mergeForcedToolCalls), not guessed from text.
//   - Owed state is a sidecar written when the timer arms and removed when
//     the settle is answered, so a crash is covered as well as a clean exit.
//   - A settle turn starts no /until run (untilTurnBegin): the person did not
//     ask for it.

const (
	// settleTag marks the prompt's history entry, so dropTagged finds it.
	settleTag = "settle"

	defaultSettleDelay = 2 * time.Minute

	settlePrompt = "[settle] The user has been away since your last reply. Compare what you did with what they asked; " +
		"finish what you can without them; then end with a short status: done (what was done), remaining (what is left, " +
		"and that you continue), needs you (a decision only the user can make), or waiting on (which job or agent, and " +
		"what for; then end the turn: its finish wakes you. Set reports with jobs({job, every_secs}) only if you must act on " +
		"its progress before it ends)."

	// settleResumeNote rides the first user turn of a resumed session whose
	// settle was owed. No request is sent for it.
	settleResumeNote = "[settle] The last turn's check did not finish: before the new request, say briefly what was done and what remains."
)

// settleState is the timer and what hangs on it. The zero value is ready.
type settleState struct {
	mu    sync.Mutex
	timer *time.Timer
	gen   uint64 // a firing timer whose gen is not current is stale
	armed bool   // the timer runs
	fired bool   // the prompt is queued, or its turn has not finished
	turns int    // turns running now (Ask, Continue)
	// eligible: the person's tool turn ended and no settle has fired since;
	// a turn's end arms the timer while work is open. now: the settle turn
	// runs.
	eligible, now bool
	// resumeOwed: the sidecar said a settle was owed at start. resumeNow: the
	// user turn being prepared carries the note.
	resumeOwed, resumeNow bool
	closed                bool
	tools                 atomic.Int64 // tool calls the model made this turn
}

// settleFile is the session's owed-settle sidecar.
func settleFile(sessionFile string) string {
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".settle.json"
}

// settleDelay is the wait, 0 when settle is off: Config.SettleDelay
// (negative: off; taken as it is, not in ms), else the settle nudge
// (nudges.go): DUN_SETTLE_DELAY, else config.json, else 2 minutes.
func (h *Harness) settleDelay() time.Duration {
	switch d := h.cfg.SettleDelay; {
	case d < 0:
		return 0
	case d > 0:
		return d
	}
	st := h.nudgeAt(nudgeSettle)
	if !st.On {
		return 0
	}
	return time.Duration(st.Knob("delay_ms")) * time.Millisecond
}

// settleOn: only the main agent, only where a person may come back.
func (h *Harness) settleOn() bool {
	return h != nil && !h.isChild() && !h.cfg.NonInteractive && h.settleDelay() > 0
}

// settleBegin runs where a turn starts, before prepareTurn. user is a turn
// the person started (Ask): it cancels the timer, answers the owed settle and
// drops the old settle prompt. It reports whether this turn is the settle
// turn (a Continue with the prompt in it).
func (h *Harness) settleBegin(user bool) (settleTurn bool) {
	if !h.settleOn() {
		return false
	}
	s := &h.settle
	if user {
		h.settleCancel()
	}
	s.mu.Lock()
	s.turns++
	s.tools.Store(0)
	if user {
		s.resumeNow, s.resumeOwed = s.resumeOwed, false
	} else {
		settleTurn = s.fired
	}
	s.now = settleTurn
	s.mu.Unlock()
	if !settleTurn {
		// The prompt described the turn it started; no later turn needs it.
		h.store.dropTagged(settleTag)
	}
	if user {
		h.settleOwe(false)
	}
	return settleTurn
}

// settleEnd runs where a turn ends. A user turn that used tools and did not
// fail makes the session eligible; any turn's end then arms the timer if
// work is open. The settle turn, finished, clears the owed state; one that
// failed stays owed.
func (h *Harness) settleEnd(user, settleTurn bool, err error) {
	if !h.settleOn() {
		return
	}
	open := h.settleOpen() // before s.mu: it reads the plan, the children, the queue
	s := &h.settle
	s.mu.Lock()
	defer s.mu.Unlock()
	s.turns--
	if settleTurn {
		s.now = false
	}
	// The settle turn first: one the person's message reached mid-turn is
	// also theirs, and the settle it arms below must stay owed.
	if settleTurn && err == nil {
		s.fired = false
		h.settleOwe(false)
	}
	if user && err == nil && s.tools.Load() > 0 {
		s.eligible = true
	}
	if s.eligible && !s.armed && !s.fired && !s.closed && open != "" {
		h.settleStartLocked()
		h.settleOwe(true)
	}
}

// settleTurnNow: the settle turn is running.
func (h *Harness) settleTurnNow() bool {
	s := &h.settle
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now
}

// settleOpen is the open work a settle would review, "" with none (Carl
// 2026-12-09): plan nodes ready or doing that no child works (the main
// agent's own count as worked while one of its jobs runs: the job's end
// wakes it), blocked nodes (a decision waits), and news queued that no turn
// has read. Archived nodes are not counted.
func (h *Harness) settleOpen() string {
	var parts []string
	if g, err := (planStore{h}).View(context.Background()); err == nil {
		jobs := -1 // read once, at the first own node
		var stalled, blocked []string
		for _, n := range g.Nodes {
			if proto.IsAskNode(n.Details) {
				continue // bookkeeping, not work (proto.AskTag)
			}
			switch n.Status {
			case taskgraph.Blocked:
				blocked = append(blocked, n.ID)
				continue
			case taskgraph.Todo:
				if planfile.IsLow(n) {
					continue // low priority: not started on its own
				}
				if ok, _ := planfile.CanStart(&g, n.ID); !ok {
					continue // what it waits on is counted
				}
			case taskgraph.Doing:
			default:
				continue
			}
			if _, ok := ownerChild(n.Owner); ok {
				if k := h.kidOn(n.ID); k != nil && k.running {
					continue // a step's child works it (stepchild.go)
				}
			} else if k, _, ok := planChildNum(n.Owner); ok {
				if h.settleChildWorks(k) {
					continue
				}
			} else {
				if jobs < 0 {
					jobs = len(h.RunningJobs())
				}
				if jobs > 0 {
					continue
				}
			}
			stalled = append(stalled, n.ID)
		}
		if len(stalled) > 0 {
			parts = append(parts, "plan node(s) "+strings.Join(stalled, ", ")+" with no one working them")
		}
		if len(blocked) > 0 {
			parts = append(parts, "blocked node(s) "+strings.Join(blocked, ", "))
		}
	}
	h.noteMu.Lock()
	unread := 0
	for _, q := range h.queue {
		if q.policy().causesTurn && q.tag != settleTag {
			unread++
		}
	}
	h.noteMu.Unlock()
	if unread > 0 {
		parts = append(parts, fmt.Sprintf("%d report(s) not read yet", unread))
	}
	return strings.Join(parts, "; ")
}

// settleChildWorks: in-process child k runs.
func (h *Harness) settleChildWorks(k int) bool {
	if sa := h.agentByID(k); sa != nil {
		if st, _, _, _ := sa.snapshot(); st == agentRunning {
			return true
		}
	}
	return false
}

// settleStartLocked (re)starts the timer. s.mu is held.
func (h *Harness) settleStartLocked() {
	s := &h.settle
	if s.timer != nil {
		s.timer.Stop()
	}
	s.gen++
	g := s.gen
	s.armed = true
	s.timer = time.AfterFunc(h.settleDelay(), func() { h.settleFire(g) })
}

// settleCancel stops the timer and takes back a queued prompt: the user
// answered. Safe on any goroutine, before the harness is a harness.
func (h *Harness) settleCancel() {
	s := &h.settle
	s.mu.Lock()
	was := s.armed || s.fired
	if s.timer != nil {
		s.timer.Stop()
	}
	s.gen++
	s.armed, s.fired, s.eligible = false, false, false
	s.mu.Unlock()
	if was {
		h.drain(func(q queued) bool { return q.tag == settleTag })
		h.settleOwe(false)
	}
}

// SettlePresence is a client's word that the person is here (control
// "presence": the TUI's keys and scrolls, the web client's typing, scrolling
// and focus, anything an ACP editor sends): a running timer starts again. After the timer has fired, or
// during a turn, it does nothing: typing is not a reply, and a started settle
// turn is cut only by a sent message.
func (h *Harness) SettlePresence() {
	h.notePresence() // the idle suggestion may follow a turn nobody typed (suggest.go)
	s := &h.settle
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.armed && !s.closed && s.turns == 0 {
		h.settleStartLocked()
	}
}

// settleFire queues the prompt, with what is open, and wakes the driver.
// With nothing open it stands down: no wake, still eligible.
func (h *Harness) settleFire(gen uint64) {
	open := h.settleOpen()
	s := &h.settle
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen != s.gen || !s.armed || s.closed {
		return
	}
	if s.turns > 0 {
		h.settleStartLocked() // never on top of a turn: count the delay anew
		return
	}
	if open == "" {
		s.armed = false
		h.settleOwe(false)
		return
	}
	s.armed, s.fired, s.eligible = false, true, false
	h.fired(nudgeSettle)
	h.noteMu.Lock()
	h.queue = append(h.queue, queued{kind: queuedNotification, text: settlePrompt + " Open now: " + open + ".", tag: settleTag})
	h.noteMu.Unlock()
	select {
	case h.wake <- struct{}{}:
	default: // a turn is already due
	}
}

// settleClose stops the timer with the harness. The sidecar stays: the settle
// is still owed.
func (h *Harness) settleClose() {
	s := &h.settle
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
	}
}

// settleOwe records in the sidecar whether a settle is owed.
func (h *Harness) settleOwe(owed bool) {
	if h.cfg.SessionFile == "" {
		return
	}
	f := settleFile(h.cfg.SessionFile)
	if !owed {
		_ = os.Remove(f)
		return
	}
	b, _ := json.Marshal(map[string]bool{"owed": true})
	_ = fsutil.WriteAtomic(f, append(b, '\n'), 0o600)
}

// settleResume reads the sidecar at start.
func (h *Harness) settleResume() {
	if !h.settleOn() || h.cfg.SessionFile == "" {
		return
	}
	if b, err := os.ReadFile(settleFile(h.cfg.SessionFile)); err == nil {
		var d struct {
			Owed bool `json:"owed"`
		}
		if json.Unmarshal(b, &d) == nil && d.Owed {
			h.settle.resumeOwed = true
		}
	}
}

// settleResumeAside puts the resume note on the user turn being prepared.
// Called from prepareTurn after dropTurnScoped, which would drop it earlier.
func (h *Harness) settleResumeAside() {
	s := &h.settle
	s.mu.Lock()
	now := s.resumeNow
	s.resumeNow = false
	s.mu.Unlock()
	if now {
		h.AsideWith(settleResumeNote, AsideOpts{Key: "settle-resume", TurnScoped: true})
	}
}
