package plansvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// Plans that need other plans (docs/sessions.md "Plans that need other
// plans"; Carl 2026-12-17: "We also need to make sure that plans can
// depend on external plan nodes."). A step's need may name another plan's
// step, `<plan>#<step>` (planfile/xneeds.go). XNeeds is the resolver and
// the delivery, over the host's plans (Plans), its Writer and Waker:
//
//   - Resolve, when a need is added (Refs): the handle is a plan's
//     id, a unique id suffix, its name, or the slug of its title, unique
//     among the principal's plans; an unknown plan or step, a dropped step,
//     the plan itself, or a cycle through the plans (the union graph) is
//     refused, naming it. The need's state now is set: met at once when
//     the other step is done (with its account as a note).
//   - Sync, after any plan of the principal changed (the host calls it on
//     its plan events): each need whose other side moved is told to its
//     plan's engine (the control plan-xneed, through the Writer, so an
//     owner without a running slot has it queued), and its session is
//     woken (the Waker) when there is something to do: met, lost (the
//     step is blocked for a decision), or reopened after it was met (the
//     owner is told; its done steps stay done). A need that waits makes
//     no turn: the step is simply not ready, and its siblings go on.
//
// Scope: the plans of one principal on one host. dund's and the gateway's
// plans are linked when the gateway hosts both.

// Plans is the host's plans, for the needs between them.
type Plans interface {
	// PlansOf is principal's plans now, each with its graph (the whole
	// graph, archived steps too). A plan not among them is gone.
	PlansOf(principal string) []PlanNow
}

// PlanNow is one plan as the host has it now: its id, the host's name for
// it ("" none; dund: its session's name), and its graph (nil: not readable
// now, as a session whose plan has not reached its engine yet).
type PlanNow struct {
	ID, Name string
	Graph    *taskgraph.Graph
}

// Title is the plan's title: its goal, else its name, else its id.
func (p PlanNow) Title() string {
	if p.Graph != nil && strings.TrimSpace(p.Graph.Goal) != "" {
		return p.Graph.Goal
	}
	if p.Name != "" {
		return p.Name
	}
	return p.ID
}

// XNeedsState is the State name of the deliveries made and not yet
// recorded by their engines.
const XNeedsState = "plan-xneeds.json"

// XNeeds resolves and delivers the needs between a host's plans.
type XNeeds struct {
	Plans  Plans
	Writer Writer
	// Waker wakes a session told something to do (nil: the control only).
	Waker Waker
	// State keeps the deliveries made, so a restart does not make them
	// twice (nil: in memory).
	State State

	mu     sync.Mutex
	sent   map[string]string // principal \x00 plan \x00 step \x00 ref -> state sent
	loaded bool
	sync   sync.Mutex // one Sync at a time
}

// DelegatedRef is owner id's root as a need names it: what a delegated
// step N puts in its needs.
func DelegatedRef(id string) string { return planfile.Ref(id, DelegatedStep) }

// Slug is a title as a handle: lower case, its letters and digits, words
// joined by "-".
func Slug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		default:
			dash = true
		}
	}
	return b.String()
}

// idSuffixMin is the shortest id suffix taken as a short id.
const idSuffixMin = 4

// Find is handle among plans: a plan's id; else its name; else a unique
// id suffix (4 characters or more: dund's "150405" of "20261217-150405");
// else the slug of its title (Slug), unique. self is the asking plan.
func Find(plans []PlanNow, self, handle string) (PlanNow, error) {
	h := strings.TrimSpace(handle)
	pick := func(match func(PlanNow) bool) ([]PlanNow, bool) {
		var out []PlanNow
		for _, p := range plans {
			if match(p) {
				out = append(out, p)
			}
		}
		return out, len(out) > 0
	}
	found, ok := pick(func(p PlanNow) bool { return p.ID == h })
	if !ok {
		found, ok = pick(func(p PlanNow) bool { return p.Name != "" && strings.EqualFold(p.Name, h) })
	}
	if !ok && len(h) >= idSuffixMin {
		found, ok = pick(func(p PlanNow) bool { return strings.HasSuffix(p.ID, h) })
	}
	if !ok {
		found, ok = pick(func(p PlanNow) bool { return Slug(p.Title()) != "" && Slug(p.Title()) == Slug(h) })
	}
	switch {
	case !ok:
		return PlanNow{}, fmt.Errorf("no plan %q: a task's id (or its last digits) or a slug of its title (%s)", h, known(plans, self))
	case len(found) > 1:
		var c []string
		for _, p := range found {
			c = append(c, fmt.Sprintf("%s (%q)", p.ID, p.Title()))
		}
		return PlanNow{}, fmt.Errorf("%q names %d plans: %s; give its id", h, len(found), strings.Join(c, ", "))
	case found[0].ID == self:
		return PlanNow{}, fmt.Errorf("%q is this plan: a need on one of its own steps is its id alone (needs: 2)", h)
	}
	return found[0], nil
}

