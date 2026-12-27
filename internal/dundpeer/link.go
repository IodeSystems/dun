package dundpeer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"
)

// Hello is what each side says first on a link, again when its name or
// candidates change, and answers at any version. Min and Max are the peer
// protocol versions it speaks; both sides use the highest they share.
// Caps is every request type it serves. Candidates is how it can be
// dialled (candidates.go).
type Hello struct {
	Name       string      `json:"name"`
	Build      string      `json:"build"`
	Min        int         `json:"min"`
	Max        int         `json:"max"`
	Caps       []string    `json:"caps,omitempty"`
	Candidates []Candidate `json:"candidates,omitempty"`
	// Gen counts the hellos the sender has made, so a link keeps the
	// newest: hellos are answered on their own goroutines, and a reply
	// made before the candidates changed can land after the hello that
	// says the change. 0 (an older build): always taken.
	Gen uint64 `json:"gen,omitempty"`
}

// The peer protocol this build speaks. Stage 1 was 1 (with one version
// and every request refused at another); 2 is the sealed link of stage 2a.
const (
	ProtoMin = 2
	ProtoMax = 2
)

// Requests on a link served by every dund. Stage 2b adds session commands
// and event streams (Manager.Handle), each said in caps.
const (
	ReqHello = "peer.hello"
	ReqPing  = "peer.ping"
)

// The link's own notices (sealed like everything else).
const (
	linkPing  = "link.ping"  // keeps a path alive; nothing answers it
	linkDrain = "link.drain" // nothing more will be sent on this path
)

// Handler answers one request type from a peer. Its result is the reply's
// body.
type Handler func(ctx context.Context, l *Link, body json.RawMessage) (any, error)

// ErrNeedsUpgrade: the two share no protocol version; only hello passes.
var ErrNeedsUpgrade = errors.New("linked, needs upgrade: the two dunds share no peer protocol version")

// ErrLinkClosed: the link went down before the reply came.
var ErrLinkClosed = errors.New("the link to the peer closed")

// ErrNotServed: the peer's caps do not have the request.
var ErrNotServed = errors.New("the peer does not serve that request")

var errNoPath = errors.New("no path to the peer right now")

