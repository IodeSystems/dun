package relay

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
)

// fakeDNS: example.com and example.org take mail (MX); a.example.net has
// only an address; anything else is unknown.
type fakeDNS struct{}

func (fakeDNS) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	switch name {
	case "example.com", "example.org":
		return []*net.MX{{Host: "mx." + name + ".", Pref: 10}}, nil
	case "nullmx.example.com":
		return []*net.MX{{Host: ".", Pref: 0}}, nil
	}
	return nil, errors.New("no such host")
}

func (fakeDNS) LookupHost(_ context.Context, name string) ([]string, error) {
	if name == "a.example.net" {
		return []string{"192.0.2.1"}, nil
	}
	return nil, errors.New("no such host")
}

// fakeMailer keeps what it is asked to send.
type fakeMailer struct {
	mu   sync.Mutex
	sent []Mail
	fail bool
}

func (f *fakeMailer) Send(_ context.Context, m Mail) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errors.New("the fake mailer fails")
	}
	f.sent = append(f.sent, m)
	return nil
}

var sixDigits = regexp.MustCompile(`\b\d{6}\b`)

// lastCode is the code in the last mail to to.
func (f *fakeMailer) lastCode(t *testing.T, to string) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.sent) - 1; i >= 0; i-- {
		if f.sent[i].To == to {
			return sixDigits.FindString(f.sent[i].Text)
		}
	}
	t.Fatalf("no mail to %s", to)
	return ""
}

func (f *fakeMailer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

// logCapture keeps every log line.
type logCapture struct {
	mu    sync.Mutex
	lines []string
}

func (l *logCapture) logf(format string, a ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, a...))
}

func (l *logCapture) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// clock is a relay clock the test moves.
type clock struct{ off atomic.Int64 }

func (c *clock) now() time.Time             { return time.Now().Add(time.Duration(c.off.Load())) }
func (c *clock) advance(d time.Duration)    { c.off.Add(int64(d)) }
func (r *inviteRelay) useClock(c *clock)    { r.s.SetClock(c.now) }
func (r *inviteRelay) useLog(l *logCapture) { r.s.Logf = l.logf }
func (r *inviteRelay) useMailer(m Mailer)   { _ = r.s.SetMailer(m, false) }
func (r *inviteRelay) operator(k ed25519.PrivateKey, op, sys string, u *User) (int, map[string]any) {
	path := "/relay/user"
	if op == OpSystems {
		path = "/relay/systems"
	}
	return r.post(path, SignOperator(k, op, sys, u))
}

// asMember signs a member request with dev at the relay's time.
func (r *inviteRelay) asMember(path, sys string, dev ed25519.PrivateKey, at time.Time, op, email, name, code string) (int, map[string]any) {
	ms := at.UnixMilli()
	var msg []byte
	if path == "/relay/admitted" {
		msg = AdmittedBytes(sys, pubOf(dev), ms)
	} else {
		msg = VerifyBytes(sys, pubOf(dev), ms, op, email, name, code)
	}
	return r.post(path, memberReq{Sys: sys, Key: b64s(pubOf(dev))[0], At: ms, Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(dev, msg)), Op: op, Email: email, Name: name, Code: code})
}

func (r *inviteRelay) userInvite(u User) string {
	code, _, err := MintInvite(r.op, time.Now().Add(time.Hour), 1, u)
	if err != nil {
		r.t.Fatal(err)
	}
	return code
}

func userOf(m map[string]any) map[string]any {
	u, _ := m["user"].(map[string]any)
	return u
}

