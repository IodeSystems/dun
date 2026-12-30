package dund

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/relswitch"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// reply runs line in session and returns dund's whole reply (its Open
// too); an ack fails the test.
func (r *cmdRig) reply(cid, session, line string) proto.DundReply {
	r.t.Helper()
	r.cl.send(cid, session, &proto.DundCommand{Line: line})
	ev := r.cl.until(func(ev proto.Event) bool { return ev.Re == cid })
	p, ok := ev.Payload.(*proto.DundReply)
	if !ok {
		r.t.Fatalf("%s: answered with %s %+v", line, ev.Type, ev.Payload)
	}
	return *p
}

// waitBuild waits for session id's engine to say its build in its ready.
func waitBuild(t *testing.T, svc *Service, id string) {
	t.Helper()
	ses, err := svc.Get(alice, id)
	if err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "a ready with a build", 0, func() bool { return engineBuild(ses) != "" })
}

// stubUpgrade replaces /upgrade's outside world for a test.
func stubUpgrade(t *testing.T, release bool) {
	t.Helper()
	oldTools, oldRel, oldSw, oldUpd, oldNow, oldMove := readTools, channelIsRelease, switchRelease, setUpdates, upgradeNow, moveEngineNow
	t.Cleanup(func() {
		readTools, channelIsRelease, switchRelease, setUpdates, upgradeNow, moveEngineNow = oldTools, oldRel, oldSw, oldUpd, oldNow, oldMove
	})
	readTools = func(exe string) ([]toolRow, error) {
		if exe != "/opt/dun" {
			t.Errorf("tools read with %q, not dund's binary", exe)
		}
		return []toolRow{
			{Name: "notes-mcp", Version: "v0.4.0", Origin: "pinned v0.4.0"},
			{Name: "raglit", Version: "v0.2.0", Origin: "pinned v0.2.0", Target: "v0.3.0", Note: "older than the pin v0.3.0", Fix: "dun tools --upgrade", Can: true},
		}, nil
	}
	channelIsRelease = func() bool { return release }
	setUpdates = func(on bool) (string, error) {
		if on {
			return "updates on", nil
		}
		return "updates off", nil
	}
	upgradeNow = func(*Service) error { t.Error("restarted dund"); return nil }
	moveEngineNow = func(*Service, string, string, bool) error { t.Error("moved the engine"); return nil }
	switchRelease = func(string) (relswitch.Switched, error) {
		t.Error("switched channel")
		return relswitch.Switched{}, nil
	}
}

