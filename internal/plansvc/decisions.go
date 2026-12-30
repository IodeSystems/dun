package plansvc

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/proto"
)

// Decisions made for the person (proto.Decision, F13; docs/asks.md
// "Decided for you"). The calls agents made that the person could have
// made. They live in their own state file (DecisionsState), not in the
// asks' index: a dund rolled back to before F13 rewrites plan-asks.json
// without them, and never opens decisions.json. Dropped with their
// session (DropSession); at most decisionsPerOwner per principal, the
// reversed ones first, then the oldest. Not the person's answers to
// proposals (Asks.decided, ProposalDecision): those are the person's
// own; these were made for them.

// DecisionsState is the decisions' file's name in State.
const DecisionsState = "decisions.json"

// decisionsPerOwner is how many decisions a principal keeps. A person
// reads them as a list in Your asks; past a few hundred, the old ones say
// nothing the session's chat does not. Past it, the reversed ones go
// first (dealt with), then the oldest.
const decisionsPerOwner = 500

// DecisionRec is a decision as the store keeps it: whose (Owner, the
// principal of its session) and the record.
type DecisionRec struct {
	Owner string `json:"owner"`
	proto.Decision
}

type decisionFile struct {
	// Next is the asks' count (plan-asks.json's next) at the last
	// decision: the two files keep one count, and OpenAsks starts from
	// the higher, so losing either file (gone, or set aside as .bad)
	// gives no id twice. An older dund keeps plan-asks.json's.
	Next      int           `json:"next"`
	Decisions []DecisionRec `json:"decisions"`
}

// ErrNoDecision: no decision has that id for the caller.
var ErrNoDecision = errors.New("no such decision")

// openDecisions reads the decisions kept in st (OpenAsks). A file that
// does not read is kept aside (.bad), as the asks' index is.
func (a *Asks) openDecisions() {
	b, err := a.st.ReadState(DecisionsState)
	if err != nil || len(b) == 0 {
		return
	}
	var f decisionFile
	if err := json.Unmarshal(b, &f); err != nil {
		log.Printf("tasks: decisions: %s: %v (kept as %s.bad)", DecisionsState, err, DecisionsState)
		_ = a.st.WriteState(DecisionsState+".bad", b)
		_ = a.st.WriteState(DecisionsState, nil)
		return
	}
	a.decisionsNext, a.decisions = f.Next, f.Decisions
}

// saveDecisionsLocked writes the decisions, when they changed since the
// last write (saveLocked calls it).
func (a *Asks) saveDecisionsLocked() {
	if !a.decisionsDirty {
		return
	}
	b, err := json.MarshalIndent(decisionFile{Next: a.decisionsNext, Decisions: a.decisions}, "", "  ")
	if err == nil {
		err = a.st.WriteState(DecisionsState, b)
	}
	if err != nil {
		log.Printf("tasks: decisions: %v", err)
		return
	}
	a.decisionsDirty = false
}

// capDecisionsLocked keeps owner's decisions to decisionsPerOwner: the
// reversed ones go first, oldest first, then the oldest of the rest.
func (a *Asks) capDecisionsLocked(owner string) {
	n := 0
	for _, d := range a.decisions {
		if d.Owner == owner {
			n++
		}
	}
	for _, reversed := range []bool{true, false} {
		for i := 0; i < len(a.decisions) && n > decisionsPerOwner; {
			if d := a.decisions[i]; d.Owner == owner && (!reversed || d.Reversed != nil) && !a.reversing[d.ID] {
				a.decisions = slices.Delete(a.decisions, i, i+1)
				n--
				continue
			}
			i++
		}
	}
}

// Decide keeps d for owner, with its id and time, and returns it. A
// decision with no question or no choice is refused: it is what the
// person reads. A second of source ask on the same ask replaces the first,
// keeping its id, time and reversal.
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
	a.saveLocked() // both files: the count goes to plan-asks.json too
	return d, nil
}

// decideLocked keeps d for owner. Called with a.mu held; the caller saves.
func (a *Asks) decideLocked(owner string, d proto.Decision) proto.Decision {
	if d.At == "" {
		d.At = time.Now().UTC().Format(time.RFC3339)
	}
	a.decisionsDirty = true
	if d.Source == proto.DecisionAsk && d.Ask != "" {
		if i := slices.IndexFunc(a.decisions, func(x DecisionRec) bool { return x.Source == proto.DecisionAsk && x.Ask == d.Ask }); i >= 0 {
			was := a.decisions[i]
			d.ID, d.At, d.Reversed = was.ID, was.At, was.Reversed // the same call, recorded again: when it was made and its reversal stay
			a.decisions[i] = DecisionRec{Owner: owner, Decision: d}
			return d
		}
	}
	a.next++ // the asks' count: kept in both files, so either one lost gives no id twice
	a.decisionsNext = a.next
	prefix := a.Prefix
	if prefix == "" {
		prefix = "pa"
	}
	d.ID = prefix + "d" + strconv.Itoa(a.next)
	a.decisions = append(a.decisions, DecisionRec{Owner: owner, Decision: d})
	a.capDecisionsLocked(owner)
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

// ClaimReversal starts the person's reversal of owner's decision id: it
// is marked under way, so a second reversal is refused before anything is
// sent. The caller sends the words to the deciding session, then confirms
// (Reverse), or gives the claim back when they did not go
// (ReleaseReversal).
func (a *Asks) ClaimReversal(owner, id string) (DecisionRec, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, d := range a.decisions {
		if d.ID != id || d.Owner != owner {
			continue
		}
		if d.Reversed != nil {
			return DecisionRec{}, fmt.Errorf("decision %s was reversed already, at %s", id, d.Reversed.At)
		}
		if a.reversing[id] {
			return DecisionRec{}, fmt.Errorf("decision %s: a reversal of it is on its way to its session", id)
		}
		if a.reversing == nil {
			a.reversing = map[string]bool{}
		}
		a.reversing[id] = true
		return d, nil
	}
	return DecisionRec{}, fmt.Errorf("%w: %s", ErrNoDecision, id)
}

// ReleaseReversal gives back the claim on decision id: its reversal did
// not reach the session, and may be asked again.
func (a *Asks) ReleaseReversal(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.reversing, id)
}

// Reverse marks owner's decision id reversed by by, with the person's
// words, and ends its claim (ClaimReversal). A decision reversed once is
// refused a second time: its session has the first.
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
		delete(a.reversing, id)
		if d.Reversed != nil {
			return proto.Decision{}, fmt.Errorf("decision %s was reversed already, at %s", id, d.Reversed.At)
		}
		d.Reversed = &proto.DecisionReversal{By: by, At: time.Now().UTC().Format(time.RFC3339), Words: words}
		a.decisionsDirty = true
		a.saveDecisionsLocked()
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
