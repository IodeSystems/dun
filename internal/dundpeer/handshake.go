package dundpeer

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// The handshake (wire.go has its order), both sides, over any Conn. Its
// frames are not sealed: they carry names, public keys, nonces and
// ephemeral public keys, nothing secret. What it yields is a path: the
// Conn with its two sealers, and what the link needs to choose between
// paths.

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
// hs.error from the other side is returned as a *RemoteError.
func recvMsg(c Conn, d time.Duration, out any, want ...string) (string, error) {
	_ = c.SetReadDeadline(time.Now().Add(d))
	b, err := c.ReadMsg()
	if err != nil {
		return "", err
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
		if e.Type == w {
			if out != nil && len(e.Body) > 0 {
				if err := json.Unmarshal(e.Body, out); err != nil {
					return "", fmt.Errorf("%s: %w", e.Type, err)
				}
			}
			return e.Type, nil
		}
	}
	return "", fmt.Errorf("handshake: got %q, want %s", e.Type, strings.Join(want, " or "))
}

// RemoteError is the other side's hs.error.
type RemoteError struct{ Msg string }

func (e *RemoteError) Error() string { return "the other dund says: " + e.Msg }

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

// dialHS runs the handshake from this side. want, when set, is the key the
// other side must have (a redial). pair: pairing is allowed (connect); rec
// is then the record to keep for the new peer (its address or hub). kind is
// the candidate kind c was dialled by.
func (m *Manager) dialHS(c Conn, addr string, pair bool, want ed25519.PublicKey, kind string, rec Peer, onCode func(Code)) (*hsOut, error) {
	self := m.self()
	eph, err := ephemeral()
	if err != nil {
		return nil, err
	}
	t := transcript{dName: self.Name, dKey: self.Pub(), dNonce: nonce(), dEph: eph.PublicKey().Bytes(), path: kind, seq: m.seq.Add(1)}
	if err := sendMsg(c, hsOpen, hsOpenBody{HS: hsVersion, Name: self.Name, Key: self.Pub(), Commit: commitment(t.dNonce, t.dEph)}); err != nil {
		return nil, err
	}
	var op hsOpenBody
	if _, err := recvMsg(c, hsWait, &op, hsOpen); err != nil {
		return nil, err
	}
	if op.HS != hsVersion {
		return nil, errors.New(upgradeSide(op.HS, addr))
	}
	if len(op.Key) != ed25519.PublicKeySize || len(op.Nonce) != 32 || len(op.Eph) != 32 || len(op.SID) != 16 {
		return nil, errors.New("hs.open: a bad key, nonce, ephemeral key or link id")
	}
	if err := CheckName(op.Name); err != nil {
		return nil, err
	}
	sPub := ed25519.PublicKey(op.Key)
	if want != nil && !sPub.Equal(want) {
		return nil, fmt.Errorf("the dund at %s has key %s, not the one paired", addr, Fingerprint(sPub))
	}
	if sPub.Equal(self.Pub()) {
		return nil, errors.New("that is this dund")
	}
	key := keyString(sPub)
	t.sName, t.sKey, t.sNonce, t.sEph, t.sSID = op.Name, sPub, op.Nonce, op.Eph, op.SID
	t.dSID = m.sidFor(key)
	rv := hsRevealBody{Nonce: t.dNonce, Eph: t.dEph, SID: t.dSID, Path: kind, Seq: t.seq, Replaces: m.lostPath(key)}
	t.replaces = rv.Replaces
	if err := sendMsg(c, hsReveal, rv); err != nil {
		return nil, err
	}
	_, mine := m.peerByKey(key)
	switch {
	case mine && op.Known:
	case !pair && !mine:
		return nil, fmt.Errorf("%s is not paired here", op.Name)
	case !pair:
		return nil, fmt.Errorf("%s does not know this dund (unpaired there?): pair again with dun dund connect %s", op.Name, addr)
	default:
		if err := m.pairFrom(c, t, rec, onCode); err != nil {
			return nil, err
		}
	}
	if err := sendMsg(c, hsAuth, hsSig{Sig: t.sign(self.Key, "dialler")}); err != nil {
		return nil, err
	}
	var sig hsSig
	if _, err := recvMsg(c, hsWait, &sig, hsAuth); err != nil {
		return nil, err
	}
	if !t.verify(sPub, "dialled", sig.Sig) {
		return nil, errors.New("hs.auth: the other dund's signature does not verify")
	}
	return m.finishHS(c, eph, t, true, addr, sPub)
}

