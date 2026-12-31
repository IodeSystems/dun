package acpgw

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/std/testwait"
)

// The bridge tests' duns: the test binary as a dun that loads sessions
// (as dun acp does: dund's session goes on), at version v.
func bridgeDun(t *testing.T, bin, v string) {
	t.Helper()
	env := fakeDunEnv(v, "")
	env[fakeLoadEnv] = "1"
	fakeBin(t, bin, "dun", env)
}

const (
	bridgeOld = "v0.26.0-rc.2.dev.487"
	bridgeNew = "v0.26.0-rc.2.dev.519"
)

// procOf is session sid's process now (nil asleep or moving).
func procOf(a *Agent, sid string) *process {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.sessions[sid]; s != nil {
		return s.proc
	}
	return nil
}

func waitGone(t *testing.T, p *process) {
	t.Helper()
	testwait.Until(t, "the old bridge to exit", 0, func() bool {
		select {
		case <-p.done:
			return true
		default:
			return false
		}
	})
}

// restoredOf is a session_restored note's sessionId and message.
func restoredOf(g got) (string, string) {
	var p struct {
		SessionID string `json:"sessionId"`
		Message   string `json:"message"`
	}
	_ = json.Unmarshal(g.Params, &p)
	return p.SessionID, p.Message
}

// dun updated under two sessions (Carl 2026-12-18): the idle one moves to
// the new build at once, loaded again in a new bridge, its desk told; the
// one whose turn waits on the person's question is not cut: the question
// stays open and answerable on the old bridge, and the session moves when
// its turn ends. Each is pinned to the new build, and the old bridges exit.
func TestBridgesFollowAnUpdate(t *testing.T) {
	t.Parallel()
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	bridgeDun(t, bin, bridgeOld)
	g := newDetGW(t, Config{}, home, uh, bin, nil)
	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	idle := d.newSessionIn(cwd)
	d.promptAll(idle, "hello")
	asking := d.newSessionIn(cwd)
	d.request("session/prompt", prompt(asking, "ask"))
	q, _ := d.until("the question", isMethod("session/request_permission"))
	a := g.s.agent("dun.local-bin")
	oldIdle, oldAsking := procOf(a, idle), procOf(a, asking)
	if oldIdle == nil || oldAsking == nil {
		t.Fatal("no processes")
	}

	bridgeDun(t, bin, bridgeNew) // `dun update`: the file replaced
	ans := g.agents(t)           // the desk's look sees the file changed
	row, _ := agentNamed(ans, "dun.local-bin")
	if row.Version != bridgeNew {
		t.Fatalf("the install: %+v", row)
	}
	if b := row.Bridges; b == nil || b.Older != 1 || b.Waiting != 1 || b.Running != bridgeOld {
		t.Fatalf("bridges: %+v", row.Bridges)
	}
	n, _ := d.until("the idle session's move", isMethod(noteSessionRestored))
	if sid, m := restoredOf(n); sid != idle || !strings.Contains(m, "dun was updated") || !strings.Contains(m, bridgeNew) {
		t.Fatalf("note: %s", n.Params)
	}
	waitGone(t, oldIdle)
	if seen := d.promptAll(idle, "hello"); len(seen) == 0 || chunkText(seen[len(seen)-1]) != "agent_message_chunk:hi" {
		t.Fatalf("after the move: %+v", seen)
	}
	if h := headerOf(t, home, "dun.local-bin", idle); h.Agent == nil || h.Agent.Version != bridgeNew {
		t.Fatalf("the idle session's pin: %+v", h.Agent)
	}
	if procOf(a, asking) != oldAsking {
		t.Fatal("the asking session was moved mid-turn")
	}

	// Another look moves nothing more while the question is open.
	g.agents(t)
	if procOf(a, asking) != oldAsking {
		t.Fatal("moved mid-turn on the second look")
	}
	// The question is answered on the bridge that asked it; the turn ends;
	// then the session moves.
	d.respond(q.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}})
	c, _ := d.until("the answer", isMethod("session/update"))
	if chunkText(c) != "agent_message_chunk:answer:allow" {
		t.Fatalf("after the answer: %s", c.Params)
	}
	n, _ = d.until("the asking session's move", isMethod(noteSessionRestored))
	if sid, _ := restoredOf(n); sid != asking {
		t.Fatalf("note: %s", n.Params)
	}
	waitGone(t, oldAsking)
	d.promptAll(asking, "hello")
	if h := headerOf(t, home, "dun.local-bin", asking); h.Agent == nil || h.Agent.Version != bridgeNew {
		t.Fatalf("the asking session's pin: %+v", h.Agent)
	}
	row, _ = agentNamed(g.agents(t), "dun.local-bin")
	if row.Bridges != nil {
		t.Fatalf("bridges after both moved: %+v", row.Bridges)
	}
	if got := a.running(); got > 3 { // the two sessions' bridges and at most the probe
		t.Fatalf("%d processes run", got)
	}
}

