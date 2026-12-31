package relay

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Pairing by a short code (docs/relay.md "Pairing"): the side that shows
// the code allocates a nameplate (the code's number); the side that types
// it claims that nameplate, which is then gone (single use). The relay
// joins the two and forwards their binary messages: a CPace exchange and
// messages under its key, which the relay cannot read or change without
// failing it. A nameplate not claimed within Server.PlateTTL is dropped.
//
//	→ {"t":"allocate"}          ← {"t":"nameplate","n":7,"expires":<unix ms>}
//	→ {"t":"claim","n":7}       ← {"t":"peer"} (both sides), or {"t":"error",…}
//	then binary messages either way; either side closing closes the other.
//
// On an invite-only relay only a member of an admitted system opens a
// code: it first asks for a nonce and signs it (PairAuthBytes):
//
//	→ {"t":"challenge"}         ← {"t":"challenge","nonce":<base64>}
//	→ {"t":"allocate","auth":{"key":<base64>,"sig":<base64>}}
//
// A claim needs nothing: the code's issuer is a member, and the claimer
// is who it is adding. A client that sends allocate or claim first (an
// older one) works on an open relay as before.
//
// A slot (docs/relay.md "Either side shows the code") is a nameplate named
// by the joining side: hex(SHA-256("dun-pair-slot-v1\n" ‖ S)[:16]) for its
// secret S. The joining side waits on it; a member opens it with the
// signed allocate plus for:
//
//	→ {"t":"wait","slot":<hex>}                  ← {"t":"waiting","expires":<unix ms>}
//	→ {"t":"allocate","for":<hex>,"auth":{…}}    ← {"t":"peer"} (both sides), or {"t":"error",…}
//	then the same pump as a claimed nameplate.

const (
	// defaultPlateTTL is how long a code waits for its other side
	// (Server.PlateTTL).
	defaultPlateTTL = 5 * time.Minute
	// pairLife bounds a joined pairing (a person typing an authenticator
	// code included).
	pairLife = 10 * time.Minute
	// maxPlates bounds the nameplates open at once.
	maxPlates = 1000
	// maxPlatesPerSystem is one admitted system's share of them.
	maxPlatesPerSystem = 16
	// maxPairFrames and maxPairFrame bound what one side sends.
	maxPairFrames = 64
	maxPairFrame  = 64 << 10
	// maxSlots bounds the live slots (with a waiter) on the relay, beside
	// maxPlates. A dead slot counts against its address only.
	maxSlots = 1000
	// maxSlotsPerAddr bounds one address's slot records, dead ones
	// included (pairAddr: an IPv4 address or an IPv6 /64).
	maxSlotsPerAddr = 8
	// maxSlotsPerNet bounds one IPv6 /48's slot records, dead ones
	// included.
	maxSlotsPerNet = 64
)

// The words a slot is refused with (docs/relay.md "The slot").
const (
	slotExpired = "this code expired: show a new one on the other device"
	slotUsed    = "this code was used: show a new one on the other device"
	slotBadID   = "a slot is 32 lowercase hex digits"
)

type pairEnd struct {
	ws   *websocket.Conn
	wmu  sync.Mutex
	mu   sync.Mutex
	peer *pairEnd
	done chan struct{}
	once sync.Once
}

func (e *pairEnd) shut() {
	e.once.Do(func() {
		close(e.done)
		_ = e.ws.Close()
	})
}

func (e *pairEnd) writeJSON(v any) error {
	e.wmu.Lock()
	defer e.wmu.Unlock()
	_ = e.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return e.ws.WriteJSON(v)
}

func (e *pairEnd) writeBinary(b []byte) error {
	e.wmu.Lock()
	defer e.wmu.Unlock()
	_ = e.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return e.ws.WriteMessage(websocket.BinaryMessage, b)
}

// pump forwards e's binary messages to its peer until either closes.
func (e *pairEnd) pump() {
	defer func() {
		e.shut()
		e.mu.Lock()
		p := e.peer
		e.mu.Unlock()
		if p != nil {
			p.shut()
		}
	}()
	for n := 0; ; n++ {
		typ, b, err := e.ws.ReadMessage()
		if err != nil {
			return
		}
		e.mu.Lock()
		p := e.peer
		e.mu.Unlock()
		if typ != websocket.BinaryMessage || p == nil || n >= maxPairFrames {
			return
		}
		if p.writeBinary(b) != nil {
			return
		}
	}
}

