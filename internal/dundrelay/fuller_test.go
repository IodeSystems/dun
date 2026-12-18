package dundrelay

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dundpeer"
)

// TestRelayEnforcesDesignLimitsStandingAndGatesAndReportsFullerMetrics is
// the composition test for the rows of docs/multi-host.md "Relay" phase 2 owns: Limits
// (every limit enforced and counted under its kind, the handshake bucket
// per remote address and per key), Gates (they answer in order — the
// invite gate before the handshake bucket — and a gate refuses without
// degrading), Standing (what the relay reports names nothing identifying:
// no address, no invite token, no payload), and Metrics (the fuller
// metrics row: every family and label, at zero before traffic and
// matching the counters after).
func TestRelayEnforcesDesignLimitsStandingAndGatesAndReportsFullerMetrics(t *testing.T) {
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

	// The metrics row at zero: before any traffic the relay reports every
	// family and label the design names, at zero.
	for _, want := range []string{
		`dund_relay_links{result="admit"} 0`,
		`dund_relay_links{result="refuse"} 0`,
		"dund_relay_streams 0",
		`dund_relay_bytes_total{direction="out"} 0`,
		`dund_relay_bytes_total{direction="in"} 0`,
		`dund_relay_rate_limited_total{kind="handshake"} 0`,
		`dund_relay_rate_limited_total{kind="bandwidth"} 0`,
		`dund_relay_rate_limited_total{kind="quota"} 0`,
	} {
		if body := metricsBody(t, r); !strings.Contains(body, want) {
			t.Errorf("the idle metrics row lacks %q", want)
		}
	}

	// Gate order: the invite gate answers before the handshake bucket.
	// HSCap+1 refusals from one address leave the bucket untouched and
	// the handshake counter at zero — every refusal is the invite
	// gate's, and none of them degrades anything else.
	for _, h := range []*host{a, b} {
		if err := r.Invite(keyString(h.m.Pub())); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i <= HSCap; i++ {
		_, err := stranger.m.Connect(context.Background(), r.Addr(), func(dundpeer.Code) {})
		if err == nil || !strings.Contains(err.Error(), "not invited") {
			t.Fatalf("gate %d: an uninvited key got past the invite gate: %v", i, err)
		}
	}
	if c := r.Counters(); c.RateHandshake != 0 || c.LinksRefuse < HSCap+1 {
		t.Fatalf("the handshake bucket moved under the invite gate: %+v", c)
	}

	// The limits, enforced through the relay: pair two hosts, cross a
	// sealed stream, and fill the address bucket — the refusal is
	// counted under its kind, never on the link.
	pairWith(t, a, r)
	pairWith(t, b, r)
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
	secret := "payload-the-relay-must-never-report"
	if _, err := l.Call(context.Background(), "test.echo", secret); err != nil {
		t.Fatal(err)
	}
	var last error
	for i := 0; i < 2*HSCap; i++ {
		if _, last = a.m.Connect(context.Background(), r.Addr(), func(dundpeer.Code) {}); last != nil {
			break
		}
	}
	if last == nil || !strings.Contains(last.Error(), "too many handshakes") {
		t.Fatalf("the address bucket never refused a handshake: %v", last)
	}
	if c := r.Counters(); c.RateHandshake < 1 || c.LinksAdmit < 2 ||
		c.BytesOut == 0 || c.BytesIn == 0 {
		t.Fatalf("counters after the traffic: %+v", c)
	}

	// The key bucket, on the policy seam the relay calls: the design's
	// bucket is per remote address AND per key, so a full key bucket
	// refuses a fresh address, a full address bucket refuses a fresh
	// key, and an untouched key at a fresh address is admitted.
	pol := &policy{kbps: 1 << 20, daily: 1 << 40,
		invites: map[string]bool{keyString(a.m.Pub()): true, keyString(b.m.Pub()): true},
		hs:      map[string][]time.Time{}, hsKey: map[string][]time.Time{},
		rate: map[string][]rateSample{}, totl: map[string]int64{},
		streams: map[string]time.Time{}}
	addrA, addrB := "9.9.9.1:1111", "9.9.9.2:2222"
	k1, k2 := a.m.Pub(), b.m.Pub()
	var refusal error
	admits := 0
	for i := 0; i <= HSCap; i++ {
		refusal = pol.Admit(addrA, k1)
		if refusal != nil {
			break
		}
		admits++
	}
	if refusal == nil || !strings.Contains(refusal.Error(), "too many handshakes") {
		t.Fatalf("the key bucket never refused: %v", refusal)
	}
	if admits < HSCap-1 {
		t.Fatalf("the key bucket refused early: %d admits", admits)
	}
	if err := pol.Admit(addrA, k2); err == nil || !strings.Contains(err.Error(), "too many handshakes") {
		t.Errorf("a fresh key got past a full address bucket: %v", err)
	}
	if err := pol.Admit(addrB, k1); err == nil || !strings.Contains(err.Error(), "too many handshakes") {
		t.Errorf("a full key bucket let a fresh address past: %v", err)
	}
	if err := pol.Admit(addrB, k2); err != nil {
		t.Errorf("an untouched key at a fresh address was refused: %v", err)
	}
	if pol.rateLimited[0].Load() < 1 {
		t.Error("the key-bucket refusal was not counted")
	}

	// The bandwidth cap on the same seam: over the per-stream rate, the
	// stream's frame is turned away and counted under its kind.
	bw := &policy{kbps: 1, daily: 1 << 40,
		hs: map[string][]time.Time{}, hsKey: map[string][]time.Time{},
		rate: map[string][]rateSample{}, totl: map[string]int64{},
		streams: map[string]time.Time{}}
	if !bw.Bytes("a", "b", true, 1, 600) {
		t.Fatal("a stream under the cap was refused")
	}
	if bw.Bytes("a", "b", true, 1, 600) {
		t.Fatal("the stream outlived its per-second cap")
	}
	if bw.rateLimited[1].Load() < 1 {
		t.Error("the bandwidth refusal was not counted")
	}

	// Standing and the metrics row, after traffic: every family present
	// with the counters' values, and nothing identifying anywhere in it —
	// no listen address, no host key (an invite token), no payload.
	c := r.Counters()
	body := metricsBody(t, r)
	for _, want := range []string{
		fmt.Sprintf(`dund_relay_links{result="admit"} %d`, c.LinksAdmit),
		fmt.Sprintf(`dund_relay_links{result="refuse"} %d`, c.LinksRefuse),
		fmt.Sprintf(`dund_relay_bytes_total{direction="out"} %d`, c.BytesOut),
		fmt.Sprintf(`dund_relay_bytes_total{direction="in"} %d`, c.BytesIn),
		fmt.Sprintf(`dund_relay_rate_limited_total{kind="handshake"} %d`, c.RateHandshake),
		fmt.Sprintf(`dund_relay_rate_limited_total{kind="bandwidth"} %d`, c.RateBandwidth),
		fmt.Sprintf(`dund_relay_rate_limited_total{kind="quota"} %d`, c.RateQuota),
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the metrics row lacks %q", want)
		}
	}
	for _, unwanted := range []string{
		"127.0.0.1", r.Addr(), secret,
		keyString(a.m.Pub()), keyString(b.m.Pub()), keyString(stranger.m.Pub()),
	} {
		if strings.Contains(body, unwanted) {
			t.Errorf("the metrics row reports %q (standing)", unwanted)
		}
	}
}

func metricsBody(t *testing.T, r *Relay) string {
	t.Helper()
	w := httptest.NewRecorder()
	r.metricsHandler(w, nil)
	return w.Body.String()
}
