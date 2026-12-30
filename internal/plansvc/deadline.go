package plansvc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/trigger"
	"github.com/iodesystems/dun/proto"
)

// A step's deadline, run (docs/notes/watch-and-deadline.md; the fields are
// planfile's deadline.go). An entry of Live's engine with no gate: its
// instant is the warning, then the deadline. At the warning the owner is
// woken with the status and the time left; at the deadline what on
// deadline names runs, unasked: tell (the owner woken), escalate (dund's
// ask for the person, DeadlineAsk) and alternate (the fallback opened,
// SwitchToFallback). A step that closes first takes its entry with it
// (planfile.Livings), so nothing fires: met early cancels.
//
// The deadline's clock is the engine's (time.Now), not LiveHost.Now: the
// engine's timer decides when it fires, and the two must agree.

// DeadlineMore is how much more time the escalation's "Give it more"
// gives.
const DeadlineMore = time.Hour

// statusMax bounds a status line, in runes.
const statusMax = 120

// statusLine is a watch's output as one line: its first non-empty line,
// cut to statusMax runes.
func statusLine(out string) string {
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		if utf8.RuneCountInString(l) > statusMax {
			r := []rune(l)
			l = string(r[:statusMax-1]) + "…"
		}
		return l
	}
	return "(no output)"
}

// nextDue is when deadline sp's entry is next due with state st: the
// warning, then the deadline; zero once it fired for this deadline.
func nextDue(sp planfile.Living, st liveState) time.Time {
	due := sp.Due.When(st.Since)
	if due.Equal(st.FiredFor) {
		return time.Time{}
	}
	if w := sp.Due.Warn; w > 0 && !due.Equal(st.WarnedFor) {
		return due.Add(-w)
	}
	return due
}

// rearm puts plan's deadline key on its next instant.
func (l *Live) rearm(plan, key string) {
	it := l.itemOf(plan, key)
	if it == nil {
		return
	}
	l.mu.Lock()
	at := nextDue(it.spec, it.st)
	l.mu.Unlock()
	l.eng.Update(ekey(plan, key), func(e *liveEntry) (bool, error) { e.At = at; return true, nil })
}

// WatchDue is a step's watch and deadline as a row shows them.
type WatchDue struct {
	// Watch is its watch's latest status line ("" no watch, or no run
	// yet), WatchAt when.
	Watch   string
	WatchAt time.Time
	// Due is its open deadline (zero none); Did what ran at it ("" not
	// yet).
	Due time.Time
	Did string
}

// StepWatch is plan's step's watch and deadline, from what Live holds
// (no file read, no run): zero when the plan is not loaded.
func (l *Live) StepWatch(plan, step string) WatchDue {
	l.mu.Lock()
	defer l.mu.Unlock()
	var s WatchDue
	items := l.plans[plan]
	if w := items["step-"+step]; w != nil && w.spec.Kind == planfile.KindWatch {
		s.Watch, s.WatchAt = w.st.Status, w.st.StatusAt
	}
	if d := items["deadline-"+step]; d != nil && d.spec.Kind == planfile.KindDeadline {
		s.Due = d.spec.Due.When(d.st.Since)
		if s.Due.Equal(d.st.FiredFor) {
			s.Did = d.st.Did
		}
	}
	return s
}

// watchStatus is plan's step's watch's status line ("no watch" none).
func (l *Live) watchStatus(plan, step string) string {
	s := l.StepWatch(plan, step)
	switch {
	case s.Watch != "":
		return s.Watch
	case l.itemOf(plan, "step-"+step) != nil:
		return "the watch has not run yet"
	}
	return "no watch on the step"
}

func closedNode(n *taskgraph.Node) bool {
	return n.Status == taskgraph.Done || n.Status == taskgraph.Dropped
}

