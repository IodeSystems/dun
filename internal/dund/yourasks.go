package dund

import (
	"errors"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/findings"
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
	for up := s.parentOf(ses.id); up != "" && up != proto.PlanOwnerOf && !seen[up]; up = s.parentOf(up) {
		seen[up] = true
		w.Chain = append(w.Chain, up)
	}
	return w
}

// parentOf is the session that launched session id, its SpawnedBy
// (session.spawner): a plan owner's spawner (proto.PlanOwnerOf: the
// person), a hosted sub-agent's parent; "" none or unknown. The one-dot
// rule's parent (plansvc.MayChange).
func (s *Service) parentOf(id string) string {
	ses := s.byID(id)
	if ses == nil {
		ses = s.hostedByID(id)
	}
	if ses == nil {
		return ""
	}
	return ses.spawner()
}

// yoursRecord is peer op "your_asks": the engine's adds and sets for its
// session, or its open items.
func (s *Service) yoursRecord(from *session, r *proto.YoursRecord) ([]proto.YourAsk, error) {
	if r == nil {
		return nil, errors.New("your_asks: no record")
	}
	w := s.yoursWho(from, r.Agent)
	if r.List && r.All { // every session's: reading is open (one dot)
		return s.yoursShown(from.owner, s.yours.OwnerItems(from.owner, r.Archived)), nil
	}
	if r.List {
		return s.yoursShown(from.owner, s.yours.OpenOf(w)), nil
	}
	if r.Suggest != nil {
		// A discussion's suggestion is for its spawner's ask (subject.go).
		as, agent := s.discussionAsSpawner(from)
		if agent != "" {
			w, r.Agent = s.yoursWho(as, agent), agent
		}
		g := *r.Suggest
		g.Agent = r.Agent
		got, err := s.yours.Suggest(w, g)
		return s.yoursShown(from.owner, got), err
	}
	got, err := s.yours.Record(w, r.Adds, r.Sets)
	if err == nil {
		s.findingsTell(from, r.Sets, got)
	}
	return s.yoursShown(from.owner, got), err
}

// findingsTell tells an item's session when sets moved it to done: an
// investigation with findings, which the session lists for the person to
// pick; a picked finding's fix, whose measure the session runs again (F20,
// docs/notes/improve-process.md). A waking notice; the engine takes it
// before a turn and runs none.
func (s *Service) findingsTell(from *session, sets []proto.YourAskSet, got []proto.YourAsk) {
	done := map[string]bool{}
	for _, c := range sets {
		if strings.EqualFold(strings.TrimSpace(c.State), proto.YoursDone) {
			done[strings.TrimSpace(c.ID)] = true
		}
	}
	by := map[string][]string{}
	for _, it := range got {
		switch {
		case !done[it.ID]:
		case it.Kind == proto.YoursInvestigation && len(it.Findings) > 0:
			by[it.Session] = append(by[it.Session], findings.PickLine(it.ID, len(it.Findings)))
		case it.Fixes != "" && it.From != "":
			by[it.Session] = append(by[it.Session], findings.DoneLine(it.ID, it.From, it.Fixes))
		}
	}
	for to, body := range by {
		n := plansvc.Notice{Event: findings.NoticeEvent, By: "dun", Body: body, Wake: true}
		if err := (planHost{s}).Tell(from.owner, to, from.id, n); err != nil {
			log.Printf("dund: findings: telling %s: %v", to, err)
		}
	}
}

// yoursShown is items as listed: each session's name as it is now, and
// an item waiting on an open ask on one of its steps says so, and whom
// the ask waits on when it is a session (owner first); its steps' watch
// and deadline (yoursWatch).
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
			w := "step " + r.Step + " asks: " + q
			if r.To != "" { // owner first: it waits on that session, not on you
				w += " (waiting on " + nameOr(names[r.To], r.To) + ")"
			}
			waiting[key{r.Session, r.Step}] = w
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
		s.yoursWatch(it)
	}
	return items
}

// YourAsksFrom is YourAsks for a client whose process is pid: the
// person's operations from inside a session are refused (insession.go),
// so a model that reaches dund's socket cannot accept for them.
func (s *Service) YourAsksFrom(principal string, pid int, q proto.YourAsks) (proto.YourAsksDone, error) {
	if q.Op != proto.YoursList && pid > 0 && s.inSession(pid) {
		return proto.YourAsksDone{}, errYoursInSession
	}
	return s.YourAsks(principal, q)
}

var errYoursInSession = errors.New("your asks are accepted, dropped and reopened by the person (the desk), not from inside a session")

// YourAsks is the person's operation q on their items: every item for
// list, else the items changed. The session an item was heard in is told
// what changes its work: a reopen wakes it (the person wants more); the
// person's confirmation (accept) and their corrections (re-word, done
// when, a discussion's suggestion applied, split, merge) are told to it
// once, one hop, with what changed and the person's own words (Carl
// 2026-12-19); a drop quietly, unless it was answered or done already.
// A session that is gone is recorded on the item (Untold): the act
// stands.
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
		if n, ok := yoursNotice(q, was, got); ok {
			untold, said := "", 0
			if err := (planHost{s}).Tell(principal, got[0].Session, "", n); err != nil {
				untold = "not told: " + err.Error()
			} else {
				said = len(q.Said)
			}
			for i, it := range got {
				if i > 0 {
					said = 0
				}
				s.yours.SetTold(principal, it.ID, untold, said)
			}
			if again, ok := s.yours.Get(principal, got[0].ID); ok {
				got[0] = again
			}
		}
		if q.Op == proto.YoursAccept || q.Op == proto.YoursDrop || q.Op == proto.YoursMerge {
			s.yoursClosed(principal, got)
		}
	}
	return proto.YourAsksDone{Items: s.yoursShown(principal, got)}, nil
}

