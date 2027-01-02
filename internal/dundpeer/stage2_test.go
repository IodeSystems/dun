package dundpeer

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/std/testwait"
)

// ── helpers ────────────────────────────────────────────────────────

// memPipe is two Conns joined in memory.
func memPipe() (Conn, Conn) {
	qa, qb := newMsgQueue(1024), newMsgQueue(1024)
	return &memConn{in: qa, out: qb, name: "mem-a"}, &memConn{in: qb, out: qa, name: "mem-b"}
}

type memConn struct {
	in, out *msgQueue
	name    string
}

func (c *memConn) ReadMsg() ([]byte, error) { return c.in.read() }
func (c *memConn) WriteMsg(b []byte) error {
	if !c.out.put(append([]byte(nil), b...)) {
		return errors.New("pipe closed")
	}
	return nil
}
func (c *memConn) SetReadDeadline(t time.Time) error { c.in.setDeadline(t); return nil }
func (c *memConn) RemoteAddr() string                { return c.name }
func (c *memConn) Close() error {
	c.in.close(errors.New("pipe closed"))
	c.out.close(errors.New("pipe closed"))
	return nil
}

func (d *testDund) setCands(cs ...Candidate) {
	d.cands.Store(&cs)
	d.m.NetworkChanged()
}

// listenAgain is a second listener on d: another path to it.
func (d *testDund) listenAgain() string {
	d.t.Helper()
	d2 := &testDund{t: d.t, m: d.m}
	d2.listen("127.0.0.1:0")
	return d2.addr
}

func linkOf(m *Manager, name string) *Link {
	l := m.Link(name)
	if l == nil || !l.Up() {
		return nil
	}
	return l
}

func curPath(l *Link) *path {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cur
}

func pathCount(l *Link) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.paths)
}

// sealedDial is a's side of a fresh path to b, run by hand: a's manager is
// closed first, so the path is the test's to drive.
func sealedDial(t *testing.T, a, b *testDund) (Conn, *hsOut) {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial("ws://"+b.addr+"/peer", nil)
	if err != nil {
		t.Fatal(err)
	}
	c := WSConn(ws, b.addr)
	h, err := a.m.dialHS(c, dialOpts{addr: b.addr, kind: KindTunnel})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, h
}

func sealedReq(p *path, id uint64, typ string, body any) []byte {
	b, _ := json.Marshal(body)
	e, _ := json.Marshal(Envelope{ID: id, Type: typ, Body: b})
	return p.tx.seal(e)
}

// readReply reads sealed frames until the reply to id; an error when the
// other side closes first.
func readReply(t testing.TB, c Conn, p *path, id uint64) (Envelope, error) {
	for {
		_ = c.SetReadDeadline(testwait.Deadline(t))
		f, err := c.ReadMsg()
		if err != nil {
			return Envelope{}, err
		}
		pt, err := p.rx.open(f)
		if err != nil {
			return Envelope{}, err
		}
		var e Envelope
		_ = json.Unmarshal(pt, &e)
		if e.Re == id {
			return e, nil
		}
	}
}

// ── sealing ────────────────────────────────────────────────────────

