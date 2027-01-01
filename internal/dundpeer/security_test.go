package dundpeer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/std/testwait"
)

// Regression tests for the security review of stage 2a (docs/decisions.md,
// "Multi-host 2a: pairing fixes after the security review").

func newKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// acceptOn runs b's dialled side on a memPipe; the dialler's end is
// returned, and acceptHS's error comes on the channel.
func acceptOn(b *testDund, host string, expect ed25519.PublicKey) (Conn, <-chan error) {
	dEnd, bEnd := memPipe()
	ch := make(chan error, 1)
	go func() {
		_, err := b.m.acceptHS(bEnd, host, "mem", expect)
		if err != nil {
			hsFail(bEnd, err)
		}
		ch <- err
	}()
	return dEnd, ch
}

func recvErr(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-testwait.After(t):
		t.Fatal("no result before the test's deadline")
		return nil
	}
}

// Finding 1: every value the dialler puts into the transcript is fixed by
// its commitment before it sees the dialled side's, and nothing else it
// sends can reach the code. A middleman that tries to steer what reaches
// b after b's hs.open (another nonce or eph, the old link fields, another
// name or offer) is refused, and b has no pairing waiting.
func TestMiddlemanCannotSteerTheCode(t *testing.T) {
	b := newDund(t, "basalt")
	k := newKey(t)
	pub := k.Public().(ed25519.PublicKey)
	cases := map[string]func(c Conn, n, e []byte) error{
		"another nonce": func(c Conn, n, e []byte) error {
			return sendMsg(c, hsReveal, hsRevealBody{Nonce: nonce(), Eph: e})
		},
		"another eph": func(c Conn, n, e []byte) error {
			o, _ := ephemeral()
			return sendMsg(c, hsReveal, hsRevealBody{Nonce: n, Eph: o.PublicKey().Bytes()})
		},
		"the old link fields": func(c Conn, n, e []byte) error {
			return sendMsg(c, hsReveal, map[string]any{"nonce": n, "eph": e, "sid": newSID(), "path": KindTunnel, "seq": 7, "replaces": newSID()})
		},
	}
	for name, reveal := range cases {
		t.Run(name, func(t *testing.T) {
			c, done := acceptOn(b, "mitm-"+name, nil)
			defer c.Close()
			eph, _ := ephemeral()
			n, e := nonce(), eph.PublicKey().Bytes()
			if err := sendMsg(c, hsOpen, hsOpenBody{HS: hsVersion, Offer: hsOffer, Name: "anvil", Key: pub,
				Commit: commitment(hsVersion, hsOffer, "anvil", pub, n, e)}); err != nil {
				t.Fatal(err)
			}
			if _, err := recvMsg(c, hsWait, nil, hsOpen); err != nil {
				t.Fatal(err)
			}
			if err := reveal(c, n, e); err != nil {
				t.Fatal(err)
			}
			_ = sendMsg(c, hsPair, struct{}{})
			if err := recvErr(t, done); err == nil {
				t.Fatal("b took it")
			}
			if w := b.m.Waiting(); len(w) != 0 {
				t.Fatalf("b waits for a code: %+v", w)
			}
		})
	}
	// hs.open's own fields are under the commitment too: a name or offer
	// changed on the way, the reveal unchanged, is refused.
	for name, edit := range map[string]func(o *hsOpenBody){
		"name":  func(o *hsOpenBody) { o.Name = "anvil-2" },
		"offer": func(o *hsOpenBody) { o.Offer = []int{hsVersion, hsVersion + 1} },
	} {
		t.Run("open "+name, func(t *testing.T) {
			c, done := acceptOn(b, "mitm-open-"+name, nil)
			defer c.Close()
			eph, _ := ephemeral()
			n, e := nonce(), eph.PublicKey().Bytes()
			o := hsOpenBody{HS: hsVersion, Offer: hsOffer, Name: "anvil", Key: pub, Commit: commitment(hsVersion, hsOffer, "anvil", pub, n, e)}
			edit(&o)
			_ = sendMsg(c, hsOpen, o)
			if _, err := recvMsg(c, hsWait, nil, hsOpen); err != nil {
				t.Fatal(err)
			}
			_ = sendMsg(c, hsReveal, hsRevealBody{Nonce: n, Eph: e})
			if err := recvErr(t, done); err == nil || !strings.Contains(err.Error(), "committed") {
				t.Fatalf("b took a changed hs.open: %v", err)
			}
		})
	}
}

