package acpgw

// The host-event hub (docs/dun-acp.md "Host-wide pushes"; decisions.md
// "The host-event hub"): the one list of who gets the gateway's host-wide
// pushes. pushSide, pushModel and PushTrust publish here once; the hub
// sends each to every subscriber that registered for its topic. An ACP
// desk connection is one kind of subscriber (it registers at initialize,
// with the topics its initialize asked for, and unregisters when it
// closes); a later kind (a gat subscription) registers here too.

import "sync"

// hubTopic is one kind of host-wide push.
type hubTopic uint8

const (
	topicSessions hubTopic = 1 << iota // _dunacp/sessions (sidebar.go)
	topicModel                         // _dun/model (model.go)
	topicTrust                         // _dunacp/trust (trust.go)

	// topicsSide: what an initialize with _meta["dunacp/sessions"] asks for.
	topicsSide = topicSessions | topicModel | topicTrust
)

// hubSub is a subscriber. send must not block: conn.send appends to the
// connection's queue and returns, and drops a desk that falls
// connQueueBytes behind (server.go). The hub calls send under its lock,
// so one subscriber's send that blocked would hold every publish.
type hubSub interface{ send(msg) }

// hostHub: subscribers and the topics each asked for. The zero value is
// ready to use.
type hostHub struct {
	mu   sync.Mutex
	subs map[hubSub]hubTopic
}

// register sets c's topics; none unregisters it. Called again (a second
// initialize), it replaces what c asked before.
func (h *hostHub) register(c hubSub, topics hubTopic) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if topics == 0 {
		delete(h.subs, c)
		return
	}
	if h.subs == nil {
		h.subs = map[hubSub]hubTopic{}
	}
	h.subs[c] = topics
}

func (h *hostHub) unregister(c hubSub) { h.register(c, 0) }

// publish sends n to every subscriber of topic. Publishes are serialized:
// every subscriber gets them in the same order.
func (h *hostHub) publish(topic hubTopic, n msg) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c, t := range h.subs {
		if t&topic != 0 {
			c.send(n)
		}
	}
}

// count is how many subscribers have any of topics (tests).
func (h *hostHub) count(topics hubTopic) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, t := range h.subs {
		if t&topics != 0 {
			n++
		}
	}
	return n
}