func TestInviteCarriesUser(t *testing.T) {
	op := newKey(t)
	keys := []ed25519.PublicKey{pubOf(op)}
	u := User{ID: "carl", Email: "carl@example.com", Name: "Carl Ö"}
	code, inv, err := MintInvite(op, time.Time{}, 2, u)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseInvite(strings.ToUpper(code), keys)
	if err != nil || got.ID != inv.ID || got.Uses != 2 || got.User == nil || got.User.ID != "carl" || got.User.Email != u.Email || got.User.Name != u.Name {
		t.Fatalf("%+v %v", got, err)
	}
	// Every altered byte, the user's included, is refused; so is the
	// same body with another email put in and the signature kept.
	raw, _ := b32.DecodeString(NormalizeCode(code))
	for i := range raw {
		alt := append([]byte(nil), raw...)
		alt[i] ^= 1
		if _, err := ParseInvite(b32.EncodeToString(alt), keys); err == nil {
			t.Fatalf("an invite altered at byte %d verified", i)
		}
	}
	forged := strings.Replace(string(raw), "carl@example.com", "evil@example.com", 1)
	if _, err := ParseInvite(b32.EncodeToString([]byte(forged)), keys); err == nil {
		t.Fatal("an invite with its email replaced verified")
	}
	// A version 2 body passed off as version 1 (or the other way) fails.
	v1 := append([]byte(nil), raw...)
	v1[0] = 1
	if _, err := ParseInvite(b32.EncodeToString(v1), keys); err == nil {
		t.Fatal("a version 2 invite passed as version 1")
	}
	// No user: still version 1, 127 characters, and parses with no user.
	old, _, _ := MintInvite(op, time.Time{}, 1)
	if got, err := ParseInvite(old, keys); len(old) != 127 || err != nil || got.User != nil {
		t.Fatalf("%d %+v %v", len(old), got, err)
	}
	// Bad users are refused when minting.
	for _, bad := range []User{{ID: "carl@example.com"}, {ID: ""}, {ID: "x", Email: "nope"}, {ID: "x", Name: "a\nb"}, {ID: strings.Repeat("x", 65)}} {
		if _, _, err := MintInvite(op, time.Time{}, 1, bad); err == nil {
			t.Errorf("minted an invite for %+v", bad)
		}
	}
	if id := NewUserID(); !validUserID(id) || !strings.HasPrefix(id, "u_") || len(id) != 18 {
		t.Fatalf("NewUserID: %q", id)
	}
	// A user revocation round-trips, and is not a system's.
	rv, err := MintRevocation(op, RevokeUser, "carl")
	if err != nil {
		t.Fatal(err)
	}
	if r, err := ParseRevocation(rv, keys); err != nil || r.Kind != RevokeUser || r.ID != "carl" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := MintRevocation(op, RevokeUser, "a@b.c"); err == nil {
		t.Fatal("revoked an email as a user id")
	}
}

func TestRedeemBindsUserAndRevokeUser(t *testing.T) {
	op := newKey(t)
	r := newInviteRelay(t, op, t.TempDir())
	carl := User{ID: "carl", Email: "carl@example.com", Name: "Carl"}
	devA, devB := newKey(t), newKey(t)
	sysA, sysB := newSys(), newSys()
	// The invite names the user: the redeemer's own details are ignored,
	// and the operator's email counts as verified.
	if st, m := r.redeemAs(r.userInvite(carl), sysA, devA, "", ""); st != 200 || userOf(m)["id"] != "carl" || userOf(m)["emailVerified"] != true {
		t.Fatalf("redeem: %d %v", st, m)
	}
	if st, m := r.redeemAs(r.userInvite(carl), sysB, devB, "other@example.com", "Other"); st != 200 || userOf(m)["email"] != "carl@example.com" {
		t.Fatalf("redeem: %d %v", st, m)
	}
	for _, sys := range []string{sysA, sysB} {
		if u, ok := r.s.UserOf(sys); !ok || u != (User{ID: "carl", Email: "carl@example.com", Name: "Carl", EmailVerified: true}) {
			t.Fatalf("UserOf(%s): %+v %v", sys, u, ok)
		}
	}
	// Another user's system is untouched by carl's revocation.
	sysC, devC := newSys(), newKey(t)
	if st, _ := r.redeemAs(r.userInvite(User{ID: "dana"}), sysC, devC, "", ""); st != 200 {
		t.Fatal("redeem dana")
	}
	h, err := r.host(devA)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	rv, _ := MintRevocation(op, RevokeUser, "carl")
	if st, m := r.post("/relay/revoke", map[string]string{"revocation": rv}); st != 200 {
		t.Fatalf("revoke: %d %v", st, m)
	}
	for sys, want := range map[string]bool{sysA: false, sysB: false, sysC: true} {
		var m map[string]any
		resp, _ := http.Get(r.srv.URL + "/relay/admitted?sys=" + sys)
		_ = json.NewDecoder(resp.Body).Decode(&m)
		resp.Body.Close()
		if m["admitted"] != want {
			t.Errorf("%s admitted: %v, want %v", sys[:8], m["admitted"], want)
		}
	}
	// carl's host was dropped; a later invite for carl admits nothing.
	select {
	case <-h.Done():
	case <-testwait.After(t):
		t.Fatal("a revoked user's host stayed on")
	}
	if _, err := r.host(devA); !errors.Is(err, ErrNotAdmitted) {
		t.Fatalf("a revoked user's host: %v", err)
	}
	if st, m := r.redeemAs(r.userInvite(carl), newSys(), newKey(t), "", ""); st != 403 || m["reason"] != "user_revoked" {
		t.Fatalf("a revoked user's invite: %d %v", st, m)
	}
	if !strings.Contains(r.metrics(), `dun_relay_revocations_total{kind="user"} 1`) {
		t.Fatal("no user revocation counted")
	}
}