// negotiate is the version two ranges share (the highest), or 0 and which
// side is too old: "this" or "peer".
func negotiate(min, max, pMin, pMax int) (int, string) {
	v, lo := minInt(max, pMax), maxInt(min, pMin)
	if v >= lo {
		return v, ""
	}
	if max < pMin {
		return 0, "this"
	}
	return 0, "peer"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// path is one transport connection of a link, sealed both ways.
type path struct {
	conn     Conn
	tx, rx   *sealer
	wmu      sync.Mutex
	kind     string            // the candidate kind the dialler used
	dialler  ed25519.PublicKey // who dialled it
	ours     bool              // this side dialled
	seq      uint64            // the dialler's count of its dials
	addr     string
	id       []byte // pathID: the same on both sides
	replaces []byte // the path the dialler lost

	done      chan struct{}
	drained   chan struct{} // the other side said link.drain on it
	once      sync.Once
	drainOnce sync.Once
}

func (p *path) send(b []byte) error {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	select {
	case <-p.done:
		return errors.New("path closed")
	default:
	}
	if n := frameHeader + len(b) + p.tx.aead.Overhead(); n > maxFrame { // before sealing: the counter stays
		return fmt.Errorf("a frame of %d bytes: a link carries at most %d", n, maxFrame)
	}
	return p.conn.WriteMsg(p.tx.seal(b))
}

func (p *path) close() {
	p.once.Do(func() {
		close(p.done)
		_ = p.conn.Close()
	})
}

// better: a is the path to keep over b. Both sides decide alike: a path
// that replaces the one the other has (its dialler lost it) wins; then the
// better candidate kind; then the one dialled by the lower key; then, of
// one dialler's, the later dial.
func better(a, b *path) bool {
	if len(a.replaces) > 0 && bytes.Equal(a.replaces, b.id) {
		return true
	}
	if len(b.replaces) > 0 && bytes.Equal(b.replaces, a.id) {
		return false
	}
	if ra, rb := Rank(a.kind), Rank(b.kind); ra != rb {
		return ra < rb
	}
	if c := bytes.Compare(a.dialler, b.dialler); c != 0 {
		return c < 0
	}
	return a.seq > b.seq
}

// replyKeep is how many answered requests a link remembers, to answer a
// request sent again (after a path change) without running it twice.
const replyKeep = 1024

// inflightMax of the peer's requests (its work: what Manager.Handle
// serves) run at once on a link; one more is answered with an error and
// not run.
const inflightMax = 64

// controlMax of the link's own requests from the peer (control) run at
// once, apart from the peer's work, so 64 of its work running here do not
// refuse a ping, a peer list or a stream open. hello takes no slot.
const controlMax = 16

// control is the link's own request types: they count against controlMax,
// not inflightMax.
var control = map[string]bool{ReqPing: true, ReqPeerList: true, ReqFwdOpen: true, ReqStreamOpen: true}

// runsAgain: a request of this type sent again (after a path change) is
// run again rather than answered from the reply cache; it answers the
// state now and changes nothing. fwd.open, st.open and the peer's work
// must not run twice, so their replies are kept.
func runsAgain(typ string) bool { return typ == ReqHello || typ == ReqPing || typ == ReqPeerList }

type call struct {
	frame []byte
	ch    chan Envelope
}

// Link is the authenticated, sealed relationship with one paired dund. It
// is one logical link over at most one live path at a time: a better path
// replaces the current one without losing requests, and a link whose path
// dropped waits (Config.Linger) for a redial before it closes. Its ids
// (sid, peerSID) are each side's, from the handshake: a peer that restarts
// has a new one, and gets a new Link.
type Link struct {
	m            *Manager
	key          string // the peer's key, base64: its identity in peers.json
	pub          ed25519.PublicKey
	sid, peerSID []byte

	mu       sync.Mutex
	cur      *path
	paths    map[*path]bool
	lost     []byte // the id of the last current path that dropped
	next     uint64
	calls    map[uint64]*call
	inflight map[uint64]bool // the peer's requests running here: true for control
	work     int             // of inflight, the peer's work (inflightMax)
	ctl      int             // of inflight, control (controlMax)
	answered map[uint64]Envelope
	order    []uint64
	floor    uint64 // ids up to here are forgotten
	hello    *Hello
	heard    chan struct{} // closed at the peer's first hello
	ready    chan struct{} // closed when the peer answered this side's hello (Ready)
	helloed  bool          // the helloer runs (from the first attach)
	helloDue chan struct{} // a hello to say (cap 1): the helloer's wake
	linger   *time.Timer
	err      error

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

func newLink(m *Manager, pub ed25519.PublicKey, sid, peerSID []byte) *Link {
	ctx, cancel := context.WithCancel(m.ctx)
	return &Link{m: m, key: keyString(pub), pub: pub, sid: sid, peerSID: peerSID,
		paths: map[*path]bool{}, calls: map[uint64]*call{}, inflight: map[uint64]bool{}, answered: map[uint64]Envelope{},
		ctx: ctx, cancel: cancel, done: make(chan struct{}), heard: make(chan struct{}), ready: make(chan struct{}), helloDue: make(chan struct{}, 1)}
}

// Done is closed when the link goes down for good.
func (l *Link) Done() <-chan struct{} { return l.done }

// Peer is the peer's record as it is now (its local name).
func (l *Link) Peer() Peer {
	p, _ := l.m.peerByKey(l.key)
	return p
}

// Remote is the peer's hello; nil before it has said one.
func (l *Link) Remote() *Hello {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.hello
}

// Ready is closed when the link is usable: the peer answered this side's
// hello. The answer is the peer's hello, so from then on each side has the
// other's. It stays closed across path changes; a link that closes before
// it is ready leaves it open, so a waiter selects on Done as well.
func (l *Link) Ready() <-chan struct{} { return l.ready }

func (l *Link) isReady() bool {
	select {
	case <-l.ready:
		return true
	default:
		return false
	}
}

// waitReady returns when the link is ready; an error when it closes first
// or ctx ends.
func (l *Link) waitReady(ctx context.Context) error {
	select {
	case <-l.ready:
		return nil
	case <-l.done:
		return ErrLinkClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// markReady closes Ready, once; true the first time.
func (l *Link) markReady() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.isReady() {
		return false
	}
	close(l.ready)
	return true
}

// Up: the link is ready and a path carries it now.
func (l *Link) Up() bool { return l.isReady() && l.hasPath() }

// hasPath: a path carries the link now, ready or not (the keeper's
// question: is there a path to better).
func (l *Link) hasPath() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cur != nil
}

// PathKind is the current path's candidate kind; "" with none.
func (l *Link) PathKind() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cur == nil {
		return ""
	}
	return l.cur.kind
}

// Version is the protocol version the two use; 0 before hello, or when
// they share none.
func (l *Link) Version() int {
	h := l.Remote()
	if h == nil {
		return 0
	}
	v, _ := negotiate(l.m.protoMin, l.m.protoMax, h.Min, h.Max)
	return v
}

// NeedsUpgrade is which side must upgrade ("this" or "peer"); "" when the
// two share a version (or the peer has not said hello).
func (l *Link) NeedsUpgrade() string {
	h := l.Remote()
	if h == nil {
		return ""
	}
	_, older := negotiate(l.m.protoMin, l.m.protoMax, h.Min, h.Max)
	return older
}

func (l *Link) upgradeErr() error {
	switch l.NeedsUpgrade() {
	case "this":
		return fmt.Errorf("%w: upgrade dun on this dund (%s)", ErrNeedsUpgrade, l.m.Name())
	case "peer":
		return fmt.Errorf("%w: upgrade dun on %s", ErrNeedsUpgrade, l.Peer().Name)
	}
	return nil
}

// Serves: the link is ready and the peer said it serves typ.
func (l *Link) Serves(typ string) bool {
	if !l.isReady() {
		return false
	}
	h := l.Remote()
	return h != nil && slices.Contains(h.Caps, typ)
}

// setHello keeps h as the peer's hello, unless the one kept is newer
// (Hello.Gen); false when it is not kept.
func (l *Link) setHello(h Hello) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hello == nil {
		close(l.heard)
	} else if h.Gen != 0 && h.Gen < l.hello.Gen {
		return false
	}
	l.hello = &h
	return true
}

