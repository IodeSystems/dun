package planfile

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/proto"
)

// External needs (docs/plan-format.md "needs"; Carl 2026-12-17: "We also
// need to make sure that plans can depend on external plan nodes."). A
// step may need another plan's step: `needs: 2, <session>#3`, the
// address of step 3 of that session's plan (proto.ParseAddress). The
// host's resolver (plansvc.XNeeds) checks it when the need is added, and
// refuses an unknown plan or step, or a cycle through the plans.
//
// taskgraph knows only its own nodes, so the parse takes the refs out of
// the needs field (a ref is an item with a "#") and keeps them in
// Node.Meta[MetaXNeeds]; Markdown writes them back on the needs line. What
// each need's other side is now (waiting, met, lost; its plan's title and
// the step's) is dun's, kept in Node.Meta[MetaXState] and never in the
// text: the host sets it when it resolves the need and when the other
// step moves (ApplyX). A step whose external need is not met cannot
// start (CanStart), and its siblings go on.

// MetaXNeeds is a step's external needs, "<session>#<step>" each, a comma
// list (the text holds it, on the needs line).
const MetaXNeeds = "xneeds"

// MetaXState is a step's external needs' other sides (JSON, ref ->
// XState): dun's, kept by a text that leaves it out.
const MetaXState = "xneeds state"

// The states of an external need.
const (
	XWaiting = "waiting" // the other step is not done yet
	XMet     = "met"     // it is done
	XLost    = "lost"    // it was dropped, or its plan is gone without it
)

// XState is the other side of one external need, as the host last said.
type XState struct {
	// Title is the other plan's title (its goal); StepTitle its step's.
	Title     string `json:"title,omitempty"`
	StepTitle string `json:"step_title,omitempty"`
	State     string `json:"state"`
	// Why: met, the step's account; lost, what happened to it; waiting
	// after met, the reopen.
	Why string `json:"why,omitempty"`
}

// IsRef: item names another plan's step (it holds a "#"): an address,
// <session>#<step> (proto.ParseAddress).
func IsRef(item string) bool { return strings.Contains(item, "#") }

// checkRef is a bad ref's problem, "" none: a need on another plan names
// a step of a dun session's plan on this host.
func checkRef(ref string) string {
	a, err := proto.ParseAddress(ref)
	switch {
	case err != nil:
		return fmt.Sprintf("needs %q: another plan's step is written <session>#<step> (%v)", ref, err)
	case a.Kind == proto.KindAsk || a.Step == "":
		return fmt.Sprintf("needs %q: another plan's step is written <session>#<step>, the session's id, then its step", ref)
	case a.Host != "" || a.Depth > 0 || a.DepsDepth > 0:
		return fmt.Sprintf("needs %q: a need names a step on this host, with no @host or query", ref)
	}
	return ""
}

// refStep is ref's plan (proto.Address.PlanID) and step.
func refStep(ref string) (plan, step string) {
	a, _ := proto.ParseAddress(ref)
	return a.PlanID(), a.Step
}

// SplitNeeds is a needs list as its two kinds: the plan's own steps and
// other plans' (refs), in order, each once.
func SplitNeeds(needs []string) (own, refs []string) {
	for _, d := range needs {
		for _, x := range strings.FieldsFunc(d, func(r rune) bool { return r == ',' || r == ' ' }) {
			switch {
			case IsRef(x):
				if !slices.Contains(refs, x) {
					refs = append(refs, x)
				}
			case !slices.Contains(own, x):
				own = append(own, x)
			}
		}
	}
	return own, refs
}

// XNeeds is the node's external needs (nil: none).
func XNeeds(n *taskgraph.Node) []string { return List(meta(n, MetaXNeeds)) }

// SetXNeeds sets the node's external needs (none clears them); the state
// of a need no longer there goes with it.
func SetXNeeds(n *taskgraph.Node, refs []string) {
	_, refs = SplitNeeds(refs)
	SetMeta(n, MetaXNeeds, strings.Join(refs, ", "))
	st := XStates(n)
	for r := range st {
		if !slices.Contains(refs, r) {
			delete(st, r)
		}
	}
	setXStates(n, st)
}

// XStates is the node's external needs' states, by ref (a need the host
// has not resolved has none).
func XStates(n *taskgraph.Node) map[string]XState {
	out := map[string]XState{}
	if v := meta(n, MetaXState); v != "" {
		_ = json.Unmarshal([]byte(v), &out)
	}
	return out
}

// XStateOf is ref's state on n.
func XStateOf(n *taskgraph.Node, ref string) (XState, bool) {
	st, ok := XStates(n)[ref]
	return st, ok
}

