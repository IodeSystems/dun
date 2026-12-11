package relay

import (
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
// failing it. A nameplate not claimed within PlateTTL is dropped.
//
//	→ {"t":"allocate"}          ← {"t":"nameplate","n":7,"expires":<unix ms>}
//	→ {"t":"claim","n":7}       ← {"t":"peer"} (both sides), or {"t":"error",…}
//	then binary messages either way; either side closing closes the other.

var (
	// PlateTTL is how long a code waits for its other side.
	PlateTTL = 5 * time.Minute
	// pairLife bounds a joined pairing (a person typing an authenticator
	// code included).
	pairLife = 10 * time.Minute
	// maxPlates bounds the nameplates open at once.
	maxPlates = 1000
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
	issuer *pairEnd
	timer  *time.Timer
}

type plates struct {
	mu   sync.Mutex
	open map[int]*plate
}

func newPlates() *plates { return &plates{open: map[int]*plate{}} }

// allocate takes the lowest free nameplate for issuer.
func (ps *plates) allocate(issuer *pairEnd, logf func(string, ...any)) (int, bool) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if len(ps.open) >= maxPlates {
		return 0, false
	}
	n := 1
	for ps.open[n] != nil {
		n++
	}
	p := &plate{n: n, issuer: issuer}
	p.timer = time.AfterFunc(PlateTTL, func() {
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
	return n, true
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
	T string `json:"t"`
	N int    `json:"n"`
}

func (s *Server) servePair(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.upgrade(w, r)
	if !ok {
		return
	}
	ws.SetReadLimit(int64(maxPairFrame))
	e := &pairEnd{ws: ws, done: make(chan struct{})}
	life := time.AfterFunc(PlateTTL+pairLife, e.shut)
	defer life.Stop()
	_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	var req pairReq
	if err := ws.ReadJSON(&req); err != nil {
		e.shut()
		return
	}
	_ = ws.SetReadDeadline(time.Time{})
	switch req.T {
	case "allocate":
		n, ok := s.pairs.allocate(e, func(f string, a ...any) { s.m.platesExpired.Add(1); s.Logf(f, a...) })
		if !ok {
			_ = e.writeJSON(map[string]string{"t": "error", "error": "the relay has too many codes open; try again soon"})
			e.shut()
			return
		}
		defer s.pairs.drop(n, e)
		s.m.plates.Add(1)
		s.Logf("relay: nameplate %d allocated", n)
		if e.writeJSON(map[string]any{"t": "nameplate", "n": n, "expires": time.Now().Add(PlateTTL).UnixMilli()}) != nil {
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