func TestSealedLinkRefusesBadFrames(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pairLinked(t, a, b)
	a.m.Close()
	hello := a.m.hello()

	// A sealed request is answered, sealed.
	c, h := sealedDial(t, a, b)
	if err := c.WriteMsg(sealedReq(h.path, 1, ReqHello.Name(), hello)); err != nil {
		t.Fatal(err)
	}
	if r, err := readReply(t, c, h.path, 1); err != nil || r.Error != "" {
		t.Fatalf("a sealed hello: %+v %v", r, err)
	}
	ping := sealedReq(h.path, 2, ReqPing.Name(), nil)
	if err := c.WriteMsg(ping); err != nil {
		t.Fatal(err)
	}
	if r, err := readReply(t, c, h.path, 2); err != nil || !strings.Contains(string(r.Body), "pong") {
		t.Fatalf("a sealed ping: %+v %v", r, err)
	}

	cases := map[string]func(c Conn, p *path){
		"unsealed": func(c Conn, p *path) {
			e, _ := json.Marshal(Envelope{ID: 2, Type: ReqPing.Name()})
			c.WriteMsg(e)
		},
		"tampered": func(c Conn, p *path) {
			f := sealedReq(p, 2, ReqPing.Name(), nil)
			f[len(f)-3] ^= 1
			c.WriteMsg(f)
		},
		"replayed": func(c Conn, p *path) {
			f := sealedReq(p, 2, ReqPing.Name(), nil)
			c.WriteMsg(f)
			if r, err := readReply(t, c, p, 2); err != nil || r.Error != "" {
				t.Errorf("the first copy: %+v %v", r, err)
			}
			c.WriteMsg(f)
		},
		"reordered": func(c Conn, p *path) {
			f1 := sealedReq(p, 2, ReqPing.Name(), nil)
			f2 := sealedReq(p, 3, ReqPing.Name(), nil)
			c.WriteMsg(f2)
			c.WriteMsg(f1)
		},
		"reflected": func(c Conn, p *path) {
			// b's own direction: sealed with the key for b → a.
			e, _ := json.Marshal(Envelope{ID: 2, Type: ReqPing.Name()})
			rx := *p.rx // a copy: the test still reads b's frames with p.rx
			c.WriteMsg(rx.seal(e))
		},
	}
	for name, bad := range cases {
		t.Run(name, func(t *testing.T) {
			c, h := sealedDial(t, a, b)
			if err := c.WriteMsg(sealedReq(h.path, 1, ReqHello.Name(), hello)); err != nil {
				t.Fatal(err)
			}
			if _, err := readReply(t, c, h.path, 1); err != nil {
				t.Fatal(err)
			}
			bad(c, h.path)
			// b closes the path; no reply to the bad frame comes.
			for {
				_ = c.SetReadDeadline(testwait.Deadline(t))
				f, err := c.ReadMsg()
				if err != nil {
					if strings.Contains(err.Error(), "deadline") || strings.Contains(err.Error(), "timeout") {
						t.Fatal("b kept the path open")
					}
					return
				}
				pt, err := h.path.rx.open(f)
				if err != nil {
					t.Fatal(err)
				}
				var e Envelope
				_ = json.Unmarshal(pt, &e)
				if e.Re >= 2 { // (the replayed case read its first copy's reply already)
					t.Fatalf("b answered the %s frame: %s", name, pt)
				}
			}
		})
	}
}

// A hello's reply is not kept: the same id sent again (as after a path
// change) is answered with the hello as it is then, a newer gen, not the
// reply kept for the first (e1fc3ba9's echo got a kept hello reply).
func TestHelloReplyIsNotKept(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pairLinked(t, a, b)
	a.m.Close()
	c, h := sealedDial(t, a, b)
	var gens []uint64
	for range 2 {
		if err := c.WriteMsg(sealedReq(h.path, 1, ReqHello.Name(), a.m.hello())); err != nil {
			t.Fatal(err)
		}
		r, err := readReply(t, c, h.path, 1)
		if err != nil || r.Error != "" {
			t.Fatalf("hello: %+v %v", r, err)
		}
		var bh Hello
		if err := json.Unmarshal(r.Body, &bh); err != nil {
			t.Fatal(err)
		}
		gens = append(gens, bh.Gen)
	}
	if gens[1] <= gens[0] {
		t.Fatalf("the second hello of id 1 got gen %d after %d: a kept reply", gens[1], gens[0])
	}
}

// A change while a hello is in flight drops that one and says the newer at
// once, without waiting for an answer that may be lost with a dead path
// (TestNetworkChangeLosesNoRequest: the hello that names the new path must
// not wait behind one whose answer went into the hole). The test is the
// peer, on a sealed path by hand, and never answers b's first hello.
func TestNewerHelloSupersedesOneInFlight(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pairLinked(t, a, b)
	a.m.Close()
	c, h := sealedDial(t, a, b)
	next := func() (Envelope, Hello) { // b's next hello request
		t.Helper()
		for {
			_ = c.SetReadDeadline(testwait.Deadline(t))
			f, err := c.ReadMsg()
			if err != nil {
				t.Fatal(err)
			}
			pt, err := h.path.rx.open(f)
			if err != nil {
				t.Fatal(err)
			}
			var e Envelope
			_ = json.Unmarshal(pt, &e)
			if e.Type == ReqHello.Name() && e.ID != 0 {
				var bh Hello
				_ = json.Unmarshal(e.Body, &bh)
				return e, bh
			}
		}
	}
	first, _ := next()
	if err := b.m.SetName("basalt-2"); err != nil {
		t.Fatal(err)
	}
	again, bh := next()
	if again.ID == first.ID || bh.Name != "basalt-2" {
		t.Fatalf("after the change b said hello %d as %q; the first was %d", again.ID, bh.Name, first.ID)
	}
	l := b.m.Link("anvil")
	body, _ := json.Marshal(a.m.hello())
	f, _ := json.Marshal(Envelope{Re: again.ID, Body: body})
	if err := c.WriteMsg(h.path.tx.seal(f)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-l.Ready():
	case <-l.Done():
		t.Fatal("b's link closed")
	case <-testwait.After(t):
		t.Fatal("b's link did not become ready with its newer hello answered")
	}
}

