package dundpeer

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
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
}

func newDund(t *testing.T, name string) *testDund {
	t.Helper()
	d := &testDund{t: t, dir: t.TempDir()}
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
		NoForward: d.noFwd, Transports: d.trs,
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
	for range 50 { // a port just let go may take a moment to bind again
		if ln, err = net.Listen("tcp", addr); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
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
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func state(m *Manager, name string) string {
	for _, p := range m.Peers() {
		if p.Name == name {
			return p.State
		}
	}
	return ""
}

// pair connects a to b and types the code on b.
func pair(t *testing.T, a, b *testDund) Peer {
	t.Helper()
	p, err := a.m.Connect(context.Background(), b.addr, func(c Code) {
		if _, err := b.m.Approve(c.Code); err != nil {
			t.Errorf("approve: %v", err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPairEndToEnd(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	var shown Code
	p, err := a.m.Connect(context.Background(), b.addr, func(c Code) {
		shown = c
		if w := b.m.Waiting(); len(w) != 1 || w[0].Name != "anvil" || w[0].Fingerprint != a.m.Fingerprint() {
			t.Errorf("waiting on b: %+v", w)
		}
		if _, err := b.m.Approve(strings.ToLower(c.Code)); err != nil {
			t.Errorf("approve: %v", err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "basalt" || !p.Dial || p.Addr != b.addr {
		t.Fatalf("a recorded %+v", p)
	}
	if len(normCode(shown.Code)) != 6 || shown.Name != "basalt" || shown.Fingerprint != b.m.Fingerprint() {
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
	_, err := a.m.Connect(context.Background(), b.addr, func(c Code) {
		wrong := "222222"
		if normCode(c.Code) == wrong {
			wrong = "333333"
		}
		if _, err := b.m.Approve(wrong); !errors.Is(err, ErrWrongCode) {
			t.Errorf("wrong code: %v", err)
		}
		if _, err := b.m.Approve(c.Code); err != nil {
			t.Errorf("right code after a wrong one: %v", err)
		}
	})
	if err != nil {
		t.Fatal(err)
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
				b.m.Approve("222222")
				b.m.Approve("333333")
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
	if _, err := a.m.Connect(context.Background(), b.addr, func(c Code) { b.m.Approve(c.Code) }); err != nil {
		t.Fatalf("after the window: %v", err)
	}
}

// rawDial is a dialler by hand, with key k, up to hs.reveal; it returns the
// transcript so far.
func rawDial(t *testing.T, addr, name string, k ed25519.PrivateKey) (Conn, transcript, bool) {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial("ws://"+addr+"/peer", nil)
	if err != nil {
		t.Fatal(err)
	}
	c := WSConn(ws, addr)
	eph, _ := ephemeral()
	pub := k.Public().(ed25519.PublicKey)
	tr := transcript{dName: name, dKey: pub, dNonce: nonce(), dEph: eph.PublicKey().Bytes(), dSID: newSID(), path: KindTunnel, seq: 1}
	if err := sendMsg(c, hsOpen, hsOpenBody{HS: hsVersion, Name: name, Key: pub, Commit: commitment(tr.dNonce, tr.dEph)}); err != nil {
		t.Fatal(err)
	}
	var op hsOpenBody
	if _, err := recvMsg(c, hsWait, &op, hsOpen); err != nil {
		t.Fatal(err)
	}
	tr.sName, tr.sKey, tr.sNonce, tr.sEph, tr.sSID = op.Name, op.Key, op.Nonce, op.Eph, op.SID
	if err := sendMsg(c, hsReveal, hsRevealBody{Nonce: tr.dNonce, Eph: tr.dEph, SID: tr.dSID, Path: tr.path, Seq: tr.seq}); err != nil {
		t.Fatal(err)
	}
	return c, tr, op.Known
}

func TestReplayedSignatureFails(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pair(t, a, b)
	a.m.Close() // a's own link and redials out of the way
	k := a.m.id.Key

	c, tr, known := rawDial(t, b.addr, "anvil", k)
	if !known {
		t.Fatal("b does not know a's key")
	}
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
	c2, tr2, _ := rawDial(t, b.addr, "anvil", k)
	defer c2.Close()
	if err := sendMsg(c2, hsAuth, hsSig{Sig: sig}); err != nil {
		t.Fatal(err)
	}
	_, err := recvMsg(c2, hsWait, nil, hsAuth)
	var re *RemoteError
	if !errors.As(err, &re) || !strings.Contains(re.Msg, "does not verify") {
		t.Fatalf("replayed signature: %v", err)
	}
	// b's own signature reflected back as the dialler's fails too.
	c3, tr3, _ := rawDial(t, b.addr, "anvil", k)
	defer c3.Close()
	_ = tr2
	if err := sendMsg(c3, hsAuth, hsSig{Sig: tr3.sign(k, "dialled")}); err != nil {
		t.Fatal(err)
	}
	if _, err := recvMsg(c3, hsWait, nil, hsAuth); !errors.As(err, &re) {
		t.Fatalf("the wrong role's signature: %v", err)
	}
}

func TestUnpairedKeyGetsOnlyPairing(t *testing.T) {
	b := newDund(t, "basalt")
	_, k, _ := ed25519.GenerateKey(rand.Reader)
	c, tr, known := rawDial(t, b.addr, "stranger", k)
	defer c.Close()
	if known {
		t.Fatal("a stranger's key is known")
	}
	if err := sendMsg(c, hsAuth, hsSig{Sig: tr.sign(k, "dialler")}); err != nil {
		t.Fatal(err)
	}
	_, err := recvMsg(c, hsWait, nil, hsAuth)
	var re *RemoteError
	if !errors.As(err, &re) || !strings.Contains(re.Msg, "not paired") {
		t.Fatalf("an unpaired key's auth: %v", err)
	}
	if len(b.m.Peers()) != 0 {
		t.Fatal("a stranger became a peer")
	}

	// A link request in place of the handshake gets nothing.
	c2, _, err := websocket.DefaultDialer.Dial("ws://"+b.addr+"/peer", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	_ = c2.WriteJSON(Envelope{ID: 1, Type: ReqPing})
	_, err = recvMsg(WSConn(c2, ""), hsWait, nil, hsOpen)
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
	case <-time.After(5 * time.Second):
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
	eventually(t, "b's hello", func() bool { l = a.m.Link("basalt"); return l != nil && l.Remote() != nil })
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
