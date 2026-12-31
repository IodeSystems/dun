package dund

import (
	"sync/atomic"
	"testing"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/std/testwait"
)

// holdSpawner is fakeSpawner whose spawns, once held, wait for release:
// a slow process start or link handshake. in gets one value per held
// spawn as it begins.
type holdSpawner struct {
	*fakeSpawner
	held    atomic.Bool
	in      chan struct{}
	release chan struct{}
}

func (h *holdSpawner) Spawn(workspace string, args []string) (Engine, error) {
	if h.held.Load() {
		h.in <- struct{}{}
		<-h.release
	}
	return h.fakeSpawner.Spawn(workspace, args)
}

// newHeldStart is a session whose engine was stopped, and a start of it
// held in its spawn; done gets the start's error once the test releases
// it (close(h.release)).
func newHeldStart(t *testing.T) (*Service, *holdSpawner, *session, chan error) {
	t.Helper()
	h := &holdSpawner{fakeSpawner: &fakeSpawner{}, in: make(chan struct{}, 4), release: make(chan struct{})}
	svc, err := New(t.TempDir(), h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ses, _ := svc.Get(alice, id)
	ses.stop()
	h.held.Store(true)
	done := make(chan error, 1)
	go func() { done <- ses.ensureRunning() }()
	testwait.Recv(t, "the spawn under way", 0, h.in)
	t.Cleanup(func() {
		select {
		case <-h.release:
		default:
			close(h.release)
		}
	})
	return svc, h, ses, done
}

// One slow spawn holds no lock of its session: the plans loop's look at
// every session (OwnersNow), a list and a send's check answer while it
// runs (aw4 i_1mb406t6628cp9t1q4nanw). Before, start held mu across
// spawnEngine and each of them waited for the spawn.
func TestStart_ASlowSpawnHoldsNoLock(t *testing.T) {
	svc, h, ses, done := newHeldStart(t)
	looked := make(chan bool, 1)
	go func() {
		_ = planHost{svc}.OwnersNow()
		_ = svc.List(alice)
		looked <- ses.loaded()
	}()
	if testwait.Recv(t, "the looks during the spawn", 0, looked) {
		t.Fatal("loaded while its engine is still spawning")
	}
	close(h.release)
	if err := testwait.Recv(t, "the start", 0, done); err != nil {
		t.Fatal(err)
	}
	if !ses.loaded() {
		t.Fatal("not running after the start")
	}
}

// A second start during the spawn waits for the first: one engine.
func TestStart_ASecondStartWaitsForTheFirst(t *testing.T) {
	_, h, ses, done := newHeldStart(t)
	before := spawnsOf(h.fakeSpawner, ses.id)
	second := make(chan error, 1)
	go func() { second <- ses.ensureRunning() }()
	close(h.release)
	if err := testwait.Recv(t, "the first start", 0, done); err != nil {
		t.Fatal(err)
	}
	if err := testwait.Recv(t, "the second start", 0, second); err != nil {
		t.Fatal(err)
	}
	if n := spawnsOf(h.fakeSpawner, ses.id) - before; n != 1 {
		t.Fatalf("%d spawns, want 1", n)
	}
}

// The person's Stop during the spawn stops the engine the start makes,
// and the session says it was the person's (personStopped survives the
// attach).
func TestStart_TheStopDuringTheSpawnStopsItsEngine(t *testing.T) {
	svc, h, ses, done := newHeldStart(t)
	stopped := make(chan error, 1)
	go func() { stopped <- svc.StopEngine(alice, ses.id) }()
	close(h.release)
	if err := testwait.Recv(t, "the start", 0, done); err != nil {
		t.Fatal(err)
	}
	if err := testwait.Recv(t, "the stop", 0, stopped); err != nil {
		t.Fatal(err)
	}
	ses.mu.Lock()
	run, person := ses.running, ses.personStopped
	ses.mu.Unlock()
	if run || !person {
		t.Fatalf("running %v, personStopped %v; want stopped by the person", run, person)
	}
}

// Stop all's two steps on a child during its spawn: the mark pauses it
// and counts the start under way as running, and the stop ends the
// engine the start makes (i_1mb28eay6bqd6gd6tnn2zn's shape).
func TestStart_StopAllDuringTheSpawnStopsItsEngine(t *testing.T) {
	svc, h, ses, done := newHeldStart(t)
	stopped := make(chan struct{}, 1)
	go func() {
		svc.markStopped(ses)
		svc.stopMarked(ses, "root", true)
		stopped <- struct{}{}
	}()
	close(h.release)
	if err := testwait.Recv(t, "the start", 0, done); err != nil {
		t.Fatal(err)
	}
	testwait.Recv(t, "Stop all", 0, stopped)
	ses.mu.Lock()
	run := ses.running
	ses.mu.Unlock()
	ses.actMu.Lock()
	paused := ses.spend.Paused
	ses.actMu.Unlock()
	if run || paused != plansvc.PausedStopped {
		t.Fatalf("running %v, paused %q; want stopped and paused", run, paused)
	}
}
