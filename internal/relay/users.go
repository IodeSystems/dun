package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/mail"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/iodesystems/dun/internal/acpsys"
)

// Users (docs/relay.md "Users"). A system admitted to an invite-only relay
// belongs to a user: an id, an email and a display name. The user comes
// from one of three places:
//
//   - the invite: the operator mints it for a user (version 2 invites);
//     the operator's signature stands for the email, so it counts as
//     verified;
//   - an operator's signed statement (POST /relay/user), which binds or
//     rebinds an admitted system to a user, verified likewise;
//   - the person redeeming an invite that names no user: they give an
//     email and a name (the email's syntax and domain checked then), the
//     relay makes the id (NewUserID) and, when it has a Mailer, mails a
//     code to the email.
//
// The invite is the approval: an unconfirmed email gates nothing. The
// system is admitted, with full use of the relay, at once; confirming the
// code only sets the user's EmailVerified, which is what reports and any
// later mail rely on.
//
// The relay keeps the email in admissions.json only (0600, in a 0700
// directory); logs and metrics carry the user id at most; only a member of
// the system (signing) or the operator (signing) is told the email.

// Verification's bounds.
const (
	codeTTL      = 10 * time.Minute
	codeTries    = 5
	sendGap      = time.Minute // between codes to one system
	sendsPerHour = 5           // per system, and per address
)

// pendingEmail is an email waiting for its code.
type pendingEmail struct {
	Email   string  `json:"email"`
	Name    string  `json:"name,omitempty"` // a user to make, when the system has none
	Hash    string  `json:"hash"`           // hex sha256 of the system id and the code
	Expires int64   `json:"expires"`        // unix ms
	Tries   int     `json:"tries"`
	Sends   []int64 `json:"sends,omitempty"` // unix ms of the codes sent in the last hour
}

// Resolver is what checks an email's domain (net.Resolver is one).
type Resolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// checkEmail checks an address's syntax: a bare address (no display
// name), a domain with a dot. It returns it with its domain lowercased.
func checkEmail(s string) (string, error) {
	bad := errors.New("that is not an email address")
	s = strings.TrimSpace(s)
	if s == "" || len(s) > maxUserEmail || strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return "", bad
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || a.Name != "" {
		return "", bad
	}
	at := strings.LastIndexByte(s, '@')
	local, domain := s[:at], strings.ToLower(s[at+1:])
	if local == "" || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.HasPrefix(domain, "[") {
		return "", bad
	}
	return local + "@" + domain, nil
}

// checkDomain: the email's domain has an MX record (not the null MX), or
// failing any, an address (RFC 5321's implicit MX).
func (s *Server) checkDomain(ctx context.Context, email string) error {
	domain := email[strings.LastIndexByte(email, '@')+1:]
	var res Resolver = net.DefaultResolver
	if s.Resolver != nil {
		res = s.Resolver
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	mx, err := res.LookupMX(ctx, domain)
	if err == nil && len(mx) > 0 {
		for _, m := range mx {
			if m.Host != "." && m.Host != "" {
				return nil
			}
		}
		return errors.New("that email's domain takes no mail")
	}
	if hosts, err := res.LookupHost(ctx, domain); err == nil && len(hosts) > 0 {
		return nil
	}
	return errors.New("that email's domain takes no mail (no MX or address record)")
}

// cleanName is a display name: trimmed, 1 to 64 bytes, no control
// characters.
func cleanName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > maxUserName || !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) {
		return "", fmt.Errorf("a name is 1 to %d characters of text", maxUserName)
	}
	return s, nil
}

func codeHash(sys, code string) string {
	h := sha256.Sum256([]byte(sys + "\n" + code))
	return hex.EncodeToString(h[:])
}

func newCode() string {
	n, _ := rand.Int(rand.Reader, big.NewInt(1_000_000))
	return fmt.Sprintf("%06d", n.Int64())
}

