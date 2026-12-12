package relay

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/testwait"
)

func (r *inviteRelay) drop(sys string, by ed25519.PrivateKey, members ...ed25519.PublicKey) (int, map[string]any) {
	at := r.s.now().UnixMilli()
	sig := ed25519.Sign(by, DropBytes(sys, pubOf(by), at, toBytes(members...)))
	return r.post("/relay/drop", vouchReq{Sys: sys, By: b64s(pubOf(by))[0], Members: b64s(members...), At: at, Sig: base64.StdEncoding.EncodeToString(sig)})
}

// seen asks after mailboxes as member (nil: unsigned).
func (r *inviteRelay) seen(sys string, member ed25519.PrivateKey, mbs ...string) (int, map[string]any) {
	q := seenReq{Sys: sys, Mailboxes: mbs}
	if member != nil {
		q.At = r.s.now().UnixMilli()
		q.Key = b64s(pubOf(member))[0]
		q.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(member, SeenBytes(sys, pubOf(member), q.At, mbs)))
	}
	return r.post("/relay/seen", q)
}

func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func seenOf(t *testing.T, m map[string]any, mb string) map[string]any {
	t.Helper()
	hs, _ := m["hosts"].(map[string]any)
	h, _ := hs[mb].(map[string]any)
	return h
}

// A removed host: dropped by a member, its link closes at once, its
// claims and the devices dialing it are refused as removed (not merely
// not admitted) across a restart, and a new vouch takes it back. Its last
// seen is told to members only, with the removal.
func TestDropRemovedHost(t *testing.T) {
	op := newKey(t)
	dir := t.TempDir()
	r := newInviteRelay(t, op, dir)
	dev, host, other := newKey(t), newKey(t), newKey(t)
	sys := newSys()
	if c, m := r.redeem(r.invite(1, time.Now().Add(time.Hour)), sys, dev, pubOf(host), pubOf(other)); c != 200 {
		t.Fatalf("redeem: %d %v", c, m)
	}
	mb, mbOther := acpsys.MailboxID(pubOf(host)), acpsys.MailboxID(pubOf(other))

	// Seen: nothing yet; then online since now.
	if c, m := r.seen(sys, nil, mb); c != 403 {
		t.Fatalf("unsigned seen on an invite-only relay: %d %v", c, m)
	}
	if c, m := r.seen(sys, newKey(t), mb); c != 403 {
		t.Fatalf("seen by a stranger: %d %v", c, m)
	}
	hl, err := r.host(host)
	if err != nil {
		t.Fatal(err)
	}
	c, m := r.seen(sys, dev, mb, mbOther, acpsys.MailboxID(pubOf(newKey(t))))
	if c != 200 || seenOf(t, m, mb)["online"] != true || seenOf(t, m, mb)["since"] == nil {
		t.Fatalf("seen online: %d %v", c, m)
	}
	if h := seenOf(t, m, mbOther); h == nil || h["online"] == true || h["seen"] != nil {
		t.Fatalf("a member never seen: %v", m)
	}
	if hs, _ := m["hosts"].(map[string]any); len(hs) != 2 {
		t.Fatalf("a mailbox of no member was answered: %v", m)
	}

	// Only a member drops.
	if c, m := r.drop(sys, newKey(t), pubOf(host)); c != 403 || m["reason"] != "not_admitted" {
		t.Fatalf("drop by a stranger: %d %v", c, m)
	}
	if c, m := r.drop(sys, dev, pubOf(host)); c != 200 || m["dropped"] != float64(1) {
		t.Fatalf("drop: %d %v", c, m)
	}
	testwait.Until(t, "the dropped host's link to close", 5*time.Second, func() bool { return closed(hl.Done()) })
	if !IsRemoved(hl.Err()) {
		t.Fatalf("the link closed with %v, not as removed", hl.Err())
	}
	if _, err := r.host(host); !errors.Is(err, ErrRemoved) || !IsRemoved(err) {
		t.Fatalf("a removed host's claim: %v", err)
	}
	if code := r.device(mb); code != CloseRemoved {
		t.Fatalf("a device dialing a removed host: close %d", code)
	}
	// The others are untouched; a host never admitted is still "not admitted".
	if _, err := r.host(other); err != nil {
		t.Fatalf("another host of the system: %v", err)
	}
	if _, err := r.host(newKey(t)); !errors.Is(err, ErrNotAdmitted) {
		t.Fatalf("a stranger: %v", err)
	}
	c, m = r.seen(sys, dev, mb)
	if h := seenOf(t, m, mb); c != 200 || h["online"] == true || h["seen"] == nil || h["removed"] == nil {
		t.Fatalf("seen after the drop: %d %v", c, m)
	}
	// A dropped device signs nothing for the system any more.
	if c, _ := r.drop(sys, dev, pubOf(dev)); c != 200 {
		t.Fatalf("a device leaving: %d", c)
	}
	if c, _ := r.seen(sys, dev, mb); c != 403 {
		t.Fatalf("seen by a device that left: %d", c)
	}
	if !strings.Contains(r.metrics(), "dun_relay_members_dropped_total 2") || !strings.Contains(r.metrics(), `dun_relay_removed_refused_total{at="host"} 1`) {
		t.Fatalf("metrics:\n%s", r.metrics())
	}

	// Across a restart (admissions.json), then re-paired: a member vouches.
	r.srv.Close()
	r2 := newInviteRelay(t, op, dir)
	if _, err := r2.host(host); !errors.Is(err, ErrRemoved) {
		t.Fatalf("after a restart: %v", err)
	}
	if c, m := r2.redeem(r2.invite(1, time.Now().Add(time.Hour)), sys, newKey(t)); c != 403 || m["reason"] != "not_member" {
		t.Fatalf("a stranger redeeming for the system: %d %v", c, m)
	}
}

