package plansvc

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/proto"
)

// Decisions made for the person (proto.Decision, F13; docs/asks.md
// "Decided for you"). The calls agents made that the person could have
// made, kept in the ask store beside the closed asks, in the same file
// and for the same life: dropped with their session (DropSession), at
// most decisionsMax, the oldest first. Not the person's answers to
// proposals (Asks.decided, ProposalDecision): those are the person's
// own; these were made for them.

// decisionsMax is how many decisions a host keeps; the oldest go first.
const decisionsMax = 2000

// DecisionRec is a decision as the store keeps it: whose (Owner, the
// principal of its session) and the record.
type DecisionRec struct {
	Owner string `json:"owner"`
	proto.Decision
}

// ErrNoDecision: no decision has that id for the caller.
var ErrNoDecision = errors.New("no such decision")

// Decide keeps d for owner, with its id and time, and returns it. A
// decision with no question or no choice is refused: it is what the
// person reads. A second of source ask on the same ask replaces the first.
func (a *Asks) Decide(owner string, d proto.Decision) (proto.Decision, error) {
	d.Question, d.Choice = strings.TrimSpace(d.Question), strings.TrimSpace(d.Choice)
	if d.Question == "" || d.Choice == "" {
		return proto.Decision{}, errors.New("a decision needs the question and the choice made")
	}
	if d.Session == "" {
		return proto.Decision{}, errors.New("a decision needs its session")
	}
	switch d.Source {
	case proto.DecisionAsk, proto.DecisionBrief, proto.DecisionDeadline, proto.DecisionAgent:
	default:
		return proto.Decision{}, fmt.Errorf("a decision's source is ask, brief, deadline or agent, not %q", d.Source)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	d = a.decideLocked(owner, d)
	a.saveLocked()
	return d, nil
}

// decideLocked keeps d for owner. Called with a.mu held; the caller saves.
func (a *Asks) decideLocked(owner string, d proto.Decision) proto.Decision {
	if d.At == "" {
		d.At = time.Now().UTC().Format(time.RFC3339)
	}
	if d.Source == proto.DecisionAsk && d.Ask != "" {
		if i := slices.IndexFunc(a.decisions, func(x DecisionRec) bool { return x.Source == proto.DecisionAsk && x.Ask == d.Ask }); i >= 0 {
			d.ID = a.decisions[i].ID
			a.decisions[i] = DecisionRec{Owner: owner, Decision: d}
			return d
		}
	}
	a.next++
	prefix := a.Prefix
	if prefix == "" {
		prefix = "pa"
	}
	d.ID = prefix + "d" + strconv.Itoa(a.next)
	a.decisions = append(a.decisions, DecisionRec{Owner: owner, Decision: d})
	return d
}

// Decisions is every decision kept, oldest first.
func (a *Asks) Decisions() []DecisionRec {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.decisions)
}

// Decision is owner's decision id (ErrNoDecision: none, or another
// principal's).
func (a *Asks) Decision(owner, id string) (DecisionRec, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, d := range a.decisions {
		if d.ID == id && d.Owner == owner {
			return d, nil
		}
	}
	return DecisionRec{}, fmt.Errorf("%w: %s", ErrNoDecision, id)
}

// Reverse marks owner's decision id reversed by by, with the person's
// words. A decision reversed once is refused a second time: its session
// has the first.
func (a *Asks) Reverse(owner, id, by, words string) (proto.Decision, error) {
	words = strings.TrimSpace(words)
	if words == "" {
		return proto.Decision{}, errors.New("a reversal needs your words: what to do instead, or why")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.decisions {
		d := &a.decisions[i]
		if d.ID != id || d.Owner != owner {
			continue
		}
		if d.Reversed != nil {
			return proto.Decision{}, fmt.Errorf("decision %s was reversed already, at %s", id, d.Reversed.At)
		}
		d.Reversed = &proto.DecisionReversal{By: by, At: time.Now().UTC().Format(time.RFC3339), Words: words}
		a.saveLocked()
		return d.Decision, nil
	}
	return proto.Decision{}, fmt.Errorf("%w: %s", ErrNoDecision, id)
}

// ReversalText is the work item a reversal is for the deciding session:
// the decision, by id, and the person's words. dund sends it as the
// message's Text (an older engine reads that); an engine that reads
// PeerMsg.Reverses builds the same from it (harness DecisionReversed).
func ReversalText(r proto.DecisionRef) string {
	on := ""
	if r.Step != "" {
		on = " (step " + r.Step + ")"
	}
	return fmt.Sprintf("[dun] The person reverses decision %s%s.\nThe question: %s\nYour call: %s\nTheir words: %s\n"+
		"Undo or redo what the call led to, as their words say; say what you changed.", r.ID, on, r.Question, r.Choice, strings.TrimSpace(r.Words))
}
