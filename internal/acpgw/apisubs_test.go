package acpgw

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/agentkit/trust/keypart"
	"github.com/iodesystems/std/testwait"
)

// subConn is a graphql-transport-ws client, as the desk's (desk/src/gql/ws.ts).
type subConn struct {
	t  *testing.T
	ws *websocket.Conn
	n  int
}

type wsFrame struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// dialSub opens path's graphql-transport-ws socket with h (the desk's
// token when nil) and is acknowledged.
func dialSub(t *testing.T, hs *httptest.Server, path string, h http.Header) *subConn {
	t.Helper()
	if h == nil {
		h = http.Header{"Authorization": {"Bearer tok"}}
	}
	d := websocket.Dialer{Subprotocols: []string{"graphql-transport-ws"}}
	ws, resp, err := d.Dial("ws"+strings.TrimPrefix(hs.URL, "http")+path, h)
	if err != nil {
		t.Fatalf("dial %s: %v %+v", path, err, resp)
	}
	t.Cleanup(func() { ws.Close() })
	c := &subConn{t: t, ws: ws}
	c.write(wsFrame{Type: "connection_init", Payload: json.RawMessage(`{}`)})
	if f := c.read(); f.Type != "connection_ack" {
		t.Fatalf("not acknowledged: %+v", f)
	}
	return c
}

func (c *subConn) write(f wsFrame) {
	c.t.Helper()
	if err := c.ws.WriteJSON(f); err != nil {
		c.t.Fatal(err)
	}
}

func (c *subConn) read() wsFrame {
	c.t.Helper()
	_ = c.ws.SetReadDeadline(testwait.Deadline(c.t))
	var f wsFrame
	if err := c.ws.ReadJSON(&f); err != nil {
		c.t.Fatalf("read: %v", err)
	}
	return f
}

// subscribe sends a subscription; its id.
func (c *subConn) subscribe(query string, vars map[string]any) string {
	c.t.Helper()
	c.n++
	id := itoa(uint64(c.n))
	p, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	c.write(wsFrame{ID: id, Type: "subscribe", Payload: p})
	return id
}

// next reads id's next frame's field (the subscription's one field), or
// fails on its error or complete.
func (c *subConn) next(id, field string, v any) {
	c.t.Helper()
	for {
		f := c.read()
		if f.ID != id {
			continue
		}
		if f.Type != "next" {
			c.t.Fatalf("%s: %s %s", id, f.Type, f.Payload)
		}
		var r struct {
			Data   map[string]json.RawMessage `json:"data"`
			Errors []any                      `json:"errors"`
		}
		if err := json.Unmarshal(f.Payload, &r); err != nil || len(r.Errors) > 0 {
			c.t.Fatalf("%s: %s", id, f.Payload)
		}
		if err := json.Unmarshal(r.Data[field], v); err != nil {
			c.t.Fatalf("%s: %s: %v", id, f.Payload, err)
		}
		return
	}
}

// The desk's documents' fields (desk/src/model/live.graphql).
const (
	deltasDoc = `subscription ($since: Long, $epoch: String) { dun_v1_modelDeltas(since: $since, epoch: $epoch) {
  host schema epoch seq snapshot sidebar reset
  records { id source }
  deltas { seq gone put { id host source } }
  setup { up problem }
} }`
	trustDoc = `subscription { dun_v1_trustEvents { host snapshot event { kind at ceremony sub name keyId request detail } } }`
)

// subPush is a modelDeltas message: the push's JSON, a Long as a string.
type subPush struct {
	Host     string `json:"host"`
	Epoch    string `json:"epoch"`
	Seq      string `json:"seq"`
	Snapshot *bool  `json:"snapshot"`
	Reset    *bool  `json:"reset"`
	Records  []struct {
		ID, Source string
	} `json:"records"`
	Deltas []struct {
		Seq string `json:"seq"`
		Put *struct {
			ID, Host, Source string
		} `json:"put"`
	} `json:"deltas"`
}

func (p subPush) puts(id string) bool {
	for _, d := range p.Deltas {
		if d.Put != nil && d.Put.ID == id {
			return true
		}
	}
	return false
}

