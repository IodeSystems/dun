package plansvc

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// Applying a plan file's text (Carl 2026-12-17: "It should be a watched
// file."). The text is checked (CheckText, then what needs the host: other
// plans, the task ratchet, an ask's files); on any problem nothing applies
// and the plan as last applied stays in force. Else all of it applies: the
// done-when check of each newly closed step runs first, and a failing one
// leaves that step open with the check's output as a note in its body,
// while the rest applies. Then the host's side follows: each new ask is
// kept for the person, and each "delegate: spawn" step gets its owner
// and the need on its root.

// Applied is what applying a text came to.
type Applied struct {
	// Problems: nothing applied (the edit's problems, with their lines).
	Problems []Problem
	// Errors: it applied, and these need the owner's eye: a check that
	// failed (its step reopened), an ask not kept, a task not made.
	Errors []Problem
	// Changed: the plan changed.
	Changed bool
}

// All is every problem and error.
func (a Applied) All() []Problem { return append(append([]Problem{}, a.Problems...), a.Errors...) }

// ApplyText applies text, plan id's file as by wrote it (by is not told
// its own changes; person: the person wrote it, and may write an answer).
// by is the actor too (Update): a save by one who may not change plan id
// applies nothing, and names each step it changed.
func (s *Service) ApplyText(ctx context.Context, id, by, text string, person bool) Applied {
	if ctx == nil {
		ctx = context.Background()
	}
	if person {
		by = Person
	}
	d, err := s.Store.Load(ctx, id)
	if err != nil {
		return Applied{Problems: []Problem{{Msg: err.Error()}}}
	}
	ck, probs := s.check(ctx, id, &d, text, person)
	if len(probs) > 0 {
		return Applied{Problems: probs}
	}
	if err := MayChange(by, id, s.Parent); err != nil { // before any check runs
		return Applied{Problems: notYours(err.(*NotYoursError), &d.Graph, ck.Graph, text)}
	}
	// The checks of the steps it closes run before anything is kept, off
	// the store's lock: a step is done only once its check passed.
	failed := map[string]CheckResult{}
	for _, m := range ck.Moves {
		if m.To != taskgraph.Done || s.Runner == nil {
			continue
		}
		n := ck.Graph.Get(m.ID)
		if planfile.CheckCommand(n.DoneWhen) == "" {
			continue
		}
		c, _ := s.flights.Run(ctx, FlightKey(id, m.ID), s.Runner, n, s.timeout())
		if c.Problem != "" {
			failed[m.ID] = c
		}
	}
	var out Applied
	var ev Event
	var before, after taskgraph.Graph
	var asks []askKeyed
	var delegates []taskgraph.Node
	err = s.Update(ctx, by, id, func(cur *Data) error {
		if !reflect.DeepEqual(cur.Graph, d.Graph) { // changed while the checks ran: check again on it
			var p []Problem
			if ck, p = s.check(ctx, id, cur, text, person); len(p) > 0 {
				out.Problems = p
				return ProblemsError(p)
			}
		}
		stored := cur.Graph.Clone()
		next := ck.Graph.Clone()
		for sid, c := range failed {
			n := next.Get(sid)
			if n == nil {
				continue
			}
			was := taskgraph.Todo
			if sn := stored.Get(sid); sn != nil {
				was = sn.Status
			}
			n.Status, n.Account = was, ""
			n.ClosedAt, n.ClosedBy = time.Time{}, ""
			note := planfile.NotePrefix + sid + " (done-when check): " + c.Problem
			if c.Output != "" {
				note += ": " + OneLineTail(c.Output, 400)
			}
			n.Details = strings.TrimSpace(strings.TrimSpace(n.Details) + "\n\n" + note)
			out.Errors = append(out.Errors, Problem{Step: sid, Msg: fmt.Sprintf("step %s stays open: %s (the output is a note in its body)", sid, c.Problem)})
		}
		for _, x := range planfile.Raise(&next) { // a need raises a low-priority step (priority.go)
			out.Errors = append(out.Errors, Problem{Step: x.Step, Msg: RaisedWords(x.Step, x.Title, "step "+x.By)})
		}
		planfile.Stamp(&stored, &next)
		for _, m := range ck.Moves {
			if m.From == taskgraph.Done && m.To != taskgraph.Done && m.To != taskgraph.Dropped {
				if cur.Reopens == nil {
					cur.Reopens = map[string][]string{}
				}
				why := m.Why
				if why == "" {
					why = "reopened in the plan file"
				}
				cur.Reopens[m.ID] = append(cur.Reopens[m.ID], why)
			}
		}
		for _, n := range next.Nodes {
			q := planfile.AskKey(n)
			if q == "" {
				delete(cur.Asked, n.ID)
				continue
			}
			if cur.Asked[n.ID] != q && AsksPerson(n) {
				a, err := s.buildAsk(id, n)
				if err == nil {
					a.Step, a.StepTitle, a.Goal = n.ID, n.Title, next.Goal
					a.Key = q
					asks = append(asks, a)
				}
			}
		}
		for _, n := range next.Nodes {
			if planfile.Delegated(n) && n.Status != taskgraph.Done && n.Status != taskgraph.Dropped {
				delegates = append(delegates, *n)
			}
		}
		ev = storePlan{s: s, id: id, by: by, verb: ""}.event(&stored, &next)
		before, after = stored, next.Clone()
		out.Changed = !reflect.DeepEqual(stored, next) || cur.Preamble != ck.Preamble
		cur.Graph, cur.Preamble = next, ck.Preamble
		return nil
	})
	if err != nil {
		if len(out.Problems) == 0 {
			out.Problems = []Problem{{Msg: err.Error()}}
		}
		return out
	}
	s.emit(ev)
	s.changed(id, &before, &after)
	for _, a := range asks {
		if s.Asks == nil {
			out.Errors = append(out.Errors, Problem{Step: a.Step, Msg: "step " + a.Step + ": this host keeps no asks for the person; block the step on someone else"})
			continue
		}
		if _, err := s.Asks.KeepAsk(ctx, id, a.Ask); err != nil {
			out.Errors = append(out.Errors, Problem{Step: a.Step, Msg: "step " + a.Step + ": the ask was not kept: " + err.Error()})
			continue
		}
		_ = s.Update(ctx, by, id, func(d *Data) error {
			if d.Asked == nil {
				d.Asked = map[string]string{}
			}
			d.Asked[a.Step] = a.Key
			return nil
		})
	}
	for _, n := range delegates {
		if err := s.delegate(ctx, id, by, n); err != nil {
			out.Errors = append(out.Errors, Problem{Step: n.ID, Msg: "step " + n.ID + ": no task was made: " + err.Error()})
		}
	}
	return out
}