// The link's values travel after authentication, sealed, and are checked:
// a path kind b does not know, or a path id that is not 16 bytes, is
// refused.
func TestLinkValuesAreChecked(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pairLinked(t, a, b)
	a.m.Close()
	k := a.m.id.Key
	for name, lb := range map[string]hsLinkBody{
		"unknown kind":  {SID: newSID(), Path: "wormhole", Seq: 1},
		"short path id": {SID: newSID(), Path: KindTunnel, Seq: 1, Replaces: []byte{1, 2, 3}},
		"short link id": {SID: []byte{1}, Path: KindTunnel, Seq: 1},
	} {
		t.Run(name, func(t *testing.T) {
			c, done := acceptOn(b, "mem", nil)
			defer c.Close()
			_, tr, eph, _ := rawHS(t, c, "anvil", k)
			_ = sendMsg(c, hsAuth, hsSig{Sig: tr.sign(k, "dialler")})
			var sig hsSig
			if _, err := recvMsg(c, hsWait, &sig, hsAuth); err != nil {
				t.Fatal(err)
			}
			shared, _ := sharedSecret(eph, tr.sEph)
			_, _ = finishHS(c, shared, tr, true, "mem", tr.sKey, lb)
			if err := recvErr(t, done); err == nil || !strings.Contains(err.Error(), "hs.link") {
				t.Fatalf("b took %s: %v", name, err)
			}
		})
	}
}

// The transcript binds the handshake version and both sides' offers: a
// middleman that strips a newer version from one side's offer changes the
// code and breaks every signature.
func TestTranscriptBindsVersions(t *testing.T) {
	k := newKey(t)
	base := transcript{hs: hsVersion, dOffer: []int{3, 4}, sOffer: []int{3, 4}, dName: "a", sName: "b",
		dKey: k.Public().(ed25519.PublicKey), sKey: k.Public().(ed25519.PublicKey), dNonce: nonce(), sNonce: nonce(), dEph: nonce(), sEph: nonce()}
	sig := base.sign(k, "dialler")
	for name, edit := range map[string]func(t *transcript){
		"version":       func(t *transcript) { t.hs = 4 },
		"dialler offer": func(t *transcript) { t.dOffer = []int{3} },
		"dialled offer": func(t *transcript) { t.sOffer = []int{3} },
	} {
		o := base
		edit(&o)
		if pairCode(o) == pairCode(base) { // by chance one time in 31^6
			t.Fatalf("%s changed, and the code is the same", name)
		}
		if o.verify(k.Public().(ed25519.PublicKey), "dialler", sig) {
			t.Fatalf("%s changed, and the signature still verifies", name)
		}
	}
}

// fakeDialled is a middleman with its own key that answers a's dial and
// says the code was typed: after hs.pending it does then(c, t, shared).
func fakeDialled(t *testing.T, c Conn, then func(c Conn, tr transcript, shared []byte)) {
	k := newKey(t)
	pub := k.Public().(ed25519.PublicKey)
	var op hsOpenBody
	if _, err := recvMsg(c, hsWait, &op, hsOpen); err != nil {
		t.Error(err)
		return
	}
	eph, _ := ephemeral()
	tr := transcript{hs: hsVersion, dOffer: op.Offer, sOffer: hsOffer, dName: op.Name, dKey: op.Key, sName: "basalt", sKey: pub, sNonce: nonce(), sEph: eph.PublicKey().Bytes()}
	_ = sendMsg(c, hsOpen, hsOpenBody{HS: hsVersion, Offer: hsOffer, Name: "basalt", Key: pub, Nonce: tr.sNonce, Eph: tr.sEph})
	var rv hsRevealBody
	if _, err := recvMsg(c, hsWait, &rv, hsReveal); err != nil {
		t.Error(err)
		return
	}
	tr.dNonce, tr.dEph = rv.Nonce, rv.Eph
	if _, err := recvMsg(c, hsWait, nil, hsPair); err != nil {
		t.Error(err)
		return
	}
	_ = sendMsg(c, hsPending, map[string]any{"expires": time.Now().Add(CodeTTL)})
	shared, _ := sharedSecret(eph, tr.dEph)
	then(c, tr, shared)
	// It signs as well as any dialled side could: the signature is its own.
	_ = sendMsg(c, hsAuth, hsSig{Sig: tr.sign(k, "dialled")})
}

