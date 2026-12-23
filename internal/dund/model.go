package dund

import (
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/hostmodel"
	"github.com/iodesystems/dun/proto"
)

// The host's model (docs/model.md "One model per host, in dund"): each
// principal's records, derived from what dund holds (its sessions, their
// plans and asks, the closed proposals and finished plans, the person's
// asks) and from what other sources registered (model_put: the gateway's
// own tasks and its view of the sessions it holds), sequenced by a
// hostmodel.Store. Nothing is stored: a dund restart is a new epoch, and a
// reader reads a snapshot.
//
// It is derived again when something it is made of changes: a session
// event of the kinds that change it (modelEvents, through the logs' hook),
// an ask kept or answered, a session made or forgotten, a source's put.
// Pokes within modelSettle are one derivation, so a turn's end and the
// plan written in it are seen together. While anyone follows a model,
// modelTick derives it again too, for what no event names (a session file
// on disk). Built on first use: a dund nobody asks pays nothing.

var (
	modelSettle = 25 * time.Millisecond
	modelTick   = 5 * time.Second
	// modelKeep is how many changes a model keeps for readers resuming.
	modelKeep = 4096
)

// modelEvents are the event types that change the model.
var modelEvents = map[string]bool{
	"turn_state": true, "plan": true, "agents": true, "engine": true, "ready": true,
	"done": true, "error": true, "turn": true, "proposal_edit": true, "session": true,
}

// modelHub is dund's models, one per principal.
type modelHub struct {
	svc  *Service
	once sync.Once
	wake chan struct{}

	mu sync.Mutex
	of map[string]*principalModel
}

// principalModel is one principal's model and the inputs other sources
// registered into it.
type principalModel struct {
	store   *hostmodel.Store
	mu      sync.Mutex
	sources map[string]proto.ModelInput
}

// model is principal's model, made (and derived once) on first use.
func (s *Service) model(principal string) *principalModel {
	h := &s.models
	h.once.Do(func() {
		h.svc, h.wake, h.of = s, make(chan struct{}, 1), map[string]*principalModel{}
		go h.run()
	})
	h.mu.Lock()
	m := h.of[principal]
	made := m == nil
	if made {
		m = &principalModel{store: hostmodel.NewStore(modelKeep), sources: map[string]proto.ModelInput{}}
		h.of[principal] = m
	}
	h.mu.Unlock()
	if made {
		s.deriveModel(principal, m)
	}
	return m
}

// modelPoke says the models may have changed: derived again after
// modelSettle. Free when no model was asked for.
func (s *Service) modelPoke() {
	h := &s.models
	h.mu.Lock()
	on := h.of != nil
	h.mu.Unlock()
	if !on {
		return
	}
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// modelHook is a session log's hook: the events that change the model poke it.
func (s *Service) modelHook(ev proto.Event) {
	if modelEvents[ev.Type] {
		s.modelPoke()
	}
}

// newLog is a session's log, its events poking the model.
func (s *Service) newLog(id string) *proto.Log {
	l := proto.NewLog(id, logCapacity)
	l.SetHook(s.modelHook)
	return l
}

func (h *modelHub) run() {
	tick := time.NewTicker(modelTick)
	defer tick.Stop()
	for {
		select {
		case <-h.svc.done:
			h.mu.Lock()
			for _, m := range h.of {
				m.store.Close()
			}
			h.mu.Unlock()
			return
		case <-h.wake:
			settle := time.NewTimer(modelSettle)
			select {
			case <-settle.C:
			case <-h.svc.done:
				settle.Stop()
				continue
			}
			select { // the pokes meanwhile are this derivation's
			case <-h.wake:
			default:
			}
		case <-tick.C:
			if !h.followed() {
				continue
			}
		}
		h.deriveAll()
	}
}

func (h *modelHub) followed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range h.of {
		if m.store.Subscribers() > 0 {
			return true
		}
	}
	return false
}

func (h *modelHub) deriveAll() {
	h.mu.Lock()
	of := make(map[string]*principalModel, len(h.of))
	for p, m := range h.of {
		of[p] = m
	}
	h.mu.Unlock()
	for p, m := range of {
		h.svc.deriveModel(p, m)
	}
}

// deriveModel derives principal's records now and puts them into its store.
func (s *Service) deriveModel(principal string, m *principalModel) []proto.ModelDelta {
	m.mu.Lock()
	defer m.mu.Unlock() // one derivation at a time: a later one never lands first
	inputs := map[string]proto.ModelInput{"dund": s.modelInput(principal)}
	for name, in := range m.sources {
		if name != "dund" {
			inputs[name] = in
		}
	}
	return m.store.Set(hostmodel.Derive(inputs, hostmodel.Options{Person: proto.PersonPrincipal(principal)}))
}

// modelInput is dund's own source: principal's sessions, their plans and
// asks, and the person's asks. dund runs these sessions: their run state is
// the truth (Runs).
func (s *Service) modelInput(principal string) proto.ModelInput {
	in := proto.ModelInput{Listing: s.PlanList(principal)}
	for _, r := range s.List(principal) {
		ms := proto.ModelSession{ID: r.ID, Workspace: r.Workspace, Runs: true, State: r.State, AgentState: r.AgentState,
			Parent: r.Parent, SpawnedBy: r.SpawnedBy}
		if r.Parent != "" {
			ms.Title = r.Title // a sub-agent's brief's first line
		}
		if t, err := time.Parse(time.RFC3339, r.LastActive); err == nil {
			ms.Updated = t
		}
		in.Sessions = append(in.Sessions, ms)
	}
	if s.yours != nil {
		in.Yours = s.yoursShown(principal, s.yours.List(principal))
	}
	return in
}

// ModelGet is principal's model after since in epoch, or a snapshot.
func (s *Service) ModelGet(principal string, q proto.ModelGet) proto.ModelReply {
	return s.model(principal).store.Since(q.Since, q.Epoch)
}

// ModelSubscribe is ModelGet and the batches after it.
func (s *Service) ModelSubscribe(principal string, q proto.ModelSubscribe, buffer int) (proto.ModelReply, *hostmodel.Sub) {
	return s.model(principal).store.Subscribe(q.Since, q.Epoch, buffer)
}

// ModelPut registers a source's input into principal's model (the
// gateway's), replacing what it said before, and derives it now.
func (s *Service) ModelPut(principal string, p proto.ModelPut) error {
	if p.Source == "" || p.Source == "dund" {
		return errModelSource
	}
	m := s.model(principal)
	m.mu.Lock()
	m.sources[p.Source] = p.Input
	m.mu.Unlock()
	s.deriveModel(principal, m)
	return nil
}

// followModel serves model_subscribe on c: the reply, then each batch,
// until c closes or falls behind (an ack with ErrSlow; it subscribes again
// after its last seq).
func (c *conn) followModel(cmd proto.Command, q proto.ModelSubscribe) {
	first, sub := c.srv.svc.ModelSubscribe(c.who, q, 64)
	defer sub.Close()
	c.reply(cmd, "", &first)
	for {
		select {
		case <-c.done:
			return
		case b, ok := <-sub.C():
			if !ok {
				if err := sub.Err(); err != nil {
					c.ack(proto.Command{CID: cmd.CID + ".end"}, "", err)
				}
				return
			}
			c.reply(proto.Command{}, "", &b)
		}
	}
}

var errModelSource = errorString("model_put: a source names itself, and not dund")

type errorString string

func (e errorString) Error() string { return string(e) }
