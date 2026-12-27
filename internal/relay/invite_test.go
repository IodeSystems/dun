package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpsys"

	"github.com/iodesystems/dun/internal/testwait"
)

func newKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func pubOf(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

func newSys() string {
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return acpsys.RelaySystemID(id)
}

func TestInviteMintAndVerify(t *testing.T) {
	op, other := newKey(t), newKey(t)
	exp := time.Now().Add(time.Hour).Truncate(time.Second)
	code, inv, err := MintInvite(op, exp, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 127 || strings.ToLower(code) != code {
		t.Fatalf("code %q (%d)", code, len(code))
	}
	got, err := ParseInvite(code, []ed25519.PublicKey{pubOf(other), pubOf(op)})
	if err != nil || got.ID != inv.ID || got.Uses != 3 || !got.Expires.Equal(exp) {
		t.Fatalf("%+v %v", got, err)
	}
	// Case, spaces and dashes do not matter.
	messy := strings.ToUpper(code[:40]) + " -\n" + code[40:]
	if _, err := ParseInvite(messy, []ed25519.PublicKey{pubOf(op)}); err != nil {
		t.Fatal("a reformatted invite was refused:", err)
	}
	// Another operator's key, or any altered byte, is refused.
	if _, err := ParseInvite(code, []ed25519.PublicKey{pubOf(other)}); err == nil {
		t.Fatal("an invite verified under another key")
	}
	raw, _ := b32.DecodeString(NormalizeCode(code))
	for i := range raw {
		alt := append([]byte(nil), raw...)
		alt[i] ^= 1
		if _, err := ParseInvite(b32.EncodeToString(alt), []ed25519.PublicKey{pubOf(op)}); err == nil {
			t.Fatalf("an invite altered at byte %d verified", i)
		}
	}
	if _, err := ParseInvite(code[:100], []ed25519.PublicKey{pubOf(op)}); err == nil {
		t.Fatal("a truncated invite verified")
	}
	// No expiry.
	code2, inv2, _ := MintInvite(op, time.Time{}, 1)
	if got, err := ParseInvite(code2, []ed25519.PublicKey{pubOf(op)}); err != nil || !got.Expires.IsZero() || got.ID != inv2.ID {
		t.Fatalf("%+v %v", got, err)
	}
	// A revocation is not an invite, and the other way round.
	rv, err := MintRevocation(op, RevokeInvite, inv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseInvite(rv, []ed25519.PublicKey{pubOf(op)}); err == nil {
		t.Fatal("a revocation passed as an invite")
	}
	if _, err := ParseRevocation(code, []ed25519.PublicKey{pubOf(op)}); err == nil {
		t.Fatal("an invite passed as a revocation")
	}
	if r, err := ParseRevocation(rv, []ed25519.PublicKey{pubOf(op)}); err != nil || r.Kind != RevokeInvite || r.ID != inv.ID {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := ParseRevocation(rv, []ed25519.PublicKey{pubOf(other)}); err == nil {
		t.Fatal("a revocation verified under another key")
	}
}

// inviteRelay is an invite-only relay for tests.
type inviteRelay struct {
	t   *testing.T
	op  ed25519.PrivateKey
	dir string
	s   *Server
	srv *httptest.Server

	lastPlate int
}

func newInviteRelay(t *testing.T, op ed25519.PrivateKey, dir string) *inviteRelay {
	t.Helper()
	s := New(t.Logf)
	s.MetricsToken = "0123456789abcdef"
	if err := s.EnableInvites([]ed25519.PublicKey{pubOf(op)}, dir); err != nil {
		t.Fatal(err)
	}
	s.Resolver = fakeDNS{}
	r := &inviteRelay{t: t, op: op, dir: dir, s: s, srv: httptest.NewServer(s)}
	t.Cleanup(r.srv.Close)
	return r
}

func (r *inviteRelay) invite(uses int, exp time.Time) string {
	code, _, err := MintInvite(r.op, exp, uses)
	if err != nil {
		r.t.Fatal(err)
	}
	return code
}

func (r *inviteRelay) post(path string, v any) (int, map[string]any) {
	r.t.Helper()
	b, _ := json.Marshal(v)
	resp, err := http.Post(r.srv.URL+path, "application/json", bytes.NewReader(b))
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func b64s(keys ...ed25519.PublicKey) []string {
	out := []string{}
	for _, k := range keys {
		out = append(out, base64.StdEncoding.EncodeToString(k))
	}
	return out
}

func toBytes(keys ...ed25519.PublicKey) [][]byte {
	out := [][]byte{}
	for _, k := range keys {
		out = append(out, k)
	}
	return out
}

// redeem redeems as a self-registering person@example.com ("Person"); the
// relay ignores them when the invite names its user.
func (r *inviteRelay) redeem(code, sys string, dev ed25519.PrivateKey, members ...ed25519.PublicKey) (int, map[string]any) {
	return r.redeemAs(code, sys, dev, "person@example.com", "Person", members...)
}

func (r *inviteRelay) redeemAs(code, sys string, dev ed25519.PrivateKey, email, name string, members ...ed25519.PublicKey) (int, map[string]any) {
	at := r.s.now().UnixMilli()
	msg := RedeemBytes(code, sys, pubOf(dev), at, toBytes(members...))
	if email != "" || name != "" {
		msg = RedeemUserBytes(code, sys, pubOf(dev), at, email, name, toBytes(members...))
	}
	sig := ed25519.Sign(dev, msg)
	return r.post("/relay/redeem", redeemReq{Invite: code, Sys: sys, Key: b64s(pubOf(dev))[0], Members: b64s(members...), At: at, Sig: base64.StdEncoding.EncodeToString(sig), Email: email, Name: name})
}

func (r *inviteRelay) vouch(sys string, by ed25519.PrivateKey, members ...ed25519.PublicKey) (int, map[string]any) {
	at := time.Now().UnixMilli()
	sig := ed25519.Sign(by, VouchBytes(sys, pubOf(by), at, toBytes(members...)))
	return r.post("/relay/vouch", vouchReq{Sys: sys, By: b64s(pubOf(by))[0], Members: b64s(members...), At: at, Sig: base64.StdEncoding.EncodeToString(sig)})
}

// allocate opens a code as member (nil: with no proof); it returns the
// relay's error, or "" and the open socket.
func (r *inviteRelay) allocate(member ed25519.PrivateKey) (string, *websocket.Conn) {
	r.t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial(wsURL(r.srv, "/relay/pair"), nil)
	if err != nil {
		r.t.Fatal(err)
	}
	req := map[string]any{"t": "allocate"}
	if member != nil {
		_ = ws.WriteJSON(map[string]string{"t": "challenge"})
		var c struct {
			T     string
			Nonce []byte
		}
		if err := ws.ReadJSON(&c); err != nil || c.T != "challenge" {
			r.t.Fatalf("no challenge: %v", err)
		}
		req["auth"] = map[string][]byte{"key": pubOf(member), "sig": ed25519.Sign(member, PairAuthBytes(c.Nonce, pubOf(member)))}
	}
	_ = ws.WriteJSON(req)
	var m map[string]any
	if err := ws.ReadJSON(&m); err != nil {
		r.t.Fatal(err)
	}
	if n, ok := m["n"].(float64); ok {
		r.lastPlate = int(n)
	}
	if m["t"] != "nameplate" {
		_ = ws.Close()
		e, _ := m["error"].(string)
		return e, nil
	}
	return "", ws
}

func (r *inviteRelay) claim(n int) string {
	ws, _, err := websocket.DefaultDialer.Dial(wsURL(r.srv, "/relay/pair"), nil)
	if err != nil {
		r.t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.WriteJSON(map[string]any{"t": "claim", "n": n})
	var m map[string]any
	_ = ws.ReadJSON(&m)
	if m["t"] == "peer" {
		return ""
	}
	e, _ := m["error"].(string)
	return e
}

// device dials mailbox mb; it returns the close code the relay ends it
// with (0: it stayed open). open is what the caller expects: an open
// mailbox is read for a window, a closed one until the close comes.
func (r *inviteRelay) device(mb string, open bool) int {
	r.t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial(wsURL(r.srv, "/relay/dev/"+mb), nil)
	if err != nil {
		r.t.Fatal(err)
	}
	defer ws.Close()
	end := testwait.Deadline(r.t)
	if open {
		end = time.Now().Add(300 * time.Millisecond) // testlint:timer a window: no close within it
	}
	_ = ws.SetReadDeadline(end)
	_, _, err = ws.ReadMessage()
	var ce *websocket.CloseError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return 0
}

func (r *inviteRelay) host(k ed25519.PrivateKey) (*HostLink, error) {
	return DialHost(context.Background(), r.srv.URL, k)
}

func (r *inviteRelay) metrics() string {
	req, _ := http.NewRequest("GET", r.srv.URL+"/metrics", nil)
	req.Header.Set("Authorization", "Bearer 0123456789abcdef")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func TestInviteOnly(t *testing.T) {
	op := newKey(t)
	r := newInviteRelay(t, op, t.TempDir())
	var info map[string]any
	resp, _ := http.Get(r.srv.URL + "/relay/info")
	_ = json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if info["invite"] != true {
		t.Fatalf("/relay/info: %v", info)
	}

	dev, host, dev2, host2 := newKey(t), newKey(t), newKey(t), newKey(t)
	sys := newSys()

	// Before any invite: refused at every entry point.
	if _, err := r.host(host); !errors.Is(err, ErrNotAdmitted) {
		t.Fatalf("host before admission: %v", err)
	}
	if c := r.device(acpsys.MailboxID(pubOf(host)), false); c != CloseNotAdmitted {
		t.Fatalf("device before admission: close %d", c)
	}
	if e, _ := r.allocate(nil); !strings.Contains(e, "invite-only") {
		t.Fatalf("allocate with no proof: %q", e)
	}
	if e, _ := r.allocate(dev); !strings.Contains(e, "invite-only") {
		t.Fatalf("allocate by a non-member: %q", e)
	}
	if e := r.claim(1); !strings.Contains(e, "no such code") {
		t.Fatalf("claim: %q", e)
	}
	if c, m := r.vouch(sys, dev, pubOf(host)); c != 403 || m["reason"] != "not_admitted" {
		t.Fatalf("vouch before admission: %d %v", c, m)
	}

	// Checking an invite spends nothing; redeeming admits the system with
	// the device.
	code := r.invite(1, time.Now().Add(time.Hour))
	if c, m := r.post("/relay/redeem", redeemReq{Invite: code, Check: true}); c != 200 {
		t.Fatalf("check: %d %v", c, m)
	}
	if c, m := r.redeem(code, sys, dev); c != 200 || m["ok"] != true {
		t.Fatalf("redeem: %d %v", c, m)
	}
	// Again (the app retrying): fine, and the invite is not spent twice.
	if c, m := r.redeem(code, sys, dev); c != 200 || m["already"] != true {
		t.Fatalf("redeem again: %d %v", c, m)
	}
	// A used-up invite is refused for another system, and on check.
	if c, m := r.redeem(code, newSys(), newKey(t)); c != 403 || m["reason"] != "used_up" {
		t.Fatalf("used up: %d %v", c, m)
	}
	if c, m := r.post("/relay/redeem", redeemReq{Invite: code, Check: true}); c != 403 || m["reason"] != "used_up" {
		t.Fatalf("check used up: %d %v", c, m)
	}

	// The member opens a code; the new host, not yet vouched, is refused.
	e, ws := r.allocate(dev)
	if e != "" {
		t.Fatalf("member allocate: %q", e)
	}
	ws.Close()
	if _, err := r.host(host); !errors.Is(err, ErrNotAdmitted) {
		t.Fatalf("unvouched host: %v", err)
	}
	// Vouched by the device (adding it): the host is on, and devices reach it.
	if c, m := r.vouch(sys, dev, pubOf(host)); c != 200 {
		t.Fatalf("vouch: %d %v", c, m)
	}
	h, err := r.host(host)
	if err != nil {
		t.Fatal("vouched host:", err)
	}
	defer h.Close()
	if c := r.device(h.Mailbox, true); c != 0 {
		t.Fatalf("device to an admitted host: close %d", c)
	}
	// A host of the system that is offline: "host offline", not refused.
	if c, _ := r.vouch(sys, dev, pubOf(host2)); c != 200 {
		t.Fatal("vouch host2")
	}
	if c := r.device(acpsys.MailboxID(pubOf(host2)), false); c != 4404 {
		t.Fatalf("offline admitted host: close %d", c)
	}
	// A second device, added by the first: it opens codes with no invite.
	if c, _ := r.vouch(sys, dev, pubOf(dev2)); c != 200 {
		t.Fatal("vouch dev2")
	}
	if e, ws := r.allocate(dev2); e != "" {
		t.Fatalf("second device allocate: %q", e)
	} else {
		ws.Close()
	}
	// Anyone with a member's code claims it (the newcomer it adds).
	_, ws = r.allocate(dev)
	if e := r.claim(r.lastPlate); e != "" {
		t.Fatalf("claim of a member's code: %q", e)
	}
	ws.Close()

	// Outsiders cannot ride the admission.
	out, outHost := newKey(t), newKey(t)
	if c, m := r.vouch(sys, out, pubOf(outHost)); c != 403 || m["reason"] != "not_admitted" {
		t.Fatalf("an outsider's vouch into the system: %d %v", c, m)
	}
	// Signed with another key than the one named.
	at := time.Now().UnixMilli()
	forged := vouchReq{Sys: sys, By: b64s(pubOf(dev))[0], Members: b64s(pubOf(outHost)), At: at, Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(out, VouchBytes(sys, pubOf(dev), at, toBytes(pubOf(outHost)))))}
	if c, m := r.post("/relay/vouch", forged); c != 403 || m["reason"] != "bad_signature" {
		t.Fatalf("a forged vouch: %d %v", c, m)
	}
	// An outsider's own good invite, aimed at the admitted system: refused,
	// and the invite is not spent.
	code2 := r.invite(1, time.Time{})
	if c, m := r.redeem(code2, sys, out, pubOf(outHost)); c != 403 || m["reason"] != "not_member" {
		t.Fatalf("an outsider's redeem into the system: %d %v", c, m)
	}
	if _, err := r.host(outHost); !errors.Is(err, ErrNotAdmitted) {
		t.Fatalf("the outsider's host got in: %v", err)
	}
	if c, _ := r.redeem(code2, newSys(), out); c != 200 {
		t.Fatal("the outsider's invite was spent by the refused try")
	}
	// A stale or altered redemption.
	code3 := r.invite(1, time.Time{})
	old := time.Now().Add(-time.Hour).UnixMilli()
	k := newKey(t)
	s3 := newSys()
	stale := redeemReq{Invite: code3, Sys: s3, Key: b64s(pubOf(k))[0], At: old, Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(k, RedeemBytes(code3, s3, pubOf(k), old, nil)))}
	if c, m := r.post("/relay/redeem", stale); c != 403 || m["reason"] != "stale" {
		t.Fatalf("stale: %d %v", c, m)
	}
	stale.At = time.Now().UnixMilli() // the signature no longer covers it
	if c, m := r.post("/relay/redeem", stale); c != 403 || m["reason"] != "bad_signature" {
		t.Fatalf("altered: %d %v", c, m)
	}
	// Expired, and another operator's.
	if c, m := r.redeem(r.invite(1, time.Now().Add(-time.Second)), newSys(), newKey(t)); c != 403 || m["reason"] != "expired" {
		t.Fatalf("expired: %d %v", c, m)
	}
	foreign, _, _ := MintInvite(newKey(t), time.Time{}, 1)
	if c, m := r.redeem(foreign, newSys(), newKey(t)); c != 403 || m["reason"] != "bad_code" {
		t.Fatalf("foreign: %d %v", c, m)
	}

	met := r.metrics()
	for _, want := range []string{
		"dun_relay_invite_only 1",
		"dun_relay_systems_admitted 2",
		"dun_relay_invites_redeemed_total 2",
		`dun_relay_invites_refused_total{reason="used_up"} 2`,
		`dun_relay_invites_refused_total{reason="not_member"} 1`,
		`dun_relay_not_admitted_total{at="host"} 3`,
		`dun_relay_not_admitted_total{at="device"} 1`,
		`dun_relay_not_admitted_total{at="pair"} 2`,
	} {
		if !strings.Contains(met, want+"\n") {
			t.Errorf("metrics lack %q:\n%s", want, met)
		}
	}
	if strings.Contains(met, sys) || strings.Contains(met, code[:20]) {
		t.Error("the metrics name a system or an invite")
	}
}

func TestInviteRevokeAndRestart(t *testing.T) {
	op := newKey(t)
	dir := t.TempDir()
	r := newInviteRelay(t, op, dir)
	dev, host := newKey(t), newKey(t)
	sys := newSys()
	used := r.invite(1, time.Time{})
	// The grandfather route: an existing system redeems naming its hosts.
	if c, m := r.redeem(used, sys, dev, pubOf(host)); c != 200 {
		t.Fatalf("redeem: %d %v", c, m)
	}
	h, err := r.host(host)
	if err != nil {
		t.Fatal("the named host:", err)
	}
	h.Close()
	spare := r.invite(5, time.Time{})
	inv, _ := ParseInvite(spare, []ed25519.PublicKey{pubOf(op)})

	// A restart (a new relay on the same state) keeps it all.
	r2 := newInviteRelay(t, op, dir)
	h, err = r2.host(host)
	if err != nil {
		t.Fatal("after a restart:", err)
	}
	if e, ws := r2.allocate(dev); e != "" {
		t.Fatalf("allocate after a restart: %q", e)
	} else {
		ws.Close()
	}
	if c, m := r2.redeem(used, newSys(), newKey(t)); c != 403 || m["reason"] != "used_up" {
		t.Fatalf("a used invite after a restart: %d %v", c, m)
	}

	// Revoking the system drops its host and refuses it after.
	rv, _ := MintRevocation(op, RevokeSystem, sys)
	if c, m := r2.post("/relay/revoke", map[string]string{"revocation": rv}); c != 200 {
		t.Fatalf("revoke: %d %v", c, m)
	}
	select {
	case <-h.Done():
	case <-testwait.After(t):
		t.Fatal("the revoked system's host stayed on")
	}
	if _, err := r2.host(host); !errors.Is(err, ErrNotAdmitted) {
		t.Fatalf("revoked host: %v", err)
	}
	if e, _ := r2.allocate(dev); !strings.Contains(e, "invite-only") {
		t.Fatalf("revoked allocate: %q", e)
	}
	if c, m := r2.redeem(spare, sys, dev); c != 403 || m["reason"] != "system_revoked" {
		t.Fatalf("a revoked system redeeming again: %d %v", c, m)
	}
	// Revoking an invite stops its unused uses.
	rv2, _ := MintRevocation(op, RevokeInvite, inv.ID)
	if c, _ := r2.post("/relay/revoke", map[string]string{"revocation": rv2}); c != 200 {
		t.Fatal("revoke invite")
	}
	if c, m := r2.redeem(spare, newSys(), newKey(t)); c != 403 || m["reason"] != "revoked" {
		t.Fatalf("a revoked invite: %d %v", c, m)
	}
	// A revocation signed by anyone else is refused.
	bad, _ := MintRevocation(newKey(t), RevokeInvite, "0011223344556677")
	if c, _ := r2.post("/relay/revoke", map[string]string{"revocation": bad}); c != 403 {
		t.Fatal("a foreign revocation was applied")
	}
	// And all of it survives another restart.
	r3 := newInviteRelay(t, op, dir)
	if _, err := r3.host(host); !errors.Is(err, ErrNotAdmitted) {
		t.Fatalf("revoked host after a restart: %v", err)
	}
	if c, m := r3.redeem(spare, newSys(), newKey(t)); c != 403 || m["reason"] != "revoked" {
		t.Fatalf("a revoked invite after a restart: %d %v", c, m)
	}
}

func TestInvitePlateShare(t *testing.T) {
	r := newInviteRelay(t, newKey(t), t.TempDir())
	dev := newKey(t)
	if c, _ := r.redeem(r.invite(1, time.Time{}), newSys(), dev); c != 200 {
		t.Fatal("redeem")
	}
	var open []*websocket.Conn
	defer func() {
		for _, ws := range open {
			ws.Close()
		}
	}()
	for i := 0; i < maxPlatesPerSystem; i++ {
		e, ws := r.allocate(dev)
		if e != "" {
			t.Fatalf("plate %d: %q", i, e)
		}
		open = append(open, ws)
	}
	if e, _ := r.allocate(dev); !strings.Contains(e, "too many codes") {
		t.Fatalf("past the share: %q", e)
	}
	// Another system still gets codes.
	dev2 := newKey(t)
	if c, _ := r.redeem(r.invite(1, time.Time{}), newSys(), dev2); c != 200 {
		t.Fatal("redeem 2")
	}
	if e, ws := r.allocate(dev2); e != "" {
		t.Fatalf("another system: %q", e)
	} else {
		ws.Close()
	}
}

func TestOpenRelayUnchanged(t *testing.T) {
	s := New(nil)
	srv := httptest.NewServer(s)
	defer srv.Close()
	r := &inviteRelay{t: t, srv: srv}
	resp, _ := http.Get(srv.URL + "/relay/info")
	var info map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if info["invite"] != false {
		t.Fatalf("/relay/info: %v", info)
	}
	h, err := r.host(newKey(t))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if e, ws := r.allocate(nil); e != "" {
		t.Fatalf("open allocate: %q", e)
	} else {
		ws.Close()
	}
	// A client that proves membership anyway is fine too.
	if e, ws := r.allocate(newKey(t)); e != "" {
		t.Fatalf("open allocate with a proof: %q", e)
	} else {
		ws.Close()
	}
	if c := r.device("00112233445566778899aabbccddeeff", false); c != 4404 {
		t.Fatalf("open relay, no host: %d", c)
	}
	if c, m := r.vouch(newSys(), newKey(t), pubOf(newKey(t))); c != 200 || m["open"] != true {
		t.Fatalf("open vouch: %d %v", c, m)
	}
	if c, m := r.post("/relay/redeem", redeemReq{Invite: "x", Check: true}); c != 409 || m["reason"] != "open" {
		t.Fatalf("open redeem: %d %v", c, m)
	}
}
