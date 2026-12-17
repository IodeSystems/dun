package dund

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Watches and living artifacts, dund's half (docs/sessions.md "Watches
// and artifacts"; the runs are plansvc.Live's, the same code the gateway
// hosts). dund runs every dun session's items, asleep or not: the plan is
// each session's sidecar (its notes, preamble.md beside it), the files
// are in its session directory, its commands run in its workspace. Each
// plan event of a session's engine syncs it (track), as does dund's start;
// a watch's change wakes the session as a service notice (planHost.Tell);
// the person's edit of an inline command goes to the engine as the control
// plan-field. The desk reaches them through the gateway (proto.PlanLive).

// newLive is dund's host of its sessions' watches and artifacts.
func (s *Service) newLive() *plansvc.Live {
	return plansvc.NewLive(plansvc.LiveHost{
		Plan: func(id string) (*taskgraph.Graph, string, bool) {
			ses := s.byID(id)
			if ses == nil {
				return nil, "", false
			}
			f := harness.SessionFile(ses.workspace, ses.id)
			g, ok := harness.PlanOf(f)
			if !ok {
				if g, ok = ses.queuedPlan(); !ok {
					return nil, "", false // no plan: nothing to keep
				}
			}
			return &g, harness.PreambleOf(f), true
		},
		Dir: func(id string) string { return plansvc.DunSessionDir("", id) },
		Folder: func(id string) string {
			if ses := s.byID(id); ses != nil {
				return ses.workspace
			}
			return ""
		},
		Tell: func(id string, n plansvc.Notice) {
			ses := s.byID(id)
			if ses == nil {
				return
			}
			to := id
			if t, ok := strings.CutPrefix(n.To, plansvc.ToOwner); ok {
				to = t
			}
			n.Plan = id // Tell names a session's plan by its name
			_ = planHost{s}.Tell(ses.owner, to, id, n)
		},
		SetField: func(_ context.Context, id, key, field, value, _ string) (bool, error) {
			ses := s.byID(id)
			if ses == nil {
				return false, ErrNoSession
			}
			b, err := json.Marshal(proto.PlanFieldCtl{Key: key, Field: field, Value: value})
			if err != nil {
				return false, err
			}
			return false, ses.send(proto.NewCommand("", &proto.ControlCmd{ID: "plan-field", Action: string(b)}))
		},
	})
}

// liveLoadAll loads every session's items (dund's start).
func (s *Service) liveLoadAll() {
	for _, ses := range s.all() {
		s.live.Load(ses.id)
	}
}

// PlanLive is one desk operation on principal's session's items.
func (s *Service) PlanLive(principal string, q proto.PlanLive) (proto.PlanLived, error) {
	ses, err := s.Get(principal, q.Session)
	if err != nil {
		return proto.PlanLived{}, err
	}
	return plansvc.LiveOp(context.Background(), s.live, ses.id, q)
}
