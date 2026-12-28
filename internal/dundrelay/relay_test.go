package dundrelay

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dundpeer"
	"github.com/iodesystems/std/testwait"
)

// TestRelayPhase1 is the composition test for docs/multi-host.md "Relay" (spec RL):
// the docs, the enforcement of what they state, and the invite gate, in
// one run. Positive path: invited dunds link to the relay and forward a
// sealed stream through it. Absence cases: an uninvited key is refused at
// the handshake, the handshake bucket, the bandwidth cap and the daily
// quota each turn a link or a stream away (counted), and revocation drops
// a live link and refuses the next handshake.
// testEcho is the tests' echo, a peer type of this test binary only.
var testEcho = dundpeer.NewRequest[string, string]("test.echo", dundpeer.ClassWork, dundpeer.ReplyCached)

func TestRelayPhase1(t *testing.T) {
	// ── the positive path, and the gate that precedes it ─────────────
	rd := t.TempDir()
	if err := dundpeer.WriteName(rd, "relay"); err != nil {
		t.Fatal(err)
	}
	r, err := New(Config{Dir: rd, Addr: "127.0.0.1:0", Sweep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	a := newHost(t, "anvil")
	b := newHost(t, "buddy")
	stranger := newHost(t, "zed")
	if err := r.Invite(keyString(a.m.Pub())); err != nil {
		t.Fatal(err)
	}
	if err := r.Invite(keyString(b.m.Pub())); err != nil {
		t.Fatal(err)
	}

	// An uninvited key is refused at the handshake, before any framing:
	// the gate answers, and the refusal is counted.
	_, err = stranger.m.Connect(context.Background(), r.Addr(), func(dundpeer.Code) {})
	if err == nil || !strings.Contains(err.Error(), "not invited") {
		t.Fatalf("an uninvited key linked: %v", err)
	}
	if c := r.Counters(); c.LinksRefuse < 1 || c.LinksAdmit != 0 {
		t.Fatalf("counters after the refusal: %+v", c)
	}

	pairWith(t, a, r)
	pairWith(t, b, r)
	eventually(t, "the relay holds both links", func() bool {
		ks := r.M().LinkedKeys()
		return contains(ks, keyString(a.m.Pub())) && contains(ks, keyString(b.m.Pub()))
	})
	// The relay forwards to buddy once buddy's hello (its caps) is in.
	eventually(t, "the relay serves buddy's fwd.open", func() bool {
		l := r.M().Link("buddy")
		return l != nil && l.Up() && l.Serves(dundpeer.ReqFwdOpen)
	})
	if c := r.Counters(); c.LinksAdmit < 2 {
		t.Fatalf("counters after two links: %+v", c)
	}

	// A dund and its buddy, paired through the relay: the stream between
	// them is the hub's fwd.* framing, sealed, and it carries the echo.
	secret := "the-payload-only-anvil-and-buddy-read"
	var approved <-chan error
	p, err := a.m.Connect(context.Background(), "relay/buddy", func(c dundpeer.Code) {
		approved = approveOn(t, b, c.Code)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-approved; err != nil {
		t.Fatalf("approve on buddy: %v", err)
	}
	if p.Name != "buddy" {
		t.Fatalf("paired with %q, not buddy", p.Name)
	}
	l := eventuallyLink(t, a, "buddy")
	if k := l.PathKind(); k != dundpeer.KindHub {
		t.Fatalf("the path is %q, want the relay's (hub) kind", k)
	}
	body, err := testEcho.Call(context.Background(), l, secret)
	if err != nil || !strings.Contains(body, secret) {
		t.Fatalf("echo through the relay: %s %v", body, err)
	}
	if c := r.Counters(); c.BytesOut == 0 || c.BytesIn == 0 {
		t.Fatalf("the echo crossed the relay uncounted: %+v", c)
	}

	// ── revocation: the sweep drops the live link, the gate refuses ──
	r.Revoke(keyString(a.m.Pub()))
	r.sweepOnce()
	eventually(t, "the sweep closed anvil's link", func() bool {
		l := a.m.Link("relay")
		return l == nil || !l.Up()
	})
	_, err = a.m.Connect(context.Background(), r.Addr(), func(dundpeer.Code) {})
	if err == nil || !strings.Contains(err.Error(), "not invited") {
		t.Fatalf("a revoked key linked again: %v", err)
	}

	limitsPhase1(t)
}

// limitsPhase1 proves the limits close a stream or a link and count it:
// the per-stream bandwidth cap, the per-day quota, and the handshake
// bucket per remote address.
func limitsPhase1(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cfg   Config
		kind  int // which rate-limited counter must move
		calls int
		size  int
	}{
		{"bandwidth", Config{StreamKbps: 1}, 1, 6, 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rd := t.TempDir()
			if err := dundpeer.WriteName(rd, "relay"); err != nil {
				t.Fatal(err)
			}
			tc.cfg.Dir = rd
			// The rate cap counts a stream's bytes in the last second of
			// policy time. A frozen clock puts every call in one second, so a
			// slow box (each round trip over a second) still crosses the cap.
			frozen := time.Now()
			tc.cfg.Now = func() time.Time { return frozen }
			r, err := New(tc.cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			a := newHost(t, "anvil")
			b := newHost(t, "buddy")
			if err := r.Invite(keyString(a.m.Pub())); err != nil {
				t.Fatal(err)
			}
			if err := r.Invite(keyString(b.m.Pub())); err != nil {
				t.Fatal(err)
			}
			pairWith(t, a, r)
			pairWith(t, b, r)
			// The relay must have buddy's hello before it forwards: fwd.open
			// is refused until the link says buddy serves it.
			eventually(t, "the relay serves buddy's fwd.open", func() bool {
				l := r.M().Link("buddy")
				return l != nil && l.Up() && l.Serves(dundpeer.ReqFwdOpen)
			})
			var approved <-chan error
			if _, err := a.m.Connect(context.Background(), "relay/buddy", func(c dundpeer.Code) {
				approved = approveOn(t, b, c.Code)
			}); err != nil {
				t.Fatal(err)
			}
			if err := <-approved; err != nil {
				t.Fatal(err)
			}
			l := eventuallyLink(t, a, "buddy")
			// Calls over the limit: the stream the link rides on closes,
			// the call fails, and the refusal is counted under its kind —
			// never on the link itself.
			failed := false
			payload := strings.Repeat("x", tc.size)
			for i := 0; i < tc.calls && !failed; i++ {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second) // testlint:timer a call over the limit must fail: a slow one fails too, so load cannot fail the test
				_, err := testEcho.Call(ctx, l, payload)
				cancel()
				if err != nil {
					failed = true
				}
			}
			if !failed {
				t.Fatal("the stream outlived its limit")
			}
			c := r.Counters()
			var got int64
			if tc.kind == 1 { // the quota kind is proved at the policy seam below
				got = c.RateBandwidth
			}
			if got < 1 {
				t.Fatalf("the %s refusal was not counted: %+v", tc.name, c)
			}
		})
	}

	// The per-day quota, on the policy seam the relay calls: pairing rides
	// the same forwarded leg (the dialled side's handshake runs on the
	// forwarded stream), so a whole-day quota small enough to break an echo
	// breaks the pairing too. What must hold is the seam itself: a day with
	// room for one 60-byte frame has none for the next.
	t.Run("quota", func(t *testing.T) {
		p := &policy{kbps: 1 << 20, daily: 100, hs: map[string][]time.Time{},
			rate: map[string][]rateSample{}, totl: map[string]int64{},
			streams: map[string]time.Time{}}
		if !p.Bytes("a", "b", true, 1, 60) {
			t.Fatal("a day with room for a frame refused it")
		}
		if p.Bytes("a", "b", true, 1, 60) {
			t.Fatal("the day let a second frame past its limit")
		}
		if p.rateLimited[2].Load() < 1 {
			t.Fatal("the quota refusal was not counted")
		}
	})

	// The handshake bucket: four handshakes from one address inside the
	// window, and the fifth is turned away.
	t.Run("handshake", func(t *testing.T) {
		rd := t.TempDir()
		if err := dundpeer.WriteName(rd, "relay"); err != nil {
			t.Fatal(err)
		}
		r, err := New(Config{Dir: rd})
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		a := newHost(t, "anvil")
		if err := r.Invite(keyString(a.m.Pub())); err != nil {
			t.Fatal(err)
		}
		pairWith(t, a, r) // the first admitted handshake
		// Keep handshaking from this address until the bucket answers; a
		// refusal is what the bucket exists for, and it is counted.
		var last error
		for i := 0; i < 2*HSCap; i++ {
			if _, last = a.m.Connect(context.Background(), r.Addr(), func(dundpeer.Code) {}); last != nil {
				break
			}
		}
		if last == nil || !strings.Contains(last.Error(), "too many handshakes") {
			t.Fatalf("the bucket never refused a handshake: %v", last)
		}
		if c := r.Counters(); c.RateHandshake < 1 {
			t.Fatalf("the handshake refusal was not counted: %+v", c)
		}
	})
}

// ── hosts and helpers ───────────────────────────────────────────────

type host struct {
	m    *dundpeer.Manager
	srv  *http.Server
	addr string
}

func newHost(t *testing.T, name string) *host {
	t.Helper()
	dir := t.TempDir()
	if err := dundpeer.WriteName(dir, name); err != nil {
		t.Fatal(err)
	}
	m, err := dundpeer.Open(dundpeer.Config{Dir: dir, Build: "test"})
	if err != nil {
		t.Fatal(err)
	}
	m.Handle(testEcho.Handler(func(_ context.Context, _ *dundpeer.Link, s string) (string, error) { return s, nil }))
	mux := http.NewServeMux()
	mux.Handle("/peer", http.HandlerFunc(func(w http.ResponseWriter, rq *http.Request) { m.ServeHTTP(w, rq) }))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := &host{m: m, srv: &http.Server{Handler: mux}, addr: ln.Addr().String()}
	go h.srv.Serve(ln)
	t.Cleanup(func() { h.srv.Close(); m.Close() })
	m.Start()
	return h
}

// pairWith links h to the relay, typing the code on the relay.
func pairWith(t *testing.T, h *host, r *Relay) {
	t.Helper()
	var approved <-chan error
	if _, err := h.m.Connect(context.Background(), r.Addr(), func(c dundpeer.Code) {
		approved = approveOn(t, &host{m: r.M()}, c.Code)
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-approved; err != nil {
		t.Fatal(err)
	}
}

// approveOn types code on h, as a person would.
func approveOn(t *testing.T, h *host, code string) <-chan error {
	t.Helper()
	ch := make(chan error, 1)
	go func() {
		_, err := h.m.Approve(code)
		ch <- err
	}()
	return ch
}

func eventuallyLink(t *testing.T, h *host, name string) *dundpeer.Link {
	t.Helper()
	var l *dundpeer.Link
	eventually(t, name+" linked", func() bool {
		l = h.m.Link(name)
		return l != nil && l.Up()
	})
	return l
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	testwait.Until(t, what, 0, f)
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}
