package hostlink

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/tunnel"
)

type fakeKeypart struct {
	mu                          sync.Mutex
	peer                        []byte
	origin, method, route, body string
}

func (f *fakeKeypart) Serve(_ context.Context, peer []byte, origin, method, route string, body []byte) (int, any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.peer, f.origin, f.method, f.route, f.body = peer, origin, method, route, string(body)
	return 201, map[string]string{"wrap": "secret-wrap"}
}

// A device's keypart call: the envelope unwrapped, the tunnel's key as the
// device, and nothing of it recorded (a split carries part 1).
func TestKeypartIsServedInsideTheTunnelUnrecorded(t *testing.T) {
	kp := &fakeKeypart{}
	var mu sync.Mutex
	var rec bytes.Buffer
	w := setup(t, func(_ *world, l *Link) {
		l.Keypart = kp
		l.Record = func(kind string, b []byte) { mu.Lock(); rec.WriteString(kind + " " + string(b) + "\n"); mu.Unlock() }
	})
	cl := &tunnel.Client{Static: w.phone.kp, HostStatic: w.host.Keys.DHPub()}
	w.dial(t, cl)
	b, _ := json.Marshal(map[string]any{"origin": "http://x.localhost:7477", "in": map[string]string{"part1": "secret-part"}})
	status, body := httpCall(t, cl, "POST", "/_sys/keypart/split", b)
	if status != 201 || !strings.Contains(string(body), "secret-wrap") {
		t.Fatalf("%d %s", status, body)
	}
	kp.mu.Lock()
	if !bytes.Equal(kp.peer, w.phone.kp.Public) || kp.origin != "http://x.localhost:7477" || kp.method != "POST" || kp.route != "/split" || kp.body != `{"part1":"secret-part"}` {
		t.Fatalf("served %+v", kp)
	}
	kp.mu.Unlock()
	b, _ = json.Marshal(map[string]any{"method": "GET", "origin": "o"})
	if status, _ := httpCall(t, cl, "POST", "/_sys/keypart/keys", b); status != 201 || kp.method != "GET" || kp.route != "/keys" {
		t.Fatalf("GET: %d %+v", status, kp)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Contains(rec.String(), "secret") {
		t.Fatalf("recorded: %s", rec.String())
	}
}