func (m *Manager) finishHS(c Conn, eph *ecdh.PrivateKey, t transcript, dialler bool, addr string, peer ed25519.PublicKey) (*hsOut, error) {
	peerEph := t.sEph
	if !dialler {
		peerEph = t.dEph
	}
	tx, rx, err := pathKeys(eph, peerEph, t, dialler)
	if err != nil {
		return nil, err
	}
	p := &path{conn: c, tx: tx, rx: rx, kind: t.path, dialler: t.dKey, ours: dialler, seq: t.seq,
		addr: addr, id: pathID(t), replaces: t.replaces, done: make(chan struct{}), drained: make(chan struct{})}
	if dialler {
		return &hsOut{path: p, pub: peer, sid: t.dSID, peerSID: t.sSID}, nil
	}
	return &hsOut{path: p, pub: peer, sid: t.sSID, peerSID: t.dSID}, nil
}

// pairFrom asks to pair, shows the code, and records the peer (rec, with
// the other side's name and key) once the other side says its code was
// typed. Until the code is typed there, the other dund's name and key are
// only what it says: the person checks the fingerprint against `dun dund
// status` on it.
func (m *Manager) pairFrom(c Conn, t transcript, rec Peer, onCode func(Code)) error {
	if err := sendMsg(c, hsPair, struct{}{}); err != nil {
		return err
	}
	var pd struct {
		Expires time.Time `json:"expires"`
	}
	if _, err := recvMsg(c, hsWait, &pd, hsPending); err != nil {
		return err
	}
	if onCode != nil {
		onCode(Code{Code: ShowCode(pairCode(t)), Name: t.sName, Fingerprint: Fingerprint(t.sKey), Expires: pd.Expires})
	}
	if _, err := recvMsg(c, CodeTTL+hsWait, nil, hsPaired); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	rec.Name, rec.Key, rec.Paired, rec.LastSeen = t.sName, keyString(t.sKey), now, now
	m.peers, _ = record(m.peers, m.id.Name, rec)
	m.saveLocked()
	return nil
}

