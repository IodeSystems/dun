package main

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/relay"
)

func TestOperatorKeyAndInvite(t *testing.T) {
	file := filepath.Join(t.TempDir(), "op", "relay-operator.key")
	if err := relayKeygen(file); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(file)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v %v", st, err)
	}
	k, err := loadOperatorKey(file)
	if err != nil {
		t.Fatal(err)
	}
	// keygen again keeps the key.
	if err := relayKeygen(file); err != nil {
		t.Fatal(err)
	}
	if k2, _ := loadOperatorKey(file); !k2.Equal(k) {
		t.Fatal("keygen replaced an existing key")
	}
	pub, err := relay.ParsePublicKey(pubLine(k))
	if err != nil {
		t.Fatal(err)
	}
	// The minted invite verifies under the printed public key; the note
	// goes to invites.log only.
	code, inv, err := relay.MintInvite(k, time.Now().Add(time.Hour), 2)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := relay.ParseInvite(code, []ed25519.PublicKey{pub}); err != nil || got.ID != inv.ID {
		t.Fatal(err)
	}
	if err := relayInvite(file, 1, "7d", "for the office"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(file), "invites.log"))
	if !strings.Contains(string(b), `note "for the office"`) || !strings.Contains(string(b), "uses 1") {
		t.Fatalf("invites.log: %s", b)
	}
	for in, want := range map[string]time.Duration{"7d": 7 * 24 * time.Hour, "12h": 12 * time.Hour, "never": 0} {
		if d, err := parseExpiry(in); err != nil || d != want {
			t.Errorf("%s: %v %v", in, d, err)
		}
	}
	if _, err := parseExpiry("-1d"); err == nil {
		t.Error("-1d parsed")
	}
	if err := relayRevoke(file, "", "", ""); err == nil {
		t.Error("revoke with nothing named")
	}
}
