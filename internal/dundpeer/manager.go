package dundpeer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/gorilla/websocket"
)

const (
	// CodeTTL is how long a pairing waits for its code to be typed.
	CodeTTL = 5 * time.Minute
	// pairTries attempts per remote host per pairWindow: a pairing asked
	// for, or a wrong code typed while that host's pairing waits.
	pairTries  = 5
	pairWindow = 5 * time.Minute
	// pendingMax pairings wait at once, from every host; pendingPerHost
	// from one (an address, or a hub).
	pendingMax     = 16
	pendingPerHost = 4
	// hsMax handshakes run at once on the dialled side, hsPerHost from
	// one remote host (or hub); past them a connection is refused before
	// it is read.
	hsMax     = 64
	hsPerHost = 8

	hsWait       = 10 * time.Second
	writeWait    = 10 * time.Second
	pingEvery    = 30 * time.Second
	maxBackoff   = time.Minute
	drainWait    = 5 * time.Second
	lingerWait   = 30 * time.Second
	pollEvery    = 30 * time.Second
	staggerEvery = 250 * time.Millisecond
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
	// ProtoMin and ProtoMax are the peer protocol versions said in hello
	// (default ProtoMin, ProtoMax).
	ProtoMin, ProtoMax int
	Now                func() time.Time
	Backoff            func(attempt int) time.Duration
	PingEvery          time.Duration
	// Linger is how long a link whose path dropped waits for a redial
	// before its requests fail.
	Linger time.Duration
	// PollEvery is how often the interfaces are checked for a change.
	PollEvery time.Duration
	// Stagger is the wait between two parallel dials.
	Stagger time.Duration
	// NoForward: this dund forwards no streams between its peers (it is no
	// hub).
	NoForward bool
	// RelayURL, when set, is this dund's relay URL: its claim binds it as a
	// KindRelay candidate, so a linked device resolves this dund's relay
	// address from the claim itself (docs/multi-host.md "Relay", Invite gate).
	RelayURL string
	// Candidates, when set, is this dund's announcement (tests); else it
	// is worked out from its listeners, its addresses and Interfaces.
	Candidates func() []Candidate
	Interfaces func() ([]IfAddr, error)
	// Transports by candidate kind, over the defaults (tests).
	Transports map[string]Transport
	// Gate, when set, is consulted at the handshake seam (docs/multi-host.md "Relay",
	// Gates): Admit decides whether a link from this remote address, with
	// this key, may be answered — before any framing. The manager's own
	// caps still apply on top. A dund's own manager sets no gate.
	Gate Gate
	// StreamBytes, when set, sees every frame a hub forwards between two
	// of its linked peers: from and to are the link keys the frame
	// crosses, out says it runs opener-to-far, s is the stream's id on
	// that leg, n the frame's size in bytes. A false answer closes that
	// stream (fwdClose), never the link — the bandwidth and quota seams
	// (docs/multi-host.md "Relay", Limits).
	StreamBytes func(from, to string, out bool, s uint64, n int) bool
}

// Gate is a relay's policy at the handshake seam: Admit answers whether
// the remote address with this key may bring up a link here. It is called
// once per handshake, before the handshake is answered.
type Gate interface {
	Admit(addr string, key ed25519.PublicKey) error
}

