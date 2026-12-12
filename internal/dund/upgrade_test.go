package dund

import (
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

func fastUpgrade(t *testing.T) {
	t.Helper()
	oldPoll, oldGrace := upgradePoll, upgradeGrace
	upgradePoll = 10 * time.Millisecond
	t.Cleanup(func() { upgradePoll, upgradeGrace = oldPoll, oldGrace })
}

// serve runs a Server for svc and returns its socket.
func serve(t *testing.T, svc *Service) (string, *Server) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "dund.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	srv := NewServer(svc, func(net.Conn) (string, error) { return alice, nil })
	go srv.Serve(ln)
	return sock, srv
}

// working starts a session and puts it in a slow turn (and a job, if job).
func working(t *testing.T, svc *Service, job bool) string {
	t.Helper()
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "slow"})); err != nil {
		t.Fatal(err)
	}
	if job {
		_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "job"}))
	}
	ses, _ := svc.Get(alice, id)
	waitFor(t, func() bool {
		w := ses.waiting()
		return len(w) > 0 && w[0].What == "turn" && (!job || len(w) == 2)
	})
	return id
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	testwait.Until(t, "the condition", 5*time.Second, ok)
}

// upgradePasses waits until the upgrade loop has made n whole passes
// from now: one under way when it is called is not counted.
func upgradePasses(t *testing.T, svc *Service, n int64) {
	t.Helper()
	from := svc.up.passes.Load()
	testwait.Until(t, fmt.Sprintf("%d passes of the upgrade loop", n), 0, func() bool { return svc.up.passes.Load() > from+n })
}

// startResumed waits until svc's start has woken what it flagged
// (resumeFlagged): past it, a session not woken will not be by the start.
func startResumed(t *testing.T, svc *Service) {
	t.Helper()
	testwait.Until(t, "the start's resumes", 0, func() bool {
		select {
		case <-svc.resumed:
			return true
		default:
			return false
		}
	})
}

var syncSeq atomic.Int64

// engineSynced returns once every command already written to session id's
// engine has reached it: a marker goes after them on the same stdin, and
// is waited for. A session with no engine running has nothing in flight.
func engineSynced(t *testing.T, svc *Service, sp *fakeSpawner, id string) {
	t.Helper()
	ses, err := svc.Get(alice, id)
	if err != nil {
		t.Fatal(err)
	}
	mark := fmt.Sprintf("sync-%d", syncSeq.Add(1))
	if ses.sendLoaded(proto.NewCommand("", &proto.AgentCmd{Action: mark})) != nil {
		return
	}
	waitRecord(t, sp, "agent "+id+": "+mark+" ")
}

func upgradeOf(state string) func(proto.Event) bool {
	return func(ev proto.Event) bool {
		u, ok := ev.Payload.(*proto.UpgradeStatus)
		return ok && u.State == state
	}
}

func whats(ws []proto.UpgradeWait) []string {
	var out []string
	for _, w := range ws {
		out = append(out, w.What)
	}
	return out
}

