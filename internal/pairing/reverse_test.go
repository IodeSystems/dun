package pairing

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/relay"
	"github.com/iodesystems/dun/internal/sysorigin"
	"github.com/iodesystems/std/testwait"
)

// A host shows the code (docs/relay.md "Either side shows the code",
// increment c): ReverseHost against the real relay, in process, and a
// fake member (D1) on the Go slot client.

// grabbed is the relay behind a handler that hands each hijacked
// connection (each /relay/pair WebSocket) to conns, so a test can kill one.
type grabbed struct {
	http.ResponseWriter
	conns chan net.Conn
	all   *[]net.Conn
	mu    *sync.Mutex
}

func (g grabbed) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, rw, err := g.ResponseWriter.(http.Hijacker).Hijack()
	if err == nil {
		g.mu.Lock()
		*g.all = append(*g.all, c)
		g.mu.Unlock()
		select {
		case g.conns <- c:
		default:
		}
	}
	return c, rw, err
}

// reverseRelay is a relay at localhost (a name, so a system has an origin
// under it); conns gets its pair connections in order.
func reverseRelay(t *testing.T) (string, chan net.Conn) {
	conns := make(chan net.Conn, 16)
	var all []net.Conn
	var mu sync.Mutex
	srv := relay.New(nil)
	rs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.ServeHTTP(grabbed{w, conns, &all, &mu}, r)
	}))
	t.Cleanup(func() {
		rs.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range all { // hijacked: rs.Close does not end them
			_ = c.Close()
		}
	})
	return strings.Replace(rs.URL, "127.0.0.1", "localhost", 1), conns
}

// member is D1: scan opens a code N, sends the frame naming its system,
// takes the host's hello, answers its number, then joins it; it reports
// the hello and the number it expects.
type member struct {
	relay string
	key   ed25519.PrivateKey
	pub   ed25519.PublicKey
	label string
}

func newMember(t *testing.T, relayURL string) *member {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &member{relay: relayURL, key: key, pub: pub, label: sysorigin.Label(id)}
}

type joined struct {
	hello  Hello
	number string
	err    error
}

func (m *member) scan(ctx context.Context, link string, out chan<- joined) {
	var res joined
	defer func() { out <- res }()
	_, s, err := ParseSlotLink(link)
	if err != nil {
		res.err = err
		return
	}
	is, err := Allocate(ctx, m.relay)
	if err != nil {
		res.err = err
		return
	}
	defer is.Close()
	d := SlotDrop{Name: "Personal", Origin: systemAt(m.label, m.relay), Link: "#join=" + is.Code.String()}
	b, _ := json.Marshal(d)
	if res.err = SendSlot(ctx, m.relay, nil, s, b); res.err != nil {
		return
	}
	ch, err := is.Wait()
	if err != nil {
		res.err = err
		return
	}
	defer ch.Close()
	if res.err = ch.Recv(&res.hello); res.err != nil {
		return
	}
	if !res.hello.Number {
		res.err = errors.New("the host's hello did not set number")
		_ = ch.Send(Join{T: "refuse", Error: "This join needs the number shown on this device; start again from Show a code."})
		return
	}
	if res.err = ch.Send(Join{T: "number", Sign: m.pub}); res.err != nil {
		return
	}
	res.number = ch.Number(m.pub, res.hello.Sign)
	now := time.Now()
	secret := []byte("0123456789abcdef0123")
	sysID := make([]byte, 16)
	_, _ = rand.Read(sysID)
	g := acpsys.Entry{System: sysID, Op: acpsys.OpCreate, Kind: acpsys.KindDevice, Key: m.pub, DH: make32(1), Name: "phone", SysName: "Personal", At: now.UnixMilli()}
	g.Sign(m.key)
	add := acpsys.Entry{System: sysID, Seq: 1, Prev: g.Hash(), Op: acpsys.OpAdd, Kind: res.hello.Kind, Key: res.hello.Sign, DH: res.hello.DH, Name: res.hello.Name, At: now.UnixMilli()}
	add.Sign(m.key)
	if res.err = ch.Send(Join{T: "join", Entries: []acpsys.Entry{g, add}, TOTPSecret: secret, TOTP: acpsys.HOTP(secret, acpsys.TOTPCounter(now))}); res.err != nil {
		return
	}
	var done Done
	if res.err = ch.Recv(&done); res.err == nil && done.T != "done" {
		res.err = errors.New("the host did not join: " + done.Error)
	}
}