// notYours is refused e as a problem per step the text changes, at its
// heading (none changed: one for the plan).
func notYours(e *NotYoursError, stored, next *taskgraph.Graph, text string) []Problem {
	heads := map[string]int{}
	for _, sp := range planfile.Spans(text) {
		heads[sp.ID] = sp.Start
	}
	steps := ChangedSteps(stored, next)
	if len(steps) == 0 {
		return []Problem{{Msg: e.Error()}}
	}
	out := make([]Problem, 0, len(steps))
	for _, st := range steps {
		one := *e
		one.Steps = []string{st}
		out = append(out, Problem{Line: heads[st], Step: st, Msg: one.Error()})
	}
	return out
}

// check is CheckText on d for a text of plan id's, and what needs the
// host: a cycle or an unknown step through other plans (Refs), the task
// ratchet (Guard), an ask's files (BuildAsk), a delegated step with no
// Delegate.
func (s *Service) check(ctx context.Context, id string, d *Data, text string, person bool) (CheckedEdit, []Problem) {
	reopens := map[string]int{}
	for k, v := range d.Reopens {
		reopens[k] = len(v)
	}
	stored := d.Graph.Clone()
	ck, probs := CheckText(&stored, text, EditOpts{Preamble: d.Preamble, Person: person, NoChecks: s.Runner == nil,
		Reopens: func(id string) int { return reopens[id] }})
	if len(probs) > 0 {
		return ck, probs
	}
	heads := map[string]int{}
	for _, sp := range planfile.Spans(text) {
		heads[sp.ID] = sp.Start
	}
	if err := CheckRefs(ctx, s.Refs, id, &stored, ck.Graph); err != nil {
		probs = append(probs, Problem{Msg: err.Error()})
	}
	for _, m := range ck.Moves {
		if s.Guard == nil {
			break
		}
		if err := s.Guard(id, ck.Graph.Get(m.ID), m.To); err != nil {
			probs = append(probs, Problem{Line: heads[m.ID], Step: m.ID, Msg: err.Error()})
		}
	}
	for _, n := range ck.Graph.Nodes {
		if q := planfile.AskKey(n); q != "" && d.Asked[n.ID] != q && AsksPerson(n) {
			if _, err := s.buildAsk(id, n); err != nil {
				probs = append(probs, Problem{Line: heads[n.ID], Step: n.ID, Msg: "step " + n.ID + "'s ask: " + err.Error()})
			}
		}
		if planfile.Delegated(n) && s.Delegate == nil {
			probs = append(probs, Problem{Line: heads[n.ID], Step: n.ID, Msg: "step " + n.ID + ": this host spawns no owners, so delegate: spawn cannot apply"})
		}
	}
	return ck, dedupe(probs)
}

// buildAsk is step n's ask fields as the ask the person is shown.
func (s *Service) buildAsk(id string, n *taskgraph.Node) (askKeyed, error) {
	ws := ""
	if s.Workspace != nil {
		ws = s.Workspace(id)
	}
	a, err := StepAsk(n, ws, AskRoots(ws))
	return askKeyed{Ask: a}, err
}

// askKeyed is an ask and its step's AskKey (planfile.AskKey), kept in
// Data.Asked so the same ask is not kept twice.
type askKeyed struct {
	Ask
	Key string
}

// AsksPerson: step n's ask goes to the person now: it is [!] blocked by
// you (or by no one named).
func AsksPerson(n *taskgraph.Node) bool {
	if planfile.IsAskStep(n) {
		return false // its owner asks (docs/asks.md): the step's ask: is the owner's brief
	}
	by := planfile.BlockedBy(n)
	return n.Status == taskgraph.Blocked && (by == "" || planfile.OnPerson(by))
}

// delegate makes step n's task and puts the need on it in the step's
// needs, with the task's id in its delegate line.
func (s *Service) delegate(ctx context.Context, id, by string, n taskgraph.Node) error {
	if s.Delegate == nil {
		return fmt.Errorf("this host makes no tasks")
	}
	task, ref, err := s.Delegate(ctx, id, n)
	if err != nil {
		return err
	}
	return s.Plan(id, by).Edit(ctx, func(g *taskgraph.Graph) error {
		m := g.Get(n.ID)
		if m == nil {
			return fmt.Errorf("no step %s", n.ID)
		}
		planfile.SetMeta(m, planfile.MetaDelegate, task)
		if ref != "" {
			return planfile.AddXNeeds(g, n.ID, []string{ref})
		}
		return nil
	})
}