// A pending upgrade reaches a connection that follows nothing, names what it
// waits for, updates as each thing ends, and says "restarting" before the
// restart is handed to the serve loop.
func TestUpgradePendingIsBroadcastAndFollowsTheWork(t *testing.T) {
	fastUpgrade(t)
	svc, _, _ := newSvc(t)
	sock, _ := serve(t, svc)
	id := working(t, svc, true)
	other := dial(t, sock) // follows no session
	other.send("l", "", &proto.ListSessions{})
	other.until(ackOrReply("l"))

	if err := svc.RequestUpgrade("/x/dun", "v2"); err != nil {
		t.Fatal(err)
	}
	ev := other.until(upgradeOf("pending"))
	u := ev.Payload.(*proto.UpgradeStatus)
	if ev.Session != "" || u.Version != "v2" || u.Exe != "/x/dun" || !slices.Equal(whats(u.Waiting), []string{"turn", "job"}) ||
		u.Waiting[0].Session != id || u.Waiting[1].ID != 3 || u.Waiting[1].Detail != "go test ./..." || u.Deadline == 0 {
		t.Fatalf("pending: %+v", u)
	}

	// The turn ends: the list now names only the job.
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "finish"}))
	ev = other.until(func(ev proto.Event) bool {
		u, ok := ev.Payload.(*proto.UpgradeStatus)
		return ok && slices.Equal(whats(u.Waiting), []string{"job"})
	})
	select {
	case <-svc.UpgradeReady():
		t.Fatal("restarted while a job ran")
	default:
	}

	// A connection made now gets the status at once, and hello carries it.
	late := dial(t, sock)
	late.until(upgradeOf("pending"))
	late.send("h", "", &proto.Hello{Version: "v1"})
	if r := late.until(typed("hello")).Payload.(*proto.HelloReply); !r.Coordinated || r.Upgrade == nil || r.Upgrade.State != "pending" {
		t.Fatalf("hello: %+v", r)
	}

	// The job ends: restarting is sent, then the serve loop gets the binary.
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "endjob"}))
	other.until(upgradeOf("restarting"))
	select {
	case exe := <-svc.UpgradeReady():
		if exe != "/x/dun" {
			t.Fatalf("ready with %q", exe)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("never ready")
	}
	// Nothing was cut short. The session was told the upgrade was coming,
	// once, and is woken after it with "done, resume" (USER 2026-10-28).
	ses, _ := svc.Get(alice, id)
	if n := ses.resumeNote(); !strings.Contains(n, "dun was upgraded (v2)") || !strings.Contains(n, "resume the task") || strings.Contains(n, "interrupted") {
		t.Fatalf("after a clean restart: %q", n)
	}
}

// While an upgrade is pending, each busy session's model is told, once, to
// wrap up; a failed upgrade tells it to carry on.
func TestUpgradeTellsBusySessionsToWrapUp(t *testing.T) {
	fastUpgrade(t)
	svc, sp, _ := newSvc(t)
	id := working(t, svc, true)
	idle, _ := svc.Create(alice, t.TempDir(), nil, "")
	svc.SetUpgradeInstall(func(string, string) error { return errors.New("no room on disk") })
	if err := svc.RequestUpgrade("/x/dun", "v2"); err != nil {
		t.Fatal(err)
	}
	got := waitRecord(t, sp, "notice "+id+": ")
	if !strings.Contains(got, "upgraded to v2") || !strings.Contains(got, "end your turn") || !strings.Contains(got, "minutes") {
		t.Errorf("notice: %q", got)
	}
	// The loop looks twice more; whatever it sent has reached the engines.
	upgradePasses(t, svc, 2)
	engineSynced(t, svc, sp, id)
	engineSynced(t, svc, sp, idle)
	n := 0
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "notice "+id+": ") {
			n++
		}
		if strings.HasPrefix(r, "notice "+idle+": ") {
			t.Errorf("an idle session was told: %q", r)
		}
	}
	if n != 1 {
		t.Errorf("told %d times", n)
	}
	// The work ends; the install fails: the session is told to carry on.
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "finish"}))
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "endjob"}))
	if got := waitRecord(t, sp, "notice "+id+": The dun upgrade you were told about did not happen"); !strings.Contains(got, "Carry on") {
		t.Errorf("failed: %q", got)
	}
}

func ackOrReply(cid string) func(proto.Event) bool {
	return func(ev proto.Event) bool { return ev.Re == cid }
}

// A request while one is pending changes the target; the restart goes to the
// latest.
func TestUpgradeRequestWhilePendingRetargets(t *testing.T) {
	fastUpgrade(t)
	svc, _, _ := newSvc(t)
	sock, _ := serve(t, svc)
	id := working(t, svc, false)
	c := dial(t, sock)
	_ = svc.RequestUpgrade("/x/dun", "v2")
	c.until(upgradeOf("pending"))
	_ = svc.RequestUpgrade("/y/dun", "v3")
	c.until(func(ev proto.Event) bool {
		u, ok := ev.Payload.(*proto.UpgradeStatus)
		return ok && u.Exe == "/y/dun" && u.Version == "v3"
	})
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "finish"}))
	select {
	case exe := <-svc.UpgradeReady():
		if exe != "/y/dun" {
			t.Fatalf("ready with %q", exe)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("never ready")
	}
	if err := svc.RequestUpgrade("/z/dun", "v4"); err == nil {
		t.Fatal("a request while restarting was taken")
	}
}

