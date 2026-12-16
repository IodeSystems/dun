package relay

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/sysorigin"
)

// Invite-only relays (docs/relay.md "Invite-only relays"). With operator
// keys (Server.EnableInvites) the relay serves only admitted systems:
//
//   - A device redeems an invite for its system (POST /relay/redeem),
//     signing with its own Ed25519 key; the relay admits the system's relay
//     id (acpsys.RelaySystemID) with that key, and any other members the
//     device names (an existing system's hosts and devices), as members.
//   - A member admits a new member (POST /relay/vouch, signed by it) when
//     it adds a host or a device: no further invite.
//   - A host claims its mailbox only if its key is a member of an admitted
//     system (its mailbox id is its member id); a device reaches only such
//     a mailbox; a member opens a pairing code by signing the relay's nonce.
//
// The relay keeps, per admitted system, the member ids (hashes of keys),
// the invite that admitted it, and when, and the user it belongs to
// (users.go: an id, an email and a display name); per invite, how many
// systems it admitted; and the revocations. Never a system's or device's
// name, its list or content: the relay cannot read a system's list and is
// never sent it.

// NotAdmitted is what a refused client is told (a WebSocket close reason
// is at most 123 bytes; the app says more).
const NotAdmitted = "this relay is invite-only and this system is not admitted"

// CloseNotAdmitted is the WebSocket close code for NotAdmitted.
const CloseNotAdmitted = 4403

// maxSkew bounds how far a signed request's time may be from the relay's.
const maxSkew = 10 * time.Minute

// maxMembers bounds the members of one system the relay keeps.
const maxMembers = 1024

type admitted struct {
	Members []string `json:"members"` // member ids: acpsys.MailboxID of each Ed25519 key
	Invite  string   `json:"invite"`  // the invite's id
	At      int64    `json:"at"`      // unix ms
	// User is who the system belongs to, as the operator says: from the
	// invite that admitted it, or a later signed statement (users.go). Its
	// email is kept here and nowhere else on the relay.
	User *User `json:"user,omitempty"`
	// UserAt is the operator statement's time (unix ms) that set User
	// last; an older or equal one is refused (a replay).
	UserAt int64 `json:"user_at,omitempty"`
	// Pending is an email being confirmed: a code was sent to it.
	Pending *pendingEmail `json:"pending,omitempty"`
	// Removed are member ids a member of the system dropped (remove.go),
	// and when (unix ms): a removed host's claim is refused as removed,
	// not merely not admitted, until a member vouches for it again.
	Removed map[string]int64 `json:"removed,omitempty"`
}

// admitFile is the relay's state on disk (admissions.json).
type admitFile struct {
	Invites        map[string]int       `json:"invites"` // invite id → systems it admitted
	Systems        map[string]*admitted `json:"systems"` // relay system id → its admission
	RevokedSystems map[string]int64     `json:"revoked_systems,omitempty"`
	RevokedInvites map[string]int64     `json:"revoked_invites,omitempty"`
	RevokedUsers   map[string]int64     `json:"revoked_users,omitempty"` // user id → when
}

type admissions struct {
	mu    sync.Mutex
	path  string
	f     admitFile
	index map[string][]string // member id → the systems it is in
	// seen: the nonces of operator statements, until they are stale.
	seen map[string]time.Time
	// sends: per email address (lowercased), when a code was sent to it
	// in the last hour. In memory only.
	sends map[string][]time.Time
}

// AdmitFile is the file the relay keeps its admissions in, in its state
// directory.
const AdmitFile = "admissions.json"

