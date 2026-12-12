package relay

import (
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"slices"
	"time"

	"github.com/iodesystems/dun/internal/acpsys"
)

// Removing a host or a device, and a host's last seen (docs/relay.md
// "Removing a host or a device").
//
// The system's list is the truth: a removal is an entry a device signs,
// a host attests after checking the TOTP code, and every host applies.
// The relay never sees the list, so the app also tells it, signed by a
// member device (POST /relay/drop): on an invite-only relay the dropped
// member ids leave the system's admission, a dropped host's link closes
// at once (CloseRemoved), and its later claims are refused as removed
// rather than as not admitted, so a dead host that comes back is told why
// and stops redialing every 30 s. A member vouching for the key again (a
// new pairing) takes it back. An open relay keeps no systems and cannot
// say who may drop whom; it answers {"open": true}, and the app delivers
// the removal entry to the host itself when the host is next on.
//
// POST /relay/seen says, per mailbox, whether its host is on the relay
// now and since when, or when it was last; on an invite-only relay only to
// a member of the mailboxes' system, signed, and with the removed ones
// marked. The relay already sees hosts connect and drop (it logs both);
// this tells a system's own devices when their host went away.

// CloseRemoved is the WebSocket close code for Removed.
const CloseRemoved = 4410

// Removed is what a removed host (or a device dialing it) is told.
const Removed = "this host was removed from its system"

// Labels of what a member signs to drop members and to ask when hosts were
// last seen.
const (
	DropLabel = "dun-relay-drop-v1\n"
	SeenLabel = "dun-relay-seen-v1\n"
)

// DropBytes is what a member signs to drop members (hosts or devices its
// system removed) from the system's admission.
func DropBytes(sys string, by []byte, at int64, members [][]byte) []byte {
	f := [][]byte{[]byte(sys), by, u64(uint64(at))}
	return authBytes(DropLabel, append(f, members...)...)
}

// SeenBytes is what a member signs to ask after its system's mailboxes.
func SeenBytes(sys string, key []byte, at int64, mailboxes []string) []byte {
	f := [][]byte{[]byte(sys), key, u64(uint64(at))}
	for _, m := range mailboxes {
		f = append(f, []byte(m))
	}
	return authBytes(SeenLabel, f...)
}

// seenRec is a mailbox's host: connected since, or last seen.
type seenRec struct {
	since time.Time // connected now, since then
	seen  time.Time // gone, last seen then
}

// maxSeen bounds the mailboxes the relay remembers a last-seen for.
const maxSeen = 50000

// removedMailbox reports whether mb's system removed it and it is in no
// other admitted system.
func (s *Server) removedMailbox(mb string) bool {
	if s.adm == nil {
		return false
	}
	a := s.adm
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.systemOfLocked(mb); ok {
		return false
	}
	for sys, ad := range a.f.Systems {
		if _, gone := a.f.RevokedSystems[sys]; gone {
			continue
		}
		if _, ok := ad.Removed[mb]; ok {
			return true
		}
	}
	return false
}