// "Now" interrupts the running turn with the upgrade as the reason, flags
// that session (not an idle one) in the registry, and the next service wakes
// only it with the resume message, once.
func TestUpgradeNowInterruptsRecordsAndResumes(t *testing.T) {
	fastUpgrade(t)
	svc, sp, dir := newSvc(t)
	busy := working(t, svc, true)
	idle, _ := svc.Create(alice, t.TempDir(), nil, "")
	_ = svc.RequestUpgrade("/x/dun", "v2")
	if err := svc.UpgradeNow(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-svc.UpgradeReady():
	case <-time.After(5 * time.Second):
		t.Fatal("never ready")
	}
	if !slices.Contains(sp.received(), "interrupt "+busy+": dund restarted into build v2 while this turn was running") {
		t.Fatalf("interrupt reason: %q", sp.received())
	}
	svc.Close()

	recs, err := (&Service{dir: dir}).loadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		switch r.ID {
		case busy:
			if !strings.HasPrefix(r.Resume, "[automatic] dund restarted into build v2 while you were working; your turn was interrupted") ||
				!strings.Contains(r.Resume, "#3 `go test ./...`") {
				t.Fatalf("resume note: %q", r.Resume)
			}
		case idle:
			if r.Resume != "" {
				t.Fatalf("idle session flagged: %q", r.Resume)
			}
		}
	}

	sp2 := &fakeSpawner{}
	svc2, err := New(dir, sp2)
	if err != nil {
		t.Fatal(err)
	}
	defer svc2.Close()
	waitFor(t, func() bool {
		for _, g := range sp2.received() {
			if strings.HasPrefix(g, "user "+busy+": [automatic] dund restarted into build v2") {
				return true
			}
		}
		return false
	})
	for _, g := range sp2.received() {
		if strings.HasPrefix(g, "user "+idle) {
			t.Fatalf("an idle session was woken: %q", g)
		}
	}
	waitFor(t, func() bool {
		recs, _ := (&Service{dir: dir}).loadRegistry()
		for _, r := range recs {
			if r.Resume != "" {
				return false
			}
		}
		return true
	})
}

// Pending past the grace period, it restarts anyway, interrupting the turn.
func TestUpgradeGraceRestartsAnyway(t *testing.T) {
	fastUpgrade(t)
	upgradeGrace = 100 * time.Millisecond
	svc, sp, _ := newSvc(t)
	busy := working(t, svc, false)
	_ = svc.RequestUpgrade("/x/dun", "")
	select {
	case <-svc.UpgradeReady():
	case <-time.After(5 * time.Second):
		t.Fatal("the grace period did not restart it")
	}
	if !slices.Contains(sp.received(), "interrupt "+busy+": dund restarted into a new build while this turn was running") {
		t.Fatalf("interrupt reason: %q", sp.received())
	}
}

// A planned stop (SIGTERM) flags the working sessions the same way.
func TestPrepareStopFlagsWorkingSessions(t *testing.T) {
	svc, _, _ := newSvc(t)
	busy := working(t, svc, false)
	idle, _ := svc.Create(alice, t.TempDir(), nil, "")
	svc.PrepareStop("dund was stopped (terminated)")
	b, _ := svc.Get(alice, busy)
	i, _ := svc.Get(alice, idle)
	if !strings.HasPrefix(b.resumeNote(), "[automatic] dund was stopped (terminated) while you were working") || i.resumeNote() != "" {
		t.Fatalf("busy %q idle %q", b.resumeNote(), i.resumeNote())
	}
	if len(b.waiting()) != 0 {
		t.Fatalf("the turn still runs: %+v", b.waiting())
	}
}

// UpgradeNow with nothing pending is refused.
func TestUpgradeNowWithNothingPending(t *testing.T) {
	svc, _, _ := newSvc(t)
	if err := svc.UpgradeNow(); err == nil {
		t.Fatal("accepted")
	}
}