// Manager is this dund's side of every peer: identity, peers.json, the
// /peer endpoint, the links, and the redials.
type Manager struct {
	dir                string
	build              string
	protoMin, protoMax int
	notify             func(string)
	now                func() time.Time
	backoff            func(int) time.Duration
	pingEvery          time.Duration
	linger             time.Duration
	pollEvery          time.Duration
	stagger            time.Duration
	forward            bool
	candFn             func() []Candidate
	ifsFn              func() ([]IfAddr, error)
	relayURL           string
	transports         map[string]Transport
	up                 websocket.Upgrader
	seq                atomic.Uint64
	helloGen           uint64 // hellos made (Hello.Gen); under mu

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	id       Identity
	peers    []Peer
	links    map[string]*Link // by key
	sids     map[string][]byte
	lastErr  map[string]string
	pending  map[string]*pending // by code
	tries    map[string][]time.Time
	keepers  map[string]chan struct{} // a redial loop's wake, by key
	conns    map[Conn]bool            // handshakes under way
	hsCount  int                      // the dialled side's, by hsAcquire
	hsHosts  map[string]int
	hsMax    int
	hsPer    int
	handlers map[string]Handler // by declared type's name: requests and streams
	listen   []string
	cands    []Candidate
	closed   bool

	stMu sync.Mutex
	st   map[stKey]*Stream

	fwdMu    sync.Mutex
	fwd      map[fwdKey]*fwdEnd
	fwdNext  atomic.Uint64
	fwdOpens map[string][]time.Time

	// tap, in tests, sees every frame this dund opens on its links (what a
	// hub could see).
	tap         atomic.Pointer[func([]byte)]
	gate        Gate
	streamBytes func(from, to string, out bool, s uint64, n int) bool
	// wrapConn, nil by default, wraps inbound conns at the top of serve
	// before the handshake. In tests only: production leaves it nil.
	wrapConn func(Conn) Conn
}

type pending struct {
	code    string
	name    string
	pub     ed25519.PublicKey
	host    string // for the rate limit
	addr    string
	expires time.Time
	ok      chan approval // Approve's word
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
	m := &Manager{dir: c.Dir, build: c.Build, protoMin: c.ProtoMin, protoMax: c.ProtoMax, notify: c.Notify, now: c.Now,
		backoff: c.Backoff, pingEvery: c.PingEvery, linger: c.Linger, pollEvery: c.PollEvery, stagger: c.Stagger,
		forward: !c.NoForward, candFn: c.Candidates, ifsFn: c.Interfaces, relayURL: c.RelayURL,
		id: id, peers: ps, links: map[string]*Link{}, sids: map[string][]byte{}, lastErr: map[string]string{},
		pending: map[string]*pending{}, tries: map[string][]time.Time{}, keepers: map[string]chan struct{}{},
		conns: map[Conn]bool{}, hsHosts: map[string]int{}, hsMax: hsMax, hsPer: hsPerHost, handlers: map[string]Handler{}, fwd: map[fwdKey]*fwdEnd{}, fwdOpens: map[string][]time.Time{},
		st:   map[stKey]*Stream{},
		gate: c.Gate, streamBytes: c.StreamBytes}
	if m.protoMin == 0 {
		m.protoMin = ProtoMin
	}
	if m.protoMax == 0 {
		m.protoMax = ProtoMax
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
	if m.linger == 0 {
		m.linger = lingerWait
	}
	if m.pollEvery == 0 {
		m.pollEvery = pollEvery
	}
	if m.stagger == 0 {
		m.stagger = staggerEvery
	}
	if m.notify == nil {
		m.notify = func(string) {}
	}
	if m.ifsFn == nil {
		m.ifsFn = SystemAddrs
	}
	ws := wsTransport{}
	m.transports = map[string]Transport{KindLAN: ws, KindPublic: ws, KindOverlay: ws, KindTunnel: ws,
		KindHub: fwdTransport{m}, KindRelay: relayTransport{m}}
	for k, t := range c.Transports {
		m.transports[k] = t
	}
	// Only another dund dials /peer, and it sends no Origin: a page in a
	// browser does, and is refused.
	m.up.CheckOrigin = func(r *http.Request) bool { return r.Header.Get("Origin") == "" }
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.Handle(ReqPing.Handler(func(context.Context, *Link, struct{}) (Pong, error) { return Pong{Pong: true}, nil }))
	m.Handle(ReqStreamOpen.Handler(m.stOpenHandler))
	if m.forward {
		m.Handle(ReqFwdOpen.Handler(m.fwdOpenHandler))
		m.Handle(ReqPeerList.Handler(m.peerListHandler))
	}
	m.cands = m.workCandidates()
	return m, nil
}

func defaultBackoff(n int) time.Duration {
	d := time.Second << min(n, 6)
	return min(d, maxBackoff)
}

// Start keeps every peer linked that this side can dial, and watches the
// interfaces for a change.
func (m *Manager) Start() {
	m.mu.Lock()
	for _, p := range m.peers {
		m.keepLocked(p.Key)
	}
	m.mu.Unlock()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		t := time.NewTicker(m.pollEvery)
		defer t.Stop()
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-t.C:
				m.NetworkChanged()
			}
		}
	}()
}

