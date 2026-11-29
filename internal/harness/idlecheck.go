package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
)

// idlecheck.go — what dun says when the model is about to end a turn
// (agent.Session.OnIdle). Asked once per turn, and once more after a file
// edit or write made since (idleRearm); never a third time. An exec does not
// re-arm it: the check itself asks the model to run what it produced, so an
// exec after it is nearly always that verification, and counting it would
// buy a second check on almost every task (review, 2026-11-07).
//
// --non-interactive: no one reviews the result, so a turn that did work (more
// than one round) ends only after the model has checked the task's stated
// requirements against what it produced. Measured need: TB2.1 2026-11-07,
// nginx-request-logging put a directive in the wrong file the task named;
// the system prompt's finish-and-check line alone did not catch it.
//
// Interactive: the person is there and reads the final message, so no extra
// round, unless the plan still has open nodes: the model then finishes them,
// or marks them done or dropped (USER 2026-11-07). Both modes list the open
// nodes with their done_when.
//
// Bounds (USER 2026-11-18): no check in an automatic turn (autoturn.go)
// that made no tool call; a blocked node is not listed (it waits on the
// person); the open nodes are not listed again while the plan is unchanged
// since the last check, in this turn or an earlier one; the count is the
// turn's, not the attempt's (turnBegin), so a retried turn gets no new
// checks. A text-only reply right after a person's mid-turn message ends
// the turn with no check (midreply.go).
//
// Asks (asktool.go, USER 2026-11-18): in a turn the person started, the
// intake while it has messages and each ask the turn touched and did not
// mark; asks are not among the open nodes listed.

// idleChecklist is the --non-interactive check.
// The wording keeps the turn open when a requirement fails: TB2.1
// winning-avg-corewars (2026-11-07) found 35% where 75% was required, wrote
// "I should attempt to improve stone before finishing — but I'm in an
// idle_check asking to verify and give final message", and stopped; pi kept
// working and passed.
const idleChecklist = "Before you end the turn: list each requirement the task states (file paths, names, formats, values, behaviors) and check each against what you produced now: run it where it can run, read it only where it cannot. If any is not met and you can still work on it, do not end the turn: keep working until it is met. End the turn only when every requirement is met, or when one cannot be met; then say which and why."

// idlePlanOpen is the note when the main agent's plan has open nodes: each
// one's title and done_when, so the model checks the plan's own terms, not
// only the task's (USER 2026-11-07).
const idlePlanOpen = "Open plan nodes:\n%s\nFinish each, or mark it done with how done_when was met, or drop it with why."

// idlePlanMax is how many open nodes the note lists; plan_show ($DUN_PLAN in
// lean) has the rest.
const idlePlanMax = 10

// idleOpenNodes lists the main agent's open nodes, one line each: id, title,
// done_when. "" with none.
func (h *Harness) idleOpenNodes() string {
	g, err := planStore{h}.View(context.Background())
	if err != nil {
		return ""
	}
	var lines []string
	more := 0
	for _, n := range g.Nodes {
		if n.Owner != "" || !planOpen(n) || n.Status == taskgraph.Blocked {
			continue
		}
		if len(lines) == idlePlanMax {
			more++
			continue
		}
		lines = append(lines, fmt.Sprintf("- %s %s; done_when: %s", n.ID, n.Title, n.DoneWhen))
	}
	if more > 0 {
		rest := "plan_show"
		if h.cfg.Lean {
			rest = "$DUN_PLAN" // lean has no plan tools
		}
		lines = append(lines, fmt.Sprintf("- and %d more (%s)", more, rest))
	}
	return strings.Join(lines, "\n")
}

// idleChecksMax is how many checks one turn gets: the first, and one more
// after a change made since it (idleRearm). No more, so a model and the
// check cannot ping-pong.
const idleChecksMax = 2

// idleRearm starts the second check; %s is the change.
const idleRearm = "You %s after the last check: check the requirements again against what is there now."

// onIdle is agent.Session.OnIdle. Its count of checks is agentkit's for
// one Session.Turn call, which a retry starts again; the turn's own count
// (idleState.n) is what bounds it.
func (h *Harness) onIdle(_ context.Context, rounds, _ int) string {
	// A tool call written as text first: the check would read a turn whose
	// work never ran (textcall.go).
	if note := h.textCallCheck(); note != "" {
		return note
	}
	// A text-only reply to the person's mid-turn message: the turn ends on
	// it, with no check that sends the model back to its tools (midreply.go).
	if h.midAnswered() {
		return ""
	}
	asks := h.idle.count()
	if asks >= idleChecksMax {
		return ""
	}
	if asks == 0 {
		// A wake that did no tool work has nothing to check.
		if o, calls := h.turnOriginNow(); o == originAuto && calls == 0 {
			return ""
		}
	}
	var change string
	if asks > 0 {
		// Checked once: again only after a change (full5
		// break-filter-js-from-html, 2026-11-07: the model rewrote the file
		// after the check, its output showed the fault, and it ended anyway).
		if change = h.idle.change(); change == "" {
			return ""
		}
	}
	note, plan := h.idleNote(rounds)
	if note == "" {
		return ""
	}
	h.idle.mark(plan)
	if change != "" {
		note = fmt.Sprintf(idleRearm, change) + "\n\n" + note
	}
	return note
}

