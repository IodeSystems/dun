package plansvc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// Service is the planning system for a host that keeps plans by id in a
// Store: dund for its sessions' plans, the ACP gateway for any agent's.
// The verbs, the check, the asks' step side and the MCP surface (mcp.go)
// are this package's; the host gives where plans live (Store), where a
// check runs (Runner), where events go (Sink) and who keeps asks
// (AskKeeper).
//
// dun's engine is a host of the verbs too (Verbs with its own Plan and
// Host): its plan is the plan file over the session's sidecar, and its
// steps go to sub-agents.
type Service struct {
	Store Store
	// Runner runs done-when checks. Nil: a close of a step whose done when
	// names a command is refused (nothing could check it).
	Runner Runner
	// Sink receives each kept change's event (nil: none).
	Sink Sink
	// Asks keeps plan asks (nil: plan ask is refused).
	Asks AskKeeper
	// CheckTimeout bounds a check (0: DefaultCheckTimeout).
	CheckTimeout time.Duration
	// Workspace is plan id's folder: an ask's files are read from it (nil
	// or "": an ask shows no files).
	Workspace func(plan string) string
	// Guard refuses moving step n of plan to to, before anything runs
	// (nil: nothing refused): the root rule (Guard).
	Guard func(plan string, n *taskgraph.Node, to taskgraph.Status) error
	// Refs resolves needs on other plans' steps ("<session>#<step>"; refs.go):
	// the owner layer's (XNeeds.For). Nil: such a need is refused.
	Refs Refs
	// Delegate hands step n of plan to a new owner (its delegate: spawn
	// line; apply.go): the owner's id, and the need on its root the step
	// gets ("owner-3#1"). Nil: a delegated step is refused.
	Delegate func(ctx context.Context, plan string, n taskgraph.Node) (owner, ref string, err error)
	// Changed is told each kept change of a plan, before and after (the
	// file watcher writes the steps that changed into the plan file). Nil:
	// nobody.
	Changed func(plan string, before, after *taskgraph.Graph)
	// Name is a plan as its agents know it, and Who a writer as a notice
	// says it (Route). Nil: the id, the writer.
	Name, Who func(id string) string
	// Parent is the session that launched plan's owner ("" none, or
	// Person): the one-dot rule's parent (MayChange). Nil: no plan's owner
	// has a parent, so only the owner and the person change it.
	Parent func(plan string) string

	flights Flights
}

func (s *Service) name(id string) string {
	if s.Name != nil {
		if n := s.Name(id); n != "" {
			return n
		}
	}
	return id
}

func (s *Service) who(by string) string {
	if s.Who != nil {
		if w := s.Who(by); w != "" {
			return w
		}
	}
	return by
}

// Update is the one write of plan id: fn on its data, by actor (Person, a
// session's address, or "" the plan's own host), kept only when actor
// may change it (MayChange: the one-dot rule). A refusal keeps nothing
// and names the steps fn changed. Every change of a plan in this package
// goes through it.
func (s *Service) Update(ctx context.Context, actor, id string, fn func(*Data) error) error {
	refused := MayChange(actor, id, s.Parent)
	return s.Store.Update(ctx, id, func(d *Data) error {
		before := d.Graph.Clone()
		if err := fn(d); err != nil || refused == nil {
			return err
		}
		e := *refused.(*NotYoursError)
		e.Steps = ChangedSteps(&before, &d.Graph)
		return &e
	})
}

func (s *Service) changed(id string, before, after *taskgraph.Graph) {
	if s.Changed != nil && before != nil && after != nil {
		s.Changed(id, before, after)
	}
}

// AskKeeper keeps an ask durably, so the person can answer it while its
// asker sleeps; the answer comes back through Service.Answer.
type AskKeeper interface {
	KeepAsk(ctx context.Context, plan string, ask Ask) (id string, err error)
}

// storePlan is plan id in s's store, as a Plan: Edit validates, stamps the
// revs and saves; a kept change goes to the sink.
type storePlan struct {
	s      *Service
	id, by string
	verb   string
}

var _ Plan = storePlan{}

func (p storePlan) Stored() *taskgraph.Graph {
	d, _ := p.s.Store.Load(context.Background(), p.id)
	g := d.Graph.Clone()
	return &g
}

func (p storePlan) Edit(ctx context.Context, f func(*taskgraph.Graph) error) error {
	return p.editData(ctx, f, nil)
}

