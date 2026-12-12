package dundpeer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The handshake (wire.go has its order), both sides, over any Conn. Its
// frames up to hs.auth are not sealed: they carry names, public keys,
// nonces and ephemeral public keys, nothing secret. What it yields is a
// path: the Conn with its two sealers, and what the link needs to choose
// between paths.

// hsOut is a finished handshake.
type hsOut struct {
	path         *path
	pub          ed25519.PublicKey // the other side's
	sid, peerSID []byte
}

func sendMsg(c Conn, typ string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	e, err := json.Marshal(Envelope{Type: typ, Body: b})
	if err != nil {
		return err
	}
	return c.WriteMsg(e)
}

// recvMsg reads the next handshake notice, which must be one of want; an
// hs.error from the other side is returned as a *RemoteError. A message
// over hsMaxMsg is refused (the WebSocket transport refuses it before
// reading it: wsConn's read limit). Bodies are read strictly, unknown
// fields refused, but for hs.open's: an older or newer build's must be
// read far enough to say which side to upgrade.
func recvMsg(c Conn, d time.Duration, out any, want ...string) (string, error) {
	_ = c.SetReadDeadline(time.Now().Add(d))
	b, err := c.ReadMsg()
	if err != nil {
		return "", err
	}
	if len(b) > hsMaxMsg {
		return "", fmt.Errorf("handshake: a message of %d bytes, over %d", len(b), hsMaxMsg)
	}
	var e Envelope
	if err := json.Unmarshal(b, &e); err != nil {
		return "", fmt.Errorf("handshake: not a frame: %w", err)
	}
	if e.Type == hsError {
		var he hsErr
		_ = json.Unmarshal(e.Body, &he)
		return "", &RemoteError{Msg: he.Error}
	}
	for _, w := range want {
		if e.Type != w {
			continue
		}
		if out != nil && len(e.Body) > 0 {
			if err := decodeBody(e.Body, out, e.Type != hsOpen); err != nil {
				return "", fmt.Errorf("%s: %w", e.Type, err)
			}
		}
		return e.Type, nil
	}
	return "", fmt.Errorf("handshake: got %q, want %s", e.Type, strings.Join(want, " or "))
}

func decodeBody(b []byte, out any, strict bool) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	if strict {
		dec.DisallowUnknownFields()
	}
	return dec.Decode(out)
}

// RemoteError is the other side's hs.error.
type RemoteError struct{ Msg string }

func (e *RemoteError) Error() string { return "the other dund says: " + e.Msg }

// errNotAccepted: the dialled side did not take this side's hs.auth.
var errNotAccepted = errors.New(msgNotAccepted)

func hsFail(c Conn, err error) {
	_ = sendMsg(c, hsError, hsErr{Error: err.Error()})
	_ = c.Close()
}

func nonce() []byte {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return b
}

func newSID() []byte {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return b
}

// pathID names a path on both sides: the dialler's replaces names the one
// it lost.
func pathID(t transcript) []byte {
	s := sha256.Sum256(t.bytes("path-id"))
	return s[:16]
}

// upgradeSide says which side of a handshake must upgrade, from the other
// side's hs version.
func upgradeSide(theirs int, there string) string {
	if theirs < hsVersion {
		return fmt.Sprintf("the dund at %s speaks peer handshake %d, this one %d: upgrade dun there", there, theirs, hsVersion)
	}
	return fmt.Sprintf("the dund at %s speaks peer handshake %d, this one %d: upgrade dun here", there, theirs, hsVersion)
}

// theirVersion is the newest handshake version a dialler says it speaks.
func theirVersion(op hsOpenBody) int {
	v := op.HS
	for _, o := range op.Offer {
		v = max(v, o)
	}
	return v
}

