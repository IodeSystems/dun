package dundpeer

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/dun/proto"
)

const (
	// CodeTTL is how long a pairing waits for its code to be typed.
	CodeTTL = 5 * time.Minute
	// pairTries attempts per remote host per pairWindow: a pairing asked
	// for, or a wrong code typed while that host's pairing waits.
	pairTries  = 5
	pairWindow = 5 * time.Minute
	// pendingMax pairings wait at once, from every host.
	pendingMax = 16

	hsWait     = 10 * time.Second
	writeWait  = 10 * time.Second
	pingEvery  = 30 * time.Second
	maxBackoff = time.Minute
)

var (
	ErrWrongCode   = errors.New("no pairing is waiting with that code (check it against the one `dun dund connect` shows)")
	ErrCodeExpired = errors.New("that pairing code expired; run dun dund connect again")
	ErrNoPeer      = errors.New("no peer by that name")
)

// Config is a Manager's setup. Dir is dund's state dir; the rest have
// defaults, and tests set them.
type Config struct {
	Dir   string
	Build string
	// Notify tells this dund's clients that a pairing waits for its code.
	Notify func(text string)
	// V is the protocol version said in hello (proto.Version).
	V         int
	Now       func() time.Time
	Backoff   func(attempt int) time.Duration
	PingEvery time.Duration
}

// Manager is this dund's side of every peer: identity, peers.json, the
// /peer endpoint, the links, and the redials.
type Manager struct {
	dir       string
	build     string
	v         int
	notify    func(string)
	now       func() time.Time
	backoff   func(int) time.Duration
	pingEvery time.Duration
	up        websocket.Upgrader

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	id       Identity
	peers    []Peer
	links    map[string]*Link // by key
	lastErr  map[string]string
	pending  map[string]*pending // by code
	tries    map[string][]time.Time
	dialing  map[string]bool
	conns    map[*websocket.Conn]bool // handshakes under way
	handlers map[string]Handler
	closed   bool
}

type pending struct {
	code    string
	name    string
	pub     ed25519.PublicKey
	host    string // for the rate limit
	addr    string
	expires time.Time
	ok      chan error // Approve's word: nil, paired; else why not
}

// Open loads (or makes) this dund's identity and its peers.
func Open(c Config) (*Manager, error) {
	id, err := LoadIdentity(c.Dir)
	if err != nil {
		return nil, err
	}
	ps, err := LoadPeers(c.Dir)
	if err != nil {
		return nil, err
	}
	m := &Manager{dir: c.Dir, build: c.Build, v: c.V, notify: c.Notify, now: c.Now, backoff: c.Backoff, pingEvery: c.PingEvery,
		id: id, peers: ps, links: map[string]*Link{}, lastErr: map[string]string{}, pending: map[string]*pending{},
		tries: map[string][]time.Time{}, dialing: map[string]bool{}, conns: map[*websocket.Conn]bool{}, handlers: map[string]Handler{}}
	if m.v == 0 {
		m.v = proto.Version
	}
	if m.now == nil {
		m.now = time.Now
	}
	if m.backoff == nil {
		m.backoff = defaultBackoff
	}
	if m.pingEvery == 0 {
		m.pingEvery = pingEvery
	}
	if m.notify == nil {
		m.notify = func(string) {}
	}
	// Only another dund dials /peer, and it sends no Origin: a page in a
	// browser does, and is refused.
	m.up.CheckOrigin = func(r *http.Request) bool { return r.Header.Get("Origin") == "" }
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.handlers[ReqPing] = func(context.Context, *Link, json.RawMessage) (any, error) {
		return map[string]any{"pong": true}, nil
	}
	return m, nil
}

func defaultBackoff(n int) time.Duration {
	d := time.Second << min(n, 6)
	return min(d, maxBackoff)
}

// Start redials every peer this side dialled.
func (m *Manager) Start() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.peers {
		if p.Dial {
			m.redialLocked(p.Key)
		}
	}
}