// editData is Edit, with after (nil: none) given the plan's data as kept,
// in the same update.
func (p storePlan) editData(ctx context.Context, f func(*taskgraph.Graph) error, after func(*Data)) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var ev Event
	var before, kept taskgraph.Graph
	err := p.s.Update(ctx, p.by, p.id, func(d *Data) error {
		cur := d.Graph.Clone()
		next := cur.Clone()
		if err := f(&next); err != nil {
			return err
		}
		if probs := taskgraph.Validate(&cur, &next); len(probs) > 0 {
			return planfile.Problems(probs)
		}
		if err := CheckRefs(ctx, p.s.Refs, p.id, &cur, &next); err != nil {
			return err
		}
		planfile.Raise(&next) // a need raises a low-priority step (priority.go)
		planfile.Stamp(&cur, &next)
		ev = p.event(&cur, &next)
		d.Graph = next
		before, kept = cur, next.Clone()
		if after != nil {
			after(d)
		}
		return nil
	})
	if err != nil {
		return err
	}
	p.s.emit(ev)
	p.s.changed(p.id, &before, &kept)
	return nil
}

// event is the change from cur to next as its event: the owner who made
// it is not told its own change.
func (p storePlan) event(cur, next *taskgraph.Graph) Event {
	return Event{Plan: p.id, By: p.by, Verb: p.verb, Status: StatusChanges(cur, next),
		Notices: Route(cur, next, RouteOpts{Plan: p.s.name(p.id), By: p.by, Self: p.id, Who: p.s.who(p.by)})}
}

func (s *Service) emit(ev Event) {
	if s.Sink != nil && (len(ev.Status) > 0 || len(ev.Notices) > 0 || ev.Reopen != "") {
		s.Sink.PlanEvent(ev)
	}
}

// Plan is plan id as a Plan, changed by by (who is not told their own
// changes), the actor of its edits (Update: Person, a session's address,
// or "" the plan's own host).
func (s *Service) Plan(id, by string) Plan { return storePlan{s: s, id: id, by: by} }

// Verbs are the verbs on plan id for by (the actor, as Plan's); verb
// names the change in its events.
func (s *Service) Verbs(id, by, verb string) Verbs {
	return Verbs{Plan: storePlan{s: s, id: id, by: by, verb: verb}, Host: serviceHost{s: s, id: id, by: by}}
}

// serviceHost is a Service's Host: no sub-agents, nothing refused; a
// check runs on the Runner, and reopens are kept in the store.
type serviceHost struct {
	s      *Service
	id, by string
}

var _ Host = serviceHost{}

func (h serviceHost) base() Base {
	return Base{Runner: h.s.Runner, Flights: &h.s.flights, Plan: h.id}
}

func (h serviceHost) Refuse(n *taskgraph.Node, to taskgraph.Status) error {
	if h.s.Guard != nil {
		return h.s.Guard(h.id, n, to)
	}
	return nil
}
func (serviceHost) Take(*taskgraph.Node, taskgraph.Status) bool { return false }
func (serviceHost) CloseTodo(*taskgraph.Node) error             { return nil }
func (serviceHost) Ended(string, taskgraph.Status) string       { return "" }
func (serviceHost) Settled()                                    {}
func (serviceHost) ReopenCheck(*taskgraph.Node) error           { return nil }
func (serviceHost) ReopenStop(string)                           {}
func (h serviceHost) ReopenBlocked(id string) error             { return h.base().ReopenBlocked(id) }
func (h serviceHost) ReopenCapped(id, why string) string        { return h.base().ReopenCapped(id, why) }

func (h serviceHost) CloseCheck(ctx context.Context, n *taskgraph.Node, timeout time.Duration) (bool, error) {
	if n != nil && n.Status != taskgraph.Done && h.s.Runner == nil && planfile.CheckCommand(n.DoneWhen) != "" {
		return false, fmt.Errorf("step %s stays open: this host runs no done-when checks, so `%s` cannot be checked; "+
			"close it where the check runs, or block it", n.ID, planfile.CheckCommand(n.DoneWhen))
	}
	return h.base().CloseCheck(ctx, n, timeout)
}

func (h serviceHost) Reopens(id string) int {
	d, _ := h.s.Store.Load(context.Background(), h.id)
	return len(d.Reopens[id])
}

