package pairing

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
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

// The desk's sealed frame (desk/src/relay/slot.test.ts pins the same bytes):
// S = 00..0f, the nonce a0..ab.
func TestSlotDeskVector(t *testing.T) {
	s := make([]byte, 16)
	for i := range s {
		s[i] = byte(i)
	}
	if got := SlotID(s); got != "a87353c5e0130b2ba8679c2fc4031ee2" {
		t.Fatalf("slot id %s", got)
	}
	frame, err := hex.DecodeString("a0a1a2a3a4a5a6a7a8a9aaab1e0d173876f65a040204fcfd75a8bebf39ad04fb080a04a32ec5716acdef0269733bdbaef36a32ea5f0acedcacef4bab7f6b58f1a147533af9189640f90ea6c65187cb89bcde72f1aa0fe21b83df97d492894ce8b44f510a5fb124f09cdb37b9d1bafbd049a555b90573e31ed55973b728cfa5c02820858ca1eaaba344e7bf805681979f6634f38a")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := OpenSlot(s, frame)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"name":"Personal","origin":"https://8d69f274fbd881fa6e81809919718729.dun.example","link":"#join=7-guitar-orbit-velvet"}`; string(msg) != want {
		t.Fatalf("opened %q", msg)
	}
}