// known lists some handles of plans, for a refusal.
func known(plans []PlanNow, self string) string {
	var out []string
	for _, p := range plans {
		if p.ID != self && p.Graph != nil {
			out = append(out, fmt.Sprintf("%s %s", p.ID, Slug(p.Title())))
		}
	}
	sort.Strings(out)
	if len(out) == 0 {
		return "there are no other plans"
	}
	if len(out) > 8 {
		out = append(out[:8], "…")
	}
	return "plans: " + strings.Join(out, ", ")
}

// For is the Refs of principal's plans (Service.Refs, a host's
// verbs).
func (x *XNeeds) For(principal string) Refs { return refsFor{x, principal} }

type refsFor struct {
	x         *XNeeds
	principal string
}

var _ Refs = (*refsFor)(nil)

func (r refsFor) ResolveNeeds(_ context.Context, plan string, next *taskgraph.Graph) error {
	return r.x.Resolve(r.principal, plan, next)
}

// Resolve resolves next's needs on other plans' steps, next being plan
// of principal as it is to be kept: each handle is made the plan's id,
// and each need's state now is set (met at once: its note). Refused, with
// why: an unknown plan or step, a dropped step, the plan itself, a cycle
// through the plans.
func (x *XNeeds) Resolve(principal, plan string, next *taskgraph.Graph) error {
	var plans []PlanNow
	if x.Plans != nil {
		plans = x.Plans.PlansOf(principal)
	}
	byID := map[string]PlanNow{}
	for _, p := range plans {
		byID[p.ID] = p
	}
	var probs []string
	for _, n := range next.Nodes {
		refs := planfile.XNeeds(n)
		if len(refs) == 0 {
			continue
		}
		prev := planfile.XStates(n)
		canon := make([]string, 0, len(refs))
		states := map[string]planfile.XState{}
		for _, r := range refs {
			if _, ok := prev[r]; ok {
				canon = append(canon, r) // resolved before (its plan may be gone since: Sync tells that)
				continue
			}
			handle, step, _ := planfile.ParseRef(r)
			p, err := Find(plans, plan, handle)
			if err != nil {
				probs = append(probs, fmt.Sprintf("step %s needs %s: %v", n.ID, r, err))
				continue
			}
			ref := planfile.Ref(p.ID, step)
			if p.Graph == nil {
				// Known, its plan not readable yet (an owner whose plan is on
				// its way to its engine): the need waits, and Sync fills in
				// its titles once the plan is there.
				canon = append(canon, ref)
				if _, ok := prev[ref]; !ok {
					states[ref] = planfile.XState{Title: p.Title(), State: planfile.XWaiting}
				}
				continue
			}
			t := p.Graph.Get(step)
			if t == nil {
				probs = append(probs, fmt.Sprintf("step %s needs %s: %q has no step %s (its steps: %s)", n.ID, r, p.Title(), step, stepIDs(p.Graph)))
				continue
			}
			canon = append(canon, ref)
			if _, ok := prev[ref]; ok {
				continue
			}
			if t.Status == taskgraph.Dropped {
				probs = append(probs, fmt.Sprintf("step %s needs %s: step %s of %q is dropped (%s), so it would never be met", n.ID, r, step, p.Title(), t.Why))
				continue
			}
			states[ref] = target(byID, ref, planfile.XState{})
		}
		if len(probs) > 0 {
			continue
		}
		planfile.SetXNeeds(n, canon)
		for _, ref := range canon {
			s, fresh := states[ref]
			if !fresh {
				continue
			}
			planfile.SetXState(n, ref, planfile.XState{Title: s.Title, StepTitle: s.StepTitle, State: planfile.XWaiting})
			if s.State == planfile.XMet {
				if _, err := planfile.ApplyX(next, n.ID, ref, s); err != nil {
					probs = append(probs, fmt.Sprintf("step %s needs %s: %v", n.ID, ref, err))
				}
			}
		}
	}
	if len(probs) > 0 {
		return errors.New(strings.Join(probs, "\n"))
	}
	if c := cycle(plans, plan, next); c != "" {
		return errors.New("needs: a cycle through the plans: " + c)
	}
	return nil
}

