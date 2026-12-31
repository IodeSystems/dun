package acpgw

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/iodesystems/std/testwait"
)

// recSub records what the hub sent it.
type recSub struct {
	mu  sync.Mutex
	got []string // methods, in order
}

func (r *recSub) send(m msg) {
	var g struct{ Method string }
	_ = json.Unmarshal(m.bytes(), &g)
	r.mu.Lock()
	r.got = append(r.got, g.Method)
	r.mu.Unlock()
}

func (r *recSub) methods() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.got...)
}

func eqStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Each subscriber gets the topics it registered for, in publish order; a
// second register replaces the first; none, or unregister, ends it.
func TestHubRegisterAndFilter(t *testing.T) {
	t.Parallel()
	var h hostHub
	all, model, none := &recSub{}, &recSub{}, &recSub{}
	h.register(all, topicsSide)
	h.register(model, topicModel)
	h.register(none, 0)
	h.publish(topicSessions, notification(noteSessions, nil))
	h.publish(topicModel, notification(noteModel, nil))
	h.publish(topicTrust, notification(noteTrust, nil))
	if g := all.methods(); !eqStrings(g, []string{noteSessions, noteModel, noteTrust}) {
		t.Errorf("all: %v", g)
	}
	if g := model.methods(); !eqStrings(g, []string{noteModel}) {
		t.Errorf("model only: %v", g)
	}
	if g := none.methods(); len(g) != 0 {
		t.Errorf("registered for none: %v", g)
	}
	if n := h.count(topicsSide); n != 2 {
		t.Errorf("count: %d", n)
	}

	h.register(all, topicTrust) // a second initialize
	h.unregister(model)
	h.publish(topicModel, notification(noteModel, nil))
	h.publish(topicTrust, notification(noteTrust, nil))
	if g := all.methods(); !eqStrings(g, []string{noteSessions, noteModel, noteTrust, noteTrust}) {
		t.Errorf("all, re-registered for trust: %v", g)
	}
	if g := model.methods(); len(g) != 1 {
		t.Errorf("unregistered, still sent: %v", g)
	}
	if n := h.count(topicsSide); n != 1 {
		t.Errorf("count after unregister: %d", n)
	}
}

// A desk that stops reading does not hold the others: conn.send queues
// and returns, and a desk past connQueueBytes is dropped (shut) while the
// others keep getting every publish.
func TestHubBlockedSubscriber(t *testing.T) {
	old := connQueueBytes
	connQueueBytes = 4 << 10
	t.Cleanup(func() { connQueueBytes = old })
	stalled, _ := connPair(t) // no write loop: nothing leaves its queue
	other := &recSub{}
	var h hostHub
	h.register(stalled, topicsSide)
	h.register(other, topicsSide)
	big := notification(noteModel, map[string]string{"pad": string(make([]byte, 1<<10))})
	const n = 64 // 64 KiB: far past the stalled desk's 4 KiB
	for range n {
		h.publish(topicModel, big)
	}
	select {
	case <-stalled.done:
	default:
		t.Error("the stalled desk was not dropped")
	}
	if g := other.methods(); len(g) != n {
		t.Errorf("the other desk got %d of %d", len(g), n)
	}
}

// Through the gateway: a desk whose initialize asks for the pushes is
// registered, gets PushTrust's note, and is unregistered when it closes;
// a desk that did not ask is never registered and gets none.
func TestHubACPDesks(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	other := dial(t, hs)
	other.init()
	d := dial(t, hs)
	g, _ := d.until("initialize answer", isResponse(d.request("initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": map[string]any{"_meta": map[string]any{capSessions: true}}})))
	if g.Error != nil {
		t.Fatalf("initialize: %s", g.Error)
	}
	if n := s.pushes.count(topicsSide); n != 1 {
		t.Fatalf("registered: %d, want 1", n)
	}
	s.PushTrust(map[string]string{"kind": "test"})
	g, _ = d.until(noteTrust, isMethod(noteTrust))
	var p struct {
		Host  string            `json:"host"`
		Event map[string]string `json:"event"`
	}
	if err := json.Unmarshal(g.Params, &p); err != nil || p.Host != s.Name || p.Event["kind"] != "test" {
		t.Errorf("trust note: %s", g.Params)
	}
	_, seen := other.until("its session", isResponse(other.request("session/new", map[string]any{"cwd": "/tmp", "mcpServers": []any{}})))
	for _, g := range seen {
		if g.Method == noteTrust {
			t.Fatalf("a desk that did not ask got %s", noteTrust)
		}
	}
	_ = d.ws.Close()
	testwait.Until(t, "the closed desk unregistered", 0, func() bool { return s.pushes.count(topicsSide) == 0 })
}
