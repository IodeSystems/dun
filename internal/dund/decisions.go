package dund

import (
	"errors"
	"fmt"
	"strings"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Decisions made for the person (proto.Decision, F13; docs/asks.md
// "Decided for you"): dund keeps them in its ask store (plansvc
// decisions.go), lists them (PlanList), and takes the person's reversal
// (DecisionReverseFrom).

// decideFor keeps the decision a session's engine made (peer op decide):
// a brief's start (F22) or the agent's own call (dunctl decide). The
// session is the asker; the other sources are dund's own.
func (s *Service) decideFor(from *session, d *proto.Decision) (proto.Decision, error) {
	if d == nil {
		return proto.Decision{}, errors.New("decide: no decision")
	}
	if d.Source != proto.DecisionBrief && d.Source != proto.DecisionAgent {
		return proto.Decision{}, fmt.Errorf("decide: an engine's decision is a brief's or its own (agent), not %q", d.Source)
	}
	in := *d
	in.ID, in.Session, in.At, in.Ask, in.Reversed = "", from.id, "", "", nil
	kept, err := s.asks.Decide(from.owner, in)
	if err == nil {
		s.modelNow(from.owner)
	}
	return kept, err
}

// deadlineDecided records the switch of session id's step to its
// fallback at its deadline (F23, on deadline: alternate) as a decision:
// dun made it unasked.
func (s *Service) deadlineDecided(id, step, fallback string) {
	ses := s.byID(id)
	if ses == nil {
		return
	}
	if _, err := s.asks.Decide(ses.owner, proto.Decision{Session: id, Step: step, Source: proto.DecisionDeadline,
		Question: "Step " + step + " passed its deadline: keep at it, or switch to its fallback?",
		Choice:   "switched to step " + fallback + ", its fallback",
		Why:      "the step's deadline says on deadline: alternate"}); err == nil {
		s.modelNow(ses.owner)
	}
}

// decisionsOf is principal's decisions, newest first.
func (s *Service) decisionsOf(principal string) []proto.Decision {
	var out []proto.Decision
	all := s.asks.Decisions()
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Owner == principal {
			out = append(out, all[i].Decision)
		}
	}
	return out
}

// errReverseInSession refuses a reversal from a process run for a
// session: a reversal is the person's, as an approval is.
var errReverseInSession = errors.New("a reversal is the person's (the desk, an ACP client, the TUI), not from inside a session")

// DecisionReverseFrom is the person's reversal of their decision p.ID
// (proto.DecisionReverse) from a client process pid: refused from inside
// a session (its process tree, or an ancestor's environment naming one)
// and for a decision that is not principal's. Their words reach the
// deciding session as a work item naming the decision (PeerMsg.Reverses,
// woken, as a person's message); the record is then marked reversed.
// Nothing is marked when the message does not go.
func (s *Service) DecisionReverseFrom(principal string, pid int, p proto.DecisionReverse) (proto.PlanAnswered, error) {
	if pid > 0 && (inSession(pid) || s.callerSession(pid) != nil) {
		return proto.PlanAnswered{}, errReverseInSession
	}
	words := strings.TrimSpace(p.Words)
	if words == "" {
		return proto.PlanAnswered{}, errors.New("a reversal needs your words: what to do instead, or why")
	}
	d, err := s.asks.Decision(principal, p.ID)
	if err != nil {
		return proto.PlanAnswered{}, err
	}
	if d.Reversed != nil {
		return proto.PlanAnswered{}, fmt.Errorf("decision %s was reversed already, at %s", d.ID, d.Reversed.At)
	}
	if _, err := s.Get(principal, d.Session); err != nil {
		return proto.PlanAnswered{}, fmt.Errorf("decision %s: its session is gone", d.ID)
	}
	ref := &proto.DecisionRef{ID: d.ID, Step: d.Step, Question: d.Question, Choice: d.Choice, Words: words}
	text := plansvc.ReversalText(*ref)
	if _, err := s.deliver(principal, message{from: "dun", fromName: "you", to: d.Session, text: text, wake: true, human: true, reverses: ref}); err != nil {
		return proto.PlanAnswered{}, fmt.Errorf("decision %s: the reversal did not reach its session: %w", d.ID, err)
	}
	if _, err := s.asks.Reverse(principal, d.ID, principal, words); err != nil {
		return proto.PlanAnswered{}, err
	}
	s.modelNow(principal)
	first, _, _ := strings.Cut(text, "\n")
	return proto.PlanAnswered{Sent: first}, nil
}
