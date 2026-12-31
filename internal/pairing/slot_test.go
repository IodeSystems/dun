package pairing

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"

	"github.com/iodesystems/std/testwait"
)

func TestSlotLinkRoundTrip(t *testing.T) {
	s, err := NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	link, err := SlotLink("https://dun.example.org/some/path", s)
	if err != nil || !strings.HasPrefix(link, "https://dun.example.org/#pair=") {
		t.Fatalf("%q %v", link, err)
	}
	rl, got, err := ParseSlotLink(link)
	if err != nil || rl != "https://dun.example.org" || !bytes.Equal(got, s) {
		t.Fatalf("%q %x %v", rl, got, err)
	}
	if _, _, err := ParseSlotLink("https://dun.example.org/#join=1-a-b-c"); err == nil {
		t.Fatal("a join link parsed as a pairing link")
	}
	if len(SlotID(s)) != 32 || SlotID(s) == SlotID(make([]byte, SecretSize)) {
		t.Fatal("slot id")
	}
}

func TestSealSlot(t *testing.T) {
	s, _ := NewSecret()
	f, err := SealSlot(s, []byte("join"))
	if err != nil {
		t.Fatal(err)
	}
	if m, err := OpenSlot(s, f); err != nil || string(m) != "join" {
		t.Fatalf("%q %v", m, err)
	}
	other, _ := NewSecret()
	if _, err := OpenSlot(other, f); err == nil {
		t.Fatal("opened with another secret")
	}
	// The slot id and version are bound as AAD: the same key without them,
	// or with another slot's id, does not open.
	a, err := slotAEAD(s)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, a.NonceSize())
	for _, aad := range [][]byte{nil, []byte(slotAADLabel + SlotID(other)), []byte("dun-slot-v2\n" + SlotID(s))} {
		if _, err := OpenSlot(s, a.Seal(nonce, nonce, []byte("join"), aad)); err == nil {
			t.Fatalf("opened with AAD %q", aad)
		}
	}
	if m, err := OpenSlot(s, a.Seal(nonce, nonce, []byte("join"), slotAAD(s))); err != nil || string(m) != "join" {
		t.Fatalf("the right AAD: %q %v", m, err)
	}
	if _, err := SealSlot(s, make([]byte, MaxSlotFrame)); err == nil {
		t.Fatal("an oversize frame was sealed")
	}
}

// D2 waits, D1 sends the sealed frame, D2 opens it.
func TestSlotWaitAndSend(t *testing.T) {
	rs := relayServer(t)
	ctx := testwait.Ctx(t)
	w, err := WaitSlot(ctx, rs.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	got := make(chan []byte, 1)
	errs := make(chan error, 1)
	go func() {
		m, err := w.Recv()
		if err != nil {
			errs <- err
			return
		}
		got <- m
	}()
	if err := SendSlot(ctx, rs.URL, key, w.Secret, []byte(`{"join":"#join=7-a-b-c"}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-got:
		if string(m) != `{"join":"#join=7-a-b-c"}` {
			t.Fatalf("%q", m)
		}
	case err := <-errs:
		t.Fatal(err)
	case <-testwait.After(t):
		t.Fatal("no frame")
	}
	// Used once: a second send is refused.
	if err := SendSlot(ctx, rs.URL, nil, w.Secret, []byte("x")); err == nil {
		t.Fatal("a second send went through")
	}
}
