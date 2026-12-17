// Package webpush sends Web Push messages: the payload encrypted as RFC
// 8291 says (aes128gcm, RFC 8188, one record), the request signed with a
// VAPID JWT (RFC 8292) by a P-256 key the sender made itself. No account
// or registration with any push service is needed: a browser's
// subscription names its push service's endpoint and was made with the
// sender's public key, and that is the whole contract (docs/dun-acp.md
// "Notifications"; docs/decisions.md "Desk notifications").
//
// Implemented here, not with github.com/SherClockHolmes/webpush-go: the
// standard library has every primitive (crypto/ecdh, crypto/ecdsa,
// crypto/hkdf, AES-GCM), the whole is ~200 lines tested against RFC
// 8291's Appendix A, and the library's last release (v1.4.0) is from
// early 2025 and brings golang-jwt as a direct dependency.
package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// RecordSize is the one record's size the header announces (RFC 8188).
// Push services take at most 4096 octets of body.
const RecordSize = 4096

// MaxPayload is the largest plaintext Encrypt takes: one record, less the
// header (86), the delimiter (1) and the tag (16), within 4096.
const MaxPayload = RecordSize - 86 - 1 - 16

var b64 = base64.RawURLEncoding

// Decode reads a base64url value with or without padding, as browsers'
// PushSubscription.toJSON() and older encoders give them.
func Decode(s string) ([]byte, error) {
	s = strings.TrimRight(s, "=")
	if b, err := b64.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}

// Encrypt is RFC 8291's message: the payload for the user agent whose
// public key is uaPub (65 octets, uncompressed P-256) and whose
// authentication secret is auth (16 octets), as an aes128gcm body.
func Encrypt(uaPub, auth, plaintext []byte) ([]byte, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return encrypt(uaPub, auth, plaintext, salt, as)
}

// encrypt is Encrypt with the salt and the sender's ephemeral key given
// (RFC 8291 section 3.4 and Appendix A).
func encrypt(uaPub, auth, plaintext, salt []byte, as *ecdh.PrivateKey) ([]byte, error) {
	if len(plaintext) > MaxPayload {
		return nil, fmt.Errorf("webpush: a payload of %d octets is over %d", len(plaintext), MaxPayload)
	}
	if len(auth) != 16 {
		return nil, errors.New("webpush: the authentication secret is not 16 octets")
	}
	ua, err := ecdh.P256().NewPublicKey(uaPub)
	if err != nil {
		return nil, fmt.Errorf("webpush: the subscription's key: %w", err)
	}
	cek, nonce, err := keys(as, ua, auth, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	asPub := as.PublicKey().Bytes()
	hdr := make([]byte, 0, 21+len(asPub))
	hdr = append(hdr, salt...)
	hdr = binary.BigEndian.AppendUint32(hdr, RecordSize)
	hdr = append(hdr, byte(len(asPub)))
	hdr = append(hdr, asPub...)
	padded := append(append([]byte{}, plaintext...), 2) // the last (only) record's delimiter
	return gcm.Seal(hdr, nonce, padded, nil), nil
}

// keys is RFC 8291's key derivation: the content encryption key and the
// nonce. The ECDH is between the sender's key priv and the other side's
// pub; the key_info names the user agent's key first, whichever side
// computes it.
func keys(priv *ecdh.PrivateKey, pub *ecdh.PublicKey, auth, salt []byte) (cek, nonce []byte, err error) {
	secret, err := priv.ECDH(pub)
	if err != nil {
		return nil, nil, err
	}
	uaPub, asPub := pub.Bytes(), priv.PublicKey().Bytes()
	return derive(secret, auth, salt, uaPub, asPub)
}

func derive(secret, auth, salt, uaPub, asPub []byte) (cek, nonce []byte, err error) {
	prkKey, err := hkdf.Extract(sha256.New, secret, auth)
	if err != nil {
		return nil, nil, err
	}
	info := append(append([]byte("WebPush: info\x00"), uaPub...), asPub...)
	ikm, err := hkdf.Expand(sha256.New, prkKey, string(info), 32)
	if err != nil {
		return nil, nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, nil, err
	}
	if cek, err = hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16); err != nil {
		return nil, nil, err
	}
	nonce, err = hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	return cek, nonce, err
}

// Decrypt is the user agent's side of RFC 8291: what a browser does with
// a push's body (one record), with the subscription's private key and
// authentication secret. The gateway only sends; tests receive with it.
func Decrypt(ua *ecdh.PrivateKey, auth, body []byte) ([]byte, error) {
	if len(body) < 21 {
		return nil, errors.New("short")
	}
	salt, rs, idlen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if len(body) < 21+idlen || rs < 18 {
		return nil, errors.New("bad header")
	}
	asPub, ct := body[21:21+idlen], body[21+idlen:]
	if len(ct) > int(rs) {
		return nil, errors.New("more than one record")
	}
	as, err := ecdh.P256().NewPublicKey(asPub)
	if err != nil {
		return nil, err
	}
	secret, err := ua.ECDH(as)
	if err != nil {
		return nil, err
	}
	cek, nonce, err := derive(secret, auth, salt, ua.PublicKey().Bytes(), asPub)
	if err != nil {
		return nil, err
	}
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	p, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return nil, err
	}
	p = bytes.TrimRight(p, "\x00")
	if len(p) == 0 || p[len(p)-1] != 2 {
		return nil, errors.New("no last-record delimiter")
	}
	return p[:len(p)-1], nil
}