func setXStates(n *taskgraph.Node, st map[string]XState) {
	if len(st) == 0 {
		SetMeta(n, MetaXState, "")
		return
	}
	b, _ := json.Marshal(st)
	SetMeta(n, MetaXState, string(b))
}

// SetXState sets ref's state on n.
func SetXState(n *taskgraph.Node, ref string, s XState) {
	st := XStates(n)
	st[ref] = s
	setXStates(n, st)
}

// XUnmet is the node's external needs not met (unresolved ones too), in
// order.
func XUnmet(n *taskgraph.Node) []string {
	st := XStates(n)
	var out []string
	for _, r := range XNeeds(n) {
		if st[r].State != XMet {
			out = append(out, r)
		}
	}
	return out
}

// XLabel is an external need as a person reads it: `"<title>" step 3`, or
// the ref while its plan's title is not known.
func XLabel(ref string, s XState) string {
	_, step := refStep(ref)
	if s.Title == "" {
		return ref
	}
	return fmt.Sprintf("%q step %s", s.Title, step)
}

// xWaiting is what n's unmet external needs say: one line each.
func xWaiting(n *taskgraph.Node) []string {
	st := XStates(n)
	var out []string
	for _, r := range XUnmet(n) {
		s := st[r]
		switch s.State {
		case "":
			out = append(out, "needs "+r+", not resolved yet")
		case XLost:
			out = append(out, fmt.Sprintf("needs %s (%s), lost: %s", XLabel(r, s), r, s.Why))
		default:
			out = append(out, fmt.Sprintf("needs %s (%s), waiting", XLabel(r, s), r))
		}
	}
	return out
}

// CanStart is taskgraph's CanStart with the external needs: a todo step
// whose external need is not met cannot start.
func CanStart(g *taskgraph.Graph, id string) (bool, []string) {
	ok, why := g.CanStart(id)
	if !ok {
		return false, why
	}
	if w := xWaiting(g.Get(id)); len(w) > 0 {
		return false, w
	}
	return true, nil
}

// Waiting is taskgraph's Waiting with the external needs not met.
func Waiting(g *taskgraph.Graph, id string) []string {
	n := g.Get(id)
	if n == nil {
		return nil
	}
	return append(g.Waiting(id), xWaiting(n)...)
}

// WaitingOnPlans is the open step's external needs not met (nil: none,
// or the step is closed): what it waits on in other plans.
func WaitingOnPlans(n *taskgraph.Node) []string {
	if n == nil || (n.Status != taskgraph.Todo && n.Status != taskgraph.Doing) {
		return nil
	}
	return XUnmet(n)
}

// NeedsChanged: some step's needs, its own or other plans', differ from
// stored to next (a new step with needs too).
func NeedsChanged(stored, next *taskgraph.Graph) bool {
	for _, n := range next.Nodes {
		var s *taskgraph.Node
		if stored != nil {
			s = stored.Get(n.ID)
		}
		if s == nil {
			if len(n.Needs) > 0 || len(XNeeds(n)) > 0 {
				return true
			}
			continue
		}
		if !slices.Equal(n.Needs, s.Needs) || !slices.Equal(XNeeds(n), XNeeds(s)) {
			return true
		}
	}
	return false
}

// Unresolved is next's external needs with no state yet (added and not
// resolved by the host), as "<step>: <ref>".
func Unresolved(next *taskgraph.Graph) []string {
	var out []string
	for _, n := range next.Nodes {
		st := XStates(n)
		for _, r := range XNeeds(n) {
			if _, ok := st[r]; !ok {
				out = append(out, n.ID+": "+r)
			}
		}
	}
	return out
}

// HasXNeeds: some step of g needs another plan's step.
func HasXNeeds(g *taskgraph.Graph) bool {
	for _, n := range g.Nodes {
		if len(XNeeds(n)) > 0 {
			return true
		}
	}
	return false
}

// XNote is the note an external need met puts in its step's body (a dun
// note, kept as a join's is): "Note from step <ref> ("<title>", done): …".
func XNote(ref string, s XState) string {
	label := ref
	if s.Title != "" {
		label += fmt.Sprintf(" (%q, done)", s.Title)
	}
	return NotePrefix + label + ": " + strings.Join(strings.Fields(s.Why), " ")
}

// XEffect is what ApplyX did to a step.
type XEffect struct {
	// Changed: the state moved (false: it was so already, nothing done).
	Changed bool
	// From is the state before ("" none).
	From string
	// Blocked: the step was open and is blocked for a decision now (the
	// need was lost); Unblocked: a step blocked for that need is todo again.
	Blocked, Unblocked bool
	// Decided: an ask step (IsAskStep) its owner closed is done now.
	Decided bool
	// Status is the step's status after.
	Status taskgraph.Status
}