// Close ends every link and handshake and stops redialling.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	links := m.linkList()
	conns := make([]io.Closer, 0, len(m.conns))
	for c := range m.conns {
		conns = append(conns, c)
	}
	m.mu.Unlock()
	// Closed outside m.mu: a forwarded conn's close tells its link, and a
	// failed write there takes the path down, which wakes the redial under
	// m.mu (wake), as untrack also locks it. Closed under it, Close hung
	// (TestFingerprintPins, 1 run in ~60, 2026-12-10).
	for _, c := range conns {
		_ = c.Close()
	}
	m.cancel()
	for _, l := range links {
		l.Close()
	}
	m.wg.Wait()
}

// Handle serves h's declared type to peers, a request type or a stream
// type (stage 2b's seam: session commands, event streams); h is made by
// Request.Handler or StreamType.Handler. The type is said in hello's caps
// from the next hello on.
func (m *Manager) Handle(h Handler) {
	if h.t == nil {
		panic("dundpeer: Handle needs a Handler made from a declared type")
	}
	m.mu.Lock()
	m.handlers[h.t.Name] = h
	m.mu.Unlock()
}

func (m *Manager) handler(typ string) Handler {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.handlers[typ]
}

func (m *Manager) logf(format string, args ...any) { log.Printf("dund: "+format, args...) }

// Name is this dund's name.
func (m *Manager) Name() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.id.Name
}

// Dir is dund's state dir, where the peer files are.
func (m *Manager) Dir() string { return m.dir }

// Build is this dund's build.
func (m *Manager) Build() string { return m.build }

func (m *Manager) self() Identity {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.id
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
	m.mu.Unlock()
	m.helloAll()
	return nil
}

func (m *Manager) helloAll() {
	m.mu.Lock()
	links := m.linkList()
	m.mu.Unlock()
	for _, l := range links {
		l.sayHello()
	}
}

func (m *Manager) hello() Hello {
	m.mu.Lock()
	defer m.mu.Unlock()
	caps := []string{ReqHello.Name()}
	for t := range m.handlers {
		caps = append(caps, t)
	}
	sort.Strings(caps)
	m.helloGen++
	return Hello{Name: m.id.Name, Build: m.build, Min: m.protoMin, Max: m.protoMax, Caps: caps,
		Candidates: append([]Candidate(nil), m.cands...), Gen: m.helloGen}
}

// gotHello writes the peer's announced candidates into its record and
// peers.json (the hubs this side found stay). It is the record's one
// writer for a hello: it reads the link's newest hello (setHello keeps it
// by Gen) under m.mu, not the hello its caller had, so of two hellos
// handled at once the last write is the newer one's, whichever order the
// two calls run in.
func (m *Manager) gotHello(l *Link) {
	m.mu.Lock()
	h := l.Remote()
	if i := m.indexLocked(l.key); i >= 0 && h != nil {
		var cs []Candidate
		for _, c := range h.Candidates {
			if c.Kind != KindHub { // a hub is this side's finding, never the peer's word
				cs = append(cs, c)
			}
		}
		for _, c := range m.peers[i].Candidates {
			if c.Kind == KindHub {
				cs = append(cs, c)
			}
		}
		sortCandidates(cs)
		if !sameCandidates(cs, m.peers[i].Candidates) {
			m.peers[i].Candidates = cs
			m.saveLocked()
		}
	}
	m.mu.Unlock()
	m.wake(l.key)
	m.wakeAll() // a new link may be a hub to a peer that had none
}

// Link is the link to the peer called name; nil when there is none.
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