// yoursClosed ends the discussions of the items the person archived, with
// no report: the session was told (subject.go).
func (s *Service) yoursClosed(principal string, got []proto.YourAsk) {
	for _, it := range got {
		if it.Archived == nil {
			continue
		}
		ses, err := s.Get(principal, it.Session)
		if err != nil {
			continue
		}
		if err := s.endSubject(ses, &proto.SubjectReq{Key: "yours:" + it.ID}); err != nil {
			log.Printf("dund: your ask %s's discussion: %v", it.ID, err)
		}
	}
}

// maxSaid bounds the person's words a notice quotes.
const maxSaid = 6

// yoursNotice is what the session an item was heard in is told of the
// person's operation q (was: the item before, got: the items after), and
// whether it is told at all.
func yoursNotice(q proto.YourAsks, was proto.YourAsk, got []proto.YourAsk) (plansvc.Notice, bool) {
	it := got[0]
	quote := strconv.Quote(it.Words)
	// The one shape of a resolution (plansvc.Resolution): the item, what
	// the person did, what changed, their words, what follows.
	r := plansvc.Resolution{Item: "your ask " + it.ID + " " + quote}
	said := func() {
		fresh := q.Said
		if was.SaidTold > 0 && was.SaidTold <= len(fresh) {
			fresh = fresh[was.SaidTold:] // each of their words is told once
		}
		var words []string
		for _, w := range fresh {
			if w = strings.TrimSpace(w); w != "" {
				words = append(words, w)
			}
		}
		if len(words) > maxSaid {
			words = words[len(words)-maxSaid:]
		}
		if note := strings.TrimSpace(q.Note); note != "" && q.Op != proto.YoursDrop {
			words = append(words, note)
		}
		r.Said = words
	}
	switch q.Op {
	case proto.YoursReopen:
		r.Event = "reopened"
		r.What = []string{"Its resolution was: " + resolutionOr(it.Resolution) + "."}
		r.Next = []string{"The person wants more: work it again and record it (dunctl asks set " + it.ID + " …)."}
		r.Wake = true
	case proto.YoursAccept:
		r.Event = "confirmed"
		r.What = []string{"The person accepted its resolution: " + resolutionOr(it.Resolution) + "."}
		r.Next = []string{"It is archived; nothing more is asked of you on it."}
		said()
	case proto.YoursDrop:
		if was.State == proto.YoursAnswered || was.State == proto.YoursDone {
			return plansvc.Notice{}, false
		}
		r.Event = "dropped"
		if note := strings.TrimSpace(q.Note); note != "" {
			r.Said = []string{note}
		}
		r.Next = []string{"Stop the work on it."}
	case proto.YoursReword, proto.YoursDoneWhen, proto.YoursApply:
		r.Item, r.Event = "your ask "+it.ID, "corrected"
		var what []string
		if it.Words != was.Words {
			what = append(what, "its words, from "+strconv.Quote(was.Words)+" to "+quote)
		}
		if it.DoneWhen != was.DoneWhen {
			what = append(what, "its done when, from "+strconv.Quote(was.DoneWhen)+" to "+strconv.Quote(it.DoneWhen))
		}
		if it.Resolution != was.Resolution {
			what = append(what, "its resolution, from "+strconv.Quote(resolutionOr(was.Resolution))+" to "+strconv.Quote(it.Resolution))
		}
		if len(what) == 0 {
			return plansvc.Notice{}, false // the same as it was: nothing changed
		}
		r.What = []string{"The person changed " + strings.Join(what, "; ") + "."}
		if was.State != it.State {
			r.What = append(r.What, "It is "+it.State+" again: its new done when is not met yet.")
		}
		said()
		r.Next = []string{"Work to it as it is now (dunctl asks ls)."}
		r.Wake = true
	case proto.YoursSplit, proto.YoursMerge:
		r.Item, r.Event = "your asks", q.Op+" ("+it.ID+")"
		r.What = []string{"The person's items are now:"}
		for _, g := range got {
			r.What = append(r.What, g.ID+" "+g.Kind+" "+strconv.Quote(g.Words)+" · "+g.State)
		}
		said()
		r.Wake = true
	default:
		return plansvc.Notice{}, false
	}
	return r.Notice(), true
}

func resolutionOr(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// yoursWatch sets it's Watch (the status line of its first step with a
// watch) and Deadline (its steps' earliest open one), with what ran at
// it, from Live (docs/notes/watch-and-deadline.md): not kept on the item.
func (s *Service) yoursWatch(it *proto.YourAsk) {
	if s.live == nil {
		return
	}
	var due time.Time
	for _, st := range it.Steps {
		w := s.live.StepWatch(it.Session, st)
		if it.Watch == "" {
			it.Watch = w.Watch
		}
		if !w.Due.IsZero() && (due.IsZero() || w.Due.Before(due)) {
			due, it.DeadlineDid = w.Due, w.Did
		}
	}
	if !due.IsZero() {
		it.Deadline = due.UTC().Format(time.RFC3339)
	}
}
