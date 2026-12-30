package dund

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/trigger"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// gatedSched is newSched whose gates run inline and answer from pass.
func gatedSched(t *testing.T, pass *bool) (*scheduler, *fakeClock, *[]schedEntry, *int) {
	sc, clk, got := newSched(t)
	runs := 0
	sc.spawn = func(f func()) { f() }
	sc.gate = func(e schedEntry, _ time.Duration) gateResult {
		runs++
		if *pass {
			return gateResult{run: proto.GateRun{At: clk.now(), First: "ok"}, block: "Gate output (exit 0):\n```\n$ " + e.Gate + "\nok\n```"}
		}
		return gateResult{run: proto.GateRun{At: clk.now(), Exit: 1, First: "not yet"}}
	}
	return sc, clk, got, &runs
}

// A closed gate skips the run (nothing delivered), counts it, and moves the
// loop on by its interval; an open one fires with the output and the count,
// which then starts again.
func TestGateSkipsThenFires(t *testing.T) {
	pass := false
	sc, clk, got, runs := gatedSched(t, &pass)
	e := msg(alice, "s1", clk.now(), "report")
	e.Every, e.Gate = 10*time.Minute, "make check"
	l := sc.add(e)
	sc.fireDue()
	sc.fireDue()
	cur, _ := sc.get(alice, l.ID)
	if len(*got) != 0 || *runs != 1 || cur.Gated != 1 || cur.GateLast == nil || cur.GateLast.Exit != 1 || cur.Iteration != 0 {
		t.Fatalf("closed gate: delivered %d, gate runs %d, entry %+v", len(*got), *runs, cur)
	}
	if !cur.At.Equal(clk.now().Add(10 * time.Minute)) {
		t.Errorf("next %v, want now+10m", cur.At)
	}
	clk.add(10 * time.Minute)
	sc.fireDue()
	pass = true
	clk.add(10 * time.Minute)
	sc.fireDue() // runs the gate
	if len(*got) != 0 {
		t.Fatal("fired before the gate's result was looked at")
	}
	sc.fireDue() // fires
	if len(*got) != 1 {
		t.Fatalf("open gate: delivered %d", len(*got))
	}
	f := (*got)[0]
	text := scheduledText(f, clk.now(), true)
	if !strings.HasPrefix(text, "[loop 1, run 1, every 10m, gate passed (exit 0; 2 runs gated out): `dunctl loop stop` ends it] report\n\nGate output (exit 0):\n```\n$ make check\nok\n```") {
		t.Errorf("firing:\n%s", text)
	}
	if cur, _ := sc.get(alice, l.ID); cur.Gated != 0 || cur.Iteration != 1 {
		t.Errorf("after firing: %+v", cur)
	}
}

// A self-paced loop's closed gate tries again after selfPaceDefault, or the
// pace loop_ctl last set.
func TestGateSelfPacedRetry(t *testing.T) {
	pass := false
	sc, clk, _, _ := gatedSched(t, &pass)
	e := msg(alice, "s1", clk.now(), "watch")
	e.Every, e.Gate = proto.SelfPaced, "true"
	l := sc.add(e)
	sc.fireDue()
	if cur, _ := sc.get(alice, l.ID); !cur.At.Equal(clk.now().Add(selfPaceDefault)) {
		t.Fatalf("no pace: next %v", cur.At)
	}
	if _, err := sc.loopCtl(alice, "s1", 7*time.Minute, false, nil); err != nil {
		t.Fatal(err)
	}
	clk.add(7 * time.Minute)
	sc.fireDue()
	if cur, _ := sc.get(alice, l.ID); !cur.At.Equal(clk.now().Add(7*time.Minute)) || cur.Gated != 2 {
		t.Errorf("after loop_ctl 7m: %+v", cur)
	}
}

