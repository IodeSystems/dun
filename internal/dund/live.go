package dund

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
// A step's deadline (docs/notes/watch-and-deadline.md) escalates as
// dund's own ask (deadlineEscalate) and switches to its fallback by the
// control plan-deadline.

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
		Escalate: s.deadlineEscalate,
		Alternate: func(id, step, fallback string, done func(error)) {
			s.deadlineSwitch(id, step, fallback, func(err error) {
				if err == nil {
					s.deadlineDecided(id, step, fallback) // a call made for the person (F13)
				}
				done(err)
			})
		},
	})
}

// deadlineEscalate keeps a step's deadline ask for the person, dund's own
// (proto.StepAsk.Deadline), in the one ask store: the existing ask card.
// A step with an open ask already keeps it: the person has that one in
// front of them, and the owner is told instead (plansvc deadline.go).
func (s *Service) deadlineEscalate(id string, a proto.StepAsk) error {
	ses := s.byID(id)
	if ses == nil {
		return ErrNoSession
	}
	for _, r := range s.asks.All() {
		if r.Session == id && r.Step == a.Step {
			return fmt.Errorf("step %s has an open ask already (ask:%s)", a.Step, r.ID)
		}
	}
	s.asks.AskPerson(ses.owner, a)
	s.modelNow(ses.owner) // the ask, in the model as it is kept (model.go)
	return nil
}

// deadlineSwitch sends session id's engine the control plan-deadline and
// calls done with its answer, read from the session's log: nil when the
// engine made the switch; else the reason it refused, or that it did not
// answer. No answer is: the send failed (its start failed), no engine runs
// after the send (a plan owner's control queued for a slot), the engine's
// state event says it stopped, gave up or is restarting (the start and
// exit paths' EngineState, which a control written to it does not
// outlive), the log dropped this reader, or dund closed. No timer: an
// event ends the wait (plansvc switchDone escalates).
func (s *Service) deadlineSwitch(id, step, fallback string, done func(error)) {
	ses := s.byID(id)
	if ses == nil {
		done(fmt.Errorf("session %s is gone", id))
		return
	}
	rb := make([]byte, 8)
	_, _ = rand.Read(rb)
	rid := hex.EncodeToString(rb)
	b, err := json.Marshal(proto.PlanDeadlineCtl{Step: step, Fallback: fallback, RID: rid})
	if err != nil {
		done(err)
		return
	}
	_, sub, err := ses.log.Subscribe(ses.log.Last(), subBuffer)
	if err != nil {
		done(fmt.Errorf("its engine's answer cannot be read: %w", err))
		return
	}
	if err := (planHost{s}).WriteCommands(id, proto.NewCommand("", &proto.ControlCmd{ID: "plan-deadline", Action: string(b)})); err != nil {
		sub.Close()
		done(fmt.Errorf("its engine did not take the switch: %w", err))
		return
	}
	ses.mu.Lock()
	running := ses.eng != nil
	ses.mu.Unlock()
	if !running {
		sub.Close()
		done(errors.New("no engine runs for it to answer (its control waits for a running slot)"))
		return
	}
	s.bg.Go(func() {
		defer sub.Close()
		done(awaitSwitch(sub.C(), rid, s.done))
	})
}

// awaitSwitch is the engine's answer to plan-deadline request rid on its
// log's events: nil ok, else why not.
func awaitSwitch(evs <-chan proto.Event, rid string, closing <-chan struct{}) error {
	for {
		select {
		case ev, ok := <-evs:
			if !ok {
				return errors.New("its engine's answer was not read (the log dropped dund's reader)")
			}
			if st, ok := ev.Payload.(*proto.EngineState); ok {
				switch st.State {
				case "stopped", "gave_up", "restarting":
					return fmt.Errorf("its engine %s before it answered%s", strings.ReplaceAll(st.State, "_", " "), reasonOf(st.Reason))
				}
				continue
			}
			ce, isCtl := ev.Payload.(*proto.ControlEvent)
			if !isCtl || ce.ID != "plan-deadline" {
				continue
			}
			var c proto.PlanDeadlineCtl
			if json.Unmarshal([]byte(ce.Action), &c) != nil || c.RID != rid {
				continue
			}
			if why, refused := strings.CutPrefix(ce.Message, proto.PlanDeadlineRefused); refused {
				return errors.New(why)
			}
			if strings.HasPrefix(ce.Message, proto.PlanDeadlineOK) {
				return nil
			}
			return fmt.Errorf("its engine answered %q", ce.Message) // an engine from before the answer
		case <-closing:
			return errors.New("dund closed before its engine answered")
		}
	}
}

func reasonOf(r string) string {
	if r == "" {
		return ""
	}
	return ": " + r
}

// deadlineAnswer is the person's answer to a deadline ask: plansvc's to
// apply (the switch, more time, or the owner told to do it).
func (s *Service) deadlineAnswer(principal string, r plansvc.Rec, p proto.PlanAnswer) (proto.PlanAnswered, error) {
	if _, err := s.Get(principal, r.Session); err != nil {
		return proto.PlanAnswered{}, plansvc.ErrNoAsk
	}
	if _, ok := s.asks.Take(principal, r.ID); !ok {
		return proto.PlanAnswered{}, plansvc.ErrNoAsk
	}
	sent, err := s.live.DeadlineAnswer(context.Background(), r.Session, r.StepAsk, p.Choice)
	if err != nil {
		s.asks.Restore(r)
		return proto.PlanAnswered{}, err
	}
	s.modelNow(principal)
	return proto.PlanAnswered{Sent: sent}, nil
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