func openAdmissions(dir string) (*admissions, error) {
	a := &admissions{path: filepath.Join(dir, AdmitFile)}
	b, err := os.ReadFile(a.path)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(b, &a.f); err != nil {
			return nil, fmt.Errorf("%s: %w", a.path, err)
		}
	}
	if a.f.Invites == nil {
		a.f.Invites = map[string]int{}
	}
	if a.f.Systems == nil {
		a.f.Systems = map[string]*admitted{}
	}
	if a.f.RevokedSystems == nil {
		a.f.RevokedSystems = map[string]int64{}
	}
	if a.f.RevokedInvites == nil {
		a.f.RevokedInvites = map[string]int64{}
	}
	if a.f.RevokedUsers == nil {
		a.f.RevokedUsers = map[string]int64{}
	}
	a.seen = map[string]time.Time{}
	a.sends = map[string][]time.Time{}
	a.index = map[string][]string{}
	for sys, ad := range a.f.Systems {
		for _, m := range ad.Members {
			a.index[m] = append(a.index[m], sys)
		}
	}
	// Writable now, not at the first redemption.
	if err := a.saveLocked(); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *admissions) saveLocked() error {
	b, err := json.MarshalIndent(a.f, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(a.path), 0o700); err != nil {
		return err
	}
	tmp := a.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, a.path)
}

// systemOf is an admitted, unrevoked system member is in.
func (a *admissions) systemOf(member string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.systemOfLocked(member)
}

func (a *admissions) systemOfLocked(member string) (string, bool) {
	for _, sys := range a.index[member] {
		if _, gone := a.f.RevokedSystems[sys]; !gone {
			return sys, true
		}
	}
	return "", false
}

func (a *admissions) memberOfLocked(sys, member string) bool {
	_, gone := a.f.RevokedSystems[sys]
	return !gone && slices.Contains(a.index[member], sys)
}

func (a *admissions) addLocked(sys string, members []string) {
	ad := a.f.Systems[sys]
	for _, m := range members {
		delete(ad.Removed, m) // vouched for again: re-paired
		if slices.Contains(ad.Members, m) || len(ad.Members) >= maxMembers {
			continue
		}
		ad.Members = append(ad.Members, m)
		a.index[m] = append(a.index[m], sys)
	}
}

// Admitted is how many systems are admitted, and how many revoked.
func (s *Server) Admitted() (systems, revoked int) {
	if s.adm == nil {
		return 0, 0
	}
	return s.adm.counts()
}

func (a *admissions) counts() (systems, revoked int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.f.Systems) - len(a.f.RevokedSystems), len(a.f.RevokedSystems)
}

// refusal is a refused request: why (a metric label) and what the person
// is told.
type refusal struct {
	reason, msg string
}

func (r *refusal) Error() string { return r.msg }

var (
	refBadCode   = &refusal{"bad_code", "That is not an invite for this relay: check it was copied whole."}
	refExpired   = &refusal{"expired", "This invite has expired: ask the relay's operator for a new one."}
	refUsedUp    = &refusal{"used_up", "This invite has been used up: ask the relay's operator for a new one."}
	refRevoked   = &refusal{"revoked", "This invite was withdrawn by the relay's operator."}
	refSysGone   = &refusal{"system_revoked", "The relay's operator has withdrawn this system's admission."}
	refNotMember = &refusal{"not_member", "This system is admitted already, but not with this device: use a device that is in it."}
	refStale     = &refusal{"stale", "This device's clock is too far from the relay's: set it right and try again."}
	refBadSig    = &refusal{"bad_signature", "The request's signature does not verify."}
	refBadReq    = &refusal{"bad_request", "The request is not one this relay understands."}
	refUserGone  = &refusal{"user_revoked", "The relay's operator has withdrawn this invite's user."}
)

// checkInvite verifies code and that it may admit one more system.
func (s *Server) checkInviteLocked(code string, now time.Time) (Invite, *refusal) {
	inv, err := ParseInvite(code, s.InviteKeys)
	if err != nil {
		return inv, refBadCode
	}
	if _, gone := s.adm.f.RevokedInvites[inv.ID]; gone {
		return inv, refRevoked
	}
	if !inv.Expires.IsZero() && now.After(inv.Expires) {
		return inv, refExpired
	}
	if s.adm.f.Invites[inv.ID] >= inv.Uses {
		return inv, refUsedUp
	}
	if inv.User != nil {
		if _, gone := s.adm.f.RevokedUsers[inv.User.ID]; gone {
			return inv, refUserGone
		}
	}
	return inv, nil
}

