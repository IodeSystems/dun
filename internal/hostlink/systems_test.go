package hostlink

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/internal/tunnel"
)

func jsonCall(t *testing.T, cl *tunnel.Client, method, path string, in, out any) int {
	t.Helper()
	var b []byte
	if in != nil {
		b, _ = json.Marshal(in)
	}
	status, body := httpCall(t, cl, method, path, b)
	if out != nil && status == http.StatusOK {
		if err := json.Unmarshal(body, out); err != nil {
			t.Fatalf("%s: %v: %s", path, err, body)
		}
	}
	if status != http.StatusOK {
		t.Logf("%s %s: %d %s", method, path, status, body)
	}
	return status
}

// logChange drafts c at the host behind cl, signs it as d, proposes it and
// approves it with code.
func logChange(t *testing.T, cl *tunnel.Client, d device, req acpsys.DraftRequest, code string) acpsys.Approved {
	t.Helper()
	var dr acpsys.Draft
	if s := jsonCall(t, cl, "POST", "/_sys/draft", req, &dr); s != 200 {
		t.Fatalf("draft: %d", s)
	}
	c := dr.Change
	c.Sign(d.sign)
	var p acpsys.Proposal
	if s := jsonCall(t, cl, "POST", "/_sys/propose", map[string]any{"change": c}, &p); s != 200 {
		t.Fatalf("propose: %d", s)
	}
	var ap acpsys.Approved
	if s := jsonCall(t, cl, "POST", "/_sys/approve", acpsys.ApproveRequest{Hash: p.Hash, TOTP: code}, &ap); s != 200 {
		t.Fatalf("approve: %d", s)
	}
	return ap
}

func TestTwoHostsGossipThroughTheRelay(t *testing.T) {
	w := setup(t, func(_ *world, l *Link) { l.GossipEvery = time.Hour })
	cl := &tunnel.Client{Static: w.phone.kp, HostStatic: w.host.Keys.DHPub()}
	w.dial(t, cl)
	// A second host joins by the list (as the app does today).
	_, body := httpCall(t, cl, "GET", "/_sys/list", nil)
	var list struct {
		Entries []acpsys.Entry `json:"entries"`
	}
	_ = json.Unmarshal(body, &list)
	h2, err := acpsys.OpenHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h2.SetClock(func() time.Time { return w.now })
	add := w.phone.entry(list.Entries, acpsys.OpAdd, acpsys.KindHost, h2.Keys.SignPub(), h2.Keys.DHPub(), "box2")
	w.now = w.now.Add(30 * time.Second)
	b, _ := json.Marshal(map[string]any{"entry": add, "totp": acpsys.HOTP(secret, acpsys.TOTPCounter(w.now))})
	status, body := httpCall(t, cl, "POST", "/_sys/change", b)
	if status != 200 {
		t.Fatalf("add host: %d %s", status, body)
	}
	_ = json.Unmarshal(body, &list)
	w.now = w.now.Add(30 * time.Second)
	if _, err := h2.Join(list.Entries, secret, acpsys.HOTP(secret, acpsys.TOTPCounter(w.now)), w.relay.URL); err != nil {
		t.Fatal(err)
	}
	gw := gateway(t, "tok")
	t.Cleanup(gw.Close)
	l2log := &logBuf{}
	l2 := &Link{Host: h2, Relay: w.relay.URL, Gateway: gw.URL, Token: "tok", DirectPort: -1, NoWebRTC: true, GossipEvery: time.Hour, Logf: l2log.logf}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = l2.Run(ctx) }()
	testwait.Until(t, "the second host on the relay", 5*time.Second, l2.Up)
	// The legacy list's state: both hosts have the same, made from it.
	var st acpsys.SystemView
	if s := jsonCall(t, cl, "GET", "/_sys/state", nil, &st); s != 200 || len(st.Members) != 3 || !st.Legacy {
		t.Fatalf("state: %d %+v", s, st)
	}
	// A change at the first host reaches the second by gossip.
	w.now = w.now.Add(30 * time.Second)
	ap := logChange(t, cl, w.phone, acpsys.DraftRequest{Op: acpsys.OpRename, Name: "Home"}, acpsys.HOTP(secret, acpsys.TOTPCounter(w.now)))
	if ap.Fate.Status != acpsys.Applied {
		t.Fatalf("rename: %+v", ap)
	}
	testwait.Until(t, "the rename to reach the second host", 5*time.Second, func() bool {
		s := h2.State()
		return s != nil && s.Name == "Home"
	})
	// The second host acknowledges; the first learns it.
	testwait.Until(t, "the second host's ack to come back", 5*time.Second, func() bool {
		lc := w.host.LogCopy()
		for _, c := range lc.Entries {
			if c.Op == acpsys.OpAck && string(c.By) == string(h2.Keys.SignPub()) {
				return true
			}
		}
		return false
	})
	// History says what and how.
	var hist struct {
		History []acpsys.HistoryEntry `json:"history"`
	}
	if s := jsonCall(t, cl, "GET", "/_sys/history", nil, &hist); s != 200 || hist.History[len(hist.History)-1].Method != acpsys.ApproveTOTP {
		t.Fatalf("history: %+v", hist)
	}
	// The legacy list calls are refused now.
	w.now = w.now.Add(30 * time.Second)
	b, _ = json.Marshal(map[string]any{"entry": add, "totp": acpsys.HOTP(secret, acpsys.TOTPCounter(w.now))})
	if status, _ := httpCall(t, cl, "POST", "/_sys/change", b); status != 403 {
		t.Fatalf("a list change after the log moved: %d", status)
	}
	// A host of the system may gossip with another, nothing else.
	hk, _ := tunnel.KeypairFromPrivate(h2.Keys.DH.Bytes())
	hc := &tunnel.Client{Static: hk, HostStatic: w.host.Keys.DHPub()}
	w.dial(t, hc)
	if s, _ := httpCall(t, hc, "GET", "/agents", nil); s != 403 {
		t.Fatalf("a host peer reached the gateway: %d", s)
	}
	if s, _ := httpCall(t, hc, "GET", "/_sys/state", nil); s != 403 {
		t.Fatalf("a host peer read the state: %d", s)
	}
	// Another system's gossip is refused.
	if s := jsonCall(t, cl, "POST", "/_sys/gossip", acpsys.Gossip{System: make([]byte, 16)}, nil); s != 403 {
		t.Fatalf("another system's gossip: %d", s)
	}
	// The relay saw no names.
	if logs := w.rlog.all(); strings.Contains(logs, "Home") || strings.Contains(logs, "box2") {
		t.Fatalf("the relay's log names the system:\n%s", logs)
	}
}