// reverseRun is the person at the host's terminal: it sees each link, is
// asked once, answers answer, and sees the number.
type reverseRun struct {
	links    chan string
	asked    chan [2]string
	numbered chan string
	answer   bool
}

func (r *reverseRun) ui() ReverseUI {
	return ReverseUI{
		Show: func(link string) { r.links <- link },
		Confirm: func(system, origin string) (bool, error) {
			r.asked <- [2]string{system, origin}
			return r.answer, nil
		},
		Numbered: func(n string) { r.numbered <- n },
	}
}

func newRun(answer bool) *reverseRun {
	return &reverseRun{links: make(chan string, 4), asked: make(chan [2]string, 1), numbered: make(chan string, 1), answer: answer}
}

type hostResult struct {
	sys string
	err error
}

func runHost(ctx context.Context, relayURL string, h *acpsys.Host, r *reverseRun) chan hostResult {
	out := make(chan hostResult, 1)
	go func() {
		sys, err := ReverseHost(ctx, relayURL, "box", h, r.ui())
		out <- hostResult{sys, err}
	}()
	return out
}

func TestReverseHost(t *testing.T) {
	relayURL, _ := reverseRelay(t)
	ctx := testwait.Ctx(t)
	h, err := acpsys.OpenHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := newRun(true)
	res := runHost(ctx, relayURL, h, r)
	link := testwait.Recv(t, "the link shown", 0, r.links)
	if !strings.HasPrefix(link, relayURL+"/#pair=") {
		t.Fatalf("link %q", link)
	}
	m := newMember(t, relayURL)
	got := make(chan joined, 1)
	go m.scan(ctx, link, got)
	asked := testwait.Recv(t, "Join <system> at <origin>?", 0, r.asked)
	if asked != [2]string{"Personal", systemAt(m.label, relayURL)} || !strings.HasPrefix(asked[1], "http://"+m.label+".localhost:") {
		t.Fatalf("asked %q", asked)
	}
	shown := testwait.Recv(t, "the number shown", 0, r.numbered)
	j := testwait.Recv(t, "the member's join", 0, got)
	hr := testwait.Recv(t, "the host's end", 0, res)
	if j.err != nil || hr.err != nil {
		t.Fatalf("member: %v; host: %v", j.err, hr.err)
	}
	if len(shown) != 2 || shown != j.number {
		t.Fatalf("the host showed %q, the member expects %q", shown, j.number)
	}
	if hr.sys != "Personal" || !h.Joined() || j.hello.Kind != acpsys.KindHost || j.hello.Name != "box" {
		t.Fatalf("joined %q %v, hello %+v", hr.sys, h.Joined(), j.hello)
	}
}

// The person answers no: nothing joined, the member's code unclaimed.
func TestReverseHostRefused(t *testing.T) {
	relayURL, _ := reverseRelay(t)
	ctx := testwait.Ctx(t)
	h, _ := acpsys.OpenHost(t.TempDir())
	r := newRun(false)
	res := runHost(ctx, relayURL, h, r)
	link := testwait.Recv(t, "the link shown", 0, r.links)
	m := newMember(t, relayURL)
	got := make(chan joined, 1)
	go m.scan(ctx, link, got)
	testwait.Recv(t, "Join <system> at <origin>?", 0, r.asked)
	hr := testwait.Recv(t, "the host's end", 0, res)
	if !errors.Is(hr.err, ErrNotJoined) || h.Joined() {
		t.Fatalf("refused: %v, joined %v", hr.err, h.Joined())
	}
	select {
	case j := <-got:
		t.Fatalf("the member's code was claimed: %+v", j)
	default:
	}
}