// Close ends every link and handshake and stops redialling.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	links := make([]*Link, 0, len(m.links))
	for _, l := range m.links {
		links = append(links, l)
	}
	for c := range m.conns {
		_ = c.Close()
	}
	m.mu.Unlock()
	m.cancel()
	for _, l := range links {
		l.Close()
	}
	m.wg.Wait()
}

// Handle answers requests of typ from peers (stage 2's seam: session
// commands, event streams).
func (m *Manager) Handle(typ string, h Handler) {
	m.mu.Lock()
	m.handlers[typ] = h
	m.mu.Unlock()
}

func (m *Manager) handler(typ string) Handler {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.handlers[typ]
}

// Name is this dund's name.
func (m *Manager) Name() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.id.Name
}

// Fingerprint is this dund's key's.
func (m *Manager) Fingerprint() string { return Fingerprint(m.id.Pub()) }

// SetName renames this dund; links up now hear it in a new hello. A peer
// keeps the name it recorded at pairing.
func (m *Manager) SetName(n string) error {
	if err := WriteName(m.dir, n); err != nil {
		return err
	}
	m.mu.Lock()
	m.id.Name = n
	links := m.linkList()
	m.mu.Unlock()
	for _, l := range links {
		go l.sayHello()
	}
	return nil
}

func (m *Manager) hello() Hello {
	return Hello{Name: m.Name(), Build: m.build, V: m.v}
}

// Link is the live link to the peer called name; nil when there is none.
func (m *Manager) Link(name string) *Link {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.peers {
		if p.Name == name {
			return m.links[p.Key]
		}
	}
	return nil
}

func (m *Manager) linkList() []*Link {
	out := make([]*Link, 0, len(m.links))
	for _, l := range m.links {
		out = append(out, l)
	}
	return out
}

func keyString(pub ed25519.PublicKey) string { return base64.StdEncoding.EncodeToString(pub) }

func (m *Manager) peerByKey(key string) (Peer, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.peers {
		if p.Key == key {
			return p, true
		}
	}
	return Peer{}, false
}

// saveLocked writes peers.json; a failure is logged (the links go on).
func (m *Manager) saveLocked() {
	if err := SavePeers(m.dir, m.peers); err != nil {
		log.Printf("dund: peers: %v", err)
	}
}

// changed is a hook for a peer's state changing (a hello): nothing to do in
// stage 1, where state is read when asked.
func (m *Manager) changed() {}

// ── status ─────────────────────────────────────────────────────────

// Peer states, as `dun dund peers` shows them.
const (
	StateConnected    = "connected"
	StateNeedsUpgrade = "linked, needs upgrade"
	StateOffline      = "offline"
)

// Status is one peer as `dun dund peers` shows it.
type Status struct {
	Peer
	Fingerprint string
	State       string
	Build       string // its hello's build, while linked
	Err         string // why the last redial failed
}

// Waiting is a pairing that waits for its code.
type Waiting struct {
	Name, Fingerprint, Addr string
	Expires                 time.Time
}

