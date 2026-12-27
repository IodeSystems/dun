package rtcpath

import (
	"bytes"
	"context"
	"net"
	"sync/atomic"
	"testing"

	"github.com/pion/stun/v4"

	"github.com/iodesystems/dun/internal/testwait"
)

// Two pion peers in one process: the offer and answer go through a plain
// call here (inside the tunnel in hostlink's tests).
func pair(t *testing.T, a *Answerer) (*Conn, *Conn) {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()
	got := make(chan *Conn, 1)
	dev, ans, err := Dial(ctx, Config{Loopback: true}, func(ctx context.Context, o Offer) (Answer, error) {
		return a.Answer(ctx, o, func(c *Conn) error {
			got <- c
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if ans.Nets == nil {
		t.Fatal("the answer names no networks")
	}
	select {
	case host := <-got:
		t.Cleanup(func() { _ = dev.Close(); _ = host.Close() })
		return dev, host
	case <-ctx.Done():
		t.Fatal("the host never got the channel")
	}
	return nil, nil
}

func TestChannelCarriesMessages(t *testing.T) {
	a := &Answerer{Config: Config{Loopback: true}}
	dev, host := pair(t, a)
	for _, m := range [][]byte{[]byte("hello"), bytes.Repeat([]byte{7}, 65535)} {
		if err := dev.WriteMessage(m); err != nil {
			t.Fatal(err)
		}
		b, err := host.ReadMessage()
		if err != nil || !bytes.Equal(b, m) {
			t.Fatalf("got %d bytes, %v; want %d", len(b), err, len(m))
		}
	}
	if err := host.WriteMessage([]byte("back")); err != nil {
		t.Fatal(err)
	}
	if b, err := dev.ReadMessage(); err != nil || string(b) != "back" {
		t.Fatalf("back: %q %v", b, err)
	}
	if k := dev.Kind(); k == "" {
		t.Fatal("no kind for a connected pair")
	}
	// Closing one end ends the other's reads.
	_ = dev.Close()
	select {
	case <-host.Done():
	case <-testwait.After(t):
		t.Fatal("the host's end did not see the close")
	}
	if _, err := host.ReadMessage(); err == nil {
		t.Fatal("a read after the close")
	}
}

func TestAnswerRefusesBadOffers(t *testing.T) {
	a := &Answerer{}
	ctx := context.Background()
	none := func(*Conn) error { return nil }
	if _, err := a.Answer(ctx, Offer{V: 2, SDP: "v=0"}, none); err == nil {
		t.Fatal("another version")
	}
	if _, err := a.Answer(ctx, Offer{V: 1}, none); err == nil {
		t.Fatal("an empty offer")
	}
	if _, err := a.Answer(ctx, Offer{V: 1, SDP: "not sdp"}, none); err == nil {
		t.Fatal("garbage")
	}
	a.mu.Lock()
	p, l := a.pending, a.live
	a.mu.Unlock()
	if p != 0 || l != 0 {
		t.Fatalf("refused offers left %d pending, %d live", p, l)
	}
}

func TestKindOf(t *testing.T) {
	for _, tc := range []struct {
		ip, iface string
		p2p       bool
		want      string
	}{
		{"127.0.0.1", "lo", false, "loopback"},
		{"192.168.1.76", "enp5s0", false, "lan"},
		{"10.100.0.4", "office", true, "vpn"}, // WireGuard: no hardware address
		{"10.0.0.2", "wg0", false, "vpn"},
		{"100.101.102.103", "eth0", false, "vpn"}, // CGNAT space: Tailscale
		{"fe80::1", "eth0", false, "lan"},
		{"fd00::1", "eth0", false, "lan"},
		{"203.0.113.9", "eth0", false, "internet"},
	} {
		if got := KindOf(net.ParseIP(tc.ip), tc.iface, tc.p2p); got != tc.want {
			t.Errorf("%s on %s: %s, want %s", tc.ip, tc.iface, got, tc.want)
		}
	}
}

// The responder hands a binding request its source address back.
func TestSTUNAnswersABindingRequest(t *testing.T) {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- ServeSTUN(pc) }()
	cl, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	// Not STUN: ignored, and the next request still answered.
	_, _ = cl.WriteTo([]byte("hello"), pc.LocalAddr())
	req := stun.MustBuild(stun.TransactionID, stun.BindingRequest, stun.Fingerprint)
	if _, err := cl.WriteTo(req.Raw, pc.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	_ = cl.SetReadDeadline(testwait.Deadline(t))
	buf := make([]byte, 1500)
	n, _, err := cl.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	m := &stun.Message{Raw: buf[:n]}
	if err := m.Decode(); err != nil || m.Type != stun.BindingSuccess || m.TransactionID != req.TransactionID {
		t.Fatalf("answer %v %v", m, err)
	}
	if err := stun.Fingerprint.Check(m); err != nil {
		t.Fatal(err)
	}
	var xa stun.XORMappedAddress
	if err := xa.GetFrom(m); err != nil {
		t.Fatal(err)
	}
	me := cl.LocalAddr().(*net.UDPAddr)
	if !xa.IP.Equal(me.IP) || xa.Port != me.Port {
		t.Fatalf("mapped %s:%d, want %s", xa.IP, xa.Port, me)
	}
	_ = pc.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A host that names the responder asks it for its server-reflexive
// address while gathering, and still connects.
func TestSTUNServesPion(t *testing.T) {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	counted := &countConn{PacketConn: pc}
	go func() { _ = ServeSTUN(counted) }()
	t.Cleanup(func() { _ = pc.Close() })
	a := &Answerer{Config: Config{Loopback: true, STUN: []string{"stun:" + pc.LocalAddr().String()}}}
	pair(t, a)
	if counted.n.Load() == 0 {
		t.Fatal("pion asked the responder nothing")
	}
}

// countConn counts the answers a responder writes.
type countConn struct {
	net.PacketConn
	n atomic.Int64
}

func (c *countConn) WriteTo(b []byte, a net.Addr) (int, error) {
	c.n.Add(1)
	return c.PacketConn.WriteTo(b, a)
}