// attach adds p to the link; it becomes the current path when it is
// better than the one there (better), and the loser is drained and closed.
// Requests still unanswered are sent again on a new current path.
func (l *Link) attach(p *path) bool {
	l.mu.Lock()
	if l.ctx.Err() != nil {
		l.mu.Unlock()
		return false
	}
	l.paths[p] = true
	if l.linger != nil {
		l.linger.Stop()
		l.linger = nil
	}
	var old *path
	switched := l.cur == nil || better(p, l.cur)
	var resend [][]byte
	if switched {
		old, l.cur = l.cur, p
		ids := make([]uint64, 0, len(l.calls))
		for id := range l.calls {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			resend = append(resend, l.calls[id].frame)
		}
	}
	hello := !l.helloed
	l.helloed = true
	l.mu.Unlock()
	go l.read(p)
	go l.pinger(p)
	if switched {
		for _, b := range resend {
			if err := p.send(b); err != nil {
				l.pathDown(p)
				break
			}
		}
		if old != nil {
			l.retire(old)
		}
	} else {
		l.retire(p)
	}
	if hello {
		go l.helloer()
		l.sayHello()
	}
	l.m.changed()
	return true
}

// retire drains p: it says link.drain, and closes p once the other side
// says the same, or after a few seconds.
func (l *Link) retire(p *path) {
	b, _ := json.Marshal(Envelope{Type: linkDrain})
	_ = p.send(b)
	go func() {
		t := time.NewTimer(drainWait)
		defer t.Stop()
		select {
		case <-p.drained:
		case <-p.done:
		case <-t.C:
		}
		l.pathDown(p)
	}()
}