// Peers is every peer, by name, with its state.
func (m *Manager) Peers() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(m.peers))
	for _, p := range m.peers {
		s := Status{Peer: p, State: StateOffline, Err: m.lastErr[p.Key]}
		if pub := p.PubKey(); pub != nil {
			s.Fingerprint = Fingerprint(pub)
		}
		if l := m.links[p.Key]; l != nil {
			s.State, s.Err = StateConnected, ""
			if h := l.Remote(); h != nil {
				s.Build = h.Build
			}
			if l.NeedsUpgrade() {
				s.State = StateNeedsUpgrade
			}
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Waiting is every pairing that waits for its code here.
func (m *Manager) Waiting() []Waiting {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	var out []Waiting
	for _, p := range m.pending {
		if now.Before(p.expires) {
			out = append(out, Waiting{Name: p.name, Fingerprint: Fingerprint(p.pub), Addr: p.addr, Expires: p.expires})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Expires.Before(out[j].Expires) })
	return out
}

// Unpair forgets the peer called name at once, ending its link.
func (m *Manager) Unpair(name string) error {
	m.mu.Lock()
	var l *Link
	found := false
	for i, p := range m.peers {
		if p.Name == name {
			m.peers = append(m.peers[:i], m.peers[i+1:]...)
			l = m.links[p.Key]
			delete(m.links, p.Key)
			delete(m.lastErr, p.Key)
			found = true
			break
		}
	}
	if found {
		m.saveLocked()
	}
	m.mu.Unlock()
	if !found {
		return fmt.Errorf("%w: %q", ErrNoPeer, name)
	}
	if l != nil {
		l.Close()
	}
	return nil
}

// Approve pairs the dund whose connection waits with code (`dun dund pair`).
// A code that matches nothing counts as an attempt against every host with
// a pairing waiting: one of them is being tried.
func (m *Manager) Approve(code string) (Peer, error) {
	c := normCode(code)
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	var p *pending
	for k, q := range m.pending {
		if subtle.ConstantTimeCompare([]byte(k), []byte(c)) == 1 {
			p = q
		}
	}
	if p == nil {
		for _, q := range m.pending {
			m.tries[q.host] = append(m.tries[q.host], now)
		}
		return Peer{}, ErrWrongCode
	}
	delete(m.pending, p.code)
	if !now.Before(p.expires) {
		p.ok <- ErrCodeExpired
		return Peer{}, ErrCodeExpired
	}
	var rec Peer
	m.peers, rec = record(m.peers, m.id.Name, Peer{Name: p.name, Key: keyString(p.pub), Paired: now, Addr: p.addr, LastSeen: now})
	m.saveLocked()
	p.ok <- nil
	return rec, nil
}

// allowLocked counts an attempt from host; false when it has had its share.
func (m *Manager) allowLocked(host string) bool {
	now := m.now()
	ts := m.tries[host][:0]
	for _, t := range m.tries[host] {
		if now.Sub(t) < pairWindow {
			ts = append(ts, t)
		}
	}
	if len(ts) >= pairTries {
		m.tries[host] = ts
		return false
	}
	m.tries[host] = append(ts, now)
	return true
}

// ── links ──────────────────────────────────────────────────────────

// linkUp makes l the peer's link, replacing one it had (the other side
// reconnected before this one noticed the old link go).
func (m *Manager) linkUp(l *Link) bool {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return false
	}
	i := m.indexLocked(l.key)
	if i < 0 { // unpaired during the handshake
		m.mu.Unlock()
		return false
	}
	old := m.links[l.key]
	m.links[l.key] = l
	delete(m.lastErr, l.key)
	m.peers[i].LastSeen = m.now()
	if !m.peers[i].Dial {
		m.peers[i].Addr = l.addr
	}
	m.saveLocked()
	if m.peers[i].Dial {
		m.redialLocked(l.key)
	}
	m.mu.Unlock()
	if old != nil {
		old.Close()
	}
	m.wg.Add(1)
	go func() { defer m.wg.Done(); l.run() }()
	return true
}

func (m *Manager) linkDown(l *Link) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.links[l.key] != l {
		return
	}
	delete(m.links, l.key)
	if i := m.indexLocked(l.key); i >= 0 {
		m.peers[i].LastSeen = m.now()
		m.saveLocked()
	}
}

func (m *Manager) indexLocked(key string) int {
	for i, p := range m.peers {
		if p.Key == key {
			return i
		}
	}
	return -1
}