// modelDeltas: first what model(since, epoch) answers, then each change
// as the _dun/model push carries it, with dund's epoch and seq; a dund
// restart (a new epoch) is a reset. An ACP desk that asked for the pushes
// gets them as before: an old desk on this gateway is unchanged.
func TestModelDeltas(t *testing.T) {
	oldPut := modelPutDelay
	modelPutDelay = 10 * time.Millisecond
	t.Cleanup(func() { modelPutDelay = oldPut })
	dir, err := os.MkdirTemp("", "dund")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "dund.sock")
	stop := realDund(t, sock)
	s, hs := tasksServer(t, 1)
	s.Home = t.TempDir()
	s.msg.dund = func() string { return sock }
	d := dial(t, hs) // an old desk: it asks for the pushes
	if g, _ := d.until("initialize answer", isResponse(d.request("initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": map[string]any{"_meta": map[string]any{capSessions: true}}}))); g.Error != nil {
		t.Fatalf("initialize: %s", g.Error)
	}
	s.startModel()
	testwait.Until(t, "the follower", 0, func() bool { s.model.mu.Lock(); defer s.model.mu.Unlock(); return s.model.epoch != "" })

	code, _, body := get(t, hs, "/model", nil)
	var snap ModelAnswer
	if code != 200 || json.Unmarshal([]byte(body), &snap) != nil {
		t.Fatalf("/model: %d %s", code, body)
	}
	c := dialSub(t, hs, "/api/graphql", nil)
	id := c.subscribe(deltasDoc, map[string]any{"since": snap.Seq, "epoch": snap.Epoch})
	var first subPush
	c.next(id, "dun_v1_modelDeltas", &first)
	if first.Epoch != snap.Epoch || first.Seq == "" || first.Snapshot != nil && *first.Snapshot {
		t.Fatalf("the first message is not model(since, epoch)'s deltas: %+v (snapshot at %d)", first, snap.Seq)
	}
	fresh := dialSub(t, hs, "/api/graphql", nil)
	fid := fresh.subscribe(deltasDoc, nil)
	var whole subPush
	fresh.next(fid, "dun_v1_modelDeltas", &whole)
	if whole.Snapshot == nil || !*whole.Snapshot || whole.Epoch != snap.Epoch {
		t.Fatalf("modelDeltas with no seq starts with a snapshot: %+v", whole)
	}

	caller := "fake:" + d.newSessionIn(t.TempDir())
	if _, err := createJSON(context.Background(), s.tasks, caller, `{"title":"Tidy the notes"}`); err != nil {
		t.Fatal(err)
	}
	s.modelMark()
	var p subPush
	for !p.puts("owner-1") {
		c.next(id, "dun_v1_modelDeltas", &p)
	}
	if p.Host != s.Name || p.Epoch != snap.Epoch {
		t.Fatalf("the change: %+v", p)
	}
	acp := modelNote(t, d, func(a modelPush) bool { return putsChat(a, "owner-1", "") })
	if acp.Epoch != p.Epoch {
		t.Fatalf("the ACP push and the stream disagree: %+v %+v", acp, p)
	}

	stop()
	realDund(t, sock)
	var r subPush
	for r.Reset == nil || !*r.Reset {
		c.next(id, "dun_v1_modelDeltas", &r)
	}
	if r.Epoch == snap.Epoch {
		t.Fatalf("a restarted dund's reset keeps the epoch: %+v", r)
	}
	modelNote(t, d, func(a modelPush) bool { return a.Reset })

	// Completed, the stream leaves the hub; the ACP desk stays.
	c.write(wsFrame{ID: id, Type: "complete"})
	fresh.ws.Close()
	testwait.Until(t, "the streams to leave the hub", 0, func() bool { return s.pushes.count(topicModel) == 1 })
}

// after: deltas past the seq sent; a gap or another epoch is not.
func TestModelDeltasAfter(t *testing.T) {
	t.Parallel()
	push := func(epoch string, seqs ...uint64) modelPush {
		var a modelPush
		a.Epoch = epoch
		for _, q := range seqs {
			a.Deltas = append(a.Deltas, modelDelta{Seq: q})
			a.Seq = q
		}
		return a
	}
	for _, c := range []struct {
		name  string
		a     modelPush
		ok    bool
		first uint64
		n     int
	}{
		{"follows", push("e", 6, 7), true, 6, 2},
		{"overlaps", push("e", 4, 5, 6), true, 6, 1},
		{"sent already", push("e", 4, 5), true, 0, 0},
		{"a gap", push("e", 7, 8), false, 0, 0},
		{"another epoch", push("f", 1), false, 0, 0},
	} {
		got, ok := after(c.a, "e", 5)
		if ok != c.ok || ok && len(got.Deltas) != c.n || c.n > 0 && got.Deltas[0].Seq != c.first {
			t.Errorf("%s: %v %+v", c.name, ok, got.Deltas)
		}
	}
}

type subTrust struct {
	Host     string          `json:"host"`
	Snapshot json.RawMessage `json:"snapshot"`
	Event    *struct {
		Kind, Ceremony, KeyID, Request string
	} `json:"event"`
}