// serveDrop is POST /relay/drop: a member of a system drops members its
// system removed.
func (s *Server) serveDrop(w http.ResponseWriter, r *http.Request) {
	var q vouchReq
	if !s.postJSON(w, r, &q, "drop") {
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
		s.refuse(w, "drop", refBadReq)
		return
	}
	if !ed25519.Verify(by, DropBytes(q.Sys, by, q.At, members), sig) {
		s.refuse(w, "drop", refBadSig)
		return
	}
	if !s.fresh(q.At) {
		s.refuse(w, "drop", refStale)
		return
	}
	a := s.adm
	a.mu.Lock()
	if !a.memberOfLocked(q.Sys, acpsys.MailboxID(by)) {
		a.mu.Unlock()
		s.m.count("dun_relay_not_admitted_total", "at", "drop")
		s.refuse(w, "drop", &refusal{"not_admitted", "This device is not a member of an admitted system on this relay."})
		return
	}
	ids := memberIDs(members)
	n := a.dropLocked(q.Sys, ids, s.now())
	err = a.saveLocked()
	a.mu.Unlock()
	if err != nil {
		s.Logf("relay: saving admissions: %v", err)
		http.Error(w, "the relay could not save", http.StatusInternalServerError)
		return
	}
	for range n {
		s.m.count("dun_relay_members_dropped_total", "", "")
	}
	s.Logf("relay: system %s dropped %d members", short(q.Sys), n)
	// The dropped hosts' links close now: their tunnels with them.
	s.mu.Lock()
	var drop []*hostLink
	for _, id := range ids {
		if h := s.hosts[id]; h != nil && !s.admittedMailbox(id) { // s.mu, then the admissions' lock, as Revoke
			drop = append(drop, h)
		}
	}
	s.mu.Unlock()
	for _, h := range drop {
		h.closeWith(CloseRemoved, Removed)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dropped": n})
}

// dropLocked takes ids out of sys's members, marking them removed; how
// many were members.
func (a *admissions) dropLocked(sys string, ids []string, now time.Time) int {
	ad := a.f.Systems[sys]
	if ad == nil {
		return 0
	}
	n := 0
	for _, id := range ids {
		if i := slices.Index(ad.Members, id); i >= 0 {
			ad.Members = slices.Delete(ad.Members, i, i+1)
			n++
		}
		if j := slices.Index(a.index[id], sys); j >= 0 {
			a.index[id] = slices.Delete(a.index[id], j, j+1)
			if len(a.index[id]) == 0 {
				delete(a.index, id)
			}
		}
		if ad.Removed == nil {
			ad.Removed = map[string]int64{}
		}
		if _, had := ad.Removed[id]; !had {
			ad.Removed[id] = now.UnixMilli()
		}
	}
	return n
}

type seenReq struct {
	Sys       string   `json:"sys,omitempty"`
	Key       string   `json:"key,omitempty"`
	At        int64    `json:"at,omitempty"`
	Sig       string   `json:"sig,omitempty"`
	Mailboxes []string `json:"mailboxes"`
}

// SeenHost is one mailbox in /relay/seen's answer (times in unix ms).
type SeenHost struct {
	Online  bool  `json:"online"`
	Since   int64 `json:"since,omitempty"`   // online: connected since
	Seen    int64 `json:"seen,omitempty"`    // offline: last seen; 0 not since the relay started
	Removed int64 `json:"removed,omitempty"` // its system dropped it then (an invite-only relay)
}

// maxSeenAsk bounds the mailboxes one /relay/seen asks after.
const maxSeenAsk = 256

// serveSeen is POST /relay/seen.
func (s *Server) serveSeen(w http.ResponseWriter, r *http.Request) {
	var q seenReq
	if !s.postJSON(w, r, &q, "seen") {
		return
	}
	if len(q.Mailboxes) > maxSeenAsk {
		s.refuse(w, "seen", refBadReq)
		return
	}
	for _, mb := range q.Mailboxes {
		if !isID(mb) {
			s.refuse(w, "seen", refBadReq)
			return
		}
	}
	// On an invite-only relay: a member of sys, and only sys's mailboxes.
	allowed := func(string) (bool, int64) { return true, 0 }
	if s.InviteOnly() {
		mq := memberReq{Sys: q.Sys, Key: q.Key, At: q.At, Sig: q.Sig}
		me, ref := s.member(mq, func(k []byte) []byte { return SeenBytes(q.Sys, k, q.At, q.Mailboxes) })
		if ref != nil {
			s.refuse(w, "seen", ref)
			return
		}
		a := s.adm
		a.mu.Lock()
		ok := a.memberOfLocked(q.Sys, me)
		ad := a.f.Systems[q.Sys]
		members := map[string]bool{}
		removed := map[string]int64{}
		if ok && ad != nil {
			for _, m := range ad.Members {
				members[m] = true
			}
			for m, at := range ad.Removed {
				removed[m] = at
			}
		}
		a.mu.Unlock()
		if !ok {
			s.refuse(w, "seen", &refusal{"not_admitted", NotAdmitted})
			return
		}
		allowed = func(mb string) (bool, int64) { return members[mb] || removed[mb] > 0, removed[mb] }
	}
	out := map[string]SeenHost{}
	s.mu.Lock()
	for _, mb := range q.Mailboxes {
		ok, rm := allowed(mb)
		if !ok {
			continue
		}
		h := SeenHost{Removed: rm}
		if rec, ok := s.seen[mb]; ok {
			if _, on := s.hosts[mb]; on && !rec.since.IsZero() {
				h.Online, h.Since = true, rec.since.UnixMilli()
			} else if !rec.seen.IsZero() {
				h.Seen = rec.seen.UnixMilli()
			}
		}
		out[mb] = h
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "started": s.started.UnixMilli(), "now": s.now().UnixMilli(), "hosts": out})
}

// rememberSeenLocked records mb's host connecting (on) or going (s.mu held).
func (s *Server) rememberSeenLocked(mb string, on bool) {
	if on {
		s.seen[mb] = seenRec{since: s.now()}
	} else {
		s.seen[mb] = seenRec{seen: s.now()}
	}
	if len(s.seen) > maxSeen {
		for k, v := range s.seen {
			if v.since.IsZero() && k != mb {
				delete(s.seen, k)
				break
			}
		}
	}
}
