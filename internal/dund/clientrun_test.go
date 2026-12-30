package dund

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// fakeEnvEngineEnv makes the test binary an engine that names its session
// and says DUND_TEST_VAR, DUN_SESSION_TOKEN and proto.ClientRunEnv from its environment, then
// reads its input until a stop (TestMain).
const fakeEnvEngineEnv = "DUND_FAKE_ENV_ENGINE"

func fakeEnvEngine() {
	enc := json.NewEncoder(os.Stdout)
	emit := func(p any) { _ = enc.Encode(proto.NewEvent(p)) }
	emit(&proto.Session{ID: "env-" + strconv.Itoa(os.Getpid())})
	emit(&proto.Ready{})
	emit(&proto.Message{Role: "assistant", Content: "DUND_TEST_VAR=" + os.Getenv("DUND_TEST_VAR") +
		" DUN_SESSION_TOKEN=" + os.Getenv("DUN_SESSION_TOKEN") + " " + proto.ClientRunEnv + "=" + os.Getenv(proto.ClientRunEnv)})
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		if strings.Contains(sc.Text(), `"type":"stop"`) {
			return
		}
	}
}

func countType(evs []proto.Event, typ string) int {
	n := 0
	for _, ev := range evs {
		if ev.Type == typ {
			n++
		}
	}
	return n
}

