package dundpeer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/std/testwait"
)

// A request handled before the peer's hello (each is answered on its own
// goroutine, and an older build sends requests without waiting for its
// hello's answer) waits for that hello instead of being refused; with no
// hello it ends when the link closes. No timer bounds the wait.
func TestRequestWaitsForHello(t *testing.T) {
	d := newDund(t, "anvil")
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	res := make(chan error, 1)
	l := newLink(d.m, pub, []byte("sid"), []byte("peer"))
	go func() { _, err := l.handle(Envelope{Type: ReqPing}); res <- err }()
	l.setHello(d.m.hello())
	if err := recvErr(t, res); err != nil {
		t.Fatalf("ping before hello: %v", err)
	}

	l2 := newLink(d.m, pub, []byte("sid2"), []byte("peer2"))
	go func() { _, err := l2.handle(Envelope{Type: ReqPing}); res <- err }()
	l2.Close()
	if err := recvErr(t, res); err == nil {
		t.Fatal("ping with no hello was answered after the link closed")
	}
}

// The link is not usable until the peer answered this side's hello: with
// b's hello on a but a's hello held on b (b's tap stops b's read loop at
// it), a's link has the peer's hello and a path, and still is not Up, does
// not Serve and is not Ready; a Call waits. Once b reads a's hello, a is
// Ready and the Call is answered.
func TestReadyWaitsForThisSidesHello(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	tap := func(pt []byte) {
		var e Envelope
		if json.Unmarshal(pt, &e) == nil && e.Type == ReqHello && e.ID != 0 {
			<-release
		}
	}
	b.m.tap.Store(&tap)
	pair(t, a, b)
	var l *Link
	eventually(t, "a has a link to b", func() bool { l = a.m.Link("basalt"); return l != nil })
	select {
	case <-l.heard:
	case <-l.Done():
		t.Fatal("the link closed before b's hello reached a")
	case <-testwait.After(t):
		t.Fatal("b's hello did not reach a")
	}
	if l.Up() || l.Serves(ReqPing) || l.isReady() {
		t.Fatalf("usable before b answered a's hello: up %v, serves %v, ready %v", l.Up(), l.Serves(ReqPing), l.isReady())
	}
	res := make(chan error, 1)
	go func() { _, err := l.Call(context.Background(), ReqPing, nil); res <- err }()
	once.Do(func() { close(release) })
	select {
	case <-l.Ready():
	case <-testwait.After(t):
		t.Fatal("a's link did not become ready")
	}
	if err := recvErr(t, res); err != nil {
		t.Fatalf("the call made before ready: %v", err)
	}
	if !l.Up() || !l.Serves(ReqPing) {
		t.Fatalf("ready, and up %v, serves %v", l.Up(), l.Serves(ReqPing))
	}
}

// A handshake that took this side's link id before the link closed (a
// dial in flight at CloseLink, or a network change) must not build a new
// link on that id: the peer still holds the old link under the same pair
// of ids, with the replies it kept by request id, and the new link counts
// its ids from 1 again, so its echo got the reply b kept for the old
// link's request of that id (a hello body answering test.echo, as the
// relay test saw). It is refused; the next dial takes a new id.
func TestStaleLinkIDDoesNotReuseThePeersRepliesByID(t *testing.T) {
	a, b := newDund(t, "a"), newDund(t, "b")
	b.m.Handle("test.echo", func(_ context.Context, _ *Link, body json.RawMessage) (any, error) { return body, nil })
	pair(t, a, b)
	eventually(t, "the link is up both ways with b's caps", func() bool {
		l := linkOf(a.m, "b")
		return l != nil && l.Serves("test.echo") && linkOf(b.m, "a") != nil
	})
	l := a.m.Link("b")
	for i := 0; i < 8; i++ { // b keeps these replies by id
		if _, err := l.Call(context.Background(), "test.echo", "old"); err != nil {
			t.Fatal(err)
		}
	}
	// A second path, handshaken with the live link's ids, then held:
	// b puts it on its link; a has not yet.
	_, h := sealedDial(t, a, b)
	lb := b.m.Link("a")
	eventually(t, "b carries its link on the new path", func() bool {
		p := curPath(lb)
		return p != nil && bytes.Equal(p.id, h.path.id)
	})
	// No redial reaches b now: only the held path can relink them.
	b.hs.Close()
	a.m.CloseLink(keyString(b.m.id.Pub()))
	<-l.Done()

	err := a.m.linkUp(h)
	if err == nil { // what the refusal prevents: the new link's echo answered with an old reply
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second) // testlint:timer a diagnostic call after the failure, for its message
		defer cancel()
		body, cerr := a.m.Link("b").Call(ctx, "test.echo", "new")
		t.Fatalf("a path handshaken on a closed link's id was put on a new link; its echo: %s %v", body, cerr)
	}
	if !errors.Is(err, errLinkIDRetired) {
		t.Fatalf("linkUp of the late path: %v", err)
	}
}

