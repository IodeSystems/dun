package webauthn_test

import (
	"errors"
	"testing"

	"github.com/iodesystems/dun/internal/webauthn"
	"github.com/iodesystems/dun/internal/webauthn/webauthntest"
)

const (
	rp     = "0123456789abcdef0123456789abcdef.localhost"
	origin = "http://" + rp + ":7477"
)

func check(o string) (string, error) {
	if o != origin {
		return "", errors.New("another origin")
	}
	return rp, nil
}

func TestRegisterAndAssert(t *testing.T) {
	a := webauthntest.New(rp)
	a.Count = 5
	ch := []byte("a challenge of the host's, 32 b.")
	c, err := webauthn.VerifyRegistration(a.Create(ch, origin), ch, check)
	if err != nil {
		t.Fatal(err)
	}
	back, err := webauthn.ParseCredential(c.Encode())
	if err != nil || back.RP != rp || back.Alg != webauthn.AlgES256 {
		t.Fatalf("round trip: %+v %v", back, err)
	}
	ch2 := []byte("another challenge")
	n, err := webauthn.VerifyAssertion(back, a.Get(ch2, origin), ch2, check, 5)
	if err != nil || n != 6 {
		t.Fatalf("assert: %d %v", n, err)
	}
	// The same assertion again: its counter does not grow.
	a.Count = 5
	if _, err := webauthn.VerifyAssertion(back, a.Get(ch2, origin), ch2, check, 6); !errors.Is(err, webauthn.ErrCounter) {
		t.Fatalf("a replayed counter: %v", err)
	}
	// Another challenge than the host's.
	if _, err := webauthn.VerifyAssertion(back, a.Get([]byte("x"), origin), ch2, check, 0); !errors.Is(err, webauthn.ErrChallenge) {
		t.Fatalf("a wrong challenge: %v", err)
	}
	// Another origin.
	if _, err := webauthn.VerifyAssertion(back, a.Get(ch2, "http://evil.localhost"), ch2, check, 0); err == nil {
		t.Fatal("another origin passed")
	}
	// A signature by another key.
	b := webauthntest.New(rp)
	b.ID = a.ID
	if _, err := webauthn.VerifyAssertion(back, b.Get(ch2, origin), ch2, check, 0); !errors.Is(err, webauthn.ErrSignature) {
		t.Fatalf("another key: %v", err)
	}
	// No user verification.
	a.Flags = webauthn.FlagUP
	if _, err := webauthn.VerifyAssertion(back, a.Get(ch2, origin), ch2, check, 0); !errors.Is(err, webauthn.ErrFlags) {
		t.Fatalf("no UV: %v", err)
	}
	// A credential for another relying party.
	other := webauthntest.New("elsewhere.localhost")
	if _, err := webauthn.VerifyRegistration(other.Create(ch, origin), ch, check); !errors.Is(err, webauthn.ErrRP) {
		t.Fatalf("another rp: %v", err)
	}
}

func TestMalformed(t *testing.T) {
	ch := []byte("c")
	for _, att := range [][]byte{nil, {0xff}, {0xa1, 0x63, 'f', 'm', 't'}, {0x9f}, {0xbb, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}} {
		a := webauthntest.New(rp)
		r := a.Create(ch, origin)
		r.AttestationObject = att
		if _, err := webauthn.VerifyRegistration(r, ch, check); err == nil {
			t.Fatalf("%x passed", att)
		}
	}
	if _, err := webauthn.ParseCredential([]byte(`{"id":"AA==","alg":-7,"x":"AA==","y":"AA==","rp":"x"}`)); err == nil {
		t.Fatal("a key off the curve passed")
	}
}