// Bare /upgrade: dund's build and this session's engine's, the pending
// upgrade (none, then one waiting), each tool against its pin, and that
// installing them is a client's step. off|on, --channel and wrong words.
func TestDundCommand_UpgradeReport(t *testing.T) {
	stubUpgrade(t, true)
	var asked []string
	r := newCmdRig(t, func(s *Server) {
		s.SetBuild("v2", "/opt/dun", func(exe, v string) error { asked = append(asked, exe+" "+v); return nil })
	})
	r.sp.mu.Lock()
	r.sp.ready = "v1"
	r.sp.mu.Unlock()
	id := r.create(t.TempDir())
	waitBuild(t, r.svc, id)

	got := r.run("u1", id, "upgrade")
	for _, want := range []string{
		"versions: dund v2 · this session's engine v1 — not dund's build: /upgrade now moves it\n",
		"no dund upgrade is pending\n",
		"tools — against the versions this dun pins:\n  notes-mcp: pinned v0.4.0\n  raglit: pinned v0.2.0; older than the pin v0.3.0 — `dun tools --upgrade` installs it\n",
		"installing a tool is a client's step: `dun tools --upgrade`",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("/upgrade lacks %q:\n%s", want, got)
		}
	}

	r.svc.up.mu.Lock()
	r.svc.up.st = &proto.UpgradeStatus{State: "pending", Version: "v3", Deadline: time.Date(2026, 12, 9, 18, 30, 0, 0, time.Local).Unix(),
		Waiting: []proto.UpgradeWait{{Session: id, What: "turn"}, {Session: "s9", What: "job", ID: 2, Detail: "make test"}}}
	r.svc.up.mu.Unlock()
	t.Cleanup(func() { r.svc.up.mu.Lock(); r.svc.up.st = nil; r.svc.up.mu.Unlock() })
	got = r.run("u2", id, "upgrade")
	if !strings.Contains(got, "dund is upgrading to v3.\nIt restarts when nothing below is running, and at 18:30 at the latest. Waiting for:\n"+
		"  · a turn in this session\n  · job #2 make test in session s9\n/upgrade now restarts it now; the work it cuts resumes after.") {
		t.Errorf("/upgrade, one pending:\n%s", got)
	}

	if got := r.run("u3", id, "upgrade off"); got != "updates off" {
		t.Errorf("/upgrade off: %q", got)
	}
	if got := r.run("u4", id, "upgrade ON"); got != "updates on" {
		t.Errorf("/upgrade on: %q", got)
	}
	if got := r.run("u5", id, "upgrade --channel=source"); !strings.Contains(got, "this dund is release v2: to switch to source, run `make install`") {
		t.Errorf("/upgrade --channel=source: %q", got)
	}
	if got := r.run("u6", id, "upgrade --channel=release"); got != "already on the release channel (v2)" {
		t.Errorf("/upgrade --channel=release: %q", got)
	}
	if got := r.run("u7", id, "upgrade --channel=beta"); !strings.HasPrefix(got, `unknown channel "beta"`) {
		t.Errorf("/upgrade --channel=beta: %q", got)
	}
	if got := r.run("u8", id, "upgrade later"); got != "usage: /upgrade "+upgradeUsage {
		t.Errorf("/upgrade later: %q", got)
	}
	if len(asked) > 0 {
		t.Errorf("an upgrade was asked for: %q", asked)
	}
}

// /upgrade --channel=release on a source build installs the release over
// dund's binary and makes dund's move to it pending.
func TestDundCommand_UpgradeChannel(t *testing.T) {
	stubUpgrade(t, false)
	var asked []string
	r := newCmdRig(t, func(s *Server) {
		s.SetBuild("v2-5-gabc", "/opt/dun", func(exe, v string) error { asked = append(asked, exe+" "+v); return nil })
	})
	id := r.create(t.TempDir())
	switchRelease = func(exe string) (relswitch.Switched, error) {
		if exe != "/opt/dun" {
			t.Errorf("switched %q", exe)
		}
		return relswitch.Switched{Target: "/opt/dun", To: "v2.1.0", Lines: []string{"dun release v2.1.0 is installed at /opt/dun"}}, nil
	}
	got := r.run("c1", id, "upgrade --channel=release")
	if got != "dun release v2.1.0 is installed at /opt/dun\ndund moves to it at the next quiet moment (/upgrade now: at once) · /upgrade --channel=source says how to go back" {
		t.Errorf("/upgrade --channel=release: %q", got)
	}
	if !slices.Equal(asked, []string{"/opt/dun v2.1.0"}) {
		t.Errorf("upgrades asked: %q", asked)
	}
	if got := r.run("c2", id, "upgrade --channel source"); got != "already on the source channel (v2-5-gabc)" {
		t.Errorf("/upgrade --channel source: %q", got)
	}
}

