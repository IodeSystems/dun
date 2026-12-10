package dundpeer

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// The handshake from the dialling side (wire.go has its order).

// Code is a pairing as the dialler shows it: the code to type on the other
// dund, and that dund's name and key, to check against its `dun dund status`.
type Code struct {
	Code        string
	Name        string
	Fingerprint string
	Expires     time.Time
}

// Connect dials addr (host:port of the other dund's web listener) and links
// to it, pairing first when the two are not paired: onCode is then called
// with the code, and Connect waits until it is typed there or expires. The
// peer is redialled from here from now on.
func (m *Manager) Connect(ctx context.Context, addr string, onCode func(Code)) (Peer, error) {
	l, err := m.dial(ctx, addr, true, nil, onCode)
	if err != nil {
		return Peer{}, err
	}
	return l.Peer(), nil
}

// peerURL is ws://addr/peer; addr may be host:port or a URL.
func peerURL(addr string) (string, error) {
	in := addr
	if !strings.Contains(addr, "://") {
		addr = "ws://" + addr
	}
	u, err := url.Parse(addr)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%q: want host:port", in)
	}
	switch u.Scheme {
	case "http", "ws":
		u.Scheme = "ws"
	case "https", "wss":
		u.Scheme = "wss"
	default:
		return "", fmt.Errorf("%q: want host:port, or an http(s) or ws(s) URL", in)
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/peer"
	return u.String(), nil
}

// dial runs the handshake from this side. want, when set, is the key the
// other side must have (a redial). pair: pairing is allowed (connect).
func (m *Manager) dial(ctx context.Context, addr string, pair bool, want ed25519.PublicKey, onCode func(Code)) (*Link, error) {
	u, err := peerURL(addr)
	if err != nil {
		return nil, err
	}
	dctx, cancel := context.WithTimeout(ctx, hsWait)
	c, resp, err := websocket.DefaultDialer.DialContext(dctx, u, nil)
	cancel()
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", u, err)
	}
	if !m.track(c) {
		c.Close()
		return nil, errors.New("dund is stopping")
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	l, err := m.dialHS(c, addr, pair, want, onCode)
	stop()
	m.untrack(c)
	if err != nil {
		var re *RemoteError
		if !errors.As(err, &re) {
			hsFail(c, err)
		}
		c.Close()
		return nil, err
	}
	if !m.linkUp(l) {
		c.Close()
		return nil, errors.New("unpaired while connecting")
	}
	return l, nil
}

func (m *Manager) dialHS(c *websocket.Conn, addr string, pair bool, want ed25519.PublicKey, onCode func(Code)) (*Link, error) {
	m.mu.Lock()
	self := m.id
	m.mu.Unlock()
	t := transcript{dName: self.Name, dKey: self.Pub(), dNonce: nonce()}
	commit := sha256.Sum256(t.dNonce)
	if err := send(c, hsOpen, hsOpenBody{Name: self.Name, Key: self.Pub(), Commit: commit[:]}); err != nil {
		return nil, err
	}
	var op hsOpenBody
	if _, err := recv(c, hsWait, &op, hsOpen); err != nil {
		return nil, err
	}
	if len(op.Key) != ed25519.PublicKeySize || len(op.Nonce) != 32 {
		return nil, errors.New("hs.open: a bad key or nonce")
	}
	if err := CheckName(op.Name); err != nil {
		return nil, err
	}
	sPub := ed25519.PublicKey(op.Key)
	if want != nil && !sPub.Equal(want) {
		return nil, fmt.Errorf("the dund at %s has key %s, not the one paired", addr, Fingerprint(sPub))
	}
	t.sName, t.sKey, t.sNonce = op.Name, sPub, op.Nonce
	if err := send(c, hsReveal, hsNonce{Nonce: t.dNonce}); err != nil {
		return nil, err
	}
	_, mine := m.peerByKey(keyString(sPub))
	switch {
	case mine && op.Known:
	case !pair && !mine:
		return nil, fmt.Errorf("%s is not paired here", op.Name)
	case !pair:
		return nil, fmt.Errorf("%s does not know this dund (unpaired there?): pair again with dun dund connect %s", op.Name, addr)
	default:
		if err := m.pairFrom(c, t, addr, onCode); err != nil {
			return nil, err
		}
	}
	if err := send(c, hsAuth, hsSig{Sig: t.sign(self.Key, "dialler")}); err != nil {
		return nil, err
	}
	var sig hsSig
	if _, err := recv(c, hsWait, &sig, hsAuth); err != nil {
		return nil, err
	}
	if !t.verify(sPub, "dialled", sig.Sig) {
		return nil, errors.New("hs.auth: the other dund's signature does not verify")
	}
	return newLink(m, c, sPub, true, addr), nil
}

// pairFrom asks to pair, shows the code, and records the peer once the
// other side says its code was typed. Until the code is typed there, the
// other dund's name and key are only what it says: the person checks the
// fingerprint against `dun dund status` on it.
func (m *Manager) pairFrom(c *websocket.Conn, t transcript, addr string, onCode func(Code)) error {
	if err := send(c, hsPair, struct{}{}); err != nil {
		return err
	}
	var pd struct {
		Expires time.Time `json:"expires"`
	}
	if _, err := recv(c, hsWait, &pd, hsPending); err != nil {
		return err
	}
	if onCode != nil {
		onCode(Code{Code: ShowCode(pairCode(t)), Name: t.sName, Fingerprint: Fingerprint(t.sKey), Expires: pd.Expires})
	}
	if _, err := recv(c, CodeTTL+hsWait, nil, hsPaired); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	m.peers, _ = record(m.peers, m.id.Name, Peer{Name: t.sName, Key: keyString(t.sKey), Paired: now, Dial: true, Addr: addr, LastSeen: now})
	m.saveLocked()
	return nil
}