// A gate whose entry was pushed or re-gated while it ran is ignored.
func TestGateResultForAMovedEntry(t *testing.T) {
	sc, clk, got := newSched(t)
	var hold func()
	sc.spawn = func(f func()) { hold = f }
	sc.gate = func(schedEntry, time.Duration) gateResult { return gateResult{block: "x"} }
	e := msg(alice, "s1", clk.now(), "go")
	e.Every, e.Gate = 5*time.Minute, "true"
	l := sc.add(e)
	sc.fireDue()
	if _, ok := sc.earliest(); ok {
		t.Error("a gating entry counted as due")
	}
	if _, err := sc.push(alice, l.ID, time.Time{}, time.Hour); err != nil {
		t.Fatal(err)
	}
	hold()
	clk.add(time.Hour)
	sc.fireDue() // the pushed run: its own gate, not the old result
	if len(*got) != 0 {
		t.Errorf("fired on a result for the old time: %+v", *got)
	}
}

// The gate is a loop's only. /schedule edit sets it and records it as the
// person's; a person's gate stands against the model's loop_ctl.
func TestGateIsTheUsers(t *testing.T) {
	svc, sp, _ := newSvc(t)
	a, _ := svc.Create(alice, t.TempDir(), nil, "")
	g := "true"
	if rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now().Add(time.Hour), Text: "x", Gate: &g}); !strings.Contains(rep.Error, "for a loop") {
		t.Errorf("gate on a message: %+v", rep)
	}
	rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now().Add(time.Hour), Every: time.Hour, Text: "x"})
	if rep.Error != "" {
		t.Fatalf("loop add: %s", rep.Error)
	}
	rep = schedReq(t, svc, sp, a, proto.SchedReq{Action: "edit", ID: rep.Sched.Entry.ID, Gate: &g})
	if rep.Error != "" || rep.Sched.Entry.Gate != "true" || rep.Sched.Entry.GateBy != "person" || rep.Sched.Entry.Text != "x" {
		t.Fatalf("edit --gate: %+v", rep)
	}
	id := rep.Sched.Entry.ID
	other := "sleep 1"
	if rep = schedReq(t, svc, sp, a, proto.SchedReq{Action: "loop_ctl", Gate: &other}); !strings.Contains(rep.Error, "stands") {
		t.Errorf("the model changing the person's gate: %+v", rep)
	}
	empty := ""
	if rep = schedReq(t, svc, sp, a, proto.SchedReq{Action: "loop_ctl", Gate: &empty}); !strings.Contains(rep.Error, "stands") {
		t.Errorf("the model removing the person's gate: %+v", rep)
	}
	if e, _ := svc.sched.get(alice, id); e.Gate != "true" || e.GateBy != "person" {
		t.Errorf("the person's gate moved: %+v", e)
	}
	if rep = schedReq(t, svc, sp, a, proto.SchedReq{Action: "edit", ID: id, Gate: &empty}); rep.Error != "" || rep.Sched.Entry.Gate != "" || rep.Sched.Entry.GateBy != "" {
		t.Errorf("edit --gate '': %+v", rep)
	}
	if rep = schedReq(t, svc, sp, a, proto.SchedReq{Action: "loop_ctl", Gate: &g}); rep.Error != "" || rep.Sched.Entry.Gate != "true" || rep.Sched.Entry.GateBy != "model" {
		t.Errorf("the model's own gate once the person cleared it: %+v", rep)
	}
}