// /upgrade now: a pending upgrade restarts dund, and the reply is on its
// way to the client before the restart is asked for (the editor's bridge
// reads it, then redials). With none pending, this session's older
// engine is moved; with it on dund's build, nothing restarts.
func TestDundCommand_UpgradeNow(t *testing.T) {
	stubUpgrade(t, true)
	r := newCmdRig(t, func(s *Server) { s.SetBuild("v2", "/opt/dun", nil) })
	r.sp.mu.Lock()
	r.sp.ready = "v1"
	r.sp.mu.Unlock()
	id := r.create(t.TempDir())
	waitBuild(t, r.svc, id)

	var moved []string
	moveEngineNow = func(_ *Service, who, ses string, force bool) error {
		moved = append(moved, who+" "+ses+" "+map[bool]string{true: "force", false: "wait"}[force])
		if !force {
			return errors.New("this session's engine is busy (a turn): it moves when they finish")
		}
		return nil
	}
	if got := r.run("n1", id, "upgrade now"); got != "upgrade: this session's engine is busy (a turn): it moves when they finish" {
		t.Errorf("/upgrade now, engine busy: %q", got)
	}
	if got := r.run("n2", id, "upgrade now --force"); !strings.HasPrefix(got, "restarting this session's engine (v1) into dund's build (v2) now — its running turn") {
		t.Errorf("/upgrade now --force: %q", got)
	}
	if !slices.Equal(moved, []string{alice + " " + id + " wait", alice + " " + id + " force"}) {
		t.Errorf("moves: %q", moved)
	}
	if got := r.run("n3", id, "upgrade now please"); got != "usage: /upgrade "+upgradeUsage {
		t.Errorf("/upgrade now please: %q", got)
	}

	// A pending upgrade: the fake upgrader waits for the test to have read
	// the reply; one called first would time out.
	r.svc.up.mu.Lock()
	r.svc.up.st = &proto.UpgradeStatus{State: "pending", Version: "v3"}
	r.svc.up.mu.Unlock()
	t.Cleanup(func() { r.svc.up.mu.Lock(); r.svc.up.st = nil; r.svc.up.mu.Unlock() })
	read := make(chan struct{})
	called := make(chan bool, 1)
	upgradeNow = func(s *Service) error {
		select {
		case <-read:
			called <- true
		case <-time.After(2 * time.Second): // testlint:timer the fake command reports whether it was cancelled within the window
			called <- false
		}
		return nil
	}
	got := r.run("n4", id, "upgrade now")
	close(read)
	if got != "dund restarts into v3 now — running turns are interrupted and resume after; this client reconnects when it is back" {
		t.Errorf("/upgrade now, pending: %q", got)
	}
	select {
	case ok := <-called:
		if !ok {
			t.Error("the restart was asked for before the reply went out")
		}
	case <-testwait.After(t):
		t.Fatal("the restart was never asked for")
	}
}

// /upgrade now with nothing pending and the engine on dund's build: nothing
// restarts, and the tools are a client's to install.
func TestDundCommand_UpgradeNowNothing(t *testing.T) {
	stubUpgrade(t, true)
	r := newCmdRig(t, func(s *Server) { s.SetBuild("v2", "/opt/dun", nil) })
	r.sp.mu.Lock()
	r.sp.ready = "v2"
	r.sp.mu.Unlock()
	id := r.create(t.TempDir())
	waitBuild(t, r.svc, id)
	if got := r.run("z", id, "upgrade now"); !strings.HasPrefix(got, "nothing to restart: no dund upgrade is pending and this session's engine is dund's build (v2) · a tool behind its pin is installed by `dun tools --upgrade`") {
		t.Errorf("/upgrade now: %q", got)
	}
}

// /new: a fresh session in this one's workspace, on its flags, named in
// the reply's Open; this session runs on.
func TestDundCommand_New(t *testing.T) {
	r := newCmdRig(t, nil)
	ws := t.TempDir()
	r.cl.send("c", "", &proto.Create{Workspace: ws, Args: []string{"--model", "m1"}})
	id := r.cl.until(ackOf("c")).Session
	re := r.reply("n", id, "new")
	if re.Open == "" || re.Open == id {
		t.Fatalf("/new opens %q (this is %s): %q", re.Open, id, re.Text)
	}
	if !strings.HasPrefix(re.Text, "new session "+re.Open+" in ") || !strings.Contains(re.Text, "(this one, "+id+", runs on") {
		t.Errorf("/new: %q", re.Text)
	}
	ses, err := r.svc.Get(alice, re.Open)
	if err != nil {
		t.Fatal(err)
	}
	if ses.workspace != ws || !slices.Equal(ses.args, []string{"--model", "m1"}) {
		t.Errorf("new session in %s with %q", ses.workspace, ses.args)
	}
	if _, err := r.svc.Get(alice, id); err != nil {
		t.Errorf("this session is gone: %v", err)
	}
	r.sp.mu.Lock()
	last := r.sp.spawns[len(r.sp.spawns)-1]
	r.sp.mu.Unlock()
	if slices.Contains(last, "--resume") {
		t.Errorf("/new spawned %q", last)
	}
}