// dialOpts is what dialHS is asked to do.
type dialOpts struct {
	addr string // as shown
	kind string // the candidate kind the Conn was dialled by
	// want, when set, is the key the other side must have (a redial, or a
	// peer named through a hub); wantFP the same by fingerprint (connect
	// --fp).
	want   ed25519.PublicKey
	wantFP string
	// pair: pairing is allowed (connect); rec is then the record to keep
	// for the new peer (its address or hub), and onCode shows the code.
	pair bool
	rec  Peer
	// forcePair pairs even when this side has the key paired: the other
	// side forgot this one (it did not accept hs.auth).
	forcePair bool
	onCode    func(Code)
}

// dialHS runs the handshake from this side.
func (m *Manager) dialHS(c Conn, o dialOpts) (*hsOut, error) {
	self := m.self()
	eph, err := ephemeral()
	if err != nil {
		return nil, err
	}
	t := transcript{hs: hsVersion, dOffer: hsOffer, dName: self.Name, dKey: self.Pub(), dNonce: nonce(), dEph: eph.PublicKey().Bytes()}
	commit := commitment(hsVersion, hsOffer, t.dName, t.dKey, t.dNonce, t.dEph)
	if err := sendMsg(c, hsOpen, hsOpenBody{HS: hsVersion, Offer: hsOffer, Name: self.Name, Key: self.Pub(), Commit: commit}); err != nil {
		return nil, err
	}
	var op hsOpenBody
	if _, err := recvMsg(c, hsWait, &op, hsOpen); err != nil {
		return nil, err
	}
	if op.HS != hsVersion {
		return nil, errors.New(upgradeSide(op.HS, o.addr))
	}
	if len(op.Key) != ed25519.PublicKeySize || len(op.Nonce) != 32 || len(op.Eph) != 32 || len(op.Commit) != 0 || len(op.Offer) > 16 {
		return nil, errors.New("hs.open: a bad key, nonce, ephemeral key or offer")
	}
	if err := CheckName(op.Name); err != nil {
		return nil, err
	}
	sPub := ed25519.PublicKey(op.Key)
	if o.want != nil && !sPub.Equal(o.want) {
		return nil, fmt.Errorf("the dund at %s has key %s, not the one asked for", o.addr, Fingerprint(sPub))
	}
	if o.wantFP != "" && !fpMatch(Fingerprint(sPub), o.wantFP) {
		return nil, fmt.Errorf("the dund at %s has key %s, not %s", o.addr, Fingerprint(sPub), o.wantFP)
	}
	if sPub.Equal(self.Pub()) {
		return nil, errors.New("that is this dund")
	}
	t.sOffer, t.sName, t.sKey, t.sNonce, t.sEph = op.Offer, op.Name, sPub, op.Nonce, op.Eph
	if err := sendMsg(c, hsReveal, hsRevealBody{Nonce: t.dNonce, Eph: t.dEph}); err != nil {
		return nil, err
	}
	shared, err := sharedSecret(eph, t.sEph)
	if err != nil {
		return nil, err
	}
	key := keyString(sPub)
	_, mine := m.peerByKey(key)
	pairing := false
	switch {
	case mine && !o.forcePair:
	case !o.pair:
		return nil, fmt.Errorf("%s is not paired here", op.Name)
	default:
		if err := pairFrom(c, t, shared, o.onCode); err != nil {
			return nil, err
		}
		pairing = true
	}
	if err := sendMsg(c, hsAuth, hsSig{Sig: t.sign(self.Key, "dialler")}); err != nil {
		return nil, err
	}
	var sig hsSig
	if _, err := recvMsg(c, hsWait, &sig, hsAuth); err != nil {
		var re *RemoteError
		if errors.As(err, &re) && re.Msg == msgNotAccepted {
			return nil, fmt.Errorf("%s does not know this dund (unpaired there?): pair again with dun dund connect %s: %w", op.Name, o.addr, errNotAccepted)
		}
		return nil, err
	}
	if !t.verify(sPub, "dialled", sig.Sig) {
		return nil, errors.New("hs.auth: the other dund's signature does not verify")
	}
	if pairing { // only now: the other side proved the code was typed there, and signed
		m.mu.Lock()
		now := m.now()
		rec := o.rec
		rec.Name, rec.Key, rec.Paired, rec.LastSeen = t.sName, key, now, now
		m.peers, _ = record(m.peers, m.id.Name, rec)
		m.saveLocked()
		m.mu.Unlock()
	}
	mineLink := hsLinkBody{SID: m.sidFor(key), Path: o.kind, Seq: m.seq.Add(1), Replaces: m.lostPath(key)}
	return finishHS(c, shared, t, true, o.addr, sPub, mineLink)
}

