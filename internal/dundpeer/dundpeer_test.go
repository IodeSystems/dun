package dundpeer

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/std/testwait"
)

// testDund is one dund's peer side: its own state dir, and /peer on a real
// listener on 127.0.0.1.
type testDund struct {
	t        *testing.T
	dir      string
	m        *Manager
	addr     string
	hs       *http.Server
	now      atomic.Int64 // added to the clock, ns
	min, max int          // the protocol range; 0: the default
	cands    atomic.Pointer[[]Candidate]
	trs      map[string]Transport
	noFwd    bool
	relayURL string // bound into this dund's claim as a relay candidate
}

func newDund(t *testing.T, name string) *testDund { return newDundWith(t, name, "") }

func newDundWith(t *testing.T, name, relayURL string) *testDund {
	t.Helper()
	d := &testDund{t: t, dir: t.TempDir(), relayURL: relayURL}
	_ = os.Chmod(d.dir, 0o700) // as dund makes it; a test's dir may be 0775 (checkPerms)
	if err := WriteName(d.dir, name); err != nil {
		t.Fatal(err)
	}
	d.open()
	d.listen("127.0.0.1:0")
	return d
}

func (d *testDund) open() {
	d.t.Helper()
	m, err := Open(Config{Dir: d.dir, Build: "test", ProtoMin: d.min, ProtoMax: d.max,
		Now:       func() time.Time { return time.Now().Add(time.Duration(d.now.Load())) },
		Backoff:   func(int) time.Duration { return 20 * time.Millisecond },
		PingEvery: time.Second, Linger: 3 * time.Second, PollEvery: time.Hour, Stagger: 50 * time.Millisecond,
		NoForward: d.noFwd, Transports: d.trs, RelayURL: d.relayURL,
		Candidates: func() []Candidate {
			if p := d.cands.Load(); p != nil {
				return append([]Candidate(nil), (*p)...)
			}
			return nil
		}})
	if err != nil {
		d.t.Fatal(err)
	}
	d.m = m
	m.Start()
	d.t.Cleanup(m.Close)
}

func (d *testDund) listen(addr string) {
	d.t.Helper()
	var ln net.Listener
	var err error
	// A port just let go may take a moment to bind again.
	if !testwait.Eventually(d.t, func() bool { ln, err = net.Listen("tcp", addr); return err == nil }) {
		d.t.Fatal(err)
	}
	mux := http.NewServeMux()
	m := d.m
	mux.Handle("/peer", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { m.ServeHTTP(w, r) }))
	d.hs = &http.Server{Handler: mux}
	d.addr = ln.Addr().String()
	go d.hs.Serve(ln)
	d.t.Cleanup(func() { d.hs.Close() })
}

// restart is dund stopping and starting again on the same address.
func (d *testDund) restart() {
	d.hs.Close()
	d.m.Close()
	d.open()
	d.listen(d.addr)
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	testwait.Until(t, what, 0, f)
}

// readyLink is m's link to name once it is Ready, its own event. A link
// that closes first is passed over for the one that replaces it.
func readyLink(t *testing.T, m *Manager, name string) *Link {
	t.Helper()
	var prev *Link
	for {
		var l *Link
		eventually(t, "a link to "+name, func() bool { l = m.Link(name); return l != nil && l != prev })
		select {
		case <-l.Ready():
			return l
		case <-l.Done():
			prev = l
		case <-testwait.After(t):
			t.Fatalf("the link to %s did not become ready", name)
		}
	}
}

func state(m *Manager, name string) string {
	for _, p := range m.Peers() {
		if p.Name == name {
			return p.State
		}
	}
	return ""
}

// approveLater types code on d, as a person would: Approve waits for the
// handshake to finish, so it cannot run inside onCode. The result comes
// on the channel.
func approveLater(t *testing.T, d *testDund, code string) <-chan error {
	ch := make(chan error, 1)
	go func() {
		_, err := d.m.Approve(code)
		ch <- err
	}()
	return ch
}