// /resume: bare lists this workspace's sessions; with an id, one dund has
// is opened, one it does not is adopted from the workspace's session file
// (an engine started with --resume, as session/load does), and one with
// no file is not.
func TestDundCommand_Resume(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	old := sessionFileExists
	t.Cleanup(func() { sessionFileExists = old })
	var looked []string
	sessionFileExists = func(ws, id string) bool {
		looked = append(looked, id)
		return id == "20261201-old"
	}
	r := newCmdRig(t, nil)
	ws := t.TempDir()
	id := r.create(ws)
	other := r.create(ws)
	elsewhere := r.create(t.TempDir())

	got := r.run("l", id, "resume")
	if !strings.HasPrefix(got, "session ") || !strings.Contains(got, id+"•") || !strings.Contains(got, other+" ") ||
		strings.Contains(got, elsewhere) || !strings.HasSuffix(got, "/resume <id> opens one") {
		t.Errorf("/resume:\n%s", got)
	}

	if re := r.reply("r1", id, "resume "+other); re.Open != other || re.Text != "resume session "+other+" (dund has it)" {
		t.Errorf("/resume %s: %+v", other, re)
	}
	if re := r.reply("r2", id, "resume "+id); re.Open != "" || re.Text != "already in session "+id {
		t.Errorf("/resume itself: %+v", re)
	}
	if re := r.reply("r3", id, "resume 20261201-gone"); re.Open != "" || !strings.HasPrefix(re.Text, "no session 20261201-gone in ") {
		t.Errorf("/resume gone: %+v", re)
	}
	re := r.reply("r4", id, "resume 20261201-old")
	if re.Open != "20261201-old" || re.Text != "resume session 20261201-old (started from its session file)" {
		t.Errorf("/resume old: %+v", re)
	}
	if ses, err := r.svc.Get(alice, "20261201-old"); err != nil || ses.workspace != ws {
		t.Errorf("the adopted session: %v", err)
	}
	r.sp.mu.Lock()
	last := r.sp.spawns[len(r.sp.spawns)-1]
	r.sp.mu.Unlock()
	if i := slices.Index(last, "--resume"); i < 0 || last[i+1] != "20261201-old" {
		t.Errorf("adopted with %q", last)
	}
	if !slices.Equal(looked, []string{"20261201-gone", "20261201-old"}) {
		t.Errorf("session files looked for: %q", looked)
	}
	if got := r.run("u", id, "resume a b"); got != "usage: /resume [id]" {
		t.Errorf("/resume a b: %q", got)
	}
}

// /new from a client run starts no client run: its ClientRunFlags and its
// clock (--timeout, --timeout-grace) stay behind (withoutClientRunFlags;
// /resume uses it too), the rest go.
func TestDundCommand_NewFromAClientRunDropsItsFlags(t *testing.T) {
	r := newCmdRig(t, nil)
	r.cl.send("c", "", &proto.Create{Workspace: t.TempDir(), Args: []string{"--model", "m1"}})
	id := r.cl.until(ackOf("c")).Session
	ses, err := r.svc.Get(alice, id)
	if err != nil {
		t.Fatal(err)
	}
	ses.mu.Lock()
	ses.args = append(ses.args, "--effort=high", "--timeout=5m", "--timeout-grace", "1m") // as a client run's
	ses.mu.Unlock()
	re := r.reply("n", id, "new")
	if re.Open == "" {
		t.Fatalf("/new: %q", re.Text)
	}
	got, err := r.svc.Get(alice, re.Open)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.args, []string{"--model", "m1"}) {
		t.Errorf("new session's args %q", got.args)
	}
}
