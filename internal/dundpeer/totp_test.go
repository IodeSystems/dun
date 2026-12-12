package dundpeer

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"sync"
	"testing"
)

// TestTotpSecretMigrationIsSealedToNewHostKeyAndDeviceNeverHoldsIt
// composes the migration the way a host move runs it: the enrolled
// secret goes from the old host to the new one over the link between
// them — through a hub, the way hosts meet — while a device is linked
// to the old host. What must hold: the new host receives the secret
// (host to host, directly); the hub in the middle sees sealed bytes
// only, never the plaintext; the device never holds the secret — a
// migration aimed at it is refused, and nothing crosses its links; and
// before the new host registered a sink there is nothing to receive,
// so the migration is refused there too.
func TestTotpSecretMigrationIsSealedToNewHostKeyAndDeviceNeverHoldsIt(t *testing.T) {
	oldh, newh, phone, hub := newDund(t, "oldhost"), newDund(t, "newhost"), newDund(t, "phone"), newDund(t, "hub")
	pair(t, oldh, hub)
	pair(t, newh, hub)
	pair(t, phone, hub)
	pair(t, phone, oldh) // the device talks to the old host while the migration runs
	eventually(t, "the three paired with the hub, the device with the old host", func() bool {
		return linkOf(oldh.m, "hub") != nil && linkOf(newh.m, "hub") != nil && linkOf(phone.m, "hub") != nil &&
			linkOf(phone.m, "oldhost") != nil && linkOf(oldh.m, "hub").Serves(ReqFwdOpen)
	})

	// The old host reaches the new one through the hub.
	var approved <-chan error
	if _, err := oldh.m.Connect(context.Background(), "hub/newhost", func(c Code) {
		approved = approveLater(t, newh, c.Code)
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-approved; err != nil {
		t.Fatalf("approve on the new host: %v", err)
	}
	var l *Link
	eventually(t, "old host and new host linked through the hub", func() bool {
		l = linkOf(oldh.m, "newhost")
		return l != nil && linkOf(newh.m, "oldhost") != nil
	})
	if k := l.PathKind(); k != KindHub {
		t.Fatalf("the hosts met over a %q path, not a hub's", k)
	}

	// Absence first: the new host serves no totp.migrate until it has a
	// sink, so there is nothing to migrate into and the secret stays.
	// (Wait for its hello: the cap check is local to what the peer said.)
	eventually(t, "the new host's hello", func() bool { return l.Remote() != nil })
	secret := []byte("JBSWY3DPEHPK3PXP")
	if err := oldh.m.SendTotpSecret(context.Background(), "newhost", secret); !errors.Is(err, ErrNotServed) {
		t.Fatalf("a migration into a host with no sink: %v, want refused", err)
	}

	var mu sync.Mutex
	var hubSeen, phoneSeen bytes.Buffer
	hubTap := func(pt []byte) { mu.Lock(); hubSeen.Write(pt); mu.Unlock() }
	phoneTap := func(pt []byte) { mu.Lock(); phoneSeen.Write(pt); mu.Unlock() }
	hub.m.tap.Store(&hubTap)
	phone.m.tap.Store(&phoneTap)

	got := make(chan string, 1)
	newh.m.SetTotpSink(func(from string, s []byte) error {
		if !bytes.Equal(s, secret) {
			return errors.New("the secret did not arrive whole")
		}
		got <- from
		return nil
	})
	eventually(t, "the new host serving totp.migrate from the next hello", func() bool {
		return linkOf(oldh.m, "newhost").Serves(ReqTotpMigrate)
	})

	if err := oldh.m.SendTotpSecret(context.Background(), "newhost", secret); err != nil {
		t.Fatalf("host-to-host migration: %v", err)
	}
	select {
	case from := <-got:
		if from != "oldhost" {
			t.Fatalf("the sink said the secret came from %q", from)
		}
	default:
		t.Fatal("the new host holds no migrated secret")
	}

	// Sealed: the hub forwarded the frames and opened none of them —
	// the plaintext crossed no link but the two hosts'.
	mu.Lock()
	all, phoneAll := hubSeen.Bytes(), phoneSeen.Bytes()
	mu.Unlock()
	if !bytes.Contains(all, []byte(fwdData)) {
		t.Fatal("the migration did not cross the hub")
	}
	for _, needle := range [][]byte{secret, []byte(base64.StdEncoding.EncodeToString(secret))} {
		if bytes.Contains(all, needle) {
			t.Fatalf("the hub saw the secret in plaintext")
		}
		if bytes.Contains(phoneAll, needle) {
			t.Fatalf("the device's links carried the secret")
		}
	}

	// The device never holds it: a migration aimed at the phone is
	// refused — it serves no totp.migrate — and nothing of it crosses
	// the device's links.
	other := []byte("GEZDGNBVGY3TQOJQ")
	if err := oldh.m.SendTotpSecret(context.Background(), "phone", other); !errors.Is(err, ErrNotServed) {
		t.Fatalf("a migration aimed at the device: %v, want refused", err)
	}
	mu.Lock()
	phoneAll = phoneSeen.Bytes()
	mu.Unlock()
	for _, needle := range [][]byte{other, []byte(base64.StdEncoding.EncodeToString(other))} {
		if bytes.Contains(phoneAll, needle) {
			t.Fatal("the device held a secret aimed at it")
		}
	}
	// The device is untouched by the migration: its link still works.
	if _, err := linkOf(phone.m, "oldhost").Call(context.Background(), ReqPing, nil); err != nil {
		t.Fatalf("the device after the migration: %v", err)
	}
}
