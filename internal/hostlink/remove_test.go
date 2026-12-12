package hostlink

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/relay"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/internal/tunnel"
)

// hourGate is Link.After for tests: a wait of an hour or more blocks until
// the test opens it (each wait its own channel); shorter waits pass.
type hourGate struct {
	mu    sync.Mutex
	hours []chan time.Time
}

func (g *hourGate) after(d time.Duration) <-chan time.Time {
	if d < time.Hour {
		return time.After(d)
	}
	c := make(chan time.Time, 1)
	g.mu.Lock()
	g.hours = append(g.hours, c)
	g.mu.Unlock()
	return c
}

func (g *hourGate) waiting() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.hours)
}

// open lets the latest hour's wait end.
func (g *hourGate) open() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.hours[len(g.hours)-1] <- time.Now()
}

func lastWait(l *Link) time.Duration {
	ws := l.Waits()
	if len(ws) == 0 {
		return 0
	}
	return ws[len(ws)-1]
}

// A host that applies its own removal answers the device, ends every
// session and its relay link, and then does not dial the relay again: it
// waits an hour, says why in its log, and `dun-acp system`'s Removal
// names who removed it.
func TestRemovedByTheListStopsDialing(t *testing.T) {
	g := &hourGate{}
	w := setup(t, func(_ *world, l *Link) {
		l.After = g.after
		l.LeaveGrace = time.Millisecond
	})
	cl := &tunnel.Client{Static: w.phone.kp, HostStatic: w.host.Keys.DHPub()}
	w.dial(t, cl)
	entries := w.host.Entries()
	rm := w.phone.entry(entries, acpsys.OpRemove, acpsys.KindHost, w.host.Keys.SignPub(), w.host.Keys.DHPub(), "box")
	w.now = w.now.Add(30 * time.Second)
	b, _ := json.Marshal(map[string]any{"entry": rm, "totp": acpsys.HOTP(secret, acpsys.TOTPCounter(w.now))})
	status, body := httpCall(t, cl, "POST", "/_sys/change", b)
	if status != 200 || !strings.Contains(string(body), `"entries"`) {
		t.Fatalf("the removal: %d %s", status, body)
	}
	testwait.Until(t, "the device's session to close", 5*time.Second, func() bool { c, _ := cl.S.Closed(); return c })
	testwait.Until(t, "the host to leave the relay and wait an hour", 5*time.Second, func() bool { return !w.link.Up() && g.waiting() == 1 })
	if lastWait(w.link) != time.Hour {
		t.Fatalf("waits: %v", w.link.Waits())
	}
	if n := strings.Count(w.rlog.all(), "connected"); n != 1 {
		t.Fatalf("the host claimed its mailbox %d times:\n%s", n, w.rlog.all())
	}
	if !strings.Contains(w.hlog.all(), `removed from its system "Personal" by phone`) || !strings.Contains(w.hlog.all(), "dun-acp pair <code> --relay") {
		t.Fatalf("the host's log:\n%s", w.hlog.all())
	}
	r := w.host.Removal()
	if r == nil || r.By != "phone" || r.Relay != "" || r.System != "Personal" {
		t.Fatalf("Removal: %+v", r)
	}
	// An hour on: still removed, still not dialing.
	g.open()
	testwait.Until(t, "the next hour's wait", 5*time.Second, func() bool { return g.waiting() == 2 })
	if n := strings.Count(w.rlog.all(), "connected"); n != 1 {
		t.Fatalf("the removed host dialed:\n%s", w.rlog.all())
	}
}

// On an invite-only relay a device drops the dead host (POST /relay/drop):
// the host, never having seen the entry, is refused as removed, records
// that, and asks again hourly, not every 30 s; a member vouching for it
// again (a new pairing) gets it back on at its next look.
func TestRemovedByTheRelayBacksOffHourly(t *testing.T) {
	_, op, _ := ed25519.GenerateKey(nil)
	g := &hourGate{}
	var sys string
	w := setupRelay(t, func(logf func(string, ...any)) *relay.Server {
		rs := relay.New(logf)
		if err := rs.EnableInvites([]ed25519.PublicKey{op.Public().(ed25519.PublicKey)}, t.TempDir()); err != nil {
			t.Fatal(err)
		}
		return rs
	}, func(w *world, l *Link) {
		l.After = g.after
		sys = acpsys.RelaySystemID(w.host.Entries()[0].System)
		code, _, err := relay.MintInvite(op, time.Now().Add(time.Hour), 1, relay.User{ID: "carl"})
		if err != nil {
			t.Fatal(err)
		}
		at := time.Now().UnixMilli()
		phonePub := w.phone.sign.Public().(ed25519.PublicKey)
		members := [][]byte{w.host.Keys.SignPub()}
		sig := ed25519.Sign(w.phone.sign, relay.RedeemBytes(code, sys, phonePub, at, members))
		post(t, w.relay.URL+"/relay/redeem", map[string]any{"invite": code, "sys": sys, "key": phonePub, "members": members, "at": at, "sig": sig})
	})
	signed := func(path string, label func(by []byte, at int64) []byte) {
		at := time.Now().UnixMilli()
		by := w.phone.sign.Public().(ed25519.PublicKey)
		post(t, w.relay.URL+path, map[string]any{"sys": sys, "by": by, "members": [][]byte{w.host.Keys.SignPub()}, "at": at, "sig": ed25519.Sign(w.phone.sign, label(by, at))})
	}
	signed("/relay/drop", func(by []byte, at int64) []byte {
		return relay.DropBytes(sys, by, at, [][]byte{w.host.Keys.SignPub()})
	})
	testwait.Until(t, "the host to be refused and wait an hour", 5*time.Second, func() bool { return !w.link.Up() && g.waiting() == 1 })
	if lastWait(w.link) != time.Hour {
		t.Fatalf("waits: %v", w.link.Waits())
	}
	r := w.host.Removal()
	if r == nil || r.Relay != w.relay.URL || !w.host.Joined() {
		t.Fatalf("Removal: %+v (joined %v)", r, w.host.Joined())
	}
	if !strings.Contains(w.hlog.all(), "removed from its system") || !strings.Contains(w.hlog.all(), "every 1h0m0s, not every 30 s") {
		t.Fatalf("the host's log:\n%s", w.hlog.all())
	}
	if n := strings.Count(w.rlog.all(), "refused: its system removed it"); n != 1 {
		t.Fatalf("refusals at the relay: %d\n%s", n, w.rlog.all())
	}
	// Re-paired at the relay: the next look gets it back on.
	signed("/relay/vouch", func(by []byte, at int64) []byte {
		return relay.VouchBytes(sys, by, at, [][]byte{w.host.Keys.SignPub()})
	})
	g.open()
	testwait.Until(t, "the host back on the relay", 5*time.Second, w.link.Up)
}

func post(t *testing.T, u string, v any) {
	t.Helper()
	// []byte fields marshal as standard base64, as the relay reads them.
	b, _ := json.Marshal(v)
	resp, err := http.Post(u, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != 200 || out["ok"] != true {
		t.Fatalf("%s: %d %v", u, resp.StatusCode, out)
	}
}

