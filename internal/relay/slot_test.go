package relay

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/std/testwait"
)

// The slot (docs/relay.md "Either side shows the code"): wait, allocate
// for, the pump, and each refusal.

func newSlotID(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func pairDial(t *testing.T, srv *httptest.Server, h http.Header) *websocket.Conn {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial(wsURL(srv, "/relay/pair"), h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	_ = ws.SetReadDeadline(testwait.Deadline(t))
	return ws
}

// slotWait waits on id; it returns the relay's answer and the connection.
func slotWait(t *testing.T, srv *httptest.Server, id string, h http.Header) (map[string]any, *websocket.Conn) {
	t.Helper()
	ws := pairDial(t, srv, h)
	_ = ws.WriteJSON(map[string]string{"t": "wait", "slot": id})
	var m map[string]any
	if err := ws.ReadJSON(&m); err != nil {
		t.Fatal(err)
	}
	return m, ws
}

// slotOpen sends allocate for id, signed by member (nil: no proof).
func slotOpen(t *testing.T, srv *httptest.Server, id string, member ed25519.PrivateKey) (map[string]any, *websocket.Conn) {
	t.Helper()
	ws := pairDial(t, srv, nil)
	req := map[string]any{"t": "allocate", "for": id}
	if member != nil {
		_ = ws.WriteJSON(map[string]string{"t": "challenge"})
		var c struct {
			T     string
			Nonce []byte
		}
		if err := ws.ReadJSON(&c); err != nil || c.T != "challenge" {
			t.Fatalf("no challenge: %v", err)
		}
		req["auth"] = map[string][]byte{"key": pubOf(member), "sig": ed25519.Sign(member, PairAuthBytes(c.Nonce, pubOf(member)))}
	}
	_ = ws.WriteJSON(req)
	var m map[string]any
	if err := ws.ReadJSON(&m); err != nil {
		t.Fatal(err)
	}
	return m, ws
}

func readPeer(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	var m map[string]any
	if err := ws.ReadJSON(&m); err != nil || m["t"] != "peer" {
		t.Fatalf("want peer: %v %v", m, err)
	}
}

func TestSlotWaitOpenPump(t *testing.T) {
	r := newInviteRelay(t, newKey(t), t.TempDir())
	dev := newKey(t)
	if c, _ := r.redeem(r.invite(1, time.Time{}), newSys(), dev); c != 200 {
		t.Fatal("redeem")
	}
	resp, err := http.Get(r.srv.URL + "/relay/info")
	if err != nil {
		t.Fatal(err)
	}
	var info map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if info["pair_for"] != true {
		t.Fatalf("/relay/info: %v", info)
	}

	id := newSlotID(t)
	m, d2 := slotWait(t, r.srv, id, nil)
	if m["t"] != "waiting" || m["expires"] == nil {
		t.Fatalf("wait: %v", m)
	}
	if !strings.Contains(r.metrics(), "dun_relay_nameplates_open 1\n") {
		t.Fatal("a waiting slot is not an open code")
	}
	m, d1 := slotOpen(t, r.srv, id, dev)
	if m["t"] != "peer" {
		t.Fatalf("allocate for: %v", m)
	}
	readPeer(t, d2)
	_ = d1.WriteMessage(websocket.BinaryMessage, []byte("sealed join link"))
	if typ, b, err := d2.ReadMessage(); err != nil || typ != websocket.BinaryMessage || string(b) != "sealed join link" {
		t.Fatalf("to D2: %q %v", b, err)
	}
	_ = d2.WriteMessage(websocket.BinaryMessage, []byte("back"))
	if _, b, err := d1.ReadMessage(); err != nil || string(b) != "back" {
		t.Fatalf("to D1: %q %v", b, err)
	}
	// D1 closing ends the pump and closes D2.
	_ = d1.Close()
	if _, _, err := d2.ReadMessage(); err == nil {
		t.Fatal("D2 stayed open")
	}
	mt := r.metrics()
	for _, want := range []string{"dun_relay_nameplates_total 1\n", "dun_relay_nameplates_claimed_total 1\n"} {
		if !strings.Contains(mt, want) {
			t.Fatalf("metrics lack %q:\n%s", want, mt)
		}
	}
	// The slot is dead now: refused to its expiry, to a waiter and an opener.
	testwait.Until(t, "the slot dead", 0, func() bool { return slotState(r.s, id) == "dead" })
	if m, _ := slotWait(t, r.srv, id, nil); m["error"] != slotUsed {
		t.Fatalf("wait on a dead slot: %v", m)
	}
	if m, _ := slotOpen(t, r.srv, id, dev); m["error"] != slotExpired {
		t.Fatalf("open a dead slot: %v", m)
	}
}

// slotState is the slot's record: "", "waiting", "taken" or "dead".
func slotState(s *Server, id string) string {
	s.pairs.mu.Lock()
	defer s.pairs.mu.Unlock()
	sl := s.pairs.slots[id]
	switch {
	case sl == nil:
		return ""
	case sl.waiter == nil:
		return "dead"
	case sl.taken:
		return "taken"
	}
	return "waiting"
}

func TestSlotNoWaiter(t *testing.T) {
	srv := httptest.NewServer(New(t.Logf))
	defer srv.Close()
	if m, _ := slotOpen(t, srv, newSlotID(t), nil); m["error"] != slotExpired {
		t.Fatalf("no waiter: %v", m)
	}
	if m, _ := slotOpen(t, srv, "not-hex", nil); m["error"] != slotBadID {
		t.Fatalf("a malformed slot: %v", m)
	}
	if m, _ := slotWait(t, srv, strings.Repeat("A", 32), nil); m["error"] != slotBadID {
		t.Fatalf("an uppercase slot: %v", m)
	}
}

func TestSlotDeadWhenWaiterLeaves(t *testing.T) {
	rs := New(t.Logf)
	srv := httptest.NewServer(rs)
	defer srv.Close()
	id := newSlotID(t)
	if m, ws := slotWait(t, srv, id, nil); m["t"] != "waiting" {
		t.Fatalf("wait: %v", m)
	} else {
		_ = ws.Close()
	}
	testwait.Until(t, "the slot dead", 0, func() bool { return slotState(rs, id) == "dead" })
	if m, _ := slotOpen(t, srv, id, nil); m["error"] != slotExpired {
		t.Fatalf("open a dead slot: %v", m)
	}
	if m, _ := slotWait(t, srv, id, nil); m["error"] != slotUsed {
		t.Fatalf("wait again on a dead slot: %v", m)
	}
}

func TestSlotTaken(t *testing.T) {
	srv := httptest.NewServer(New(t.Logf))
	defer srv.Close()
	id := newSlotID(t)
	m, d2 := slotWait(t, srv, id, nil)
	if m["t"] != "waiting" {
		t.Fatalf("wait: %v", m)
	}
	// A second waiter on a live slot is refused.
	if m, _ := slotWait(t, srv, id, nil); m["error"] != slotUsed {
		t.Fatalf("a second waiter: %v", m)
	}
	if m, _ := slotOpen(t, srv, id, nil); m["t"] != "peer" {
		t.Fatalf("open: %v", m)
	}
	readPeer(t, d2)
	if m, _ := slotOpen(t, srv, id, nil); m["error"] != slotUsed {
		t.Fatalf("a second opener: %v", m)
	}
}

func TestSlotExpires(t *testing.T) {
	rs := New(t.Logf)
	rs.PlateTTL = time.Millisecond // the expiry under test
	srv := httptest.NewServer(rs)
	defer srv.Close()
	id := newSlotID(t)
	d2 := pairDial(t, srv, nil)
	_ = d2.WriteJSON(map[string]string{"t": "wait", "slot": id})
	// waiting, then expired; the expiry may also come first.
	for {
		var m map[string]any
		if err := d2.ReadJSON(&m); err != nil {
			t.Fatalf("want expired: %v", err)
		}
		if m["t"] == "expired" {
			break
		}
		if m["t"] != "waiting" {
			t.Fatalf("want waiting or expired: %v", m)
		}
	}
	testwait.Until(t, "the record gone", 0, func() bool { return slotState(rs, id) == "" })
}

func TestSlotNonMemberRefused(t *testing.T) {
	r := newInviteRelay(t, newKey(t), t.TempDir())
	id := newSlotID(t)
	if m, _ := slotWait(t, r.srv, id, nil); m["t"] != "waiting" {
		t.Fatalf("a wait needs no auth: %v", m)
	}
	if m, _ := slotOpen(t, r.srv, id, nil); m["reason"] != "not_admitted" {
		t.Fatalf("no proof: %v", m)
	}
	if m, _ := slotOpen(t, r.srv, id, newKey(t)); m["reason"] != "not_admitted" || !strings.Contains(m["error"].(string), "invite-only") {
		t.Fatalf("a non-member: %v", m)
	}
	if slotState(r.s, id) != "waiting" {
		t.Fatal("a refused opener took the slot")
	}
}

func TestSlotCaps(t *testing.T) {
	rs := New(t.Logf)
	rs.TrustProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	srv := httptest.NewServer(rs)
	defer srv.Close()
	// The test's peer is 127.0.0.1, a trusted proxy: X-Forwarded-For names
	// the address.
	from := func(a string) http.Header { return http.Header{"X-Forwarded-For": {a}} }
	for i := 0; i < maxSlotsPerAddr; i++ {
		if m, _ := slotWait(t, srv, newSlotID(t), from("203.0.113.7")); m["t"] != "waiting" {
			t.Fatalf("wait %d: %v", i, m)
		}
	}
	if m, _ := slotWait(t, srv, newSlotID(t), from("203.0.113.7")); !strings.Contains(m["error"].(string), "too many codes shown") {
		t.Fatalf("past the address's share: %v", m)
	}
	if m, _ := slotWait(t, srv, newSlotID(t), from("203.0.113.8")); m["t"] != "waiting" {
		t.Fatalf("another address: %v", m)
	}
	// One IPv6 /48: 8 per /64, 64 across its /64s.
	for i := 0; i < maxSlotsPerNet; i++ {
		a := fmt.Sprintf("2001:db8:1:%x::1", i/maxSlotsPerAddr)
		if m, _ := slotWait(t, srv, newSlotID(t), from(a)); m["t"] != "waiting" {
			t.Fatalf("v6 wait %d: %v", i, m)
		}
	}
	if m, _ := slotWait(t, srv, newSlotID(t), from("2001:db8:1:ff::1")); !strings.Contains(m["error"].(string), "network has too many codes") {
		t.Fatalf("past the /48's share: %v", m)
	}
	if m, _ := slotWait(t, srv, newSlotID(t), from("2001:db8:2::1")); m["t"] != "waiting" {
		t.Fatalf("another /48: %v", m)
	}
	// The relay's cap counts live slots: fill it to the cap.
	rs.pairs.mu.Lock()
	for live := 0; live < maxSlots; live++ {
		id := newSlotID(t)
		rs.pairs.slots[id] = &slot{id: id, addr: id, waiter: &pairEnd{}}
	}
	rs.pairs.mu.Unlock()
	if m, _ := slotWait(t, srv, newSlotID(t), from("203.0.113.9")); !strings.Contains(m["error"].(string), "relay has too many codes") {
		t.Fatalf("past the relay's cap: %v", m)
	}
}

// Dead slots count against their own address, never the relay's cap: one
// address cycling wait and close blocks only itself.
func TestSlotDeadCountsOnlyItsAddress(t *testing.T) {
	rs := New(t.Logf)
	rs.TrustProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	srv := httptest.NewServer(rs)
	defer srv.Close()
	from := func(a string) http.Header { return http.Header{"X-Forwarded-For": {a}} }
	for i := 0; i < 3*maxSlotsPerAddr; i++ {
		id := newSlotID(t)
		m, ws := slotWait(t, srv, id, from("198.51.100.66"))
		_ = ws.Close()
		if m["t"] != "waiting" {
			if i < maxSlotsPerAddr || !strings.Contains(m["error"].(string), "address has too many") {
				t.Fatalf("cycle %d: %v", i, m)
			}
			continue
		}
		testwait.Until(t, "the slot dead", 0, func() bool { return slotState(rs, id) == "dead" })
	}
	// The relay full of dead slots from other addresses still takes a wait.
	rs.pairs.mu.Lock()
	for len(rs.pairs.slots) < 2*maxSlots {
		id := newSlotID(t)
		rs.pairs.slots[id] = &slot{id: id, addr: id}
	}
	rs.pairs.mu.Unlock()
	if m, _ := slotWait(t, srv, newSlotID(t), from("198.51.100.67")); m["t"] != "waiting" {
		t.Fatalf("another address, the relay full of dead slots: %v", m)
	}
}

func TestPairAddr(t *testing.T) {
	rs := New(nil)
	for _, c := range []struct {
		trust             []string
		remote, xff       string
		wantAddr, wantNet string
	}{
		{nil, "198.51.100.1:5", "", "198.51.100.1", ""},
		{nil, "127.0.0.1:5", "203.0.113.1", "127.0.0.1", ""}, // no proxy trusted: the header is not read
		{[]string{"127.0.0.1"}, "127.0.0.1:5", "203.0.113.1", "203.0.113.1", ""},
		{[]string{"127.0.0.1"}, "10.0.0.2:5", "203.0.113.1", "10.0.0.2", ""},              // a private peer not trusted
		{[]string{"10.0.0.0/8"}, "10.0.0.2:5", "1.1.1.1, 203.0.113.1", "203.0.113.1", ""}, // the proxy's entry is the last
		{[]string{"127.0.0.1"}, "127.0.0.1:5", "not-an-ip", "127.0.0.1", ""},              // unparsable: the peer
		{nil, "[2001:db8:1:2:3:4:5:6]:5", "", "2001:db8:1:2::/64", "2001:db8:1::/48"},
		{nil, "[::ffff:198.51.100.1]:5", "", "198.51.100.1", ""},
	} {
		rs.TrustProxies = nil
		for _, v := range c.trust {
			p, err := ParseTrustProxy(v)
			if err != nil {
				t.Fatal(err)
			}
			rs.TrustProxies = append(rs.TrustProxies, p)
		}
		r := httptest.NewRequest("GET", "/relay/pair", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := rs.pairAddr(r); got.addr != c.wantAddr || got.net != c.wantNet {
			t.Errorf("%v %s %q: %+v, want %q %q", c.trust, c.remote, c.xff, got, c.wantAddr, c.wantNet)
		}
	}
	if _, err := ParseTrustProxy("proxy.example"); err == nil {
		t.Error("a name parsed as a proxy address")
	}
}
