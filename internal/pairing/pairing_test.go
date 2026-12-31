package pairing

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/relay"
	"github.com/iodesystems/dun/internal/tunnel"
	"github.com/iodesystems/std/testwait"
)

func TestParseCode(t *testing.T) {
	c, err := ParseCode("  7 Guitar orbit-VELVET ")
	if err != nil || c.String() != "7-guitar-orbit-velvet" {
		t.Fatalf("%v %v", c, err)
	}
	for _, bad := range []string{"", "7", "7-guitar-orbit", "x-guitar-orbit-velvet", "0-guitar-orbit-velvet", "7-guitar-orbit-notaword", "7-guitar-orbit-velvet-extra"} {
		if _, err := ParseCode(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	w, err := NewWords()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseCode("3-" + strings.Join(w[:], "-")); err != nil {
		t.Fatal(err)
	}
}

func relayServer(t *testing.T) *httptest.Server {
	s := httptest.NewServer(relay.New(nil))
	t.Cleanup(s.Close)
	return s
}

// issuerSide plays the desk: it gets the host's hello, signs the entry
// adding it, and sends the join.
func issuerSide(t *testing.T, is *Issuer, secret []byte, now time.Time) (Hello, Done, error) {
	ch, err := is.Wait()
	if err != nil {
		return Hello{}, Done{}, err
	}
	defer ch.Close()
	var h Hello
	if err := ch.Recv(&h); err != nil {
		return Hello{}, Done{}, err
	}
	pub, dev, _ := ed25519.GenerateKey(rand.Reader)
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	g := acpsys.Entry{System: id, Op: acpsys.OpCreate, Kind: acpsys.KindDevice, Key: pub, DH: make32(1), Name: "phone", SysName: "Personal", At: now.UnixMilli()}
	g.Sign(dev)
	add := acpsys.Entry{System: id, Seq: 1, Prev: g.Hash(), Op: acpsys.OpAdd, Kind: h.Kind, Key: h.Sign, DH: h.DH, Name: h.Name, At: now.UnixMilli()}
	add.Sign(dev)
	if err := ch.Send(Join{T: "join", Entries: []acpsys.Entry{g, add}, TOTPSecret: secret, TOTP: acpsys.HOTP(secret, acpsys.TOTPCounter(now))}); err != nil {
		return h, Done{}, err
	}
	var d Done
	err = ch.Recv(&d)
	return h, d, err
}

func make32(b byte) []byte {
	out := make([]byte, 32)
	out[0] = b
	return out
}

func TestPairHost(t *testing.T) {
	// Allocate and Claim run the CPace exchange over wsConn, the real
	// /relay/pair WebSocket (a tunnel.Conn), against the real relay.
	rs := relayServer(t)
	is, err := Allocate(context.Background(), rs.URL)
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("0123456789abcdef0123")
	now := time.Now()
	h, err := acpsys.OpenHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var hello Hello
	var done Done
	var ierr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		hello, done, ierr = issuerSide(t, is, secret, now)
	}()
	name, err := PairHost(context.Background(), rs.URL, is.Code, "box", h, nil)
	wg.Wait()
	if err != nil || ierr != nil {
		t.Fatalf("host: %v; issuer: %v", err, ierr)
	}
	if name != "Personal" || !h.Joined() || h.Relay() != rs.URL {
		t.Fatalf("joined %q %v %q", name, h.Joined(), h.Relay())
	}
	if hello.Name != "box" || done.T != "done" || len(done.Entries) != 2 || len(done.Entries[1].Att) != 1 {
		t.Fatalf("hello %+v done %+v", hello, done)
	}
	// The code is spent: a second claim finds no nameplate.
	if _, err := Claim(context.Background(), rs.URL, is.Code); err == nil || !strings.Contains(err.Error(), "no such code") {
		t.Fatalf("a second claim: %v", err)
	}
}

// The forward number (docs/relay.md "Either side shows the code",
// increment d): the host's hello sets number; an issuer that answers with
// its key gets the number the host shows; an older issuer sends none, and
// the host joins as before.
func TestPairHostNumber(t *testing.T) {
	for _, answers := range []bool{true, false} {
		rs := relayServer(t)
		ctx := testwait.Ctx(t)
		is, err := Allocate(ctx, rs.URL)
		if err != nil {
			t.Fatal(err)
		}
		h, _ := acpsys.OpenHost(t.TempDir())
		pub, dev, _ := ed25519.GenerateKey(rand.Reader)
		expect := make(chan string, 1)
		ierr := make(chan error, 1)
		go func() {
			ch, err := is.Wait()
			if err != nil {
				ierr <- err
				return
			}
			defer ch.Close()
			var hello Hello
			if err := ch.Recv(&hello); err != nil || !hello.Number {
				ierr <- fmt.Errorf("hello %+v: %v", hello, err)
				return
			}
			if answers {
				_ = ch.Send(Join{T: "number", Sign: pub})
				expect <- ch.Number(pub, hello.Sign)
			}
			now := time.Now()
			secret := []byte("0123456789abcdef0123")
			id := make([]byte, 16)
			_, _ = rand.Read(id)
			g := acpsys.Entry{System: id, Op: acpsys.OpCreate, Kind: acpsys.KindDevice, Key: pub, DH: make32(1), Name: "phone", SysName: "Personal", At: now.UnixMilli()}
			g.Sign(dev)
			add := acpsys.Entry{System: id, Seq: 1, Prev: g.Hash(), Op: acpsys.OpAdd, Kind: hello.Kind, Key: hello.Sign, DH: hello.DH, Name: hello.Name, At: now.UnixMilli()}
			add.Sign(dev)
			_ = ch.Send(Join{T: "join", Entries: []acpsys.Entry{g, add}, TOTPSecret: secret, TOTP: acpsys.HOTP(secret, acpsys.TOTPCounter(now))})
			var d Done
			ierr <- ch.Recv(&d)
		}()
		var shown []string
		name, err := PairHost(ctx, rs.URL, is.Code, "box", h, func(n string) { shown = append(shown, n) })
		if err != nil || name != "Personal" {
			t.Fatalf("answers %v: %q %v", answers, name, err)
		}
		if err := testwait.Recv(t, "the issuer's end", 0, ierr); err != nil {
			t.Fatal(err)
		}
		if !answers {
			if len(shown) != 0 {
				t.Fatalf("an older issuer: shown %q", shown)
			}
			continue
		}
		if want := testwait.Recv(t, "the issuer's number", 0, expect); len(shown) != 1 || shown[0] != want {
			t.Fatalf("shown %q, the issuer expects %s", shown, want)
		}
	}
}

func TestWrongCodeKillsIt(t *testing.T) {
	rs := relayServer(t)
	is, err := Allocate(context.Background(), rs.URL)
	if err != nil {
		t.Fatal(err)
	}
	wrong := is.Code
	if wrong.Words[0] == "acorn" {
		wrong.Words[0] = "adobe"
	} else {
		wrong.Words[0] = "acorn"
	}
	errc := make(chan error, 1)
	go func() {
		ch, err := is.Wait()
		if err != nil {
			errc <- err
			return
		}
		defer ch.Close() // the desk closes on a wrong code; the host's side then ends
		var h Hello
		errc <- ch.Recv(&h)
	}()
	h, _ := acpsys.OpenHost(t.TempDir())
	_, herr := PairHost(context.Background(), rs.URL, wrong, "box", h, nil)
	if err := <-errc; !errors.Is(err, ErrWrongCode) {
		t.Fatalf("the issuer: %v, want ErrWrongCode", err)
	}
	if herr == nil || h.Joined() {
		t.Fatal("the host joined with a wrong code")
	}
	// The right code is dead now too.
	if _, err := Claim(context.Background(), rs.URL, is.Code); err == nil {
		t.Fatal("the code still works after a wrong attempt")
	}
}

func TestCodeExpires(t *testing.T) {
	srv := relay.New(nil)
	srv.PlateTTL = 150 * time.Millisecond
	rs := httptest.NewServer(srv)
	t.Cleanup(rs.Close)
	is, err := Allocate(context.Background(), rs.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, werr := is.Wait()
	if werr == nil || !strings.Contains(werr.Error(), "expired") {
		t.Fatalf("the issuer: %v, want expired", werr)
	}
	if _, err := Claim(context.Background(), rs.URL, is.Code); err == nil {
		t.Fatal("an expired code was claimed")
	}
}

func TestRefusedByIssuer(t *testing.T) {
	rs := relayServer(t)
	is, err := Allocate(context.Background(), rs.URL)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		ch, err := is.Wait()
		if err != nil {
			return
		}
		var h Hello
		_ = ch.Recv(&h)
		_ = ch.Send(Join{T: "refuse", Error: "the person said no"})
	}()
	h, _ := acpsys.OpenHost(t.TempDir())
	if _, err := PairHost(context.Background(), rs.URL, is.Code, "box", h, nil); err == nil || !strings.Contains(err.Error(), "said no") {
		t.Fatalf("refused: %v", err)
	}
}

// wsConn itself: binary frames pass, the relay's text frames are skipped,
// and its error frame ends the read.
func TestWSConn(t *testing.T) {
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		_, b, _ := ws.ReadMessage()
		_ = ws.WriteMessage(websocket.TextMessage, []byte(`{"t":"peer"}`))
		_ = ws.WriteMessage(websocket.BinaryMessage, b)
		_ = ws.WriteMessage(websocket.TextMessage, []byte(`{"t":"error","error":"gone"}`))
		_, _, _ = ws.ReadMessage()
	}))
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	var c tunnel.Conn = wsConn{ws}
	defer c.Close()
	if err := c.WriteMessage([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	if b, err := c.ReadMessage(); err != nil || string(b) != "hi" {
		t.Fatalf("%q %v", b, err)
	}
	if _, err := c.ReadMessage(); err == nil || !strings.Contains(err.Error(), "gone") {
		t.Fatalf("the relay's error: %v", err)
	}
}

// A desk that keeps the membership log sends it instead of the list: the
// host approves its own addition and answers with the log.
func TestPairHostWithTheLog(t *testing.T) {
	rs := relayServer(t)
	is, err := Allocate(context.Background(), rs.URL)
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("0123456789abcdef0123")
	now := time.Now()
	h, err := acpsys.OpenHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var done Done
	var ierr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ch, err := is.Wait()
		if err != nil {
			ierr = err
			return
		}
		defer ch.Close()
		var hello Hello
		if ierr = ch.Recv(&hello); ierr != nil {
			return
		}
		pub, dev, _ := ed25519.GenerateKey(rand.Reader)
		id := make([]byte, 16)
		_, _ = rand.Read(id)
		create := acpsys.Change{System: id, Op: acpsys.OpCreate, Kind: acpsys.KindDevice, Key: pub, DH: make32(1), Name: "phone", SysName: "Personal", At: now.UnixMilli()}
		create.Sign(dev)
		l, _ := acpsys.NewLog(create)
		add := l.Prepare(acpsys.Change{Op: acpsys.OpAdd, Kind: hello.Kind, Key: hello.Sign, DH: hello.DH, Name: hello.Name, At: now.UnixMilli()})
		add.Sign(dev)
		_ = l.Add(add)
		lc := l.Copy()
		if ierr = ch.Send(Join{T: "join", Log: &lc, TOTPSecret: secret, TOTP: acpsys.HOTP(secret, acpsys.TOTPCounter(now))}); ierr != nil {
			return
		}
		ierr = ch.Recv(&done)
	}()
	name, err := PairHost(context.Background(), rs.URL, is.Code, "box", h, nil)
	wg.Wait()
	if err != nil || ierr != nil {
		t.Fatalf("host: %v; issuer: %v", err, ierr)
	}
	if name != "Personal" || !h.Joined() || done.T != "done" || done.Log == nil || len(done.Log.Entries) < 2 {
		t.Fatalf("joined %q %v, done %+v", name, h.Joined(), done)
	}
	for _, c := range done.Log.Entries {
		if c.Op == acpsys.OpAdd && len(c.Approvals) != 1 {
			t.Fatalf("the host's addition carries %d approvals", len(c.Approvals))
		}
	}
}
