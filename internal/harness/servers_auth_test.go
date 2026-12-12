package harness

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/oauth"
	"github.com/iodesystems/dun/internal/testwait"
)

// slowSource is a login whose Status is slow, as dund's is when it is slow:
// it answers when release is closed, or (release nil) after d.
type slowSource struct {
	oauth.Source
	d       time.Duration
	release <-chan struct{}
	calls   *atomic.Int32
	started chan struct{}
}

func (s slowSource) Status() oauth.Status {
	s.calls.Add(1)
	select {
	case s.started <- struct{}{}:
	default:
	}
	if s.release != nil {
		<-s.release
	} else {
		time.Sleep(s.d) // BenchmarkBareMCP: dund's latency is what it times
	}
	return oauth.Status{LoggedIn: true}
}

// authHarness has n OAuth servers whose auth state takes d each.
func authHarness(t testing.TB, n int, d time.Duration) (*Harness, *atomic.Int32, chan struct{}) {
	return authHarnessGated(t, n, d, nil)
}

// authHarnessGated is authHarness whose auth states answer when release
// is closed.
func authHarnessGated(t testing.TB, n int, d time.Duration, release <-chan struct{}) (*Harness, *atomic.Int32, chan struct{}) {
	t.Helper()
	h := &Harness{mgr: mcpmgr.NewManager(), lastErr: map[string]string{}, lastStart: map[string]time.Duration{},
		oauth: map[string]oauthEntry{}}
	t.Cleanup(h.mgr.Close)
	calls, started := new(atomic.Int32), make(chan struct{}, n)
	for i := 0; i < n; i++ {
		spec := oauth.Spec{ClientID: "c"}
		s := mcpserver.Server{ID: fmt.Sprintf("s%d", i), URL: "http://127.0.0.1:1/mcp", OAuth: &spec}
		h.specs = append(h.specs, s)
		h.oauth[s.ID] = oauthEntry{url: s.URL, spec: spec, src: slowSource{d: d, release: release, calls: calls, started: started}}
	}
	return h, calls, started
}

// A /mcp asks for the list several times (the listing, the server event, the
// command list, the slash count): the servers' auth state is asked once each,
// at the same time, and srvMu is free while it is.
func TestServersAuth_OncePerServerConcurrentUnlocked(t *testing.T) {
	parallel(t)
	const n = 4
	release := make(chan struct{})
	h, calls, started := authHarnessGated(t, n, 0, release)

	done := make(chan []ServerState, 1)
	go func() { done <- h.Servers() }()
	// Every Status is in flight at once: none answers until release, so
	// asked one after the other only the first would start.
	for i := 0; i < n; i++ {
		testwait.Recv(t, fmt.Sprintf("auth state %d of %d asked while the others are in flight", i+1, n), 10*time.Second, started)
	}
	lock := make(chan struct{})
	go func() { h.HasOAuth("s0"); close(lock) }() // takes srvMu
	select {
	case <-lock:
	case <-time.After(10 * time.Second):
		t.Error("srvMu is held while the auth state is asked")
	}
	close(release)
	got := testwait.Recv(t, "Servers to return", 10*time.Second, done)
	t1 := time.Now()
	for i := 0; i < 3; i++ {
		h.Servers()
	}
	if el := time.Since(t1); el > authWait {
		t.Errorf("three more Servers() took %v: they waited, not served what was kept", el)
	}
	if c := calls.Load(); c != n {
		t.Errorf("auth states asked %d times, want %d (one per server)", c, n)
	}
	for _, st := range got {
		if st.Auth == "" {
			t.Errorf("%s: no auth state", st.ID)
		}
	}
	// A login drops what is kept.
	h.forgetAuth()
	h.Servers()
	if c := calls.Load(); c != 2*n {
		t.Errorf("after forgetAuth: %d asks, want %d", c, 2*n)
	}
}

// BenchmarkBareMCP times what a bare /mcp asks of the harness: four Servers()
// calls over four OAuth servers whose auth state takes 200 ms each.
func BenchmarkBareMCP(b *testing.B) {
	for b.Loop() {
		h, _, _ := authHarness(b, 4, 200*time.Millisecond)
		for i := 0; i < 4; i++ {
			h.Servers()
		}
	}
}