// sidFor is this side's link id for the peer key: the live link's, or a
// new one kept for the next (a stranger's is not kept). It is asked only
// once the peer has authenticated (hs.link).
func (m *Manager) sidFor(key string) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.sids[key]; s != nil {
		return s
	}
	s := newSID()
	if m.indexLocked(key) >= 0 {
		m.sids[key] = s
	}
	return s
}

// lostPath is the id of the path to key that dropped, while the link
// waits for another.
func (m *Manager) lostPath(key string) []byte {
	m.mu.Lock()
	l := m.links[key]
	m.mu.Unlock()
	if l == nil {
		return nil
	}
	return l.lostPath()
}

// saveLocked writes peers.json; a failure is logged (the links go on).
func (m *Manager) saveLocked() {
	if err := SavePeers(m.dir, m.peers); err != nil {
		log.Printf("dund: peers: %v", err)
	}
}

// changed is a hook for a peer's state changing: nothing to do yet, where
// state is read when asked.
func (m *Manager) changed() {}

// ── candidates ─────────────────────────────────────────────────────

func (m *Manager) workCandidates() []Candidate {
	var cs []Candidate
	if m.candFn != nil {
		cs = m.candFn()
	} else {
		m.mu.Lock()
		listen := append([]string(nil), m.listen...)
		m.mu.Unlock()
		addrs, _ := LoadAddresses(m.dir)
		ifs, _ := m.ifsFn()
		cs = localCandidates(addrs, listen, ifs)
	}
	if m.relayURL != "" {
		// The claim binds the relay URL: a device resolves this dund's
		// relay address from the claim itself (docs/multi-host.md "Relay", Invite gate).
		// Not dialable from here — a device reaches it by linking to the
		// relay, which is the transport's seam, not the claim's.
		cs = append(cs, Candidate{Kind: KindRelay, Addr: m.relayURL})
	}
	sortCandidates(cs)
	return cs
}

// Candidates is this dund's announcement as it is now.
func (m *Manager) Candidates() []Candidate {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Candidate(nil), m.cands...)
}

// SetListen says where dund's HTTP listener (/peer) listens now; none
// when it is off.
func (m *Manager) SetListen(addrs ...string) {
	m.mu.Lock()
	m.listen = addrs
	m.mu.Unlock()
	m.NetworkChanged()
}

// NetworkChanged works out this dund's candidates again (its interfaces,
// listeners or addresses changed; it is also polled): a change is
// announced on every link, and every peer is tried again for a better
// path.
func (m *Manager) NetworkChanged() {
	cs := m.workCandidates()
	m.mu.Lock()
	same := sameCandidates(cs, m.cands)
	m.cands = cs
	m.mu.Unlock()
	if same {
		return
	}
	m.helloAll()
	m.wakeAll()
}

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
	Path        string // the current path's kind
	Proto       int    // the protocol version the two use
	// Older is the side with the older build ("this", "peer"), "" when
	// the same or not known.
	Older string
	Err   string // why the last redial failed
}

// Waiting is a pairing that waits for its code.
type Waiting struct {
	Name, Fingerprint, Addr string
	Expires                 time.Time
}

