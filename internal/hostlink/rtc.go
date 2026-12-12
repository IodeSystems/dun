package hostlink

// The direct path over WebRTC (docs/relay.md "As built (direct: WebRTC)"):
// a device on any network the host can be reached on (the LAN, a VPN, the
// internet past NAT with a STUN server) asks for a data channel inside its
// tunnel, POST /_sys/rtc with its offer; the host answers with its own
// SDP and candidates, also inside the tunnel, so the relay learns no
// address. When the channel opens it carries the same Noise_IK handshake,
// into the same tunnel.Server, and only the device that asked may complete
// it there (ServeAs): the session moves onto it by resuming, as onto the
// loopback listener.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/iodesystems/dun/internal/rtcpath"
	"github.com/iodesystems/dun/internal/tunnel"
)

func (l *Link) newAnswerer() *rtcpath.Answerer {
	return &rtcpath.Answerer{
		Config: rtcpath.Config{Loopback: l.RTCLoopback},
		STUNFn: l.stunServers,
		Logf:   l.Logf,
	}
}

// stunServers are serve --stun's, else the relay's.
func (l *Link) stunServers() []string {
	if len(l.STUN) > 0 {
		return l.STUN
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.relaySTUN...)
}

func (l *Link) rtcPath() *rtcpath.Answerer {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rtc
}

// serveRTC answers a device's offer: the data channel that opens is
// handed to the tunnel's server, bound to this device.
func (l *Link) serveRTC(st *tunnel.Stream, peer []byte, body []byte) {
	a := l.rtcPath()
	if a == nil {
		answer(st, http.StatusNotFound, map[string]string{"error": "the direct path over WebRTC is off on this host"})
		return
	}
	var o rtcpath.Offer
	if err := json.Unmarshal(body, &o); err != nil {
		answer(st, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	who := append([]byte(nil), peer...)
	ans, err := a.Answer(ctx, o, func(c *rtcpath.Conn) error {
		if err := l.srv.ServeAs(c, who); err != nil {
			return err
		}
		l.Logf("dun-acp: a device is on the direct path over WebRTC (%s)", c.Kind())
		return nil
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, rtcpath.ErrBusy) {
			status = http.StatusServiceUnavailable
		}
		answer(st, status, map[string]string{"error": err.Error()})
		return
	}
	answer(st, http.StatusOK, ans)
}