// A message for a session cut by a crash says so.
func TestResumeMessage(t *testing.T) {
	m := resumeMessage("dund stopped unexpectedly", true, nil, []proto.AgentInfo{{ID: 2, Prompt: "lint"}}, []string{`exec {"cmd":"make"}`})
	for _, want := range []string{"[automatic] dund stopped unexpectedly while you were working; your turn was interrupted",
		"sub-agents mid-run: #2 (lint)", "The tool call in flight was cut: `exec {\"cmd\":\"make\"}`", "Resume the task."} {
		if !strings.Contains(m, want) {
			t.Errorf("%q lacks %q", m, want)
		}
	}
	if strings.Contains(m, "ask it again") {
		t.Errorf("%q tells the agent to ask again", m)
	}
	// A question cut beside a job: the answer carries what was killed.
	a := answerMessage("Which?", "b", resumeMessage("dund restarted", false, []proto.JobInfo{{ID: 3, Command: "make"}}, nil, nil))
	if a != "[automatic] Answer to your question \"Which?\": b\ndund restarted while you were working. "+
		"The restart killed these background jobs: #3 `make`; start again the ones you still need. Resume the task." {
		t.Errorf("answer %q", a)
	}
}

// A service's install step runs at the quiet point, after the work ends and
// before the restart. When it fails, the upgrade ends as "failed" with the
// reason, nothing is interrupted or flagged, no restart follows, and a later
// request starts a new upgrade.
func TestUpgradeInstallRunsAtTheQuietPointAndCanFail(t *testing.T) {
	fastUpgrade(t)
	svc, sp, _ := newSvc(t)
	sock, _ := serve(t, svc)
	c := dial(t, sock)
	id := working(t, svc, false)
	var installs atomic.Int32 // the install runs on dund's goroutine
	var fail atomic.Bool
	fail.Store(true)
	svc.SetUpgradeInstall(func(exe, version string) error {
		installs.Add(1)
		if exe != "/x/dun" || version != "v2" {
			t.Errorf("install %s %s", exe, version)
		}
		if fail.Load() {
			return errors.New("fails serve --check")
		}
		return nil
	})
	_ = svc.RequestUpgrade("/x/dun", "v2")
	c.until(upgradeOf("pending"))
	if installs.Load() != 0 {
		t.Fatal("installed while a turn ran")
	}
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "finish"}))
	u := c.until(upgradeOf("failed")).Payload.(*proto.UpgradeStatus)
	if u.Error != "fails serve --check" || u.Version != "v2" || installs.Load() != 1 {
		t.Fatalf("failed: %+v, %d installs", u, installs.Load())
	}
	if svc.UpgradeStatus() != nil {
		t.Fatal("still pending after the failure")
	}
	// No wait: a failed install ends the loop (failUpgrade says "failed",
	// then the loop returns), and ready is sent only past a successful
	// install, so it is never coming.
	select {
	case <-svc.UpgradeReady():
		t.Fatal("restarted after a failed install")
	default:
	}
	for _, g := range sp.received() {
		if strings.HasPrefix(g, "interrupt ") {
			t.Fatalf("a failed install interrupted: %q", g)
		}
	}

	fail.Store(false)
	if err := svc.RequestUpgrade("/x/dun", "v2"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-svc.UpgradeReady():
	case <-time.After(5 * time.Second):
		t.Fatal("never ready")
	}
	if installs.Load() != 2 {
		t.Fatalf("%d installs", installs.Load())
	}
}

// A pending upgrade holds every firing: nothing goes, nothing moves. When
// the hold ends each held entry fires once — a loop that missed several
// runs is not replayed as a burst.
func TestSchedHeldWhileUpgradePending(t *testing.T) {
	sc, clk, got := newSched(t)
	held := true
	sc.held = func() bool { return held }
	t0 := clk.now()
	sc.add(msg(alice, "s1", t0, "the deploy?"))
	l := msg(alice, "s1", t0, "poll")
	l.Every = 10 * time.Minute
	loop := sc.add(l)
	sc.fireDue()
	clk.add(time.Hour) // six runs missed
	sc.fireDue()
	if len(*got) != 0 {
		t.Fatalf("fired while held: %v", texts(*got))
	}
	if e, _ := sc.get(alice, loop.ID); !e.At.Equal(t0) || e.Iteration != 0 {
		t.Fatalf("held loop moved: %+v", e)
	}
	held = false
	sc.fireDue()
	sc.fireDue()
	if g := texts(*got); g != "the deploy?,poll" {
		t.Fatalf("after the hold fired %q", g)
	}
	if e, _ := sc.get(alice, loop.ID); e.Iteration != 1 || !e.At.Equal(clk.now().Add(10*time.Minute)) {
		t.Errorf("loop after the hold: %+v", e)
	}
}