// finishHS derives the path's keys, and trades each side's link values
// (hs.link) as the first sealed frame each way.
func finishHS(c Conn, shared []byte, t transcript, dialler bool, addr string, peer ed25519.PublicKey, mine hsLinkBody) (*hsOut, error) {
	tx, rx, err := pathKeys(shared, t, dialler)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(mine)
	if err != nil {
		return nil, err
	}
	e, err := json.Marshal(Envelope{Type: hsLink, Body: b})
	if err != nil {
		return nil, err
	}
	if err := c.WriteMsg(tx.seal(e)); err != nil {
		return nil, err
	}
	_ = c.SetReadDeadline(time.Now().Add(hsWait))
	f, err := c.ReadMsg()
	if err != nil {
		return nil, err
	}
	if len(f) > hsMaxMsg {
		return nil, errors.New("hs.link: too large")
	}
	pt, err := rx.open(f)
	if err != nil {
		return nil, fmt.Errorf("hs.link: %w", err)
	}
	var env Envelope
	if err := json.Unmarshal(pt, &env); err != nil || env.Type != hsLink {
		return nil, errors.New("hs.link: not the link's values")
	}
	var theirs hsLinkBody
	if err := decodeBody(env.Body, &theirs, true); err != nil {
		return nil, fmt.Errorf("hs.link: %w", err)
	}
	if len(theirs.SID) != 16 {
		return nil, errors.New("hs.link: a bad link id")
	}
	d := mine
	if !dialler {
		d = theirs
		if _, ok := kindRank[d.Path]; !ok {
			return nil, fmt.Errorf("hs.link: no candidate kind %q", d.Path)
		}
		if len(d.Replaces) != 0 && len(d.Replaces) != 16 {
			return nil, errors.New("hs.link: a bad path id")
		}
	} else if theirs.Path != "" || theirs.Seq != 0 || len(theirs.Replaces) != 0 {
		return nil, errors.New("hs.link: the dialled side sends only its link id")
	}
	if rl, ok := c.(interface{ SetReadLimit(int64) }); ok {
		rl.SetReadLimit(maxFrame)
	}
	p := &path{conn: c, tx: tx, rx: rx, kind: d.Path, dialler: t.dKey, ours: dialler, seq: d.Seq,
		addr: addr, id: pathID(t), replaces: d.Replaces, done: make(chan struct{}), drained: make(chan struct{})}
	return &hsOut{path: p, pub: peer, sid: mine.SID, peerSID: theirs.SID}, nil
}

// pairFrom asks to pair, shows the code, and checks the other side's
// proof that the code, secret part and all, was typed there (hs.paired).
// Nothing is recorded here: dialHS records once the other side has signed
// too. Until then the other dund's name and key are only what it says:
// the person checks the fingerprint against `dun dund status` on it.
func pairFrom(c Conn, t transcript, shared []byte, onCode func(Code)) error {
	if err := sendMsg(c, hsPair, struct{}{}); err != nil {
		return err
	}
	var pd struct {
		Expires time.Time `json:"expires"`
	}
	if _, err := recvMsg(c, hsWait, &pd, hsPending); err != nil {
		return err
	}
	secret := pairSecret()
	if onCode != nil {
		onCode(Code{Code: ShowCode(pairCode(t) + secret), Name: t.sName, Fingerprint: Fingerprint(t.sKey), Expires: pd.Expires})
	}
	var paired hsPairedBody
	if _, err := recvMsg(c, CodeTTL+hsWait, &paired, hsPaired); err != nil {
		return err
	}
	want, err := confirmMAC(shared, t, secret)
	if err != nil {
		return err
	}
	if !hmac.Equal(paired.MAC, want) {
		return fmt.Errorf("the code typed on %s is not the one shown here (or that is not the dund it says): nothing is paired", t.sName)
	}
	return nil
}

