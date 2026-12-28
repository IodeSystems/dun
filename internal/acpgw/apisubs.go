package acpgw

// The host's subscriptions on gat (docs/dun-acp.md "The subscriptions
// (as built)"; docs/notes/api-stack.md increment d): modelDeltas and
// trustEvents, served over graphql-transport-ws at /api/graphql. Each is
// a subscriber of the host-event hub (hub.go), the second kind beside an
// ACP desk connection: it registers before it reads, so nothing published
// between its read and its first push is missed, and unregisters when the
// desk completes it or goes (gat cancels its ctx).

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"sync"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/sse"
	"github.com/iodesystems/agentkit/trust/keypart"
	"github.com/iodesystems/gwag/v2/gw/gat"
)

var (
	// streamQueueBytes is how far a subscription may fall behind, in
	// bytes, before the gateway ends it. Smaller than an ACP desk's
	// (connQueueBytes): no replay goes on a stream, and the desk
	// resubscribes from its seq, so an end costs one read.
	streamQueueBytes = 16 << 20
	// wsDeadline is gat's WSInitTimeout and WSWriteTimeout: readWait, the
	// ACP socket's write deadline. gat's defaults (3 s for
	// connection_init, 5 s per write) are missed on the relay and WebRTC
	// paths and by a phone's tunnel waking.
	wsDeadline = readWait
)

// hubStream is a subscription's side of the hub: the params of each note
// published to it, queued. send never blocks (the hub calls it under its
// lock); past streamQueueBytes the stream is cut (lost is closed).
type hubStream struct {
	mu    sync.Mutex
	q     []json.RawMessage
	bytes int
	wake  chan struct{}
	lost  chan struct{}
	cut   bool
}

func newHubStream() *hubStream {
	return &hubStream{wake: make(chan struct{}, 1), lost: make(chan struct{})}
}

func (h *hubStream) send(m msg) {
	p := m["params"]
	h.mu.Lock()
	if h.cut {
		h.mu.Unlock()
		return
	}
	if h.bytes+len(p) > streamQueueBytes {
		h.cut = true
		h.q, h.bytes = nil, 0
		h.mu.Unlock()
		close(h.lost)
		return
	}
	h.q = append(h.q, p)
	h.bytes += len(p)
	h.mu.Unlock()
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

func (h *hubStream) take() []json.RawMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	q := h.q
	h.q, h.bytes = nil, 0
	return q
}

// follow registers h for topic, calls first, then each queued note's
// params, until ctx ends, h is cut, or a call fails. It unregisters h.
func (s *Server) follow(ctx context.Context, topic hubTopic, first func() bool, each func(json.RawMessage) bool) {
	h := newHubStream()
	s.pushes.register(h, topic)
	defer s.pushes.unregister(h)
	if !first() {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.lost:
			s.Logf("dun-acp: a subscription fell %d MiB behind; ended (the desk resubscribes)", streamQueueBytes>>20)
			return
		case <-h.wake:
			for _, p := range h.take() {
				if !each(p) {
					return
				}
			}
		}
	}
}

// registerSubs registers the subscriptions on api and g (newAPI).
func (s *Server) registerSubs(api huma.API, g *gat.Gateway) {
	g.WSInitTimeout(wsDeadline).WSWriteTimeout(wsDeadline)
	// s.gate checked the origin before the request reached gat (serveAPI);
	// gat's own check (Origin == Host) would refuse an origin s.gate
	// allows.
	g.WSSkipOriginCheck(true)

	s.opInputs["modelDeltas"], s.opInputs["trustEvents"] = reflect.TypeFor[modelIn](), reflect.TypeFor[trustIn]()
	gat.RegisterSSE(api, g, huma.Operation{
		OperationID: "modelDeltas",
		Method:      http.MethodGet,
		Path:        "/modelDeltas",
		Summary:     "The host's model's changes: first what model(since, epoch) answers, then each _dun/model push.",
	}, map[string]any{"push": modelPush{}}, s.subModelDeltas)

	gat.RegisterSSE(api, g, huma.Operation{
		OperationID: "trustEvents",
		Method:      http.MethodGet,
		Path:        "/trustEvents",
		Summary:     "The host's trust: first GET /host/trust's answer, then each _dunacp/trust event.",
	}, map[string]any{"trust": trustNote{}}, s.subTrustEvents)
}