func stepIDs(g *taskgraph.Graph) string {
	var out []string
	for _, n := range g.Nodes {
		out = append(out, n.ID)
	}
	return strings.Join(out, ", ")
}

// target is ref's state now, among the plans byID, given its state last
// recorded (was): met when the other step is done; lost when it was
// dropped, or it or its plan is gone (a need met stays met when its plan
// is gone later: the step was done); else waiting (reopened, after met).
func target(byID map[string]PlanNow, ref string, was planfile.XState) planfile.XState {
	pid, step, _ := planfile.ParseRef(ref)
	p, ok := byID[pid]
	s := planfile.XState{Title: was.Title, StepTitle: was.StepTitle}
	if !ok || p.Graph == nil {
		if was.State == planfile.XMet || (ok && p.Graph == nil) {
			return was
		}
		s.State, s.Why = planfile.XLost, "is gone: its plan was deleted"
		return s
	}
	s.Title = p.Title()
	t := p.Graph.Get(step)
	if t == nil {
		s.State, s.Why = planfile.XLost, "is gone from its plan"
		return s
	}
	s.StepTitle = t.Title
	switch t.Status {
	case taskgraph.Done:
		s.State, s.Why = planfile.XMet, t.Account
	case taskgraph.Dropped:
		s.State, s.Why = planfile.XLost, "was dropped: "+t.Why
	default:
		s.State = planfile.XWaiting
		if was.State == planfile.XMet {
			s.Why = "it was reopened (" + string(t.Status) + ")"
		}
	}
	return s
}

// cycle is a cycle through the plans that next (plan's graph to keep)
// closes, in words; "" none. The union graph: every step of every plan,
// its own needs and its needs on other plans' steps.
func cycle(plans []PlanNow, plan string, next *taskgraph.Graph) string {
	graphs := map[string]*taskgraph.Graph{plan: next}
	titles := map[string]string{}
	for _, p := range plans {
		if p.ID != plan && p.Graph != nil {
			graphs[p.ID] = p.Graph
		}
		titles[p.ID] = p.Title()
	}
	type key struct{ plan, step string }
	edges := func(k key) []key {
		g := graphs[k.plan]
		if g == nil {
			return nil
		}
		n := g.Get(k.step)
		if n == nil {
			return nil
		}
		var out []key
		for _, d := range n.Needs {
			out = append(out, key{k.plan, d})
		}
		for _, r := range planfile.XNeeds(n) {
			if p, s, ok := planfile.ParseRef(r); ok {
				out = append(out, key{p, s})
			}
		}
		return out
	}
	word := func(k key) string {
		if k.plan == plan {
			return "step " + k.step
		}
		return fmt.Sprintf("%q step %s", titles[k.plan], k.step)
	}
	const (
		fresh = iota
		open
		shut
	)
	state := map[key]int{}
	var path []key
	var found []key
	var walk func(k key) bool
	walk = func(k key) bool {
		switch state[k] {
		case open:
			i := slices.Index(path, k)
			found = append(slices.Clone(path[i:]), k)
			return true
		case shut:
			return false
		}
		state[k] = open
		path = append(path, k)
		for _, d := range edges(k) {
			if walk(d) {
				return true
			}
		}
		path = path[:len(path)-1]
		state[k] = shut
		return false
	}
	for _, n := range next.Nodes {
		if walk(key{plan, n.ID}) {
			words := make([]string, len(found))
			for i, k := range found {
				words[i] = word(k)
			}
			return strings.Join(words, " needs ")
		}
	}
	return ""
}

