// Package rtcpath is the direct path between a device and a host on any
// network they share (docs/relay.md "As built (direct: WebRTC)"): a WebRTC
// data channel (pion/webrtc on the host, RTCPeerConnection in the browser)
// that carries the same tunnel as the relay and the loopback listener. The
// offer and the answer travel inside the device's tunnel (the host's
// /_sys/rtc), so the relay never learns either side's addresses; ICE tries
// every host candidate (LAN, VPN, public addresses) and, with a STUN server
// configured, the server-reflexive one. There is no TURN: a pair that
// cannot connect directly stays on the relay.
//
// DTLS is only the carrier. What runs on the channel is the tunnel's own
// Noise_IK handshake and session (internal/tunnel), so the host
// authenticates the device's static key exactly as on the relay, and the
// channel is bound to the device that asked for it (tunnel.Server.ServeAs).
package rtcpath

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/tunnel"
	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
)

// Label is the data channel's label: the tunnel's version on it.
const Label = "dun-tunnel-v1"

// Version is the signalling messages' version.
const Version = 1

// maxSDP bounds an offer's or answer's SDP.
const maxSDP = 64 << 10

// Offer is the device's half of the signalling: its SDP, candidates
// included (it gathers before sending: one round trip through the tunnel).
type Offer struct {
	V   int    `json:"v"`
	SDP string `json:"sdp"`
}

// Answer is the host's: its SDP with its candidates, and what kind of
// network each of its addresses is on, so the device can say which way it
// connected (LAN, VPN, internet) once ICE has picked a pair.
type Answer struct {
	V    int               `json:"v"`
	SDP  string            `json:"sdp"`
	Nets map[string]string `json:"nets,omitempty"`
}

// Config is a peer connection's settings.
type Config struct {
	// STUN servers (stun:host:port); none: host candidates only. Never a
	// public one by default: its operator would see every attempt.
	STUN []string
	// Loopback includes 127.0.0.1 and ::1 among the candidates (tests: two
	// peers in one process).
	Loopback bool
	// Gather bounds candidate gathering (a STUN server that does not
	// answer); default 3 s.
	Gather time.Duration
}

func (c Config) api() *webrtc.API {
	var se webrtc.SettingEngine
	// The host has no reason to hide its addresses from a member: they go
	// to the device inside the tunnel. The browser's are mDNS names, which
	// are not resolved: the host learns the browser's address from its
	// connectivity checks (peer-reflexive), so it needs no multicast.
	se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeUDP6})
	se.SetIncludeLoopbackCandidate(c.Loopback)
	// A path that stops answering is given up in seconds, so the device
	// falls back to the relay rather than waiting half a minute.
	se.SetICETimeouts(4*time.Second, 10*time.Second, time.Second)
	g := c.Gather
	if g <= 0 {
		g = 3 * time.Second
	}
	se.SetSTUNGatherTimeout(g)
	se.SetSCTPMaxMessageSize(256 << 10)
	return webrtc.NewAPI(webrtc.WithSettingEngine(se))
}

func (c Config) newPC() (*webrtc.PeerConnection, error) {
	var servers []webrtc.ICEServer
	for _, u := range c.STUN {
		if u = strings.TrimSpace(u); u != "" {
			servers = append(servers, webrtc.ICEServer{URLs: []string{u}})
		}
	}
	return c.api().NewPeerConnection(webrtc.Configuration{ICEServers: servers})
}

// gather waits for the local description's candidates (bounded).
func gather(ctx context.Context, pc *webrtc.PeerConnection, d time.Duration) {
	if d <= 0 {
		d = 3 * time.Second
	}
	done := webrtc.GatheringCompletePromise(pc)
	t := time.NewTimer(d + time.Second)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	case <-ctx.Done():
	}
}

// Conn is a tunnel.Conn over a data channel: one binary message per Noise
// message. Closing it closes the peer connection.
type Conn struct {
	pc *webrtc.PeerConnection
	dc *webrtc.DataChannel

	in   chan []byte
	done chan struct{}
	low  chan struct{}
	once sync.Once
	wmu  sync.Mutex
	mu   sync.Mutex
	err  error
}

var _ tunnel.Conn = (*Conn)(nil)

// highWater is how much a Conn lets the channel buffer before a write waits.
const highWater = 4 << 20

func newConn(pc *webrtc.PeerConnection, dc *webrtc.DataChannel) *Conn {
	c := &Conn{pc: pc, dc: dc, in: make(chan []byte, 64), done: make(chan struct{}), low: make(chan struct{}, 1)}
	dc.SetBufferedAmountLowThreshold(highWater / 4)
	dc.OnBufferedAmountLow(func() {
		select {
		case c.low <- struct{}{}:
		default:
		}
	})
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		if m.IsString {
			c.fail(errors.New("rtcpath: a text message on the tunnel"))
			return
		}
		if len(m.Data) > tunnel.MaxMessage {
			c.fail(errors.New("rtcpath: a message over the tunnel's limit"))
			return
		}
		select {
		case c.in <- m.Data:
		case <-c.done:
		}
	})
	dc.OnClose(func() { c.fail(errors.New("rtcpath: the data channel closed")) })
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		if s == webrtc.PeerConnectionStateFailed || s == webrtc.PeerConnectionStateClosed {
			c.fail(fmt.Errorf("rtcpath: the connection %s", s))
		}
	})
	return c
}

