package plansvc

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// Closed asks (docs/asks.md "Closed asks: kept, shown, discussed";
// docs/decisions.md "Correcting a proposal: revise, withdraw, versions",
// decision 3: kept, not erased). An ask answered (Answered: its Answer), a
// proposal withdrawn, an ask whose step was dropped while it waited, or a
// question decided for the person leaves the open asks but is kept as it
// was shown, with its edits and its Status, so a surface still shows it
// on its step with its answer and its discussion. Nothing of it waits on
// the person: a listing gives it apart (proto.PlanListing.Closed). Kept
// until its session is deleted (DropSession), at most closedMax.

// closedMax is how many closed asks a host keeps; the oldest go first.
const closedMax = 2000

// answeredLocked keeps r closed as answered by ans. Called with a.mu
// held; the caller saves.
func (a *Asks) answeredLocked(r Rec, ans proto.AskAnswer) {
	if r.Step == "" || r.Budget {
		return
	}
	r.Status, r.Answer = proto.AskAnswered, &ans
	a.closed = slices.DeleteFunc(a.closed, func(x Rec) bool { return x.ID == r.ID })
	a.closed = append(a.closed, r)
}

// Outcome is closed ask r's step in g now (nil: no plan, or no such step).
func Outcome(r proto.StepAsk, g *taskgraph.Graph) *proto.AskOutcome {
	if g == nil || r.Step == "" {
		return nil
	}
	n := g.Get(r.Step)
	if n == nil {
		return nil
	}
	return &proto.AskOutcome{Status: string(n.Status), Account: strings.TrimSpace(n.Account)}
}

// closeLocked keeps r closed with status, unless it is on no step or is
// a budget ask (its plan's, not a step's). An ask closed before under the
// same id is replaced. Called with a.mu held; the caller saves.
func (a *Asks) closeLocked(r Rec, status string) {
	if r.Step == "" || r.Budget {
		return
	}
	r.Status = status
	if r.At == "" {
		r.At = time.Now().UTC().Format(time.RFC3339)
	}
	a.closed = slices.DeleteFunc(a.closed, func(x Rec) bool { return x.ID == r.ID })
	a.closed = append(a.closed, r)
}

// Decided questions (docs/product.md "What waits on the person": a
// question in the state "decided for the person"). An agent may close the
// step of a question it asked the person ([x] with account:, deciding the
// obvious, or relaying what the person said in its chat): that is not
// refused, and the decision is not lost either. The ask leaves the open
// ones and is kept closed as AskDecided with the step's account as the
// decision, so the decision log lists it as a call made for the person,
// which they review or reverse in one step (decisions.go).

// DecidedFor is the decision on ask r's step when its asker closed it
// done with no answer from the person, its session's plan as v: the
// step's account (ok false: a proposal, whose approval is the person's
// alone; a budget or step-less ask; a step not done; or one the person
// answered).
func DecidedFor(r Rec, v PlanView) (string, bool) {
	if len(r.Artifacts) > 0 || r.Budget || r.Step == "" || !v.Known || !v.Mine || v.Graph == nil {
		return "", false
	}
	n := v.Graph.Get(r.Step)
	if n == nil || n.Status != taskgraph.Done || Answered(n) {
		return "", false
	}
	if acc := strings.TrimSpace(n.Account); acc != "" {
		return acc, true
	}
	return "closed with no account", true
}

// Prune drops every ask that no longer waits on the person (StillOpen),
// its session's plan as view says: a question its asker closed is kept
// decided (DecidedFor), a proposal closed dropped; whether any went.
func (a *Asks) Prune(view func(Rec) PlanView) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := len(a.asks)
	a.asks = slices.DeleteFunc(a.asks, func(r Rec) bool {
		v := view(r)
		if StillOpen(r, v) {
			return false
		}
		switch acc, ok := DecidedFor(r, v); {
		case ok:
			a.decidedLocked(r, acc)
		case answerIn(r, v) != "": // answered on another path (the step's body has it): kept answered, with those words
			a.answeredLocked(r, proto.AskAnswer{At: time.Now().UTC().Format(time.RFC3339), Words: answerIn(r, v)})
		default:
			a.closeLocked(r, proto.ProposalDropped)
		}
		return true
	})
	if len(a.asks) == n {
		return false
	}
	a.saveLocked()
	return true
}

// answerIn is the answer paragraph on ask r's step in v's plan, "" none.
func answerIn(r Rec, v PlanView) string {
	if r.Step == "" || v.Graph == nil {
		return ""
	}
	n := v.Graph.Get(r.Step)
	if n == nil {
		return ""
	}
	for _, p := range strings.Split(n.Details, "\n\n") {
		if strings.HasPrefix(p, planfile.AnswerPrefix) && !strings.Contains(p, "): skipped") {
			return strings.TrimSpace(p)
		}
	}
	return ""
}

