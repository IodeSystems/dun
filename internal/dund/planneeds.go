package dund

import (
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Needs on other plans' steps, dund's half (docs/sessions.md "Plans that
// need other plans"; the rules are plansvc.XNeeds'). dund gives the plans
// (each session's sidecar, or the plan queued for an owner not started
// yet: dundPlans), the delivery (planHost: the Writer queues the control
// plan-xneed for an owner without a running slot, and the Waker's message
// is the scheduler's), and the trigger: each plan event of a session's
// engine (track) syncs its principal's needs, as do dund's start and a
// session forgotten. An engine asks dund to resolve its plan's needs with
// the peer op plan_refs; a spawn whose plan holds one is resolved before
// the owner is made, so a bad need refuses the spawn.

// dundPlans is dund's sessions' plans, for the task layer (plansvc.Plans).
type dundPlans struct{ s *Service }

var _ plansvc.Plans = (*dundPlans)(nil)

// PlansOf is principal's sessions' plans: each one's whole graph from its
// sidecar, or the plan waiting in an owner's queue.
func (p dundPlans) PlansOf(principal string) []plansvc.PlanNow {
	names := p.s.sessionNames(principal)
	var out []plansvc.PlanNow
	for _, ses := range p.s.all() {
		if !ses.isMember(principal) {
			continue
		}
		pn := plansvc.PlanNow{ID: ses.id, Name: names[ses.id]}
		if d, ok := plansvc.ReadFile(harness.PlanFile(harness.SessionFile(ses.workspace, ses.id))); ok {
			g := d.Graph.Clone()
			pn.Graph = &g
		} else if g, ok := ses.queuedPlan(); ok {
			m := planfile.Merge(nil, &g)
			pn.Graph = m
		}
		out = append(out, pn)
	}
	return out
}

// planRefs resolves the asking engine's plan's needs on other plans
// (peer op plan_refs): the plan back, resolved, or why not.
func (s *Service) planRefs(from *session, req *proto.PlanRefsReq) (json.RawMessage, error) {
	if req == nil || len(req.Graph) == 0 {
		return nil, errors.New("plan_refs: no plan")
	}
	var g taskgraph.Graph
	if err := json.Unmarshal(req.Graph, &g); err != nil {
		return nil, errors.New("plan_refs: " + err.Error())
	}
	if err := s.xneeds.Resolve(from.owner, from.id, &g); err != nil {
		return nil, err
	}
	return json.Marshal(g)
}

// spawnRefs refuses a spawn whose plan holds a need on another plan's
// step that dund cannot resolve (an unknown plan or step, a cycle): the
// owner's engine resolves it again as its plan lands.
func (s *Service) spawnRefs(principal, text string) error {
	g, _, probs := planfile.ParsePreamble(text)
	if len(probs) > 0 || g == nil || !planfile.HasXNeeds(g) {
		return nil // the spawner checked the plan; its engine refuses what is wrong
	}
	if err := s.xneeds.Resolve(principal, "", planfile.Merge(nil, g)); err != nil {
		return errors.New("plan_spawn: " + strings.ReplaceAll(err.Error(), "\n", "; "))
	}
	return nil
}

// xsyncs coalesces the syncs of each principal's needs: one at a time,
// and a change during one makes one more after it.
type xsyncs struct {
	mu      sync.Mutex
	running map[string]bool
	again   map[string]bool
}

// planXSync syncs principal's needs on other plans' steps
// (plansvc.XNeeds.Sync), off the caller's goroutine.
func (s *Service) planXSync(principal string) {
	x := &s.xsync
	x.mu.Lock()
	if x.running == nil {
		x.running, x.again = map[string]bool{}, map[string]bool{}
	}
	if x.running[principal] {
		x.again[principal] = true
		x.mu.Unlock()
		return
	}
	x.running[principal] = true
	x.mu.Unlock()
	started := s.bg.Go(func() {
		for {
			for _, err := range s.xneeds.Sync(principal) {
				log.Printf("dund: %v", err)
			}
			x.mu.Lock()
			if !x.again[principal] {
				delete(x.running, principal)
				x.mu.Unlock()
				return
			}
			delete(x.again, principal)
			x.mu.Unlock()
		}
	})
	if !started { // dund is closing: the next start syncs (planXSyncAll)
		x.mu.Lock()
		delete(x.running, principal)
		x.mu.Unlock()
	}
}

// planXSyncAll syncs every principal's needs (dund's start).
func (s *Service) planXSyncAll() {
	seen := map[string]bool{}
	for _, ses := range s.all() {
		if !seen[ses.owner] {
			seen[ses.owner] = true
			s.planXSync(ses.owner)
		}
	}
}

// query answers dunctl q (peer op "query"): what the address reaches among
// the asking session's principal's plans and asks (plansvc.Query).
func (s *Service) query(from *session, addr string) (proto.QueryResult, error) {
	a, err := proto.ParseAddress(addr)
	if err != nil {
		return proto.QueryResult{}, err
	}
	if a.Host == localHostName() {
		a.Host = ""
	}
	ask := func(id string) (plansvc.QueryAsk, bool) {
		if s.yours != nil {
			if y, ok := s.yours.Get(from.owner, id); ok {
				return plansvc.QueryAsk{Session: y.Session, Steps: y.Steps, Title: y.Words, State: y.State}, true
			}
		}
		if s.asks != nil {
			if r, ok := s.asks.Get(from.owner, id); ok {
				return plansvc.QueryAsk{Session: r.Session, Steps: []string{r.Step}, Title: r.Question, State: "open"}, true
			}
		}
		return plansvc.QueryAsk{}, false
	}
	return plansvc.Query(dundPlans{s}.PlansOf(from.owner), ask, sessionTree{s, from.owner}, a)
}

// sessionTree is the session hierarchy a query reads (plansvc.QueryTree):
// each session's SpawnedBy (session.spawner). A legacy <parent>.<n> id
// is found as any is (Get, getHosted); no row lists it.
// sessionTree implements plansvc.QueryTree; query_test.go drives the real type.
var _ plansvc.QueryTree = (*sessionTree)(nil)

type sessionTree struct {
	s         *Service
	principal string
}

func (t sessionTree) Up(id string) (string, bool) {
	ses, err := t.s.Get(t.principal, id)
	if err != nil {
		return "", false
	}
	return ses.spawner(), true
}

// Facts are id's facts now (sessionFacts); Run "gone" when dund keeps no
// such session.
func (t sessionTree) Facts(id string) proto.SessionFacts {
	ses, err := t.s.Get(t.principal, id)
	if err != nil {
		return proto.SessionFacts{Run: "gone"}
	}
	return t.s.sessionFacts(ses)
}

// sessionFacts are ses's state, its work, the open asks it raised, its
// spend and its last report's first line (proto.SessionFacts): what dunctl
// q <root>?depth=all says of each session in a tree (6f). Read from the
// session as it is now; nothing is stored for it.
func (s *Service) sessionFacts(ses *session) proto.SessionFacts {
	ses.mu.Lock()
	running, personStopped := ses.running, ses.personStopped
	ses.mu.Unlock()
	var f proto.SessionFacts
	ses.actMu.Lock()
	child, asking, inTurn := ses.child, ses.asking, ses.inTurn
	stopped := personStopped || ses.spend.Paused == plansvc.PausedStopped
	reported := ses.lastReport != ""
	if ses.spend.Spent != nil {
		v := *ses.spend.Spent
		f.Spent = &v
	}
	f.Report = ses.lastReport
	ended := child != nil && child.Ended
	if child != nil {
		switch {
		case child.Step != "":
			f.Work = "step " + child.Step
		case child.Subject != "":
			f.Work = "subject " + child.Subject
		default:
			f.Work = "brief"
		}
	}
	ses.actMu.Unlock()
	switch {
	case ended:
		f.Run = "done"
	case !running && s.planQueued(ses.id):
		f.Run = proto.StateQueued
	case !running && stopped: // the person's Stop, or Stop all's mark
		f.Run = "stopped"
	case !running && reported && child != nil: // it finished and gave its slot back
		f.Run = "done"
	case !running: // waiting: its next message starts it
		f.Run = proto.SessionIdle
	case asking:
		f.Run = proto.SessionAsking
	case inTurn:
		f.Run = proto.SessionBusy
	default:
		f.Run = proto.SessionIdle
	}
	if s.asks != nil {
		for _, r := range s.asks.All() {
			if r.Owner == ses.owner && r.Session == ses.id {
				f.Asks = append(f.Asks, "ask:"+r.ID+" "+clipLine(r.Question, 120))
			}
		}
	}
	return f
}

// Kids are the sessions whose SpawnedBy is id, in registry order.
func (t sessionTree) Kids(id string) []string {
	var out []string
	for _, ses := range t.s.all() {
		if ses.isMember(t.principal) && ses.spawner() == id {
			out = append(out, ses.id)
		}
	}
	return out
}