type plate struct {
	n      int
	owner  string // whose share it counts against ("": none)
	issuer *pairEnd
	timer  *time.Timer
}

// slot is one slot record, from its wait to its expiry. waiter is nil
// once its waiter left or its pump ended: the slot is dead, and its id is
// refused until the expiry deletes the record.
type slot struct {
	id     string
	addr   string   // the waiter's address (pairAddr): its share
	net    string   // its IPv6 /48 ("": IPv4)
	owner  string   // the opener's system ("": none, or not opened)
	waiter *pairEnd // nil: dead
	taken  bool     // a member opened it
	timer  *time.Timer
}

type plates struct {
	mu    sync.Mutex
	open  map[int]*plate
	slots map[string]*slot
}

// plateTTL is how long a code waits for its other side.
func (s *Server) plateTTL() time.Duration {
	if s.PlateTTL > 0 {
		return s.PlateTTL
	}
	return defaultPlateTTL
}

func newPlates() *plates { return &plates{open: map[int]*plate{}, slots: map[string]*slot{}} }

// systemOpenLocked counts owner's open codes: its nameplates not yet
// claimed and its slots opened and still pumping.
func (ps *plates) systemOpenLocked(owner string) int {
	mine := 0
	for _, p := range ps.open {
		if p.owner == owner {
			mine++
		}
	}
	for _, sl := range ps.slots {
		if sl.owner == owner && sl.waiter != nil {
			mine++
		}
	}
	return mine
}

// waiting counts the codes waiting for their other side: nameplates not
// claimed and slots with a waiter not yet opened.
func (ps *plates) waiting() int {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	n := len(ps.open)
	for _, sl := range ps.slots {
		if sl.waiter != nil && !sl.taken {
			n++
		}
	}
	return n
}

// validSlot: 16 bytes in lowercase hex, as the doc names a slot.
func validSlot(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// wait makes the record for slot id with waiter as its one waiter, until
// ttl. An id with a record (live or dead) is refused: one waiter per slot.
func (ps *plates) wait(id string, from slotAddr, waiter *pairEnd, ttl time.Duration, expired func()) string {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.slots[id] != nil {
		return slotUsed
	}
	live, mine, ours := 0, 0, 0
	for _, sl := range ps.slots {
		if sl.waiter != nil {
			live++
		}
		if sl.addr == from.addr {
			mine++
		}
		if from.net != "" && sl.net == from.net {
			ours++
		}
	}
	switch {
	case mine >= maxSlotsPerAddr:
		return "this address has too many codes shown; close one first"
	case ours >= maxSlotsPerNet:
		return "this network has too many codes shown; close one first"
	case live >= maxSlots:
		return "the relay has too many codes open; try again soon"
	}
	sl := &slot{id: id, addr: from.addr, net: from.net, waiter: waiter}
	sl.timer = time.AfterFunc(ttl, func() {
		ps.mu.Lock()
		if ps.slots[id] != sl {
			ps.mu.Unlock()
			return
		}
		delete(ps.slots, id)
		w, unopened := sl.waiter, !sl.taken
		sl.waiter, sl.owner = nil, ""
		ps.mu.Unlock()
		if w != nil {
			if unopened {
				_ = w.writeJSON(map[string]string{"t": "expired"})
				expired()
			}
			w.shut()
		}
	})
	ps.slots[id] = sl
	return ""
}

// openSlot takes slot id for owner's opener: it must have a live waiter
// and not be taken. It returns the waiter.
func (ps *plates) openSlot(id, owner string) (*pairEnd, string) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	sl := ps.slots[id]
	switch {
	case sl == nil || sl.waiter == nil:
		return nil, slotExpired
	case sl.taken:
		return nil, slotUsed
	}
	if owner != "" && ps.systemOpenLocked(owner) >= maxPlatesPerSystem {
		return nil, "this system has too many codes open; finish or cancel one first"
	}
	sl.taken, sl.owner = true, owner
	return sl.waiter, ""
}

// endSlot marks slot id dead if waiter is still its waiter (it left, or
// its pump ended). The record stays until its expiry.
func (ps *plates) endSlot(id string, waiter *pairEnd) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if sl := ps.slots[id]; sl != nil && sl.waiter == waiter {
		sl.waiter, sl.owner = nil, ""
	}
}