// Through the service: a message and a loop due while an upgrade is
// pending are held; the upgrade fails, and each goes once.
func TestUpgradeHoldsSchedUntilItFails(t *testing.T) {
	fastUpgrade(t)
	svc, sp, _ := newSvc(t)
	busy := working(t, svc, false)
	idle, _ := svc.Create(alice, t.TempDir(), nil, "")
	svc.SetUpgradeInstall(func(string, string) error { return errors.New("no room on disk") })
	_ = svc.RequestUpgrade("/x/dun", "v2")
	waitFor(t, func() bool { return svc.UpgradeStatus() != nil })
	svc.sched.add(msg(alice, idle, time.Now().Add(-time.Second), "the deploy?"))
	l := msg(alice, idle, time.Now().Add(-time.Second), "poll")
	l.Every = 10 * time.Minute
	svc.sched.add(l)
	svc.sched.fireDue() // held: it fires nothing, and the loop looks again
	upgradePasses(t, svc, 2)
	engineSynced(t, svc, sp, idle)
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "user "+idle) {
			t.Fatalf("fired while an upgrade was pending: %q", r)
		}
	}
	_ = svc.Send(alice, busy, proto.NewCommand("", &proto.User{Content: "finish"})) // quiet point: the install fails
	waitRecord(t, sp, "user "+idle+": [scheduled ")
	waitRecord(t, sp, "user "+idle+": [loop ")
	svc.sched.fireDue() // anything still due goes now
	engineSynced(t, svc, sp, idle)
	n := 0
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "user "+idle) {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("%d firings after the hold: %q", n, sp.received())
	}
}

// Held across the restart: the entries keep their time in schedule.json,
// and the next dund fires each once.
func TestUpgradeHoldsSchedAcrossTheRestart(t *testing.T) {
	fastUpgrade(t)
	svc, sp, dir := newSvc(t)
	busy := working(t, svc, false)
	idle, _ := svc.Create(alice, t.TempDir(), nil, "")
	_ = svc.Send(alice, idle, proto.NewCommand("", &proto.User{Content: "hi"})) // kept on load: something was asked
	_ = svc.RequestUpgrade("/x/dun", "v2")
	waitFor(t, func() bool { return svc.UpgradeStatus() != nil })
	l := msg(alice, idle, time.Now().Add(-time.Second), "poll")
	l.Every = 10 * time.Minute
	svc.sched.add(l)
	svc.sched.fireDue()
	_ = svc.Send(alice, busy, proto.NewCommand("", &proto.User{Content: "finish"}))
	select {
	case <-svc.UpgradeReady():
	case <-time.After(5 * time.Second):
		t.Fatal("never ready")
	}
	svc.Close()
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "user "+idle+": [loop ") {
			t.Fatalf("fired before the restart: %q", r)
		}
	}
	sp2 := &fakeSpawner{}
	svc2, err := New(dir, sp2)
	if err != nil {
		t.Fatal(err)
	}
	defer svc2.Close()
	waitRecord(t, sp2, "user "+idle+": [loop 1, run 1,")
	startResumed(t, svc2)
	svc2.sched.fireDue() // anything still due goes now
	engineSynced(t, svc2, sp2, idle)
	n := 0
	for _, r := range sp2.received() {
		if strings.HasPrefix(r, "user "+idle+": [loop ") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d loop runs after the restart: %q", n, sp2.received())
	}
}