// actDeadline is deadline it's instant: the warning, or the deadline's
// actions, once each for a deadline; then its next instant.
func (l *Live) actDeadline(it *litem) trigger.Outcome {
	l.mu.Lock()
	sp, st := it.spec, it.st
	l.mu.Unlock()
	g, _, ok := l.H.Plan(it.plan)
	if !ok {
		return trigger.Drop
	}
	n := g.Get(sp.Step)
	if n == nil || closedNode(n) {
		return trigger.Ran // met: the next sync takes the entry
	}
	now := time.Now()
	due := sp.Due.When(st.Since)
	passed := !due.Equal(st.FiredFor) && !now.Before(due)
	warn := !passed && sp.Due.Warn > 0 && !due.Equal(st.WarnedFor) && !now.Before(due.Add(-sp.Due.Warn))
	if !passed && !warn {
		l.rearm(it.plan, sp.Key)
		return trigger.Ran
	}
	status := l.watchStatus(it.plan, sp.Step)
	to, _ := l.owner(it.plan, sp.Step)
	nt := Notice{Plan: l.name(it.plan), Step: sp.Step, By: "dun", To: to}
	var did []string
	var post func() // after the state is kept: the switch, whose answer comes later
	if warn {
		nt.Event, nt.Wake = "deadline near", true
		nt.Body = []string{
			fmt.Sprintf("the deadline is %s, in %s", Clock(due), planfile.ShortDuration(due.Sub(now).Round(time.Minute))),
			"status: " + status,
			"on deadline: " + sp.Due.Do.String(),
		}
		st.WarnedFor = due
	} else {
		nt.Event = "deadline passed"
		nt.Body = []string{fmt.Sprintf("the deadline was %s", Clock(due)), "status: " + status}
		fb := sp.Due.Fallback
		if sp.Due.Do.Alternate {
			if l.H.Alternate == nil {
				nt.Wake = true
				nt.Body = append(nt.Body, fmt.Sprintf("alternate: switch to step %s yourself: drop step %s, open step %s, and move what needed %s onto %s", fb, sp.Step, fb, sp.Step, fb))
				did = append(did, "the owner switches to step "+fb)
			} else {
				// The engine answers later: its answer escalates (switchDone).
				nt.Body = append(nt.Body, fmt.Sprintf("alternate: dun asked your engine to drop step %s and open step %s, its fallback", sp.Step, fb))
				did = append(did, "switching to step "+fb)
				post = func() {
					l.H.Alternate(it.plan, sp.Step, fb, l.switchDone(it.plan, sp.Step, fb, due, status, sp.Due.Do.Escalate))
				}
			}
		}
		if sp.Due.Do.Escalate && post == nil {
			ok, line := l.escalate(it.plan, DeadlineAsk(it.plan, n, g.Get(fb), due, status, false))
			nt.Wake = nt.Wake || !ok
			nt.Body = append(nt.Body, line)
			if ok {
				did = append(did, "escalated")
			} else {
				did = append(did, "the owner asks you")
			}
		}
		if sp.Due.Do.Tell {
			nt.Wake = true
			nt.Body = append(nt.Body, "tell: see where it stands, and decide: more time, another way, or drop it")
			did = append(did, "told the owner")
		}
		st.FiredFor, st.WarnedFor, st.Did = due, due, strings.Join(did, "; ")
	}
	why := "deadline"
	if warn {
		why = "warn"
	}
	zero := 0
	out := []byte(strings.Join(append([]string{nt.Event}, nt.Body...), "\n") + "\n")
	r := LiveRun{Kind: "run", By: "dun", Trigger: why, At: now.UTC(), Exit: &zero, Changed: true, Bytes: len(out), Hash: sum(out)}
	l.mu.Lock()
	st.Ran = now.UTC()
	st.Seq++
	r.N = st.Seq
	it.st, it.last = st, r
	l.mu.Unlock()
	l.keep(l.dir(it.plan), sp.Key, st, r, out)
	l.tell(it.plan, nt)
	l.rearm(it.plan, sp.Key)
	if post != nil {
		post()
	}
	return trigger.Ran
}

// escalate keeps ask for the person (H.Escalate): whether it was kept,
// and the line the owner is told.
func (l *Live) escalate(plan string, ask proto.StepAsk) (bool, string) {
	err := errors.New("this host keeps no ask of its own")
	if l.H.Escalate != nil {
		err = l.H.Escalate(plan, ask)
	}
	if err != nil {
		return false, fmt.Sprintf("escalate: ask the person yourself (%v): %s", err, ask.Question)
	}
	return true, "escalate: dun asked the person: " + ask.Question
}