// A Create's Env and Exe from a local client of dund's uid: the engine is
// Exe (not dund's own binary, which here does not exist) in Env, less the
// session markers of the client's own session. Not in the registry: values
// may hold keys.
func TestClientRun_EngineGetsTheClientsEnvAndExe(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	svc, err := New(dir, ExecSpawner{Bin: filepath.Join(t.TempDir(), "no-dun")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	env := append(os.Environ(), fakeEnvEngineEnv+"=1", "DUND_TEST_VAR=from-the-client", "DUN_SESSION_TOKEN=the-clients-own", proto.ClientRunEnv+"=0")
	id, _, err := svc.CreateClient(alice, caller{sameUser: true}, proto.Create{Workspace: t.TempDir(), Env: env, Exe: exe, ClientOwned: true})
	if err != nil {
		t.Fatal(err)
	}
	ses, err := svc.Get(alice, id)
	if err != nil {
		t.Fatal(err)
	}
	want := "DUND_TEST_VAR=from-the-client DUN_SESSION_TOKEN= " + proto.ClientRunEnv + "=1" // dund's, from ClientOwned
	testwait.Until(t, "the engine's word on its env", 0, func() bool {
		return slices.ContainsFunc(logEvents(t, ses), func(ev proto.Event) bool {
			m, ok := ev.Payload.(*proto.Message)
			return ok && m.Content == want
		})
	})
	b, _ := os.ReadFile(filepath.Join(dir, "sessions.json"))
	if strings.Contains(string(b), id) || strings.Contains(string(b), "from-the-client") {
		t.Fatalf("the registry has the client-run session: %s", b)
	}
}

// serveSvc serves svc on a unix socket and returns its path.
func serveSvc(t *testing.T, svc *Service) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "dund.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go NewServer(svc, UnixPeer).Serve(ln)
	return sock
}

// A peer of another uid (the peer credentials, faked) is refused its Env
// and Exe, and told why; the refusal names no value. Its plain Create is
// taken.
func TestClientRun_EnvFromAnotherUserIsRefused(t *testing.T) {
	old := dundUID
	dundUID = os.Getuid() + 1
	t.Cleanup(func() { dundUID = old })
	svc, _, _ := newSvc(t)
	a := dial(t, serveSvc(t, svc))
	ws := t.TempDir()
	a.send("c1", "", &proto.Create{Workspace: ws, Env: []string{"DUN_LLM_KEY=sk-secret"}, ClientOwned: true})
	ack := a.until(ackOf("c1")).Payload.(*proto.Ack)
	if !strings.Contains(ack.Error, "dund's own user") || strings.Contains(ack.Error, "sk-secret") {
		t.Fatalf("ack: %+v", ack)
	}
	a.send("c2", "", &proto.Create{Workspace: ws, Exe: "/bin/sh"})
	if ack := a.until(ackOf("c2")).Payload.(*proto.Ack); !strings.Contains(ack.Error, "dund's own user") {
		t.Fatalf("ack: %+v", ack)
	}
	a.send("c3", "", &proto.Create{Workspace: ws, ClientOwned: true})
	if ev := a.until(ackOf("c3")); ev.Payload.(*proto.Ack).Error != "" || ev.Session == "" {
		t.Fatalf("plain create: %+v", ev)
	}
}

// The hello says the capability: a newer client falls back on an older
// dund by it.
func TestClientRun_HelloSaysTheCapability(t *testing.T) {
	svc, _, _ := newSvc(t)
	a := dial(t, serveSvc(t, svc))
	a.send("h", "", &proto.Hello{Version: "test"})
	r := a.until(typed("hello")).Payload.(*proto.HelloReply)
	if !slices.Contains(r.Caps, proto.CapClientRun) {
		t.Fatalf("caps: %q", r.Caps)
	}
}

// A client-owned session's client goes, with a child running and one
// queued (agents.max 1): the running child gets its stop-all and is
// stopped, the queued one is marked stopped and never starts, the
// session's engine is stopped and it leaves the registry. Nothing starts
// any of them again.
func TestClientRun_ConnectionDropStopsTheTree(t *testing.T) {
	briefCaps(t, 16, 1)
	svc, sp, _ := newSvc(t)
	a := dial(t, serveSvc(t, svc))
	a.send("c1", "", &proto.Create{Workspace: t.TempDir(), ClientOwned: true})
	ack := a.until(ackOf("c1"))
	if ack.Payload.(*proto.Ack).Error != "" {
		t.Fatalf("create: %+v", ack.Payload)
	}
	id := ack.Session
	who := "unix:" + strconv.Itoa(os.Getuid())
	root, err := svc.Get(who, id)
	if err != nil {
		t.Fatal(err)
	}
	if got := sp.clientEngines(); len(got) != 1 || got[0].Exe != "" || !slices.Equal(got[0].Env, append(os.Environ(), proto.ClientRunEnv+"=1")) {
		t.Fatalf("client engines: %d, not one with dund's env plus %s=1", len(got), proto.ClientRunEnv) // no env values in the log
	}
	run := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"})
	testwait.Until(t, "the first child's turn", 0, func() bool { return briefStarted(sp, run.ID, "slow") })
	queued := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "later"})
	if !svc.planQueued(queued.ID) {
		t.Fatalf("the second child does not wait for a slot")
	}
	a.c.Close()
	testwait.Until(t, "the session's end", 0, func() bool {
		_, err := svc.Get(who, id)
		return errors.Is(err, ErrNoSession)
	})
	got := sp.received()
	for _, want := range []string{"control " + run.ID + ": stop-all tree ", "stop " + run.ID, "control " + id + ": stop-all tree ", "stop " + id} {
		if !slices.ContainsFunc(got, func(r string) bool { return strings.HasPrefix(r, want) }) {
			t.Fatalf("no %q in %q", want, got)
		}
	}
	if slices.ContainsFunc(got, func(r string) bool { return strings.HasPrefix(r, "user "+queued.ID+":") }) {
		t.Fatalf("the queued child started: %q", got)
	}
	q, _ := svc.Get(who, queued.ID)
	if q == nil || !stoppedMark(svc, q) || svc.planQueued(queued.ID) {
		t.Fatalf("the queued child is not stopped and out of the queue")
	}
	if err := root.ensureRunning(); !errors.Is(err, errClientEnded) {
		t.Fatalf("a start of the ended session: %v", err)
	}
	if rep := svc.peerOp(root, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{Brief: "x", Folder: root.workspace}}); !strings.Contains(rep.Error, "ended with its client") {
		t.Fatalf("a spawn by the ended session: %+v", rep)
	}
	b, _ := os.ReadFile(svc.registryPath())
	if strings.Contains(string(b), `"id": "`+id+`"`) {
		t.Fatalf("the registry keeps the client-owned session: %s", b)
	}
}