func (c *Conn) fail(err error) {
	c.once.Do(func() {
		c.mu.Lock()
		c.err = err
		c.mu.Unlock()
		close(c.done)
		// Not from inside pion's callback: Close waits for its loops.
		go func() { _ = c.pc.Close() }()
	})
}

// ReadMessage returns the next message.
func (c *Conn) ReadMessage() ([]byte, error) {
	select {
	case b := <-c.in:
		return b, nil
	case <-c.done:
		select {
		case b := <-c.in:
			return b, nil
		default:
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		return nil, c.err
	}
}

// WriteMessage sends one message, waiting while the channel's buffer is
// over its high water mark (30 s at most, as a WebSocket's write deadline).
func (c *Conn) WriteMessage(b []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.dc.BufferedAmount() > highWater {
		t := time.NewTimer(30 * time.Second)
		defer t.Stop()
		for c.dc.BufferedAmount() > highWater {
			select {
			case <-c.low:
			case <-c.done:
				return c.closedErr()
			case <-t.C:
				c.fail(errors.New("rtcpath: the data channel stalled"))
				return c.closedErr()
			}
		}
	}
	select {
	case <-c.done:
		return c.closedErr()
	default:
	}
	return c.dc.Send(b)
}

func (c *Conn) closedErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Close closes the channel and the peer connection.
func (c *Conn) Close() error {
	c.fail(errors.New("rtcpath: closed"))
	return nil
}

// Done is closed when the connection is.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Pair is the selected candidate pair, local and remote ("" before ICE
// picked one).
func (c *Conn) Pair() (local, remote *webrtc.ICECandidate) {
	sc := c.pc.SCTP()
	if sc == nil || sc.Transport() == nil {
		return nil, nil
	}
	p, err := sc.Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || p == nil {
		return nil, nil
	}
	return p.Local, p.Remote
}

// Kind says what network a connection's pair runs over, from the local
// candidate's address and type: loopback, lan, vpn or internet.
func (c *Conn) Kind() string {
	l, _ := c.Pair()
	if l == nil {
		return ""
	}
	if l.Typ == webrtc.ICECandidateTypeSrflx || l.Typ == webrtc.ICECandidateTypeRelay {
		return "internet"
	}
	if k, ok := LocalNets()[l.Address]; ok {
		return k
	}
	return KindOf(net.ParseIP(l.Address), "", false)
}

// KindOf classifies an address on an interface: loopback; vpn for a
// point-to-point or address-less interface (WireGuard, a tun), the usual
// VPN interface names, or carrier-grade NAT space (Tailscale); lan for
// private and link-local space; else internet.
func KindOf(ip net.IP, iface string, p2p bool) string {
	if ip == nil {
		return ""
	}
	n := strings.ToLower(iface)
	switch {
	case ip.IsLoopback():
		return "loopback"
	case p2p, strings.HasPrefix(n, "wg"), strings.HasPrefix(n, "tun"), strings.HasPrefix(n, "utun"), strings.HasPrefix(n, "tailscale"), strings.HasPrefix(n, "zt"), strings.HasPrefix(n, "ppp"):
		return "vpn"
	case cgnat.Contains(ip):
		return "vpn"
	case ip.IsPrivate(), ip.IsLinkLocalUnicast():
		return "lan"
	}
	return "internet"
}

var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}

// LocalNets is this machine's addresses, each with its kind (KindOf). An
// interface with no hardware address that is not loopback (WireGuard, a
// tun) counts as a VPN.
func LocalNets() map[string]string {
	out := map[string]string{}
	ifs, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		p2p := ifc.Flags&net.FlagPointToPoint != 0 || (ifc.Flags&net.FlagLoopback == 0 && len(ifc.HardwareAddr) == 0)
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			out[ipn.IP.String()] = KindOf(ipn.IP, ifc.Name, p2p)
		}
	}
	return out
}

// Answerer is a host's side: it answers offers that arrive inside a
// device's tunnel and hands each data channel that opens to serve, bound
// to that device.
type Answerer struct {
	Config
	// STUNFn, when set, gives the STUN servers at each answer (the relay's,
	// learnt when it answers); it replaces Config.STUN.
	STUNFn func() []string
	Logf   func(string, ...any)
	// Open bounds how long a channel may take to open after the answer
	// (default 20 s); the peer connection is closed after.
	Open time.Duration

	mu      sync.Mutex
	pending int
	live    int
}

// Bounds on a host's peer connections: those still connecting, and all.
const (
	maxPending = 16
	maxLive    = 256
)

// ErrBusy refuses an offer when the host has too many connections.
var ErrBusy = errors.New("rtcpath: too many direct connections")

