package harness

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// box.go — time boxes (docs/product.md "Every task is time-boxed", Carl
// 2026-12-24; docs/nudges.md `box`). Every running task has a box: a plan
// step's is its estimate (`time: 20m`), else box.default (30 minutes); a
// background job's is box.default unless `dunctl bash monitor N --box`
// gives it another. The step's clock is the plan's (planfile box.go,
// stamped by every change of the plan); a job's is its own.
//
// The box is a check-in, not a kill. When a step's box passes, its owner
// is told at its next round boundary to report to its parent: a running
// sub-agent through its own `dunctl ask` (the question path to its
// parent), the main agent for a main step (or a step whose child is not
// running, or a wait on a watch) with an aside that wakes it if it is
// idle. The parent then gives more time (`dunctl plan box N 20m`, a new
// box from now), narrows the step or stops it; when it cannot tell, it
// asks the person, as one question (the system prompt's line). Once per
// box: the same box is never said twice, a new one is said at its end.
//
// No polling: each box end is a timer (armed when the plan changes, and
// when a job goes to the background), and a round boundary looks too, so
// a busy owner hears it at once and an idle one is woken by the timer.
//
// Apart from the session deadline (deadline.go): that is the hard stop,
// with its warnings at 50/75/90% and its refusals past it, and stays so.

// defaultBoxMin is box.default's default, in minutes.
const defaultBoxMin = int(planfile.DefaultBox / time.Minute)

// boxDefault is the box a step with no estimate, and a job, gets.
func (h *Harness) boxDefault() time.Duration {
	return time.Duration(max(h.nudgeKnob(nudgeBox, "default"), 1)) * time.Minute
}

// boxState is the root's box timers and what it has said, by key
// ("step:N"; a job's are its own, bgJob.box).
type boxState struct {
	mu     sync.Mutex
	timers map[string]*time.Timer
	armed  map[string]time.Time // the box end each timer is for
	said   map[string]time.Time // the box end whose check-in was said
	closed bool
}

// arm sets key's timer to fire at at (now: the clock's now); a timer for
// the same end is left as it is.
func (b *boxState) arm(key string, at, now time.Time, fire func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	if t := b.timers[key]; t != nil {
		if b.armed[key].Equal(at) {
			return
		}
		t.Stop()
	}
	if b.timers == nil {
		b.timers, b.armed = map[string]*time.Timer{}, map[string]time.Time{}
	}
	b.timers[key] = time.AfterFunc(max(at.Sub(now), 0), fire)
	b.armed[key] = at
}

// disarm stops every timer whose key starts with prefix and is not in keep.
func (b *boxState) disarm(prefix string, keep map[string]bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k, t := range b.timers {
		if strings.HasPrefix(k, prefix) && !keep[k] {
			t.Stop()
			delete(b.timers, k)
			delete(b.armed, k)
		}
	}
}

// once reports whether the check-in for key's box ending at at is still to
// be said, and marks it said.
func (b *boxState) once(key string, at time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.said[key].Equal(at) {
		return false
	}
	if b.said == nil {
		b.said = map[string]time.Time{}
	}
	b.said[key] = at
	return true
}

// close stops every timer: the session is ending.
func (b *boxState) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for _, t := range b.timers {
		t.Stop()
	}
	b.timers, b.armed = nil, nil
}

// boxSync arms a timer at the box end of each running step of the root's
// plan, and stops the rest. After every change of the plan.
func (h *Harness) boxSync() {
	r := h.root()
	g := r.currentPlan()
	now := r.deadlineNow()
	keep := map[string]bool{}
	for _, n := range g.Nodes {
		_, at, ok := planfile.Clock(n)
		if !ok {
			continue
		}
		key := "step:" + n.ID
		keep[key] = true
		r.box.arm(key, at, now, func() {
			defer RecoverSide("box")
			r.noteBoxes()
		})
	}
	r.box.disarm("step:", keep)
}

// noteBoxes says the check-in of each running step past its box, once a
// box. At a round boundary of any agent of the session, and at a box's
// timer.
func (h *Harness) noteBoxes() {
	r := h.root()
	g := r.currentPlan()
	now := r.deadlineNow()
	for _, n := range g.Nodes {
		started, at, ok := planfile.Clock(n)
		if !ok || now.Before(at) || !r.box.once("step:"+n.ID, at) {
			continue
		}
		r.fired(nudgeBox)
		r.boxCheckin(n, now.Sub(started), at.Sub(started))
	}
}

// stepChild is the sub-agent on step id, nil none.
func (r *Harness) stepChild(id string) *subAgent {
	r.control.mu.Lock()
	num, ok := r.control.steps[id]
	r.control.mu.Unlock()
	if !ok {
		return nil
	}
	return r.agentByID(num)
}