func (h serviceHost) ReopenSend(ctx context.Context, id, reason string, count int) (string, error) {
	err := h.s.Update(ctx, h.by, h.id, func(d *Data) error {
		if d.Reopens == nil {
			d.Reopens = map[string][]string{}
		}
		d.Reopens[id] = append(d.Reopens[id], reason)
		return nil
	})
	if err != nil {
		return "", err
	}
	h.s.emit(Event{Plan: h.id, By: h.by, Verb: "reopen", Reopen: reason,
		Status: []StatusChange{{Step: id, To: taskgraph.Todo, Why: reason}}})
	return h.base().ReopenSend(ctx, id, reason, count)
}

func (s *Service) timeout() time.Duration {
	if s.CheckTimeout > 0 {
		return s.CheckTimeout
	}
	return DefaultCheckTimeout
}

// Ask asks the person on step o.Step of plan id without holding the
// caller's turn: the step is blocked by you, the AskKeeper keeps the ask,
// and the answer comes later (Answer).
func (s *Service) Ask(ctx context.Context, id, by string, o AskOpts) (string, error) {
	if s.Asks == nil {
		return "", errors.New("plan ask needs an ask store, and this host has none: block the step instead: " +
			"[!] with reason: <question> and blocked by: you")
	}
	step := strings.TrimSpace(o.Step)
	q := strings.Join(strings.Fields(o.Question), " ")
	if q == "" {
		return "", errors.New(`a question: ask: <question> on the step`)
	}
	ws := ""
	if s.Workspace != nil {
		ws = s.Workspace(id)
	}
	ask, err := BuildAsk(o, q, ws, AskRoots(ws))
	if err != nil {
		return "", err
	}
	v := s.Verbs(id, by, "ask")
	cur := v.Plan.Stored()
	n, err := AskStep(cur, step)
	if err != nil {
		return "", err
	}
	ask.Step, ask.StepTitle, ask.Goal = step, n.Title, cur.Goal
	prev := *n
	if err := v.Plan.Edit(ctx, AskBlock(step, q)); err != nil {
		return "", err
	}
	if _, err := s.Asks.KeepAsk(ctx, id, ask); err != nil {
		_ = v.Plan.Edit(context.Background(), AskUnblock(prev)) // nothing keeps the ask: the step is as it was
		return "", fmt.Errorf("plan ask: the ask was not kept, the step is as it was: %w", err)
	}
	return AskedText(ask, step) + v.ReadyLine(), nil
}

// Answer records the person's answer line on step of plan id, and
// unblocks the step when it is still blocked.
func (s *Service) Answer(ctx context.Context, id, step, line string) (string, error) {
	return s.AnswerCtl(ctx, id, proto.PlanAnswerCtl{Step: step, Line: line})
}

// AnswerCtl is Answer for the control plan-answer c (AnswerStepCtl: a
// clarify asked of someone keeps its step blocked by them).
func (s *Service) AnswerCtl(ctx context.Context, id string, c proto.PlanAnswerCtl) (string, error) {
	step, line := strings.TrimSpace(c.Step), strings.TrimSpace(c.Line)
	if step == "" || line == "" {
		return "", errors.New("plan-answer: a step and the answer")
	}
	c.Step, c.Line = step, line
	unblocked := false
	if err := s.Verbs(id, "", "answer").Plan.Edit(ctx, AnswerStepCtl(c, &unblocked)); err != nil {
		return "", fmt.Errorf("plan-answer: %w", err)
	}
	if unblocked {
		return "plan-answer: step " + step + " answered and unblocked", nil
	}
	return "plan-answer: step " + step + " answered", nil
}

// Import makes text plan id: every problem at once, nothing imported on
// any; a plan with steps is kept unless replace.
func (s *Service) Import(ctx context.Context, id, by, text string, replace bool) (string, error) {
	next, pre, err := ParseImport(text)
	if err != nil {
		return "", err
	}
	var ev Event
	var cur taskgraph.Graph
	err = s.Update(ctx, by, id, func(d *Data) error {
		if err := CheckReplace(&d.Graph, replace); err != nil {
			return err
		}
		cur = d.Graph.Clone()
		if replace {
			KeepDropped(&cur, next)
		}
		if err := CheckRefs(ctx, s.Refs, id, &taskgraph.Graph{}, next); err != nil {
			return err
		}
		ev = storePlan{s: s, id: id, by: by, verb: "import"}.event(&cur, next)
		*d = Data{Graph: *next, Preamble: pre}
		return nil
	})
	if err != nil {
		return "", err
	}
	s.emit(ev)
	s.changed(id, &cur, next)
	return fmt.Sprintf("Imported %d step(s) as plan %s.", len(next.Nodes), id) + ReadyLine(next), nil
}