// The one wake while an upgrade is pending: an idle session with only a
// background job is woken by the wrap-up notice, exactly once, to wrap it
// up; an idle session with nothing running is not told or woken.
func TestUpgradeNoticeWakesOnlyIdleJobSessionsOnce(t *testing.T) {
	fastUpgrade(t)
	svc, sp, _ := newSvc(t)
	id, _ := svc.Create(alice, t.TempDir(), nil, "")
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "job"}))
	ses, _ := svc.Get(alice, id)
	waitFor(t, func() bool { return len(ses.waiting()) == 1 })
	idle, _ := svc.Create(alice, t.TempDir(), nil, "")
	_ = svc.RequestUpgrade("/x/dun", "v2")
	waitRecord(t, sp, "waking notice "+id+": ")
	upgradePasses(t, svc, 2)
	engineSynced(t, svc, sp, id)
	engineSynced(t, svc, sp, idle)
	n := 0
	for _, r := range sp.received() {
		switch {
		case strings.HasPrefix(r, "waking notice "+id+": "):
			n++
		case strings.Contains(r, "notice "+idle+": ") || strings.HasPrefix(r, "user "+idle):
			t.Fatalf("the session with nothing running: %q", r)
		case strings.HasPrefix(r, "notice "+id+": "):
			t.Fatalf("also told quietly: %q", r)
		}
	}
	if n != 1 {
		t.Fatalf("woken %d times", n)
	}
	// The job ends; the upgrade with it (its loop must not outlive the test).
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "endjob"}))
	select {
	case <-svc.UpgradeReady():
	case <-time.After(5 * time.Second):
		t.Fatal("never ready")
	}
}

// asking starts a session and puts it in a turn waiting on an ask_user
// question (and a job, if job).
func asking(t *testing.T, svc *Service, job bool) string {
	t.Helper()
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if job {
		_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "job"}))
	}
	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "ask"}))
	ses, _ := svc.Get(alice, id)
	waitFor(t, func() bool { return ses.openAsk() != nil })
	return id
}

// restartWithAsk runs an upgrade over a session that only waits on its
// question, and returns the next service on the same registry.
func restartWithAsk(t *testing.T) (svc2 *Service, sp2 *fakeSpawner, id, dir string) {
	t.Helper()
	fastUpgrade(t)
	svc, sp, dir := newSvc(t)
	id = asking(t, svc, false)
	_ = svc.RequestUpgrade("/x/dun", "v2")
	select {
	case <-svc.UpgradeReady():
	case <-time.After(5 * time.Second):
		t.Fatal("an open question held the upgrade")
	}
	if !slices.Contains(sp.received(), "interrupt "+id+": dund restarted into build v2 while this turn was running") {
		t.Fatalf("interrupt: %q", sp.received())
	}
	svc.Close()
	sp2 = &fakeSpawner{}
	svc2, err := New(dir, sp2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc2.Close)
	return svc2, sp2, id, dir
}

// A session whose only busy state is an open ask_user question does not
// hold the upgrade: the question is saved in the registry, no resume
// message is left, and a question beside a job still waits for the job.
func TestUpgradeQuestionDoesNotHold(t *testing.T) {
	fastUpgrade(t)
	svc, _, dir := newSvc(t)
	both := asking(t, svc, true)
	b, _ := svc.Get(alice, both)
	if w := whats(b.waiting()); !slices.Equal(w, []string{"job"}) {
		t.Fatalf("question and job: waiting %v", w)
	}
	only := asking(t, svc, false)
	o, _ := svc.Get(alice, only)
	if w := o.waiting(); len(w) != 0 {
		t.Fatalf("question only: waiting %+v", w)
	}
	_ = svc.RequestUpgrade("/x/dun", "v2")
	upgradePasses(t, svc, 2)
	select {
	case <-svc.UpgradeReady():
		t.Fatal("restarted while a job ran")
	default:
	}
	_ = svc.Send(alice, both, proto.NewCommand("", &proto.User{Content: "endjob"}))
	select {
	case <-svc.UpgradeReady():
	case <-time.After(5 * time.Second):
		t.Fatal("never ready")
	}
	svc.Close()
	recs, _ := (&Service{dir: dir}).loadRegistry()
	for _, r := range recs {
		if r.ID == only && (r.Ask == nil || r.Ask.Question != "Which one?" || !r.Ask.NoCustom ||
			!slices.Equal(r.Ask.Options, []string{"a", "b"}) || r.Resume != "") {
			t.Fatalf("saved: ask %+v resume %q", r.Ask, r.Resume)
		}
	}
}