// A hello the peer refuses is said again (after the backoff, its reason
// logged), and the link is Ready only once one is answered. The test is
// the peer, on a sealed path by hand: it refuses b's first hello as an
// older build with its inflight cap full would.
func TestRefusedHelloIsSaidAgain(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pairLinked(t, a, b)
	a.m.Close()
	c, h := sealedDial(t, a, b)
	next := func() Envelope { // b's next hello request
		t.Helper()
		for {
			_ = c.SetReadDeadline(testwait.Deadline(t))
			f, err := c.ReadMsg()
			if err != nil {
				t.Fatal(err)
			}
			pt, err := h.path.rx.open(f)
			if err != nil {
				t.Fatal(err)
			}
			var e Envelope
			_ = json.Unmarshal(pt, &e)
			if e.Type == ReqHello.Name() && e.ID != 0 {
				return e
			}
		}
	}
	reply := func(e Envelope) {
		t.Helper()
		b, _ := json.Marshal(e)
		if err := c.WriteMsg(h.path.tx.seal(b)); err != nil {
			t.Fatal(err)
		}
	}
	first := next()
	reply(Envelope{Re: first.ID, Error: fmt.Sprintf("%d requests from you are running here: try again when one is done", inflightMax)})
	again := next()
	if again.ID == first.ID {
		t.Fatalf("the hello said again has the refused one's id %d", first.ID)
	}
	l := b.m.Link("anvil")
	if l == nil || l.isReady() {
		t.Fatalf("b's link is ready with its hello refused: %v", l)
	}
	body, _ := json.Marshal(a.m.hello())
	reply(Envelope{Re: again.ID, Body: body})
	select {
	case <-l.Ready():
	case <-l.Done():
		t.Fatal("b's link closed")
	case <-testwait.After(t):
		t.Fatal("b's link did not become ready after its hello was answered")
	}
}

// A dund of this build links with a peer that speaks the wire as it was
// before Ready, a control plane and the helloer (docs/decisions.md "The
// peer link: Ready, a control plane, one hello sender"): the test is that
// peer, by hand on a sealed path. It sends a request before its hello (an
// older build does not wait), then a hello with no gen; it answers b's
// hello, a plain peer.hello request, with a gen-less hello, and serves b's
// call. b answers the early request once the hello is in, becomes Ready,
// and its call reaches the test. Every frame b sends is one the old wire
// has: a reply, peer.hello, link.ping, or the call.
func TestPeerOnTheUnchangedWireLinks(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pairLinked(t, a, b)
	a.m.Close()
	c, h := sealedDial(t, a, b)
	old := a.m.hello()
	old.Gen = 0
	old.Caps = append(old.Caps, "test.echo")
	send := func(e Envelope) {
		t.Helper()
		f, _ := json.Marshal(e)
		if err := c.WriteMsg(h.path.tx.seal(f)); err != nil {
			t.Fatal(err)
		}
	}
	hello, _ := json.Marshal(old)
	send(Envelope{ID: 1, Type: ReqPing.Name()})
	send(Envelope{ID: 2, Type: ReqHello.Name(), Body: hello})

	res := make(chan error, 1)
	var pong, helloed, answered, served bool
	for !(pong && helloed && answered && served) {
		_ = c.SetReadDeadline(testwait.Deadline(t))
		f, err := c.ReadMsg()
		if err != nil {
			t.Fatalf("b's frames ended (pong %v, hello %v, b's hello answered %v, call served %v): %v", pong, helloed, answered, served, err)
		}
		pt, err := h.path.rx.open(f)
		if err != nil {
			t.Fatal(err)
		}
		var e Envelope
		if err := json.Unmarshal(pt, &e); err != nil {
			t.Fatal(err)
		}
		switch {
		case e.Re == 1:
			if e.Error != "" || !strings.Contains(string(e.Body), "pong") {
				t.Fatalf("the ping sent before the hello: %s", pt)
			}
			pong = true
		case e.Re == 2:
			var bh Hello
			if e.Error != "" || json.Unmarshal(e.Body, &bh) != nil || bh.Name != "basalt" {
				t.Fatalf("the gen-less hello: %s", pt)
			}
			helloed = true
		case e.Re != 0:
			t.Fatalf("a reply to nothing the test sent: %s", pt)
		case e.Type == ReqHello.Name() && e.ID != 0:
			l := b.m.Link("anvil")
			if l == nil || l.isReady() {
				t.Fatalf("b's link before its hello is answered: %v", l)
			}
			go func() {
				body, err := testEcho.Call(context.Background(), l, "hi")
				if err == nil && body != "hi" {
					err = errors.New("reply " + body)
				}
				res <- err
			}()
			send(Envelope{Re: e.ID, Body: hello})
			answered = true
		case e.Type == "test.echo" && e.ID != 0:
			if !answered {
				t.Fatal("b called before its hello was answered")
			}
			send(Envelope{Re: e.ID, Body: e.Body})
			served = true
		case e.Type == linkPing && e.ID == 0:
		default:
			t.Fatalf("a frame the old wire does not have: %s", pt)
		}
	}
	if err := recvErr(t, res); err != nil {
		t.Fatalf("b's call to the old peer: %v", err)
	}
}

