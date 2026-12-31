package pairing

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/hkdf"
)

// The reverse join's first leg (docs/relay.md "Either side shows the
// code"): the joining side D2 makes a secret S, waits on the relay's slot
// named from S and shows a link carrying S; a member D1 opens the slot
// with its signed allocate plus for, and sends one frame sealed with S.

const (
	// SecretSize is S's length.
	SecretSize = 16
	// MaxSlotFrame bounds the one sealed frame.
	MaxSlotFrame = 1 << 10
	slotIDLabel  = "dun-pair-slot-v1\n"
	slotKeyInfo  = "dun-pair-slot-key-v1\n"
	slotAADLabel = "dun-slot-v1\n"
)

// NewSecret makes S.
func NewSecret() ([]byte, error) {
	s := make([]byte, SecretSize)
	if _, err := rand.Read(s); err != nil {
		return nil, err
	}
	return s, nil
}

// SlotID names the relay's slot for S: hex(SHA-256("dun-pair-slot-v1\n" ‖ S)[:16]).
func SlotID(s []byte) string {
	h := sha256.Sum256(append([]byte(slotIDLabel), s...))
	return hex.EncodeToString(h[:16])
}

// SlotLink is the link D2 shows: the relay's scheme and host, and S in
// the fragment (base64url, no padding).
func SlotLink(relayURL string, s []byte) (string, error) {
	u, err := url.Parse(relayURL)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("not a relay URL: %q", relayURL)
	}
	return u.Scheme + "://" + u.Host + "/#pair=" + base64.RawURLEncoding.EncodeToString(s), nil
}

// ParseSlotLink is SlotLink's reverse: the relay (scheme and host) and S.
func ParseSlotLink(link string) (string, []byte, error) {
	u, err := url.Parse(link)
	if err != nil || u.Host == "" {
		return "", nil, errors.New("not a pairing link")
	}
	v, ok := strings.CutPrefix(u.Fragment, "pair=")
	if !ok {
		return "", nil, errors.New("not a pairing link")
	}
	s, err := base64.RawURLEncoding.DecodeString(v)
	if err != nil || len(s) != SecretSize {
		return "", nil, errors.New("the pairing link's code is damaged")
	}
	return u.Scheme + "://" + u.Host, s, nil
}

func slotAEAD(s []byte) (cipher.AEAD, error) {
	k := make([]byte, 32)
	if _, err := io.ReadFull(hkdf.New(sha256.New, s, nil, []byte(slotKeyInfo)), k); err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// slotAAD binds a frame to its slot and this version: "dun-slot-v1\n" ‖
// the slot id (its 32 hex digits).
func slotAAD(s []byte) []byte { return []byte(slotAADLabel + SlotID(s)) }

// SealSlot seals msg for the slot of S: a random 12-byte nonce, then
// AES-256-GCM under HKDF-SHA256(S, no salt, "dun-pair-slot-key-v1\n"),
// with slotAAD as the additional data.
func SealSlot(s, msg []byte) ([]byte, error) {
	a, err := slotAEAD(s)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, a.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := a.Seal(nonce, nonce, msg, slotAAD(s))
	if len(out) > MaxSlotFrame {
		return nil, fmt.Errorf("the sealed frame is %d bytes, over %d", len(out), MaxSlotFrame)
	}
	return out, nil
}

// OpenSlot opens a frame SealSlot made.
func OpenSlot(s, frame []byte) ([]byte, error) {
	a, err := slotAEAD(s)
	if err != nil {
		return nil, err
	}
	if len(frame) > MaxSlotFrame || len(frame) < a.NonceSize()+a.Overhead() {
		return nil, errors.New("the frame is not a sealed pairing frame")
	}
	msg, err := a.Open(nil, frame[:a.NonceSize()], frame[a.NonceSize():], slotAAD(s))
	if err != nil {
		return nil, errors.New("the frame does not open with this code")
	}
	return msg, nil
}

// SlotWaiter is D2 waiting on its slot.
type SlotWaiter struct {
	Secret  []byte
	Expires time.Time
	ws      *websocket.Conn
}

// WaitSlot makes S and waits on its slot at relayURL. It returns once the
// relay answers waiting: only then may D2 show the link.
func WaitSlot(ctx context.Context, relayURL string) (*SlotWaiter, error) {
	s, err := NewSecret()
	if err != nil {
		return nil, err
	}
	ws, err := dialPair(ctx, relayURL)
	if err != nil {
		return nil, err
	}
	if err := ws.WriteJSON(map[string]string{"t": "wait", "slot": SlotID(s)}); err != nil {
		_ = ws.Close()
		return nil, err
	}
	var m relayMsg
	if err := ws.ReadJSON(&m); err != nil || m.T != "waiting" {
		_ = ws.Close()
		if m.T == "error" {
			return nil, errors.New("relay: " + m.Error)
		}
		return nil, errors.New("relay: no slot")
	}
	return &SlotWaiter{Secret: s, Expires: time.UnixMilli(m.Expires), ws: ws}, nil
}

// Recv waits for the member and opens its one frame.
func (w *SlotWaiter) Recv() ([]byte, error) {
	if err := waitPeer(w.ws); err != nil {
		return nil, err
	}
	b, err := wsConn{w.ws}.ReadMessage()
	if err != nil {
		return nil, err
	}
	return OpenSlot(w.Secret, b)
}

// Close gives the slot up: it stays dead until its expiry.
func (w *SlotWaiter) Close() error { return w.ws.Close() }

// SendSlot is D1: it opens the slot of S at relayURL with its member key
// (nil: no proof, an open relay) and sends msg sealed with S.
func SendSlot(ctx context.Context, relayURL string, key ed25519.PrivateKey, s, msg []byte) error {
	frame, err := SealSlot(s, msg)
	if err != nil {
		return err
	}
	ws, err := dialPair(ctx, relayURL)
	if err != nil {
		return err
	}
	defer ws.Close()
	req := map[string]any{"t": "allocate", "for": SlotID(s)}
	if err := signAllocate(ws, key, req); err != nil {
		return err
	}
	if err := ws.WriteJSON(req); err != nil {
		return err
	}
	if err := waitPeer(ws); err != nil {
		return err
	}
	if err := (wsConn{ws}).WriteMessage(frame); err != nil {
		return err
	}
	_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
	return nil
}