// Gates and their state survive a restart; a schedule.json from before
// gates loads.
func TestGatePersists(t *testing.T) {
	sc, clk, _ := newSched(t)
	e := msg(alice, "s1", clk.now().Add(time.Hour), "go")
	e.Every, e.Gate, e.Gated, e.Pace = proto.SelfPaced, `test -s "$f"`, 3, 9*time.Minute
	e.GateLast = &proto.GateRun{At: clk.now(), Exit: 1, First: "empty"}
	l := sc.add(e)
	re, err := loadScheduler(sc.path, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := re.get(alice, l.ID)
	if got.Gate != e.Gate || got.Gated != 3 || got.Pace != 9*time.Minute || got.GateLast == nil || got.GateLast.First != "empty" || got.GateLast.Exit != 1 {
		t.Errorf("reloaded %+v", got)
	}

	old := filepath.Join(t.TempDir(), "schedule.json")
	if err := os.WriteFile(old, []byte(`{"next":4,"entries":[{"id":4,"session":"s1","at":"2026-10-27T15:00:00Z","every":600000000000,"text":"old","created":"2026-10-27T14:00:00Z","iteration":2,"owner":"alice","fired":"2026-10-27T14:50:00Z"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	re, err = loadScheduler(old, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := re.get("alice", 4); err != nil || got.Gate != "" || got.GateLast != nil || got.Iteration != 2 || got.Every != 10*time.Minute {
		t.Errorf("old file: %+v %v", got, err)
	}
}

// --- the real gate: bash, in the workspace ---

// waitGate waits for entry id's gate to have run.
func waitGate(t *testing.T, svc *Service, id int) schedEntry {
	t.Helper()
	var e schedEntry
	if !testwait.Eventually(t, func() bool {
		got, err := svc.sched.get(alice, id)
		e = got
		return err == nil && got.GateLast != nil
	}) {
		t.Fatalf("loop %d: the gate never ran", id)
	}
	return e
}

func addGated(t *testing.T, svc *Service, sp *fakeSpawner, a, gate string) int {
	t.Helper()
	rep := schedReq(t, svc, sp, a, proto.SchedReq{Action: "add", At: time.Now(), Every: 10 * time.Minute, Text: "look", Gate: &gate})
	if rep.Error != "" {
		t.Fatal(rep.Error)
	}
	svc.sched.eng.Poke()
	return rep.Sched.Entry.ID
}

// An open gate fires the loop with its output inline: it ran in the
// workspace, stderr with stdout.
func TestGatePassInline(t *testing.T) {
	svc, sp, _ := newSvc(t)
	ws := t.TempDir()
	a, _ := svc.Create(alice, ws, nil, "")
	id := addGated(t, svc, sp, a, `echo "in $(pwd)"; echo oops >&2`)
	got := waitRecord(t, sp, "user "+a+": [loop ")
	real, _ := filepath.EvalSymlinks(ws)
	for _, want := range []string{"gate passed (exit 0)", "] look\n\nGate output (exit 0):\n```\n$ echo", "in " + real + "\noops\n```"} {
		if !strings.Contains(got, want) {
			t.Errorf("firing lacks %q:\n%s", want, got)
		}
	}
	if e, _ := svc.sched.get(alice, id); e.Iteration != 1 || e.Gated != 0 || e.GateLast == nil || e.GateLast.First != "in "+real {
		t.Errorf("after: %+v", e)
	}
}

// A large output is clipped as exec clips it and saved whole in the
// session's jobs dir, where the model reads it with no grant; old saves
// beyond gateKeep go.
func TestGateSpills(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	svc, sp, _ := newSvc(t)
	ws := t.TempDir()
	a, _ := svc.Create(alice, ws, nil, "")
	ses, _ := svc.Get(alice, a)
	if !testwait.Eventually(t, ses.privateTmp) { // its ready lists proto.CapPrivateTmp
		t.Fatal("the engine's ready never said private-tmp")
	}
	dir := harness.JobsDir(harness.SessionFile(ws, a))
	if !strings.HasPrefix(dir, tmp) {
		t.Fatalf("jobs dir %s not under TMPDIR", dir)
	}
	_ = os.MkdirAll(dir, 0o700)
	id := addGated(t, svc, sp, a, "seq 1 20000")
	got := waitRecord(t, sp, "user "+a+": [loop ")
	path := filepath.Join(dir, fmt.Sprintf("gate-%d-1.out", id))
	for _, want := range []string{"characters elided — saved to " + path, `read({path:"` + path + `", grep:`, "\n1\n2\n", "\n20000\n```"} {
		if !strings.Contains(got, want) {
			t.Errorf("firing lacks %q", want)
		}
	}
	if len(got) > 25000 {
		t.Errorf("firing is %d bytes: not clipped", len(got))
	}
	b, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(b), "$ seq 1 20000\n\n1\n") || !strings.HasSuffix(string(b), "\n20000\n") {
		t.Errorf("saved: %v %.40q", err, b)
	}
	// The newest gateKeep saves of a loop stay; another loop's are not touched.
	for r := 1; r <= 8; r++ {
		_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("gate-77-%d.out", r)), nil, 0o600)
	}
	_ = os.WriteFile(filepath.Join(dir, "gate-78-1.out"), nil, 0o600)
	pruneGates(dir, 77)
	left, _ := filepath.Glob(filepath.Join(dir, "gate-77-*.out"))
	if len(left) != gateKeep || !strings.HasSuffix(left[0], "gate-77-4.out") {
		t.Errorf("kept %v", left)
	}
	if _, err := os.Stat(filepath.Join(dir, "gate-78-1.out")); err != nil {
		t.Errorf("another loop's save went: %v", err)
	}

	// one long line: page by offset, not grep.
	block := gateBlock(schedEntry{ID: 9, Entry: trigger.Entry{Gate: "cat blob"}}, strings.Repeat("x", 30000), dir, nil)
	if !strings.Contains(block, "ONE long line") || !strings.Contains(block, "gate-9-1.out") {
		t.Errorf("long line:\n%.300s", block)
	}
}

// A closed gate starts no engine and sends nothing; the count goes up.
func TestGateFailStartsNoEngine(t *testing.T) {
	svc, sp, _ := newSvc(t)
	a, _ := svc.Create(alice, t.TempDir(), nil, "")
	if err := svc.Stop(alice, a); err != nil {
		t.Fatal(err)
	}
	sp.mu.Lock()
	spawns := len(sp.spawns)
	sp.mu.Unlock()
	id := addGated(t, svc, sp, a, "echo not yet; exit 3")
	sp.mu.Lock()
	spawns2 := len(sp.spawns)
	sp.mu.Unlock()
	e := waitGate(t, svc, id)
	// The closed gate's result moved the loop on with it (gateDone): a
	// look at the schedule now fires nothing, and anything it fired would
	// have started the engine before it returned.
	svc.sched.fireDue()
	if e.GateLast.Exit != 3 || e.GateLast.First != "not yet" || e.Gated != 1 || e.Iteration != 0 {
		t.Errorf("after a closed gate: %+v %+v", e, e.GateLast)
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	// The add itself went through the engine (a peer request): count after it.
	if len(sp.spawns) != spawns2 {
		t.Errorf("spawns %d → %d (before the add: %d)", spawns2, len(sp.spawns), spawns)
	}
	for _, r := range sp.got {
		if strings.Contains(r, "[loop ") {
			t.Errorf("delivered %q", r)
		}
	}
}

// A gate that runs past its time is killed, and counts as closed.
func TestGateTimeout(t *testing.T) {
	old := gateTimeoutMax
	gateTimeoutMax = 300 * time.Millisecond
	t.Cleanup(func() { gateTimeoutMax = old })
	start := time.Now()
	out, run := execGate(context.Background(), "echo started; sleep 30", t.TempDir(), gateTimeoutMax)
	if !run.TimedOut || run.Passed() || !strings.Contains(out, "started") || !strings.Contains(run.First, "timed out") {
		t.Errorf("run %+v out %q", run, out)
	}
	if d := time.Since(start); d > 20*time.Second { // a bound well under sleep 30 it proves is skipped (busy boxes are slow: docs/notes/test-times.md)
		t.Errorf("took %s", d)
	}
	gateTimeoutMax = 5 * time.Minute
	if d := gateTimeout(schedEntry{Entry: trigger.Entry{Every: time.Minute}}); d != 30*time.Second {
		t.Errorf("1m loop's bound %s", d)
	}
	if d := gateTimeout(schedEntry{Entry: trigger.Entry{Every: 4 * time.Minute}}); d != 2*time.Minute {
		t.Errorf("4m loop's bound %s, want half", d)
	}
	if d := gateTimeout(schedEntry{Entry: trigger.Entry{Every: proto.SelfPaced}}); d != 5*time.Minute {
		t.Errorf("self-paced bound %s", d)
	}
	// A cron loop's bound is under half its pace to the next named minute:
	// a per-minute expression gets 30s, so a slow gate cannot eat the runs
	// between; a daily one is far enough out that the max applies.
	at := time.Date(2026, 10, 27, 14, 0, 0, 0, time.Local)
	if d := gateTimeout(schedEntry{Entry: trigger.Entry{Cron: "* * * * *", At: at}}); d != 30*time.Second {
		t.Errorf("per-minute cron bound %s, want half of 1m", d)
	}
	if d := gateTimeout(schedEntry{Entry: trigger.Entry{Cron: "0 2 * * *", At: at}}); d != 5*time.Minute {
		t.Errorf("daily cron bound %s, want the max (next named minute is 12h out)", d)
	}
}

// --- the model's gate: the session's isolation, the person's bound ---

// addModelGated adds a loop for session a due now, carrying gate g as the
// model set it (loop_ctl records it that way: SchedEntry.GateBy model).
func addModelGated(t *testing.T, svc *Service, a, g string) int {
	t.Helper()
	e := msg(alice, a, time.Now(), "look")
	e.Every, e.Gate, e.GateBy = 10*time.Minute, g, gateByModel
	l := svc.sched.add(e)
	svc.sched.eng.Poke()
	return l.ID
}

// A model-set gate runs inside the session's isolation — the docker
// backend, the worktree — not on the host, and the loop fires only once
// it has run; a person's gate on the same fixture still runs on the host.
func TestModelGateRunsInsideSessionIsolation(t *testing.T) {
	type run struct {
		kind, dir, image, cmd string
		network               bool
	}
	var mu sync.Mutex
	var calls []run
	snapshot := func() []run {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls)
	}
	old := gateRunner
	gateRunner = func(_ context.Context, iso gateIsolation, sessionFile, cmd string, _ time.Duration) (string, proto.GateRun) {
		mu.Lock()
		calls = append(calls, run{iso.kind, iso.dir, iso.image, cmd, iso.network})
		mu.Unlock()
		return "ran in isolation", proto.GateRun{Exit: 0, First: "ran in isolation"}
	}
	t.Cleanup(func() { gateRunner = old })

	// A --docker session: the model's gate is given the docker isolation,
	// in the session's own image.
	// The folders are made before the service: cleanups run last-first, so
	// the service closes before they are removed (it may still write in them).
	ws, ws2, wt, ws3, ws4 := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	svc, sp, _ := newSvc(t)
	a, err := svc.Create(alice, ws, []string{"--docker", "dun:local"}, "")
	if err != nil {
		t.Fatal(err)
	}
	addModelGated(t, svc, a, "echo hi")
	got := waitRecord(t, sp, "user "+a+": [loop ") // fired only after the gate ran
	if !strings.Contains(got, "ran in isolation") {
		t.Errorf("the firing lacks the model gate's output:\n%s", got)
	}
	real, _ := filepath.EvalSymlinks(ws)
	got1 := snapshot()
	if len(got1) != 1 || got1[0].kind != "docker" || got1[0].image != "dun:local" ||
		got1[0].cmd != "echo hi" || (got1[0].dir != ws && got1[0].dir != real) || !got1[0].network {
		t.Fatalf("the gate was given %+v, want docker dun:local in %s with egress on (the engine's --docker-network default)", got1, ws)
	}

	// A --worktree session whose engine reported its worktree: the model's
	// gate is given the worktree.
	b, err := svc.Create(alice, ws2, []string{"--worktree"}, "")
	if err != nil {
		t.Fatal(err)
	}
	ses, _ := svc.Get(alice, b)
	ses.actMu.Lock()
	ses.worktree = wt
	ses.actMu.Unlock()
	id2 := addModelGated(t, svc, b, "echo wt")
	_ = waitGate(t, svc, id2)
	got2 := snapshot()
	if len(got2) != 2 || got2[1].kind != "worktree" || got2[1].dir != wt {
		t.Fatalf("the gate was given %+v, want worktree in %s", got2, wt)
	}

	// A --docker session whose flag carries NO image: the PRESENCE of the
	// flag is the docker kind, so the gate is still isolated — in dun's
	// default image — and never falls through to the host path.
	c, err := svc.Create(alice, ws3, []string{"--docker="}, "")
	if err != nil {
		t.Fatal(err)
	}
	id3 := addModelGated(t, svc, c, "echo default image")
	_ = waitGate(t, svc, id3)
	got4 := snapshot()
	if len(got4) != 3 || got4[2].kind != "docker" || got4[2].image != gateDockerImage || !got4[2].network {
		t.Fatalf("the gate was given %+v, want docker %s with egress on", got4, gateDockerImage)
	}

	// Dun's "true" sentinel resolves to the same default, and an explicit
	// --docker-network=false turns the gate's egress off, as the engine's
	// flag parser reads it.
	d, err := svc.Create(alice, ws4, []string{"--docker=true", "--docker-network=false"}, "")
	if err != nil {
		t.Fatal(err)
	}
	id4 := addModelGated(t, svc, d, "echo no egress")
	_ = waitGate(t, svc, id4)
	got5 := snapshot()
	if len(got5) != 4 || got5[3].kind != "docker" || got5[3].image != gateDockerImage || got5[3].network {
		t.Fatalf("the gate was given %+v, want docker %s with egress off", got5, gateDockerImage)
	}

	// The absence case: a person's gate on the --docker session runs on
	// the host, in the workspace, as today — the isolation runner is not
	// called for it.
	pid := addGated(t, svc, sp, a, `echo "host $(pwd)"`)
	pe := waitGate(t, svc, pid)
	if pe.GateLast == nil || !strings.Contains(pe.GateLast.First, "host "+real) {
		t.Errorf("the person's gate did not run on the host in the workspace: %+v %+v", pe, pe.GateLast)
	}
	if got3 := snapshot(); len(got3) != 4 {
		t.Errorf("the person's gate went through the isolation runner: %+v", got3)
	}
}

// A model-set gate that sleeps past the bound is killed at the same limit
// a person-set gate of the same kind is, GateLast records TimedOut, and
// the loop moves on by its pace — as TestGateTimeout shows for a person's
// gate at the exec layer.
func TestModelGateBoundedAsPersonGate(t *testing.T) {
	old := gateTimeoutMax
	gateTimeoutMax = 300 * time.Millisecond
	t.Cleanup(func() { gateTimeoutMax = old })

	svc, sp, _ := newSvc(t)
	a, _ := svc.Create(alice, t.TempDir(), nil, "")
	id := addModelGated(t, svc, a, "echo started; sleep 30")
	e := waitGate(t, svc, id)
	if e.GateLast == nil || !e.GateLast.TimedOut || e.Gated != 1 || e.Iteration != 0 {
		t.Fatalf("after a timed-out model gate: %+v %+v", e, e.GateLast)
	}
	if !strings.Contains(e.GateLast.First, "timed out") {
		t.Errorf("gate run: %+v", e.GateLast)
	}
	// The loop moved on by its pace: nothing delivered, next run in the
	// future by the interval. A look at the schedule now delivers what it
	// fires before it returns; the engine has read it after a sync.
	svc.sched.fireDue()
	engineSynced(t, svc, sp, a)
	for _, r := range sp.received() {
		if strings.Contains(r, "[loop ") {
			t.Errorf("delivered %q", r)
		}
	}
	if cur, _ := svc.sched.get(alice, id); !cur.At.After(time.Now()) {
		t.Errorf("next run %v, want after now", cur.At)
	}

	// The bound is the person gate's, whoever set the gate: a fixed loop
	// under half its interval, else the max (asserted as TestGateTimeout
	// asserts them for a person's gate).
	gateTimeoutMax = 5 * time.Minute
	for _, c := range []struct {
		every time.Duration
		want  time.Duration
	}{
		{time.Minute, 30 * time.Second},
		{4 * time.Minute, 2 * time.Minute},
		{proto.SelfPaced, 5 * time.Minute},
	} {
		e := schedEntry{Entry: trigger.Entry{Every: c.every, GateBy: gateByModel}}
		if d := gateTimeout(e); d != c.want {
			t.Errorf("%v loop's bound %s, want %s", c.every, d, c.want)
		}
	}
}

// readyTracked waits until a's engine's ready event reached dund (its
// build tracked).
func readyTracked(t *testing.T, svc *Service, a, build string) *session {
	t.Helper()
	ses, err := svc.Get(alice, a)
	if err != nil {
		t.Fatal(err)
	}
	if !testwait.Eventually(t, func() bool {
		ses.actMu.Lock()
		defer ses.actMu.Unlock()
		return ses.engBuild == build
	}) {
		t.Fatalf("no ready of %s", build)
	}
	return ses
}

// An engine before v0.27 (its ready lists no proto.CapPrivateTmp) reads
// its jobs dir at <temp>/dun-jobs/<id>: a large gate output is saved
// there, where it reads with no grant, when that dir is this user's; a
// world-writable one is refused, the reason under the block, nothing
// written. dund re-execs onto a new build while such engines stay up.
// Remove after v0.27.x.
func TestGateSpills_OldEngineReadsTheLegacyJobsDir(t *testing.T) {
	tmp, err := os.MkdirTemp("", "gso-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	t.Setenv("TMPDIR", tmp)
	svc, sp, _ := newSvc(t)
	sp.oldTmp.Store(true)
	sp.mu.Lock()
	sp.ready = "v0.26.9"
	sp.mu.Unlock()
	ws := t.TempDir()
	a, _ := svc.Create(alice, ws, nil, "")
	ses := readyTracked(t, svc, a, "v0.26.9")
	if ses.privateTmp() {
		t.Fatal("an engine with no private-tmp cap read as new")
	}
	sf := harness.SessionFile(ws, a)
	legacy := harness.LegacyJobsDir(sf)
	if legacy != filepath.Join(tmp, "dun-jobs", a) {
		t.Fatalf("legacy dir %s", legacy)
	}
	// The old engine made it, as it does at its start.
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	id := addGated(t, svc, sp, a, "seq 1 20000")
	got := waitRecord(t, sp, "user "+a+": [loop ")
	path := filepath.Join(legacy, fmt.Sprintf("gate-%d-1.out", id))
	if !strings.Contains(got, "saved to "+path) {
		t.Errorf("not saved where the old engine reads:\n%.400s", got)
	}
	if b, err := os.ReadFile(path); err != nil || !strings.HasPrefix(string(b), "$ seq 1 20000\n") {
		t.Errorf("saved: %v", err)
	}
	if _, err := os.Stat(harness.JobsDir(sf)); err == nil {
		t.Error("the private jobs dir was made for an old engine")
	}

	// World-writable (another user's, or left open): refused, with why.
	if err := os.Chmod(legacy, 0o777); err != nil {
		t.Fatal(err)
	}
	dir, derr := gateJobsDir(false, sf)
	block := gateBlock(schedEntry{ID: 9, Entry: trigger.Entry{Gate: "cat big"}}, strings.Repeat("y\n", 20000), dir, derr)
	if dir != "" || !strings.Contains(block, "The whole output was not saved: this session's engine is older than v0.27") {
		t.Errorf("a 0777 legacy dir: %q\n%.300s", dir, block)
	}
	if left, _ := filepath.Glob(filepath.Join(legacy, "gate-9-*")); len(left) != 0 {
		t.Errorf("written into a 0777 dir: %v", left)
	}
	// A current engine: the private dir.
	if d, err := gateJobsDir(true, sf); err != nil || d != harness.JobsDir(sf) {
		t.Errorf("new engine: %s %v", d, err)
	}
}

// An adopted engine says its layout in its link hello: one with
// proto.CapPrivateTmp reads the private dir, one without (before v0.27,
// up across dund's re-exec) the legacy one. No engine running: dund's next
// start is its own build. Remove after v0.27.x.
func TestPrivateTmp_ByLinkHello(t *testing.T) {
	newEng := &session{eng: &linkEngine{hello: proto.LinkHello{Caps: []string{proto.CapPrivateTmp}}}, running: true}
	oldEng := &session{eng: &linkEngine{hello: proto.LinkHello{Version: "v0.26.0-dev.829"}}, running: true}
	if !newEng.privateTmp() || oldEng.privateTmp() || !(&session{}).privateTmp() {
		t.Errorf("new %v old %v none %v", newEng.privateTmp(), oldEng.privateTmp(), (&session{}).privateTmp())
	}
}

// A gate under way when Close or Detach begins ends with it, cut: the
// entry is left as it was (no gated run, no last run, not moved), Close
// and Detach return after the gate ended, and nothing writes the
// schedule after them.
func TestCloseCutsARunningGate(t *testing.T)  { cutGate(t, (*Service).Close) }
func TestDetachCutsARunningGate(t *testing.T) { cutGate(t, (*Service).Detach) }

func cutGate(t *testing.T, end func(*Service)) {
	ws, marks := t.TempDir(), t.TempDir() // before the service: it closes first
	svc, sp, _ := newSvc(t)
	a, _ := svc.Create(alice, ws, nil, "")
	started := filepath.Join(marks, "started")
	// The gate's shell writes its pid; the kill reaps it (trigger.Shell).
	id := addGated(t, svc, sp, a, "echo $$ > "+started+".tmp; mv "+started+".tmp "+started+"; exec tail -f /dev/null")
	var pid int
	testwait.Until(t, "the gate runs", 0, func() bool {
		b, err := os.ReadFile(started)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil
	})
	was, err := svc.sched.get(alice, id)
	if err != nil {
		t.Fatal(err)
	}
	end(svc)
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("returned with the gate's process %d there: %v", pid, err)
	}
	saved, err := os.ReadFile(svc.sched.path)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := loadScheduler(svc.sched.path, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	for _, sc := range []*scheduler{svc.sched, loaded} {
		e, err := sc.get(alice, id)
		if err != nil || e.Gated != 0 || e.GateLast != nil || !e.At.Equal(was.At) {
			t.Errorf("the cut gate was filed: %v %+v (was at %v)", err, e, was.At)
		}
	}
	svc.sched.add(msg(alice, a, time.Now().Add(time.Hour), "after the end"))
	if now, _ := os.ReadFile(svc.sched.path); !bytes.Equal(now, saved) {
		t.Fatalf("the schedule was written after the end:\n%s", now)
	}
}

// A gate that never ends (a docker gate whose daemon hangs: its stop takes
// no context) does not hold Detach past stopGrace, and when it ends at
// last it saves nothing.
func TestDetachDoesNotWaitOnAGateThatNeverEnds(t *testing.T) {
	ws := t.TempDir()
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	old := gateRunner
	gateRunner = func(context.Context, gateIsolation, string, string, time.Duration) (string, proto.GateRun) {
		once.Do(func() { close(started) })
		<-release // ctx ignored, as docker stop's
		return "", proto.GateRun{Exit: 1, First: "late"}
	}
	t.Cleanup(func() { gateRunner = old })
	svc, _, _ := newSvc(t)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}) // before svc.Close (cleanups run last-first): Close waits on the gate
	a, _ := svc.Create(alice, ws, nil, "")
	addModelGated(t, svc, a, "true")
	select {
	case <-started:
	case <-testwait.After(t):
		t.Fatal("the gate never started")
	}
	svc.Detach() // returns past stopGrace with the gate still running
	saved, err := os.ReadFile(svc.sched.path)
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	svc.sched.eng.Close(0) // the gate's late end, filed
	if now, _ := os.ReadFile(svc.sched.path); !bytes.Equal(now, saved) {
		t.Fatalf("the late gate wrote the schedule:\n%s", now)
	}
}
