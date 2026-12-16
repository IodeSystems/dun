package isolation_test

// The canary test (docs/relay.md "Isolation: proving nothing mixes"): two
// systems on one machine, each of two hosts (a gateway home, a real
// gateway, the host's relay link) and a device, one relay between them.
// Each is seeded with its own canaries wherever its data lives (the
// system's, devices' and hosts' names, the keys' ids, offers of MCP
// servers and providers, a setting, the gateway's favorites with their
// sessions, folders and titles, the TOTP secret); everything each gateway
// and link sends and receives, its log lines and its files are kept. No
// canary of one system may be anywhere in the other's, nor at the relay;
// every canary of a system must be found in its own (or the recorder is
// not watching). The same check runs through the hosts' "Prove isolation"
// endpoint.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpgw"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/hostlink"
	"github.com/iodesystems/dun/internal/isolation"
	"github.com/iodesystems/dun/internal/relay"
	"github.com/iodesystems/dun/internal/sysorigin"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/internal/tunnel"
)

// recorder keeps everything one system's parts sent, received and logged.
type recorder struct {
	mu      sync.Mutex
	records []isolation.Record
	lines   []string
}

func (r *recorder) add(kind string, b []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, isolation.Record{Kind: kind, Body: append([]byte(nil), b...)})
}

func (r *recorder) logf(f string, a ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, fmt.Sprintf(f, a...))
}

func (r *recorder) snapshot() ([]isolation.Record, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]isolation.Record(nil), r.records...), append([]string(nil), r.lines...)
}

// recording wraps h: every request (line, headers, body) and every answer
// (status, headers, body) goes to rec.
func recording(rec *recorder, kind string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req bytes.Buffer
		fmt.Fprintf(&req, "%s %s %s\n", r.Method, r.Host, r.URL.RequestURI())
		_ = r.Header.Write(&req)
		if r.Body != nil && !websocket.IsWebSocketUpgrade(r) {
			b, _ := io.ReadAll(r.Body)
			req.Write(b)
			r.Body = io.NopCloser(bytes.NewReader(b))
		}
		rec.add(kind+" request", req.Bytes())
		if websocket.IsWebSocketUpgrade(r) {
			h.ServeHTTP(w, r) // the relay's: ciphertext from here on
			return
		}
		rw := &capture{ResponseWriter: w}
		h.ServeHTTP(rw, r)
		rec.add(kind+" answer", append([]byte(strconv.Itoa(rw.status)+"\n"), rw.body.Bytes()...))
	})
}

type capture struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (c *capture) WriteHeader(s int) { c.status = s; c.ResponseWriter.WriteHeader(s) }
func (c *capture) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = 200
	}
	c.body.Write(b)
	return c.ResponseWriter.Write(b)
}

// host is one host of a system: its home, its gateway and its link.
type host struct {
	h    *acpsys.Host
	home string
	gw   *httptest.Server
	link *hostlink.Link
}

// system is one of the two.
type system struct {
	name     string
	rec      *recorder
	sign     ed25519.PrivateKey
	kp       tunnel.Keypair
	secret   []byte
	hosts    []*host
	canaries []string
	clients  map[*host]*tunnel.Client
}

func (s *system) canary(what string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	c := "canary-" + s.name + "-" + what + "-" + hex.EncodeToString(b)
	s.canaries = append(s.canaries, c)
	return c
}

// keyCanaries are the ways a key is written down: its base64 (JSON) and
// its id (a mailbox, a member's id).
func (s *system) keyCanaries(k []byte) {
	s.canaries = append(s.canaries, base64.StdEncoding.EncodeToString(k), acpsys.HostID(k))
}

type world struct {
	t      *testing.T
	relay  *httptest.Server
	relayR *recorder
	clock  time.Time
	mu     sync.Mutex
}

func (w *world) now() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.clock
}

// code moves the shared clock a step on and gives that step's code.
func (w *world) code(secret []byte) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.clock = w.clock.Add(acpsys.TOTPStep * time.Second)
	return acpsys.HOTP(secret, acpsys.TOTPCounter(w.clock))
}

func (w *world) newHost(s *system, ctx context.Context) *host {
	t := w.t
	home := t.TempDir()
	h, err := acpsys.OpenHost(home)
	if err != nil {
		t.Fatal(err)
	}
	h.SetClock(w.now)
	gw := acpgw.NewServer(acpgw.Config{}, "tok-"+s.name, s.rec.logf)
	gw.Home = home
	t.Cleanup(gw.Close)
	srv := httptest.NewServer(recording(s.rec, "gateway", sysorigin.Guard(h.Label, sysorigin.Apexes{}.With(), gw)))
	t.Cleanup(srv.Close)
	return &host{h: h, home: home, gw: srv}
}