func TestLockedDevice(t *testing.T) {
	w := setup(t, func(_ *world, l *Link) { l.LeaveGrace = 20 * time.Millisecond })
	cl := &tunnel.Client{Static: w.phone.kp, HostStatic: w.host.Keys.DHPub()}
	w.dial(t, cl)
	w.now = w.now.Add(30 * time.Second)
	logChange(t, cl, w.phone, acpsys.DraftRequest{Op: acpsys.OpSet, Subject: acpsys.SettingLockEnforce, Value: []byte("1")}, acpsys.HOTP(secret, acpsys.TOTPCounter(w.now)))
	if s, _ := httpCall(t, cl, "GET", "/agents", nil); s != http.StatusLocked {
		t.Fatalf("a locked device reached the gateway: %d", s)
	}
	if s, _ := httpCall(t, cl, "GET", "/_sys/state", nil); s != http.StatusLocked {
		t.Fatalf("a locked device read the state: %d", s)
	}
	w.now = w.now.Add(30 * time.Second)
	var u acpsys.Unlocked
	if s := jsonCall(t, cl, "POST", "/_sys/unlock", acpsys.UnlockRequest{TOTP: acpsys.HOTP(secret, acpsys.TOTPCounter(w.now))}, &u); s != 200 || len(u.Wrap) != 32 {
		t.Fatalf("unlock: %d", s)
	}
	if s, _ := httpCall(t, cl, "GET", "/agents", nil); s != 200 {
		t.Fatalf("unlocked, the gateway: %d", s)
	}
	if s := jsonCall(t, cl, "POST", "/_sys/lock", map[string]any{}, nil); s != 200 {
		t.Fatalf("lock: %d", s)
	}
	testwait.Until(t, "the locked device's session to close", 5*time.Second, func() bool {
		closed, _ := cl.S.Closed()
		return closed
	})
	cl = &tunnel.Client{Static: w.phone.kp, HostStatic: w.host.Keys.DHPub()}
	w.dial(t, cl)
	if s, _ := httpCall(t, cl, "GET", "/agents", nil); s != http.StatusLocked {
		t.Fatalf("after Lock: %d", s)
	}
	// The ticket from before the lock no longer unlocks.
	if s := jsonCall(t, cl, "POST", "/_sys/unlock", acpsys.UnlockRequest{Ticket: &u.Ticket}, nil); s != 401 {
		t.Fatalf("an old ticket: %d", s)
	}
}

func TestDirectPathRefusesAnotherSystemsOrigin(t *testing.T) {
	w := setup(t)
	addr := w.link.DirectAddr()
	if addr == nil {
		t.Fatal("no direct path")
	}
	mine := "http://" + w.host.Label() + ".localhost:7477"
	other := "http://" + strings.Repeat("ab", 16) + ".localhost:7477"
	for _, c := range []struct {
		origin string
		ok     bool
	}{{mine, true}, {other, false}} {
		u := "ws://127.0.0.1:" + strconv.Itoa(addr.Port) + "/tunnel/" + addr.Nonce
		ws, resp, err := websocket.DefaultDialer.Dial(u, http.Header{"Origin": {c.origin}})
		if c.ok && err != nil {
			t.Fatalf("%s: refused (%v)", c.origin, err)
		}
		if ws != nil {
			_ = ws.Close()
		}
		if !c.ok && (resp == nil || resp.StatusCode != http.StatusForbidden) {
			t.Fatalf("%s: not refused", c.origin)
		}
	}
}

// A passkey ceremony's origin on this machine is checked port and all
// (docs/desk-integrity.md): the host's own desk, on its gateway's port,
// passes; the same label on another local port, which the same passkey
// would answer (an rpId has no port), is refused. The app's hosts still
// pass, and the link tells the host where its own desk is.
func TestPasskeyOriginChecksThePort(t *testing.T) {
	w := setup(t)
	gw, err := url.Parse(w.link.Gateway)
	if err != nil {
		t.Fatal(err)
	}
	if w.host.Desk() != w.link.Gateway {
		t.Fatalf("the host's desk: %q", w.host.Desk())
	}
	port, _ := strconv.Atoi(gw.Port())
	other := port + 1
	for strings.HasSuffix(w.link.Relay, ":"+strconv.Itoa(other)) { // the loopback relay's port passes too
		other++
	}
	label := w.host.Label()
	check := w.host.OriginCheck()
	for _, c := range []struct {
		origin string
		ok     bool
	}{
		{"http://" + label + ".localhost:" + gw.Port(), true},
		{"http://" + label + ".localhost:" + strconv.Itoa(other), false},
		{"http://" + label + ".localhost", false},
		{"https://" + label + ".desk.example.test", true}, // serve --origin's host
		{"https://" + label + ".evil.example", false},
	} {
		if _, err := check(c.origin); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.origin, err)
		}
	}
}
