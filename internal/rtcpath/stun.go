package rtcpath

// A STUN binding responder (RFC 8489's Binding method, no authentication):
// what `dun-acp serve --hostless --stun-addr :3478` runs beside the relay,
// so devices and hosts behind NAT learn their public address (a
// server-reflexive candidate) from the relay's operator, who sees their
// addresses already, and not from a third party such as Google's public
// STUN, which would see every attempt.

import (
	"errors"
	"net"
	"time"

	"github.com/pion/stun/v4"
)

// STUNRate bounds the answers per second (a token bucket of this size):
// a binding answer is barely larger than its request, so the responder is
// a poor amplifier, and the bound keeps it a cheap one.
const STUNRate = 2000

// ServeSTUN answers binding requests on pc until it closes: each gets its
// source address back (XOR-MAPPED-ADDRESS). Anything else is ignored.
func ServeSTUN(pc net.PacketConn) error {
	buf := make([]byte, 1500)
	tokens, last := float64(STUNRate), time.Now()
	for {
		n, addr, err := pc.ReadFrom(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		ua, ok := addr.(*net.UDPAddr)
		if !ok || !stun.IsMessage(buf[:n]) {
			continue
		}
		m := &stun.Message{Raw: append([]byte(nil), buf[:n]...)}
		if m.Decode() != nil || m.Type != stun.BindingRequest {
			continue
		}
		now := time.Now()
		tokens = min(float64(STUNRate), tokens+now.Sub(last).Seconds()*STUNRate)
		last = now
		allow := tokens >= 1
		if allow {
			tokens--
		}
		if !allow {
			continue
		}
		resp, err := stun.Build(stun.NewTransactionIDSetter(m.TransactionID), stun.BindingSuccess,
			&stun.XORMappedAddress{IP: ua.IP, Port: ua.Port}, stun.NewSoftware("dun-acp"), stun.Fingerprint)
		if err != nil {
			continue
		}
		_, _ = pc.WriteTo(resp.Raw, addr)
	}
}