// redialLocked keeps the dialled peer key linked, from this side only:
// dial, and on failure wait longer each time, up to a minute. It stops when
// the peer is unpaired or dund stops.
func (m *Manager) redialLocked(key string) {
	if m.dialing[key] || m.closed {
		return
	}
	m.dialing[key] = true
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer func() {
			m.mu.Lock()
			delete(m.dialing, key)
			m.mu.Unlock()
		}()
		for n := 0; ; {
			m.mu.Lock()
			i := m.indexLocked(key)
			var p Peer
			if i >= 0 {
				p = m.peers[i]
			}
			l := m.links[key]
			m.mu.Unlock()
			if i < 0 || !p.Dial || m.ctx.Err() != nil {
				return
			}
			if l != nil {
				select {
				case <-l.done:
				case <-m.ctx.Done():
					return
				}
				n = 0
				continue
			}
			if _, err := m.dial(m.ctx, p.Addr, false, p.PubKey(), nil); err != nil {
				m.mu.Lock()
				if m.indexLocked(key) >= 0 {
					m.lastErr[key] = err.Error()
				}
				m.mu.Unlock()
				t := time.NewTimer(m.backoff(n))
				select {
				case <-t.C:
				case <-m.ctx.Done():
					t.Stop()
					return
				}
				n++
			}
		}
	}()
}

// ── the handshake: the dialled side ────────────────────────────────

// ServeHTTP is /peer on dund's HTTP listener. It needs no cookie or token:
// the handshake is its authentication. A key not paired here gets only the
// pairing handshake.
func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, err := m.up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	if !m.track(conn) {
		conn.Close()
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	l, err := m.accept(conn, host, r.RemoteAddr)
	m.untrack(conn)
	if err != nil {
		hsFail(conn, err)
		return
	}
	if !m.linkUp(l) {
		conn.Close()
	}
}

func (m *Manager) track(c *websocket.Conn) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false
	}
	m.conns[c] = true
	return true
}

func (m *Manager) untrack(c *websocket.Conn) {
	m.mu.Lock()
	delete(m.conns, c)
	m.mu.Unlock()
}

func hsFail(c *websocket.Conn, err error) {
	b, _ := json.Marshal(hsErr{Error: err.Error()})
	_ = c.SetWriteDeadline(time.Now().Add(time.Second))
	_ = c.WriteJSON(Envelope{Type: hsError, Body: b})
	_ = c.Close()
}

func send(c *websocket.Conn, typ string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_ = c.SetWriteDeadline(time.Now().Add(writeWait))
	return c.WriteJSON(Envelope{Type: typ, Body: b})
}

// recv reads the next handshake notice, which must be one of want; an
// hs.error from the other side is returned as an error.
func recv(c *websocket.Conn, d time.Duration, out any, want ...string) (string, error) {
	_ = c.SetReadDeadline(time.Now().Add(d))
	var e Envelope
	if err := c.ReadJSON(&e); err != nil {
		return "", err
	}
	if e.Type == hsError {
		var he hsErr
		_ = json.Unmarshal(e.Body, &he)
		return "", &RemoteError{Msg: he.Error}
	}
	for _, w := range want {
		if e.Type == w {
			if out != nil && len(e.Body) > 0 {
				if err := json.Unmarshal(e.Body, out); err != nil {
					return "", fmt.Errorf("%s: %w", e.Type, err)
				}
			}
			return e.Type, nil
		}
	}
	return "", fmt.Errorf("handshake: got %q, want %s", e.Type, strings.Join(want, " or "))
}

// RemoteError is the other side's hs.error.
type RemoteError struct{ Msg string }

func (e *RemoteError) Error() string { return "the other dund says: " + e.Msg }

func nonce() []byte {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return b
}