// bridgeState is what the watcher reads for agent id, for a failure's log:
// the detection's row, the install it trusts, and each session's process
// and the flags that make follow wait (bridges.go Agent.follow).
func bridgeState(s *Server, id string) string {
	var b strings.Builder
	r, ok := s.describe(id)
	fmt.Fprintf(&b, "detected %v: ok=%v found=%q version=%q file=%q now=%q\n", ok, r.OK(), r.Found, r.Version, r.file, rowFile(r.Found))
	in, ok := s.installOf(id)
	fmt.Fprintf(&b, "installOf: %v %q runsDun=%v\n", ok, in.version, s.runsDun())
	a := s.agent(id)
	if a == nil {
		return b.String() + "no agent\n"
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	busy := map[*process]bool{}
	for _, o := range a.out {
		busy[o.proc] = true
	}
	for _, r := range a.in {
		busy[r.proc] = true
	}
	for _, ss := range a.sessions {
		p := ss.proc
		if p == nil {
			fmt.Fprintf(&b, "session %s: no process\n", ss.id)
			continue
		}
		fmt.Fprintf(&b, "session %s: version=%q older=%v stopping=%v ready=%v prompting=%v busy=%v waking=%v restoring=%v pending=%d info=%v follow=%v\n",
			ss.id, p.version, ok && p.older(in), p.stopping, p.isReady, ss.prompting, busy[p], ss.waking, ss.restoring != nil, len(ss.pending), ss.info != nil, ss.follow)
	}
	return b.String()
}

// A dun updated from a terminal, with no desk looking: the watcher sees it.
func TestBridgesWatcher(t *testing.T) {
	t.Parallel()
	watch := watchEvery(20 * time.Millisecond)
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	bridgeDun(t, bin, bridgeOld)
	g := newDetGW(t, Config{}, home, uh, bin, nil, watch)
	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	p := procOf(g.s.agent("dun.local-bin"), sid)
	t.Cleanup(func() {
		if t.Failed() { // a move that never came: what the watcher read (aw4 i_1max116n25066sfm27yjr7)
			t.Logf("bridge state:\n%s", bridgeState(g.s, "dun.local-bin"))
		}
	})
	bridgeDun(t, bin, bridgeNew)
	n, _ := d.until("the move", isMethod(noteSessionRestored))
	if s, m := restoredOf(n); s != sid || !strings.Contains(m, bridgeNew) {
		t.Fatalf("note: %s", n.Params)
	}
	waitGone(t, p)
	d.promptAll(sid, "hello")
}

// busyStarts is a Detector.Start that refuses the next n starts as busy
// (ETXTBSY: arm it with set) and, while held, blocks each start until
// released, telling entered.
type busyStarts struct {
	mu      sync.Mutex
	n       int
	hold    chan struct{} // nil: no hold
	entered chan struct{}
}

func (b *busyStarts) set(n int) { b.mu.Lock(); b.n = n; b.mu.Unlock() }

func (b *busyStarts) left() int { b.mu.Lock(); defer b.mu.Unlock(); return b.n }

func (b *busyStarts) start(cmd *exec.Cmd) error {
	b.mu.Lock()
	refuse := b.n > 0
	if refuse {
		b.n--
	}
	hold, entered := b.hold, b.entered
	b.mu.Unlock()
	if refuse {
		return &fs.PathError{Op: "fork/exec", Path: cmd.Path, Err: syscall.ETXTBSY}
	}
	if hold != nil {
		entered <- struct{}{}
		<-hold
	}
	return cmd.Start()
}

// A dun rewritten under a running session whose probes fail for this
// moment's reason, twice (its start refused as busy past busyTries, as
// under load in CI: aw4 i_1max116n25066sfm27yjr7): the row is a failure
// and the agent gone, never the file's verdict; the watcher's background
// look probes the file again, unchanged, each tick, until it verifies, and
// the session moves.
func TestBridgesWatcherAfterABusyProbe(t *testing.T) {
	t.Parallel()
	watch := watchEvery(20 * time.Millisecond)
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	bridgeDun(t, bin, bridgeOld)
	var busy busyStarts
	g := newDetGW(t, Config{}, home, uh, bin, nil, watch, func(d *Detector) { d.Start = busy.start })
	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	p := procOf(g.s.agent("dun.local-bin"), sid)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("bridge state:\n%s", bridgeState(g.s, "dun.local-bin"))
		}
	})
	busy.set(2 * (busyTries + 1)) // the new file's first two probes, all their tries
	bridgeDun(t, bin, bridgeNew)
	n, _ := d.until("the move", isMethod(noteSessionRestored))
	if s, m := restoredOf(n); s != sid || !strings.Contains(m, bridgeNew) {
		t.Fatalf("note: %s", n.Params)
	}
	if left := busy.left(); left != 0 {
		t.Fatalf("%d busy starts not taken: the probes did not fail twice", left)
	}
	waitGone(t, p)
	d.promptAll(sid, "hello")
}

