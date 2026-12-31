package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/std/testwait"
)

func wsURL(s *httptest.Server, path string) string {
	return "ws" + strings.TrimPrefix(s.URL, "http") + path
}

func TestHostClaimAndDeviceFrames(t *testing.T) {
	s := httptest.NewServer(New(nil))
	defer s.Close()
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	h, err := DialHost(context.Background(), s.URL, key)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if h.Mailbox != acpsys.MailboxID(key.Public().(ed25519.PublicKey)) {
		t.Fatal("the mailbox is not the key's")
	}
	dev, _, err := websocket.DefaultDialer.Dial(wsURL(s, "/relay/dev/"+h.Mailbox), nil)
	if err != nil {
		t.Fatal(err)
	}
	var ch *Channel // the host's end, the tunnel.Conn the Noise tunnel runs over
	ch, err = h.Accept()
	if err != nil {
		t.Fatal(err)
	}
	_ = dev.WriteMessage(websocket.BinaryMessage, []byte("to host"))
	if b, err := ch.ReadMessage(); err != nil || string(b) != "to host" {
		t.Fatalf("%q %v", b, err)
	}
	_ = ch.WriteMessage([]byte("to device"))
	if _, b, err := dev.ReadMessage(); err != nil || string(b) != "to device" {
		t.Fatalf("%q %v", b, err)
	}
	// The device leaving closes the channel at the host.
	_ = dev.Close()
	if _, err := ch.ReadMessage(); err == nil {
		t.Fatal("the channel stayed open")
	}
	// A frame over the cap is refused (the device is dropped).
	dev2, _, _ := websocket.DefaultDialer.Dial(wsURL(s, "/relay/dev/"+h.Mailbox), nil)
	_, _ = h.Accept()
	_ = dev2.WriteMessage(websocket.BinaryMessage, make([]byte, MaxFrame+1))
	_ = dev2.SetReadDeadline(testwait.Deadline(t))
	if _, _, err := dev2.ReadMessage(); err == nil {
		t.Fatal("an oversize frame was accepted")
	}
}

func TestBadClaimRefused(t *testing.T) {
	s := httptest.NewServer(New(nil))
	defer s.Close()
	ws, _, err := websocket.DefaultDialer.Dial(wsURL(s, "/relay/host"), nil)
	if err != nil {
		t.Fatal(err)
	}
	var ch map[string]string
	_ = ws.ReadJSON(&ch)
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	nonce, _ := base64.StdEncoding.DecodeString(ch["nonce"])
	sig := ed25519.Sign(other, append([]byte(ClaimLabel), nonce...)) // not pub's
	_ = ws.WriteJSON(claim{T: "claim", Key: base64.StdEncoding.EncodeToString(pub), Sig: base64.StdEncoding.EncodeToString(sig)})
	var ok map[string]string
	if err := ws.ReadJSON(&ok); err == nil {
		t.Fatalf("a bad claim was answered: %v", ok)
	}
}

func TestOfflineMailboxAndOrigin(t *testing.T) {
	s := httptest.NewServer(New(nil))
	defer s.Close()
	dev, _, err := websocket.DefaultDialer.Dial(wsURL(s, "/relay/dev/"+strings.Repeat("ab", 16)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := dev.ReadMessage(); !websocket.IsCloseError(err, 4404) {
		t.Fatalf("an offline host: %v, want 4404", err)
	}
	_, resp, err := websocket.DefaultDialer.Dial(wsURL(s, "/relay/pair"), http.Header{"Origin": {"https://evil.example"}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("another site's page: %v", err)
	}
}

func TestNameplatesAreLowestFree(t *testing.T) {
	rs := New(nil)
	s := httptest.NewServer(rs)
	defer s.Close()
	alloc := func() (*websocket.Conn, int) {
		ws, _, err := websocket.DefaultDialer.Dial(wsURL(s, "/relay/pair"), nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = ws.WriteJSON(map[string]string{"t": "allocate"})
		var m struct{ N int }
		if err := ws.ReadJSON(&m); err != nil {
			t.Fatal(err)
		}
		return ws, m.N
	}
	a, n1 := alloc()
	_, n2 := alloc()
	if n1 != 1 || n2 != 2 {
		t.Fatalf("%d %d", n1, n2)
	}
	_ = a.Close()
	testwait.Until(t, "the relay to drop nameplate 1", 0, func() bool {
		rs.pairs.mu.Lock()
		defer rs.pairs.mu.Unlock()
		return rs.pairs.open[1] == nil
	})
	if _, n := alloc(); n != 1 {
		t.Fatalf("a freed nameplate is not reused: %d", n)
	}
}

// A nameplate waiting for its other side is pinged, so a proxy that cuts
// idle WebSockets (hz: 50 s) does not drop the code while a person types
// it on the other machine.
func TestAWaitingNameplateIsPinged(t *testing.T) {
	rs := New(nil)
	rs.pingEvery = 20 * time.Millisecond
	s := httptest.NewServer(rs)
	defer s.Close()
	ws, _, err := websocket.DefaultDialer.Dial(wsURL(s, "/relay/pair"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	pings := make(chan struct{}, 8)
	ws.SetPingHandler(func(string) error {
		select {
		case pings <- struct{}{}:
		default:
		}
		return ws.WriteControl(websocket.PongMessage, nil, time.Now().Add(time.Second))
	})
	_ = ws.WriteJSON(map[string]string{"t": "allocate"})
	var m struct{ N int }
	if err := ws.ReadJSON(&m); err != nil || m.N == 0 {
		t.Fatalf("allocate: %v %+v", err, m)
	}
	go func() {
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}()
	testwait.Recv(t, "a ping on the waiting nameplate", 0, pings)
	testwait.Recv(t, "a second ping", 0, pings)
}

// A host's link that ends right after its last frames (a removed host:
// the answer, then the session's close) still gets them to the device:
// the relay writes what was queued, then drops the device's connection
// without a close frame, as for any host gone.
func TestHostGoneDeliversItsLastFrames(t *testing.T) {
	s := httptest.NewServer(New(nil))
	defer s.Close()
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	h, err := DialHost(context.Background(), s.URL, key)
	if err != nil {
		t.Fatal(err)
	}
	dev, _, err := websocket.DefaultDialer.Dial(wsURL(s, "/relay/dev/"+h.Mailbox), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	ch, err := h.Accept()
	if err != nil {
		t.Fatal(err)
	}
	const n = 32
	frame := make([]byte, 16<<10)
	for i := range n {
		frame[0] = byte(i)
		if err := ch.WriteMessage(frame); err != nil {
			t.Fatal(err)
		}
	}
	_ = h.Close()
	_ = dev.SetReadDeadline(testwait.Deadline(t))
	for i := range n {
		_, b, err := dev.ReadMessage()
		if err != nil {
			t.Fatalf("frame %d of %d: %v", i, n, err)
		}
		if b[0] != byte(i) {
			t.Fatalf("frame %d came as %d", i, b[0])
		}
	}
	_, _, err = dev.ReadMessage()
	if !websocket.IsCloseError(err, websocket.CloseAbnormalClosure) {
		t.Fatalf("after the frames: %v, want the connection dropped (1006)", err)
	}
}