// Answer takes an offer, answers it, and, once the device's data channel
// opens, calls serve with it (in its own goroutine). serve owns the Conn.
func (a *Answerer) Answer(ctx context.Context, o Offer, serve func(*Conn) error) (Answer, error) {
	if o.V != Version {
		return Answer{}, fmt.Errorf("rtcpath: an offer of version %d", o.V)
	}
	if o.SDP == "" || len(o.SDP) > maxSDP {
		return Answer{}, errors.New("rtcpath: no offer, or too large")
	}
	a.mu.Lock()
	if a.pending >= maxPending || a.live >= maxLive {
		a.mu.Unlock()
		return Answer{}, ErrBusy
	}
	a.pending++
	a.live++
	a.mu.Unlock()
	opened := false
	release := sync.OnceFunc(func() {
		a.mu.Lock()
		a.live--
		if !opened {
			a.pending--
		}
		a.mu.Unlock()
	})
	cfg := a.Config
	if a.STUNFn != nil {
		cfg.STUN = a.STUNFn()
	}
	pc, err := cfg.newPC()
	if err != nil {
		release()
		return Answer{}, err
	}
	logf := a.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	openWait := a.Open
	if openWait <= 0 {
		openWait = 20 * time.Second
	}
	got := make(chan struct{})
	var once sync.Once
	timer := time.AfterFunc(openWait, func() {
		once.Do(func() {
			close(got)
			_ = pc.Close()
			release()
		})
	})
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		if s == webrtc.PeerConnectionStateClosed || s == webrtc.PeerConnectionStateFailed {
			release()
		}
	})
	var taken bool
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		a.mu.Lock()
		first := !taken && dc.Label() == Label
		taken = true
		a.mu.Unlock()
		if !first {
			_ = dc.Close()
			return
		}
		// The Conn takes messages from now: pion fires OnOpen in a goroutine
		// beside its read loop, so a handler set there could miss the
		// device's first message (the handshake).
		c := newConn(pc, dc)
		pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
			if s == webrtc.PeerConnectionStateFailed || s == webrtc.PeerConnectionStateClosed {
				c.fail(fmt.Errorf("rtcpath: the connection %s", s))
				release()
			}
		})
		dc.OnOpen(func() {
			first := false
			once.Do(func() {
				first = true
				close(got)
				timer.Stop()
				a.mu.Lock()
				opened = true
				a.pending--
				a.mu.Unlock()
			})
			if !first {
				_ = c.Close() // timed out meanwhile
				return
			}
			go func() {
				if err := serve(c); err != nil {
					_ = c.Close()
					logf("dun-acp: a direct (WebRTC) tunnel handshake failed: %v", err)
				}
			}()
		})
	})
	fail := func(err error) (Answer, error) {
		once.Do(func() {
			close(got)
			timer.Stop()
		})
		_ = pc.Close()
		release()
		return Answer{}, err
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: o.SDP}); err != nil {
		return fail(fmt.Errorf("rtcpath: the offer: %w", err))
	}
	ans, err := pc.CreateAnswer(nil)
	if err != nil {
		return fail(err)
	}
	if err := pc.SetLocalDescription(ans); err != nil {
		return fail(err)
	}
	gather(ctx, pc, cfg.Gather)
	ld := pc.LocalDescription()
	if ld == nil {
		return fail(errors.New("rtcpath: no local description"))
	}
	return Answer{V: Version, SDP: ld.SDP, Nets: LocalNets()}, nil
}

// Dial is a device's side in Go (tests, tools; the browser's is
// desk/src/relay/rtc.ts): it makes an offer, has signal carry it to the
// host (inside the tunnel), and returns the data channel once it opens.
func Dial(ctx context.Context, cfg Config, signal func(context.Context, Offer) (Answer, error)) (*Conn, Answer, error) {
	pc, err := cfg.newPC()
	if err != nil {
		return nil, Answer{}, err
	}
	ordered := true
	dc, err := pc.CreateDataChannel(Label, &webrtc.DataChannelInit{Ordered: &ordered})
	if err != nil {
		_ = pc.Close()
		return nil, Answer{}, err
	}
	opened := make(chan struct{})
	dc.OnOpen(func() { close(opened) })
	c := newConn(pc, dc)
	offer, err := pc.CreateOffer(nil)
	if err == nil {
		err = pc.SetLocalDescription(offer)
	}
	if err != nil {
		_ = c.Close()
		return nil, Answer{}, err
	}
	gather(ctx, pc, cfg.Gather)
	ans, err := signal(ctx, Offer{V: Version, SDP: pc.LocalDescription().SDP})
	if err != nil {
		_ = c.Close()
		return nil, Answer{}, err
	}
	if ans.V != Version {
		_ = c.Close()
		return nil, Answer{}, fmt.Errorf("rtcpath: an answer of version %d", ans.V)
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: ans.SDP}); err != nil {
		_ = c.Close()
		return nil, Answer{}, err
	}
	select {
	case <-opened:
		return c, ans, nil
	case <-c.done:
		return nil, ans, c.closedErr()
	case <-ctx.Done():
		_ = c.Close()
		return nil, ans, ctx.Err()
	}
}