// boxCheckin tells step n's owner its box has passed: ran is its time so
// far, box its box (from its start).
func (r *Harness) boxCheckin(n *taskgraph.Node, ran, box time.Duration) {
	id := n.ID
	sa := r.stepChild(id)
	why := ""
	if sa != nil {
		state, _, _, _ := sa.snapshot()
		if ch := sa.harness(); state == agentRunning && ch != nil {
			ch.AsideWith(fmt.Sprintf("[box] Your step %s has run %s, past its %s box. Check in with your parent now: "+
				"`dunctl ask \"check-in, step %s: done: …; left: …; it needs about … more\"`, then end your turn. "+
				"Your parent answers with more time, a narrower step, or a stop.", id, fmtDeadline(ran), fmtDeadline(box), id),
				AsideOpts{Key: "box", Tag: "box"})
			return
		}
		why = fmt.Sprintf(" Its child %d is not running.", sa.num)
	}
	what := fmt.Sprintf("Step %s (%s)", id, oneLine(n.Title, 80))
	if w := planfile.Meta(n, planfile.MetaWatch); w != "" && n.Status == taskgraph.Blocked {
		what = fmt.Sprintf("The wait of step %s (%s, watch `%s`)", id, oneLine(n.Title, 80), oneLine(w, 80))
		why += " Check that what it waits on is not hung."
	}
	r.AsideWith(fmt.Sprintf("[box] %s has run %s, past its %s box.%s Check in: what is done, what is left, how much longer it needs. "+
		"Then give it more time (`dunctl plan box %s 20m`: a new box from now), narrow it (its done when), or stop it ([-] with reason:). "+
		"If you cannot tell, ask the person, as one question.", what, fmtDeadline(ran), fmtDeadline(box), why, id),
		AsideOpts{Key: "box:" + id, Tag: "box", EscalateAfter: r.asideEscalate()})
}

// planBox is `dunctl plan box N <time>`: running step N gets a new box of
// that long from now (the parent's "more time"); its time: line says it.
func (h *Harness) planBox(id, spec string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", errors.New("give the step: dunctl plan box N 20m")
	}
	d, err := planfile.ParseBox(spec)
	if err != nil {
		return "", err
	}
	r := h.root()
	now := r.deadlineNow()
	err = r.planEdit(func(g *taskgraph.Graph) error {
		n := g.Get(id)
		if n == nil {
			return fmt.Errorf("no step %s in the plan (dunctl plan show lists them)", id)
		}
		if !planfile.Running(n) {
			return fmt.Errorf("step %s is not running ([>], or [!] with a watch): its box starts when it does; give it an estimate with time: on its field line", id)
		}
		planfile.GrantBox(n, d, now)
		return nil
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Step %s has a new box: %s from now (till %s).", id, fmtDeadline(d), now.Add(d).Local().Format("15:04")), nil
}

// boxLine is "12m of 20m" for a clock, or "past its 20m" once over.
func boxLine(started, at, now time.Time) string {
	box := at.Sub(started)
	if !now.Before(at) {
		return "past its " + fmtDeadline(box)
	}
	return fmtDeadline(now.Sub(started)) + " of " + fmtDeadline(box)
}

// A background job's box: box.default from when it started, or what
// `dunctl bash monitor N --box` gave it, from then. At its end the
// session is told once, and woken: a hang is seen, not waited on.
type jobBox struct {
	at    time.Time
	said  time.Time
	timer *time.Timer
}

// armBox gives j a box of d, from its start the first time and from now
// after that, and arms its timer.
func (j *bgJob) armBox(d time.Duration) {
	now := time.Now()
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.done {
		return
	}
	j.stopBoxLocked()
	if j.box.at.IsZero() {
		j.box.at = j.started.Add(d)
	} else {
		j.box.at = now.Add(d)
	}
	j.box.timer = time.AfterFunc(max(j.box.at.Sub(now), 0), func() {
		defer RecoverSide("job_box")
		j.boxDue(time.Now())
	})
}

// boxDue says j's box has passed, once a box, when it has and j still runs.
func (j *bgJob) boxDue(now time.Time) {
	j.mu.Lock()
	at := j.box.at
	if j.done || j.mon.Mute || at.IsZero() || now.Before(at) || j.box.said.Equal(at) {
		j.mu.Unlock()
		return
	}
	j.box.said = at
	box, ran := at.Sub(j.started), now.Sub(j.started)
	id, cmd, out := j.id, j.command, "not saved"
	if j.logPath != "" {
		out = "in " + j.logPath
	}
	j.mu.Unlock()
	j.h.fired(nudgeBox)
	j.h.notifyAndWake(fmt.Sprintf("[box] Job %d (`%s`) has run %s, past its %s box. Check that it is not hung: its output so far is %s. "+
		"If it is working, give it more (`dunctl bash monitor %d --box 20m`: a new box from now); if it is stuck, end it (`dunctl bash kill %d`).",
		id, oneLine(cmd, 80), fmtDeadline(ran), fmtDeadline(box), out, id, id))
}

// stopBoxLocked stops j's box timer. Caller holds j.mu.
func (j *bgJob) stopBoxLocked() {
	if j.box.timer != nil {
		j.box.timer.Stop()
		j.box.timer = nil
	}
}

// boxPart is j's time against its box for its line ("" none). Caller holds j.mu.
func (j *bgJob) boxPartLocked(now time.Time) string {
	if j.done || j.box.at.IsZero() {
		return ""
	}
	return "box " + boxLine(j.started, j.box.at, now)
}