// Tree settled fires once, after the last child's report is read by the
// session's engine, never before: with the session's turn over and the
// child's turn over, the report written but its turn not begun holds it.
func TestClientRun_TreeSettledOnceAfterTheLastReport(t *testing.T) {
	briefCaps(t, 16, 4)
	sp := &fakeSpawner{}
	sp.peerTurns.Store(true)
	gate := make(chan struct{})
	sp.peerGate = gate
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	t.Cleanup(func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	})
	id, _, err := svc.CreateClient(alice, caller{}, proto.Create{Workspace: t.TempDir(), ClientOwned: true})
	if err != nil {
		t.Fatal(err)
	}
	root, _ := svc.Get(alice, id)
	say := func(to, text string) {
		t.Helper()
		if err := svc.Send(alice, to, proto.NewCommand("", &proto.User{Content: text})); err != nil {
			t.Fatal(err)
		}
	}
	// finish ends a slow turn by a control: no message is written that a
	// later turn would read (plansvc.Activity).
	finish := func(to string) {
		t.Helper()
		if err := svc.Send(alice, to, proto.NewCommand("", &proto.ControlCmd{ID: "finish"})); err != nil {
			t.Fatal(err)
		}
	}
	settled := func() int { return countType(logEvents(t, root), "tree_settled") }
	say(id, "slow")
	waitRecord(t, sp, "user "+id+": slow")
	child := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"})
	testwait.Until(t, "the child's turn", 0, func() bool { return briefStarted(sp, child.ID, "slow") })
	finish(id)
	testwait.Until(t, "the session's turn's end", 0, func() bool { return !root.busy() })
	if n := settled(); n != 0 {
		t.Fatalf("settled with its child running: %d", n)
	}
	cs, _ := svc.Get(alice, child.ID)
	finish(child.ID)
	testwait.Until(t, "the child's turn's end", 0, func() bool { return !cs.busy() })
	waitRecord(t, sp, "peer "+id+": from ") // the report is in the session's engine, its turn held
	if n := settled(); n != 0 {
		t.Fatalf("settled with the report unread: %d", n)
	}
	close(gate)
	testwait.Until(t, "tree settled", 0, func() bool { return settled() == 1 })
	svc.settleLook(cs) // another look at a settled tree sends nothing
	if n := settled(); n != 1 {
		t.Fatalf("tree_settled sent %d times", n)
	}
}

// insideProc points procRoot at a /proc where pid 5000 (a client) is the
// child of 4500 (a shell), the child of engine; 7000 is engine's child
// with no session marker in its environment (a hook, env -i); 6000 is a
// process out of the tree whose environment names session named.
func insideProc(t *testing.T, engine int, named string) {
	t.Helper()
	proc := t.TempDir()
	for pid, f := range map[string][2]string{
		"5000": {"PATH=/bin\x00", "5000 (dun) S 4500 0"},
		"4500": {"PATH=/bin\x00DUN_SESSION_TOKEN=tok\x00", "4500 (bash) S " + strconv.Itoa(engine) + " 0"},
		"6000": {"PATH=/bin\x00DUN_SESSION=" + named + "\x00", "6000 (dun) S 1 0"},
		"7000": {"", "7000 (dun) S " + strconv.Itoa(engine) + " 0"},
	} {
		_ = os.MkdirAll(filepath.Join(proc, pid), 0o755)
		_ = os.WriteFile(filepath.Join(proc, pid, "environ"), []byte(f[0]), 0o600)
		_ = os.WriteFile(filepath.Join(proc, pid, "stat"), []byte(f[1]), 0o600)
	}
	old := procRoot
	procRoot = proc
	t.Cleanup(func() { procRoot = old })
}

// A Create from a process whose ancestry is a session's engine is that
// session's spawn: SpawnedBy it, its grant clamped to the session's (a
// looser sandbox asked gets the session's), in the queue. So is one from
// a process out of the tree whose environment names the session. Never a
// root with the person's grant; an id of the client's is refused. A
// client-owned Create (dun -p) from any of them is refused with
// proto.ErrClientRunNested, whatever its own environment says: the client
// runs standalone.
func TestClientRun_CreateFromInsideASessionIsItsSpawn(t *testing.T) {
	sp := &fakeSpawner{pidBase: 4000}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	rootID, err := svc.Create(alice, t.TempDir(), []string{"--sandbox", "balanced"}, "")
	if err != nil {
		t.Fatal(err)
	}
	root, _ := svc.Get(alice, rootID)
	root.mu.Lock()
	pid := root.eng.(pider).PID()
	root.mu.Unlock()
	insideProc(t, pid, rootID)
	for _, from := range []int{5000, 6000, 7000} {
		if _, _, err := svc.CreateClient(alice, caller{pid: from}, proto.Create{Workspace: t.TempDir(), ClientOwned: true}); err == nil || err.Error() != proto.ErrClientRunNested {
			t.Fatalf("a client run from %d inside a session: %v", from, err)
		}
		id, _, err := svc.CreateClient(alice, caller{pid: from}, proto.Create{Workspace: t.TempDir(), Args: []string{"--sandbox", "open"}})
		if err != nil {
			t.Fatalf("from %d: %v", from, err)
		}
		ses, _ := svc.Get(alice, id)
		ses.actMu.Lock()
		by, g, owner := ses.spawnedBy, ses.grant, ses.inQueue()
		ses.actMu.Unlock()
		if by != rootID || g == nil || g.Sandbox != refOf(t, "balanced") || !owner {
			t.Fatalf("from %d: spawned by %q, grant %+v, in the queue %v", from, by, g, owner)
		}
		if ses.loaded() {
			t.Fatalf("from %d: its engine started before its client's message", from)
		}
	}
	if _, _, err := svc.CreateClient(alice, caller{pid: 5000}, proto.Create{Workspace: t.TempDir(), ID: proto.NewDeviceSessionID(time.Now())}); err == nil {
		t.Fatalf("a client's id from inside a session was taken")
	}
	if id, _, err := svc.CreateClient(alice, caller{pid: 4999}, proto.Create{Workspace: t.TempDir()}); err != nil {
		t.Fatal(err)
	} else if ses, _ := svc.Get(alice, id); ses.spawner() != "" {
		t.Fatalf("a process outside any session got a spawn of %q", ses.spawner())
	}
}