var (
	refNoMailer    = &refusal{"no_mailer", "This relay can't send email yet: your email stays unconfirmed until it can."}
	refNeedUser    = &refusal{"need_user", "This invite names no user: give your email and name."}
	refBadEmail    = &refusal{"bad_email", "That is not an email address that takes mail."}
	refBadName     = &refusal{"bad_name", "A name is 1 to 64 characters of text."}
	refTooSoon     = &refusal{"too_soon", "A code was sent less than a minute ago: wait for it, or try again in a minute."}
	refRateLimited = &refusal{"rate_limited", "Too many codes were sent in the last hour: try again later."}
	refNoCode      = &refusal{"no_code", "No code is waiting: send one first."}
	refCodeExpired = &refusal{"code_expired", "That code has expired: send a new one."}
	refCodeTries   = &refusal{"too_many_tries", "Too many wrong codes: send a new one."}
	refWrongCode   = &refusal{"wrong_code", "That is not the code that was sent."}
	refSendFailed  = &refusal{"send_failed", "The relay could not send the code: try again later."}
)

// issueCodeLocked makes a code for email on sys, within the rate limits,
// and keeps its hash as the system's pending email.
func (a *admissions) issueCodeLocked(sys, email, name string, now time.Time) (string, *refusal) {
	ad := a.f.Systems[sys]
	hour := now.Add(-time.Hour)
	var sends []int64
	if ad.Pending != nil {
		for _, t := range ad.Pending.Sends {
			if time.UnixMilli(t).After(hour) {
				sends = append(sends, t)
			}
		}
	}
	if n := len(sends); n > 0 && now.Sub(time.UnixMilli(sends[n-1])) < sendGap {
		return "", refTooSoon
	}
	if len(sends) >= sendsPerHour {
		return "", refRateLimited
	}
	addr := strings.ToLower(email)
	var recent []time.Time
	for _, t := range a.sends[addr] {
		if t.After(hour) {
			recent = append(recent, t)
		}
	}
	if len(recent) >= sendsPerHour {
		a.sends[addr] = recent
		return "", refRateLimited
	}
	a.sends[addr] = append(recent, now)
	code := newCode()
	ad.Pending = &pendingEmail{Email: email, Name: name, Hash: codeHash(sys, code), Expires: now.Add(codeTTL).UnixMilli(), Sends: append(sends, now.UnixMilli())}
	return code, nil
}

// mailCode sends code to email.
func (s *Server) mailCode(ctx context.Context, email, code string) error {
	where := "dun"
	if s.PublicURL != "" {
		where = s.PublicURL
	}
	err := s.mailer.Send(ctx, Mail{
		To:      email,
		Subject: "Your dun confirmation code: " + code,
		Text: fmt.Sprintf("Your code to confirm this email for %s is %s.\nIt expires in %d minutes.\n\nIf you did not ask for it, ignore this message.\n",
			where, code, int(codeTTL/time.Minute)),
	})
	if err != nil {
		s.m.count("dun_relay_email_codes_total", "result", "failed")
		// The provider's answer could quote the address: never log it.
		s.Logf("relay: mailing a confirmation code: %s", strings.ReplaceAll(err.Error(), email, "<address>"))
		return err
	}
	s.m.count("dun_relay_email_codes_total", "result", "sent")
	return nil
}

// selfUser checks a self-registering redeemer's email (its syntax, and
// that its domain takes mail) and name.
func (s *Server) selfUser(ctx context.Context, email, name string) (string, string, *refusal) {
	if strings.TrimSpace(email) == "" && strings.TrimSpace(name) == "" {
		return "", "", refNeedUser
	}
	e, err := checkEmail(email)
	if err != nil {
		return "", "", refBadEmail
	}
	n, err := cleanName(name)
	if err != nil {
		return "", "", refBadName
	}
	if err := s.checkDomain(ctx, e); err != nil {
		return "", "", refBadEmail
	}
	return e, n, nil
}

// UserView is a system's user as told to a member of it, or the operator.
type UserView struct {
	User *User `json:"user,omitempty"`
	// Pending is an email waiting for its code, and when the code expires.
	Pending *struct {
		Email   string `json:"email"`
		Expires int64  `json:"expires"`
	} `json:"pending,omitempty"`
}