// Re-pairing: a member vouching for the removed key again takes it back.
func TestDropThenVouchAgain(t *testing.T) {
	r := newInviteRelay(t, newKey(t), t.TempDir())
	dev, host := newKey(t), newKey(t)
	sys := newSys()
	if c, m := r.redeem(r.invite(1, time.Now().Add(time.Hour)), sys, dev, pubOf(host)); c != 200 {
		t.Fatalf("redeem: %d %v", c, m)
	}
	if c, _ := r.drop(sys, dev, pubOf(host)); c != 200 {
		t.Fatal("drop")
	}
	if _, err := r.host(host); !errors.Is(err, ErrRemoved) {
		t.Fatalf("removed: %v", err)
	}
	if c, m := r.vouch(sys, dev, pubOf(host)); c != 200 {
		t.Fatalf("vouch again: %d %v", c, m)
	}
	hl, err := r.host(host)
	if err != nil {
		t.Fatalf("re-paired: %v", err)
	}
	hl.Close()
	// Dropping a key that is not a member changes nothing, and says so.
	if c, m := r.drop(sys, dev, pubOf(newKey(t))); c != 200 || m["dropped"] != float64(0) {
		t.Fatalf("drop a stranger: %d %v", c, m)
	}
	if c, _ := r.drop(sys, dev); c != 403 {
		t.Fatal("a drop of nobody was taken")
	}
}

// An open relay keeps no systems: a drop is answered open, and last seen
// is told for any mailbox, unsigned (its id is what a device dials).
func TestOpenRelaySeen(t *testing.T) {
	s := New(t.Logf)
	var off atomic.Int64 // the relay's clock, moved on by the test
	start := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return start.Add(time.Duration(off.Load())) })
	r := &inviteRelay{t: t, s: s}
	r.srv = httptest.NewServer(s)
	t.Cleanup(r.srv.Close)
	host := newKey(t)
	mb := acpsys.MailboxID(pubOf(host))
	if c, m := r.drop(newSys(), newKey(t), pubOf(host)); c != 200 || m["open"] != true {
		t.Fatalf("drop on an open relay: %d %v", c, m)
	}
	hl, err := r.host(host)
	if err != nil {
		t.Fatal(err)
	}
	c, m := r.seen("", nil, mb)
	if c != 200 || seenOf(t, m, mb)["online"] != true || m["started"] != float64(start.UnixMilli()) || seenOf(t, m, mb)["since"] != float64(start.UnixMilli()) {
		t.Fatalf("seen: %d %v", c, m)
	}
	off.Store(int64(time.Hour))
	hl.Close()
	testwait.Until(t, "the relay to see the host go", 5*time.Second, func() bool {
		_, m := r.seen("", nil, mb)
		return seenOf(t, m, mb)["seen"] == float64(start.Add(time.Hour).UnixMilli())
	})
	if c, _ := r.seen("", nil, "not-a-mailbox"); c != 403 {
		t.Fatalf("a bad mailbox id: %d", c)
	}
	resp, err := http.Get(r.srv.URL + "/relay/seen")
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("GET /relay/seen: %d", resp.StatusCode)
		}
	}
}
