package webpush

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := Decode(s)
	if err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return b
}

// RFC 8291 Appendix A, character for character.
const (
	rfcPlain   = "When I grow up, I want to be a watermelon"
	rfcASPriv  = "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"
	rfcASPub   = "BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8"
	rfcUAPriv  = "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"
	rfcUAPub   = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
	rfcSalt    = "DGv6ra1nlYgDCS1FRnbzlw"
	rfcAuth    = "BTBZMqHH6r4Tts7J_aSIgg"
	rfcCEK     = "oIhVW04MRdy2XN9CiKLxTg"
	rfcNonce   = "4h_95klXJ5E_qnoN"
	rfcMessage = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	rfcECDH    = "kyrL1jIIOHEzg3sM2ZWRHDRB62YACZhhSlknJ672kSs"
)

func TestEncrypt_RFC8291Vector(t *testing.T) {
	as, err := ecdh.P256().NewPrivateKey(mustB64(t, rfcASPriv))
	if err != nil {
		t.Fatal(err)
	}
	if got := b64.EncodeToString(as.PublicKey().Bytes()); got != rfcASPub {
		t.Fatalf("as_public %s", got)
	}
	ua, err := ecdh.P256().NewPrivateKey(mustB64(t, rfcUAPriv))
	if err != nil {
		t.Fatal(err)
	}
	if got := b64.EncodeToString(ua.PublicKey().Bytes()); got != rfcUAPub {
		t.Fatalf("ua_public %s", got)
	}
	secret, _ := as.ECDH(ua.PublicKey())
	if got := b64.EncodeToString(secret); got != rfcECDH {
		t.Fatalf("ecdh_secret %s", got)
	}
	cek, nonce, err := keys(as, ua.PublicKey(), mustB64(t, rfcAuth), mustB64(t, rfcSalt))
	if err != nil {
		t.Fatal(err)
	}
	if b64.EncodeToString(cek) != rfcCEK || b64.EncodeToString(nonce) != rfcNonce {
		t.Fatalf("cek %s nonce %s", b64.EncodeToString(cek), b64.EncodeToString(nonce))
	}
	out, err := encrypt(mustB64(t, rfcUAPub), mustB64(t, rfcAuth), []byte(rfcPlain), mustB64(t, rfcSalt), as)
	if err != nil {
		t.Fatal(err)
	}
	if got := b64.EncodeToString(out); got != rfcMessage {
		t.Fatalf("the message:\n got %s\nwant %s", got, rfcMessage)
	}
	// And the receiving side's derivation, as a browser does it.
	if got, err := Decrypt(ua, mustB64(t, rfcAuth), out); err != nil || string(got) != rfcPlain {
		t.Fatalf("decrypt: %q %v", got, err)
	}
}

func TestDecode_PaddedAndNot(t *testing.T) {
	for _, s := range []string{"BTBZMqHH6r4Tts7J_aSIgg", "BTBZMqHH6r4Tts7J_aSIgg==", "BTBZMqHH6r4Tts7J/aSIgg=="} {
		if b, err := Decode(s); err != nil || len(b) != 16 {
			t.Fatalf("%q: %d %v", s, len(b), err)
		}
	}
}

func TestEncrypt_RefusesBadInput(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	if _, err := Encrypt(ua.PublicKey().Bytes(), auth, make([]byte, MaxPayload+1)); err == nil {
		t.Fatal("an oversized payload was taken")
	}
	if _, err := Encrypt(ua.PublicKey().Bytes(), auth[:8], []byte("x")); err == nil {
		t.Fatal("a short auth secret was taken")
	}
	if _, err := Encrypt([]byte("nope"), auth, []byte("x")); err == nil {
		t.Fatal("a bad key was taken")
	}
	if b, err := Encrypt(ua.PublicKey().Bytes(), auth, make([]byte, MaxPayload)); err != nil || len(b) != RecordSize {
		t.Fatalf("the largest payload: %d %v", len(b), err)
	}
}

// verifyJWT checks a VAPID token against the public key k (base64url).
func verifyJWT(t *testing.T, tok, k string) map[string]any {
	t.Helper()
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("token %q", tok)
	}
	pub := mustB64(t, k)
	pk, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pub)
	if err != nil {
		t.Fatalf("k %q: %v", k, err)
	}
	sig := mustB64(t, parts[2])
	h := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(pk, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("the JWT's signature does not verify with k")
	}
	var hdr map[string]any
	_ = json.Unmarshal(mustB64(t, parts[0]), &hdr)
	if hdr["alg"] != "ES256" || hdr["typ"] != "JWT" {
		t.Fatalf("header %v", hdr)
	}
	var c map[string]any
	_ = json.Unmarshal(mustB64(t, parts[1]), &c)
	return c
}