// subModelDeltas is the subscription modelDeltas(since, epoch). First:
// what the query model(since, epoch) answers (a snapshot, or the deltas
// after since). Then each _dun/model push as pushModel made it: a reset
// and a setup note as they are; deltas at or below the seq sent dropped,
// and a reset in place of the rest when they do not follow it or are in
// another epoch. A failed read ends the stream with nothing sent: the
// desk takes that as the subscription failing.
func (s *Server) subModelDeltas(ctx context.Context, in *modelIn, send sse.Sender) {
	var epoch string
	var seq uint64
	s.follow(ctx, topicModel, func() bool {
		a, err := s.modelRead(ctx, in.Since, in.Epoch)
		if err != nil {
			s.Logf("dun-acp: modelDeltas: %s", err.msg)
			return false
		}
		epoch, seq = a.Epoch, a.Seq
		return send.Data(modelPush{ModelAnswer: a}) == nil
	}, func(p json.RawMessage) bool {
		var a modelPush
		if json.Unmarshal(p, &a) != nil {
			return true
		}
		switch {
		case a.Setup != nil:
		case a.Reset:
			epoch, seq = a.Epoch, a.Seq
		default:
			out, ok := after(a, epoch, seq)
			if !ok {
				a = modelPush{ModelAnswer: ModelAnswer{Host: a.Host, Schema: a.Schema, Epoch: a.Epoch, Seq: a.Seq}, Reset: true}
			} else if len(out.Deltas) == 0 {
				return true // sent already
			} else {
				a = out
			}
			epoch, seq = a.Epoch, a.Seq
		}
		return send.Data(a) == nil
	})
}

// after is push a's deltas past seq in epoch; !ok when they do not
// follow it (a gap) or are in another epoch.
func after(a modelPush, epoch string, seq uint64) (modelPush, bool) {
	if a.Epoch != epoch {
		return a, false
	}
	var keep []modelDelta
	for _, d := range a.Deltas {
		if d.Seq > seq {
			keep = append(keep, d)
		}
	}
	if len(keep) > 0 && keep[0].Seq != seq+1 {
		return a, false
	}
	a.Deltas = keep
	return a, true
}

// trustNote is one message of trustEvents: the trust state first, then
// one event each.
type trustNote struct {
	Host string `json:"host"`
	// Snapshot is GET /host/trust's answer (trustAnswer), as that route
	// sends it: the desk reads both with one decoder (tiles/hostsec.ts
	// toTrust).
	Snapshot json.RawMessage `json:"snapshot,omitempty"`
	// Event is one event as _dunacp/trust carries it.
	Event *keypart.Event `json:"event,omitempty"`
}

type trustIn struct {
	Device string `query:"device" doc:"A device's key (base64): the snapshot carries each pending run's draft for it, as GET /host/trust?device= does."`
}

// subTrustEvents is the subscription trustEvents: the trust state as GET
// /host/trust answers it, then each event as _dunacp/trust carries it. No
// cursor: a desk that subscribes again gets the state again.
func (s *Server) subTrustEvents(ctx context.Context, in *trustIn, send sse.Sender) {
	s.follow(ctx, topicTrust, func() bool {
		dev, err := decodeDevice(in.Device)
		if err != nil {
			return false
		}
		b, _ := json.Marshal(s.trustState(ctx, dev))
		return send.Data(trustNote{Host: s.Name, Snapshot: b}) == nil
	}, func(p json.RawMessage) bool {
		var n struct {
			Host  string        `json:"host"`
			Event keypart.Event `json:"event"`
		}
		if json.Unmarshal(p, &n) != nil {
			return true
		}
		return send.Data(trustNote{Host: n.Host, Event: &n.Event}) == nil
	})
}