// idleNote is the check itself: the requirements (--non-interactive, a turn
// that did work) and the main agent's open plan nodes, these only when the
// plan changed since the last check. plan is the plan's revision as read.
func (h *Harness) idleNote(rounds int) (string, planRev) {
	var note string
	if h.cfg.NonInteractive && rounds > 1 {
		note = idleChecklist
	}
	var rev planRev
	if !h.isChild() {
		p := h.planNow()
		rev = planRev{p.store, p.store.revNow()}
		if rev != h.idle.lastPlan() {
			if open := h.idleOpenNodes(); open != "" {
				if note != "" {
					note += "\n\n"
				}
				note += fmt.Sprintf(idlePlanOpen, open)
			}
		}
		// The asks: not bound to the plan's revision, since the intake
		// grows outside it; only what is left to acknowledge or mark.
		if a := h.idleAsks(); a != "" {
			if note != "" {
				note += "\n\n"
			}
			note += a
		}
	}
	return note, rev
}

// planRev is a plan store and its revision: the plan as a check read it.
type planRev struct {
	store *planMemStore
	rev   int
}

// idleState is what the turn changed since its last check; turnBegin
// resets it, all but plan.
type idleState struct {
	mu      sync.Mutex
	checked bool
	n       int      // checks given in this turn
	paths   []string // file_edit and file_write paths, in order, once each
	plan    planRev  // the plan as the last check read it, in any turn
	text    int      // tool calls written as text corrected in this turn (textcall.go)
	seen    string   // the entry the last correction read, or the newest as the turn began
}

func (s *idleState) reset() {
	s.mu.Lock()
	s.checked, s.paths, s.n, s.text = false, nil, 0, 0
	s.mu.Unlock()
}

// textCallSeen records an entry no correction is to read (again).
func (s *idleState) textCallSeen(id string) {
	s.mu.Lock()
	s.seen = id
	s.mu.Unlock()
}

// textCallTake spends one of the turn's textCallsMax corrections on entry
// id; false with none left, or when id was read already or is older than
// the turn.
func (s *idleState) textCallTake(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.text >= textCallsMax || id == s.seen {
		return false
	}
	s.text++
	s.seen = id
	return true
}

// mark records a check: changes count from here.
func (s *idleState) mark(plan planRev) {
	s.mu.Lock()
	s.checked, s.paths, s.plan = true, nil, plan
	s.n++
	s.mu.Unlock()
}

// count is the checks given in this turn.
func (s *idleState) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

// lastPlan is the plan as the last check read it.
func (s *idleState) lastPlan() planRev {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.plan
}

// wasChecked reports whether a check was given in this turn.
func (s *idleState) wasChecked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checked
}

// note records one tool call, if a check came before it.
func (s *idleState) note(tool, args string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.checked {
		return
	}
	switch tool {
	case "file_edit", "file_write":
		var a struct {
			Path string `json:"path"`
		}
		_ = json.Unmarshal([]byte(args), &a)
		if p := strings.TrimSpace(a.Path); p != "" && !slices.Contains(s.paths, p) {
			s.paths = append(s.paths, p)
		}
	}
}

// idlePathsMax is how many changed paths the second check names.
const idlePathsMax = 5

// change is the change since the check in words ("changed /a and ran
// commands"), "" with none.
func (s *idleState) change() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var parts []string
	if n := len(s.paths); n > 0 {
		ps := s.paths
		if n > idlePathsMax {
			ps = ps[:idlePathsMax]
		}
		what := "changed " + strings.Join(ps, ", ")
		if n > idlePathsMax {
			what += fmt.Sprintf(" and %d more files", n-idlePathsMax)
		}
		parts = append(parts, what)
	}
	return strings.Join(parts, " and ")
}

// withIdleRearm records the calls that re-arm the check.
func withIdleRearm(inner agent.ToolDispatcher, h *Harness) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		h.idle.note(tc.Function.Name, tc.Function.Arguments)
		return inner(ctx, tc)
	}
}