// switchDone is the engine's answer to the switch of plan's step to its
// fallback fb at deadline due (H.Alternate's done): made, it escalates
// when on deadline says so, the ask saying the switch was made; refused
// or unanswered (err), it escalates whatever on deadline says, the reason
// in the ask's why, and wakes the owner. What ran is kept on the
// deadline's state. The answer comes when the engine gives it: Close
// waits for one under way, and one after Close does nothing.
func (l *Live) switchDone(plan, step, fb string, due time.Time, status string, escalate bool) func(error) {
	return func(err error) {
		if !l.lateBegin() { // the engine answered after Close: nothing is written or told
			return
		}
		defer l.late.Done()
		g, _, ok := l.H.Plan(plan)
		if !ok {
			return
		}
		n := g.Get(step)
		if n == nil {
			return
		}
		to, _ := l.owner(plan, step)
		nt := Notice{Plan: l.name(plan), Step: step, By: "dun", To: to, Event: "deadline switch"}
		var did string
		switch {
		case err == nil:
			did = "switched to step " + fb
			nt.Body = []string{fmt.Sprintf("dun dropped step %s and opened step %s, its fallback", step, fb)}
			if escalate {
				kept, line := l.escalate(plan, DeadlineAsk(plan, n, g.Get(fb), due, status, true))
				nt.Body, nt.Wake = append(nt.Body, line), !kept
				did += "; escalated"
			}
		default:
			did = "the switch to step " + fb + " was refused; escalated"
			nt.Wake = true
			nt.Body = []string{fmt.Sprintf("the switch to step %s was refused: %v", fb, err)}
			ask := DeadlineAsk(plan, n, g.Get(fb), due, status, false)
			ask.Why = fmt.Sprintf("The switch to step %s, its fallback, was refused: %v. ", fb, err) + ask.Why
			kept, line := l.escalate(plan, ask)
			if !kept {
				did = "the switch to step " + fb + " was refused; the owner asks you"
			}
			nt.Body = append(nt.Body, line)
		}
		l.mu.Lock()
		it := l.plans[plan]["deadline-"+step]
		var st liveState
		if it != nil {
			it.st.Did = did
			st = it.st
		}
		l.mu.Unlock()
		if it != nil {
			writeState(l.dir(plan), it.spec.Key, st)
		}
		l.tell(plan, nt)
	}
}

// Clock is t as a deadline is shown: "Dec 30 17:00", local.
func Clock(t time.Time) string { return t.Local().Format("Jan 2 15:04") }

// The escalation's choices.
const (
	DeadlineKeep = "Keep the switch"
	DeadlineDrop = "Drop step "
)

// DeadlineSwitchLabel is the "Switch to step F" choice; DeadlineMoreLabel
// "Give it 1h more"; DeadlineBackLabel "Go back to step N".
func DeadlineSwitchLabel(fb string) string { return "Switch to step " + fb }
func DeadlineMoreLabel() string            { return "Give it " + planfile.ShortDuration(DeadlineMore) + " more" }
func DeadlineBackLabel(step string) string { return "Go back to step " + step }

// DeadlineAsk is dund's ask for the person when step n of session's plan
// passes its deadline due with on deadline: escalate: the status, the
// choices and a recommendation by rule (a named fallback fb: switch to
// it; none: more time). switched: alternate made the switch already, and
// the ask is on fb, which is open while n is dropped.
func DeadlineAsk(session string, n, fb *taskgraph.Node, due time.Time, status string, switched bool) proto.StepAsk {
	q := fmt.Sprintf("Step %s, %q, passed its deadline (%s). Status: %s.", n.ID, n.Title, Clock(due), status)
	a := proto.StepAsk{Session: session, Step: n.ID, StepTitle: n.Title, Kind: proto.AskChoose, Deadline: true,
		At: time.Now().UTC().Format(time.RFC3339)}
	fallback := ""
	if fb != nil {
		fallback = fb.ID
	}
	switched = switched && fb != nil
	if switched {
		a.Step, a.StepTitle = fb.ID, fb.Title
	}
	more := proto.StepAskOption{Label: DeadlineMoreLabel(), Detail: "the deadline moves to " + Clock(time.Now().Add(DeadlineMore))}
	drop := proto.StepAskOption{Label: DeadlineDrop + n.ID, Detail: "the owner drops it: no more work on it"}
	switch {
	case switched:
		q += fmt.Sprintf(" dun switched to step %s, its fallback.", fallback)
		a.Options = []proto.StepAskOption{
			{Label: DeadlineBackLabel(n.ID), Detail: fmt.Sprintf("the owner reopens step %s and drops step %s", n.ID, fallback)},
			{Label: DeadlineKeep, Detail: fmt.Sprintf("step %s goes on", fallback)},
		}
		a.Recommend, a.Why = DeadlineKeep, "dun made the switch the plan named for this deadline."
	case fallback != "":
		a.Options = []proto.StepAskOption{drop, more,
			{Label: DeadlineSwitchLabel(fallback), Detail: fmt.Sprintf("step %s drops; step %s opens, and what needed %s needs %s", n.ID, fallback, n.ID, fallback)}}
		a.Recommend, a.Why = DeadlineSwitchLabel(fallback), fmt.Sprintf("The plan named step %s as the fallback for this deadline.", fallback)
	default:
		a.Options = []proto.StepAskOption{drop, more}
		a.Recommend, a.Why = DeadlineMoreLabel(), "No fallback was named; dropping it ends the work on it."
	}
	a.Question = q
	return a
}