// allocate takes the lowest free nameplate for issuer.
func (ps *plates) allocate(issuer *pairEnd, owner string, ttl time.Duration, logf func(string, ...any)) (int, string) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if len(ps.open) >= maxPlates {
		return 0, "the relay has too many codes open; try again soon"
	}
	if owner != "" && ps.systemOpenLocked(owner) >= maxPlatesPerSystem {
		return 0, "this system has too many codes open; finish or cancel one first"
	}
	n := 1
	for ps.open[n] != nil {
		n++
	}
	p := &plate{n: n, owner: owner, issuer: issuer}
	p.timer = time.AfterFunc(ttl, func() {
		ps.mu.Lock()
		mine := ps.open[n] == p
		if mine {
			delete(ps.open, n)
		}
		ps.mu.Unlock()
		if mine {
			_ = issuer.writeJSON(map[string]string{"t": "expired"})
			issuer.shut()
			logf("relay: nameplate %d expired", n)
		}
	})
	ps.open[n] = p
	return n, ""
}

// take removes nameplate n, returning its issuer: a code is used once.
func (ps *plates) take(n int) *pairEnd {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	p := ps.open[n]
	if p == nil {
		return nil
	}
	delete(ps.open, n)
	p.timer.Stop()
	return p.issuer
}

// drop removes n if issuer still holds it (the issuer went away).
func (ps *plates) drop(n int, issuer *pairEnd) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if p := ps.open[n]; p != nil && p.issuer == issuer {
		p.timer.Stop()
		delete(ps.open, n)
	}
}

type pairReq struct {
	T    string    `json:"t"`
	N    int       `json:"n"`
	Slot string    `json:"slot,omitempty"` // wait
	For  string    `json:"for,omitempty"`  // allocate for a slot
	Auth *pairAuth `json:"auth,omitempty"`
}

// slotAddr is whom a wait counts against: addr is an IPv4 address or an
// IPv6 /64, net an IPv6 /48 ("" for IPv4).
type slotAddr struct{ addr, net string }

// pairAddr is the address a wait counts against: the peer's IP, or, from
// a peer in TrustProxies, the last X-Forwarded-For entry, which that
// proxy wrote. An entry that does not parse counts as the peer.
func (s *Server) pairAddr(r *http.Request) slotAddr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return slotAddr{addr: host}
	}
	peer = peer.Unmap()
	ip := peer
	if s.trusted(peer) {
		if v := r.Header.Values("X-Forwarded-For"); len(v) > 0 {
			parts := strings.Split(v[len(v)-1], ",")
			if a, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1])); err == nil {
				ip = a.Unmap()
			}
		}
	}
	if !ip.Is6() {
		return slotAddr{addr: ip.String()}
	}
	p64, _ := ip.Prefix(64)
	p48, _ := ip.Prefix(48)
	return slotAddr{addr: p64.String(), net: p48.String()}
}

// trusted reports whether peer is a proxy in TrustProxies.
func (s *Server) trusted(peer netip.Addr) bool {
	for _, p := range s.TrustProxies {
		if p.Contains(peer) {
			return true
		}
	}
	return false
}