// Finding 2: the dialler records a peer only after the dialled side proves
// the code, secret part included, was typed there. A middleman that
// answers itself holds the handshake's keys, and still cannot.
func TestDiallerRecordsOnlyAfterProof(t *testing.T) {
	cases := map[string]func(c Conn, tr transcript, shared []byte){
		"hs.paired with no proof": func(c Conn, _ transcript, _ []byte) {
			_ = sendMsg(c, hsPaired, struct{}{})
		},
		"hs.paired with a guessed secret": func(c Conn, tr transcript, shared []byte) {
			mac, _ := confirmMAC(shared, tr, "2345")
			_ = sendMsg(c, hsPaired, hsPairedBody{MAC: mac})
		},
		"hs.paired with the code's first six": func(c Conn, tr transcript, shared []byte) {
			mac, _ := confirmMAC(shared, tr, pairCode(tr))
			_ = sendMsg(c, hsPaired, hsPairedBody{MAC: mac})
		},
		"hs.auth with no hs.paired": func(Conn, transcript, []byte) {},
	}
	for name, then := range cases {
		t.Run(name, func(t *testing.T) {
			a := newDund(t, "anvil")
			aEnd, mEnd := memPipe()
			go fakeDialled(t, mEnd, then)
			shown := false
			_, err := a.m.dialHS(aEnd, dialOpts{addr: "mem", kind: KindTunnel, pair: true, rec: Peer{Dial: true, Addr: "mem"},
				onCode: func(Code) { shown = true }})
			if err == nil {
				t.Fatal("a linked")
			}
			if !shown {
				t.Fatalf("no code shown: %v", err)
			}
			if ps, _ := LoadPeers(a.dir); len(ps) != 0 {
				t.Fatalf("a recorded %+v", ps)
			}
		})
	}
}