// acceptHS is the dialled side. host is what the pairing rate limit
// counts; expect, when set, is the key the dialler must have (the one the
// hub that forwards the stream named).
func (m *Manager) acceptHS(c Conn, host, addr string, expect ed25519.PublicKey) (_ *hsOut, err error) {
	var op hsOpenBody
	if _, err := recvMsg(c, hsWait, &op, hsOpen); err != nil {
		return nil, err
	}
	if !slices.Contains(op.Offer, hsVersion) {
		return nil, errors.New(upgradeSide(theirVersion(op), "the other end"))
	}
	if len(op.Key) != ed25519.PublicKeySize || len(op.Commit) != sha256.Size || len(op.Offer) > 16 {
		return nil, errors.New("hs.open: a bad key, commitment or offer")
	}
	if err := CheckName(op.Name); err != nil {
		return nil, err
	}
	dPub := ed25519.PublicKey(op.Key)
	if expect != nil && !dPub.Equal(expect) {
		return nil, errors.New("hs.open: not the key the hub said the stream is from")
	}
	if m.gate != nil { // the relay's invite gate: refused here, before any framing
		if err := m.gate.Admit(addr, dPub); err != nil {
			return nil, err
		}
	}
	self := m.self()
	if dPub.Equal(self.Pub()) {
		return nil, errors.New("that is this dund")
	}
	eph, err := ephemeral()
	if err != nil {
		return nil, err
	}
	t := transcript{hs: hsVersion, dOffer: op.Offer, sOffer: hsOffer, dName: op.Name, dKey: dPub,
		sName: self.Name, sKey: self.Pub(), sNonce: nonce(), sEph: eph.PublicKey().Bytes()}
	if err := sendMsg(c, hsOpen, hsOpenBody{HS: hsVersion, Offer: hsOffer, Name: self.Name, Key: self.Pub(), Nonce: t.sNonce, Eph: t.sEph}); err != nil {
		return nil, err
	}
	var rv hsRevealBody
	if _, err := recvMsg(c, hsWait, &rv, hsReveal); err != nil {
		return nil, err
	}
	if len(rv.Nonce) != 32 || len(rv.Eph) != 32 ||
		subtle.ConstantTimeCompare(commitment(op.HS, op.Offer, op.Name, op.Key, rv.Nonce, rv.Eph), op.Commit) != 1 {
		return nil, errors.New("hs.reveal: not what hs.open committed to")
	}
	t.dNonce, t.dEph = rv.Nonce, rv.Eph
	shared, err := sharedSecret(eph, t.dEph)
	if err != nil {
		return nil, err
	}
	var sig hsSig
	typ, err := recvMsg(c, hsWait, &sig, hsAuth, hsPair)
	if err != nil {
		return nil, err
	}
	var ap *approval
	defer func() { // the person who typed the code hears how it ended
		if ap != nil && err != nil {
			ap.done <- approveResult{err: err}
		}
	}()
	if typ == hsPair {
		if ap, err = m.awaitCode(c, t, shared, host, addr, &sig); err != nil {
			return nil, err
		}
	}
	key := keyString(dPub)
	_, known := m.peerByKey(key)
	if !t.verify(dPub, "dialler", sig.Sig) || (!known && ap == nil) {
		return nil, errNotAccepted // one answer for both: a probe learns nothing
	}
	if ap != nil { // only now: the code was typed here, and the dialler signed
		m.mu.Lock()
		now := m.now()
		var rec Peer
		m.peers, rec = record(m.peers, m.id.Name, Peer{Name: t.dName, Key: key, Paired: now, Addr: addr, LastSeen: now})
		m.saveLocked()
		m.keepLocked(rec.Key)
		m.mu.Unlock()
		ap.done <- approveResult{rec: rec}
		ap = nil
	}
	if err := sendMsg(c, hsAuth, hsSig{Sig: t.sign(self.Key, "dialled")}); err != nil {
		return nil, err
	}
	return finishHS(c, shared, t, false, addr, dPub, hsLinkBody{SID: m.sidFor(key)})
}