// ApplyX sets ref's state on step id of g, as the host says it now:
//
//   - met: the other step's account goes into the body as a note
//     (XNote), and a step blocked because this need was lost is todo again;
//   - lost: an open step is blocked for a decision, with why (its
//     blocked by names the other step, not the person);
//   - waiting after met (the other step reopened): only the state; the
//     step's status stays (a done step stays done: its owner decides).
//
// The same state again is nothing (a delivery made twice).
func ApplyX(g *taskgraph.Graph, id, ref string, s XState) (XEffect, error) {
	n := g.Get(id)
	if n == nil {
		return XEffect{}, fmt.Errorf("no step %s", id)
	}
	if !slices.Contains(XNeeds(n), ref) {
		return XEffect{Status: n.Status}, fmt.Errorf("step %s does not need %s (its needs changed)", id, ref)
	}
	prev, _ := XStateOf(n, ref)
	eff := XEffect{From: prev.State, Status: n.Status}
	if prev.State == s.State && prev.Why == s.Why && prev.Title == s.Title && prev.StepTitle == s.StepTitle {
		return eff, nil
	}
	eff.Changed = true
	SetXState(n, ref, s)
	label := XLabel(ref, s)
	switch s.State {
	case XMet:
		if note := XNote(ref, s); prev.State != XMet && !strings.Contains(n.Details, note) {
			n.Details = strings.TrimSpace(n.Details + "\n\n" + note)
		}
		if pid, _ := refStep(ref); IsAskStep(n) && pid == Delegate(n) && n.Status != taskgraph.Done && n.Status != taskgraph.Dropped {
			// An ask step (docs/asks.md): its owner closed it with the
			// decision and why, so the step is decided: done with that
			// account, and the steps that need it are ready.
			why := strings.TrimSpace(s.Why)
			if why == "" {
				why = "its owner closed it"
			}
			if n.Status == taskgraph.Blocked {
				if err := SetStatus(g, id, taskgraph.Todo, ""); err != nil {
					return eff, err
				}
			}
			if err := SetStatus(g, id, taskgraph.Done, "decided: "+why); err != nil {
				return eff, err
			}
			n = g.Get(id)
			SetMeta(n, MetaBlockedBy, "")
			SetMeta(n, MetaReadyWhen, "")
			eff.Unblocked, eff.Decided = true, true
		} else if n.Status == taskgraph.Blocked && BlockedBy(n) == label {
			if err := SetStatus(g, id, taskgraph.Todo, ""); err != nil {
				return eff, err
			}
			SetMeta(n, MetaBlockedBy, "")
			SetMeta(n, MetaReadyWhen, "")
			eff.Unblocked = true
		}
	case XLost:
		if n.Status == taskgraph.Todo || n.Status == taskgraph.Doing {
			why := fmt.Sprintf("it needs %s (%s), which %s", label, ref, strings.TrimSpace(s.Why))
			if err := SetStatus(g, id, taskgraph.Blocked, why); err != nil {
				return eff, err
			}
			SetMeta(n, MetaBlockedBy, label)
			SetMeta(n, MetaReadyWhen, fmt.Sprintf("its needs: no longer name %s (step %s), or it is dropped", ref, id))
			eff.Blocked = true
		}
	}
	eff.Status = n.Status
	return eff, nil
}

// showNeeds is a step's needs as Show prints them: its own, then each
// other plan's with that plan's title and the need's state.
func showNeeds(n *taskgraph.Node) string {
	var parts []string
	if len(n.Needs) > 0 {
		parts = append(parts, strings.Join(n.Needs, ","))
	}
	st := XStates(n)
	for _, r := range XNeeds(n) {
		s := st[r]
		state := s.State
		if state == "" {
			state = "not resolved"
		}
		if s.Title != "" {
			parts = append(parts, fmt.Sprintf("%s (%s: %s)", r, XLabel(r, s), state))
		} else {
			parts = append(parts, fmt.Sprintf("%s (%s)", r, state))
		}
	}
	return strings.Join(parts, ", ")
}

// XShow is step n's external needs as plan show of one step adds them:
// a line each, the other side's title and status; "" none.
func XShow(n *taskgraph.Node) string {
	refs := XNeeds(n)
	if len(refs) == 0 {
		return ""
	}
	st := XStates(n)
	var b strings.Builder
	b.WriteString("Needs in other plans:\n")
	for _, r := range refs {
		s := st[r]
		line := "  " + r
		if s.Title != "" {
			line += " · " + XLabel(r, s)
			if s.StepTitle != "" {
				line += ": " + s.StepTitle
			}
		}
		switch s.State {
		case "":
			line += " · not resolved"
		case XMet:
			line += " · done (met)"
		case XLost:
			line += " · lost: " + s.Why
		default:
			line += " · not done yet (waiting)"
			if s.Why != "" {
				line += ": " + s.Why
			}
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}