// A request does not wait on the re-probe of a row that failed
// transiently: /agents answers the last row while the watcher's background
// look is in that probe; then the background look verifies it.
func TestAgentsDoNotWaitOnATransientReprobe(t *testing.T) {
	t.Parallel()
	watch := watchEvery(time.Hour) // testlint:timer no tick: the test runs the watcher's look itself
	uh, home := t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	bridgeDun(t, bin, bridgeOld)
	var busy busyStarts
	g := newDetGW(t, Config{}, home, uh, bin, nil, watch, func(d *Detector) { d.Start = busy.start })
	busy.set(busyTries + 1)
	bridgeDun(t, bin, bridgeNew)
	g.agents(t) // sees the file changed; its probe is refused as busy
	if r, _ := g.s.describe("dun.local-bin"); r.OK() || !r.transient {
		t.Fatalf("after the busy probe: %+v", r)
	}

	hold := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(hold) }) }
	t.Cleanup(release)
	busy.mu.Lock()
	busy.hold, busy.entered = hold, make(chan struct{}, 1)
	entered := busy.entered
	busy.mu.Unlock()
	looked := make(chan struct{})
	go func() { defer close(looked); g.s.watchLook() }()
	select {
	case <-entered:
	case <-testwait.After(t):
		t.Fatal("the background look did not probe the transient row")
	}
	answered := make(chan int, 1)
	go func() {
		req, _ := http.NewRequest("GET", g.hs.URL+"/agents", nil)
		req.Header.Set("Authorization", "Bearer tok")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			answered <- 0
			return
		}
		res.Body.Close()
		answered <- res.StatusCode
	}()
	select {
	case code := <-answered:
		if code != 200 {
			t.Fatalf("/agents: %d", code)
		}
	case <-testwait.After(t):
		t.Fatal("/agents waited on the background re-probe")
	}
	if r, _ := g.s.describe("dun.local-bin"); r.OK() {
		t.Fatalf("verified before the probe was let go: %+v", r)
	}
	busy.mu.Lock()
	busy.hold = nil
	busy.mu.Unlock()
	release()
	select {
	case <-looked:
	case <-testwait.After(t):
		t.Fatal("the background look did not end")
	}
	if r, _ := g.s.describe("dun.local-bin"); !r.OK() || r.Version != bridgeNew {
		t.Fatalf("after the background look: %+v", r)
	}
}