// After the restart the question is shown again — to a live subscriber and
// in a reconnecting client's snapshot — the agent is not woken, and the
// answer wakes it with a user message; the saved question is then gone.
func TestUpgradeRestoredAskAnswerIsAMessage(t *testing.T) {
	svc2, sp2, id, dir := restartWithAsk(t)
	ses, _ := svc2.Get(alice, id)
	waitFor(t, func() bool { return ses.log.Last() >= 3 })
	// A client from the start: the log holds the question but not its
	// conversation, so it gets a snapshot (the conversation, then the
	// question), not the question alone (TestRestoredSnapshot).
	first, _, sub, err := ses.subscribe(0, "")
	if err != nil || first == nil {
		t.Fatalf("a client from the start got no snapshot: %v", err)
	}
	sub.Close()
	var types []string
	state := first.Payload.(*proto.Snapshot).State
	for _, ev := range state {
		types = append(types, ev.Type)
	}
	if !slices.Equal(types, []string{"turn", "ask", "turn_state"}) || state[1].Payload.(*proto.Ask).Question != "Which one?" ||
		state[2].Payload.(*proto.TurnState).Phase != proto.PhaseWaitingAnswer {
		t.Fatalf("shown: %v", types)
	}
	snap, _, sub, err := ses.subscribe(1, "an old epoch")
	if err != nil || snap == nil {
		t.Fatal(err)
	}
	sub.Close()
	found := false
	for _, st := range snap.Payload.(*proto.Snapshot).State {
		if a, ok := st.Payload.(*proto.Ask); ok && a.Question == "Which one?" {
			found = true
		}
	}
	if !found {
		t.Fatal("a reconnecting client's snapshot lacks the question")
	}
	startResumed(t, svc2)
	engineSynced(t, svc2, sp2, id)
	for _, r := range sp2.received() {
		if strings.HasPrefix(r, "user "+id) {
			t.Fatalf("woken before the answer: %q", r)
		}
	}

	_, live, _ := ses.log.Subscribe(ses.log.Last(), 100)
	defer live.Close()
	if err := svc2.Send(alice, id, proto.NewCommand("", &proto.Answer{Value: "b"})); err != nil {
		t.Fatal(err)
	}
	if a := next(t, live, "answered").Payload.(*proto.Answered); a.Value != "b" {
		t.Fatalf("answered %q", a.Value)
	}
	if got := waitRecord(t, sp2, "user "+id+": "); got != "user "+id+`: [automatic] Answer to your question "Which one?": b` {
		t.Fatalf("delivered %q", got)
	}
	for _, r := range sp2.received() {
		if strings.HasPrefix(r, "answer ") {
			t.Fatalf("the answer reached an engine with no question: %q", r)
		}
	}
	recs, _ := (&Service{dir: dir}).loadRegistry()
	for _, r := range recs {
		if r.ID == id && (r.Ask != nil || r.Resume != "") {
			t.Fatalf("still saved: %+v", r)
		}
	}
}

// Interrupting the restored question ends the shown turn and leaves the
// agent a quiet note; no turn is started.
func TestUpgradeRestoredAskDismissed(t *testing.T) {
	svc2, sp2, id, _ := restartWithAsk(t)
	ses, _ := svc2.Get(alice, id)
	waitFor(t, func() bool { return ses.log.Last() >= 2 })
	_, live, _ := ses.log.Subscribe(ses.log.Last(), 100)
	defer live.Close()
	if err := svc2.Send(alice, id, proto.NewCommand("", &proto.Interrupt{})); err != nil {
		t.Fatal(err)
	}
	if d := next(t, live, "done").Payload.(*proto.Done); d.Reason != "interrupted" {
		t.Fatalf("done %+v", d)
	}
	got := waitRecord(t, sp2, "notice "+id+": ")
	if !strings.Contains(got, `Your question "Which one?"`) || !strings.Contains(got, "dismissed") {
		t.Fatalf("note %q", got)
	}
	for _, r := range sp2.received() {
		if strings.HasPrefix(r, "user "+id) || strings.HasPrefix(r, "interrupt "+id) {
			t.Fatalf("%q", r)
		}
	}
	if ses.restoredAsk() != nil {
		t.Fatal("still restored")
	}
}

