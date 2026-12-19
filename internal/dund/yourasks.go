package dund

import (
	"errors"
	"strconv"
	"strings"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/yourasks"
	"github.com/iodesystems/dun/proto"
)

// Your asks, dund's half (docs/asks.md "Your questions and requests: the
// other direction"; internal/yourasks). dund keeps every session's items
// in <dir>/your-asks.json. An engine records and moves its session's
// items (peer op "your_asks", yoursRecord); a client lists them and does
// the person's operations (proto.YourAsks, YourAsks). The person's
// operations come only from a client, never from a session: a client
// inside a session is refused, as for a proposal's answer.

// yoursWho is who records from ses: its principal, its parents (a
// hosted sub-agent's parent, a plan owner's spawner, theirs in turn), and
// its name and folder now.
func (s *Service) yoursWho(ses *session, agent string) yourasks.Who {
	w := yourasks.Who{Owner: ses.owner, Session: ses.id, Agent: agent, Workspace: ses.workspace, Name: s.sessionNames(ses.owner)[ses.id]}
	seen := map[string]bool{ses.id: true}
	at := ses
	for at != nil {
		up := ""
		if p, _, ok := harness.ParseChildID(at.id); ok {
			up = p
		} else {
			at.actMu.Lock()
			up = at.spawnedBy
			at.actMu.Unlock()
		}
		if up == "" || up == proto.PlanOwnerOf || seen[up] {
			break
		}
		seen[up] = true
		w.Chain = append(w.Chain, up)
		at = s.byID(up)
	}
	return w
}

// yoursRecord is peer op "your_asks": the engine's adds and sets for its
// session, or its open items.
func (s *Service) yoursRecord(from *session, r *proto.YoursRecord) ([]proto.YourAsk, error) {
	if r == nil {
		return nil, errors.New("your_asks: no record")
	}
	w := s.yoursWho(from, r.Agent)
	if r.List {
		return s.yoursShown(from.owner, s.yours.OpenOf(w)), nil
	}
	got, err := s.yours.Record(w, r.Adds, r.Sets)
	return s.yoursShown(from.owner, got), err
}

// yoursShown is items as listed: each session's name as it is now, and
// an item waiting on an open ask on one of its steps says so.
func (s *Service) yoursShown(principal string, items []proto.YourAsk) []proto.YourAsk {
	names := s.sessionNames(principal)
	type key struct{ session, step string }
	waiting := map[key]string{}
	for _, r := range s.asks.All() {
		if r.Owner == principal && r.Step != "" {
			q := r.Question
			if q == "" {
				q = r.StepTitle
			}
			waiting[key{r.Session, r.Step}] = "step " + r.Step + " asks: " + q
		}
	}
	for i := range items {
		it := &items[i]
		if n := names[it.Session]; n != "" {
			it.Name = n
		}
		if it.Archived != nil {
			continue
		}
		for _, st := range it.Steps {
			if q := waiting[key{it.Session, st}]; q != "" {
				it.Waiting = q
				break
			}
		}
	}
	return items
}

// YourAsksFrom is YourAsks for a client whose process is pid: the
// person's operations from inside a session are refused (insession.go),
// so a model that reaches dund's socket cannot accept for them.
func (s *Service) YourAsksFrom(principal string, pid int, q proto.YourAsks) (proto.YourAsksDone, error) {
	if q.Op != proto.YoursList && pid > 0 && inSession(pid) {
		return proto.YourAsksDone{}, errYoursInSession
	}
	return s.YourAsks(principal, q)
}

var errYoursInSession = errors.New("your asks are accepted, dropped and reopened by the person (the desk), not from inside a session")

// YourAsks is the person's operation q on their items: every item for
// list, else the items changed. A reopened item's session is told (it
// wakes: the person wants more); a dropped one's, quietly, unless it was
// answered or done already.
func (s *Service) YourAsks(principal string, q proto.YourAsks) (proto.YourAsksDone, error) {
	if q.Op == proto.YoursList {
		return proto.YourAsksDone{Items: s.yoursShown(principal, s.yours.List(principal))}, nil
	}
	var was proto.YourAsk
	if q.Item != "" {
		was, _ = s.yours.Get(principal, q.Item)
	}
	got, err := s.yours.Person(principal, q)
	if err != nil {
		return proto.YourAsksDone{}, err
	}
	if len(got) > 0 {
		s.yoursTell(principal, q, was, got)
	}
	return proto.YourAsksDone{Items: s.yoursShown(principal, got)}, nil
}

// yoursTell tells the session an item was heard in what the person did
// that changes its work.
func (s *Service) yoursTell(principal string, q proto.YourAsks, was proto.YourAsk, got []proto.YourAsk) {
	it := got[0]
	quote := strconv.Quote(it.Words)
	n := plansvc.Notice{By: "you"}
	switch q.Op {
	case proto.YoursReopen:
		n.Event = "your ask " + it.ID + " " + quote + " reopened"
		n.Body = []string{"Its resolution was: " + resolutionOr(it.Resolution) + ". The person wants more: work it again and record it (dunctl asks set " + it.ID + " …)."}
		n.Wake = true
	case proto.YoursDrop:
		if was.State == proto.YoursAnswered || was.State == proto.YoursDone {
			return
		}
		n.Event = "your ask " + it.ID + " " + quote + " dropped"
		n.Body = []string{"Stop the work on it."}
		if note := strings.TrimSpace(q.Note); note != "" {
			n.Body = append(n.Body, "Their words: "+note)
		}
	case proto.YoursReword, proto.YoursSplit, proto.YoursMerge:
		var lines []string
		for _, g := range got {
			lines = append(lines, g.ID+" "+g.Kind+" "+strconv.Quote(g.Words)+" · "+g.State)
		}
		n.Event = "your asks " + q.Op + " (" + it.ID + ")"
		n.Body = append([]string{"The person's items are now:"}, lines...)
	default:
		return
	}
	_ = planHost{s}.Tell(principal, it.Session, "", n)
}

func resolutionOr(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