// ParseTrustProxy reads --trust-proxy: an address (a /32 or /128) or a
// CIDR.
func ParseTrustProxy(v string) (netip.Prefix, error) {
	if p, err := netip.ParsePrefix(v); err == nil {
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(v)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("not an address or CIDR: %q", v)
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

func (s *Server) servePair(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.upgrade(w, r)
	if !ok {
		return
	}
	ws.SetReadLimit(int64(maxPairFrame))
	e := &pairEnd{ws: ws, done: make(chan struct{})}
	life := time.AfterFunc(s.plateTTL()+pairLife, e.shut)
	defer life.Stop()
	_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	var req pairReq
	if err := ws.ReadJSON(&req); err != nil {
		e.shut()
		return
	}
	var nonce []byte
	if req.T == "challenge" {
		nonce = make([]byte, 32)
		if _, err := rand.Read(nonce); err != nil || e.writeJSON(map[string]string{"t": "challenge", "nonce": base64.StdEncoding.EncodeToString(nonce)}) != nil {
			e.shut()
			return
		}
		if err := ws.ReadJSON(&req); err != nil {
			e.shut()
			return
		}
	}
	// A code waits up to the plate TTL for its other side, and a proxy in front
	// (hz: 50 s) cuts a WebSocket idle longer than its client timeout: ping
	// it as the host and device links are pinged.
	keepAlive(ws, &e.wmu, e.done, s.pingInterval())
	switch req.T {
	case "wait":
		s.serveWait(e, req.Slot, s.pairAddr(r))
	case "allocate":
		owner, err := s.pairOwner(nonce, req.Auth)
		if err != nil {
			if err.Error() == NotAdmitted {
				s.m.count("dun_relay_not_admitted_total", "at", "pair")
			}
			_ = e.writeJSON(map[string]string{"t": "error", "error": err.Error(), "reason": "not_admitted"})
			e.shut()
			return
		}
		if req.For != "" {
			s.serveOpenSlot(e, req.For, owner)
			return
		}
		n, why := s.pairs.allocate(e, owner, s.plateTTL(), func(f string, a ...any) { s.m.platesExpired.Add(1); s.Logf(f, a...) })
		if why != "" {
			_ = e.writeJSON(map[string]string{"t": "error", "error": why})
			e.shut()
			return
		}
		defer s.pairs.drop(n, e)
		s.m.plates.Add(1)
		s.Logf("relay: nameplate %d allocated", n)
		if e.writeJSON(map[string]any{"t": "nameplate", "n": n, "expires": time.Now().Add(s.plateTTL()).UnixMilli()}) != nil {
			e.shut()
			return
		}
		e.pump() // the issuer sends nothing until its peer comes; then its messages go there
	case "claim":
		issuer := s.pairs.take(req.N)
		if issuer == nil {
			_ = e.writeJSON(map[string]string{"t": "error", "error": "no such code: it was used, it expired, or it is mistyped"})
			e.shut()
			s.m.platesUnknown.Add(1)
			s.Logf("relay: a claim of an unknown nameplate")
			return
		}
		issuer.mu.Lock()
		issuer.peer = e
		issuer.mu.Unlock()
		e.peer = issuer
		s.m.platesClaimed.Add(1)
		s.Logf("relay: nameplate %d claimed", req.N)
		// The claimer hears first: the issuer starts the exchange as soon
		// as it hears, and its first message must not overtake the
		// claimer's "peer".
		if e.writeJSON(map[string]string{"t": "peer"}) != nil || issuer.writeJSON(map[string]string{"t": "peer"}) != nil {
			issuer.shut()
			e.shut()
			return
		}
		e.pump()
	default:
		e.shut()
	}
}

// serveWait is a joining side waiting on slot id: it is the slot's one
// waiter until it leaves, its pump ends or the slot expires.
func (s *Server) serveWait(e *pairEnd, id string, from slotAddr) {
	if !validSlot(id) {
		_ = e.writeJSON(map[string]string{"t": "error", "error": slotBadID})
		e.shut()
		return
	}
	if why := s.pairs.wait(id, from, e, s.plateTTL(), func() { s.m.platesExpired.Add(1); s.Logf("relay: a slot expired") }); why != "" {
		_ = e.writeJSON(map[string]string{"t": "error", "error": why})
		e.shut()
		return
	}
	defer s.pairs.endSlot(id, e)
	s.m.plates.Add(1)
	s.Logf("relay: a slot waits")
	if e.writeJSON(map[string]any{"t": "waiting", "expires": time.Now().Add(s.plateTTL()).UnixMilli()}) != nil {
		e.shut()
		return
	}
	e.pump() // as an issuer's: nothing goes until the opener comes
}

// serveOpenSlot joins a member's allocate for slot id to its waiter.
func (s *Server) serveOpenSlot(e *pairEnd, id, owner string) {
	if !validSlot(id) {
		_ = e.writeJSON(map[string]string{"t": "error", "error": slotBadID})
		e.shut()
		return
	}
	waiter, why := s.pairs.openSlot(id, owner)
	if why != "" {
		_ = e.writeJSON(map[string]string{"t": "error", "error": why})
		e.shut()
		if why == slotExpired {
			s.m.platesUnknown.Add(1)
		}
		s.Logf("relay: an allocate for a slot refused")
		return
	}
	waiter.mu.Lock()
	waiter.peer = e
	waiter.mu.Unlock()
	e.peer = waiter
	s.m.platesClaimed.Add(1)
	s.Logf("relay: a slot opened")
	// The waiter hears first, so the opener's frame cannot overtake its
	// "peer".
	if waiter.writeJSON(map[string]string{"t": "peer"}) != nil || e.writeJSON(map[string]string{"t": "peer"}) != nil {
		waiter.shut()
		e.shut()
		return
	}
	e.pump()
}