type redeemReq struct {
	Invite  string   `json:"invite"`
	Check   bool     `json:"check,omitempty"` // only check the invite; redeem nothing
	Sys     string   `json:"sys"`
	Key     string   `json:"key"`               // base64: the redeeming device's Ed25519 key
	Members []string `json:"members,omitempty"` // base64: other members to admit with it
	At      int64    `json:"at"`                // unix ms
	Sig     string   `json:"sig"`               // base64, over RedeemBytes (RedeemUserBytes with an email or name)
	// The redeemer's user, when the invite names none.
	Email string `json:"email,omitempty"`
	Name  string `json:"name,omitempty"`
}

type vouchReq struct {
	Sys     string   `json:"sys"`
	By      string   `json:"by"`
	Members []string `json:"members"`
	At      int64    `json:"at"`
	Sig     string   `json:"sig"`
}

func isID(s string) bool {
	return len(s) == 32 && strings.Trim(s, "0123456789abcdef") == ""
}

func decodeKeys(in []string) ([][]byte, bool) {
	out := make([][]byte, 0, len(in))
	for _, k := range in {
		b, err := base64.StdEncoding.DecodeString(k)
		if err != nil || len(b) != ed25519.PublicKeySize {
			return nil, false
		}
		out = append(out, b)
	}
	return out, true
}

func memberIDs(keys [][]byte) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = acpsys.MailboxID(k)
	}
	return out
}

func (s *Server) fresh(at int64) bool {
	d := s.now().Sub(time.UnixMilli(at))
	return d < maxSkew && d > -maxSkew
}