// x25519Of is the X25519 key an ed25519 private key converts to (what an
// attacker holding the identity key would try).
func x25519Of(k ed25519.PrivateKey) *ecdh.PrivateKey {
	h := sha512.Sum512(k.Seed())
	p, _ := ecdh.X25519().NewPrivateKey(h[:32])
	return p
}

// The link's keys come from ephemeral keys that are dropped after the
// handshake: a recorded path does not open with the identity keys and
// everything public about the handshake.
func TestForwardSecrecy(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pairLinked(t, a, b)
	a.m.Close()
	c, h := sealedDial(t, a, b)
	_ = c
	rec := sealedReq(h.path, 1, ReqHello.Name(), a.m.hello()) // the recording

	// The attacker has both identity keys (as X25519, the only way they
	// could take part in a key exchange) and the frame; the link's keys
	// needed the ephemeral private keys, which no one kept.
	ka, kb := a.m.id.Key, b.m.id.Key
	pubs := [][]byte{x25519Of(ka).PublicKey().Bytes(), x25519Of(kb).PublicKey().Bytes()}
	privs := []*ecdh.PrivateKey{x25519Of(ka), x25519Of(kb)}
	for _, priv := range privs {
		for _, pub := range pubs {
			pk, err := ecdh.X25519().NewPublicKey(pub)
			if err != nil {
				t.Fatal(err)
			}
			shared, err := priv.ECDH(pk)
			if err != nil {
				continue
			}
			for _, guess := range []transcript{{}, {dKey: ka.Public().(ed25519.PublicKey), sKey: kb.Public().(ed25519.PublicKey)}} {
				d2s, _, _ := deriveKeys(shared, guess)
				if _, err := d2s.open(rec); err == nil {
					t.Fatal("the recording opened with identity keys alone")
				}
			}
		}
	}
	// Each path has its own keys: the same plaintext seals differently.
	_, h2 := sealedDial(t, a, b)
	rec2 := sealedReq(h2.path, 1, ReqHello.Name(), a.m.hello())
	if bytes.Equal(rec, rec2) {
		t.Fatal("two paths sealed alike")
	}
	if _, err := h2.path.rx.open(rec); err == nil {
		t.Fatal("one path's frame opened on another")
	}
}

// ── pairing through a hub ──────────────────────────────────────────

// hubTrio is a and c, each paired with hub (and not with each other).
func hubTrio(t *testing.T) (a, hub, c *testDund) {
	a, hub, c = newDund(t, "anvil"), newDund(t, "hub"), newDund(t, "cobalt")
	pair(t, a, hub)
	pair(t, c, hub)
	la := readyLink(t, a.m, "hub")
	readyLink(t, c.m, "hub")
	readyLink(t, hub.m, "anvil")
	if lc := readyLink(t, hub.m, "cobalt"); !la.Serves(ReqFwdOpen) || !lc.Serves(ReqFwdOpen) {
		t.Fatal("ready, and the hub or cobalt does not serve fwd.open")
	}
	return a, hub, c
}

