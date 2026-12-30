package dund

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Decisions made for the person (proto.Decision, F13; docs/asks.md
// "Decided for you"): dund keeps them in its ask store (plansvc
// decisions.go), lists them (PlanList), and takes the person's reversal
// (DecisionReverseFrom).

// decideTarget is the peer budget's key for a session's decisions
// (peerAllow): peerRateMax a minute, as its messages to one peer.
const decideTarget = "\x00decide"

// decideFor keeps the decision a session's engine made (peer op decide):
// a brief's start (F22) or the agent's own call (dunctl decide). The
// session is the asker; the other sources are dund's own. At most
// peerRateMax a minute per session (decideTarget): an agent that records
// calls faster is looping, and would push the person's list past its cap.
func (s *Service) decideFor(from *session, d *proto.Decision) (proto.Decision, error) {
	if d == nil {
		return proto.Decision{}, errors.New("decide: no decision")
	}
	if d.Source != proto.DecisionBrief && d.Source != proto.DecisionAgent {
		return proto.Decision{}, fmt.Errorf("decide: an engine's decision is a brief's or its own (agent), not %q", d.Source)
	}
	if !s.peerAllow(from.id, decideTarget, time.Now()) {
		return proto.Decision{}, fmt.Errorf("decide: rate limit: at most %d decisions a minute from a session: a call a minute is a person's pace, more is a loop", peerRateMax)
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

// decisionsOf is principal's decisions, newest first, each with its
// session's name and folder.
func (s *Service) decisionsOf(principal string) []proto.ListedDecision {
	var out []proto.ListedDecision
	all := s.asks.Decisions()
	var names map[string]string
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Owner != principal {
			continue
		}
		ld := proto.ListedDecision{Decision: all[i].Decision}
		if ses := s.byID(ld.Session); ses != nil {
			if names == nil {
				names = s.sessionNames(principal)
			}
			ld.SessionName, ld.Workspace = names[ld.Session], ses.workspace
		}
		out = append(out, ld)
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
// The record is claimed first (plansvc ClaimReversal): a second reversal,
// while one is on its way or after, is refused before anything is sent;
// the claim is given back when the message does not go, and nothing is
// marked.
func (s *Service) DecisionReverseFrom(principal string, pid int, p proto.DecisionReverse) (proto.PlanAnswered, error) {
	if pid > 0 && (s.inSession(pid) || s.callerSession(pid) != nil) {
		return proto.PlanAnswered{}, errReverseInSession
	}
	words := strings.TrimSpace(p.Words)
	if words == "" {
		return proto.PlanAnswered{}, errors.New("a reversal needs your words: what to do instead, or why")
	}
	d, err := s.asks.ClaimReversal(principal, p.ID) // a second reversal is refused before anything goes
	if err != nil {
		return proto.PlanAnswered{}, err
	}
	defer s.asks.ReleaseReversal(d.ID) // on every way out, a panic too; after Reverse confirmed it, a no-op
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
