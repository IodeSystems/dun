package harness

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/oauth"
	"github.com/iodesystems/dun/internal/testwait"
)

// slowDundHarness has two OAuth servers whose dund status call blocks for
// hold (counted in calls), as a slow or unreachable dund does.
func slowDundHarness(t *testing.T, hold time.Duration, calls *atomic.Int32) *Harness {
	t.Helper()
	mk := func(id string) mcpserver.Server {
		return mcpserver.Server{ID: id, URL: "http://127.0.0.1:1/mcp", OAuth: &oauth.Spec{ClientID: "c"}}
	}
	h := newServerHarness(t, mk("a"), mk("b"))
	h.cfg.OAuthBroker = func(ctx context.Context, req oauth.Request) (oauth.Result, error) {
		calls.Add(1)
		select {
		case <-time.After(hold): // testlint:timer the fake auth status's latency, what the benchmark measures
		case <-ctx.Done():
		}
		return oauth.Result{Status: oauth.Status{LoggedIn: true, Fresh: true}}, nil
	}
	return h
}

// authSettled is whether no auth refresh is in flight and n servers' states
// are kept.
func authSettled(h *Harness, n int) bool {
	h.authMu.Lock()
	defer h.authMu.Unlock()
	return len(h.authFlight) == 0 && len(h.authCache) == n
}

// Servers returns within the wait when dund hangs, and the auth column
// fills on a later call; before this it blocked for dund's 2s timeout on
// every call.
func TestServers_AuthDoesNotBlockOnSlowDund(t *testing.T) {
	parallel(t)
	testHome(t)
	var calls atomic.Int32
	h := slowDundHarness(t, 700*time.Millisecond, &calls)
	t0 := time.Now()
	first := h.Servers()
	d := time.Since(t0)
	t.Logf("Servers() with dund blocked 700ms: %v (was ~hold, up to 2s)", d)
	if d > 450*time.Millisecond {
		t.Errorf("Servers took %v", d)
	}
	for _, s := range first {
		if s.Auth != authPending {
			t.Errorf("%s: first call %q", s.ID, s.Auth)
		}
	}
	testwait.Until(t, "the auth refreshes", 0, func() bool { return authSettled(h, 2) })
	for _, s := range h.Servers() {
		if s.Auth != "oauth: logged in" {
			t.Errorf("%s: later call %q", s.ID, s.Auth)
		}
	}
}

// Callers that arrive while a refresh is in flight share it: one dund call
// per server, not one per caller.
func TestServers_AuthRefreshShared(t *testing.T) {
	parallel(t)
	testHome(t)
	var calls atomic.Int32
	h := slowDundHarness(t, 600*time.Millisecond, &calls)
	done := make(chan struct{})
	for range 5 {
		go func() { h.Servers(); done <- struct{}{} }()
	}
	for range 5 {
		<-done
	}
	// The callers' refreshes go on after they return: once none is in
	// flight, every dund call they made is counted.
	testwait.Until(t, "the auth refreshes", 0, func() bool { return authSettled(h, 2) })
	if n := calls.Load(); n != 2 {
		t.Errorf("dund asked %d times for 2 servers by 5 callers", n)
	}
}