// The desk's Restart: POST /agents/follow moves that agent's bridges now.
func TestBridgesFollowRoute(t *testing.T) {
	t.Parallel()
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	bridgeDun(t, bin, bridgeOld)
	g := newDetGW(t, Config{}, home, uh, bin, nil)
	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	if _, code, _ := g.do(t, "POST", "/agents/follow", `{"id":"nope"}`); code != 400 {
		t.Fatalf("no such agent: %d", code)
	}
	// Nothing changed: nothing moves.
	if ans, code, body := g.do(t, "POST", "/agents/follow", `{"id":"dun.local-bin"}`); code != 200 || len(ans.Agents) != 1 || ans.Agents[0].Bridges != nil {
		t.Fatalf("follow, unchanged: %d %s", code, body)
	}
	p := procOf(g.s.agent("dun.local-bin"), sid)
	bridgeDun(t, bin, bridgeNew)
	if _, code, body := g.do(t, "POST", "/agents/follow", `{"id":"dun.local-bin"}`); code != 200 {
		t.Fatalf("follow: %d %s", code, body)
	}
	d.until("the move", isMethod(noteSessionRestored))
	waitGone(t, p)
	d.promptAll(sid, "hello")
	if h := headerOf(t, home, "dun.local-bin", sid); h.Agent.Version != bridgeNew {
		t.Fatalf("pin: %+v", h.Agent)
	}
}

// A question the gateway holds for an idle session, its own (a proposal
// or a loop's gate: here a gate), across a move to a new build (Carl
// 2026-12-18: "open proposals and toolcalls should be reimported"): it
// does not hold the move, which happens at once; the desk keeps the one
// request it has (no withdrawal, no second request), and its answer after
// the move is taken.
func TestBridgesFollowCarriesTheGatewaysQuestion(t *testing.T) {
	t.Parallel()
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	bridgeDun(t, bin, bridgeOld)
	g := newDetGW(t, Config{}, home, uh, bin, nil)
	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	a := g.s.agent("dun.local-bin")
	answered := make(chan bool, 1)
	if !a.askPerson(sid, map[string]any{"toolCallId": "dunacp-gate-x", "title": "Allow this loop's gate?", "kind": "execute"}, nil,
		func(ok bool) { answered <- ok }) {
		t.Fatal("no desk has the question")
	}
	q, _ := d.until("the question", isMethod("session/request_permission"))
	old := procOf(a, sid)

	bridgeDun(t, bin, bridgeNew) // `dun update`
	g.agents(t)
	n, seen := d.until("the move", isMethod(noteSessionRestored))
	if s, _ := restoredOf(n); s != sid {
		t.Fatalf("note: %s", n.Params)
	}
	waitGone(t, old)
	// The desk reloads the session, as it does on the note.
	lid := d.request("session/load", map[string]any{"sessionId": sid, "cwd": cwd, "mcpServers": []any{}})
	_, more := d.until("the load's answer", isResponse(lid))
	for _, m := range append(seen, more...) {
		if m.Method == methodCancelRequest || (m.Method == "session/request_permission" && string(m.ID) != string(q.ID)) {
			t.Fatalf("the question was withdrawn or asked anew: %s %s", m.Method, m.Params)
		}
	}
	d.respond(q.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}})
	select {
	case ok := <-answered:
		if !ok {
			t.Fatal("the answer was not the person's allow")
		}
	case <-testwait.After(t):
		t.Fatal("the answer was not taken")
	}
	d.promptAll(sid, "hello")
}