// An upgrade waits on what turn_state says: a working turn, a mount
// question; not an ask_user question (saved and asked again), not idle.
func TestUpgradeWaitsFollowTurnState(t *testing.T) {
	svc, _, _ := newSvc(t)
	id, _ := svc.Create(alice, t.TempDir(), nil, "")
	ses, _ := svc.Get(alice, id)
	waitFor(t, func() bool { ses.mu.Lock(); defer ses.mu.Unlock(); return ses.running })
	q := &proto.Ask{AskID: "a1", Question: "Which one?", Options: []string{"a", "b"}}
	for _, c := range []struct {
		st   proto.TurnState
		want []string
		ask  bool
	}{
		{proto.TurnState{Phase: proto.PhaseWorking}, []string{"turn"}, false},
		{proto.TurnState{Phase: proto.PhaseWaitingAnswer, Mount: &proto.Mount{}}, []string{"question"}, false},
		{proto.TurnState{Phase: proto.PhaseWaitingAnswer, Ask: q}, nil, true},
		{proto.TurnState{Phase: proto.PhaseInterrupting}, []string{"turn"}, false},
		{proto.TurnState{Phase: proto.PhaseIdle}, nil, false},
	} {
		st := c.st
		st.Queued = []proto.QueuedMsg{}
		ses.track(proto.NewEvent(&st))
		if got := whats(ses.waiting()); !slices.Equal(got, c.want) {
			t.Errorf("%s: waits on %v, want %v", st.Phase, got, c.want)
		}
		if a := ses.openAsk(); (a != nil) != c.ask || (a != nil && a.AskID != "a1") {
			t.Errorf("%s: open ask %+v", st.Phase, a)
		}
	}
	// A raw answered does not close a question turn_state holds open.
	ses.track(proto.NewEvent(&proto.TurnState{Phase: proto.PhaseWaitingAnswer, Ask: q, Queued: []proto.QueuedMsg{}}))
	ses.track(proto.NewEvent(&proto.Answered{AskID: "a1"}))
	if ses.openAsk() == nil {
		t.Error("answered without turn_state closed the question")
	}
}

// An engine's MoveRequest (/effort naming another tier, main on a tier's
// model) restarts it on the same flags: at once when idle, at the turn's
// end when one runs. The request is not an event clients see.
func TestMoveRequestRestartsAtIdle(t *testing.T) {
	svc, sp, _ := newSvc(t)
	idle, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(sp.spawnArgs()) == 1 })
	ses, _ := svc.Get(alice, idle)
	ses.requestMove(proto.MoveRequest{Why: "effort names tier low"})
	waitFor(t, func() bool { return len(sp.spawnArgs()) == 2 })

	busy := working(t, svc, false)
	before := len(sp.spawnArgs())
	bses, _ := svc.Get(alice, busy)
	bses.requestMove(proto.MoveRequest{Why: "effort names tier low"})
	// requestMove decides on the caller's goroutine: a move would be
	// under way (moving) when it returns.
	bses.actMu.Lock()
	moving := bses.moving
	bses.actMu.Unlock()
	if moving {
		t.Fatal("moving during a turn")
	}
	if n := len(sp.spawnArgs()); n != before {
		t.Fatalf("moved during a turn: %d spawns, was %d", n, before)
	}
	_ = svc.Send(alice, busy, proto.NewCommand("", &proto.User{Content: "finish"}))
	waitFor(t, func() bool { return len(sp.spawnArgs()) == before+1 })
}

// A MoveRequest with a model (/model from an editor) restarts the engine on
// it, its other flags kept, as SwitchModel does; clients see a model
// switch (Carl 2026-12-09).
func TestMoveRequestWithModel(t *testing.T) {
	svc, sp, _ := newSvc(t)
	id, err := svc.Create(alice, t.TempDir(), []string{"--worktree", "--model", "a", "--url=http://old"}, "")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(sp.spawnArgs()) == 1 })
	ses, _ := svc.Get(alice, id)
	ses.requestMove(proto.MoveRequest{Why: "/model: switching main to b", URL: "http://new", Model: "b"})
	waitFor(t, func() bool { return len(sp.spawnArgs()) == 2 })
	a := sp.spawnArgs()
	if got := a[len(a)-1]; !slices.Equal(got, []string{"--worktree", "--model", "b", "--url", "http://new", "--resume", id}) {
		t.Fatalf("args: %v", got)
	}
}
