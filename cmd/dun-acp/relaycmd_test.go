package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/relay"
)

func TestOperatorUserCommands(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "relay-operator.key")
	if err := relayKeygen(file); err != nil {
		t.Fatal(err)
	}
	k, _ := loadOperatorKey(file)
	// --email alone makes an id; the user goes into the invite and
	// invites.log.
	u, err := userFlags("", "pat@example.com", "Pat")
	if err != nil || !strings.HasPrefix(u.ID, "u_") {
		t.Fatalf("%+v %v", u, err)
	}
	if _, err := userFlags("", "", "Pat"); err == nil {
		t.Error("--name alone was accepted")
	}
	if _, err := userFlags("pat@example.com", "", ""); err == nil {
		t.Error("an email as a user id was accepted")
	}
	if err := relayInvite(file, 1, "7d", "", u); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "invites.log"))
	if !strings.Contains(string(b), `user "`+u.ID+`" email "pat@example.com" name "Pat"`) {
		t.Fatalf("invites.log: %s", b)
	}

	// user set and systems against a relay.
	rs := relay.New(t.Logf)
	if err := rs.EnableInvites([]ed25519.PublicKey{k.Public().(ed25519.PublicKey)}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(rs)
	defer srv.Close()
	code, _, _ := relay.MintInvite(k, time.Time{}, 1, relay.User{ID: "carl"})
	pub, dev, _ := ed25519.GenerateKey(nil)
	sys := acpsys.RelaySystemID(make([]byte, 16))
	at := time.Now().UnixMilli()
	sig := ed25519.Sign(dev, relay.RedeemBytes(code, sys, pub, at, nil))
	body, _ := json.Marshal(map[string]any{"invite": code, "sys": sys, "key": []byte(pub), "at": at, "sig": sig})
	resp, err := http.Post(srv.URL+"/relay/redeem", "application/json", bytes.NewReader(body))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("redeem: %v %v", resp.Status, err)
	}
	resp.Body.Close()
	if err := relayUserSet(file, srv.URL, sys, relay.User{ID: "carl", Email: "carl@example.com", Name: "Carl"}); err != nil {
		t.Fatal(err)
	}
	if got, ok := rs.UserOf(sys); !ok || got.Email != "carl@example.com" || !got.EmailVerified {
		t.Fatalf("%+v", got)
	}
	// What a bug report's reporter.user is filled from (reporter.go).
	if u := (relayUsers{rs}).UserOf(sys); u == nil || u.Email != "carl@example.com" || !u.EmailVerified || u.ID == "" {
		t.Errorf("relayUsers: %+v", u)
	}
	if u := (relayUsers{rs}).UserOf("0123456789abcdef0123456789abcdef"); u != nil {
		t.Errorf("relayUsers for a system with no user: %+v", u)
	}
	if err := relaySystems(file, srv.URL, sys, "", true); err != nil {
		t.Fatal(err)
	}
	if err := relaySystems(file, srv.URL, acpsys.RelaySystemID([]byte("other system id!")), "", false); err == nil {
		t.Fatal("showed a system that is not admitted")
	}
	// Another key is refused.
	other := filepath.Join(t.TempDir(), "other.key")
	_ = relayKeygen(other)
	if err := relaySystems(other, srv.URL, "", "", false); err == nil || !strings.Contains(err.Error(), "bad_signature") {
		t.Fatalf("another key listed: %v", err)
	}
}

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
	if err := relayInvite(file, 1, "7d", "for the office", nil); err != nil {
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
	if err := relayRevoke(file, "", "", "", ""); err == nil {
		t.Error("revoke with nothing named")
	}
}