// DeadlineAnswer is the person's choice on deadline ask a of plan: dun
// makes the switch (H.Alternate) or moves the deadline (H.SetField);
// a drop or a going back is the owner's edit, so the owner is woken with
// it. The owner is told either way. Sent is the line the person sees.
func (l *Live) DeadlineAnswer(ctx context.Context, plan string, a proto.StepAsk, choice string) (sent string, err error) {
	if !slices.ContainsFunc(a.Options, func(o proto.StepAskOption) bool { return o.Label == choice }) {
		var labels []string
		for _, o := range a.Options {
			labels = append(labels, o.Label)
		}
		return "", fmt.Errorf("pick one: %s", strings.Join(labels, ", "))
	}
	g, _, ok := l.H.Plan(plan)
	if !ok {
		return "", ErrNoAsk
	}
	var sp *planfile.Living
	for _, x := range planfile.Livings(g, "") {
		if x.Kind == planfile.KindDeadline && x.Step == a.Step {
			x := x
			sp = &x
		}
	}
	to, _ := l.owner(plan, a.Step)
	nt := Notice{Plan: l.name(plan), Step: a.Step, Event: "deadline answered", By: "you", To: to,
		Body: []string{fmt.Sprintf("the person chose %q on the deadline ask of step %s", choice, a.Step)}}
	switch {
	case sp != nil && sp.Due.Fallback != "" && choice == DeadlineSwitchLabel(sp.Due.Fallback):
		if l.H.Alternate == nil {
			nt.Wake = true
			nt.Body = append(nt.Body, fmt.Sprintf("switch to step %s: drop step %s, open step %s, move what needed %s onto it", sp.Due.Fallback, a.Step, sp.Due.Fallback, a.Step))
			break
		}
		// The engine answers later; a refusal asks the person again, with
		// the reason (switchDone).
		var due time.Time
		if it := l.itemOf(plan, sp.Key); it != nil {
			l.mu.Lock()
			due = it.spec.Due.When(it.st.Since)
			l.mu.Unlock()
		}
		defer l.H.Alternate(plan, a.Step, sp.Due.Fallback, l.switchDone(plan, a.Step, sp.Due.Fallback, due, l.watchStatus(plan, a.Step), false))
		nt.Body = append(nt.Body, fmt.Sprintf("dun asked your engine to drop step %s and open step %s", a.Step, sp.Due.Fallback))
	case choice == DeadlineMoreLabel() && sp != nil:
		at := time.Now().Add(DeadlineMore).Format("2006-01-02 15:04")
		if l.H.SetField == nil {
			nt.Wake = true
			nt.Body = append(nt.Body, "set deadline: "+at+" on step "+a.Step)
			break
		}
		if _, err := l.H.SetField(ctx, plan, sp.Key, planfile.MetaDeadline, at, "you"); err != nil {
			return "", fmt.Errorf("the deadline of step %s: %w", a.Step, err)
		}
		nt.Body = append(nt.Body, "dun moved the deadline to "+at)
	case choice == DeadlineKeep:
		nt.Body = append(nt.Body, "nothing changes")
	default:
		nt.Wake = true
		nt.Body = append(nt.Body, "it is yours to carry out: edit the plan so")
	}
	l.tell(plan, nt)
	return fmt.Sprintf("step %s's deadline: you chose %q", a.Step, choice), nil
}

// SwitchToFallback is the edit alternate makes: step id drops (its reason
// says why), its fallback opens [ ] (its blocked by, ready when and reason
// cleared), and each other step that needed id needs the fallback.
func SwitchToFallback(id, fallback string) func(*taskgraph.Graph) error {
	return func(g *taskgraph.Graph) error {
		n, f := g.Get(id), g.Get(fallback)
		switch {
		case n == nil:
			return fmt.Errorf("no step %s", id)
		case f == nil:
			return fmt.Errorf("no step %s, the fallback", fallback)
		case closedNode(n):
			return fmt.Errorf("step %s is closed already: its deadline is gone", id)
		case f.Status == taskgraph.Done:
			return fmt.Errorf("step %s, the fallback, is done", fallback)
		}
		n.Status, n.Why = taskgraph.Dropped, fmt.Sprintf("deadline passed: switched to step %s (on deadline: alternate)", fallback)
		planfile.SetMeta(n, planfile.MetaBlockedBy, "")
		planfile.SetMeta(n, planfile.MetaReadyWhen, "")
		f.Status, f.Why = taskgraph.Todo, ""
		planfile.SetMeta(f, planfile.MetaBlockedBy, "")
		planfile.SetMeta(f, planfile.MetaReadyWhen, "")
		f.Needs = slices.DeleteFunc(f.Needs, func(x string) bool { return x == id })
		for _, m := range g.Nodes {
			if m == n || m == f || !slices.Contains(m.Needs, id) {
				continue
			}
			m.Needs = slices.DeleteFunc(m.Needs, func(x string) bool { return x == id })
			if !slices.Contains(m.Needs, fallback) {
				m.Needs = append(m.Needs, fallback)
			}
		}
		return nil
	}
}