func TestPairThroughHub(t *testing.T) {
	a, hub, c := hubTrio(t)
	secret := "the-payload-only-anvil-and-cobalt-read"
	c.m.Handle(echoHandler)
	c.m.helloAll()
	var mu sync.Mutex
	var seen bytes.Buffer
	tap := func(pt []byte) { mu.Lock(); seen.Write(pt); mu.Unlock() }
	hub.m.tap.Store(&tap)

	var shown Code
	var approved <-chan error
	p, err := a.m.Connect(context.Background(), "hub/cobalt", func(code Code) {
		shown = code
		approved = approveLater(t, c, code.Code) // the code c expects is the one a shows
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-approved; err != nil {
		t.Fatalf("approve on cobalt: %v", err)
	}
	if p.Name != "cobalt" || shown.Fingerprint != c.m.Fingerprint() {
		t.Fatalf("a recorded %+v, shown %+v", p, shown)
	}
	l := readyLink(t, a.m, "cobalt")
	readyLink(t, c.m, "anvil")
	if !l.Serves(testEcho) {
		t.Fatal("ready, and cobalt does not serve test.echo")
	}
	if k := l.PathKind(); k != KindHub {
		t.Fatalf("path %q", k)
	}
	body, err := testEcho.Call(context.Background(), l, secret)
	if err != nil || !strings.Contains(body, secret) {
		t.Fatalf("echo through the hub: %s %v", body, err)
	}
	// c calls a too.
	if _, err := ReqPing.Call(context.Background(), linkOf(c.m, "anvil"), struct{}{}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	all := seen.Bytes()
	mu.Unlock()
	if len(all) == 0 {
		t.Fatal("the tap saw nothing")
	}
	for _, needle := range []string{secret, base64.StdEncoding.EncodeToString([]byte(`"` + secret + `"`))} {
		if bytes.Contains(all, []byte(needle)) {
			t.Fatalf("the hub saw %q", needle)
		}
	}
	if !bytes.Contains(all, []byte(fwdData)) {
		t.Fatal("the tap did not see the forwarded frames")
	}
	// The peer is kept with the hub as its way in.
	ps, _ := LoadPeers(a.dir)
	var rec Peer
	for _, q := range ps {
		if q.Name == "cobalt" {
			rec = q
		}
	}
	if len(rec.Candidates) != 1 || rec.Candidates[0].Kind != KindHub || rec.Candidates[0].Via != linkOf(a.m, "hub").key {
		t.Fatalf("a's record of cobalt: %+v", rec)
	}
}

// relayHS runs a middle between a dialler's conn (fromA) and a dialled
// side's (toC). swap: it puts its own ephemeral keys (and nonce) in, the
// identity keys left alone, as a hub that tampers would.
func relayHS(fromA, toC Conn, swap bool) {
	rw := func(src, dst Conn, edit func(e *Envelope)) {
		for {
			b, err := src.ReadMsg()
			if err != nil {
				dst.Close()
				return
			}
			var e Envelope
			if json.Unmarshal(b, &e) == nil && e.Type != "" && edit != nil {
				edit(&e)
				b, _ = json.Marshal(e)
			}
			if dst.WriteMsg(b) != nil {
				return
			}
		}
	}
	mNonce := nonce()
	m1, _ := ephemeral()
	m2, _ := ephemeral()
	toCEdit := func(e *Envelope) {
		if !swap {
			return
		}
		switch e.Type {
		case hsOpen:
			var o hsOpenBody
			json.Unmarshal(e.Body, &o)
			o.Commit = commitment(o.HS, o.Offer, o.Name, o.Key, mNonce, m1.PublicKey().Bytes())
			e.Body, _ = json.Marshal(o)
		case hsReveal:
			var r hsRevealBody
			json.Unmarshal(e.Body, &r)
			r.Nonce, r.Eph = mNonce, m1.PublicKey().Bytes()
			e.Body, _ = json.Marshal(r)
		}
	}
	toAEdit := func(e *Envelope) {
		if swap && e.Type == hsOpen {
			var o hsOpenBody
			json.Unmarshal(e.Body, &o)
			o.Eph = m2.PublicKey().Bytes()
			e.Body, _ = json.Marshal(o)
		}
	}
	go rw(fromA, toC, toCEdit)
	go rw(toC, fromA, toAEdit)
}

func TestHubThatSwapsKeysShowsAnotherCode(t *testing.T) {
	for _, swap := range []bool{false, true} {
		a, c := newDund(t, "anvil"), newDund(t, "cobalt")
		aEnd, mA := memPipe()
		mC, cEnd := memPipe()
		relayHS(mA, mC, swap)
		go c.m.Accept(cEnd, "via a hub")
		var approveErr error
		var approved <-chan error
		_, err := a.m.dialHS(aEnd, dialOpts{addr: "via a hub", kind: KindHub, pair: true, onCode: func(code Code) {
			if !swap {
				approved = approveLater(t, c, code.Code)
				return
			}
			_, approveErr = c.m.Approve(code.Code)
			if approveErr != nil {
				aEnd.Close()
			}
		}})
		if !swap {
			if err != nil {
				t.Fatalf("an honest middle: %v", err)
			}
			if err := <-approved; err != nil {
				t.Fatalf("an honest middle: approve: %v", err)
			}
			continue
		}
		if !errors.Is(approveErr, ErrWrongCode) {
			t.Fatalf("a middle that swaps the ephemeral keys: the code a shows was accepted by c (%v)", approveErr)
		}
		if err == nil {
			t.Fatal("the swapped handshake linked")
		}
		if ps := c.m.Peers(); len(ps) != 0 {
			t.Fatalf("c paired: %+v", ps)
		}
	}
}

func TestHubRefusesUnpaired(t *testing.T) {
	a, hub, c := hubTrio(t)
	stranger := newDund(t, "stranger") // paired with nobody
	la := linkOf(a.m, "hub")
	ctx := context.Background()
	if _, err := ReqFwdOpen.Call(ctx, la, fwdOpenBody{To: keyString(stranger.m.id.Pub()), S: 999}); err == nil || !strings.Contains(err.Error(), "no peer with that key") {
		t.Fatalf("forward to a dund the hub is not paired with: %v", err)
	}
	if _, err := a.m.Connect(ctx, "hub/stranger", nil); err == nil || !strings.Contains(err.Error(), "links no peer") {
		t.Fatalf("connect through the hub to a stranger: %v", err)
	}
	// A dund the hub is not paired with cannot link to it to ask: it gets
	// only the pairing, which waits for a code typed on the hub.
	sctx, cancel := context.WithTimeout(ctx, time.Second) // testlint:timer the connect must fail: a slow one fails too, so load cannot fail the test
	defer cancel()
	if _, err := stranger.m.Connect(sctx, hub.addr, nil); err == nil {
		t.Fatal("a stranger linked to the hub without a code")
	}
	// The rate limit: fwdOpensMax a minute.
	var last error
	for range fwdOpensMax + 1 {
		_, last = ReqFwdOpen.Call(ctx, la, fwdOpenBody{To: "nobody", S: 1})
	}
	if last == nil || !strings.Contains(last.Error(), "too many") {
		t.Fatalf("past the rate limit: %v", last)
	}
	_ = c
}

// ── candidates and paths ───────────────────────────────────────────

func TestParallelDialPicksBestWorking(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pair(t, a, b)
	eventually(t, "linked over the connect address", func() bool {
		l := linkOf(a.m, "basalt")
		return l != nil && l.PathKind() == KindTunnel && l.Remote() != nil
	})
	dead := "127.0.0.1:1" // refused at once
	second := b.listenAgain()
	b.setCands(
		Candidate{Kind: KindLAN, Addr: dead, Dialable: true},
		Candidate{Kind: KindPublic, Addr: b.addr, Dialable: true},
		Candidate{Kind: KindOverlay, Addr: second, Dialable: true},
	)
	eventually(t, "a moved to the best working path", func() bool {
		l := linkOf(a.m, "basalt")
		bl := linkOf(b.m, "anvil")
		return l != nil && bl != nil && l.PathKind() == KindPublic && bl.PathKind() == KindPublic &&
			pathCount(l) == 1 && pathCount(bl) == 1
	})
	var ps []Peer
	eventually(t, "a persisted b's candidates", func() bool {
		var err error
		ps, err = LoadPeers(a.dir)
		if err != nil || len(ps) == 0 {
			return false
		}
		return len(ps[0].Candidates) == 3 && ps[0].Candidates[0].Kind == KindLAN
	})
	if len(ps[0].Candidates) != 3 || ps[0].Candidates[0].Kind != KindLAN {
		t.Fatalf("a keeps b's candidates: %+v", ps[0].Candidates)
	}
	for _, p := range a.m.Peers() {
		if p.Path != KindPublic {
			t.Fatalf("status path %q", p.Path)
		}
	}
}

func TestBothDialOneLinkRemains(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pair(t, a, b)
	a.setCands(Candidate{Kind: KindLAN, Addr: a.addr, Dialable: true})
	b.setCands(Candidate{Kind: KindLAN, Addr: b.addr, Dialable: true})
	eventually(t, "candidates known both ways", func() bool {
		pa, _ := LoadPeers(a.dir)
		pb, _ := LoadPeers(b.dir)
		return len(pa[0].Candidates) == 1 && len(pb[0].Candidates) == 1
	})
	for range 3 {
		// Both restart at once: each dials the other.
		a.hs.Close()
		b.hs.Close()
		a.m.Close()
		b.m.Close()
		a.open()
		b.open()
		a.listen(a.addr)
		b.listen(b.addr)
		lower := a.m.id.Pub()
		if bytes.Compare(b.m.id.Pub(), lower) < 0 {
			lower = b.m.id.Pub()
		}
		// Both dials race: the first handshake alone already gives one
		// path, the same on both sides, before the second dial's path has
		// attached. A single-path snapshot is therefore not settled, and
		// the second path can still retire the one Pinged. Wait for the
		// single agreed path, Ping it, then re-check that the same path
		// is still the only one on both sides; a change in between means
		// the second dial had not settled, so wait again. One deadline
		// bounds the whole thing: a link that never settles, or loses
		// its path for good, fails here. A Ping error is fatal, not
		// retried.
		deadline := testwait.Deadline(t)
		for {
			if time.Now().After(deadline) {
				t.Fatalf("no one link, one path, the same on both sides by the test's deadline")
			}
			var la, lb *Link
			var pa, pb *path
			if !testwait.Eventually(t, func() bool {
				la, lb = linkOf(a.m, "basalt"), linkOf(b.m, "anvil")
				if la == nil || lb == nil || pathCount(la) != 1 || pathCount(lb) != 1 {
					return false
				}
				pa, pb = curPath(la), curPath(lb)
				return pa != nil && pb != nil && bytes.Equal(pa.id, pb.id) && pa.kind == KindLAN && pb.kind == KindLAN
			}) {
				t.Fatalf("timed out after %s waiting for one link, one path, the same on both sides", testwait.Limit)
			}
			if _, err := ReqPing.Call(context.Background(), la, struct{}{}); err != nil {
				t.Fatal(err)
			}
			if linkOf(a.m, "basalt") == la && linkOf(b.m, "anvil") == lb &&
				pathCount(la) == 1 && pathCount(lb) == 1 &&
				curPath(la) == pa && curPath(lb) == pb && bytes.Equal(pa.id, pb.id) {
				break
			}
		}
	}
}

// holeTransport is the WebSocket transport with a switch that drops
// everything this side writes (a path that died without a word). big is
// closed at the first frame it drops of more than bigFrame bytes: the
// test's request, whose body makes it the one frame that large (a ping, a
// hello or a reply is under it).
type holeTransport struct {
	drop *atomic.Bool
	big  chan struct{}
	once *sync.Once
}

const bigFrame = 8 << 10

func (h holeTransport) Dial(ctx context.Context, c Candidate, to ed25519.PublicKey) (Conn, error) {
	conn, err := wsTransport{}.Dial(ctx, c, to)
	if err != nil {
		return nil, err
	}
	return &holeConn{Conn: conn, h: h}, nil
}

type holeConn struct {
	Conn
	h holeTransport
}

func (h *holeConn) WriteMsg(b []byte) error {
	if h.h.drop.Load() {
		if len(b) > bigFrame {
			h.h.once.Do(func() { close(h.h.big) })
		}
		return nil
	}
	return h.Conn.WriteMsg(b)
}

func TestNetworkChangeLosesNoRequest(t *testing.T) {
	hole := holeTransport{drop: &atomic.Bool{}, big: make(chan struct{}), once: &sync.Once{}}
	a := &testDund{t: t, dir: t.TempDir(), trs: map[string]Transport{KindTunnel: hole}}
	WriteName(a.dir, "anvil")
	a.open()
	a.listen("127.0.0.1:0")
	b := &testDund{t: t, dir: t.TempDir(), trs: map[string]Transport{KindTunnel: hole}}
	WriteName(b.dir, "basalt")
	b.open()
	b.listen("127.0.0.1:0")
	var runs atomic.Int32
	release := make(chan struct{})
	b.m.Handle(testSlow.Handler(func(context.Context, *Link, string) (string, error) {
		runs.Add(1)
		<-release
		return "done", nil
	}))
	// The current path may be the one b dialed in, not the one a dialed:
	// wrap inbound conns too, so the hole sees a's writes either way.
	a.m.wrapConn = func(c Conn) Conn { return &holeConn{Conn: c, h: hole} }
	pair(t, a, b)
	l := readyLink(t, a.m, "basalt")
	if !l.Serves(testSlow) {
		t.Fatal("ready, and b does not serve test.slow")
	}

	// The tunnel dies silently: a's request goes nowhere. Its body makes
	// its frame the one past bigFrame, so the hole knows it.
	hole.drop.Store(true)
	res := make(chan error, 1)
	go func() {
		body, err := testSlow.Call(context.Background(), l, strings.Repeat("x", 2*bigFrame))
		if err == nil && !strings.Contains(body, "done") {
			err = errors.New("reply " + body)
		}
		res <- err
	}()
	select {
	case <-hole.big: // the request has been sent, and the dead path did not carry it
	case err := <-res:
		t.Fatalf("the call ended before its frame went into the hole: %v", err)
	case <-testwait.After(t):
		t.Fatal("the request's frame did not reach the hole")
	}
	if runs.Load() != 0 {
		t.Fatal("the request got through a dead path")
	}
	// b's network changes: it has a LAN address now, and says so.
	lan := b.listenAgain()
	b.setCands(Candidate{Kind: KindLAN, Addr: lan, Dialable: true})
	eventually(t, "a moved to the LAN path", func() bool {
		l2 := linkOf(a.m, "basalt")
		return l2 == l && l.PathKind() == KindLAN
	})
	eventually(t, "the request ran on b", func() bool { return runs.Load() == 1 })
	close(release)
	select {
	case err := <-res:
		if err != nil {
			t.Fatal(err)
		}
	case <-testwait.After(t):
		t.Fatal("the request was lost")
	}
	if n := runs.Load(); n != 1 {
		t.Fatalf("ran %d times", n)
	}
	// The same link, the old path gone.
	eventually(t, "one path left", func() bool { return pathCount(l) == 1 })
}

func TestCandidatesFromInterfaces(t *testing.T) {
	ifs := []IfAddr{
		{"lo", netip.MustParseAddr("127.0.0.1")},
		{"eth0", netip.MustParseAddr("192.168.1.20")},
		{"eth0", netip.MustParseAddr("fe80::1")},
		{"eth1", netip.MustParseAddr("203.0.113.9")},
		{"tailscale0", netip.MustParseAddr("100.101.102.103")},
		{"tailscale0", netip.MustParseAddr("fd7a:115c:a1e0::5")},
		{"zt0", netip.MustParseAddr("10.147.17.4")},
		{"wg0", netip.MustParseAddr("10.8.0.2")},
	}
	got := map[string]string{}
	for _, c := range localCandidates([]string{"https://dund.example.com"}, []string{"0.0.0.0:20003"}, ifs) {
		got[c.Addr] = c.Kind
		if !c.Dialable {
			t.Fatalf("%+v", c)
		}
	}
	want := map[string]string{
		"192.168.1.20:20003": KindLAN, "203.0.113.9:20003": KindPublic, "100.101.102.103:20003": KindOverlay,
		"10.147.17.4:20003": KindOverlay, "10.8.0.2:20003": KindOverlay, "https://dund.example.com": KindTunnel,
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	// On "::" or "" the v6 addresses come too; loopback, none (a laptop).
	all := localCandidates(nil, []string{":20003"}, ifs)
	if len(all) != 6 {
		t.Fatalf("dual stack: %+v", all)
	}
	if cs := localCandidates(nil, []string{"127.0.0.1:20003"}, ifs); len(cs) != 0 {
		t.Fatalf("loopback announced: %+v", cs)
	}
	if cs := localCandidates(nil, nil, ifs); len(cs) != 0 {
		t.Fatalf("no listener: %+v", cs)
	}
	dir := t.TempDir()
	if _, err := EditAddresses(dir, "add", "https://x.example"); err != nil {
		t.Fatal(err)
	}
	if _, err := EditAddresses(dir, "add", "ftp://nope"); err == nil {
		t.Fatal("a bad address was kept")
	}
	if as, _ := LoadAddresses(dir); len(as) != 1 {
		t.Fatalf("%v", as)
	}
	if _, err := EditAddresses(dir, "remove", "https://x.example"); err != nil {
		t.Fatal(err)
	}
}

func TestRelayIsASeam(t *testing.T) {
	// The seam is filled (docs/multi-host.md "Relay"): a relay candidate dials like a
	// hub — through the linked relay c.Via — so it needs that link first.
	a := newDund(t, "anvil")
	_, err := a.m.transports[KindRelay].Dial(context.Background(), Candidate{Kind: KindRelay, Addr: "https://relay.example", Via: "somesuchkey"}, a.m.id.Pub())
	if err == nil || !strings.Contains(err.Error(), "not linked") {
		t.Fatal(err)
	}
}