// pair connects a to b and types the code on b.
func pair(t *testing.T, a, b *testDund) Peer {
	t.Helper()
	var approved <-chan error
	p, err := a.m.Connect(context.Background(), b.addr, func(c Code) {
		approved = approveLater(t, b, c.Code)
	})
	if err == nil {
		if aerr := <-approved; aerr != nil {
			t.Fatalf("approve: %v", aerr)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// pairLinked pairs a with b and waits until each side's link is Ready, so
// b's own linkUp of the pairing path is done: a test that then closes a and
// dials b by hand does not race it (a late linkUp of the pairing path made
// a new link on b that replaced the hand-dialled one, closing its path).
func pairLinked(t *testing.T, a, b *testDund) {
	t.Helper()
	p := pair(t, a, b)
	readyLink(t, a.m, p.Name)
	readyLink(t, b.m, a.m.Name())
}

func TestPairEndToEnd(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	var shown Code
	var approved <-chan error
	p, err := a.m.Connect(context.Background(), b.addr, func(c Code) {
		shown = c
		if w := b.m.Waiting(); len(w) != 1 || w[0].Name != "anvil" || w[0].Fingerprint != a.m.Fingerprint() {
			t.Errorf("waiting on b: %+v", w)
		}
		approved = approveLater(t, b, strings.ToLower(c.Code))
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-approved; err != nil {
		t.Fatalf("approve: %v", err)
	}
	if p.Name != "basalt" || !p.Dial || p.Addr != b.addr {
		t.Fatalf("a recorded %+v", p)
	}
	if len(normCode(shown.Code)) != codeLen+secretLen || shown.Name != "basalt" || shown.Fingerprint != b.m.Fingerprint() ||
		len(strings.Split(shown.Fingerprint, ":")) != 8 {
		t.Fatalf("shown %+v", shown)
	}
	eventually(t, "both connected", func() bool {
		return state(a.m, "basalt") == StateConnected && state(b.m, "anvil") == StateConnected
	})
	for _, d := range []*testDund{a, b} {
		for _, f := range []string{peersPath(d.dir), keyPath(d.dir)} {
			st, err := os.Stat(f)
			if err != nil || st.Mode().Perm() != 0o600 {
				t.Fatalf("%s: %v %v", f, st.Mode(), err)
			}
		}
	}
	bs, _ := LoadPeers(b.dir)
	if len(bs) != 1 || bs[0].Name != "anvil" || bs[0].Dial || bs[0].PubKey() == nil {
		t.Fatalf("b's peers.json: %+v", bs)
	}
	// Requests go both ways on the one connection.
	for _, c := range []struct {
		m    *Manager
		peer string
	}{{a.m, "basalt"}, {b.m, "anvil"}} {
		var l *Link
		eventually(t, "a link", func() bool { l = c.m.Link(c.peer); return l != nil && l.Remote() != nil })
		body, err := l.Call(context.Background(), ReqPing, nil)
		if err != nil || !strings.Contains(string(body), "pong") {
			t.Fatalf("ping %s: %s %v", c.peer, body, err)
		}
		if _, err := l.Call(context.Background(), "session.list", nil); !errors.Is(err, ErrNotServed) {
			t.Fatalf("unknown request: %v", err)
		}
	}
	if h := a.m.Link("basalt").Remote(); h.Name != "basalt" || h.Build != "test" || h.Min != ProtoMin || h.Max != ProtoMax || a.m.Link("basalt").Version() != ProtoMax {
		t.Fatalf("hello %+v", h)
	}
}

func TestWrongCode(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	var approved <-chan error
	_, err := a.m.Connect(context.Background(), b.addr, func(c Code) {
		wrong := "2222222222"
		if normCode(c.Code)[:codeLen] == wrong[:codeLen] {
			wrong = "3333333333"
		}
		for _, w := range []string{wrong, "222222", normCode(c.Code)[:codeLen]} { // and the old six alone
			if _, err := b.m.Approve(w); !errors.Is(err, ErrWrongCode) {
				t.Errorf("wrong code %s: %v", w, err)
			}
		}
		approved = approveLater(t, b, c.Code)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-approved; err != nil {
		t.Errorf("right code after wrong ones: %v", err)
	}
}

// The code's secret part typed wrong: the dialler refuses b's proof, and
// neither side records anything.
func TestWrongSecretPartPairsNothing(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	var approved <-chan error
	_, err := a.m.Connect(context.Background(), b.addr, func(c Code) {
		n := normCode(c.Code)
		last := byte('2')
		if n[len(n)-1] == last {
			last = '3'
		}
		approved = approveLater(t, b, n[:len(n)-1]+string(last))
	})
	if err == nil || !strings.Contains(err.Error(), "not the one shown here") {
		t.Fatalf("connect with the secret part typed wrong: %v", err)
	}
	if err := <-approved; err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("approve with the secret part wrong: %v", err)
	}
	for _, d := range []*testDund{a, b} {
		if ps, _ := LoadPeers(d.dir); len(ps) != 0 {
			t.Fatalf("%s recorded %+v", d.m.Name(), ps)
		}
	}
}

func TestExpiredCode(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	_, err := a.m.Connect(context.Background(), b.addr, func(c Code) {
		b.now.Store(int64(CodeTTL + time.Second))
		if _, err := b.m.Approve(c.Code); !errors.Is(err, ErrCodeExpired) {
			t.Errorf("expired code: %v", err)
		}
	})
	if err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("connect with an expired code: %v", err)
	}
	if ps, _ := LoadPeers(a.dir); len(ps) != 0 {
		t.Fatalf("a recorded %+v", ps)
	}
	if ps, _ := LoadPeers(b.dir); len(ps) != 0 {
		t.Fatalf("b recorded %+v", ps)
	}
}

func TestPairRateLimit(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	// Asks that are left: each counts.
	leave := func(typo bool) error {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		_, err := a.m.Connect(ctx, b.addr, func(Code) {
			if typo {
				b.m.Approve("2222222222")
				b.m.Approve("3333333333")
			}
			cancel()
		})
		return err
	}
	for i := range 3 {
		var re *RemoteError
		if err := leave(false); errors.As(err, &re) {
			t.Fatalf("ask %d refused: %v", i+1, err)
		}
	}
	// The fourth ask, and two wrong codes typed while it waits: 6 of 5.
	if err := leave(true); err == nil {
		t.Fatal("a left ask linked")
	}
	err := leave(false)
	var re *RemoteError
	if !errors.As(err, &re) || !strings.Contains(err.Error(), "too many pairing attempts") {
		t.Fatalf("over the limit: %v", err)
	}
	// The window passes.
	b.now.Store(int64(pairWindow + time.Second))
	if _, err := a.m.Connect(context.Background(), b.addr, func(c Code) { approveLater(t, b, c.Code) }); err != nil {
		t.Fatalf("after the window: %v", err)
	}
}

// rawDial is a dialler by hand, with key k, up to hs.reveal; it returns the
// transcript so far.
func rawDial(t *testing.T, addr, name string, k ed25519.PrivateKey) (Conn, transcript) {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial("ws://"+addr+"/peer", nil)
	if err != nil {
		t.Fatal(err)
	}
	c, tr, _, raw := rawHS(t, WSConn(ws, addr), name, k)
	for f := range raw { // nothing about the dialler before it authenticates
		if !slices.Contains([]string{"hs", "offer", "name", "key", "nonce", "eph"}, f) {
			t.Fatalf("the dialled side's hs.open says %s: %v", f, raw)
		}
	}
	return c, tr
}

// rawHS is rawDial's handshake on any Conn: hs.open both ways and the
// reveal. It returns the transcript, this side's ephemeral key and the
// other side's hs.open as it came.
func rawHS(t *testing.T, c Conn, name string, k ed25519.PrivateKey) (Conn, transcript, *ecdh.PrivateKey, map[string]json.RawMessage) {
	t.Helper()
	eph, _ := ephemeral()
	pub := k.Public().(ed25519.PublicKey)
	tr := transcript{hs: hsVersion, dOffer: hsOffer, dName: name, dKey: pub, dNonce: nonce(), dEph: eph.PublicKey().Bytes()}
	if err := sendMsg(c, hsOpen, hsOpenBody{HS: hsVersion, Offer: hsOffer, Name: name, Key: pub,
		Commit: commitment(hsVersion, hsOffer, name, pub, tr.dNonce, tr.dEph)}); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(testwait.Deadline(t))
	b, err := c.ReadMsg()
	if err != nil {
		t.Fatal(err)
	}
	var e Envelope
	var raw map[string]json.RawMessage
	var op hsOpenBody
	if json.Unmarshal(b, &e) != nil || e.Type != hsOpen || json.Unmarshal(e.Body, &raw) != nil || json.Unmarshal(e.Body, &op) != nil {
		t.Fatalf("not an hs.open: %s", b)
	}
	tr.sOffer, tr.sName, tr.sKey, tr.sNonce, tr.sEph = op.Offer, op.Name, op.Key, op.Nonce, op.Eph
	if err := sendMsg(c, hsReveal, hsRevealBody{Nonce: tr.dNonce, Eph: tr.dEph}); err != nil {
		t.Fatal(err)
	}
	return c, tr, eph, raw
}

func TestReplayedSignatureFails(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pairLinked(t, a, b)
	a.m.Close() // a's own link and redials out of the way
	k := a.m.id.Key

	c, tr := rawDial(t, b.addr, "anvil", k)
	sig := tr.sign(k, "dialler")
	if err := sendMsg(c, hsAuth, hsSig{Sig: sig}); err != nil {
		t.Fatal(err)
	}
	var back hsSig
	if _, err := recvMsg(c, hsWait, &back, hsAuth); err != nil || !tr.verify(tr.sKey, "dialled", back.Sig) {
		t.Fatalf("a fresh signature: %v", err)
	}
	c.Close()

	// The same signature on a new connection: b's nonce is new.
	c2, _ := rawDial(t, b.addr, "anvil", k)
	defer c2.Close()
	if err := sendMsg(c2, hsAuth, hsSig{Sig: sig}); err != nil {
		t.Fatal(err)
	}
	_, err := recvMsg(c2, hsWait, nil, hsAuth)
	var re *RemoteError
	if !errors.As(err, &re) || re.Msg != msgNotAccepted {
		t.Fatalf("replayed signature: %v", err)
	}
	// b's own signature reflected back as the dialler's fails too.
	c3, tr3 := rawDial(t, b.addr, "anvil", k)
	defer c3.Close()
	if err := sendMsg(c3, hsAuth, hsSig{Sig: tr3.sign(k, "dialled")}); err != nil {
		t.Fatal(err)
	}
	if _, err := recvMsg(c3, hsWait, nil, hsAuth); !errors.As(err, &re) {
		t.Fatalf("the wrong role's signature: %v", err)
	}
}

// Finding 5 of the security review: a probe with any key learns nothing
// about which keys are paired (b's hs.open says nothing about the
// dialler; a stranger's auth and a paired key's bad signature get one
// answer), and leaves no state.
func TestUnpairedKeyGetsOnlyPairing(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pairLinked(t, a, b)
	a.m.Close()
	_, k, _ := ed25519.GenerateKey(rand.Reader)
	answer := func(k ed25519.PrivateKey, name string, sign func(transcript) []byte) string {
		c, tr := rawDial(t, b.addr, name, k)
		defer c.Close()
		if err := sendMsg(c, hsAuth, hsSig{Sig: sign(tr)}); err != nil {
			t.Fatal(err)
		}
		_, err := recvMsg(c, hsWait, nil, hsAuth)
		var re *RemoteError
		if !errors.As(err, &re) {
			t.Fatalf("%s's auth: %v", name, err)
		}
		return re.Msg
	}
	stranger := answer(k, "stranger", func(tr transcript) []byte { return tr.sign(k, "dialler") })
	badSig := answer(a.m.id.Key, "anvil", func(tr transcript) []byte { return tr.sign(k, "dialler") })
	if stranger != msgNotAccepted || badSig != stranger {
		t.Fatalf("a stranger hears %q, a paired key with a bad signature %q", stranger, badSig)
	}
	if ps := b.m.Peers(); len(ps) != 1 {
		t.Fatalf("b's peers %+v", ps)
	}
	b.m.mu.Lock()
	left := b.m.sids[keyString(k.Public().(ed25519.PublicKey))]
	b.m.mu.Unlock()
	if left != nil {
		t.Fatal("a stranger's probe left a link id")
	}

	// A link request in place of the handshake gets nothing.
	c2, _, err := websocket.DefaultDialer.Dial("ws://"+b.addr+"/peer", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	_ = c2.WriteJSON(Envelope{ID: 1, Type: ReqPing})
	_, err = recvMsg(WSConn(c2, ""), hsWait, nil, hsOpen)
	var re *RemoteError
	if !errors.As(err, &re) {
		t.Fatalf("a request before the handshake: %v", err)
	}

	// A browser page (it sends Origin) is refused outright.
	h := http.Header{"Origin": {"http://evil.example"}}
	if _, resp, err := websocket.DefaultDialer.Dial("ws://"+b.addr+"/peer", h); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a request with Origin: %v", err)
	}
}

func TestNameCollisionGetsSuffix(t *testing.T) {
	a := newDund(t, "anvil")
	b1, b2, self := newDund(t, "basalt"), newDund(t, "basalt"), newDund(t, "anvil")
	pair(t, b1, a)
	pair(t, b2, a)
	pair(t, self, a)
	names := map[string]string{}
	for _, p := range a.m.Peers() {
		names[p.Fingerprint] = p.Name + "/" + p.Claims
	}
	want := map[string]string{
		b1.m.Fingerprint():   "basalt/",
		b2.m.Fingerprint():   "basalt-2/basalt",
		self.m.Fingerprint(): "anvil-2/anvil",
	}
	for fp, w := range want {
		if names[fp] != w {
			t.Fatalf("a's peers %v, want %v", names, want)
		}
	}
	// The suffix is a's own: b2 still calls a "anvil".
	if ps := b2.m.Peers(); len(ps) != 1 || ps[0].Name != "anvil" {
		t.Fatalf("b2's peers %+v", ps)
	}
}

func TestUnpairClosesLink(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pair(t, a, b)
	var l *Link
	eventually(t, "a's link", func() bool { l = a.m.Link("basalt"); return l != nil })
	if err := b.m.Unpair("anvil"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-l.Done():
	case <-testwait.After(t):
		t.Fatal("the link stayed up")
	}
	if len(b.m.Peers()) != 0 {
		t.Fatal("b still lists a")
	}
	// a redials, and is refused.
	eventually(t, "a's redial refused", func() bool {
		ps := a.m.Peers()
		return len(ps) == 1 && ps[0].State == StateOffline && strings.Contains(ps[0].Err, "does not know this dund")
	})
	if err := b.m.Unpair("anvil"); !errors.Is(err, ErrNoPeer) {
		t.Fatalf("unpair twice: %v", err)
	}
}

func TestReconnectAfterRestart(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pair(t, a, b)
	eventually(t, "linked", func() bool { return state(a.m, "basalt") == StateConnected })
	old := a.m.Link("basalt")
	b.restart()
	<-old.Done()
	eventually(t, "relinked", func() bool {
		l := a.m.Link("basalt")
		return l != nil && l != old && state(b.m, "anvil") == StateConnected
	})
	// The dialled side does not dial: b, restarted with a down, waits.
	if ps, _ := LoadPeers(b.dir); ps[0].Dial {
		t.Fatal("b would dial a")
	}
}

// Stage 1 refused every request at another v; now each side says a range
// and the two use the highest version they share. With none shared the
// link is up for hello only, and says which side to upgrade.
func TestVersionRangeNeedsUpgrade(t *testing.T) {
	a := newDund(t, "anvil")
	b := &testDund{t: t, dir: t.TempDir(), min: ProtoMax + 1, max: ProtoMax + 2}
	WriteName(b.dir, "basalt")
	b.open()
	b.listen("127.0.0.1:0")
	pair(t, a, b)
	eventually(t, "needs upgrade on both sides", func() bool {
		return state(a.m, "basalt") == StateNeedsUpgrade && state(b.m, "anvil") == StateNeedsUpgrade
	})
	for _, p := range a.m.Peers() {
		if p.Older != "this" {
			t.Fatalf("a's view: %+v, want this side older", p)
		}
	}
	for _, p := range b.m.Peers() {
		if p.Older != "peer" {
			t.Fatalf("b's view: %+v, want the peer older", p)
		}
	}
	l := a.m.Link("basalt")
	if _, err := l.Call(context.Background(), ReqPing, nil); !errors.Is(err, ErrNeedsUpgrade) || !strings.Contains(err.Error(), "upgrade dun on this dund") {
		t.Fatalf("ping to a peer with no shared version: %v", err)
	}
	if _, err := b.m.Link("anvil").Call(context.Background(), ReqPing, nil); err == nil || !strings.Contains(err.Error(), "upgrade dun on anvil") {
		t.Fatalf("b's ping: %v", err)
	}
	// Hello is answered at any version.
	body, err := l.Call(context.Background(), ReqHello, a.m.hello())
	var h Hello
	if err != nil || json.Unmarshal(body, &h) != nil || h.Min != b.m.protoMin {
		t.Fatalf("hello: %s %v", body, err)
	}
	// a believes b shares its version: b refuses anyway.
	bl := b.m.Link("anvil")
	al := a.m.Link("basalt")
	al.mu.Lock()
	al.hello = &Hello{Name: "basalt", Min: ProtoMin, Max: ProtoMax, Caps: []string{ReqPing}}
	al.mu.Unlock()
	if _, err := al.Call(context.Background(), ReqPing, nil); err == nil || !strings.Contains(err.Error(), "needs upgrade") {
		t.Fatalf("b answered a's ping: %v", err)
	}
	_ = bl
}

func TestVersionRangeOverlap(t *testing.T) {
	a := &testDund{t: t, dir: t.TempDir(), min: 2, max: 3}
	WriteName(a.dir, "anvil")
	a.open()
	a.listen("127.0.0.1:0")
	b := &testDund{t: t, dir: t.TempDir(), min: 3, max: 5}
	WriteName(b.dir, "basalt")
	b.open()
	b.listen("127.0.0.1:0")
	pair(t, a, b)
	var l *Link
	eventually(t, "linked", func() bool { l = a.m.Link("basalt"); return l != nil && l.Remote() != nil })
	if v := l.Version(); v != 3 {
		t.Fatalf("version %d, want 3 (the highest shared)", v)
	}
	if _, err := l.Call(context.Background(), ReqPing, nil); err != nil {
		t.Fatal(err)
	}
	if ps := a.m.Peers(); ps[0].Older != "this" || ps[0].Proto != 3 {
		t.Fatalf("%+v", ps[0])
	}
	if got := negotiateCase(); got != "" {
		t.Fatal(got)
	}
}

func negotiateCase() string {
	for _, c := range []struct {
		a, b, c, d, v int
		older         string
	}{{2, 2, 2, 2, 2, ""}, {2, 3, 3, 4, 3, ""}, {2, 2, 3, 3, 0, "this"}, {3, 3, 1, 2, 0, "peer"}, {1, 9, 4, 5, 5, ""}} {
		if v, o := negotiate(c.a, c.b, c.c, c.d); v != c.v || o != c.older {
			return fmt.Sprintf("negotiate(%d,%d,%d,%d) = %d %q", c.a, c.b, c.c, c.d, v, o)
		}
	}
	return ""
}

// Caps: a request the peer does not serve is refused here, before it is
// sent; one it serves goes.
func TestCaps(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	b.m.Handle("test.echo", func(_ context.Context, _ *Link, body json.RawMessage) (any, error) { return body, nil })
	pair(t, a, b)
	var l *Link
	eventually(t, "the link is ready", func() bool { l = a.m.Link("basalt"); return l != nil && l.isReady() })
	if !l.Serves("test.echo") || !l.Serves(ReqPing) || !l.Serves(ReqFwdOpen) {
		t.Fatalf("caps %v", l.Remote().Caps)
	}
	if _, err := l.Call(context.Background(), "session.list", nil); !errors.Is(err, ErrNotServed) {
		t.Fatalf("a request b does not serve: %v", err)
	}
	if b, err := l.Call(context.Background(), "test.echo", "hi"); err != nil || string(b) != `"hi"` {
		t.Fatalf("echo: %s %v", b, err)
	}
}

func TestRecordNames(t *testing.T) {
	var ps []Peer
	var got []string
	for _, n := range []string{"basalt", "basalt", "self", "basalt-2", "basalt"} {
		var p Peer
		ps, p = record(ps, "self", Peer{Name: n, Key: n + string(rune('0'+len(ps)))})
		got = append(got, p.Name)
	}
	want := "basalt basalt-2 self-2 basalt-2-2 basalt-3"
	if strings.Join(got, " ") != want {
		t.Fatalf("got %v, want %s", got, want)
	}
	// The same key again keeps its name.
	ps, p := record(ps, "self", Peer{Name: "renamed", Key: "basalt1"})
	if p.Name != "basalt-2" || p.Claims != "renamed" || len(ps) != 5 {
		t.Fatalf("again: %+v", p)
	}
}