// Hellos are answered on their own goroutines, so an older one (a reply
// made before the candidates changed) can land after a newer one: the link
// keeps the newer, and the peer's record is not set back to the old
// candidates. A hello with no gen (an older build) is always taken.
func TestOlderHelloDoesNotReplaceNewer(t *testing.T) {
	d := newDund(t, "anvil")
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	l := newLink(d.m, pub, []byte("sid"), []byte("peer"))
	newer := Hello{Name: "cobalt", Gen: 7, Candidates: []Candidate{{Kind: KindTunnel, Addr: "10.0.0.2:1", Dialable: true}}}
	if !l.setHello(newer) {
		t.Fatal("the first hello was not kept")
	}
	if l.setHello(Hello{Name: "cobalt", Gen: 6}) {
		t.Fatal("an older hello replaced a newer one")
	}
	if h := l.Remote(); h.Gen != 7 || len(h.Candidates) != 1 {
		t.Fatalf("kept %+v", h)
	}
	if !l.setHello(Hello{Name: "cobalt"}) {
		t.Fatal("a hello with no gen was not taken")
	}
	if g1, g2 := d.m.hello().Gen, d.m.hello().Gen; g2 <= g1 {
		t.Fatalf("hello gens do not grow: %d then %d", g1, g2)
	}
}

// One hello is in flight per link: two changes while a's first hello is
// held on b (b's tap stops b's read loop at it) make one more hello, the
// newer, after the first is answered; not one each. (The path does not
// change in the test, so frames reach b in the order a sent them.)
func TestHelloIsSingleFlight(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	var mu sync.Mutex
	var names []string
	second := make(chan []string, 1)
	tap := func(pt []byte) {
		var e Envelope
		if json.Unmarshal(pt, &e) != nil || e.Type != ReqHello || e.ID == 0 {
			return
		}
		var h Hello
		_ = json.Unmarshal(e.Body, &h)
		mu.Lock()
		names = append(names, h.Name)
		n := append([]string(nil), names...)
		mu.Unlock()
		if len(n) == 1 {
			<-release
		}
		if h.Name == "anvil-3" {
			second <- n
		}
	}
	b.m.tap.Store(&tap)
	pair(t, a, b)
	var l *Link
	eventually(t, "a has a link to b", func() bool { l = a.m.Link("basalt"); return l != nil })
	select {
	case <-l.heard: // b's hello reached a: the link is attached, a's first hello sent
	case <-testwait.After(t):
		t.Fatal("b's hello did not reach a")
	}
	for _, n := range []string{"anvil-2", "anvil-3"} {
		if err := a.m.SetName(n); err != nil {
			t.Fatal(err)
		}
	}
	once.Do(func() { close(release) })
	select {
	case n := <-second:
		if len(n) != 2 || n[0] != "anvil" {
			t.Fatalf("b heard hellos from %v: want anvil, then anvil-3 alone", n)
		}
	case <-testwait.After(t):
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("the hello after the changes did not come; b heard %v", names)
	}
	// A ping's answer comes after every frame a sent before it on the
	// path: no third hello was on its way.
	if _, err := l.Call(context.Background(), ReqPing, nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(names) != 2 {
		t.Fatalf("b heard hellos from %v: want anvil, then anvil-3 alone", names)
	}
}

// The peer's record and peers.json are written from the link's newest
// hello, whichever writer runs last: an older hello handled after a newer
// one (as two hellos answered at once can be) does not set back the
// candidates.
func TestRecordIsTheNewestHello(t *testing.T) {
	a, b := newDund(t, "anvil"), newDund(t, "basalt")
	pair(t, a, b)
	l := readyLink(t, a.m, "basalt")
	newer := Candidate{Kind: KindTunnel, Addr: "10.0.0.7:1"} // not dialable: the keeper leaves it
	older := Candidate{Kind: KindTunnel, Addr: "10.0.0.6:1"}
	if !l.setHello(Hello{Name: "basalt", Gen: 1 << 40, Candidates: []Candidate{newer}}) {
		t.Fatal("the newer hello was not kept")
	}
	if l.setHello(Hello{Name: "basalt", Gen: 1<<40 - 1, Candidates: []Candidate{older}}) {
		t.Fatal("the older hello was kept")
	}
	a.m.gotHello(l) // the newer's writer
	a.m.gotHello(l) // the older's, late
	p, _ := a.m.peerByKey(l.key)
	ps, err := LoadPeers(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	var saved []Candidate
	for _, q := range ps {
		if q.Key == l.key {
			saved = q.Candidates
		}
	}
	if len(p.Candidates) != 1 || p.Candidates[0] != newer || len(saved) != 1 || saved[0] != newer {
		t.Fatalf("the record has %+v, peers.json %+v; want the newer hello's %+v", p.Candidates, saved, newer)
	}
}