// trustEvents: GET /host/trust's answer first, then each event as
// _dunacp/trust carries it; a new subscription gets the state again.
// Through the relay too: /h/<another host>/api/graphql over WebSocket.
func TestTrustEvents(t *testing.T) {
	t.Parallel()
	desk, deskHS, remote, remoteHS, logs := twoHosts(t)
	for _, at := range []struct {
		name string
		s    *Server
		hs   *httptest.Server
		path string
	}{
		{"here", remote, remoteHS, "/api/graphql"},
		{"relayed", remote, deskHS, "/h/remote/api/graphql"},
		{"this host by name", desk, deskHS, "/h/desk/api/graphql"},
	} {
		h := http.Header{"Authorization": {"Bearer " + map[bool]string{true: remoteTok, false: "tok"}[at.hs == remoteHS]}}
		c := dialSub(t, at.hs, at.path, h)
		id := c.subscribe(trustDoc, nil)
		var first subTrust
		c.next(id, "dun_v1_trustEvents", &first)
		_, _, want := get(t, at.hs, strings.TrimSuffix(at.path, "api/graphql")+"host/trust", h)
		if first.Event != nil || !jsonEqual(t, first.Snapshot, want) || first.Host != at.s.Name {
			t.Fatalf("%s: the first message is not GET /host/trust's answer:\n got %s\nwant %s", at.name, first.Snapshot, want)
		}
		testwait.Until(t, "the stream in the hub", 0, func() bool { return at.s.pushes.count(topicTrust) == 1 })
		at.s.PushTrust(keypart.Event{Kind: "approved", At: time.Unix(1, 0).UTC(), Ceremony: "c1", KeyID: "k", Request: "r1"})
		var ev subTrust
		c.next(id, "dun_v1_trustEvents", &ev)
		if !isNull(ev.Snapshot) || ev.Event == nil || ev.Event.Kind != "approved" || ev.Event.Ceremony != "c1" || ev.Event.KeyID != "k" || ev.Event.Request != "r1" {
			t.Fatalf("%s: the event: %s %+v", at.name, ev.Snapshot, ev.Event)
		}
		again := c.subscribe(trustDoc, nil)
		var second subTrust
		c.next(again, "dun_v1_trustEvents", &second)
		if isNull(second.Snapshot) {
			t.Fatalf("%s: a second subscription does not start with the state: %+v", at.name, second)
		}
		c.ws.Close()
		testwait.Until(t, "the streams to leave the hub", 0, func() bool { return at.s.pushes.count(topicTrust) == 0 })
	}
	noToken(t, "the log", logs.String())
}

func isNull(b json.RawMessage) bool { return len(b) == 0 || string(b) == "null" }

func jsonEqual(t *testing.T, a json.RawMessage, b string) bool {
	t.Helper()
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	xb, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)
	return string(xb) == string(yb)
}

// The socket is behind s.gate: no token is refused, an origin s.gate does
// not allow is refused, one it allows is served (gat's own check is off:
// WSSkipOriginCheck).
func TestSubscriptionsGated(t *testing.T) {
	t.Parallel()
	s, hs := gateway(t, "box", "tok", nil)
	s.Origins = []string{"https://desk.example"}
	d := websocket.Dialer{Subprotocols: []string{"graphql-transport-ws"}}
	u := "ws" + strings.TrimPrefix(hs.URL, "http") + "/api/graphql"
	for _, c := range []struct {
		h    http.Header
		code int
	}{
		{http.Header{}, http.StatusUnauthorized},
		{http.Header{"Authorization": {"Bearer tok"}, "Origin": {"https://elsewhere.example"}}, http.StatusForbidden},
	} {
		ws, resp, err := d.Dial(u, c.h)
		if err == nil {
			ws.Close()
		}
		if resp == nil || resp.StatusCode != c.code {
			t.Fatalf("%v: %v %+v", c.h, err, resp)
		}
	}
	c := dialSub(t, hs, "/api/graphql", http.Header{"Authorization": {"Bearer tok"}, "Origin": {"https://desk.example"}})
	id := c.subscribe(trustDoc, nil)
	var first subTrust
	c.next(id, "dun_v1_trustEvents", &first)
	if isNull(first.Snapshot) {
		t.Fatalf("an allowed origin: %+v", first)
	}
}

// A stream that falls streamQueueBytes behind is cut: lost closes, and
// later sends do nothing; follow returns and unregisters it.
func TestHubStreamCut(t *testing.T) {
	old := streamQueueBytes
	streamQueueBytes = 64
	t.Cleanup(func() { streamQueueBytes = old })
	h := newHubStream()
	n := notification(noteTrust, map[string]any{"host": "x", "event": strings.Repeat("e", 40)})
	h.send(n)
	select {
	case <-h.lost:
		t.Fatal("cut at one note")
	default:
	}
	h.send(n)
	<-h.lost
	h.send(n)
	if q := h.take(); len(q) != 0 {
		t.Fatalf("a cut stream queues: %d", len(q))
	}

	s := NewServer(Config{}, "tok", t.Logf)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.follow(context.Background(), topicTrust, func() bool { return true }, func(json.RawMessage) bool { return true })
	}()
	testwait.Until(t, "the stream in the hub", 0, func() bool { return s.pushes.count(topicTrust) == 1 })
	big := notification(noteTrust, map[string]any{"host": "x", "event": strings.Repeat("e", 200)})
	s.pushes.publish(topicTrust, big)
	<-done
	if s.pushes.count(topicTrust) != 0 {
		t.Fatal("a cut stream stays in the hub")
	}
}
