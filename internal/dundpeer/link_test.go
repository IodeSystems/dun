package dundpeer

import (
	"crypto/ed25519"
	"strings"
	"testing"
	"time"
)

// A request handled before the peer's hello (each is answered on its own
// goroutine) waits for that hello instead of being refused; with no hello
// it is refused once helloWait passes.
func TestRequestWaitsForHello(t *testing.T) {
	d := newDund(t, "anvil")
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	l := newLink(d.m, pub, []byte("sid"), []byte("peer"))
	// The hello comes late: a peer's, 50ms after the request.
	late := time.AfterFunc(50*time.Millisecond, func() { l.setHello(d.m.hello()) })
	defer late.Stop()
	if _, err := l.handle(Envelope{Type: ReqPing}); err != nil {
		t.Fatalf("ping before hello: %v", err)
	}

	old := helloWait
	helloWait = 20 * time.Millisecond
	defer func() { helloWait = old }()
	l2 := newLink(d.m, pub, []byte("sid2"), []byte("peer2"))
	if _, err := l2.handle(Envelope{Type: ReqPing}); err == nil || !strings.Contains(err.Error(), "hello first") {
		t.Fatalf("ping with no hello: %v", err)
	}
}