// The owning connection's Leave ends a client-owned session and its tree
// before its ack: when the ack comes the session is gone (a resume right
// after finds it closed) and its child is stopped.
func TestClientRun_LeaveAcksAfterTheSessionEnded(t *testing.T) {
	briefCaps(t, 16, 1)
	svc, sp, _ := newSvc(t)
	a := dial(t, serveSvc(t, svc))
	a.send("c1", "", &proto.Create{Workspace: t.TempDir(), ClientOwned: true})
	id := a.until(ackOf("c1")).Session
	who := "unix:" + strconv.Itoa(os.Getuid())
	root, err := svc.Get(who, id)
	if err != nil {
		t.Fatal(err)
	}
	run := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"})
	testwait.Until(t, "the child's turn", 0, func() bool { return briefStarted(sp, run.ID, "slow") })
	a.send("l1", id, &proto.Leave{})
	if ack := a.until(ackOf("l1")).Payload.(*proto.Ack); ack.Error != "" {
		t.Fatalf("leave: %+v", ack)
	}
	if _, err := svc.Get(who, id); !errors.Is(err, ErrNoSession) {
		t.Fatalf("the session outlived its leave's ack: %v", err)
	}
	if c, _ := svc.Get(who, run.ID); c == nil || !stoppedMark(svc, c) {
		t.Fatal("the child is not stopped at the leave's ack")
	}
}

// A move to a new engine says so in its stopping (EngineState.Move): a
// client-run `dun -p` reads it as no exit.
func TestClientRun_AMoveSaysItIsOne(t *testing.T) {
	svc, _, _ := newSvc(t)
	id, _ := svc.Create(alice, t.TempDir(), nil, "")
	ses, _ := svc.Get(alice, id)
	if err := ses.ensureRunning(); err != nil {
		t.Fatal(err)
	}
	if err := ses.moveEngine("a test's move"); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(logEvents(t, ses), func(ev proto.Event) bool {
		st, ok := ev.Payload.(*proto.EngineState)
		return ok && st.State == "stopping" && st.Move
	}) {
		t.Fatal("no stopping with Move")
	}
}

// A job running holds the tree until its engine says it is quiet
// (proto.Jobs.Quiet), as a standalone `dun -p` waits for its jobs until
// they are quiet: then the tree is settled, the job still running. The
// queue's slot and idle rule still count it.
func TestClientRun_QuietJobsSettleTheTree(t *testing.T) {
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	id, _, err := svc.CreateClient(alice, caller{}, proto.Create{Workspace: t.TempDir(), ClientOwned: true})
	if err != nil {
		t.Fatal(err)
	}
	root, _ := svc.Get(alice, id)
	settled := func() int { return countType(logEvents(t, root), "tree_settled") }
	say := func(text string) {
		t.Helper()
		if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: text})); err != nil {
			t.Fatal(err)
		}
	}
	// "job" and "quietjob" start no turn: a turn after reads them.
	say("job")
	say("hello")
	waitRecord(t, sp, "user "+id+": hello")
	testwait.Until(t, "the job's event", 0, func() bool {
		root.actMu.Lock()
		defer root.actMu.Unlock()
		return len(root.jobs) == 1
	})
	testwait.Never(t, "settled with a job printing", 100*time.Millisecond, func() bool { return settled() > 0 })
	say("quietjob")
	say("again")
	testwait.Until(t, "settled, the job quiet", 0, func() bool { return settled() == 1 })
	root.actMu.Lock()
	occupied := root.occupied()
	root.actMu.Unlock()
	if !occupied {
		t.Fatal("a quiet job does not occupy the engine for the queue")
	}
}