// ── delivery ───────────────────────────────────────────────────────────

func (x *XNeeds) load() {
	if x.loaded {
		return
	}
	x.loaded = true
	x.sent = map[string]string{}
	if x.State == nil {
		return
	}
	if b, err := x.State.ReadState(XNeedsState); err == nil && len(b) > 0 {
		_ = json.Unmarshal(b, &x.sent)
	}
}

func (x *XNeeds) save() {
	if x.State == nil {
		return
	}
	b, _ := json.MarshalIndent(x.sent, "", " ")
	_ = x.State.WriteState(XNeedsState, b)
}

// Sync tells each plan of principal whose need on another plan's step no
// longer says what that step is now (its state recorded, against
// target): the control plan-xneed to its engine, and, when there is
// something to do (met, lost, reopened), a message that wakes it. A
// delivery made and not yet recorded is not made again. Errors are the
// deliveries that did not go (the next Sync tries them again).
func (x *XNeeds) Sync(principal string) []error {
	x.sync.Lock()
	defer x.sync.Unlock()
	if x.Plans == nil {
		return nil
	}
	plans := x.Plans.PlansOf(principal)
	byID := map[string]PlanNow{}
	for _, p := range plans {
		byID[p.ID] = p
	}
	x.mu.Lock()
	x.load()
	x.mu.Unlock()
	var errs []error
	seen := map[string]bool{}
	changed := false
	for _, p := range plans {
		if p.Graph == nil {
			continue
		}
		for _, n := range p.Graph.Nodes {
			if n.Status == taskgraph.Dropped {
				continue
			}
			states := planfile.XStates(n)
			for _, ref := range planfile.XNeeds(n) {
				was, ok := states[ref]
				if !ok {
					continue // not resolved: its engine resolves it
				}
				key := strings.Join([]string{principal, p.ID, n.ID, ref}, "\x00")
				seen[key] = true
				now := target(byID, ref, was)
				// The same state with new titles (its plan readable now) is the
				// control alone: nothing to do, so no word.
				mark, wake := now.State, true
				if now.State == was.State {
					mark, wake = "", false
					if now.Title != "" && (now.Title != was.Title || now.StepTitle != was.StepTitle) {
						mark = "titles:" + now.Title + "\x00" + now.StepTitle
					}
				}
				x.mu.Lock()
				sent := x.sent[key]
				if mark == "" || sent == mark {
					if mark == "" && sent != "" {
						delete(x.sent, key)
						changed = true
					}
					x.mu.Unlock()
					continue
				}
				x.mu.Unlock()
				pid, _, _ := planfile.ParseRef(ref)
				if err := x.deliver(principal, p.ID, pid, n, ref, was, now, wake); err != nil {
					errs = append(errs, err)
					continue
				}
				x.mu.Lock()
				x.sent[key] = mark
				changed = true
				x.mu.Unlock()
			}
		}
	}
	rerrs, rchanged := x.raises(principal, plans, byID, seen)
	errs, changed = append(errs, rerrs...), changed || rchanged
	x.mu.Lock()
	for k := range x.sent {
		if strings.HasPrefix(k, principal+"\x00") && !seen[k] {
			delete(x.sent, k)
			changed = true
		}
	}
	if changed {
		x.save()
	}
	x.mu.Unlock()
	return errs
}