func (w *world) start(s *system, x *host, ctx context.Context) {
	x.link = &hostlink.Link{Host: x.h, Relay: w.relay.URL, Gateway: x.gw.URL, Token: "tok-" + s.name, Logf: s.rec.logf,
		DirectPort: 0, NoWebRTC: true, GossipEvery: time.Hour, Record: s.rec.add}
	go func() { _ = x.link.Run(ctx) }()
	testwait.Until(w.t, s.name+"'s host on the relay", 5*time.Second, x.link.Up)
}

// newSystem makes a system of two hosts, its device, seeded with canaries.
func (w *world) newSystem(name string, ctx context.Context) *system {
	t := w.t
	s := &system{name: name, rec: &recorder{}, clients: map[*host]*tunnel.Client{}}
	_, s.sign, _ = ed25519.GenerateKey(rand.Reader)
	var err error
	if s.kp, err = tunnel.GenerateKeypair(); err != nil {
		t.Fatal(err)
	}
	s.secret = make([]byte, acpsys.TOTPSecretLen)
	_, _ = rand.Read(s.secret)
	s.canaries = append(s.canaries, base64.StdEncoding.EncodeToString(s.secret))
	s.keyCanaries(s.sign.Public().(ed25519.PublicKey))
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	create := acpsys.Change{System: id, Op: acpsys.OpCreate, Kind: acpsys.KindDevice, Key: s.sign.Public().(ed25519.PublicKey), DH: s.kp.Public,
		Name: s.canary("device"), SysName: s.canary("system"), At: w.now().UnixMilli()}
	create.Sign(s.sign)
	s.canaries = append(s.canaries, sysorigin.Label(id))
	l, err := acpsys.NewLog(create)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		x := w.newHost(s, ctx)
		s.keyCanaries(x.h.Keys.SignPub())
		add := l.Prepare(acpsys.Change{Op: acpsys.OpAdd, Kind: acpsys.KindHost, Key: x.h.Keys.SignPub(), DH: x.h.Keys.DHPub(), Name: s.canary("host" + strconv.Itoa(i)), At: w.now().UnixMilli()})
		add.Sign(s.sign)
		_ = l.Add(add)
		lc, err := x.h.JoinLog(l.Copy(), s.secret, w.code(s.secret), w.relay.URL)
		if err != nil {
			t.Fatal(err)
		}
		if l, err = lc.Open(); err != nil {
			t.Fatal(err)
		}
		s.hosts = append(s.hosts, x)
	}
	for _, x := range s.hosts {
		w.start(s, x, ctx)
	}
	// The second host knew the first at joining; the first learns of the
	// second from the device, which carries the log the pairing gave it
	// (the first would refuse a tunnel from a host it does not know).
	lc := l.Copy()
	g := acpsys.Gossip{System: id, Checkpoint: lc.Checkpoint, Entries: lc.Entries}
	if st, b := w.call(s, s.hosts[0], "POST", "/_sys/gossip", g); st != 200 {
		t.Fatalf("carrying the log: %d %s", st, b)
	}
	if len(s.hosts[0].h.HostPeers()) != 1 {
		t.Fatal("the first host does not know the second")
	}
	return s
}

func (w *world) client(s *system, x *host) *tunnel.Client {
	if cl := s.clients[x]; cl != nil {
		return cl
	}
	cl := &tunnel.Client{Static: s.kp, HostStatic: x.h.Keys.DHPub()}
	u := "ws" + strings.TrimPrefix(w.relay.URL, "http") + "/relay/dev/" + x.h.Keys.Mailbox()
	ws, _, err := websocket.DefaultDialer.Dial(u, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = ws.Close() })
	if err := cl.Connect(tunnel.NewWSConn(ws)); err != nil {
		w.t.Fatal(err)
	}
	s.clients[x] = cl
	return cl
}

// call makes an HTTP request inside the device's tunnel to x; what goes
// and comes back is recorded as the device's.
func (w *world) call(s *system, x *host, method, path string, in any) (int, []byte) {
	w.t.Helper()
	cl := w.client(s, x)
	var b []byte
	if in != nil {
		b, _ = json.Marshal(in)
	}
	s.rec.add("device request "+path, b)
	st, err := cl.M.OpenStream(tunnel.OpenMsg{Kind: "http", Method: method, Path: path, Headers: map[string]string{"Content-Type": "application/json"}})
	if err != nil {
		w.t.Fatal(err)
	}
	if len(b) > 0 {
		_ = st.Data(true, b)
	}
	_ = st.End()
	status := 0
	var out []byte
	for {
		select {
		case in, ok := <-st.In:
			if !ok {
				w.t.Fatal("the stream closed")
			}
			switch in.Op {
			case tunnel.OpHead:
				var h tunnel.HeadMsg
				_ = json.Unmarshal(in.Body, &h)
				status = h.Status
			case tunnel.OpData:
				out = append(out, in.Body...)
			case tunnel.OpEnd:
				st.Forget()
				s.rec.add("device answer "+path, out)
				return status, out
			}
		case <-time.After(10 * time.Second):
			w.t.Fatalf("%s: timed out", path)
		}
	}
}