// A relay without pair_for: said in words, no slot waited on, no link.
func TestReverseHostNoPairFor(t *testing.T) {
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/relay/info" {
			_, _ = w.Write([]byte(`{"hostless":true}`))
			return
		}
		t.Errorf("a request to %s", r.URL.Path)
		http.NotFound(w, r)
	}))
	t.Cleanup(old.Close)
	h, _ := acpsys.OpenHost(t.TempDir())
	r := newRun(true)
	_, err := ReverseHost(testwait.Ctx(t), old.URL, "box", h, r.ui())
	if !errors.Is(err, ErrNoPairFor) || !strings.Contains(err.Error(), "dun-acp pair CODE --relay URL") {
		t.Fatalf("%v", err)
	}
	if len(r.links) != 0 {
		t.Fatal("a link was shown")
	}
}

// The slot dies unopened (its waiter's connection lost): a new link is
// shown at once, and the member's scan of it joins.
func TestReverseHostSlotRemade(t *testing.T) {
	relayURL, conns := reverseRelay(t)
	ctx := testwait.Ctx(t)
	h, _ := acpsys.OpenHost(t.TempDir())
	r := newRun(true)
	res := runHost(ctx, relayURL, h, r)
	first := testwait.Recv(t, "the first link", 0, r.links)
	_ = testwait.Recv(t, "the first slot's connection", 0, conns).Close()
	second := testwait.Recv(t, "a new link", 0, r.links)
	if second == first {
		t.Fatal("the same link again")
	}
	m := newMember(t, relayURL)
	// The dead slot is refused to its expiry.
	_, s, _ := ParseSlotLink(first)
	if err := SendSlot(ctx, relayURL, nil, s, []byte("{}")); err == nil {
		t.Fatal("the dead slot took a frame")
	}
	got := make(chan joined, 1)
	go m.scan(ctx, second, got)
	testwait.Recv(t, "Join <system> at <origin>?", 0, r.asked)
	testwait.Recv(t, "the number shown", 0, r.numbered)
	if j := testwait.Recv(t, "the member's join", 0, got); j.err != nil {
		t.Fatal(j.err)
	}
	if hr := testwait.Recv(t, "the host's end", 0, res); hr.err != nil || !h.Joined() {
		t.Fatalf("%v %v", hr.err, h.Joined())
	}
}

// A frame naming another address than a system's own on this relay, or
// no code, joins nothing and asks nothing.
func TestCheckDrop(t *testing.T) {
	label := sysorigin.Label([]byte("0123456789abcdef"))
	ok := SlotDrop{Name: "Personal", Origin: "https://" + label + ".dun.example", Link: "#join=7-guitar-orbit-velvet"}
	if o, c, err := CheckDrop(ok, "https://dun.example"); err != nil || o != ok.Origin || c.Nameplate != 7 {
		t.Fatalf("%q %v %v", o, c, err)
	}
	// The relay named by a system origin's host: its apex.
	if _, _, err := CheckDrop(ok, "https://"+label+".dun.example"); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		d     SlotDrop
		relay string
	}{
		"another relay":            {ok, "https://other.example"},
		"another scheme":           {ok, "http://dun.example"},
		"a relay at an IP address": {SlotDrop{Origin: "http://" + label + ".127.0.0.1:7477", Link: ok.Link}, "http://127.0.0.1:7477"},
		"the apex":                 {SlotDrop{Origin: "https://dun.example", Link: ok.Link}, "https://dun.example"},
		"a deeper name":            {SlotDrop{Origin: "https://x." + label + ".dun.example", Link: ok.Link}, "https://dun.example"},
		"no code":                  {SlotDrop{Origin: ok.Origin, Link: "#join=7-guitar"}, "https://dun.example"},
		"more after it":            {SlotDrop{Origin: ok.Origin, Link: ok.Link + "&scan=1"}, "https://dun.example"},
		"a pair link":              {SlotDrop{Origin: ok.Origin, Link: "#pair=AAAA"}, "https://dun.example"},
	} {
		if _, _, err := CheckDrop(c.d, c.relay); err == nil {
			t.Errorf("%s: checked", name)
		}
	}
}
