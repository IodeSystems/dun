package pairing

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/relay"
	"github.com/iodesystems/dun/internal/tunnel"
)

// wsConn is a MsgConn over the relay's /relay/pair WebSocket.
type wsConn struct{ ws *websocket.Conn }

var _ tunnel.Conn = (*wsConn)(nil)

func (c wsConn) ReadMessage() ([]byte, error) {
	for {
		typ, b, err := c.ws.ReadMessage()
		if err != nil {
			return nil, err
		}
		if typ == websocket.BinaryMessage {
			return b, nil
		}
		var m relayMsg
		if json.Unmarshal(b, &m) == nil && m.T == "error" {
			return nil, errors.New("relay: " + m.Error)
		}
	}
}

func (c wsConn) WriteMessage(b []byte) error {
	_ = c.ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return c.ws.WriteMessage(websocket.BinaryMessage, b)
}

func (c wsConn) Close() error { return c.ws.Close() }

type relayMsg struct {
	T       string `json:"t"`
	N       int    `json:"n"`
	Error   string `json:"error"`
	Expires int64  `json:"expires"`
}

func dialPair(ctx context.Context, relayURL string) (*websocket.Conn, error) {
	u, err := relay.WSURL(relayURL, "/relay/pair")
	if err != nil {
		return nil, err
	}
	d := websocket.Dialer{HandshakeTimeout: 15 * time.Second, Proxy: http.ProxyFromEnvironment}
	ws, _, err := d.DialContext(ctx, u, nil)
	if err != nil {
		return nil, fmt.Errorf("relay %s: %w", relayURL, err)
	}
	ws.SetReadLimit(maxMessage + 1024)
	return ws, nil
}

// waitPeer reads the relay's control messages until the peer arrives.
func waitPeer(ws *websocket.Conn) error {
	for {
		var m relayMsg
		if err := ws.ReadJSON(&m); err != nil {
			return err
		}
		switch m.T {
		case "peer":
			return nil
		case "error":
			return errors.New("relay: " + m.Error)
		case "expired":
			return errors.New("the code expired before anyone used it")
		}
	}
}

// Claim connects to relayURL as the side that typed code and runs CPace.
func Claim(ctx context.Context, relayURL string, code Code) (*Channel, error) {
	ws, err := dialPair(ctx, relayURL)
	if err != nil {
		return nil, err
	}
	if err := ws.WriteJSON(map[string]any{"t": "claim", "n": code.Nameplate}); err != nil {
		_ = ws.Close()
		return nil, err
	}
	if err := waitPeer(ws); err != nil {
		_ = ws.Close()
		return nil, err
	}
	ch, err := ClaimerExchange(wsConn{ws}, code)
	if err != nil {
		_ = ws.Close()
		return nil, err
	}
	return ch, nil
}

// Issuer is a code waiting for its other side (the Go issuer: tests; the
// desk issues codes in the app).
type Issuer struct {
	Code Code
	ws   *websocket.Conn
}

// Allocate asks relayURL for a nameplate and makes the code.
func Allocate(ctx context.Context, relayURL string) (*Issuer, error) {
	return AllocateAs(ctx, relayURL, nil)
}

// AllocateAs is Allocate as a member whose Ed25519 key is key: an
// invite-only relay opens codes only for members of admitted systems. A
// nil key sends no proof (an open relay).
func AllocateAs(ctx context.Context, relayURL string, key ed25519.PrivateKey) (*Issuer, error) {
	ws, err := dialPair(ctx, relayURL)
	if err != nil {
		return nil, err
	}
	req := map[string]any{"t": "allocate"}
	if err := signAllocate(ws, key, req); err != nil {
		_ = ws.Close()
		return nil, err
	}
	if err := ws.WriteJSON(req); err != nil {
		_ = ws.Close()
		return nil, err
	}
	var m relayMsg
	if err := ws.ReadJSON(&m); err != nil || m.T != "nameplate" {
		_ = ws.Close()
		if m.T == "error" {
			return nil, errors.New("relay: " + m.Error)
		}
		return nil, errors.New("relay: no nameplate")
	}
	words, err := NewWords()
	if err != nil {
		_ = ws.Close()
		return nil, err
	}
	return &Issuer{Code: Code{Nameplate: m.N, Words: words}, ws: ws}, nil
}

// signAllocate asks for the relay's nonce and puts key's signature over it
// in req (nil key: nothing, an open relay).
func signAllocate(ws *websocket.Conn, key ed25519.PrivateKey, req map[string]any) error {
	if key == nil {
		return nil
	}
	if err := ws.WriteJSON(map[string]string{"t": "challenge"}); err != nil {
		return err
	}
	var c struct {
		T     string `json:"t"`
		Nonce []byte `json:"nonce"`
	}
	if err := ws.ReadJSON(&c); err != nil || c.T != "challenge" || len(c.Nonce) != 32 {
		return errors.New("relay: no challenge")
	}
	pub := key.Public().(ed25519.PublicKey)
	req["auth"] = map[string][]byte{"key": pub, "sig": ed25519.Sign(key, relay.PairAuthBytes(c.Nonce, pub))}
	return nil
}

