package hostlink

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/rtcpath"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/internal/tunnel"
)

// rtcLoopback lets two pion peers in one process connect on 127.0.0.1.
func rtcLoopback(_ *world, l *Link) { l.RTCLoopback = true }

// signalThrough is the device's signalling: its offer to /_sys/rtc inside
// the tunnel cl has open.
func signalThrough(t *testing.T, cl *tunnel.Client) func(context.Context, rtcpath.Offer) (rtcpath.Answer, error) {
	return func(_ context.Context, o rtcpath.Offer) (rtcpath.Answer, error) {
		b, _ := json.Marshal(o)
		status, body := httpCall(t, cl, "POST", "/_sys/rtc", b)
		var a rtcpath.Answer
		if status != 200 || json.Unmarshal(body, &a) != nil {
			t.Fatalf("/_sys/rtc: %d %s", status, body)
		}
		return a, nil
	}
}

func dialRTC(t *testing.T, cl *tunnel.Client) (*rtcpath.Conn, rtcpath.Answer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, a, err := rtcpath.Dial(ctx, rtcpath.Config{Loopback: true}, signalThrough(t, cl))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, a
}

func (w *world) sniffed() []byte {
	w.sniffM.Lock()
	defer w.sniffM.Unlock()
	return append([]byte(nil), w.sniff.Bytes()...)
}

// The session moves onto a data channel the device asked for inside its
// tunnel, its WebSocket stream carrying on, with nothing at the relay
// while it is there; when the channel goes, it falls back to the relay
// with what was sent meanwhile.
func TestRTCMovesTheSession(t *testing.T) {
	w := setup(t, rtcLoopback)
	cl := &tunnel.Client{Static: w.phone.kp, HostStatic: w.host.Keys.DHPub()}
	w.dial(t, cl)
	status, body := httpCall(t, cl, "GET", "/_sys/paths", nil)
	var p Paths
	if status != 200 || json.Unmarshal(body, &p) != nil || p.WebRTC == nil || p.WebRTC.V != rtcpath.Version {
		t.Fatalf("/_sys/paths offers no WebRTC: %d %s", status, body)
	}
	st, err := cl.M.OpenStream(tunnel.OpenMsg{Kind: "ws", Path: "/echo"})
	if err != nil {
		t.Fatal(err)
	}
	if in := next(t, st); in.Op != tunnel.OpHead {
		t.Fatalf("ws head: %+v", in)
	}
	echo := func(s string) {
		t.Helper()
		_ = st.Data(false, []byte(s))
		if in := next(t, st); string(in.Body) != s {
			t.Fatalf("echo %q: got %q", s, in.Body)
		}
	}
	echo("on the relay")
	id := cl.S.ID

	c, ans := dialRTC(t, cl)
	if len(ans.Nets) == 0 {
		t.Fatal("the answer names no networks")
	}
	// The signalling crossed the relay encrypted: no SDP, no candidate.
	raw := w.sniffed()
	for _, s := range []string{"a=candidate", "ice-ufrag", "fingerprint", "127.0.0.1", "webrtc"} {
		if bytes.Contains(raw, []byte(s)) {
			t.Fatalf("%q crossed the relay in plaintext", s)
		}
	}
	if logs := w.rlog.all(); strings.Contains(logs, "candidate") || strings.Contains(logs, "127.0.0.1:") {
		t.Fatalf("the relay's log names the signalling:\n%s", logs)
	}
	before := len(raw)
	if err := cl.Connect(c); err != nil {
		t.Fatal(err)
	}
	if cl.S.ID != id {
		t.Fatal("the WebRTC path started a new session")
	}
	echo("direct over WebRTC")
	_ = st.Data(false, bytes.Repeat([]byte("x"), 300000))
	if in := next(t, st); len(in.Body) != 300000 {
		t.Fatalf("a big message: %d", len(in.Body))
	}
	if status, body := httpCall(t, cl, "GET", "/agents", nil); status != 200 || !strings.Contains(string(body), secretMarker) {
		t.Fatalf("/agents over WebRTC: %d %s", status, body)
	}
	if after := len(w.sniffed()); after != before {
		t.Fatalf("%d bytes crossed the relay while the session was on WebRTC", after-before)
	}
	testwait.Until(t, "the host to log the path", 5*time.Second, func() bool {
		return regexp.MustCompile(`on the direct path over WebRTC \((loopback|lan|vpn)\)`).MatchString(w.hlog.all())
	})

	// The channel goes (the peer connection closed); a frame is sent
	// meanwhile; the session goes back through the relay with it.
	_ = c.Close()
	testwait.Until(t, "the session to lose the WebRTC path", 0, func() bool { return !cl.S.Attached() })
	_ = st.Data(false, []byte("in between"))
	w.dial(t, cl)
	if cl.S.ID != id {
		t.Fatal("falling back started a new session")
	}
	if in := next(t, st); string(in.Body) != "in between" {
		t.Fatalf("after falling back: %q", in.Body)
	}
	echo("relayed again")

	// And onto WebRTC again (a retry), the same session.
	c2, _ := dialRTC(t, cl)
	if err := cl.Connect(c2); err != nil || cl.S.ID != id {
		t.Fatalf("back onto WebRTC: %v", err)
	}
	echo("direct again")
}

// Only a member gets past the handshake on the data channel, and only the
// member that asked for it: a key not on the list is refused.
func TestRTCMembersOnly(t *testing.T) {
	w := setup(t, rtcLoopback)
	cl := &tunnel.Client{Static: w.phone.kp, HostStatic: w.host.Keys.DHPub()}
	w.dial(t, cl)
	c, _ := dialRTC(t, cl)
	stranger := newDevice(t)
	sc := &tunnel.Client{Static: stranger.kp, HostStatic: w.host.Keys.DHPub()}
	if err := sc.Connect(c); err == nil {
		t.Fatal("a device outside the system got in on a data channel")
	}
	testwait.Until(t, "the host to log the refusal", 5*time.Second, func() bool {
		return strings.Contains(w.hlog.all(), "direct (WebRTC) tunnel handshake failed")
	})
	select {
	case <-c.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("the host kept a refused channel open")
	}
	// The member is still on the relay, unharmed.
	if status, _ := httpCall(t, cl, "GET", "/agents", nil); status != 200 {
		t.Fatalf("/agents after the refusal: %d", status)
	}
}

// Off (serve --webrtc=false): not announced, and offers refused.
func TestRTCOff(t *testing.T) {
	w := setup(t, func(_ *world, l *Link) { l.NoWebRTC = true })
	cl := &tunnel.Client{Static: w.phone.kp, HostStatic: w.host.Keys.DHPub()}
	w.dial(t, cl)
	_, body := httpCall(t, cl, "GET", "/_sys/paths", nil)
	if strings.Contains(string(body), "webrtc") {
		t.Fatalf("an off WebRTC path announced: %s", body)
	}
	b, _ := json.Marshal(rtcpath.Offer{V: 1, SDP: "v=0"})
	if status, _ := httpCall(t, cl, "POST", "/_sys/rtc", b); status != 404 {
		t.Fatalf("an offer to an off path: %d", status)
	}
}