// postJSON reads a small JSON POST, answering the CORS preflight for an
// allowed origin; false when it has answered already. at is the route, for
// refuse's metric.
func (s *Server) postJSON(w http.ResponseWriter, r *http.Request, v any, at string) bool {
	if o := r.Header.Get("Origin"); o != "" && s.originOK(r) {
		w.Header().Set("Access-Control-Allow-Origin", o)
		w.Header().Set("Vary", "Origin")
	}
	if r.Method == http.MethodOptions && s.originOK(r) {
		w.Header().Set("Access-Control-Allow-Methods", "POST")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.WriteHeader(http.StatusNoContent)
		return false
	}
	if !s.originOK(r) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return false
	}
	if r.Method != http.MethodPost {
		http.Error(w, "POST", http.StatusMethodNotAllowed)
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(v); err != nil {
		s.refuse(w, at, refBadReq)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) refuse(w http.ResponseWriter, at string, ref *refusal) {
	switch at {
	case "redeem":
		s.m.count("dun_relay_invites_refused_total", "reason", ref.reason)
	case "vouch":
		s.m.count("dun_relay_vouches_refused_total", "reason", ref.reason)
	case "operator":
		s.m.count("dun_relay_operator_refused_total", "reason", ref.reason)
	case "verify":
		s.m.count("dun_relay_email_refused_total", "reason", ref.reason)
	}
	writeJSON(w, http.StatusForbidden, map[string]string{"error": ref.msg, "reason": ref.reason})
}

var errOpen = map[string]any{"error": "This relay is open: it needs no invite.", "reason": "open"}

// serveRedeem is POST /relay/redeem.
func (s *Server) serveRedeem(w http.ResponseWriter, r *http.Request) {
	var q redeemReq
	if !s.postJSON(w, r, &q, "redeem") {
		return
	}
	if !s.InviteOnly() {
		writeJSON(w, http.StatusConflict, errOpen)
		return
	}
	now := s.now()
	if q.Check {
		s.adm.mu.Lock()
		inv, ref := s.checkInviteLocked(q.Invite, now)
		s.adm.mu.Unlock()
		if ref != nil {
			s.refuse(w, "redeem", ref)
			return
		}
		if inv.User == nil && (q.Email != "" || q.Name != "") {
			// The redeemer's details, checked as they will be when it is
			// redeemed (a typo is caught before the authenticator step).
			if _, _, ref := s.selfUser(r.Context(), q.Email, q.Name); ref != nil {
				s.refuse(w, "redeem", ref)
				return
			}
		}
		// user: the invite names the user (else the redeemer gives an
		// email and a name); mail: the relay can mail a code to confirm one.
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": inv.User != nil, "mail": s.mailer != nil})
		return
	}
	key, err := base64.StdEncoding.DecodeString(q.Key)
	sig, err2 := base64.StdEncoding.DecodeString(q.Sig)
	members, ok := decodeKeys(q.Members)
	if err != nil || err2 != nil || !ok || len(key) != ed25519.PublicKeySize || !isID(q.Sys) || len(members) > maxMembers {
		s.refuse(w, "redeem", refBadReq)
		return
	}
	msg := RedeemBytes(q.Invite, q.Sys, key, q.At, members)
	if q.Email != "" || q.Name != "" {
		msg = RedeemUserBytes(q.Invite, q.Sys, key, q.At, q.Email, q.Name, members)
	}
	if !ed25519.Verify(key, msg, sig) {
		s.refuse(w, "redeem", refBadSig)
		return
	}
	if !s.fresh(q.At) {
		s.refuse(w, "redeem", refStale)
		return
	}
	me := acpsys.MailboxID(key)
	ids := memberIDs(members)
	a := s.adm
	// A new system whose invite names no user: its redeemer's email (its
	// syntax and that its domain takes mail: a typo is refused here) and
	// name, checked before the lock (the DNS lookup).
	a.mu.Lock()
	fresh := a.f.Systems[q.Sys] == nil
	_, pref := s.checkInviteLocked(q.Invite, now)
	a.mu.Unlock()
	if fresh && pref != nil {
		// The invite's own refusal (used up, expired) comes first.
		s.refuse(w, "redeem", pref)
		return
	}
	var email, name string
	if pre, err := ParseInvite(q.Invite, s.InviteKeys); fresh && err == nil && pre.User == nil {
		var ref *refusal
		if email, name, ref = s.selfUser(r.Context(), q.Email, q.Name); ref != nil {
			s.m.count("dun_relay_email_refused_total", "reason", ref.reason)
			s.refuse(w, "redeem", ref)
			return
		}
	}
	a.mu.Lock()
	if _, gone := a.f.RevokedSystems[q.Sys]; gone {
		a.mu.Unlock()
		s.refuse(w, "redeem", refSysGone)
		return
	}
	if a.f.Systems[q.Sys] != nil {
		// Admitted already (a second try, or another device of it): the
		// invite is not spent again, and only a member may add members.
		if !a.memberOfLocked(q.Sys, me) {
			a.mu.Unlock()
			s.refuse(w, "redeem", refNotMember)
			return
		}
		a.addLocked(q.Sys, ids)
		err := a.saveLocked()
		a.mu.Unlock()
		if err != nil {
			s.Logf("relay: saving admissions: %v", err)
			http.Error(w, "the relay could not save", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sys": q.Sys, "already": true})
		return
	}
	inv, ref := s.checkInviteLocked(q.Invite, now)
	if ref != nil {
		a.mu.Unlock()
		s.refuse(w, "redeem", ref)
		return
	}
	if inv.User == nil && email == "" {
		// The system was admitted, then revoked or forgotten, between the
		// two locks: check its redeemer's details again.
		a.mu.Unlock()
		s.refuse(w, "redeem", refNeedUser)
		return
	}
	a.f.Invites[inv.ID]++
	ad := &admitted{Invite: inv.ID, At: now.UnixMilli()}
	how := "invite"
	if inv.User != nil {
		u := *inv.User
		u.EmailVerified = u.Email != "" // the operator signed it
		ad.User = &u
	} else {
		how = "self"
		ad.User = &User{ID: NewUserID(), Email: email, Name: name}
	}
	a.f.Systems[q.Sys] = ad
	a.addLocked(q.Sys, append([]string{me}, ids...))
	code := ""
	if s.mailer != nil && !ad.User.EmailVerified {
		// A fresh system: only the address's own rate can refuse; the
		// person sends another from the System dialog then.
		code, _ = a.issueCodeLocked(q.Sys, email, "", now)
	}
	err = a.saveLocked()
	left := inv.Uses - a.f.Invites[inv.ID]
	user := *ad.User
	a.mu.Unlock()
	if err != nil {
		s.Logf("relay: saving admissions: %v", err)
		http.Error(w, "the relay could not save", http.StatusInternalServerError)
		return
	}
	s.m.count("dun_relay_invites_redeemed_total", "", "")
	s.m.count("dun_relay_users_bound_total", "how", how)
	s.Logf("relay: invite %s admitted system %s for user %s (%d members; %d uses left)", inv.ID, short(q.Sys), user.ID, 1+len(ids), left)
	out := map[string]any{"ok": true, "sys": q.Sys, "user": user}
	if code != "" {
		out["code_sent"] = s.mailCode(r.Context(), email, code) == nil
	}
	writeJSON(w, http.StatusOK, out)
}

// serveVouch is POST /relay/vouch: a member admits new members of its
// system (a host or device it is adding).
func (s *Server) serveVouch(w http.ResponseWriter, r *http.Request) {
	var q vouchReq
	if !s.postJSON(w, r, &q, "vouch") {
		return
	}
	if !s.InviteOnly() {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "open": true})
		return
	}
	by, err := base64.StdEncoding.DecodeString(q.By)
	sig, err2 := base64.StdEncoding.DecodeString(q.Sig)
	members, ok := decodeKeys(q.Members)
	if err != nil || err2 != nil || !ok || len(by) != ed25519.PublicKeySize || !isID(q.Sys) || len(members) == 0 || len(members) > maxMembers {
		s.refuse(w, "vouch", refBadReq)
		return
	}
	if !ed25519.Verify(by, VouchBytes(q.Sys, by, q.At, members), sig) {
		s.refuse(w, "vouch", refBadSig)
		return
	}
	if !s.fresh(q.At) {
		s.refuse(w, "vouch", refStale)
		return
	}
	a := s.adm
	a.mu.Lock()
	if !a.memberOfLocked(q.Sys, acpsys.MailboxID(by)) {
		a.mu.Unlock()
		s.m.count("dun_relay_not_admitted_total", "at", "vouch")
		s.refuse(w, "vouch", &refusal{"not_admitted", "This relay is invite-only and this system is not admitted: redeem an invite in the System dialog."})
		return
	}
	a.addLocked(q.Sys, memberIDs(members))
	err = a.saveLocked()
	a.mu.Unlock()
	if err != nil {
		s.Logf("relay: saving admissions: %v", err)
		http.Error(w, "the relay could not save", http.StatusInternalServerError)
		return
	}
	s.m.count("dun_relay_vouches_total", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// serveRevoke is POST /relay/revoke: a revocation the operator signed
// offline (dun-acp relay revoke). Anyone may deliver it; only the
// operator's key makes one.
func (s *Server) serveRevoke(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Revocation string `json:"revocation"`
	}
	if !s.postJSON(w, r, &q, "revoke") {
		return
	}
	if !s.InviteOnly() {
		writeJSON(w, http.StatusConflict, errOpen)
		return
	}
	rv, err := ParseRevocation(q.Revocation, s.InviteKeys)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error(), "reason": "bad_code"})
		return
	}
	if err := s.Revoke(rv); err != nil {
		http.Error(w, "the relay could not save", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// Revoke applies a verified revocation: a revoked invite admits no more
// systems; a revoked system's hosts are dropped and refused; a revoked
// user's systems are each revoked, and an invite naming the user admits
// none after.
func (s *Server) Revoke(rv Revocation) error {
	a := s.adm
	a.mu.Lock()
	m := a.f.RevokedInvites
	what, name := "invite", short(rv.ID)
	switch rv.Kind {
	case RevokeSystem:
		m, what = a.f.RevokedSystems, "system"
	case RevokeUser:
		m, what, name = a.f.RevokedUsers, "user", rv.ID
	}
	_, had := m[rv.ID]
	m[rv.ID] = rv.At.UnixMilli()
	n := 0
	if rv.Kind == RevokeUser {
		for sys, ad := range a.f.Systems {
			if _, gone := a.f.RevokedSystems[sys]; !gone && ad.User != nil && ad.User.ID == rv.ID {
				a.f.RevokedSystems[sys] = rv.At.UnixMilli()
				n++
			}
		}
	}
	err := a.saveLocked()
	a.mu.Unlock()
	if err != nil {
		s.Logf("relay: saving admissions: %v", err)
		return err
	}
	if !had || n > 0 {
		s.m.count("dun_relay_revocations_total", "kind", what)
		if rv.Kind == RevokeUser {
			s.Logf("relay: user %s revoked (%d systems)", name, n)
		} else {
			s.Logf("relay: %s %s revoked", what, name)
		}
	}
	if rv.Kind == RevokeSystem || rv.Kind == RevokeUser {
		s.mu.Lock()
		var drop []*hostLink
		for mb, h := range s.hosts {
			if _, ok := a.systemOf(mb); !ok {
				drop = append(drop, h)
			}
		}
		s.mu.Unlock()
		for _, h := range drop {
			h.closeWith(CloseNotAdmitted, "this relay's operator withdrew this system's admission")
		}
	}
	return nil
}

// pairAuth is a member's signature over the relay's nonce, opening a code.
type pairAuth struct {
	Key string `json:"key"`
	Sig string `json:"sig"`
}

// pairOwner is whose share an allocation counts against: the member's
// system on an invite-only relay (and only a member may allocate); "" (the
// global cap only) on an open one.
func (s *Server) pairOwner(nonce []byte, auth *pairAuth) (string, error) {
	if !s.InviteOnly() {
		return "", nil
	}
	if auth == nil || nonce == nil {
		return "", errors.New(NotAdmitted)
	}
	key, err := base64.StdEncoding.DecodeString(auth.Key)
	sig, err2 := base64.StdEncoding.DecodeString(auth.Sig)
	if err != nil || err2 != nil || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, PairAuthBytes(nonce, key), sig) {
		return "", errors.New("the code request's signature does not verify")
	}
	sys, ok := s.adm.systemOf(acpsys.MailboxID(key))
	if !ok {
		return "", errors.New(NotAdmitted)
	}
	return "sys " + sys, nil
}

// Member reports whether key (an Ed25519 public key) is a member of the
// admitted, unrevoked system sys: checked is false on an open relay, which
// keeps no admissions and so can check nothing. A signed bug report's
// check (internal/bugreport, the hostless app's /debug/ routes).
func (s *Server) Member(sys string, key []byte) (checked, ok bool) {
	if s.adm == nil {
		return false, false
	}
	s.adm.mu.Lock()
	defer s.adm.mu.Unlock()
	return true, s.adm.memberOfLocked(sys, acpsys.MailboxID(key))
}

// admittedMailbox: on an open relay every mailbox; on an invite-only one,
// a member of an admitted system's.
func (s *Server) admittedMailbox(mb string) bool {
	if !s.InviteOnly() {
		return true
	}
	_, ok := s.adm.systemOf(mb)
	return ok
}

func closeWS(ws *websocket.Conn, code int, why string) {
	_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, why), time.Now().Add(time.Second))
	_ = ws.Close()
}

// sameSystem refuses a device channel opened from one system's origin to
// another system's host (docs/relay.md "One origin per system"): when the
// page's Origin carries a system label and the relay knows the mailbox's
// system (an invite-only relay), they must be the same. An open relay
// knows no mailbox's system; there the tunnel's handshake refuses a
// device that is not of the host's system.
func (s *Server) sameSystem(r *http.Request, mb string) bool {
	o := r.Header.Get("Origin")
	if o == "" || !s.InviteOnly() {
		return true
	}
	u, err := url.Parse(o)
	if err != nil {
		return false
	}
	label, _, ok := sysorigin.Split(u.Host)
	if !ok {
		return true
	}
	sys, known := s.adm.systemOf(mb)
	return !known || sys == label
}

// KnownSystem says whether label (a system's origin label, its relay id)
// is a system this relay serves: on an invite-only relay, an admitted,
// unrevoked one; an open relay keeps no systems and knows every id.
func (s *Server) KnownSystem(label string) bool {
	if !s.InviteOnly() {
		return true
	}
	s.adm.mu.Lock()
	defer s.adm.mu.Unlock()
	_, ok := s.adm.f.Systems[label]
	_, gone := s.adm.f.RevokedSystems[label]
	return ok && !gone
}
