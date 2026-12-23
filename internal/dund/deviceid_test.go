package dund

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// A new chat's id made on the device (proto/sessionid.go): the session
// starts under it, the engine told it as a resume of a conversation that
// has no transcript yet.
func TestCreateNamedStartsTheSessionUnderTheDevicesID(t *testing.T) {
	svc, sp, _ := newSvc(t)
	ws := t.TempDir()
	want := proto.NewDeviceSessionID(time.Now())
	id, err := svc.CreateNamed(alice, ws, []string{"--model", "m"}, want)
	if err != nil || id != want {
		t.Fatalf("create: %q %v", id, err)
	}
	if a := sp.spawnArgs(); len(a) != 1 || !slices.Equal(a[0], []string{"--model", "m", "--resume", want}) {
		t.Fatalf("spawn: %v", a)
	}
	ls := svc.List(alice)
	if len(ls) != 1 || ls[0].ID != want || !ls[0].Running {
		t.Fatalf("list: %+v", ls)
	}
	ses, _ := svc.Get(alice, want)
	replay, sub, err := ses.log.Subscribe(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	sub.Close()
	for _, ev := range replay {
		if ev.Type == "history" {
			t.Fatalf("a new session replayed a history: %v", types(replay))
		}
	}
}

func TestCreateNamedRefusesAMalformedID(t *testing.T) {
	svc, sp, _ := newSvc(t)
	ws := t.TempDir()
	for _, id := range []string{
		"x",
		"20261223-101502",          // the engine's own shape: not the device's
		"20261223-101502-2",        // an engine id with its collision counter
		"20261223-101502-12345678", // all digits: never device-made
		"20261223-101502-ABCDEFGH", // upper case
		"20261223-101502-abcdefg",  // seven
		"20261223-101502-abc/efgh",
		"../20261223-101502-abcdefgh",
	} {
		if _, err := svc.CreateNamed(alice, ws, nil, id); err == nil {
			t.Errorf("%q accepted", id)
		}
	}
	if n := len(sp.spawnArgs()); n != 0 {
		t.Errorf("%d engines spawned for refused ids", n)
	}
}

func TestCreateNamedRefusesATakenID(t *testing.T) {
	svc, sp, _ := newSvc(t)
	ws := t.TempDir()
	id := proto.NewDeviceSessionID(time.Now())
	if _, err := svc.CreateNamed(alice, ws, nil, id); err != nil {
		t.Fatal(err)
	}
	// A session dund has, the asker's or anyone's.
	for _, who := range []string{alice, bob} {
		if _, err := svc.CreateNamed(who, ws, nil, id); err != ErrSessionTaken {
			t.Errorf("%s again: %v", who, err)
		}
	}
	// A conversation on disk dund does not hold (stopped, from before it).
	old := proto.NewDeviceSessionID(time.Now().Add(-time.Hour))
	f := harness.SessionFile(ws, old)
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateNamed(alice, ws, nil, old); err != ErrSessionTaken {
		t.Errorf("a transcript's id: %v", err)
	}
	if n := len(sp.spawnArgs()); n != 1 {
		t.Errorf("%d spawns, want the first only", n)
	}
	if !strings.Contains(ErrSessionTaken.Error(), proto.ErrSessionTaken) {
		t.Errorf("the refusal's text %q is not the one clients match", ErrSessionTaken)
	}
}

// Two starts of one id at once (a desk that reloaded as its start ran and
// sent it again): one starts it, the other waits for it and is refused, so
// its client loads the session the first started.
func TestCreateNamedTwiceAtOnceStartsOne(t *testing.T) {
	svc, sp, _ := newSvc(t)
	ws := t.TempDir()
	id := proto.NewDeviceSessionID(time.Now())
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = svc.CreateNamed(alice, ws, nil, id)
		}()
	}
	wg.Wait()
	ok, taken := 0, 0
	for _, err := range errs {
		switch err {
		case nil:
			ok++
		case ErrSessionTaken:
			taken++
		default:
			t.Errorf("start: %v", err)
		}
	}
	if ok != 1 || taken != 1 || len(sp.spawnArgs()) != 1 {
		t.Fatalf("%d started, %d refused, %d spawns", ok, taken, len(sp.spawnArgs()))
	}
	if _, err := svc.Get(alice, id); err != nil {
		t.Fatalf("the session: %v", err)
	}
}

// A message sent as soon as the session is named, while its engine is
// still starting and not reading yet (the desk's queue drains the moment
// session/new answers): delivered once, when the engine listens.
func TestAMessageBeforeTheEngineListensIsDeliveredOnce(t *testing.T) {
	svc, sp, _ := newSvc(t)
	gate, written := make(chan struct{}), make(chan struct{})
	sp.gate, sp.written = gate, written
	id := proto.NewDeviceSessionID(time.Now())
	if _, err := svc.CreateNamed(alice, t.TempDir(), nil, id); err != nil {
		t.Fatal(err)
	}
	ses, _ := svc.Get(alice, id)
	_, sub, _ := ses.log.Subscribe(ses.log.Last(), 100)
	defer sub.Close()
	sent := make(chan error, 1)
	go func() { sent <- ses.send(proto.NewCommand("c1", &proto.User{Content: "typed before it was ready"})) }()
	t.Cleanup(func() {
		select {
		case <-gate:
		default:
			close(gate) // a failed test's held engine, let go for svc.Close
		}
	})
	select {
	case <-written: // dund is handing it to the engine, which does not read yet
	case <-time.After(testwait.Limit):
		t.Fatal("dund wrote nothing to the held engine")
	}
	if r := sp.received(); len(r) != 0 {
		t.Fatalf("the held engine read %v", r)
	}
	close(gate) // it listens now
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	next(t, sub, "done") // the engine records what it read before it answers
	got := 0
	for _, r := range sp.received() {
		if r == "user "+id+": typed before it was ready" {
			got++
		}
	}
	if got != 1 {
		t.Fatalf("delivered %d times: %v", got, sp.received())
	}
	replay, all, err := ses.log.Subscribe(0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	all.Close()
	echoes := 0
	for _, ev := range replay {
		if u, ok := ev.Payload.(*proto.UserEcho); ok && u.Content == "typed before it was ready" {
			echoes++
		}
	}
	if echoes != 1 {
		t.Fatalf("%d echoes in the log", echoes)
	}
}
