// Package pairing joins a new host or device to a system by a short code,
// wormhole style (docs/relay.md "Pairing"): a code like
// 7-guitar-orbit-velvet is a nameplate (which pending pairing, for the
// relay to match the two sides) and three words from a 256-word list. The
// two sides run CPace over ristretto255 (filippo.io/cpace) keyed by the
// code, through the relay, and talk under the key it gives: AES-256-GCM,
// one key each way (HKDF-SHA256 from CPace's key), counter nonces. A wrong
// code gives the two sides different keys, so the first message does not
// decrypt; the relay has already spent the nameplate, so the code is dead
// and the issuing side says so. One guess per code, 1 in 2^24.
//
// The desk's half is desk/src/relay/cpace.ts and pair.ts.
package pairing

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"strconv"
	"strings"
	"sync"

	"filippo.io/cpace"
	"golang.org/x/crypto/hkdf"

	"github.com/iodesystems/dun/internal/tunnel"
)

// Code is a pairing code.
type Code struct {
	Nameplate int
	Words     [3]string
}

func (c Code) String() string {
	return strconv.Itoa(c.Nameplate) + "-" + strings.Join(c.Words[:], "-")
}

var wordIndex = func() map[string]int {
	m := make(map[string]int, len(codeWords))
	for i, w := range codeWords {
		m[w] = i
	}
	return m
}()

// NewWords picks a code's three words.
func NewWords() ([3]string, error) {
	var w [3]string
	for i := range w {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(codeWords))))
		if err != nil {
			return w, err
		}
		w[i] = codeWords[n.Int64()]
	}
	return w, nil
}

// ErrBadCode is a code that is not a number and three list words.
var ErrBadCode = errors.New("a code is a number and three words, e.g. 7-guitar-orbit-velvet")

// ParseCode reads a typed code (case and spaces forgiven).
func ParseCode(s string) (Code, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Join(strings.Fields(s), "-")
	parts := strings.Split(s, "-")
	if len(parts) != 4 {
		return Code{}, ErrBadCode
	}
	n, err := strconv.Atoi(parts[0])
	if err != nil || n < 1 || n > 1<<20 {
		return Code{}, ErrBadCode
	}
	c := Code{Nameplate: n}
	for i, w := range parts[1:] {
		if _, ok := wordIndex[w]; !ok {
			return Code{}, fmt.Errorf("%w (%q is not one of the words)", ErrBadCode, w)
		}
		c.Words[i] = w
	}
	return c, nil
}

// CPace's parties: A (Start) is the side that shows the code (the issuer),
// B (Exchange) the side that types it (the claimer).
const (
	IDIssuer  = "dun-pair-issuer"
	IDClaimer = "dun-pair-claimer"
	label     = "dun-pair-v1"
)

// ContextInfo binds CPace to this protocol and the nameplate.
func ContextInfo(nameplate int) *cpace.ContextInfo {
	return cpace.NewContextInfo(IDIssuer, IDClaimer, []byte(label+" nameplate "+strconv.Itoa(nameplate)))
}

// MsgConn carries the pairing's binary messages (the relay's /relay/pair):
// the same message connection the tunnel runs over.
type MsgConn = tunnel.Conn

// Channel is the pairing's encrypted channel.
type Channel struct {
	c      MsgConn
	issuer bool
	// numberKey is CPace's key, for the join number only (Number);
	// nameplate the pairing's N.
	numberKey []byte
	nameplate int

	wmu  sync.Mutex
	send cipher.AEAD
	sn   uint64
	rmu  sync.Mutex
	recv cipher.AEAD
	rn   uint64
}

// keys derives the two directions' keys from CPace's key.
func keys(key []byte) (toClaimer, toIssuer cipher.AEAD, err error) {
	mk := func(info string) (cipher.AEAD, error) {
		k := make([]byte, 32)
		defer clear(k)
		if _, err := io.ReadFull(hkdf.Expand(sha256.New, key, []byte(info)), k); err != nil {
			return nil, err
		}
		b, err := aes.NewCipher(k)
		if err != nil {
			return nil, err
		}
		return cipher.NewGCM(b)
	}
	if toClaimer, err = mk(label + " issuer to claimer"); err != nil {
		return nil, nil, err
	}
	toIssuer, err = mk(label + " claimer to issuer")
	return toClaimer, toIssuer, err
}