func (a *admissions) viewLocked(sys string) UserView {
	ad := a.f.Systems[sys]
	var v UserView
	if ad == nil {
		return v
	}
	if ad.User != nil {
		u := *ad.User
		v.User = &u
	}
	if p := ad.Pending; p != nil {
		v.Pending = &struct {
			Email   string `json:"email"`
			Expires int64  `json:"expires"`
		}{p.Email, p.Expires}
	}
	return v
}

// UserOf is the user a system (its relay id) is bound to: for whatever
// reports on its behalf (an error report's reporter.user). ok is false
// when the relay is open or the system has no user. A revoked system's
// user is still returned.
func (s *Server) UserOf(sys string) (User, bool) {
	if s.adm == nil {
		return User{}, false
	}
	s.adm.mu.Lock()
	defer s.adm.mu.Unlock()
	if ad := s.adm.f.Systems[sys]; ad != nil && ad.User != nil {
		return *ad.User, true
	}
	return User{}, false
}

// ---- a member's signed requests: its admission with its user, and
// verifying its email

// The labels of a member's requests about its user.
const (
	AdmittedLabel = "dun-relay-admitted-v1\n"
	VerifyLabel   = "dun-relay-verify-v1\n"
	// RedeemUserLabel is RedeemLabel's when the redeemer names a user
	// (an invite with none): its email and name are signed too.
	RedeemUserLabel = "dun-relay-redeem-user-v1\n"
)

// AdmittedBytes is what a member signs to be told its system's user.
func AdmittedBytes(sys string, key []byte, at int64) []byte {
	return authBytes(AdmittedLabel, []byte(sys), key, u64(uint64(at)))
}

// VerifyBytes is what a member signs to send ("send": to email, or again
// to the pending one) or confirm ("confirm": code) its user's email.
func VerifyBytes(sys string, key []byte, at int64, op, email, name, code string) []byte {
	return authBytes(VerifyLabel, []byte(sys), key, u64(uint64(at)), []byte(op), []byte(email), []byte(name), []byte(code))
}

// RedeemUserBytes is RedeemBytes with the redeemer's email and name.
func RedeemUserBytes(invite, sys string, key []byte, at int64, email, name string, members [][]byte) []byte {
	f := [][]byte{[]byte(NormalizeCode(invite)), []byte(sys), key, u64(uint64(at)), []byte(email), []byte(name)}
	return authBytes(RedeemUserLabel, append(f, members...)...)
}

type memberReq struct {
	Sys   string `json:"sys"`
	Key   string `json:"key"`
	At    int64  `json:"at"`
	Sig   string `json:"sig"`
	Op    string `json:"op,omitempty"`
	Email string `json:"email,omitempty"`
	Name  string `json:"name,omitempty"`
	Code  string `json:"code,omitempty"`
}

// member checks a member's request's signature over msg(key) and its
// time; the member's id.
func (s *Server) member(q memberReq, msg func(key []byte) []byte) (string, *refusal) {
	key, err := base64.StdEncoding.DecodeString(q.Key)
	sig, err2 := base64.StdEncoding.DecodeString(q.Sig)
	if err != nil || err2 != nil || len(key) != ed25519.PublicKeySize || !isID(q.Sys) {
		return "", refBadReq
	}
	if !ed25519.Verify(key, msg(key), sig) {
		return "", refBadSig
	}
	if !s.fresh(q.At) {
		return "", refStale
	}
	return acpsys.MailboxID(key), nil
}