// Finding 2: a target named by fingerprint is pinned: any other key is
// refused before a code is shown; hub/<fingerprint> works.
func TestFingerprintPins(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	other := newDund(t, "other")
	_, err := a.m.ConnectPinned(context.Background(), b.addr, other.m.Fingerprint(), func(Code) { t.Error("a code was shown") })
	if err == nil || !strings.Contains(err.Error(), "not "+other.m.Fingerprint()) {
		t.Fatalf("connect pinned to another key: %v", err)
	}
	var approved <-chan error
	if _, err := a.m.ConnectPinned(context.Background(), b.addr, strings.ToUpper(b.m.Fingerprint()), func(c Code) {
		approved = approveLater(t, b, c.Code)
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-approved; err != nil {
		t.Fatal(err)
	}

	a2, hub, c := hubTrio(t)
	if _, err := a2.m.Connect(context.Background(), "hub/"+c.m.Fingerprint(), func(code Code) {
		approved = approveLater(t, c, code.Code)
	}); err != nil {
		t.Fatalf("hub/<fingerprint>: %v", err)
	}
	if err := <-approved; err != nil {
		t.Fatal(err)
	}
	_ = hub
}

// Finding 3: before authentication a message over hsMaxMsg is refused
// from its header; handshakes under way are capped per host and in all.
func TestHandshakeSizeAndCaps(t *testing.T) {
	b := newDund(t, "basalt")
	ws, _, err := websocket.DefaultDialer.Dial("ws://"+b.addr+"/peer", nil)
	if err != nil {
		t.Fatal(err)
	}
	// b closes on the frame's header: the write may not even finish.
	if err := ws.WriteMessage(websocket.BinaryMessage, bytes.Repeat([]byte("x"), 1<<20)); err == nil {
		_ = ws.SetReadDeadline(testwait.Deadline(t))
		_, msg, err := ws.ReadMessage()
		var ne interface{ Timeout() bool }
		if err == nil || (errors.As(err, &ne) && ne.Timeout()) {
			t.Fatalf("an oversized first message: %s %v", msg, err)
		}
		if ce := (*websocket.CloseError)(nil); errors.As(err, &ce) && ce.Code != websocket.CloseMessageTooBig {
			t.Fatalf("closed with %v", ce)
		}
	}
	ws.Close()
	eventually(t, "the oversized handshake let go", func() bool {
		b.m.mu.Lock()
		defer b.m.mu.Unlock()
		return b.m.hsCount == 0
	})

	for _, caps := range []struct{ max, per int }{{100, 2}, {3, 100}} {
		b.m.mu.Lock()
		b.m.hsMax, b.m.hsPer = caps.max, caps.per
		b.m.mu.Unlock()
		n := min(caps.max, caps.per)
		var open []*websocket.Conn
		for range n {
			c, _, err := websocket.DefaultDialer.Dial("ws://"+b.addr+"/peer", nil)
			if err != nil {
				t.Fatal(err)
			}
			open = append(open, c)
		}
		eventually(t, "handshakes counted", func() bool {
			b.m.mu.Lock()
			defer b.m.mu.Unlock()
			return b.m.hsCount == n
		})
		_, resp, err := websocket.DefaultDialer.Dial("ws://"+b.addr+"/peer", nil)
		if err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("past the cap %+v: %v", caps, err)
		}
		for _, c := range open {
			c.Close()
		}
		eventually(t, "handshakes let go", func() bool {
			b.m.mu.Lock()
			defer b.m.mu.Unlock()
			return b.m.hsCount == 0
		})
	}
}

// hubStream is a stream the hub opens to cobalt by hand, saying it is from
// the key from: the dialler's end, on the hub.
func hubStream(t *testing.T, hub *testDund, to string, from ed25519.PublicKey) (Conn, error) {
	hl := linkOf(hub.m, to)
	k := fwdKey{l: hl, s: hub.m.fwdNext.Add(1), ours: true}
	q := newMsgQueue(fwdQueue)
	hub.m.fwdPut(k, &fwdEnd{q: q})
	if _, err := ReqFwdOpen.Call(context.Background(), hl, fwdOpenBody{From: keyString(from), S: k.s}); err != nil {
		hub.m.fwdDrop(k)
		return nil, err
	}
	return &fwdConn{m: hub.m, k: k, q: q, addr: "mem"}, nil
}

// Finding 4: a hub chooses From, so the far end counts against the hub:
// varying From gets it no more streams, handshakes or pending pairings,
// and the stream's handshake must be From's key.
func TestHubVaryingFromIsCappedPerHub(t *testing.T) {
	_, hub, c := hubTrio(t)

	// The handshake must be from the key the hub named.
	s, err := hubStream(t, hub, "cobalt", newKey(t).Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	k := newKey(t)
	pub := k.Public().(ed25519.PublicKey)
	_ = sendMsg(s, hsOpen, hsOpenBody{HS: hsVersion, Offer: hsOffer, Name: "mallory", Key: pub, Commit: commitment(hsVersion, hsOffer, "mallory", pub, nonce(), nonce())})
	var re *RemoteError
	if _, err := recvMsg(s, hsWait, nil, hsOpen); !errors.As(err, &re) || !strings.Contains(re.Msg, "not the key the hub said") {
		t.Fatalf("a handshake from another key than From: %v", err)
	}
	s.Close()

	// Pairings waiting from one hub: pendingPerHost, whatever From says.
	var streams []Conn
	defer func() {
		for _, s := range streams {
			s.Close()
		}
	}()
	pend := 0
	var last error
	for i := range pendingPerHost + 1 {
		k := newKey(t)
		s, err := hubStream(t, hub, "cobalt", k.Public().(ed25519.PublicKey))
		if err != nil {
			last = err
			break
		}
		streams = append(streams, s)
		rawHS(t, s, "mallory", k)
		_ = sendMsg(s, hsPair, struct{}{})
		if _, last = recvMsg(s, hsWait, nil, hsPending); last != nil {
			break
		}
		pend++
		_ = i
	}
	if pend != pendingPerHost || last == nil || !strings.Contains(last.Error(), "too many pairings from via") {
		t.Fatalf("%d pairings wait from one hub (cap %d); then: %v", pend, pendingPerHost, last)
	}
	if w := c.m.Waiting(); len(w) != pendingPerHost {
		t.Fatalf("cobalt waits for %d", len(w))
	}
	for _, s := range streams {
		s.Close()
	}
	streams = nil
	eventually(t, "the pairings ended", func() bool { return len(c.m.Waiting()) == 0 })

	// Streams under way from one hub: capped (handshakes, then streams),
	// whatever From says.
	var capped error
	for range fwdStreamsMax + 1 {
		s, err := hubStream(t, hub, "cobalt", newKey(t).Public().(ed25519.PublicKey))
		if err != nil {
			capped = err
			break
		}
		streams = append(streams, s)
	}
	if capped == nil || !strings.Contains(capped.Error(), "too many") || len(streams) > fwdStreamsMax {
		t.Fatalf("%d streams from one hub; then: %v", len(streams), capped)
	}
}

// Finding 6: the dund that approves records the peer only once the
// dialler's signature verifies; Approve says how it ended.
func TestApproveRecordsOnlyAfterSignature(t *testing.T) {
	b := newDund(t, "basalt")
	k := newKey(t)
	ws, _, err := websocket.DefaultDialer.Dial("ws://"+b.addr+"/peer", nil)
	if err != nil {
		t.Fatal(err)
	}
	c, tr, eph, _ := rawHS(t, WSConn(ws, b.addr), "mallory", k)
	defer c.Close()
	_ = sendMsg(c, hsPair, struct{}{})
	if _, err := recvMsg(c, hsWait, nil, hsPending); err != nil {
		t.Fatal(err)
	}
	approved := approveLater(t, b, pairCode(tr)+"2345")
	var paired hsPairedBody
	if _, err := recvMsg(c, hsWait, &paired, hsPaired); err != nil {
		t.Fatal(err)
	}
	shared, _ := sharedSecret(eph, tr.sEph)
	if want, _ := confirmMAC(shared, tr, "2345"); !bytes.Equal(paired.MAC, want) {
		t.Fatal("hs.paired's proof is not over the typed code")
	}
	if ps := b.m.Peers(); len(ps) != 0 {
		t.Fatalf("b recorded before the signature: %+v", ps)
	}
	_ = sendMsg(c, hsAuth, hsSig{Sig: tr.sign(newKey(t), "dialler")})
	if err := <-approved; err == nil {
		t.Fatal("approve: paired with a bad signature")
	}
	if ps, _ := LoadPeers(b.dir); len(ps) != 0 {
		t.Fatalf("b recorded %+v", ps)
	}
}

// Finding 7 (the cheap half): a link runs at most inflightMax of the
// peer's work at once; one more is refused, not queued or run. A hello
// and a ping still run: control is not the peer's work.
func TestInflightCap(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	var running atomic.Int32
	all := make(chan struct{}) // closed when b runs inflightMax at once
	b.m.Handle(testBlock.Handler(func(ctx context.Context, _ *Link, _ struct{}) (struct{}, error) {
		if running.Add(1) == inflightMax {
			close(all)
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return struct{}{}, nil
	}))
	pairLinked(t, a, b)
	l := readyLink(t, a.m, "basalt")
	if !l.Serves(testBlock) {
		t.Fatal("ready, and b does not serve test.block")
	}
	errs := make(chan error, inflightMax)
	for range inflightMax {
		go func() { _, err := testBlock.Call(context.Background(), l, struct{}{}); errs <- err }()
	}
	select {
	case <-all:
	case err := <-errs: // one ended before b ran them all: refused, or the link broke
		t.Fatalf("a call of the %d ended before b ran them all (%d running): %v", inflightMax, running.Load(), err)
	case <-testwait.After(t):
		t.Fatalf("b runs %d of %d", running.Load(), inflightMax)
	}
	if _, err := testBlock.Call(context.Background(), l, struct{}{}); err == nil || !strings.Contains(err.Error(), "running here") {
		t.Fatalf("one past the cap: %v", err)
	}
	// The cap is the peer's work: the link's own requests still run.
	if _, err := ReqHello.Call(context.Background(), l, a.m.hello()); err != nil {
		t.Fatalf("a hello with the work cap full: %v", err)
	}
	if _, err := ReqPing.Call(context.Background(), l, struct{}{}); err != nil {
		t.Fatalf("a ping with the work cap full: %v", err)
	}
	once.Do(func() { close(release) })
	for range inflightMax {
		select {
		case err := <-errs:
			if err != nil {
				t.Fatalf("a call within the cap: %v", err)
			}
		case <-testwait.After(t):
			t.Fatal("the calls within the cap did not end after their release")
		}
	}
}

// The key file is refused when group or others can read it; a state dir
// open to them is closed (0700).
func TestKeyFilePermissions(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadIdentity(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(dir); err != nil {
		t.Fatalf("a dir open to others: %v", err)
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Fatalf("the dir is %04o", st.Mode().Perm())
	}
	if err := os.Chmod(keyPath(dir), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(dir); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("a key file group can read: %v", err)
	}
	if _, err := Open(Config{Dir: dir}); err == nil {
		t.Fatal("dund opened with a key others can read")
	}
}