func (m *Manager) accept(c *websocket.Conn, host, addr string) (*Link, error) {
	var op hsOpenBody
	if _, err := recv(c, hsWait, &op, hsOpen); err != nil {
		return nil, err
	}
	if len(op.Key) != ed25519.PublicKeySize || len(op.Commit) != sha256.Size {
		return nil, errors.New("hs.open: a bad key or commitment")
	}
	if err := CheckName(op.Name); err != nil {
		return nil, err
	}
	dPub := ed25519.PublicKey(op.Key)
	m.mu.Lock()
	self := m.id
	m.mu.Unlock()
	t := transcript{dName: op.Name, dKey: dPub, sName: self.Name, sKey: self.Pub(), sNonce: nonce()}
	_, known := m.peerByKey(keyString(dPub))
	if err := send(c, hsOpen, hsOpenBody{Name: self.Name, Key: self.Pub(), Nonce: t.sNonce, Known: known}); err != nil {
		return nil, err
	}
	var rv hsNonce
	if _, err := recv(c, hsWait, &rv, hsReveal); err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(rv.Nonce); len(rv.Nonce) != 32 || subtle.ConstantTimeCompare(sum[:], op.Commit) != 1 {
		return nil, errors.New("hs.reveal: the nonce is not the one committed to")
	}
	t.dNonce = rv.Nonce
	var sig hsSig
	typ, err := recv(c, hsWait, &sig, hsAuth, hsPair)
	if err != nil {
		return nil, err
	}
	if typ == hsPair {
		if err := m.awaitCode(c, t, host, addr, &sig); err != nil {
			return nil, err
		}
	}
	if _, ok := m.peerByKey(keyString(dPub)); !ok {
		return nil, errors.New("this dund is not paired with yours: pair first with dun dund connect")
	}
	if !t.verify(dPub, "dialler", sig.Sig) {
		return nil, errors.New("hs.auth: the signature does not verify")
	}
	if err := send(c, hsAuth, hsSig{Sig: t.sign(self.Key, "dialled")}); err != nil {
		return nil, err
	}
	return newLink(m, c, dPub, false, addr), nil
}

// awaitCode holds a pairing open until its code is typed here (Approve),
// it expires, or the dialler goes; then reads the dialler's hs.auth into
// sig.
func (m *Manager) awaitCode(c *websocket.Conn, t transcript, host, addr string, sig *hsSig) error {
	code := pairCode(t)
	m.mu.Lock()
	if !m.allowLocked(host) {
		m.mu.Unlock()
		return fmt.Errorf("too many pairing attempts from %s; wait a few minutes", host)
	}
	if len(m.pending) >= pendingMax {
		m.mu.Unlock()
		return errors.New("too many pairings wait here already")
	}
	p := &pending{code: code, name: t.dName, pub: t.dKey, host: host, addr: addr, expires: m.now().Add(CodeTTL), ok: make(chan error, 1)}
	m.pending[code] = p
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if m.pending[code] == p {
			delete(m.pending, code)
		}
		m.mu.Unlock()
	}()
	if err := send(c, hsPending, map[string]any{"expires": p.expires}); err != nil {
		return err
	}
	m.notify(fmt.Sprintf("dund %s (key %s, from %s) asks to pair: if you started it, type the code its connect shows: dun dund pair <code> (within %d minutes)",
		t.dName, Fingerprint(t.dKey), addr, int(CodeTTL/time.Minute)))
	// The dialler says nothing more until hs.paired: the read under way
	// ends early only when it goes, and otherwise is its hs.auth.
	next := make(chan error, 1)
	go func() {
		_, err := recv(c, CodeTTL+hsWait, sig, hsAuth)
		next <- err
	}()
	tm := time.NewTimer(CodeTTL)
	defer tm.Stop()
	select {
	case err := <-p.ok:
		if err != nil {
			return err
		}
	case <-tm.C:
		return ErrCodeExpired
	case err := <-next:
		if err == nil {
			err = errors.New("hs.auth before the code was typed")
		}
		return fmt.Errorf("the dialler left before the code was typed: %w", err)
	case <-m.ctx.Done():
		return errors.New("dund is stopping")
	}
	if err := send(c, hsPaired, struct{}{}); err != nil {
		return err
	}
	select {
	case err := <-next:
		return err
	case <-time.After(hsWait):
		return errors.New("no hs.auth after pairing")
	}
}