// wrapperDun writes bin/dun as a wrapper (Carl's ~/.local/bin/dun execs
// the build managed.json names): a script that runs the fake dun at the
// version file ver says when it runs. Rewriting ver changes what it runs;
// the wrapper's own file stays as it is.
func wrapperDun(t *testing.T, bin, ver string) {
	t.Helper()
	env := fakeDunEnv("", "")
	env[fakeLoadEnv] = "1"
	delete(env, fakeVersionEnv)
	p := fakeBin(t, bin, "dun", env)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Replace(string(b), "exec ", fakeVersionEnv+"=\"$(cat '"+ver+"')\" exec ", 1)
	if err := os.WriteFile(p, []byte(s), 0o755); err != nil {
		t.Fatal(err)
	}
}

func setVer(t *testing.T, ver, v string) {
	t.Helper()
	if err := os.WriteFile(ver, []byte(v), 0o644); err != nil {
		t.Fatal(err)
	}
}

// stays fails when session sid's process is not p after each of n
// watcher looks (a move stops p and starts another).
func stays(t *testing.T, g *detGW, sid string, p *process, n int) {
	t.Helper()
	a := g.s.agent("dun.local-bin")
	for i := range n {
		g.s.watchLook()
		if now := procOf(a, sid); now != p {
			t.Fatalf("look %d moved the session: state:\n%s", i+1, bridgeState(g.s, "dun.local-bin"))
		}
	}
}

// Carl's box (2026-12-27): the detection probed the wrapper when it ran
// the old build; it runs the new one now, its file unchanged. A session's
// process started from it says the new version: that is the install's
// version now, and no look moves the session (it moved every 30 s, each
// move's new process saying the new version again).
func TestBridgesWrapperRunsANewerBuildThanDetected(t *testing.T) {
	t.Parallel()
	watch := watchEvery(time.Hour) // testlint:timer no tick: the test runs the watcher's look itself
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	ver := filepath.Join(t.TempDir(), "current")
	setVer(t, ver, bridgeOld)
	wrapperDun(t, bin, ver)
	g := newDetGW(t, Config{}, home, uh, bin, nil, watch)
	setVer(t, ver, bridgeNew) // the build the wrapper runs, updated
	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	p := procOf(g.s.agent("dun.local-bin"), sid)
	if p == nil || p.version != bridgeNew {
		t.Fatalf("the session's process: %+v", p)
	}
	stays(t, g, sid, p, 3)
	if r, _ := g.s.describe("dun.local-bin"); r.Version != bridgeNew {
		t.Fatalf("the detection: %+v", r)
	}
}

// A wrapper whose build changes under a running session, its file
// unchanged: the watcher's look probes it again (a script's file does not
// say what it runs), the session moves once to the new build, and stays.
func TestBridgesWrapperMovesOnce(t *testing.T) {
	t.Parallel()
	watch := watchEvery(time.Hour) // testlint:timer no tick: the test runs the watcher's look itself
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	ver := filepath.Join(t.TempDir(), "current")
	setVer(t, ver, bridgeOld)
	wrapperDun(t, bin, ver)
	g := newDetGW(t, Config{}, home, uh, bin, nil, watch)
	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	a := g.s.agent("dun.local-bin")
	p := procOf(a, sid)
	stays(t, g, sid, p, 1) // nothing changed: nothing moves

	setVer(t, ver, bridgeNew)
	g.s.watchLook()
	n, _ := d.until("the move", isMethod(noteSessionRestored))
	if s, m := restoredOf(n); s != sid || !strings.Contains(m, bridgeNew) {
		t.Fatalf("note: %s", n.Params)
	}
	waitGone(t, p)
	d.promptAll(sid, "hello")
	p = procOf(a, sid)
	if p == nil || p.version != bridgeNew {
		t.Fatalf("after the move: %+v", p)
	}
	stays(t, g, sid, p, 3)
}

