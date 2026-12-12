package dund

import (
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/internal/vclock"
)

// watched runs a Watchdog on a fake clock with probe, and returns the clock,
// the probes' results as they are recorded, and the wedge reasons.
func watched(t *testing.T, probe func() error) (*vclock.Fake, chan error, chan string) {
	t.Helper()
	clk := vclock.NewFake(time.Unix(1_800_000_000, 0))
	results, wedges := make(chan error, 64), make(chan string, 4)
	w := &Watchdog{Every: 10 * time.Second, Limit: 60 * time.Second, Clock: clk, Probe: probe,
		Wedged: func(why string) { wedges <- why }, probed: func(err error) { results <- err }}
	t.Cleanup(w.Start())
	return clk, results, wedges
}

// A dund that answers is left alone, however long it runs.
func TestWatchdogQuietWhileAnswered(t *testing.T) {
	clk, results, wedges := watched(t, func() error { return nil })
	for i := 0; i < 30; i++ { // 5 minutes
		clk.Advance(10 * time.Second)
		if err := testwait.Recv(t, "a probe", 5*time.Second, results); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case why := <-wedges:
		t.Fatalf("wedged while answering: %s", why)
	default:
	}
}

// A probe that never comes back (the 2026-12-11 hang: the socket accepted
// and nothing answered) wedges at the limit, not before, and once.
func TestWatchdogFiresWhenTheProbeHangs(t *testing.T) {
	hang := make(chan struct{})
	t.Cleanup(func() { close(hang) })
	clk, _, wedges := watched(t, func() error { <-hang; return nil })
	clk.Advance(10 * time.Second) // the first probe starts here, and hangs
	clk.Advance(59 * time.Second)
	select {
	case why := <-wedges:
		t.Fatalf("wedged before the limit: %s", why)
	default:
	}
	clk.Advance(10 * time.Second)
	why := testwait.Recv(t, "the wedge", 5*time.Second, wedges)
	if !strings.Contains(why, "no answer from dund's own socket for 1m") {
		t.Errorf("reason: %q", why)
	}
	clk.Advance(10 * time.Minute)
	select {
	case why := <-wedges:
		t.Fatalf("wedged twice: %s", why)
	default:
	}
}

// Probes that fail fast (the socket gone, another dund answering) count
// from the first failure; one answer in between starts the count again.
func TestWatchdogFailuresCountFromTheFirst(t *testing.T) {
	fail := errors.New("dial unix x.sock: connect: no such file or directory")
	answer := true
	clk, results, wedges := watched(t, func() error {
		if answer {
			return nil
		}
		return fail
	})
	step := func() error {
		clk.Advance(10 * time.Second)
		return testwait.Recv(t, "a probe", 5*time.Second, results)
	}
	answer = false
	for i := 0; i < 5; i++ { // failing 10s .. 50s
		if step() == nil {
			t.Fatal("the probe answered")
		}
	}
	answer = true
	if step() != nil { // 60s: an answer
		t.Fatal("the probe failed")
	}
	answer = false
	for i := 0; i < 6; i++ { // 70s .. 120s: 50s of failures
		step()
	}
	select {
	case why := <-wedges:
		t.Fatalf("an answer did not restart the count: %s", why)
	default:
	}
	clk.Advance(10 * time.Second) // 130s: 60s since the first failure after it
	why := testwait.Recv(t, "the wedge", 5*time.Second, wedges)
	if !strings.Contains(why, "no such file") || !strings.Contains(why, "last answered") {
		t.Errorf("reason: %q", why)
	}
}

// SelfProbe is answered by a dund that serves, also while one session's
// lock is held: hello says busy then (HelloBusy), rather than wait with it.
func TestSelfProbe(t *testing.T) {
	svc, _, _ := newSvc(t)
	sock, _ := serve(t, svc)
	if err := SelfProbe(sock, 5*time.Second)(); err != nil {
		t.Fatalf("a serving dund: %v", err)
	}
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ses, err := svc.Get(alice, id)
	if err != nil {
		t.Fatal(err)
	}
	ses.mu.Lock()
	r, err := ProbeHello(sock, 5*time.Second)
	ses.mu.Unlock()
	if err != nil || !r.Busy {
		t.Fatalf("a held session lock: %+v, %v", r, err)
	}
	if r.PID == 0 || r.Started == "" {
		t.Errorf("hello names no process: %+v", r)
	}
	if err := SelfProbe(filepath.Join(t.TempDir(), "gone.sock"), time.Second)(); err == nil {
		t.Fatal("a socket that is gone answered")
	}
	// A listener that accepts and says nothing: no answer.
	mute := filepath.Join(t.TempDir(), "mute.sock")
	ln, err := net.Listen("unix", mute)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := SelfProbe(mute, 300*time.Millisecond)(); err == nil {
		t.Fatal("a mute listener answered")
	}
}
