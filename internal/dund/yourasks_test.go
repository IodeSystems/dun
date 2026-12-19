package dund

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

func yoursOn(t *testing.T, svc *Service, from *session, r proto.YoursRecord) []proto.YourAsk {
	t.Helper()
	rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "your_asks", Yours: &r})
	if rep.Error != "" {
		t.Fatalf("your_asks: %s", rep.Error)
	}
	return rep.Yours
}

// The engine records the person's asks with dund; a client lists them and
// the person accepts, drops and reopens them; the record survives a
// restart and a forgotten session; an item on a step blocked on the person
// says it waits on them.
func TestYourAsks_RecordListPersonRestart(t *testing.T) {
	sp := &fakeSpawner{}
	dir := t.TempDir()
	svc, err := New(dir, sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	from, _ := svc.Get(alice, a1)
	m := proto.YourQuote{ID: "m1", At: time.Now(), Text: "why is CI red on dev? and fix it"}
	got := yoursOn(t, svc, from, proto.YoursRecord{Adds: []proto.YourAskAdd{
		{Kind: "question", Words: "why is CI red on dev?", Message: m},
		{Kind: "request", Words: "and fix it", Message: m, From: "#1", DoneWhen: "merged to dev"},
	}})
	if len(got) != 2 || got[0].Session != a1 || got[0].Owner != alice || got[1].From != got[0].ID {
		t.Fatalf("recorded %+v", got)
	}
	q, r := got[0], got[1]
	// The request's step waits on the person: its item says so.
	writePlan(t, ws, a1, "blocked")
	askOn(t, svc, from, answerAsk)
	yoursOn(t, svc, from, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: r.ID, State: "working", Steps: []string{"1"}}}})
	l, err := svc.YourAsks(alice, proto.YourAsks{Op: proto.YoursList})
	if err != nil || len(l.Items) != 2 || l.Items[1].Waiting != "step 1 asks: Which?" {
		t.Fatalf("list %+v %v", l, err)
	}
	if b, _ := svc.YourAsks("bob", proto.YourAsks{Op: proto.YoursList}); len(b.Items) != 0 {
		t.Fatalf("bob sees %+v", b)
	}
	// The engine has no way to the person's operations.
	if rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "your_asks", Yours: &proto.YoursRecord{Sets: []proto.YourAskSet{{ID: q.ID, State: "accepted"}}}}); rep.Error == "" {
		t.Fatal("the engine accepted")
	}
	yoursOn(t, svc, from, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: q.ID, State: "answered", Resolution: "the config watcher restarted the engine"}}})

	// A client inside a session cannot do the person's operations.
	proc := t.TempDir()
	for pid, f := range map[string][2]string{
		"100": {"PATH=/bin\x00DUN_SESSION_TOKEN=tok\x00", "100 (bash) S 1 0"},
		"300": {"PATH=/bin\x00", "300 (dun) S 1 0"},
	} {
		_ = os.MkdirAll(filepath.Join(proc, pid), 0o755)
		_ = os.WriteFile(filepath.Join(proc, pid, "environ"), []byte(f[0]), 0o600)
		_ = os.WriteFile(filepath.Join(proc, pid, "stat"), []byte(f[1]), 0o600)
	}
	old := procRoot
	procRoot = proc
	t.Cleanup(func() { procRoot = old })
	if _, err := svc.YourAsksFrom(alice, 100, proto.YourAsks{Op: proto.YoursAccept, Item: q.ID}); !errors.Is(err, errYoursInSession) {
		t.Fatalf("accepted from inside a session: %v", err)
	}
	if l, _ := svc.YourAsksFrom(alice, 100, proto.YourAsks{Op: proto.YoursList}); len(l.Items) != 2 {
		t.Fatal("a session's client cannot list")
	}
	acc, err := svc.YourAsksFrom(alice, 300, proto.YourAsks{Op: proto.YoursAccept, Item: q.ID})
	if err != nil || acc.Items[0].State != proto.YoursAccepted || acc.Items[0].Archived == nil {
		t.Fatalf("accept %+v %v", acc, err)
	}

	// Reopen tells the session, and wakes it.
	if _, err := svc.YourAsks(alice, proto.YourAsks{Op: proto.YoursReopen, Item: q.ID}); err != nil {
		t.Fatal(err)
	}
	n := waitRecord(t, sp, "waking notice "+a1+": ")
	if !strings.Contains(n, q.ID) || !strings.Contains(n, "reopened by you") || !strings.Contains(n, "dunctl asks set") {
		t.Fatalf("notice %q", n)
	}

	// A restart keeps them; forgetting the session leaves them open.
	svc.Close()
	svc2, err := New(dir, &fakeSpawner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc2.Close)
	if err := svc2.Forget(alice, a1); err != nil {
		t.Fatal(err)
	}
	l2, _ := svc2.YourAsks(alice, proto.YourAsks{Op: proto.YoursList})
	if len(l2.Items) != 2 || l2.Items[0].Archived != nil || l2.Items[1].State != proto.YoursWorking || l2.Items[0].State != proto.YoursHeard {
		t.Fatalf("after a restart and a forget: %+v", l2.Items)
	}
}

// A plan owner a session spawned works its spawner's items: its chain
// names the spawner.
func TestYourAsks_OwnerChain(t *testing.T) {
	svc, err := New(t.TempDir(), &fakeSpawner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	a2, _ := svc.Create(alice, ws, nil, "")
	main, _ := svc.Get(alice, a1)
	owner, _ := svc.Get(alice, a2)
	owner.actMu.Lock()
	owner.spawnedBy = a1
	owner.actMu.Unlock()
	if w := svc.yoursWho(owner, ""); len(w.Chain) != 1 || w.Chain[0] != a1 {
		t.Fatalf("chain %+v", w)
	}
	it := yoursOn(t, svc, main, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: "request", Words: "deploy it", Message: proto.YourQuote{Text: "deploy it"}, DoneWhen: "deployed"}}})[0]
	got := yoursOn(t, svc, owner, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: it.ID, State: "done", Resolution: "deployed", Evidence: []string{"health check 200"}}}})
	if got[0].State != proto.YoursDone {
		t.Fatalf("%+v", got)
	}
	if o := yoursOn(t, svc, owner, proto.YoursRecord{List: true}); len(o) != 1 {
		t.Fatalf("the owner's open items: %+v", o)
	}
}