// pushService is an httptest push endpoint: it checks each request as a
// push service would, decrypts it with the subscription's private key and
// hands the plaintext over.
type pushService struct {
	t      *testing.T
	srv    *httptest.Server
	ua     *ecdh.PrivateKey
	auth   []byte
	status atomic.Int32 // what it answers (0: 201)
	got    chan []byte
	hdr    chan http.Header
}

func newPushService(t *testing.T) *pushService {
	p := &pushService{t: t, got: make(chan []byte, 8), hdr: make(chan http.Header, 8), auth: make([]byte, 16)}
	p.ua, _ = ecdh.P256().GenerateKey(rand.Reader)
	_, _ = rand.Read(p.auth)
	p.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		p.hdr <- r.Header.Clone()
		if st := p.status.Load(); st != 0 {
			w.WriteHeader(int(st))
			return
		}
		a := r.Header.Get("Authorization")
		tok, k, ok := strings.Cut(strings.TrimPrefix(a, "vapid t="), ", k=")
		if !strings.HasPrefix(a, "vapid t=") || !ok {
			http.Error(w, "no vapid", http.StatusUnauthorized)
			return
		}
		c := verifyJWT(t, tok, k)
		if c["aud"] != p.srv.URL || c["sub"] != "https://example.org" {
			http.Error(w, "bad claims", http.StatusForbidden)
			return
		}
		pt, err := Decrypt(p.ua, p.auth, b)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		p.got <- pt
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *pushService) sub(path string) Subscription {
	return Subscription{Endpoint: p.srv.URL + path, P256DH: p.ua.PublicKey().Bytes(), Auth: p.auth}
}

func TestSend_ThePushServiceDecryptsIt(t *testing.T) {
	ps := newPushService(t)
	k, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "push.key"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Sender{Key: k, Sub: "https://example.org", Client: ps.srv.Client(), TTL: 24 * time.Hour}
	if err := s.Send(context.Background(), ps.sub("/push/abc"), []byte(`{"n":2}`), Options{Topic: "waiting"}); err != nil {
		t.Fatal(err)
	}
	if got := <-ps.got; string(got) != `{"n":2}` {
		t.Fatalf("plaintext %q", got)
	}
	h := <-ps.hdr
	for k, v := range map[string]string{"Content-Encoding": "aes128gcm", "Ttl": "86400", "Urgency": "normal", "Topic": "waiting", "Content-Type": "application/octet-stream"} {
		if h.Get(k) != v {
			t.Fatalf("%s: %q", k, h.Get(k))
		}
	}
}

func TestSend_GoneAndErrors(t *testing.T) {
	ps := newPushService(t)
	k, _ := LoadOrCreateKey(filepath.Join(t.TempDir(), "push.key"))
	s := &Sender{Key: k, Sub: "https://example.org", Client: ps.srv.Client(), TTL: time.Hour}
	for _, st := range []int{http.StatusGone, http.StatusNotFound} {
		ps.status.Store(int32(st))
		if err := s.Send(context.Background(), ps.sub("/x"), []byte("x"), Options{}); !errors.Is(err, ErrGone) {
			t.Fatalf("%d: %v", st, err)
		}
		<-ps.hdr
	}
	ps.status.Store(http.StatusTooManyRequests)
	if err := s.Send(context.Background(), ps.sub("/x"), []byte("x"), Options{}); err == nil || errors.Is(err, ErrGone) {
		t.Fatalf("429: %v", err)
	}
	<-ps.hdr
	if err := s.Send(context.Background(), Subscription{Endpoint: "http://plain.example/x", P256DH: ps.ua.PublicKey().Bytes(), Auth: ps.auth}, []byte("x"), Options{}); err == nil {
		t.Fatal("a plain-http endpoint was sent to")
	}
}

func TestLoadOrCreateKey_KeptAt0600(t *testing.T) {
	p := filepath.Join(t.TempDir(), "home", "push.key")
	a, err := LoadOrCreateKey(p)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", fi.Mode(), err)
	}
	b, err := LoadOrCreateKey(p)
	if err != nil || !bytes.Equal(a.Public(), b.Public()) || len(a.Public()) != 65 {
		t.Fatalf("reloaded: %v", err)
	}
	if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateKey(p); err == nil {
		t.Fatal("a broken key file was taken")
	}
}