// ClientRunFlags come only from a client run's own exe: a plain Create,
// and a client-owned one with no Exe, are refused them.
func TestClientRun_EngineFlagsOnlyFromItsOwnExe(t *testing.T) {
	svc, _, _ := newSvc(t)
	if _, err := svc.Create(alice, t.TempDir(), []string{"--effort=high"}, ""); err == nil {
		t.Fatal("a plain Create took --effort")
	}
	if _, _, err := svc.CreateClient(alice, caller{sameUser: true}, proto.Create{Workspace: t.TempDir(), Args: []string{"--effort=high"}, ClientOwned: true}); err == nil {
		t.Fatal("a client-owned Create with no Exe took --effort")
	}
}

// A client run's restart (a model or sandbox switch, /reconnect) keeps
// taking its ClientRunFlags: the session says it is a client run. A
// session of another create's is refused them at its restart.
func TestClientRun_RestartKeepsItsEngineFlags(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New(t.TempDir(), ExecSpawner{Bin: filepath.Join(t.TempDir(), "no-dun")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	env := append(os.Environ(), fakeEnvEngineEnv+"=1")
	id, _, err := svc.CreateClient(alice, caller{sameUser: true}, proto.Create{Workspace: t.TempDir(), Env: env, Exe: exe,
		ClientOwned: true, Args: []string{"--effort=high"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Restart(alice, id, []string{"--effort=high", "--model", "m2"}); err != nil {
		t.Fatalf("the client run's restart: %v", err)
	}
	other, _ := svc.Create(alice, t.TempDir(), nil, "")
	if err := svc.Restart(alice, other, []string{"--effort=high"}); err == nil {
		t.Fatal("another session's restart took --effort")
	}
}

// A Leave with KeepJobs ends the tree with no stop-all control: the
// engines stop, their background jobs (their own process groups) run on.
func TestClientRun_LeaveKeepJobsSendsNoStopAll(t *testing.T) {
	briefCaps(t, 16, 1)
	svc, sp, _ := newSvc(t)
	a := dial(t, serveSvc(t, svc))
	a.send("c1", "", &proto.Create{Workspace: t.TempDir(), ClientOwned: true})
	id := a.until(ackOf("c1")).Session
	who := "unix:" + strconv.Itoa(os.Getuid())
	root, _ := svc.Get(who, id)
	run := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"})
	testwait.Until(t, "the child's turn", 0, func() bool { return briefStarted(sp, run.ID, "slow") })
	a.send("l1", id, &proto.Leave{KeepJobs: true})
	if ack := a.until(ackOf("l1")).Payload.(*proto.Ack); ack.Error != "" {
		t.Fatalf("leave: %+v", ack)
	}
	got := sp.received()
	if slices.ContainsFunc(got, func(r string) bool { return strings.Contains(r, "stop-all") }) {
		t.Fatalf("a stop-all with KeepJobs: %q", got)
	}
	for _, want := range []string{"stop " + run.ID, "stop " + id} {
		if !slices.ContainsFunc(got, func(r string) bool { return strings.HasPrefix(r, want) }) {
			t.Fatalf("no %q in %q", want, got)
		}
	}
}

// While an upgrade is pending, a client-owned Create is refused with
// ErrClientRunUpgrade (the client runs standalone): the upgrade waits for
// every client run, so new ones would hold it off without bound.
func TestClientRun_RefusedWhileAnUpgradeIsPending(t *testing.T) {
	svc, err := New(t.TempDir(), ExecSpawner{Bin: filepath.Join(t.TempDir(), "no-dun")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	if err := svc.RequestUpgrade(filepath.Join(t.TempDir(), "next-dun"), "v9"); err != nil {
		t.Fatal(err)
	}
	_, _, err = svc.CreateClient(alice, caller{sameUser: true}, proto.Create{Workspace: t.TempDir(), ClientOwned: true})
	if err == nil || err.Error() != proto.ErrClientRunUpgrade {
		t.Fatalf("a client run during an upgrade: %v", err)
	}
}
