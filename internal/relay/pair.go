package relay

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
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

type plates struct {
	mu   sync.Mutex
	open map[int]*plate
}

// plateTTL is how long a code waits for its other side.
func (s *Server) plateTTL() time.Duration {
	if s.PlateTTL > 0 {
		return s.PlateTTL
	}
	return defaultPlateTTL
}

func newPlates() *plates { return &plates{open: map[int]*plate{}} }

// allocate takes the lowest free nameplate for issuer.
func (ps *plates) allocate(issuer *pairEnd, owner string, ttl time.Duration, logf func(string, ...any)) (int, string) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if len(ps.open) >= maxPlates {
		return 0, "the relay has too many codes open; try again soon"
	}
	if owner != "" {
		mine := 0
		for _, p := range ps.open {
			if p.owner == owner {
				mine++
			}
		}
		if mine >= maxPlatesPerSystem {
			return 0, "this system has too many codes open; finish or cancel one first"
		}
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
	Auth *pairAuth `json:"auth,omitempty"`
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