func newChannel(c MsgConn, key []byte, issuer bool, nameplate int) (*Channel, error) {
	toC, toI, err := keys(key)
	nk := append([]byte(nil), key...)
	clear(key)
	if err != nil {
		clear(nk)
		return nil, err
	}
	ch := &Channel{c: c, issuer: issuer, numberKey: nk, nameplate: nameplate}
	if issuer {
		ch.send, ch.recv = toC, toI
	} else {
		ch.send, ch.recv = toI, toC
	}
	return ch, nil
}

func nonce(n uint64) []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint64(b[4:], n)
	return b
}

// maxMessage bounds one pairing message (a system's list rides in one).
const maxMessage = 60 << 10

// Send sends v as JSON, encrypted.
func (ch *Channel) Send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > maxMessage {
		return errors.New("pairing: message too large")
	}
	ch.wmu.Lock()
	defer ch.wmu.Unlock()
	ct := ch.send.Seal(nil, nonce(ch.sn), b, []byte(label))
	ch.sn++
	return ch.c.WriteMessage(ct)
}

// ErrWrongCode is the other side holding another code (or someone
// guessing): the first message does not decrypt.
var ErrWrongCode = errors.New("pairing: the other side has a different code (someone tried a wrong code); this code is now spent")

// Recv receives one message into v.
func (ch *Channel) Recv(v any) error {
	ch.rmu.Lock()
	defer ch.rmu.Unlock()
	ct, err := ch.c.ReadMessage()
	if err != nil {
		return err
	}
	p, err := ch.recv.Open(nil, nonce(ch.rn), ct, []byte(label))
	if err != nil {
		if ch.rn == 0 {
			return ErrWrongCode
		}
		return errors.New("pairing: a message does not decrypt")
	}
	ch.rn++
	return json.Unmarshal(p, v)
}

// Close closes the connection. The number key stays until the channel is
// dropped: Number may run after a close, the reads and the close racing.
func (ch *Channel) Close() error { return ch.c.Close() }

// Number is this pairing's 2-digit join number (JoinNumber): d1 the
// issuer's Ed25519 key, d2 the claimer's.
func (ch *Channel) Number(d1, d2 []byte) string {
	return JoinNumber(ch.numberKey, d1, d2, ch.nameplate)
}

// numberInfo labels the join number's HKDF.
const numberInfo = "dun-join-number-v1\n"

// JoinNumber is the join number (docs/relay.md "Either side shows the
// code", the forward diff): HKDF-SHA256(the CPace key, no salt, info
// "dun-join-number-v1\n" ‖ D1's Ed25519 key ‖ D2's ‖ N in decimal digits),
// its first 4 bytes big-endian, mod 100, two digits. The desk's is
// desk/src/relay/pair.ts joinNumber.
func JoinNumber(key, d1, d2 []byte, nameplate int) string {
	info := append(append(append([]byte(numberInfo), d1...), d2...), strconv.Itoa(nameplate)...)
	out := make([]byte, 4)
	if _, err := io.ReadFull(hkdf.New(sha256.New, key, nil, info), out); err != nil {
		panic(err) // 4 bytes: HKDF-SHA256 gives up to 8160
	}
	return fmt.Sprintf("%02d", binary.BigEndian.Uint32(out)%100)
}

// IssuerExchange runs the issuer's side of CPace on c (its peer has
// arrived) and returns the channel.
func IssuerExchange(c MsgConn, code Code) (*Channel, error) {
	msgA, st, err := cpace.Start(code.String(), ContextInfo(code.Nameplate))
	if err != nil {
		return nil, err
	}
	if err := c.WriteMessage(msgA); err != nil {
		return nil, err
	}
	msgB, err := c.ReadMessage()
	if err != nil {
		return nil, err
	}
	key, err := st.Finish(msgB)
	if err != nil {
		return nil, err
	}
	return newChannel(c, key, true, code.Nameplate)
}

// ClaimerExchange runs the claimer's side of CPace on c.
func ClaimerExchange(c MsgConn, code Code) (*Channel, error) {
	msgA, err := c.ReadMessage()
	if err != nil {
		return nil, err
	}
	msgB, key, err := cpace.Exchange(code.String(), ContextInfo(code.Nameplate), msgA)
	if err != nil {
		return nil, err
	}
	if err := c.WriteMessage(msgB); err != nil {
		return nil, err
	}
	return newChannel(c, key, false, code.Nameplate)
}
