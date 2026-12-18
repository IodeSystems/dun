package dundpeer

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

// TestHostToHostOverRelayUsesLocalFirstPathsAndReaddressesOnAddressChange
// proves the scenario docs/multi-host.md "Relay" records: two hosts whose only way to
// each other is the relay talk over it — the relay is the last-resort
// path — and when one announces a new address the link readdresses onto
// it, because an announced address ranks better than the relay.
func TestHostToHostOverRelayUsesLocalFirstPathsAndReaddressesOnAddressChange(t *testing.T) {
	r := newDund(t, "relay")
	a, b := newDundWith(t, "anvil", r.addr), newDundWith(t, "cobalt", r.addr)
	pair(t, a, r)
	pair(t, b, r)
	eventually(t, "both hosts linked to the relay", func() bool {
		lr := linkOf(a.m, "relay")
		lb, ra, rb := linkOf(b.m, "relay"), linkOf(r.m, "anvil"), linkOf(r.m, "cobalt")
		return lr != nil && lr.Serves(ReqFwdOpen) && lb != nil && lb.Up() && ra != nil && ra.Up() && rb != nil && rb.Up() &&
			ra.Serves(ReqFwdOpen) && rb.Serves(ReqFwdOpen) // the relay heard both hellos
	})

	// anvil and cobalt pair through the relay: anvil learns cobalt's key
	// from the relay's list and holds no direct address for it.
	var approved <-chan error
	if _, err := a.m.Connect(context.Background(), "relay/cobalt", func(c Code) {
		approved = approveLater(t, b, c.Code)
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-approved; err != nil {
		t.Fatalf("approve on cobalt: %v", err)
	}
	b.m.Handle("test.echo", func(_ context.Context, _ *Link, body json.RawMessage) (any, error) { return body, nil })
	a.m.helloAll()
	b.m.helloAll()
	// The hellos carrying each side's relay claim must land before the
	// link is dropped below: the claim is what makes the relay a way in,
	// and either side's keeper may be the one that redials.
	heard := func(m *Manager, name string) bool {
		for _, p := range m.Peers() {
			if p.Name == name {
				if _, ok := p.RelayAddress(); ok {
					return true
				}
			}
		}
		return false
	}
	eventually(t, "anvil and cobalt heard each other's relay claim", func() bool {
		return heard(a.m, "cobalt") && heard(b.m, "anvil")
	})
	var mu sync.Mutex
	var seen bytes.Buffer
	tap := func(pt []byte) { mu.Lock(); seen.Write(pt); mu.Unlock() }
	r.m.tap.Store(&tap)

	// The pairing left the link running through the relay under the hub
	// kind it dialled. Drop it, as a network change would: the only way
	// in from the claim is the relay, so the traffic crosses the relay.
	// A hub-kind dial either side started before it heard the other's
	// claim may still land after the drop (the same wire, labelled hub,
	// which outranks relay): drop that one too, until the relay carries
	// the link.
	var l *Link
	a.m.CloseLink(keyString(b.m.id.Pub()))
	eventually(t, "anvil redialled cobalt over the relay", func() bool {
		l = linkOf(a.m, "cobalt")
		if l != nil && l.PathKind() == KindHub {
			a.m.CloseLink(keyString(b.m.id.Pub()))
			return false
		}
		return l != nil && l.PathKind() == KindRelay
	})
	b.m.helloAll()
	eventually(t, "the echo serves over the relay link", func() bool {
		l = linkOf(a.m, "cobalt")
		return l != nil && l.PathKind() == KindRelay && l.Serves("test.echo")
	})
	secret := "the-payload-only-anvil-and-cobalt-read"
	body, err := l.Call(context.Background(), "test.echo", secret)
	if err != nil || !strings.Contains(string(body), secret) {
		t.Fatalf("echo over the relay: %q %v", body, err)
	}
	// The relay carries the frames and reads nothing: the payload is
	// sealed end to end, as through any hub.
	mu.Lock()
	all := seen.Bytes()
	mu.Unlock()
	if !bytes.Contains(all, []byte(fwdData)) {
		t.Fatal("the relay tap did not see the forwarded frames")
	}
	for _, needle := range []string{secret, base64.StdEncoding.EncodeToString([]byte(`"` + secret + `"`))} {
		if bytes.Contains(all, []byte(needle)) {
			t.Fatalf("the relay saw %q", needle)
		}
	}

	// cobalt announces a new direct address: it ranks better than the
	// relay, so anvil readdresses onto it — the link's path switches to
	// it in place — and the relay carries no more of their traffic.
	b2 := b.listenAgain()
	b.setCands(Candidate{Kind: KindTunnel, Addr: b2, Dialable: true})
	eventually(t, "anvil readdressed onto cobalt's announced address", func() bool {
		l2 := linkOf(a.m, "cobalt")
		return l2 != nil && l2 == l && l2.PathKind() == KindTunnel && l2.Remote() != nil
	})
	// The relay path is retired once it drains; until then its pings
	// still cross the relay.
	eventually(t, "the relay path retired at both ends, and the relay forwards nothing", func() bool {
		lb := b.m.Link("anvil")
		r.m.fwdMu.Lock()
		streams := len(r.m.fwd)
		r.m.fwdMu.Unlock()
		return pathCount(l) == 1 && lb != nil && pathCount(lb) == 1 && streams == 0
	})
	mu.Lock()
	seen.Reset()
	mu.Unlock()
	if body, err := linkOf(a.m, "cobalt").Call(context.Background(), "test.echo", secret); err != nil || !strings.Contains(string(body), secret) {
		t.Fatalf("echo after the readdress: %q %v", body, err)
	}
	mu.Lock()
	all = seen.Bytes()
	mu.Unlock()
	if bytes.Contains(all, []byte(fwdData)) {
		t.Fatal("after the readdress the relay still carried their frames")
	}

	// Absence: a peer that binds no relay URL gets no relay candidate,
	// even with the relay linked and forwarding — the relay is only a
	// way to a peer whose claim puts it there.
	d := newDund(t, "diorite")
	pair(t, a, d)
	ps, _ := LoadPeers(a.dir)
	for _, p := range ps {
		if p.Name != "diorite" {
			continue
		}
		for _, c := range a.m.dialCands(p) {
			if c.Kind == KindRelay {
				t.Fatalf("diorite, which claims no relay, got the relay as a way in: %+v", p)
			}
		}
	}
}