// serveAdmitted is /relay/admitted: GET ?sys=ID says whether a system is
// admitted (the app offers to redeem an invite when not); POST, signed by
// a member of it (AdmittedBytes), also says its user, any email waiting
// for its code, and whether the relay can mail one ("mail").
func (s *Server) serveAdmitted(w http.ResponseWriter, r *http.Request) {
	var q memberReq
	if r.Method == http.MethodGet {
		q.Sys = r.URL.Query().Get("sys")
		if !isID(q.Sys) {
			http.Error(w, "sys: a relay system id", http.StatusBadRequest)
			return
		}
	} else if !s.postJSON(w, r, &q, "admitted") {
		return
	}
	if !s.InviteOnly() {
		writeJSON(w, http.StatusOK, map[string]any{"invite": false, "admitted": true})
		return
	}
	me := ""
	if r.Method != http.MethodGet {
		var ref *refusal
		if me, ref = s.member(q, func(k []byte) []byte { return AdmittedBytes(q.Sys, k, q.At) }); ref != nil {
			s.refuse(w, "admitted", ref)
			return
		}
	}
	a := s.adm
	a.mu.Lock()
	_, gone := a.f.RevokedSystems[q.Sys]
	ad := a.f.Systems[q.Sys]
	out := map[string]any{"invite": true, "admitted": ad != nil && !gone, "revoked": gone}
	if me != "" && a.memberOfLocked(q.Sys, me) {
		out["member"], out["mail"] = true, s.mailer != nil
		v := a.viewLocked(q.Sys)
		if v.User != nil {
			out["user"] = v.User
		}
		if v.Pending != nil {
			out["pending"] = v.Pending
		}
	}
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

// serveVerify is POST /relay/verify: a member of a system has a code sent
// to an email for its user (op "send"; an email changes it, a name makes
// the user when the system has none; neither sends the waiting one
// again), or confirms one (op "confirm", code).
func (s *Server) serveVerify(w http.ResponseWriter, r *http.Request) {
	var q memberReq
	if !s.postJSON(w, r, &q, "verify") {
		return
	}
	if !s.InviteOnly() {
		writeJSON(w, http.StatusConflict, errOpen)
		return
	}
	me, ref := s.member(q, func(k []byte) []byte { return VerifyBytes(q.Sys, k, q.At, q.Op, q.Email, q.Name, q.Code) })
	if ref != nil {
		s.refuse(w, "verify", ref)
		return
	}
	switch q.Op {
	case "send":
		s.verifySend(w, r, q, me)
	case "confirm":
		s.verifyConfirm(w, q, me)
	default:
		s.refuse(w, "verify", refBadReq)
	}
}

var refNotIn = &refusal{"not_admitted", NotAdmitted}

func (s *Server) verifySend(w http.ResponseWriter, r *http.Request, q memberReq, me string) {
	if s.mailer == nil {
		s.refuse(w, "verify", refNoMailer)
		return
	}
	email, name := "", ""
	if strings.TrimSpace(q.Email) != "" {
		e, err := checkEmail(q.Email)
		if err != nil {
			s.refuse(w, "verify", refBadEmail)
			return
		}
		if err := s.checkDomain(r.Context(), e); err != nil {
			s.refuse(w, "verify", refBadEmail)
			return
		}
		email = e
	}
	if strings.TrimSpace(q.Name) != "" {
		n, err := cleanName(q.Name)
		if err != nil {
			s.refuse(w, "verify", refBadName)
			return
		}
		name = n
	}
	a := s.adm
	now := s.now()
	a.mu.Lock()
	if !a.memberOfLocked(q.Sys, me) {
		a.mu.Unlock()
		s.refuse(w, "verify", refNotIn)
		return
	}
	ad := a.f.Systems[q.Sys]
	switch {
	case email == "" && ad.Pending != nil:
		email, name = ad.Pending.Email, ad.Pending.Name
	case email == "" && ad.User != nil && !ad.User.EmailVerified && ad.User.Email != "":
		email = ad.User.Email
	case email == "":
		a.mu.Unlock()
		s.refuse(w, "verify", refBadEmail)
		return
	case ad.User == nil && name == "":
		a.mu.Unlock()
		s.refuse(w, "verify", refBadName)
		return
	}
	code, ref := a.issueCodeLocked(q.Sys, email, name, now)
	if ref != nil {
		a.mu.Unlock()
		s.refuse(w, "verify", ref)
		return
	}
	// An unconfirmed user's email is the one being confirmed; a confirmed
	// user keeps theirs until the new one is.
	if ad.User != nil && !ad.User.EmailVerified {
		ad.User.Email = email
	}
	err := a.saveLocked()
	v := a.viewLocked(q.Sys)
	a.mu.Unlock()
	if err != nil {
		s.Logf("relay: saving admissions: %v", err)
		http.Error(w, "the relay could not save", http.StatusInternalServerError)
		return
	}
	if s.mailCode(r.Context(), email, code) != nil {
		s.refuse(w, "verify", refSendFailed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pending": v.Pending})
}

func (s *Server) verifyConfirm(w http.ResponseWriter, q memberReq, me string) {
	a := s.adm
	now := s.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.memberOfLocked(q.Sys, me) {
		s.refuse(w, "verify", refNotIn)
		return
	}
	ad := a.f.Systems[q.Sys]
	p := ad.Pending
	switch {
	case p == nil:
		s.refuse(w, "verify", refNoCode)
		return
	case now.UnixMilli() >= p.Expires:
		s.refuse(w, "verify", refCodeExpired)
		return
	case p.Tries >= codeTries:
		s.refuse(w, "verify", refCodeTries)
		return
	}
	code := strings.TrimSpace(q.Code)
	if subtle.ConstantTimeCompare([]byte(codeHash(q.Sys, code)), []byte(p.Hash)) != 1 {
		p.Tries++
		if err := a.saveLocked(); err != nil {
			s.Logf("relay: saving admissions: %v", err)
		}
		ref := refWrongCode
		if p.Tries >= codeTries {
			ref = refCodeTries
		}
		s.refuse(w, "verify", ref)
		return
	}
	if ad.User == nil {
		ad.User = &User{ID: NewUserID(), Name: p.Name}
	}
	ad.User.Email, ad.User.EmailVerified = p.Email, true
	ad.Pending = nil
	if err := a.saveLocked(); err != nil {
		s.Logf("relay: saving admissions: %v", err)
		http.Error(w, "the relay could not save", http.StatusInternalServerError)
		return
	}
	s.m.count("dun_relay_users_bound_total", "how", "verified")
	s.Logf("relay: system %s: user %s confirmed its email", short(q.Sys), ad.User.ID)
	u := *ad.User
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": u})
}

// ---- the operator's signed statements: binding a system to a user, and
// listing the systems

// OperatorLabel is what the operator signs a statement under.
const OperatorLabel = "dun-relay-operator-v1\n"

// Operator statements.
const (
	OpUserSet = "user-set"
	OpSystems = "systems"
)

// OperatorReq is an operator's signed statement: an op, its system and
// user (user-set) or filter (systems: a system, "" every one), the time
// (unix ms) and a random nonce (hex, 16 bytes), signed with an operator key.
type OperatorReq struct {
	Op    string `json:"op"`
	Sys   string `json:"sys,omitempty"`
	User  *User  `json:"user,omitempty"`
	At    int64  `json:"at"`
	Nonce string `json:"nonce"`
	Sig   string `json:"sig"`
}

// OperatorBytes is what the operator signs.
func OperatorBytes(op, sys string, u *User, at int64, nonce []byte) []byte {
	var id, email, name string
	if u != nil {
		id, email, name = u.ID, u.Email, u.Name
	}
	return authBytes(OperatorLabel, []byte(op), []byte(sys), []byte(id), []byte(email), []byte(name), u64(uint64(at)), nonce)
}

// SignOperator makes a statement signed with the operator's key, now.
func SignOperator(key ed25519.PrivateKey, op, sys string, u *User) OperatorReq {
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	at := time.Now().UnixMilli()
	return OperatorReq{Op: op, Sys: sys, User: u, At: at, Nonce: hex.EncodeToString(nonce),
		Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(key, OperatorBytes(op, sys, u, at, nonce)))}
}

var refReplay = &refusal{"replay", "That statement was used already: sign a new one."}

// operatorLocked verifies a statement for op: an operator key's
// signature, fresh, and its nonce not seen before.
func (s *Server) operatorLocked(q OperatorReq, op string) *refusal {
	nonce, err := hex.DecodeString(q.Nonce)
	sig, err2 := base64.StdEncoding.DecodeString(q.Sig)
	if q.Op != op || err != nil || err2 != nil || len(nonce) != 16 {
		return refBadReq
	}
	msg := OperatorBytes(q.Op, q.Sys, q.User, q.At, nonce)
	ok := false
	for _, k := range s.InviteKeys {
		if ed25519.Verify(k, msg, sig) {
			ok = true
			break
		}
	}
	if !ok {
		return refBadSig
	}
	if !s.fresh(q.At) {
		return refStale
	}
	now := s.now()
	for n, until := range s.adm.seen {
		if now.After(until) {
			delete(s.adm.seen, n)
		}
	}
	if _, dup := s.adm.seen[q.Nonce]; dup {
		return refReplay
	}
	// Past 2×maxSkew the statement is stale anyway.
	s.adm.seen[q.Nonce] = now.Add(2 * maxSkew)
	return nil
}

// serveUserSet is POST /relay/user: the operator binds an admitted system
// to a user (dun-acp relay user set).
func (s *Server) serveUserSet(w http.ResponseWriter, r *http.Request) {
	var q OperatorReq
	if !s.postJSON(w, r, &q, "operator") {
		return
	}
	if !s.InviteOnly() {
		writeJSON(w, http.StatusConflict, errOpen)
		return
	}
	if q.User == nil || q.User.Check() != nil || !isID(q.Sys) {
		s.refuse(w, "operator", refBadReq)
		return
	}
	a := s.adm
	a.mu.Lock()
	if ref := s.operatorLocked(q, OpUserSet); ref != nil {
		a.mu.Unlock()
		s.refuse(w, "operator", ref)
		return
	}
	ad := a.f.Systems[q.Sys]
	if ad == nil {
		a.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such system is admitted", "reason": "not_admitted"})
		return
	}
	if _, gone := a.f.RevokedUsers[q.User.ID]; gone {
		a.mu.Unlock()
		s.refuse(w, "operator", refUserGone)
		return
	}
	if q.At <= ad.UserAt {
		// Older than (or the same as) the statement that set it last.
		a.mu.Unlock()
		s.refuse(w, "operator", refReplay)
		return
	}
	u := *q.User
	u.EmailVerified = u.Email != ""
	ad.User, ad.UserAt, ad.Pending = &u, q.At, nil
	err := a.saveLocked()
	a.mu.Unlock()
	if err != nil {
		s.Logf("relay: saving admissions: %v", err)
		http.Error(w, "the relay could not save", http.StatusInternalServerError)
		return
	}
	s.m.count("dun_relay_users_bound_total", "how", "operator")
	s.Logf("relay: the operator bound system %s to user %s", short(q.Sys), u.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sys": q.Sys, "user": u})
}

// SystemInfo is one admitted system, as the operator lists it.
type SystemInfo struct {
	Sys       string `json:"sys"`
	At        int64  `json:"at"` // admitted, unix ms
	Invite    string `json:"invite"`
	Members   int    `json:"members"`
	Revoked   bool   `json:"revoked,omitempty"`
	RevokedAt int64  `json:"revoked_at,omitempty"`
	UserView
}

// serveSystems is POST /relay/systems: the operator lists the admitted
// systems with their users (dun-acp relay systems, relay user show).
func (s *Server) serveSystems(w http.ResponseWriter, r *http.Request) {
	var q OperatorReq
	if !s.postJSON(w, r, &q, "operator") {
		return
	}
	if !s.InviteOnly() {
		writeJSON(w, http.StatusConflict, errOpen)
		return
	}
	if q.Sys != "" && !isID(q.Sys) {
		s.refuse(w, "operator", refBadReq)
		return
	}
	a := s.adm
	a.mu.Lock()
	if ref := s.operatorLocked(q, OpSystems); ref != nil {
		a.mu.Unlock()
		s.refuse(w, "operator", ref)
		return
	}
	out := []SystemInfo{}
	for sys, ad := range a.f.Systems {
		if q.Sys != "" && sys != q.Sys {
			continue
		}
		at, gone := a.f.RevokedSystems[sys]
		out = append(out, SystemInfo{Sys: sys, At: ad.At, Invite: ad.Invite, Members: len(ad.Members), Revoked: gone, RevokedAt: at, UserView: a.viewLocked(sys)})
	}
	a.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].At < out[j].At || out[i].At == out[j].At && out[i].Sys < out[j].Sys })
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "systems": out})
}
