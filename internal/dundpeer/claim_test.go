package dundpeer

import "testing"

// TestClaimBindsRelayUrlAndDeviceResolvesRelayAddressFromTheClaim is the
// composition for the claim promise (docs/multi-host.md "Relay", Invite gate): a host
// being claimed binds its relay URL into the claim, and a device resolves
// the host's relay address from the claim itself — from what the host said
// when it was linked, kept on disk, not from a live link.
func TestClaimBindsRelayUrlAndDeviceResolvesRelayAddressFromTheClaim(t *testing.T) {
	const relayURL = "https://relay.example"
	host := newDundWith(t, "hearth", relayURL)
	device := newDund(t, "pocket")

	// The host's claim carries the relay URL as a KindRelay candidate.
	var claimed bool
	for _, c := range host.m.hello().Candidates {
		if c.Kind == KindRelay {
			claimed = c.Addr == relayURL
		}
	}
	if !claimed {
		t.Fatalf("the host's claim does not bind %s: %+v", relayURL, host.m.hello().Candidates)
	}

	// A device links to the host; the host's hello (its claim) lands a
	// moment after the link is up.
	pair(t, device, host)
	eventually(t, "the host's claim to reach the device", func() bool {
		for _, p := range device.m.Peers() {
			if p.Name == "hearth" {
				if _, ok := p.Peer.RelayAddress(); ok {
					return true
				}
			}
		}
		return false
	})

	// The device is restarted so what it resolves comes from the record
	// on disk, not from a live link.
	device.restart()

	var rec *Status
	for _, p := range device.m.Peers() {
		if p.Name == "hearth" {
			rec = &p
		}
	}
	if rec == nil {
		t.Fatal("device recorded no host")
	}
	if addr, ok := rec.Peer.RelayAddress(); !ok || addr != relayURL {
		t.Fatalf("device resolved %q (ok=%v) from the claim; want %s", addr, ok, relayURL)
	}

	// The absence case: a host that binds no relay URL claims no relay
	// address, and a claim with nothing in it resolves none.
	plain := newDund(t, "plain")
	other := newDund(t, "other")
	pair(t, other, plain)
	eventually(t, "the second link to come up", func() bool {
		return state(other.m, "plain") == StateConnected
	})
	var q *Status
	for _, p := range other.m.Peers() {
		if p.Name == "plain" {
			q = &p
		}
	}
	if q == nil {
		t.Fatal("device recorded no host")
	}
	if addr, ok := q.Peer.RelayAddress(); ok {
		t.Fatalf("a claim without a relay URL resolved %s", addr)
	}
	if _, ok := (Peer{}).RelayAddress(); ok {
		t.Fatal("an empty claim resolved a relay address")
	}
}