// acceptHS is the dialled side. host is what the pairing rate limit
// counts.
func (m *Manager) acceptHS(c Conn, host, addr string) (*hsOut, error) {
	var op hsOpenBody
	if _, err := recvMsg(c, hsWait, &op, hsOpen); err != nil {
		return nil, err
	}
	if op.HS != hsVersion {
		return nil, errors.New(upgradeSide(op.HS, "the other end"))
	}
	if len(op.Key) != ed25519.PublicKeySize || len(op.Commit) != sha256.Size {
		return nil, errors.New("hs.open: a bad key or commitment")
	}
	if err := CheckName(op.Name); err != nil {
		return nil, err
	}
	dPub := ed25519.PublicKey(op.Key)
	self := m.self()
	if dPub.Equal(self.Pub()) {
		return nil, errors.New("that is this dund")
	}
	eph, err := ephemeral()
	if err != nil {
		return nil, err
	}
	key := keyString(dPub)
	_, known := m.peerByKey(key)
	t := transcript{dName: op.Name, dKey: dPub, sName: self.Name, sKey: self.Pub(), sNonce: nonce(), sEph: eph.PublicKey().Bytes(), sSID: m.sidFor(key)}
	if err := sendMsg(c, hsOpen, hsOpenBody{HS: hsVersion, Name: self.Name, Key: self.Pub(), Nonce: t.sNonce, Eph: t.sEph, SID: t.sSID, Known: known}); err != nil {
		return nil, err
	}
	var rv hsRevealBody
	if _, err := recvMsg(c, hsWait, &rv, hsReveal); err != nil {
		return nil, err
	}
	if len(rv.Nonce) != 32 || len(rv.Eph) != 32 || len(rv.SID) != 16 ||
		subtle.ConstantTimeCompare(commitment(rv.Nonce, rv.Eph), op.Commit) != 1 {
		return nil, errors.New("hs.reveal: the nonce and key are not the ones committed to")
	}
	t.dNonce, t.dEph, t.dSID, t.path, t.seq, t.replaces = rv.Nonce, rv.Eph, rv.SID, rv.Path, rv.Seq, rv.Replaces
	var sig hsSig
	typ, err := recvMsg(c, hsWait, &sig, hsAuth, hsPair)
	if err != nil {
		return nil, err
	}
	if typ == hsPair {
		if err := m.awaitCode(c, t, host, addr, &sig); err != nil {
			return nil, err
		}
	}
	if _, ok := m.peerByKey(key); !ok {
		return nil, errors.New("this dund is not paired with yours: pair first with dun dund connect")
	}
	if !t.verify(dPub, "dialler", sig.Sig) {
		return nil, errors.New("hs.auth: the signature does not verify")
	}
	if err := sendMsg(c, hsAuth, hsSig{Sig: t.sign(self.Key, "dialled")}); err != nil {
		return nil, err
	}
	return m.finishHS(c, eph, t, false, addr, dPub)
}

// awaitCode holds a pairing open until its code is typed here (Approve),
// it expires, or the dialler goes; then reads the dialler's hs.auth into
// sig.
func (m *Manager) awaitCode(c Conn, t transcript, host, addr string, sig *hsSig) error {
	code := pairCode(t)
	m.mu.Lock()
	if !m.allowLocked(host) {
		m.mu.Unlock()
		return fmt.Errorf("too many pairing attempts from %s; wait a few minutes", host)
	}
	if len(m.pending) >= pendingMax {
		m.mu.Unlock()
		return errors.New("too many pairings wait here already")
	}
	p := &pending{code: code, name: t.dName, pub: t.dKey, host: host, addr: addr, expires: m.now().Add(CodeTTL), ok: make(chan error, 1)}
	m.pending[code] = p
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if m.pending[code] == p {
			delete(m.pending, code)
		}
		m.mu.Unlock()
	}()
	if err := sendMsg(c, hsPending, map[string]any{"expires": p.expires}); err != nil {
		return err
	}
	m.notify(fmt.Sprintf("dund %s (key %s, from %s) asks to pair: if you started it, type the code its connect shows: dun dund pair <code> (within %d minutes)",
		t.dName, Fingerprint(t.dKey), addr, int(CodeTTL/time.Minute)))
	// The dialler says nothing more until hs.paired: the read under way
	// ends early only when it goes, and otherwise is its hs.auth.
	next := make(chan error, 1)
	go func() {
		_, err := recvMsg(c, CodeTTL+hsWait, sig, hsAuth)
		next <- err
	}()
	tm := time.NewTimer(CodeTTL)
	defer tm.Stop()
	select {
	case err := <-p.ok:
		if err != nil {
			return err
		}
	case <-tm.C:
		return ErrCodeExpired
	case err := <-next:
		if err == nil {
			err = errors.New("hs.auth before the code was typed")
		}
		return fmt.Errorf("the dialler left before the code was typed: %w", err)
	case <-m.ctx.Done():
		return errors.New("dund is stopping")
	}
	if err := sendMsg(c, hsPaired, struct{}{}); err != nil {
		return err
	}
	select {
	case err := <-next:
		return err
	case <-time.After(hsWait):
		return errors.New("no hs.auth after pairing")
	}
}