// decidedLocked keeps question r closed as decided for the person, with
// account the decision, and records the decision (source ask,
// decisions.go): the question, the step's account as the choice (it is
// the agent's why as well). Called with
// a.mu held; the caller saves.
func (a *Asks) decidedLocked(r Rec, account string) {
	r.Status, r.Account = proto.AskDecided, account
	if r.At == "" {
		r.At = time.Now().UTC().Format(time.RFC3339)
	}
	a.closed = slices.DeleteFunc(a.closed, func(x Rec) bool { return x.ID == r.ID })
	a.closed = append(a.closed, r)
	q := r.Question
	if q == "" {
		q = r.Use
	}
	a.decideLocked(r.Owner, proto.Decision{Session: r.Session, Step: r.Step, Question: q, Choice: account, Source: proto.DecisionAsk, Ask: r.ID})
}

// Closed is every closed ask (answered, a proposal taken back, a step
// dropped, a question decided for the person), oldest first.
func (a *Asks) Closed() []Rec {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.closed)
}

// StepOf is the step of session's proposal ref, when ref is a proposal's
// id (open or closed, "pa7"); else ref, which names the step itself. So
// `dunctl revise` and `withdraw` take either.
func (a *Asks) StepOf(session, ref string) string {
	ref = strings.TrimSpace(ref)
	if a == nil || ref == "" {
		return ref
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range append(slices.Clone(a.asks), a.closed...) {
		if r.ID == ref && r.Session == session && r.Step != "" {
			return r.Step
		}
	}
	return ref
}

// ByID is the open ask id, whoever's session it is in (ok false: none).
func (a *Asks) ByID(id string) (Rec, bool) {
	for _, r := range a.All() {
		if r.ID == id {
			return r, true
		}
	}
	return Rec{}, false
}

// Revise rewrites plan id's pending proposal step (ReviseStep) and has
// the asks keep it as the same proposal's next version, by by (the
// gateway's revise tool; an engine's goes through dund, harness
// revise.go). When the asks do not keep it, the step goes back as it was.
func (s *Service) Revise(ctx context.Context, id, by, step string, o ProposeOpts) (proto.StepAsk, error) {
	if s.Asks == nil {
		return proto.StepAsk{}, errors.New("revise needs an ask store, and this host has none")
	}
	if err := o.Check(); err != nil {
		return proto.StepAsk{}, err
	}
	p := storePlan{s: s, id: id, by: id, verb: "revise"}
	var before *taskgraph.Node
	if g := p.Stored(); g != nil {
		if n := g.Get(step); n != nil {
			c := *n
			c.Meta = maps.Clone(n.Meta)
			before = &c
		}
	}
	var n taskgraph.Node
	var goal string
	err := p.editData(ctx, ReviseStep(step, o), func(d *Data) {
		sn := d.Graph.Get(step)
		n, goal = *sn, d.Graph.Goal
		if d.Asked == nil {
			d.Asked = map[string]string{}
		}
		d.Asked[step] = planfile.AskKey(sn)
	})
	if err != nil {
		return proto.StepAsk{}, NameDup(err, func(step string) string { return s.proposalID(id, step) })
	}
	ask, err := ProposalAsk(&n)
	if err == nil {
		ask.Step, ask.StepTitle, ask.Goal, ask.Node = step, n.Title, goal, true
		ask.Revises, ask.RevisedBy = step, by
		var aid string
		if aid, err = s.Asks.KeepAsk(ctx, id, ask); err == nil {
			ask.ID = aid
			if as, ok := s.Asks.(*Asks); ok {
				if r, ok := as.ByID(aid); ok {
					ask = r.StepAsk // its version and edits, as kept
				}
			}
			return ask, nil
		}
	}
	if before != nil {
		_ = p.Edit(context.Background(), func(g *taskgraph.Graph) error {
			if x := g.Get(step); x != nil {
				x.Title, x.Details, x.Meta = before.Title, before.Details, before.Meta
			}
			return nil
		})
	}
	return proto.StepAsk{}, fmt.Errorf("revise: not kept, step %s is as it was: %w", step, err)
}

// Withdraw drops plan id's pending proposal step as withdrawn (checked
// first) and has asks keep it withdrawn, by by.
func (s *Service) Withdraw(ctx context.Context, asks *Asks, id, by, step, reason string) (proto.ProposalEdit, error) {
	p := storePlan{s: s, id: id, by: id, verb: "withdraw"}
	g := p.Stored()
	if g == nil {
		return proto.ProposalEdit{}, fmt.Errorf("withdraw: the plan has no step %s", step)
	}
	trial := g.Clone()
	if err := WithdrawStep(step, reason)(&trial); err != nil {
		return proto.ProposalEdit{}, err
	}
	e, err := asks.Withdraw(id, step, by, reason)
	if err != nil {
		return proto.ProposalEdit{}, err
	}
	return e, p.Edit(ctx, WithdrawStep(step, reason))
}