// pathDown takes p off the link. With no current path left the link waits
// for a redial (Config.Linger), then closes.
func (l *Link) pathDown(p *path) {
	p.close()
	l.mu.Lock()
	if !l.paths[p] {
		l.mu.Unlock()
		return
	}
	delete(l.paths, p)
	wasCur := l.cur == p
	if wasCur {
		l.cur, l.lost = nil, p.id
		if l.linger == nil && l.ctx.Err() == nil {
			l.linger = time.AfterFunc(l.m.linger, func() {
				l.mu.Lock()
				up := l.cur != nil
				l.mu.Unlock()
				if !up {
					l.close(ErrLinkClosed)
				}
			})
		}
	}
	l.mu.Unlock()
	if wasCur {
		l.m.changed()
		l.m.wake(l.key)
	}
}

// lostPath is the id of the path that dropped, while none replaced it.
func (l *Link) lostPath() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cur != nil {
		return nil
	}
	return l.lost
}

// read reads p until it fails. A frame that does not open (unsealed,
// tampered, replayed, reordered) ends the path.
func (l *Link) read(p *path) {
	deadline := 2*l.m.pingEvery + writeWait
	for {
		_ = p.conn.SetReadDeadline(time.Now().Add(deadline))
		f, err := p.conn.ReadMsg()
		if err != nil {
			l.pathDown(p)
			return
		}
		pt, err := p.rx.open(f)
		if err != nil {
			l.m.logf("peer %s: %v", l.Peer().Name, err)
			l.pathDown(p)
			return
		}
		if tap := l.m.tap.Load(); tap != nil {
			(*tap)(pt)
		}
		var e Envelope
		if err := json.Unmarshal(pt, &e); err != nil {
			l.pathDown(p)
			return
		}
		l.dispatch(p, e)
	}
}

func (l *Link) dispatch(p *path, e Envelope) {
	switch {
	case e.Re != 0:
		l.mu.Lock()
		c := l.calls[e.Re]
		if c != nil && !e.More {
			delete(l.calls, e.Re)
		}
		l.mu.Unlock()
		if c != nil {
			select {
			case c.ch <- e:
			default:
			}
		}
	case e.ID != 0 && e.Type == ReqHello:
		l.helloReq(e)
	case e.ID != 0:
		ctl := control[e.Type]
		l.mu.Lock()
		if _, ok := l.inflight[e.ID]; ok { // sent again on a new path: it is being answered
			l.mu.Unlock()
			return
		}
		if r, ok := l.answered[e.ID]; ok { // answered: the reply was lost with a path
			l.mu.Unlock()
			_ = l.writeEnv(r)
			return
		}
		if e.ID <= l.floor && !runsAgain(e.Type) {
			l.mu.Unlock()
			_ = l.writeEnv(Envelope{Re: e.ID, Error: "this request's reply is no longer kept"})
			return
		}
		switch { // refused, not run: not kept as answered
		case ctl && l.ctl >= controlMax:
			l.mu.Unlock()
			_ = l.writeEnv(Envelope{Re: e.ID, Error: fmt.Sprintf("%d of your link requests (ping, peer list, opens) are running here: try again when one is done", controlMax)})
			return
		case !ctl && l.work >= inflightMax:
			l.mu.Unlock()
			_ = l.writeEnv(Envelope{Re: e.ID, Error: fmt.Sprintf("%d requests from you are running here: try again when one is done", inflightMax)})
			return
		}
		l.inflight[e.ID] = ctl
		if ctl {
			l.ctl++
		} else {
			l.work++
		}
		l.mu.Unlock()
		go l.answer(e)
	default:
		switch e.Type {
		case linkDrain:
			p.drainOnce.Do(func() { close(p.drained) })
		case linkPing:
		case fwdData, fwdClose:
			l.m.fwdNotice(l, e)
		case stData, stClose:
			l.m.stNotice(l, e)
		}
	}
}

func (l *Link) pinger(p *path) {
	t := time.NewTicker(l.m.pingEvery)
	defer t.Stop()
	b, _ := json.Marshal(Envelope{Type: linkPing})
	for {
		select {
		case <-p.done:
			return
		case <-t.C:
			if err := p.send(b); err != nil {
				l.pathDown(p)
				return
			}
		}
	}
}