// A wrapper that runs another build for the probe than for a session (it
// picks by its working folder): the session's process says the version
// the probe did not. One move toward the probe's version; its new process
// says the same version as the old one; the session is not moved toward
// that install again.
func TestBridgesMoveToTheSameBuildIsNotRepeated(t *testing.T) {
	t.Parallel()
	watch := watchEvery(time.Hour) // testlint:timer no tick: the test runs the watcher's look itself
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	ver := filepath.Join(t.TempDir(), "current")
	setVer(t, ver, bridgeOld)
	wrapperDun(t, bin, ver)
	// The probe runs in the user's home; a session in its project.
	b, _ := os.ReadFile(filepath.Join(bin, "dun"))
	pick := "[ \"$(pwd -P)\" = '" + must(filepath.EvalSymlinks(uh)) + "' ] && " + fakeVersionEnv + "=" + bridgeNew + " && export " + fakeVersionEnv + "\n"
	s := strings.Replace(string(b), fakeVersionEnv+"=\"$(cat '"+ver+"')\" ", "", 1)
	s = strings.Replace(s, "\n", "\n"+fakeVersionEnv+"="+bridgeOld+"; export "+fakeVersionEnv+"\n"+pick, 1)
	if err := os.WriteFile(filepath.Join(bin, "dun"), []byte(s), 0o755); err != nil {
		t.Fatal(err)
	}
	g := newDetGW(t, Config{}, home, uh, bin, nil, watch)
	if r, _ := g.s.describe("dun.local-bin"); r.Version != bridgeNew {
		t.Fatalf("the probe: %+v", r)
	}
	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	a := g.s.agent("dun.local-bin")
	p := procOf(a, sid)
	if p == nil || p.version != bridgeOld {
		t.Fatalf("the session's process: %+v", p)
	}
	moved := false
	for range 3 {
		g.s.watchLook()
		now := procOf(a, sid)
		if now == p {
			continue
		}
		if moved {
			t.Fatalf("moved again: state:\n%s", bridgeState(g.s, "dun.local-bin"))
		}
		moved = true
		d.until("the move", isMethod(noteSessionRestored))
		waitGone(t, p)
		d.promptAll(sid, "hello")
		p = procOf(a, sid)
	}
	if !moved {
		t.Fatal("never moved toward the probe's version")
	}
}

func must(s string, err error) string {
	if err != nil {
		panic(err)
	}
	return s
}

// A dun on PATH that `dun update` replaced in place with a build that
// cannot start the session: the move fails and so does the way back (the
// pinned path runs the new build now). The prompt's error says the move's
// failure first, then the pin's, with the pin error's code.
func TestBridgesMoveThatFailsCannotGoBack(t *testing.T) {
	t.Parallel()
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	bridgeDun(t, bin, bridgeOld)
	g := newDetGW(t, Config{}, home, uh, bin, nil)
	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")

	env := fakeDunEnv(bridgeNew, "")
	env[fakeLoadEnv] = "1"
	env[fakeOpenExitsEnv] = "1"
	fakeBin(t, bin, "dun", env) // `dun update`: the file replaced
	if row, _ := agentNamed(g.agents(t), "dun.local-bin"); row.Version != bridgeNew {
		t.Fatalf("the install: %+v", row)
	}
	id := d.request("session/prompt", prompt(sid, "hello"))
	r, _ := d.until("prompt answer", isResponse(id))
	e := errOf(t, r)
	want := "dun was updated to " + bridgeNew + ", but the session could not start on it (its process exited), and dun " + bridgeOld + " is no longer installed: This session ran on"
	if e.Code != codeAgentChanged || !strings.HasPrefix(e.Message, want) {
		t.Fatalf("the prompt's error: %d %q", e.Code, e.Message)
	}
}
