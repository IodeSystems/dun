package harness

import (
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/workstyle"
)

// taskdriver.go — the task-driver profile's three nudges (docs/modes-plan.md
// "Nudges", docs/nudges.md). Each is one line from the harness and never a
// refusal: the call it rides runs as it would have.
//
//   - probe-handoff: the main session (no parent) passes `calls` tool calls
//     in one turn of the person's: "hand the rest to a probe". Once a turn.
//   - just-do-it: the person's last message skipped questions ("just do
//     it", "go", "stop asking", "just start") and the agent asks one
//     anyway with dunctl ask (an outbox item is a plan step's, never a
//     dunctl ask): the answer carries "they said just do it". Once a message.
//   - offer-track: in that same stretch, the plan passes `steps` steps with
//     none tracked: "offer to track it". Once a message.
//
// Vanilla gets none of them: the profile is fixed for the session, so
// whether they can fire is too.

type tdState struct {
	mu sync.Mutex
	// calls: tool calls in the turn running, when it is the person's;
	// probeSaid: the probe line was given this turn.
	calls     int
	person    bool
	probeSaid bool
	// skipped: the person's last message skipped questions; askSaid and
	// trackSaid: its lines were given since.
	skipped   bool
	askSaid   bool
	trackSaid bool
}

// The lines.
const (
	tdProbeLine = "[task-driver] that is %d tool calls this turn: hand the rest to a probe sub-agent (a plan step, then dunctl agent run N), which brings back only the conclusion."
	tdAskLine   = "[task-driver] they said just do it: decide the next question yourself and state your working assumption in one line."
	tdTrackLine = "[task-driver] the plan has passed %d steps since they said just do it: say so once and offer to track it (track: <title> on the step)."
)

// tdOn: the session is task-driver's and h is its main session (no
// parent: a sub-agent's churn is its own).
func (h *Harness) tdOn() bool {
	if h == nil || h.isChild() {
		return false
	}
	n, _ := workstyle.Named(h.cfg.Profile)
	return n == workstyle.TaskDriver
}

// skipWords are what skips the questions, anywhere in the message.
var skipWords = regexp.MustCompile(`(?i)\b(just do it|just start|just go|stop asking|quit asking|don'?t ask|no more questions|no questions|just get on with it)\b`)

// skipWhole is a message that is only a go-ahead.
var skipWhole = regexp.MustCompile(`(?i)^\s*(go|go ahead|go for it|do it|proceed|start|yes,? do it|ok,? go)\s*[.!]*\s*$`)

// SkipsQuestions reports whether a person's message tells the agent to
// stop asking and get on with it.
func SkipsQuestions(text string) bool {
	return skipWhole.MatchString(text) || skipWords.MatchString(text)
}

// tdPerson is told of each message the person sends (a turn of theirs).
func (h *Harness) tdPerson(text string) {
	if !h.tdOn() {
		return
	}
	s := SkipsQuestions(text)
	h.td.mu.Lock()
	h.td.skipped, h.td.askSaid, h.td.trackSaid = s, false, false
	h.td.mu.Unlock()
}

// tdTurn is told a turn begins: person, whether it is the person's.
func (h *Harness) tdTurn(person bool) {
	if !h.tdOn() {
		return
	}
	h.td.mu.Lock()
	h.td.calls, h.td.person, h.td.probeSaid = 0, person, false
	h.td.mu.Unlock()
}

// tdRound is told of each round's tool calls (mergeForcedToolCalls): the
// probe line once the person's turn passes its budget, the track line
// once a skipped stretch's plan passes its steps.
func (h *Harness) tdRound(calls int) {
	if calls == 0 || !h.tdOn() {
		return
	}
	var lines []string
	h.td.mu.Lock()
	if h.td.person {
		h.td.calls += calls
		if lim := h.nudgeKnob(nudgeProbe, "calls"); !h.td.probeSaid && lim > 0 && h.td.calls > lim && h.nudgeOn(nudgeProbe) {
			h.td.probeSaid = true
			lines = append(lines, strings.Replace(tdProbeLine, "%d", strconv.Itoa(h.td.calls), 1))
			h.fired(nudgeProbe)
		}
	}
	check := h.td.skipped && !h.td.trackSaid
	h.td.mu.Unlock()
	if check {
		if lim := h.nudgeKnob(nudgeTrack, "steps"); lim > 0 && untrackedPast(h.currentPlan(), lim) && h.nudgeOn(nudgeTrack) {
			h.td.mu.Lock()
			said := h.td.trackSaid
			h.td.trackSaid = true
			h.td.mu.Unlock()
			if !said {
				lines = append(lines, strings.Replace(tdTrackLine, "%d", strconv.Itoa(lim), 1))
				h.fired(nudgeTrack)
			}
		}
	}
	if len(lines) == 0 {
		return
	}
	h.noteMu.Lock()
	for _, l := range lines {
		h.queue = append(h.queue, queued{kind: queuedNoticeQuiet, text: plansvc.NoticeMark + l, key: "task-driver:" + l[:24], turnScoped: true})
	}
	h.noteMu.Unlock()
}

// untrackedPast: g has more than n steps and none tracked.
func untrackedPast(g *taskgraph.Graph, n int) bool {
	if g == nil || len(g.Nodes) <= n {
		return false
	}
	for _, s := range g.Nodes {
		if planfile.TrackTitle(s) != "" {
			return false
		}
	}
	return true
}

// tdAsk is the line a dunctl ask's answer carries when the person said
// to skip the questions: "" otherwise, and once a message.
func (h *Harness) tdAsk() string {
	if !h.tdOn() || !h.nudgeOn(nudgeJustDoIt) {
		return ""
	}
	h.td.mu.Lock()
	defer h.td.mu.Unlock()
	if !h.td.skipped || h.td.askSaid {
		return ""
	}
	h.td.askSaid = true
	h.fired(nudgeJustDoIt)
	return tdAskLine
}