// writeEnv sends e on the current path.
func (l *Link) writeEnv(e Envelope) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	l.mu.Lock()
	p := l.cur
	l.mu.Unlock()
	if p == nil {
		return errNoPath
	}
	if err := p.send(b); err != nil {
		l.pathDown(p)
		return err
	}
	return nil
}

// notify sends a notice.
func (l *Link) notify(typ string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return l.writeEnv(Envelope{Type: typ, Body: b})
}

// Call sends a request and waits for its reply's body. The request stays
// the link's until answered: a path that drops loses nothing, since the
// next path sends it again with the same id. Every request but hello
// waits for Ready; then only what the peer serves goes, and nothing goes
// to a peer that shares no version.
func (l *Link) Call(ctx context.Context, typ string, body any) (json.RawMessage, error) {
	if typ != ReqHello {
		if err := l.waitReady(ctx); err != nil {
			return nil, err
		}
		if err := l.upgradeErr(); err != nil {
			return nil, err
		}
		if h := l.Remote(); h != nil && !slices.Contains(h.Caps, typ) {
			return nil, fmt.Errorf("%w: %s does not serve %s (build %s)", ErrNotServed, l.Peer().Name, typ, h.Build)
		}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	ch := make(chan Envelope, 1)
	l.mu.Lock()
	if l.ctx.Err() != nil {
		l.mu.Unlock()
		return nil, ErrLinkClosed
	}
	l.next++
	id := l.next
	frame, err := json.Marshal(Envelope{ID: id, Type: typ, Body: b})
	if err != nil {
		l.mu.Unlock()
		return nil, err
	}
	l.calls[id] = &call{frame: frame, ch: ch}
	p := l.cur
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.calls, id)
		l.mu.Unlock()
	}()
	if p != nil {
		if err := p.send(frame); err != nil {
			l.pathDown(p) // kept: the next path sends it
		}
	}
	select {
	case r := <-ch:
		if r.Error != "" {
			return nil, errors.New(r.Error)
		}
		return r.Body, nil
	case <-l.done:
		return nil, ErrLinkClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// sayHello has the link's helloer say this side's hello as it is now.
// One hello is in flight per link at a time: asked while one is, the
// helloer drops that one and says the newer at once. Asked before the
// first attach, it is said then.
func (l *Link) sayHello() {
	select {
	case l.helloDue <- struct{}{}:
	default: // one is due already: it is made when it is sent
	}
}

// errSuperseded: a newer hello is due; the one in flight was dropped.
var errSuperseded = errors.New("a newer hello is due")

// helloer is the link's one hello sender, from its first attach until it
// closes. The first answer makes the link Ready. A hello asked for while
// one is in flight supersedes it at once, without waiting for its answer:
// that answer may be lost with a dead path, and the newer hello may be
// what names the path to move to. A hello refused or failed (the peer's
// error, a bad answer) is logged and said again after the manager's
// backoff, or at once when a newer is asked for: until one is answered the
// peer has an old name or old candidates, and the link is not Ready.
func (l *Link) helloer() {
	var retry <-chan time.Time
	var t *time.Timer
	for n := 0; ; {
		select {
		case <-l.helloDue:
		case <-retry:
		case <-l.ctx.Done():
			return
		}
		if t != nil {
			t.Stop()
			t, retry = nil, nil
		}
		err := l.helloOnce()
		switch {
		case err == nil:
			n = 0
		case errors.Is(err, errSuperseded):
			l.sayHello()
		case l.ctx.Err() != nil:
			return
		default:
			d := l.m.backoff(n)
			n++
			l.m.logf("peer %s: hello: %v; said again in %s", l.Peer().Name, err, d)
			t = time.NewTimer(d) // the retry's pace, not a wait for an event
			retry = t.C
		}
	}
}

// helloOnce says this side's hello and keeps the answer, the peer's hello.
// A newer hello asked for meanwhile drops this one (errSuperseded): its
// call leaves l.calls before the next is made, and a late answer to it
// finds no call.
func (l *Link) helloOnce() error {
	ctx, cancel := context.WithCancel(l.ctx)
	defer cancel()
	type result struct {
		b   json.RawMessage
		err error
	}
	ch := make(chan result, 1)
	go func() {
		b, err := l.Call(ctx, ReqHello, l.m.hello())
		ch <- result{b, err}
	}()
	var r result
	select {
	case r = <-ch:
	case <-l.helloDue:
		cancel()
		<-ch
		return errSuperseded
	}
	if r.err != nil {
		return r.err
	}
	var h Hello
	if err := json.Unmarshal(r.b, &h); err != nil {
		return fmt.Errorf("its answer: %w", err)
	}
	if l.setHello(h) {
		l.m.gotHello(l)
	}
	if l.markReady() {
		l.m.changed()
		l.m.wakeAll() // a ready link may be a hub to a peer that had none
	}
	return nil
}

// helloReq is the peer's hello, in the read loop: it is kept before the
// next frame is read, so a request the peer sent after it finds it. The
// reply goes from a goroutine. A hello takes no inflight slot and its
// reply is not kept: one sent again is answered with the hello as it is
// then.
func (l *Link) helloReq(e Envelope) {
	var h Hello
	if err := json.Unmarshal(e.Body, &h); err != nil {
		go func() { _ = l.writeEnv(Envelope{Re: e.ID, Error: "hello: " + err.Error()}) }()
		return
	}
	kept := l.setHello(h)
	go func() {
		r := Envelope{Re: e.ID}
		r.Body, _ = json.Marshal(l.m.hello())
		_ = l.writeEnv(r) // no path: the peer sends it again on the next
		if kept {
			l.m.gotHello(l)
		}
	}()
}

// answer runs a request's handler and replies; the reply is kept for a
// request sent again, unless its type runs again (runsAgain).
func (l *Link) answer(e Envelope) {
	r := Envelope{Re: e.ID}
	res, err := l.handle(e)
	if err == nil {
		r.Body, err = json.Marshal(res)
	}
	if err != nil {
		r.Body, r.Error = nil, err.Error()
	}
	l.mu.Lock()
	if l.inflight[e.ID] {
		l.ctl--
	} else {
		l.work--
	}
	delete(l.inflight, e.ID)
	if !runsAgain(e.Type) {
		l.answered[e.ID] = r
		l.order = append(l.order, e.ID)
		for len(l.order) > replyKeep {
			old := l.order[0]
			l.order = l.order[1:]
			delete(l.answered, old)
			l.floor = maxU(l.floor, old)
		}
	}
	l.mu.Unlock()
	_ = l.writeEnv(r) // no path: kept (or run again), and sent when the request comes again
}

func maxU(a, b uint64) uint64 {
	if a > b {
		return a
	}
	return b
}

// handle runs a request but hello (helloReq): until the peer has said
// hello it waits, and while the two share no version it is refused.
func (l *Link) handle(e Envelope) (any, error) {
	// Each request is answered on its own goroutine, so one the peer sent
	// after its hello can be handled before that hello is, and an older
	// build sends requests without waiting for its hello's answer: wait
	// for the peer's hello, until the link closes. Only the peer's hello
	// is needed here (its version and caps), not Ready, which is this
	// side's hello answered.
	select {
	case <-l.heard:
	case <-l.ctx.Done():
		return nil, l.ctx.Err()
	}
	if err := l.upgradeErr(); err != nil {
		return nil, err
	}
	h := l.m.handler(e.Type)
	if h == nil {
		return nil, fmt.Errorf("unknown request %q", e.Type)
	}
	return h(l.ctx, l, e.Body)
}

// close ends the link once; err is why (nil: asked to).
func (l *Link) close(err error) {
	l.once.Do(func() {
		l.mu.Lock()
		l.err = err
		paths := make([]*path, 0, len(l.paths))
		for p := range l.paths {
			paths = append(paths, p)
		}
		l.paths, l.cur = map[*path]bool{}, nil
		if l.linger != nil {
			l.linger.Stop()
		}
		l.mu.Unlock()
		l.cancel()
		for _, p := range paths {
			p.close()
		}
		close(l.done)
		l.m.fwdLinkDown(l)
		l.m.stLinkDown(l)
		l.m.linkDown(l)
	})
}

// Close takes the link down.
func (l *Link) Close() { l.close(nil) }