// change drafts, signs, proposes and approves a change at x.
func (w *world) change(s *system, x *host, req acpsys.DraftRequest) {
	w.t.Helper()
	st, b := w.call(s, x, "POST", "/_sys/draft", req)
	var dr acpsys.Draft
	if st != 200 || json.Unmarshal(b, &dr) != nil {
		w.t.Fatalf("draft: %d %s", st, b)
	}
	c := dr.Change
	c.Sign(s.sign)
	st, b = w.call(s, x, "POST", "/_sys/propose", map[string]any{"change": c})
	var p acpsys.Proposal
	if st != 200 || json.Unmarshal(b, &p) != nil {
		w.t.Fatalf("propose: %d %s", st, b)
	}
	if st, b = w.call(s, x, "POST", "/_sys/approve", acpsys.ApproveRequest{Hash: p.Hash, TOTP: w.code(s.secret)}); st != 200 {
		w.t.Fatalf("approve: %d %s", st, b)
	}
}

// seed puts the system's canaries everywhere its data lives.
func (w *world) seed(s *system) {
	x := s.hosts[0]
	w.change(s, x, acpsys.DraftRequest{Op: acpsys.OpRename, Name: s.canary("renamed")})
	w.change(s, x, acpsys.DraftRequest{Op: acpsys.OpOffer, Subject: "mcp.files", Value: []byte(s.canary("mcp-server"))})
	w.change(s, x, acpsys.DraftRequest{Op: acpsys.OpOffer, Subject: "provider.models", Value: []byte(s.canary("provider"))})
	w.change(s, x, acpsys.DraftRequest{Op: acpsys.OpSet, Subject: "desk.layout", Value: []byte(s.canary("setting"))})
	for i, h := range s.hosts {
		fav := map[string]any{"favorites": []acpgw.Favorite{{Host: s.canary("fav-host"), Agent: "dun", SessionID: s.canary("session" + strconv.Itoa(i)),
			Cwd: "/home/" + s.canary("folder"), Title: s.canary("title")}}}
		if st, b := w.call(s, h, "PUT", "/favorites", fav); st != 200 {
			w.t.Fatalf("favorites: %d %s", st, b)
		}
		if st, b := w.call(s, h, "GET", "/favorites", nil); st != 200 {
			w.t.Fatalf("favorites: %d %s", st, b)
		}
	}
	// Every change is at the second host too (gossip).
	testwait.Until(w.t, s.name+"'s changes to reach its second host", 5*time.Second, func() bool {
		ls := s.hosts[1].h.LogState()
		return ls != nil && len(ls.Offers) == 2 && len(ls.Settings) == 1
	})
	for _, h := range s.hosts {
		if st, b := w.call(s, h, "GET", "/_sys/state", nil); st != 200 {
			w.t.Fatalf("state: %d %s", st, b)
		}
		if st, b := w.call(s, h, "GET", "/_sys/history", nil); st != 200 {
			w.t.Fatalf("history: %d %s", st, b)
		}
	}
}

// scan looks for canaries in everything of s.
func scan(s *system, canaries []string) []isolation.Finding {
	recs, lines := s.rec.snapshot()
	var out []isolation.Finding
	for i, x := range s.hosts {
		r := isolation.Scan(x.home, canaries, nil, nil)
		for _, f := range r.Found {
			f.Where = "host" + strconv.Itoa(i) + " " + f.Where
			out = append(out, f)
		}
	}
	out = append(out, isolation.Scan("", canaries, lines, recs).Found...)
	return out
}

func TestTwoSystemsShareNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &world{t: t, relayR: &recorder{}, clock: time.Now()}
	rs := relay.New(w.relayR.logf)
	w.relay = httptest.NewServer(recording(w.relayR, "relay", rs))
	t.Cleanup(w.relay.Close)

	a := w.newSystem("a", ctx)
	b := w.newSystem("b", ctx)
	w.seed(a)
	w.seed(b)

	la, lb := a.hosts[0].h.Label(), b.hosts[0].h.Label()
	if la == lb || la == "" {
		t.Fatal("the systems' labels")
	}
	// The whole record: nothing of one in the other, nothing at the relay.
	for _, c := range []struct{ of, in *system }{{a, b}, {b, a}} {
		for _, f := range scan(c.in, c.of.canaries) {
			t.Errorf("%s's canary %q is in %s's %s", c.of.name, f.Canary, c.in.name, f.Where)
		}
	}
	recs, lines := w.relayR.snapshot()
	for _, s := range []*system{a, b} {
		var content []string
		for _, c := range s.canaries {
			if !strings.HasPrefix(c, "canary-") && !isolation.Valid(c) {
				continue // key ids and mailboxes: the relay routes by them
			}
			content = append(content, c)
		}
		for _, f := range isolation.Scan("", content, lines, recs).Found {
			t.Errorf("%s's canary %q is at the relay: %s", s.name, f.Canary, f.Where)
		}
	}
	// And the recorder sees: every canary of a system is in its own.
	for _, s := range []*system{a, b} {
		seen := map[string]bool{}
		for _, f := range scan(s, s.canaries) {
			seen[f.Canary] = true
		}
		for _, c := range s.canaries {
			if !seen[c] {
				t.Errorf("%s's canary %q is nowhere in its own records: the recorder is blind there", s.name, c)
			}
		}
	}
	// Crossings, each refused (after the scan: each puts something of
	// one system in front of the other on purpose).
	gwA := a.hosts[0].gw.URL
	for _, c := range []struct {
		host, origin string
		want         int
	}{
		{lb + ".localhost", "", http.StatusMisdirectedRequest},
		{"", "http://" + lb + ".localhost:7477", http.StatusForbidden},
		{la + ".localhost:7477", "http://" + la + ".localhost:7477", http.StatusUnauthorized}, // its own: on to the token check
	} {
		req, _ := http.NewRequest("GET", gwA+"/agents", nil)
		if c.host != "" {
			req.Host = c.host
		}
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("A's gateway, Host %q Origin %q: %d, want %d", c.host, c.origin, resp.StatusCode, c.want)
		}
	}
	// B's page may not open A's direct path.
	lb0 := a.hosts[0].link.DirectAddr()
	u := "ws://127.0.0.1:" + strconv.Itoa(lb0.Port) + "/tunnel/" + lb0.Nonce
	if _, resp, _ := websocket.DefaultDialer.Dial(u, http.Header{"Origin": {"http://" + lb + ".localhost:7477"}}); resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Error("B's origin opened A's direct path")
	}
	// B's device may not open a tunnel to A's host.
	cl := &tunnel.Client{Static: b.kp, HostStatic: a.hosts[0].h.Keys.DHPub()}
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(w.relay.URL, "http")+"/relay/dev/"+a.hosts[0].h.Keys.Mailbox(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := cl.Connect(tunnel.NewWSConn(ws)); err == nil {
		t.Error("B's device has a tunnel to A's host")
	}
	_ = ws.Close()
	// B's log, carried to A's host by A's device, is refused.
	hello, _ := b.hosts[0].h.Hello()
	if st, _ := w.call(a, a.hosts[0], "POST", "/_sys/gossip", hello); st != http.StatusForbidden {
		t.Errorf("B's gossip at A's host: %d", st)
	}

	// Prove isolation, as the desk does it: plant in A, look in B (the
	// person carries the canary there; nothing else crosses).
	st, body := w.call(a, a.hosts[0], "POST", "/_sys/isolation/plant", nil)
	var planted struct {
		Canary string `json:"canary"`
	}
	if st != 200 || json.Unmarshal(body, &planted) != nil || !isolation.Valid(planted.Canary) {
		t.Fatalf("plant: %d %s", st, body)
	}
	type report struct {
		Report isolation.Report `json:"report"`
	}
	for i, x := range b.hosts {
		var r report
		st, body = w.call(b, x, "POST", "/_sys/isolation", map[string]any{"canaries": []string{planted.Canary}})
		if st != 200 || json.Unmarshal(body, &r) != nil || r.Report.Files == 0 {
			t.Fatalf("B's host %d: %d %s", i, st, body)
		}
		if len(r.Report.Found) != 0 {
			t.Errorf("A's canary at B's host %d: %+v", i, r.Report.Found)
		}
	}
	var r report
	st, body = w.call(a, a.hosts[0], "POST", "/_sys/isolation", map[string]any{"canaries": []string{planted.Canary}})
	if st != 200 || json.Unmarshal(body, &r) != nil || len(r.Report.Found) == 0 {
		t.Fatalf("A's host does not find its own canary: %d %s", st, body)
	}
	// Only canaries: the endpoint searches for nothing else.
	if st, _ := w.call(b, b.hosts[0], "POST", "/_sys/isolation", map[string]any{"canaries": []string{"totp_secret"}}); st != 400 {
		t.Errorf("a search for something not a canary: %d", st)
	}

	recsA, _ := a.rec.snapshot()
	recsB, _ := b.rec.snapshot()
	t.Logf("records: A %d, B %d, relay %d; canaries: A %d, B %d", len(recsA), len(recsB), len(recs), len(a.canaries), len(b.canaries))
}