// approval is a code typed here (Approve) for a waiting pairing: the
// code's secret part, and where to say how the pairing ended.
type approval struct {
	secret string
	err    error // the code came too late
	done   chan approveResult
}

type approveResult struct {
	rec Peer
	err error
}

// awaitCode holds a pairing open until its code is typed here (Approve),
// it expires, or the dialler goes; then proves to the dialler that the
// code was typed (hs.paired) and reads its hs.auth into sig. Nothing is
// recorded here (acceptHS does, after the signature).
func (m *Manager) awaitCode(c Conn, t transcript, shared []byte, host, addr string, sig *hsSig) (ap *approval, err error) {
	code := pairCode(t)
	m.mu.Lock()
	if !m.allowLocked(host) {
		m.mu.Unlock()
		return nil, fmt.Errorf("too many pairing attempts from %s; wait a few minutes", host)
	}
	if len(m.pending) >= pendingMax {
		m.mu.Unlock()
		return nil, errors.New("too many pairings wait here already")
	}
	n := 0
	for _, q := range m.pending {
		if q.host == host {
			n++
		}
	}
	if n >= pendingPerHost {
		m.mu.Unlock()
		return nil, fmt.Errorf("too many pairings from %s wait here already", host)
	}
	if m.pending[code] != nil {
		m.mu.Unlock()
		return nil, errors.New("a pairing with that code waits already; try again")
	}
	p := &pending{code: code, name: t.dName, pub: t.dKey, host: host, addr: addr, expires: m.now().Add(CodeTTL), ok: make(chan approval, 1)}
	m.pending[code] = p
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if m.pending[code] == p {
			delete(m.pending, code)
		}
		m.mu.Unlock()
		if ap != nil {
			return
		}
		select { // typed just as it ended: say so
		case a := <-p.ok:
			if a.done != nil {
				why := err
				if why == nil {
					why = errors.New("the pairing ended")
				}
				a.done <- approveResult{err: why}
			}
		default:
		}
	}()
	if err := sendMsg(c, hsPending, map[string]any{"expires": p.expires}); err != nil {
		return nil, err
	}
	m.notify(fmt.Sprintf("dund %s (key %s, from %s) asks to pair: if you started it, type the code its connect shows: dun dund pair <code> (within %d minutes)",
		t.dName, Fingerprint(t.dKey), addr, int(CodeTTL/time.Minute)))
	// The dialler says nothing more until hs.paired: the read under way
	// ends early only when it goes, and otherwise is its hs.auth.
	next := make(chan error, 1)
	go func() {
		_, err := recvMsg(c, CodeTTL+2*hsWait, sig, hsAuth)
		next <- err
	}()
	tm := time.NewTimer(CodeTTL)
	defer tm.Stop()
	select {
	case a := <-p.ok:
		if a.err != nil {
			return nil, a.err
		}
		ap = &a
	case <-tm.C:
		return nil, ErrCodeExpired
	case err := <-next:
		if err == nil {
			err = errors.New("hs.auth before the code was typed")
		}
		return nil, fmt.Errorf("the dialler left before the code was typed: %w", err)
	case <-m.ctx.Done():
		return nil, errors.New("dund is stopping")
	}
	mac, err := confirmMAC(shared, t, ap.secret)
	if err != nil {
		return ap, err
	}
	if err := sendMsg(c, hsPaired, hsPairedBody{MAC: mac}); err != nil {
		return ap, err
	}
	select {
	case err := <-next:
		var re *RemoteError
		if errors.As(err, &re) {
			return ap, fmt.Errorf("the dialler refused: %s", re.Msg)
		}
		return ap, err
	case <-time.After(hsWait):
		return ap, errors.New("no hs.auth after pairing")
	}
}