// Peers is every peer, by name, with its state.
func (m *Manager) Peers() []Status {
	m.mu.Lock()
	ps := append([]Peer(nil), m.peers...)
	links := map[string]*Link{}
	for k, l := range m.links {
		links[k] = l
	}
	errs := map[string]string{}
	for k, e := range m.lastErr {
		errs[k] = e
	}
	m.mu.Unlock()
	out := make([]Status, 0, len(ps))
	for _, p := range ps {
		s := Status{Peer: p, State: StateOffline, Err: errs[p.Key]}
		if pub := p.PubKey(); pub != nil {
			s.Fingerprint = Fingerprint(pub)
		}
		if l := links[p.Key]; l != nil && l.Up() {
			s.State, s.Err, s.Path = StateConnected, "", l.PathKind()
			if h := l.Remote(); h != nil {
				s.Build = h.Build
				s.Proto = l.Version()
				s.Older = older(m.protoMax, m.build, h.Max, h.Build)
			}
			if w := l.NeedsUpgrade(); w != "" {
				s.State, s.Older = StateNeedsUpgrade, w
			}
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// older is the side with the older build: by protocol first, then by
// version when both builds are versions.
func older(max int, build string, pMax int, pBuild string) string {
	switch {
	case max < pMax:
		return "this"
	case max > pMax:
		return "peer"
	}
	a, err1 := semver.NewVersion(build)
	b, err2 := semver.NewVersion(pBuild)
	if err1 != nil || err2 != nil {
		return ""
	}
	switch a.Compare(b) {
	case -1:
		return "this"
	case 1:
		return "peer"
	}
	return ""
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
			delete(m.sids, p.Key)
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
	m.wakeAll() // its keeper stops
	return nil
}

// Approve types code for the dund whose connection waits with it (`dun
// dund pair`). It only says so to that handshake, which records the peer
// once the dialler has checked the code's secret part and signed; Approve
// waits for that, and returns the record. A code that matches nothing
// counts as an attempt against every host with a pairing waiting: one of
// them is being tried.
func (m *Manager) Approve(code string) (Peer, error) {
	c := normCode(code)
	m.mu.Lock()
	now := m.now()
	var p *pending
	if len(c) == codeLen+secretLen {
		for k, q := range m.pending {
			if subtle.ConstantTimeCompare([]byte(k), []byte(c[:codeLen])) == 1 {
				p = q
			}
		}
	}
	if p == nil {
		for _, q := range m.pending {
			m.tries[q.host] = append(m.tries[q.host], now)
		}
		m.mu.Unlock()
		return Peer{}, ErrWrongCode
	}
	delete(m.pending, p.code)
	if !now.Before(p.expires) {
		p.ok <- approval{err: ErrCodeExpired}
		m.mu.Unlock()
		return Peer{}, ErrCodeExpired
	}
	ap := approval{secret: c[codeLen:], done: make(chan approveResult, 1)}
	p.ok <- ap
	m.mu.Unlock()
	t := time.NewTimer(3 * hsWait)
	defer t.Stop()
	select {
	case r := <-ap.done:
		return r.rec, r.err
	case <-t.C:
		return Peer{}, errors.New("the dialler did not finish the pairing")
	case <-m.ctx.Done():
		return Peer{}, errors.New("dund is stopping")
	}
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

// errLinkIDRetired: the handshake carried this side's id of a link that has
// closed since (a dial in flight when it closed).
var errLinkIDRetired = errors.New("the link closed while connecting")

// errUnpairedConnecting: the peer was unpaired during the handshake.
var errUnpairedConnecting = errors.New("unpaired while connecting")

// linkUp puts a finished handshake's path on the peer's link: the one with
// the same ids, else a new link (the peer, or this side, started a new
// one: a restart), which replaces the old.
//
// A handshake must carry this side's current link id (sidFor). One that
// took the id of a link that has closed since (a dial in flight at
// CloseLink, a network change) is refused: the peer may still hold that
// link under the same pair of ids, with the replies it keeps by request
// id (Link.answered), while a new link here counts its ids from 1 again,
// so its calls would be answered with the old link's replies. The next
// dial takes a new id, and the peer a new link for it.
func (m *Manager) linkUp(h *hsOut) error {
	key := keyString(h.pub)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrLinkClosed
	}
	i := m.indexLocked(key)
	if i < 0 { // unpaired during the handshake
		m.mu.Unlock()
		return errUnpairedConnecting
	}
	if !bytes.Equal(m.sids[key], h.sid) {
		m.mu.Unlock()
		return errLinkIDRetired
	}
	l := m.links[key]
	var old *Link
	if l == nil || !bytes.Equal(l.sid, h.sid) || !bytes.Equal(l.peerSID, h.peerSID) {
		old = l
		l = newLink(m, h.pub, h.sid, h.peerSID)
		m.links[key] = l
	}
	delete(m.lastErr, key)
	m.peers[i].LastSeen = m.now()
	if !m.peers[i].Dial && !h.path.ours && h.path.kind != KindHub && h.path.kind != KindRelay {
		m.peers[i].Addr = h.path.addr
	}
	m.saveLocked()
	m.mu.Unlock()
	if old != nil {
		old.close(ErrLinkClosed)
	}
	ok := l.attach(h.path)
	// The keeper starts with the path on the link: one started before it
	// would see no path and dial every candidate at once.
	m.mu.Lock()
	m.keepLocked(key)
	m.mu.Unlock()
	if !ok {
		return ErrLinkClosed
	}
	return nil
}

func (m *Manager) linkDown(l *Link) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.links[l.key] != l {
		return
	}
	delete(m.links, l.key)
	delete(m.sids, l.key)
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

// ── the dialled side ───────────────────────────────────────────────

// ServeHTTP is /peer on dund's HTTP listener: the WebSocket transport's
// listener. It needs no cookie or token: the handshake is its
// authentication. A key not paired here gets only the pairing handshake.
// Past the handshake caps (hsAcquire) it is refused before the upgrade.
func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if !m.hsAcquire(host) {
		http.Error(w, "too many peer handshakes under way", http.StatusServiceUnavailable)
		return
	}
	defer m.hsRelease(host)
	conn, err := m.up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	m.serve(WSConn(conn, r.RemoteAddr), host, nil)
}

// Accept runs the dialled side's handshake on a connection a transport
// accepted, and links it; host is what the pairing rate limit and the
// handshake caps count. It returns when the handshake is over.
func (m *Manager) Accept(c Conn, host string) {
	if !m.hsAcquire(host) {
		hsFail(c, errors.New("too many peer handshakes under way"))
		return
	}
	defer m.hsRelease(host)
	m.serve(c, host, nil)
}

// hsAcquire counts a dialled-side handshake from host: false past hsMax
// at once, or hsPerHost from host.
func (m *Manager) hsAcquire(host string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.hsCount >= m.hsMax || m.hsHosts[host] >= m.hsPer {
		return false
	}
	m.hsCount++
	m.hsHosts[host]++
	return true
}

// Pub is this dund's own key: what its peers invite, and what a relay's
// allowlist holds.
func (m *Manager) Pub() ed25519.PublicKey { return m.id.Pub() }

// LinkedKeys lists the keys of the peers a path links here now, ready or
// not (a relay's sweep closes a link mid-setup too).
func (m *Manager) LinkedKeys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for k, l := range m.links {
		if l.hasPath() {
			out = append(out, k)
		}
	}
	return out
}

// CloseLink closes the link to the peer with this key, if one is up: how
// revocation drops a link a relay no longer admits (docs/multi-host.md "Relay"). The
// keeper dials it again, and the handshake refuses.
func (m *Manager) CloseLink(key string) {
	m.mu.Lock()
	l := m.links[key]
	m.mu.Unlock()
	if l != nil {
		l.Close()
		m.wake(key) // a closed link wakes no keeper by itself
	}
}

func (m *Manager) hsRelease(host string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hsCount--
	if m.hsHosts[host]--; m.hsHosts[host] <= 0 {
		delete(m.hsHosts, host)
	}
}

// serve runs the dialled side's handshake on c; expect is the key the
// dialler must have, when the transport knows it (a hub said).
func (m *Manager) serve(c Conn, host string, expect ed25519.PublicKey) {
	if m.wrapConn != nil {
		c = m.wrapConn(c)
	}
	if !m.track(c) {
		c.Close()
		return
	}
	h, err := m.acceptHS(c, host, c.RemoteAddr(), expect)
	m.untrack(c)
	if err != nil {
		var re *RemoteError
		if !errors.As(err, &re) {
			hsFail(c, err)
		}
		c.Close()
		return
	}
	if m.linkUp(h) != nil {
		c.Close()
	}
}

func (m *Manager) track(c Conn) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false
	}
	m.conns[c] = true
	return true
}

func (m *Manager) untrack(c Conn) {
	m.mu.Lock()
	delete(m.conns, c)
	m.mu.Unlock()
}