// deliver tells plan's engine that step n's need ref is now: the control,
// then, when wake, the word that wakes its session (XWord; none for a need
// that went back to waiting from lost).
func (x *XNeeds) deliver(principal, plan, from string, n *taskgraph.Node, ref string, was, now planfile.XState, wake bool) error {
	if x.Writer == nil {
		return errors.New("plan needs: no way to reach plan " + plan)
	}
	b, _ := json.Marshal(proto.PlanXNeedCtl{Step: n.ID, Ref: ref, Title: now.Title, StepTitle: now.StepTitle, State: now.State, Why: now.Why})
	if err := x.Writer.WriteCommands(plan, proto.NewCommand("", &proto.ControlCmd{ID: "plan-xneed", Action: string(b)})); err != nil {
		return fmt.Errorf("plan needs: plan %s step %s: %w", plan, n.ID, err)
	}
	if w, ok := XWord(plan, n, ref, was, now); wake && ok && x.Waker != nil {
		if err := x.Waker.Tell(principal, plan, from, w); err != nil {
			return fmt.Errorf("plan needs: waking plan %s: %w", plan, err)
		}
	}
	return nil
}

// XWord is what the session of plan's step n is told when its need ref
// moved from was to now (false: nothing to do, it waits again). Each
// needs action: it wakes the session.
func XWord(plan string, n *taskgraph.Node, ref string, was, now planfile.XState) (Notice, bool) {
	label := planfile.XLabel(ref, now)
	if now.StepTitle != "" {
		label += " (" + now.StepTitle + ")"
	}
	w := Notice{Plan: plan, Step: n.ID, By: label, Wake: true}
	switch now.State {
	case planfile.XMet:
		w.Event = "need met"
		w.Body = []string{fmt.Sprintf("%s is done, which your step %s needs (%s): %s. Its account is in step %s's body.",
			label, n.ID, ref, strings.TrimSpace(now.Why), n.ID)}
		if pid, _, _ := planfile.ParseRef(ref); planfile.IsAskStep(n) && pid == planfile.Delegate(n) {
			w.Event = "decided" // an ask step (docs/asks.md): the decision and why
			w.Body = []string{fmt.Sprintf("The person decided your step %s (%q): %s. dun closed it with that account; the steps that need it are ready.",
				n.ID, n.Title, strings.TrimSpace(now.Why))}
		}
	case planfile.XLost:
		w.Event = "need lost"
		w.Body = []string{fmt.Sprintf("%s, which your step %s needs (%s), %s. Step %s is blocked for your decision: "+
			"change its needs: or drop it ([-] with reason:).",
			label, n.ID, ref, strings.TrimSpace(now.Why), n.ID)}
	case planfile.XWaiting:
		if was.State != planfile.XMet {
			return Notice{}, false
		}
		w.Event = "need reopened"
		w.Body = []string{fmt.Sprintf("%s, which your step %s needs (%s), was reopened after you used it: %s. "+
			"Step %s stays %s; decide whether what you built on it still holds ([ ] with reason: reopens it, or go on).",
			label, n.ID, ref, strings.TrimPrefix(now.Why, "it "), n.ID, n.Status)}
	default:
		return Notice{}, false
	}
	return w, true
}

// WaitingOn is what g waits on in other plans: the title of the first
// plan an open step needs a step of that is not done; "" none.
func WaitingOn(g *taskgraph.Graph) string {
	if g == nil {
		return ""
	}
	for _, n := range g.Nodes {
		st := planfile.XStates(n)
		for _, r := range planfile.WaitingOnPlans(n) {
			if s := st[r]; s.Title != "" {
				return s.Title
			}
			return r
		}
	}
	return ""
}

// StorePlans is a Store's plans as Plans, for a host with one
// principal whose plans Service keeps (the gateway): IDs lists
// them, Names names them ("" none).
type StorePlans struct {
	Store Store
	IDs   func() []string
	Names func(id string) string
}

var _ Plans = (*StorePlans)(nil)

// PlansOf is every plan the store keeps (principal is the host's one).
func (s StorePlans) PlansOf(string) []PlanNow {
	if s.Store == nil || s.IDs == nil {
		return nil
	}
	var out []PlanNow
	for _, id := range s.IDs() {
		d, err := s.Store.Load(context.Background(), id)
		p := PlanNow{ID: id}
		if s.Names != nil {
			p.Name = s.Names(id)
		}
		if err == nil {
			g := d.Graph.Clone()
			p.Graph = &g
		}
		out = append(out, p)
	}
	return out
}