// fpMatch: the fingerprint shown is the one the person gave (case, colons
// and spaces aside). The whole fingerprint, so a key cannot be ground to
// match a short prefix.
func fpMatch(fp, given string) bool {
	norm := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r == ':' || r == ' ' || r == '-' {
				return -1
			}
			return r
		}, strings.ToLower(s))
	}
	return norm(fp) == norm(given)
}

// ── TOTP secret migration, host to host ─────────────────────────────
//
// When a host system moves to a new host, its enrolled TOTP secret moves
// with it — directly between the two hosts, over the link one holds to
// the other: the request rides Link.Call, so the frame is sealed by the
// link's path keys (seal.go), derived from both sides' handshake keys —
// the new host's included — and only those two ends open it. A middle
// (a hub or the relay forwarding the stream) sees sealed bytes only.
// The secret never crosses a device: the request goes on the one link to
// the named peer, and a peer that registered no sink serves no
// totp.migrate, so a migration aimed at one is refused before the secret
// leaves. The sending host drops its own copy once the reply says it is
// stored; that is the host system's doing, not this seam's.

// ReqTotpMigrate is the request type a host says to hand its TOTP
// secret to another host. A dund advertises it in hello only while a
// sink is registered (SetTotpSink).
const ReqTotpMigrate = "totp.migrate"

// totpMaxSecret bounds a migrated secret: a TOTP secret is tens of
// bytes, and anything larger is not one — refused at both ends, and
// never sealed into a frame.
const totpMaxSecret = 4096

// TotpMigrateBody is ReqTotpMigrate's body: the secret as enrolled.
type TotpMigrateBody struct {
	Secret []byte `json:"secret"`
}

// TotpSink is where a receiving host puts a migrated secret, called with
// the sending host's recorded name.
type TotpSink func(from string, secret []byte) error

// SetTotpSink registers this dund as a receiver of migrated TOTP
// secrets: from the next hello on it serves totp.migrate, and a nil
// stops serving it. The link's other end is the sender; the sink runs
// on the link's reader.
func (m *Manager) SetTotpSink(s TotpSink) {
	m.mu.Lock()
	if s == nil {
		delete(m.handlers, ReqTotpMigrate)
	} else {
		m.handlers[ReqTotpMigrate] = totpHandler(s)
	}
	m.mu.Unlock()
	m.helloAll()
}

func totpHandler(s TotpSink) Handler {
	return func(_ context.Context, l *Link, body json.RawMessage) (any, error) {
		var b TotpMigrateBody
		if err := json.Unmarshal(body, &b); err != nil {
			return nil, err
		}
		if len(b.Secret) == 0 || len(b.Secret) > totpMaxSecret {
			return nil, errors.New("no secret, or not one of a size a secret comes in")
		}
		if err := s(l.Peer().Name, b.Secret); err != nil {
			return nil, err
		}
		return map[string]any{"stored": true}, nil
	}
}

// SendTotpSecret hands the TOTP secret to the peer called peerName, as
// a host migration does: the frame rides the link to that peer, sealed
// by the link's path keys, so only that peer opens it. A peer that
// serves no totp.migrate (one with no sink, a device among them) is
// refused by the link's own cap check, and the secret never leaves.
func (m *Manager) SendTotpSecret(ctx context.Context, peerName string, secret []byte) error {
	if len(secret) == 0 {
		return errors.New("no secret to migrate")
	}
	if len(secret) > totpMaxSecret {
		return fmt.Errorf("a secret of %d bytes, over %d", len(secret), totpMaxSecret)
	}
	l := m.Link(peerName)
	if l == nil {
		return fmt.Errorf("no link to %q to migrate the secret over", peerName)
	}
	if _, err := l.Call(ctx, ReqTotpMigrate, TotpMigrateBody{Secret: secret}); err != nil {
		return fmt.Errorf("migrating the secret to %q: %w", peerName, err)
	}
	return nil
}