// ---- the VAPID key

// Key is the sender's VAPID key pair (P-256).
type Key struct{ priv *ecdsa.PrivateKey }

// keyFile is the key's file: the private scalar.
type keyFile struct {
	P256 []byte `json:"p256"`
}

// LoadOrCreateKey reads the key at path, making it (mode 0600, its folder
// 0700) the first time, as acpsys does host.key.
func LoadOrCreateKey(path string) (*Key, error) {
	if b, err := os.ReadFile(path); err == nil {
		var kf keyFile
		if err := json.Unmarshal(b, &kf); err != nil || len(kf.P256) != 32 {
			return nil, fmt.Errorf("%s: not a VAPID key file", path)
		}
		priv, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), kf.P256)
		clear(kf.P256)
		clear(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return &Key{priv}, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	raw, err := priv.Bytes()
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(keyFile{P256: raw})
	defer clear(b)
	clear(raw)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return nil, err
	}
	return &Key{priv}, nil
}

// Public is the key's public half, uncompressed (65 octets): a browser's
// applicationServerKey.
func (k *Key) Public() []byte {
	b, _ := k.priv.PublicKey.Bytes()
	return b
}

// PublicString is Public in base64url, as the desk passes it to
// pushManager.subscribe and the Authorization header's k= carries it.
func (k *Key) PublicString() string { return b64.EncodeToString(k.Public()) }

// JWT is RFC 8292's token for endpoint's push service: aud its origin,
// exp at most 24 hours ahead (12 here), sub the sender's contact.
func (k *Key) JWT(endpoint, sub string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("webpush: endpoint %q is not a URL", endpoint)
	}
	hdr, _ := json.Marshal(map[string]string{"typ": "JWT", "alg": "ES256"})
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": sub})
	in := b64.EncodeToString(hdr) + "." + b64.EncodeToString(claims)
	h := sha256.Sum256([]byte(in))
	r, s, err := ecdsa.Sign(rand.Reader, k.priv, h[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64) // JWS ES256: r and s, 32 octets each
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return in + "." + b64.EncodeToString(sig), nil
}

// ---- sending

// Subscription is a browser's PushSubscription: its endpoint and keys.
type Subscription struct {
	Endpoint string
	P256DH   []byte // 65 octets
	Auth     []byte // 16 octets
}

// ErrGone is a push service's 404 or 410: the subscription is no more,
// and the sender drops it (RFC 8030 section 7.3).
var ErrGone = errors.New("webpush: the subscription is gone")

// Sender sends pushes signed with Key.
type Sender struct {
	Key *Key
	// Sub is the JWT's contact: a mailto: or an https: URL.
	Sub string
	// Client sends the requests; nil: one with a 10 s timeout.
	Client *http.Client
	// TTL is how long a push service keeps an undelivered message.
	TTL time.Duration
	// Now is the clock (nil: time.Now).
	Now func() time.Time
}

// Options are one message's headers: Urgency (RFC 8030 5.3; "" normal)
// and Topic (5.4: a newer message of the same topic replaces an
// undelivered older one; at most 32 base64url characters).
type Options struct {
	Urgency string
	Topic   string
}

// Send encrypts payload for sub and posts it to sub's endpoint. A 404 or
// 410 is ErrGone; any other answer but 2xx an error with its status.
func (s *Sender) Send(ctx context.Context, sub Subscription, payload []byte, o Options) error {
	u, err := url.Parse(sub.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("webpush: endpoint %q is not an https URL", sub.Endpoint)
	}
	body, err := Encrypt(sub.P256DH, sub.Auth, payload)
	if err != nil {
		return err
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	tok, err := s.Key.JWT(sub.Endpoint, s.Sub, now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(s.TTL/time.Second)))
	urg := o.Urgency
	if urg == "" {
		urg = "normal"
	}
	req.Header.Set("Urgency", urg)
	if o.Topic != "" {
		req.Header.Set("Topic", o.Topic)
	}
	req.Header.Set("Authorization", "vapid t="+tok+", k="+s.Key.PublicString())
	c := s.Client
	if c == nil {
		c = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return ErrGone
	case resp.StatusCode/100 != 2:
		return fmt.Errorf("webpush: the push service answered %d: %s", resp.StatusCode, bytes.TrimSpace(msg))
	}
	return nil
}