// Wait waits for the other side and runs CPace.
func (is *Issuer) Wait() (*Channel, error) {
	if err := waitPeer(is.ws); err != nil {
		_ = is.ws.Close()
		return nil, err
	}
	ch, err := IssuerExchange(wsConn{is.ws}, is.Code)
	if err != nil {
		_ = is.ws.Close()
		return nil, err
	}
	return ch, nil
}

// Close gives the code up.
func (is *Issuer) Close() error { return is.ws.Close() }

// The pairing's messages, in order: the claimer's Hello, the issuer's Join
// (or Refuse), the claimer's Done.

// Hello introduces the side that typed the code.
type Hello struct {
	T    string `json:"t"` // "hello"
	Kind string `json:"kind"`
	Name string `json:"name"`
	Sign []byte `json:"sign"` // Ed25519 public key
	DH   []byte `json:"dh"`   // X25519 public key
	// Number: this side shows the join number (docs/relay.md "Either side
	// shows the code"), so the issuer answers with its key (Join's "number")
	// and asks the person to type it before the approval.
	Number bool `json:"number,omitempty"`
}

// Join takes the claimer in: the list ending with the entry adding it, or
// the membership log with an entry adding it (Log, which a host prefers);
// to a host, also the TOTP secret and a code to check it with. Before it,
// to a hello with Number, the issuer sends T "number" with its Ed25519 key
// in Sign.
type Join struct {
	T          string          `json:"t"` // "join"; "refuse" with Error; "number" with Sign
	Sign       []byte          `json:"sign,omitempty"`
	Entries    []acpsys.Entry  `json:"entries,omitempty"`
	Log        *acpsys.LogCopy `json:"log,omitempty"`
	TOTPSecret []byte          `json:"totp_secret,omitempty"`
	TOTP       string          `json:"totp,omitempty"`
	Relay      string          `json:"relay,omitempty"`
	Error      string          `json:"error,omitempty"`
}

// Done is the claimer's answer: the list (or the log) it now holds, or
// why not.
type Done struct {
	T       string          `json:"t"` // "done" or "error"
	Entries []acpsys.Entry  `json:"entries,omitempty"`
	Log     *acpsys.LogCopy `json:"log,omitempty"`
	Error   string          `json:"error,omitempty"`
}

// PairHost is `dun-acp pair`: the host claims code at relayURL, says who it
// is, and joins the system the issuing device sends (checking its TOTP
// code). It returns the system's name. numbered non-nil sets the hello's
// number: it is told the join number once the issuer sends its key, as
// the desk's joinAsDevice shows it.
func PairHost(ctx context.Context, relayURL string, code Code, name string, h *acpsys.Host, numbered func(string)) (string, error) {
	ch, err := Claim(ctx, relayURL, code)
	if err != nil {
		return "", err
	}
	defer ch.Close()
	// The person has a few minutes to confirm in the app; then, or when
	// ctx ends, the pairing is over.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	go func() {
		<-ctx.Done()
		_ = ch.Close()
	}()
	if err := ch.Send(Hello{T: "hello", Kind: acpsys.KindHost, Name: name, Sign: h.Keys.SignPub(), DH: h.Keys.DHPub(), Number: numbered != nil}); err != nil {
		return "", err
	}
	var j Join
	for {
		j = Join{}
		if err := ch.Recv(&j); err != nil {
			return "", err
		}
		if j.T != "number" {
			break
		}
		// As the desk's joinAsDevice: a key to a hello that asked shows the
		// number; any other is passed over.
		if numbered != nil && len(j.Sign) == ed25519.PublicKeySize {
			numbered(ch.Number(j.Sign, h.Keys.SignPub()))
		}
	}
	if j.T != "join" {
		if j.Error == "" {
			j.Error = "the app refused this host"
		}
		return "", errors.New(j.Error)
	}
	var entries []acpsys.Entry
	if j.Log != nil {
		_, err = h.JoinLog(*j.Log, j.TOTPSecret, j.TOTP, relayURL)
	} else {
		entries, err = h.Join(j.Entries, j.TOTPSecret, j.TOTP, relayURL)
	}
	clear(j.TOTPSecret)
	if err != nil {
		_ = ch.Send(Done{T: "error", Error: err.Error()})
		return "", err
	}
	if err := ch.Send(Done{T: "done", Entries: entries, Log: h.LogCopy()}); err != nil {
		return "", err
	}
	return h.State().Name, nil
}