func TestOperatorUserSetAndListing(t *testing.T) {
	op, other := newKey(t), newKey(t)
	r := newInviteRelay(t, op, t.TempDir())
	dev, sys := newKey(t), newSys()
	if st, m := r.redeem(r.invite(1, time.Time{}), sys, dev); st != 200 {
		t.Fatalf("redeem: %d %v", st, m)
	}
	carl := &User{ID: "carl", Email: "carl@example.com", Name: "Carl"}

	// Listing and setting need the operator's signature.
	if st, m := r.operator(other, OpSystems, "", nil); st != 403 || m["reason"] != "bad_signature" {
		t.Fatalf("list by another key: %d %v", st, m)
	}
	if st, m := r.operator(other, OpUserSet, sys, carl); st != 403 || m["reason"] != "bad_signature" {
		t.Fatalf("set by another key: %d %v", st, m)
	}
	unsigned := SignOperator(op, OpUserSet, sys, carl)
	unsigned.Sig = ""
	if st, _ := r.post("/relay/user", unsigned); st != 403 {
		t.Fatal("an unsigned statement was applied")
	}
	// A statement for one op is not another's; nor for another system.
	q := SignOperator(op, OpSystems, sys, nil)
	if st, _ := r.post("/relay/user", q); st != 403 {
		t.Fatal("a listing passed as a user set")
	}
	alt := SignOperator(op, OpUserSet, sys, carl)
	alt.Sys = newSys()
	if st, _ := r.post("/relay/user", alt); st != 403 {
		t.Fatal("a statement applied to another system")
	}
	altU := SignOperator(op, OpUserSet, sys, carl)
	altU.User = &User{ID: "carl", Email: "evil@example.com"}
	if st, _ := r.post("/relay/user", altU); st != 403 {
		t.Fatal("a statement with its email changed applied")
	}

	set := SignOperator(op, OpUserSet, sys, carl)
	if st, m := r.post("/relay/user", set); st != 200 || userOf(m)["emailVerified"] != true {
		t.Fatalf("set: %d %v", st, m)
	}
	if u, _ := r.s.UserOf(sys); u.ID != "carl" || u.Email != "carl@example.com" || !u.EmailVerified {
		t.Fatalf("UserOf: %+v", u)
	}
	// Replayed, it is refused (its nonce); so is an older statement.
	if st, m := r.post("/relay/user", set); st != 403 || m["reason"] != "replay" {
		t.Fatalf("replay: %d %v", st, m)
	}
	older := SignOperator(op, OpUserSet, sys, &User{ID: "old"})
	newer := SignOperator(op, OpUserSet, sys, &User{ID: "new"})
	newer.At = older.At + 1
	newer.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(op, OperatorBytes(newer.Op, newer.Sys, newer.User, newer.At, mustHex(t, newer.Nonce))))
	if st, m := r.post("/relay/user", newer); st != 200 {
		t.Fatalf("newer: %d %v", st, m)
	}
	if st, m := r.post("/relay/user", older); st != 403 || m["reason"] != "replay" {
		t.Fatalf("an older statement after a newer one: %d %v", st, m)
	}
	// A stale one is refused.
	stale := SignOperator(op, OpUserSet, sys, carl)
	stale.At -= int64(time.Hour / time.Millisecond)
	stale.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(op, OperatorBytes(stale.Op, stale.Sys, stale.User, stale.At, mustHex(t, stale.Nonce))))
	if st, m := r.post("/relay/user", stale); st != 403 || m["reason"] != "stale" {
		t.Fatalf("stale: %d %v", st, m)
	}
	if st, _ := r.operator(op, OpUserSet, newSys(), carl); st != 404 {
		t.Fatal("set a user on a system that is not admitted")
	}
	again := SignOperator(op, OpUserSet, sys, carl)
	again.At = newer.At + 1
	again.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(op, OperatorBytes(again.Op, again.Sys, again.User, again.At, mustHex(t, again.Nonce))))
	if st, m := r.post("/relay/user", again); st != 200 {
		t.Fatalf("set carl again: %d %v", st, m)
	}

	// The listing: every system, or one, with its user.
	st, m := r.operator(op, OpSystems, "", nil)
	list, _ := m["systems"].([]any)
	if st != 200 || len(list) != 1 {
		t.Fatalf("list: %d %v", st, m)
	}
	e := list[0].(map[string]any)
	if e["sys"] != sys || e["members"] != float64(1) || userOf(e)["email"] != "carl@example.com" {
		t.Fatalf("entry: %v", e)
	}
	if _, m := r.operator(op, OpSystems, newSys(), nil); len(m["systems"].([]any)) != 0 {
		t.Fatal("a filter for another system listed this one")
	}

	// A member of the system is told its user when it signs; nobody is
	// told on the unsigned GET; another system's member is not told.
	resp, _ := http.Get(r.srv.URL + "/relay/admitted?sys=" + sys)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(b), "carl") {
		t.Fatalf("GET /relay/admitted told the user: %s", b)
	}
	if st, m := r.asMember("/relay/admitted", sys, dev, time.Now(), "", "", "", ""); st != 200 || userOf(m)["email"] != "carl@example.com" || m["member"] != true {
		t.Fatalf("member: %d %v", st, m)
	}
	if st, m := r.asMember("/relay/admitted", sys, newKey(t), time.Now(), "", "", "", ""); st != 200 || m["user"] != nil || m["admitted"] != true {
		t.Fatalf("outsider: %d %v", st, m)
	}
	if st, _ := r.asMember("/relay/admitted", sys, dev, time.Now().Add(-time.Hour), "", "", "", ""); st != 403 {
		t.Fatal("a stale member request was answered")
	}

	// It all outlasts a restart.
	r2 := newInviteRelay(t, op, r.dir)
	if u, ok := r2.s.UserOf(sys); !ok || u.ID != "carl" {
		t.Fatalf("after a restart: %+v", u)
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b := make([]byte, len(s)/2)
	if _, err := fmt.Sscanf(s, "%x", &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSelfRegisteredUser(t *testing.T) {
	op := newKey(t)
	r := newInviteRelay(t, op, t.TempDir())
	var clk clock
	r.useClock(&clk)
	logs := &logCapture{}
	r.useLog(logs)

	// Bad details are refused at entry, spending nothing: at the check
	// (before the authenticator step), and at the redemption.
	inv := r.invite(1, time.Time{})
	if st, m := r.post("/relay/redeem", map[string]any{"invite": inv, "check": true}); st != 200 || m["user"] != false || m["mail"] != false {
		t.Fatalf("check: %d %v", st, m)
	}
	if st, m := r.post("/relay/redeem", map[string]any{"invite": inv, "check": true, "email": "pat@nomail.example.com", "name": "Pat"}); st != 403 || m["reason"] != "bad_email" {
		t.Fatalf("check a domain that takes no mail: %d %v", st, m)
	}
	if st, m := r.post("/relay/redeem", map[string]any{"invite": r.userInvite(User{ID: "carl"}), "check": true}); st != 200 || m["user"] != true {
		t.Fatalf("check a user's invite: %d %v", st, m)
	}
	for _, c := range []struct{ email, name, reason string }{
		{"", "", "need_user"},
		{"not-an-email", "Pat", "bad_email"},
		{"pat@example", "Pat", "bad_email"},
		{"Pat <pat@example.com>", "Pat", "bad_email"},
		{"pat@nomail.example.com", "Pat", "bad_email"},
		{"pat@nullmx.example.com", "Pat", "bad_email"},
		{"pat@example.com", "", "bad_name"},
		{"pat@example.com", "Pat\x07", "bad_name"},
		{"pat@example.com", strings.Repeat("P", 65), "bad_name"},
	} {
		if st, m := r.redeemAs(inv, newSys(), newKey(t), c.email, c.name); st != 403 || m["reason"] != c.reason {
			t.Errorf("%q %q: %d %v, want %s", c.email, c.name, st, m, c.reason)
		}
	}

	// No mailer: redeeming still admits, with the email unconfirmed.
	dev, sys := newKey(t), newSys()
	st, m := r.redeemAs(inv, sys, dev, "pat@EXAMPLE.com", "  Pat  ")
	if st != 200 || m["code_sent"] != nil {
		t.Fatalf("redeem: %d %v", st, m)
	}
	u, _ := r.s.UserOf(sys)
	if !strings.HasPrefix(u.ID, "u_") || u.Email != "pat@example.com" || u.Name != "Pat" || u.EmailVerified {
		t.Fatalf("user: %+v", u)
	}
	if !r.s.admittedMailbox(memberIDs(toBytes(pubOf(dev)))[0]) {
		t.Fatal("an unconfirmed email held the system back")
	}
	if _, m := r.asMember("/relay/admitted", sys, dev, clk.now(), "", "", "", ""); m["mail"] != false {
		t.Fatalf("admitted: %v", m)
	}
	if st, m := r.asMember("/relay/verify", sys, dev, clk.now(), "send", "", "", ""); st != 403 || m["reason"] != "no_mailer" {
		t.Fatalf("send with no mailer: %d %v", st, m)
	}
	// An address with only an A record takes mail.
	if st, m := r.redeemAs(r.invite(1, time.Time{}), newSys(), newKey(t), "pat@a.example.net", "Pat"); st != 200 {
		t.Fatalf("A-only domain: %d %v", st, m)
	}

	// A mailer: the person sends a code from the System dialog.
	ml := &fakeMailer{}
	r.useMailer(ml)
	send := func(email, name string) (int, map[string]any) {
		return r.asMember("/relay/verify", sys, dev, clk.now(), "send", email, name, "")
	}
	confirm := func(code string) (int, map[string]any) {
		return r.asMember("/relay/verify", sys, dev, clk.now(), "confirm", "", "", code)
	}
	if st, m := send("", ""); st != 200 {
		t.Fatalf("send: %d %v", st, m)
	}
	code := ml.lastCode(t, "pat@example.com")
	// Again within the minute: refused.
	if st, m := send("", ""); st != 403 || m["reason"] != "too_soon" {
		t.Fatalf("too soon: %d %v", st, m)
	}
	// Wrong codes count; the fifth ends the code.
	wrong := "000000"
	if wrong == code {
		wrong = "111111"
	}
	for i := 1; i <= codeTries; i++ {
		st, m := confirm(wrong)
		want := "wrong_code"
		if i == codeTries {
			want = "too_many_tries"
		}
		if st != 403 || m["reason"] != want {
			t.Fatalf("wrong %d: %d %v", i, st, m)
		}
	}
	if st, m := confirm(code); st != 403 || m["reason"] != "too_many_tries" {
		t.Fatalf("right code after too many tries: %d %v", st, m)
	}
	// A new code; it expires after 10 minutes.
	clk.advance(sendGap)
	if st, m := send("", ""); st != 200 {
		t.Fatalf("send: %d %v", st, m)
	}
	code = ml.lastCode(t, "pat@example.com")
	clk.advance(codeTTL)
	if st, m := confirm(code); st != 403 || m["reason"] != "code_expired" {
		t.Fatalf("expired: %d %v", st, m)
	}
	// Another, confirmed: only emailVerified changes.
	if st, m := send("", ""); st != 200 {
		t.Fatalf("send: %d %v", st, m)
	}
	if st, m := confirm(ml.lastCode(t, "pat@example.com")); st != 200 || userOf(m)["emailVerified"] != true {
		t.Fatalf("confirm: %d %v", st, m)
	}
	id := u.ID
	if u, _ = r.s.UserOf(sys); u.ID != id || !u.EmailVerified || u.Email != "pat@example.com" {
		t.Fatalf("confirmed: %+v", u)
	}
	// Changing the email re-verifies; the confirmed one stays until then.
	clk.advance(sendGap)
	if st, m := send("pat@example.org", ""); st != 200 {
		t.Fatalf("change: %d %v", st, m)
	}
	if u, _ = r.s.UserOf(sys); u.Email != "pat@example.com" || !u.EmailVerified {
		t.Fatalf("while changing: %+v", u)
	}
	if _, m := r.asMember("/relay/admitted", sys, dev, clk.now(), "", "", "", ""); m["pending"].(map[string]any)["email"] != "pat@example.org" {
		t.Fatalf("pending: %v", m)
	}
	if st, _ := confirm(ml.lastCode(t, "pat@example.org")); st != 200 {
		t.Fatal("confirm the new email")
	}
	if u, _ = r.s.UserOf(sys); u.Email != "pat@example.org" || !u.EmailVerified || u.ID != id {
		t.Fatalf("changed: %+v", u)
	}
	// Only a member may send or confirm.
	if st, m := r.asMember("/relay/verify", sys, newKey(t), clk.now(), "send", "x@example.com", "", ""); st != 403 || m["reason"] != "not_admitted" {
		t.Fatalf("outsider: %d %v", st, m)
	}

	// With a mailer, redeeming mails the code at once.
	dev2, sys2 := newKey(t), newSys()
	if st, m := r.redeemAs(r.invite(1, time.Time{}), sys2, dev2, "sam@example.com", "Sam"); st != 200 || m["code_sent"] != true {
		t.Fatalf("redeem: %d %v", st, m)
	}
	if st, _ := r.asMember("/relay/verify", sys2, dev2, clk.now(), "confirm", "", "", ml.lastCode(t, "sam@example.com")); st != 200 {
		t.Fatal("confirm sam")
	}
	// The per-address limit: five codes an hour to one address, across
	// systems.
	before := ml.count()
	for i := 0; i < sendsPerHour+1; i++ {
		clk.advance(sendGap)
		r.asMember("/relay/verify", sys, dev, clk.now(), "send", "lee@example.com", "", "")
	}
	if got := ml.count() - before; got != sendsPerHour {
		t.Fatalf("%d codes to one address in an hour", got)
	}

	// The emails were never logged, counted or told unsigned.
	all := logs.text() + r.metrics()
	for _, path := range []string{"/relay/info", "/relay/admitted?sys=" + sys, "/relay/admitted?sys=" + sys2} {
		resp, _ := http.Get(r.srv.URL + path)
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		all += string(b)
	}
	for _, e := range []string{"pat@", "sam@", "lee@", "example.org", "example.com"} {
		if strings.Contains(all, e) {
			t.Errorf("%q in the logs, metrics or an unsigned answer:\n%s", e, all)
		}
	}
	if !strings.Contains(logs.text(), id) {
		t.Error("the user id was not logged")
	}
	// The state file is the operator's alone.
	fi, err := os.Stat(filepath.Join(r.dir, AdmitFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("admissions.json: %v %v", fi.Mode(), err)
	}
}

func TestOperatorUserNeedsNoVerification(t *testing.T) {
	op := newKey(t)
	r := newInviteRelay(t, op, t.TempDir())
	ml := &fakeMailer{}
	r.useMailer(ml)
	if st, m := r.redeemAs(r.userInvite(User{ID: "carl", Email: "carl@example.com"}), newSys(), newKey(t), "", ""); st != 200 || m["code_sent"] != nil || userOf(m)["emailVerified"] != true {
		t.Fatalf("redeem: %d %v", st, m)
	}
	if ml.count() != 0 {
		t.Fatal("mailed a code to an operator's user")
	}
}

func TestSetMailerRefusesTheLogMailerWithoutDev(t *testing.T) {
	s := New(nil)
	if err := s.SetMailer(LogMailer{Logf: t.Logf}, false); err == nil {
		t.Fatal("the log mailer was accepted without dev")
	}
	if err := s.SetMailer(LogMailer{Logf: t.Logf}, true); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg := filepath.Join(dir, MailConfigFile)
	_ = os.WriteFile(filepath.Join(dir, "sg.token"), []byte("SG.secret\n"), 0o600)
	_ = os.WriteFile(cfg, []byte(`{"provider":"sendgrid","token_file":"sg.token","from":"noreply@example.com","from_name":"dun"}`), 0o600)
	m, err := LoadMailer(cfg, nil)
	if sg, ok := m.(*SendGrid); err != nil || !ok || sg.Token != "SG.secret" || sg.From != "noreply@example.com" {
		t.Fatalf("%#v %v", m, err)
	}
	if m, err := LoadMailer(filepath.Join(dir, "none.json"), nil); m != nil || err != nil {
		t.Fatal("a missing config is no mailer, no error")
	}
	_ = os.WriteFile(cfg, []byte(`{"provider":"sendgrid","token_file":"missing","from":"noreply@example.com"}`), 0o600)
	if _, err := LoadMailer(cfg, nil); err == nil {
		t.Fatal("a missing token file was accepted")
	}
}

func TestSendGrid(t *testing.T) {
	var status []int
	var mu sync.Mutex
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != "POST" || r.URL.Path != "/v3/mail/send" || r.Header.Get("Authorization") != "Bearer SG.test" || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "bad request line", 400)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		got = append(got, body)
		st := status[0]
		if len(status) > 1 {
			status = status[1:]
		}
		if st == 429 {
			w.Header().Set("Retry-After", "3")
		}
		w.WriteHeader(st)
	}))
	defer srv.Close()
	var waits []time.Duration
	g := &SendGrid{Token: "SG.test", From: "noreply@example.com", FromName: "dun", Endpoint: srv.URL + "/v3/mail/send",
		Wait: func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }}
	m := Mail{To: "pat@example.com", Subject: "Your code", Text: "123456"}

	status = []int{202}
	if err := g.Send(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	want := `{"content":[{"type":"text/plain","value":"123456"}],"from":{"email":"noreply@example.com","name":"dun"},"personalizations":[{"to":[{"email":"pat@example.com"}]}],"subject":"Your code"}`
	if b, _ := json.Marshal(got[0]); string(b) != want {
		t.Fatalf("body %s", b)
	}
	// 429 and 5xx are tried again, backing off (Retry-After honoured).
	status, waits, got = []int{429, 503, 202}, nil, nil
	if err := g.Send(context.Background(), m); err != nil || len(got) != 3 || len(waits) != 2 || waits[0] != 3*time.Second || waits[1] != 2*time.Second {
		t.Fatalf("%v %d %v", err, len(got), waits)
	}
	// They give up after Tries.
	status, waits, got = []int{500}, nil, nil
	if err := g.Send(context.Background(), m); err == nil || len(got) != 4 {
		t.Fatalf("%v after %d tries", err, len(got))
	}
	// A 4xx is an error at once, and never names the token.
	status, waits, got = []int{401}, nil, nil
	err := g.Send(context.Background(), m)
	if err == nil || len(got) != 1 || len(waits) != 0 || strings.Contains(err.Error(), "SG.test") {
		t.Fatalf("%v after %d tries", err, len(got))
	}
}
