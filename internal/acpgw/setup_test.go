//go:build unix

package acpgw

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// The test binary as dund, for setup mode (setup.go). `dun dund wake
// --start` from the fake dun starts the test binary detached, in its own
// session, as a real dund (dund.New, no engines) on $ACPGW_FAKE_DUND_SOCK,
// as `dun dund serve` is started; its pid goes beside the socket. The
// served dund ends when the test that started it lets go of
// $ACPGW_FAKE_DUND_LOCK (its flock), or is killed. $ACPGW_FAKE_DUND_FAIL
// makes the wake fail with that message. $ACPGW_FAKE_DUN_NOSTART makes it
// a dun from before --start (every tagged release before setup mode): its
// help has no --start, and --start is cobra's unknown flag.
const (
	fakeDundSockEnv  = "ACPGW_FAKE_DUND_SOCK"
	fakeDundLockEnv  = "ACPGW_FAKE_DUND_LOCK"
	fakeDundGateEnv  = "ACPGW_FAKE_DUND_GATE"
	fakeDundFailEnv  = "ACPGW_FAKE_DUND_FAIL"
	fakeDundServeEnv = "ACPGW_FAKE_DUND_SERVE"
	fakeNoStartEnv   = "ACPGW_FAKE_DUN_NOSTART"
)

func init() {
	testMainHook = func() bool {
		if sock := os.Getenv(fakeDundServeEnv); sock != "" {
			fakeDundServe(sock)
			return true
		}
		if os.Getenv(fakeAgentEnv) != "" && len(os.Args) > 2 && os.Args[1] == "dund" && os.Args[2] == "wake" {
			fakeDundWake(os.Args[2:])
			return true
		}
		return false
	}
}

// websocketDial dials agent's ACP route with the token.
func websocketDial(hs *httptest.Server, agent string) (*websocket.Conn, *http.Response, error) {
	u := "ws" + strings.TrimPrefix(hs.URL, "http") + "/a/" + agent + "/acp"
	return websocket.DefaultDialer.Dial(u, http.Header{"Authorization": {"Bearer tok"}})
}

// fakeDundWake is the fake dun's `dund wake [--start|--help]`.
func fakeDundWake(args []string) {
	if f := os.Getenv(fakeStartsEnv); f != "" { // as TestMain logs the fake agent's starts
		if fh, err := os.OpenFile(f, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			fmt.Fprintf(fh, "%d dund %s\n", os.Getpid(), strings.Join(args, " "))
			fh.Close()
		}
	}
	noStart := os.Getenv(fakeNoStartEnv) != ""
	if slices.Contains(args, "--help") {
		fmt.Println("start dund when its last stop left work to resume\n\nUsage:\n  dun dund wake [flags]\n\nFlags:\n  -h, --help    help for wake")
		if !noStart {
			fmt.Println("      --start   start dund even when nothing waits for it")
		}
		return
	}
	if noStart && slices.Contains(args, "--start") {
		fmt.Fprintln(os.Stderr, "Error: unknown flag: --start")
		os.Exit(1)
	}
	if msg := os.Getenv(fakeDundFailEnv); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		os.Exit(1)
	}
	sock := os.Getenv(fakeDundSockEnv)
	if len(args) < 2 || args[1] != "--start" || sock == "" {
		fmt.Println("dund is not running, and nothing waits for it")
		return
	}
	if f, err := os.Open(os.Getenv(fakeDundGateEnv)); err == nil {
		// The test's holdStarts blocks this start until its letStarts.
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_SH)
		f.Close()
	}
	self, _ := os.Executable()
	cmd := exec.Command(self)
	cmd.Env = append(os.Environ(), fakeDundServeEnv+"="+sock)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = os.WriteFile(sock+".pid", []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	_ = cmd.Process.Release()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for range 500 {
		if c, err := net.Dial("unix", sock); err == nil {
			c.Close()
			fmt.Println("started dund: 0 session(s) to resume, 0 engine(s) to adopt")
			return
		}
		<-tick.C
	}
	fmt.Fprintln(os.Stderr, "the fake dund did not come up")
	os.Exit(1)
}

// fakeDundServe is the served dund: until the test's lock is free.
func fakeDundServe(sock string) {
	_ = os.Remove(sock) // a dund killed before left it
	svc, err := dund.New(filepath.Join(filepath.Dir(sock), "home"), noEngines{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	go func() {
		if f, err := os.OpenFile(os.Getenv(fakeDundLockEnv), os.O_RDWR, 0); err == nil {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_EX) // the test let go, or ended
		}
		os.Exit(0)
	}()
	_ = dund.NewServer(svc, dund.UnixPeer).Serve(ln)
}

// fakeDundHost is where a test's fake dund listens, its lock, and the
// gate its starts wait on.
type fakeDundHost struct {
	sock string
	gate *os.File
}

func newFakeDundHost(t *testing.T) *fakeDundHost {
	t.Helper()
	dir, err := os.MkdirTemp("", "sd") // a short path: a unix socket's is bounded
	if err != nil {
		t.Fatal(err)
	}
	h := &fakeDundHost{sock: filepath.Join(dir, "dund.sock")}
	lock := filepath.Join(dir, "lock")
	f, err := os.Create(lock)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if h.gate, err = os.Create(filepath.Join(dir, "gate")); err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeDundSockEnv, h.sock)
	t.Setenv(fakeDundLockEnv, lock)
	t.Setenv(fakeDundGateEnv, h.gate.Name())
	t.Cleanup(func() {
		h.kill(t)
		f.Close()      // a dund still serving ends
		h.gate.Close() // a start still held goes on
		os.RemoveAll(dir)
	})
	return h
}

// holdStarts blocks the fake's `dund wake --start` before it starts dund,
// until letStarts: the gateway's "starting" stays until the test has seen
// it.
func (h *fakeDundHost) holdStarts(t *testing.T) {
	t.Helper()
	if err := syscall.Flock(int(h.gate.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
}

func (h *fakeDundHost) letStarts(t *testing.T) {
	t.Helper()
	if err := syscall.Flock(int(h.gate.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
}

// dund is the gateway's way to it, as dundMainSocket's: the path when the
// socket is there and this user's.
func (h *fakeDundHost) dund() string {
	if ctl.CheckSocket(h.sock) != nil {
		return ""
	}
	return h.sock
}

// kill ends the fake dund the way a crash does: its socket stays.
func (h *fakeDundHost) kill(t *testing.T) {
	b, err := os.ReadFile(h.sock + ".pid")
	if err != nil {
		return
	}
	if pid, err := strconv.Atoi(string(b)); err == nil {
		p, _ := os.FindProcess(pid)
		_ = p.Kill()
		_, _ = p.Wait() // not this process's child: an error, harmless
		testwait.Until(t, "the fake dund to end", 0, func() bool { return syscall.Kill(pid, 0) != nil })
	}
	os.Remove(h.sock + ".pid")
}

// setupPutDelay is the setup gateways' model coalescing delay
// (modelHub.putDelay): short, so a test sees a put soon.
const setupPutDelay = 10 * time.Millisecond

// setupGW is a gateway that requires dund, with the test binary as its dun.
func setupGW(t *testing.T, h *fakeDundHost) (*Server, *httptest.Server) {
	t.Helper()
	return setupGWAt(t, h.sock)
}

// setupGWAt is setupGW with dund's socket at sock.
func setupGWAt(t *testing.T, sock string) (*Server, *httptest.Server) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	s := NewServer(Config{Agents: map[string]AgentConfig{"dun": {Command: exe, Args: []string{"acp"}, Dun: &yes,
		Env: map[string]string{fakeAgentEnv: "1", fakeNameEnv: "dun"}}}}, "tok", t.Logf)
	s.Home = t.TempDir()
	s.Name = "hz"
	s.msg.dund = func() string {
		if ctl.CheckSocket(sock) != nil {
			return ""
		}
		return sock
	}
	s.msg.dundAt = func() string { return sock }
	s.requireDund()
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	s.model.putDelay = setupPutDelay
	s.startModel()
	return s, hs
}

// followerDone waits for the model follower to return after msg's stop
// (Close waits for it itself): it logs to the test while it runs.
func followerDone(t *testing.T, s *Server) {
	t.Helper()
	s.model.mu.Lock()
	done := s.model.done
	s.model.mu.Unlock()
	if done != nil {
		testwait.Until(t, "the model follower to return", 0, func() bool {
			select {
			case <-done:
				return true
			default:
				return false
			}
		})
	}
}

func agentsOf(t *testing.T, hs *httptest.Server) agentsAnswer {
	t.Helper()
	code, _, body := get(t, hs, "/agents", nil)
	var a agentsAnswer
	if code != 200 || json.Unmarshal([]byte(body), &a) != nil {
		t.Fatalf("/agents: %d %s", code, body)
	}
	return a
}

// waitSetup follows GET /setup?wait=1 until ok holds.
func waitSetup(t *testing.T, hs *httptest.Server, what string, ok func(DundStatus) bool) DundStatus {
	t.Helper()
	var st DundStatus
	for range 20 {
		code, _, body := get(t, hs, "/setup?wait=1&have="+st.Key, nil)
		st = DundStatus{} // a field the answer leaves out is not the last answer's
		if code != 200 || json.Unmarshal([]byte(body), &st) != nil {
			t.Fatalf("/setup: %d %s", code, body)
		}
		if ok(st) {
			return st
		}
	}
	t.Fatalf("/setup never %s: %+v", what, st)
	return st
}

// waitSetupOp is waitSetup by the query setup(wait, have).
func waitSetupOp(t *testing.T, hs *httptest.Server, what string, ok func(DundStatus) bool) DundStatus {
	t.Helper()
	var st DundStatus
	for range 20 {
		v := mustFields(t, hs, `query($have: String) { dun { v1 { setup(wait: true, have: $have) { up host problem say detail error action state key } } } }`, map[string]any{"have": st.Key})["setup"]
		st = DundStatus{}
		if json.Unmarshal(v, &st) != nil {
			t.Fatalf("the query setup: %s", v)
		}
		if ok(st) {
			return st
		}
	}
	t.Fatalf("the query setup never %s: %+v", what, st)
	return st
}

func post(t *testing.T, hs *httptest.Server, path string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", hs.URL+path, nil)
	req.Header.Set("Authorization", "Bearer tok")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var b strings.Builder
	_, _ = bufio.NewReader(r.Body).WriteTo(&b)
	return r.StatusCode, b.String()
}

// inSetupMode: the gateway shows only setup mode: no agent, and every
// other route refused with the same words.
func inSetupMode(t *testing.T, hs *httptest.Server, problem string) DundStatus {
	t.Helper()
	a := agentsOf(t, hs)
	if len(a.Agents) != 0 || a.Dund == nil || a.Dund.Up || a.Dund.Problem != problem || a.Dund.Say != "dund isn't running on hz" || a.Dund.Action != "setup" {
		t.Fatalf("/agents in setup mode (%s): %+v %+v", problem, a.Agents, a.Dund)
	}
	for _, p := range []string{"/sessions", "/model", "/plans", "/asks/yours", "/host"} {
		code, h, body := get(t, hs, p, nil)
		if code != http.StatusServiceUnavailable || h.Get("X-Dun-Setup") != "1" || !strings.Contains(body, "setup mode") {
			t.Fatalf("%s in setup mode: %d %s", p, code, body)
		}
	}
	// The gat query model too, by its op's policy (api.go setupPolicy).
	if g := gql(t, hs, "/api/graphql", modelVars(0, ""))[0]; len(g.Errors) != 1 || g.Errors[0].Extensions["status"] != float64(http.StatusServiceUnavailable) || !strings.Contains(g.Errors[0].Message, "setup mode") {
		t.Fatalf("the query model in setup mode: %+v", g)
	}
	// The query setup is served, and says what GET /setup does; the other
	// ops are refused, as their routes and ACP methods are.
	_, sb := routeGet(t, hs, "/setup")
	sameJSON(t, "the query setup", sb, mustFields(t, hs, `query { dun { v1 { setup { up host problem say detail error action state key
	  install { kind state version done total error at } } } } }`, nil)["setup"])
	for _, doc := range []string{
		`mutation { dun { v1 { cleanupSessions { removed } } } }`,
		`mutation { dun { v1 { stopLoop(body: {agent: "dun", sessionId: "x"}) { stopped } } } }`,
		`query { dun { v1 { usageSession(session: "x") { rounds } } } }`,
		`mutation { dun { v1 { upgradeHost { turns } } } }`,
		`mutation { dun { v1 { refreshAgents { host } } } }`,
		`mutation { dun { v1 { denyTrust(body: {id: "x"}) { id } } } }`,
		`mutation { dun { v1 { pokeLiving(body: {session: "s", key: "k"}) { key } } } }`,
		`mutation { dun { v1 { markProject(body: {path: "/x"}) { host } } } }`,
		`mutation { dun { v1 { resolveRefs(body: {items: []}) { items { ok } } } } }`,
	} {
		if _, msg, code := opFields(t, hs, doc, nil); code != http.StatusServiceUnavailable || !strings.Contains(msg, "setup mode") {
			t.Fatalf("%s in setup mode: %d %s", doc, code, msg)
		}
	}
	// The way out is served: the updates (404 here: update checks off, as
	// outside setup mode), the shells (an unknown id's 404), unauthorized
	// as ever with no token.
	for _, p := range []string{"/updates", "/term/shell?id=x"} {
		if code, h, body := get(t, hs, p, nil); code == http.StatusServiceUnavailable || h.Get("X-Dun-Setup") != "" {
			t.Fatalf("%s in setup mode: %d %s", p, code, body)
		}
		if code, _, body := get(t, hs, p, http.Header{"Authorization": {"-"}}); code != http.StatusUnauthorized {
			t.Fatalf("%s with no token in setup mode: %d %s", p, code, body)
		}
	}
	if _, msg, code := opFields(t, hs, `query { dun { v1 { updates { available } } } }`, nil); code == http.StatusServiceUnavailable || strings.Contains(msg, "setup mode") {
		t.Fatalf("the query updates in setup mode: %d %s", code, msg)
	}
	// The subscriptions too: refused at subscribe, so the desk keeps
	// ACP's pushes (apisubs.go).
	c := dialSub(t, hs, "/api/graphql", nil)
	for _, doc := range []string{deltasDoc, trustDoc} {
		id := c.subscribe(doc, nil)
		if f := c.read(); f.ID != id || f.Type != "error" || !strings.Contains(string(f.Payload), "setup mode") {
			t.Fatalf("a subscription in setup mode: %+v %s", f, f.Payload)
		}
	}
	return *a.Dund
}

// counts is what the follower did: its looks at dund, the ones a socket
// event woke, and the starts of dund.
func (s *Server) counts() (looks, sockWakes, starts int) {
	s.setup.mu.Lock()
	defer s.setup.mu.Unlock()
	return s.setup.looks, s.setup.sockWakes, s.setup.starts
}

// deskDial is a desk connected to the gateway, asking for the pushes.
func deskDial(t *testing.T, hs *httptest.Server) *desk {
	t.Helper()
	d := dialAgent(t, hs, "dun")
	if g, _ := d.until("initialize answer", isResponse(d.request("initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": map[string]any{"_meta": map[string]any{capSessions: true}}}))); g.Error != nil {
		t.Fatalf("initialize: %s", g.Error)
	}
	return d
}

// The mode transitions with the start failing: no dund → the gateway's
// own start, which fails → setup mode "failed", and no second start by
// itself (kicked and woken by the socket, it looks and does not start;
// idle, it does nothing); Set up failing says so in its words; Set up →
// dund running → the model served and the agents back.
func TestSetupModeTransitions(t *testing.T) {
	h := newFakeDundHost(t)
	t.Setenv(fakeDundFailEnv, "dund: cannot open /nope/dund.log")
	s, hs := setupGW(t, h)

	// No dund: the gateway starts it by itself, the start fails: setup
	// mode, failed, at once for a desk that connects now; no session's
	// process starts, and the ACP route is refused.
	st := waitSetup(t, hs, "failed", func(st DundStatus) bool { return st.Problem == "failed" })
	if !strings.Contains(st.Error, "cannot open /nope/dund.log") || st.Detail == "" || st.Key == "" {
		t.Fatalf("the failed start: %+v", st)
	}
	inSetupMode(t, hs, "failed")
	if _, resp, err := websocketDial(hs, "dun"); err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("/a/dun/acp in setup mode: %v %v", resp, err)
	}
	if _, err := s.agent("dun").procFor("", t.TempDir()); err == nil || !strings.Contains(err.Error(), "setup mode") {
		t.Fatalf("a session's process in setup mode: %v", err)
	}
	if _, _, starts := s.counts(); starts != 1 {
		t.Fatalf("starts of dund: %d, want the gateway's one", starts)
	}

	// No second start by itself: woken (a kick, then the socket's path
	// changing), the follower looks and starts nothing.
	looks, _, _ := s.counts()
	s.setup.kick()
	testwait.Until(t, "the follower to look after a kick", 0, func() bool { l, _, _ := s.counts(); return l > looks })
	_, wakes, _ := s.counts()
	if err := os.WriteFile(h.sock, nil, 0o600); err != nil { // not a socket: dund is still away
		t.Fatal(err)
	}
	os.Remove(h.sock)
	testwait.Until(t, "the follower to look after the socket's path changed", 0, func() bool { _, w, _ := s.counts(); return w > wakes })
	if _, _, starts := s.counts(); starts != 1 {
		t.Fatalf("starts of dund after the failure: %d, want 1", starts)
	}
	if st := agentsOf(t, hs).Dund.orZero(); st.Problem != "failed" || st.State != "" {
		t.Fatalf("after the follower looked again: %+v", st)
	}
	// Idle with dund away, nothing runs: no look at all.
	looks, _, _ = s.counts()
	testwait.Never(t, "the follower to look with nothing changed", 300*time.Millisecond, func() bool { l, _, _ := s.counts(); return l > looks })

	// Set up, failing: its words, and setup mode still.
	if code, body := post(t, hs, "/setup"); code != 200 {
		t.Fatalf("POST /setup: %d %s", code, body)
	}
	st = waitSetup(t, hs, "failed", func(st DundStatus) bool { return st.Problem == "failed" && st.State == "" })
	if !strings.Contains(st.Error, "cannot open /nope/dund.log") || st.Action != "setup" {
		t.Fatalf("a failed Set up: %+v", st)
	}
	os.Unsetenv(fakeDundFailEnv)

	// Set up, by the mutation startSetup (served in setup mode, as POST
	// /setup): dund runs, the gateway leaves setup mode on its own; the
	// query setup(wait) follows it as GET /setup?wait=1 does.
	if v := mustFields(t, hs, `mutation { dun { v1 { startSetup { up problem key } } } }`, nil)["startSetup"]; !strings.Contains(string(v), `"key"`) {
		t.Fatalf("the mutation startSetup: %s", v)
	}
	waitSetupOp(t, hs, "up", func(st DundStatus) bool { return st.Up })
	if a := agentsOf(t, hs); len(a.Agents) != 1 || a.Dund == nil || !a.Dund.Up {
		t.Fatalf("/agents with dund: %+v %+v", a.Agents, a.Dund)
	}
	code, _, body := get(t, hs, "/model", nil)
	var snap ModelAnswer
	if code != 200 || json.Unmarshal([]byte(body), &snap) != nil || !snap.Snapshot || snap.Epoch == "" {
		t.Fatalf("/model with dund: %d %s", code, body)
	}
	if _, _, starts := s.counts(); starts != 3 {
		t.Fatalf("starts of dund: %d, want 3 (the gateway's, two Set ups)", starts)
	}
}

// Dun installed, no dund at the gateway's start: the gateway starts dund
// itself, with no /setup asked, and the model is served. dund dies with a
// desk connected (Carl's beta: nothing started a new one): started again,
// once, and the desk is pushed "starting", then up.
func TestSetupAutoStartsDund(t *testing.T) {
	h := newFakeDundHost(t)
	s, hs := setupGW(t, h)

	waitSetup(t, hs, "up with no Set up", func(st DundStatus) bool { return st.Up })
	if code, _, body := get(t, hs, "/model", nil); code != 200 {
		t.Fatalf("/model after the gateway started dund: %d %s", code, body)
	}
	if a := agentsOf(t, hs); len(a.Agents) != 1 || !a.Dund.orZero().Up {
		t.Fatalf("/agents after the gateway started dund: %+v %+v", a.Agents, a.Dund)
	}
	if _, _, starts := s.counts(); starts != 1 {
		t.Fatalf("starts of dund: %d, want 1", starts)
	}

	// Each start is held until the test has seen its "starting" push: the
	// push reads the setup state after the change it notes, and a start
	// done by then leaves no "starting" in it.
	// dund up ends the time it was down, whether or not the follower has
	// subscribed yet (TestSetupAutoStartsDundDeadBeforeSubscribe).
	d := deskDial(t, hs)
	h.holdStarts(t)
	h.kill(t) // its socket stays, answering nothing
	down := modelNote(t, d, func(a modelPush) bool { return a.Setup != nil && !a.Setup.Up })
	if down.Setup.State != "starting" || down.Setup.Detail != "Starting dund." || down.Setup.Action != "setup" {
		t.Fatalf("the push when dund died: %+v", down.Setup)
	}
	h.letStarts(t)
	modelNote(t, d, func(a modelPush) bool { return a.Setup != nil && a.Setup.Up })
	if code, _, body := get(t, hs, "/model", nil); code != 200 {
		t.Fatalf("/model after dund was started again: %d %s", code, body)
	}
	if _, _, starts := s.counts(); starts != 2 {
		t.Fatalf("starts of dund: %d, want 2 (once per time it was down)", starts)
	}

	// Down again, after it was up (its start done): a new time down, a
	// new start.
	waitSetup(t, hs, "up, the start done", func(st DundStatus) bool { return st.Up })
	h.holdStarts(t)
	h.kill(t)
	modelNote(t, d, func(a modelPush) bool { return a.Setup != nil && !a.Setup.Up && a.Setup.State == "starting" })
	h.letStarts(t)
	modelNote(t, d, func(a modelPush) bool { return a.Setup != nil && a.Setup.Up })
	waitSetup(t, hs, "up, the start done", func(st DundStatus) bool { return st.Up }) // its wake has seen it, too
	if _, _, starts := s.counts(); starts != 3 {
		t.Fatalf("starts of dund: %d, want 3", starts)
	}
}

// dund up, seen by any look and not yet by the follower (its subscribe
// still to come), ends the time it was down: a dund that dies then is
// started again. Before, only the follower's subscribe cleared tried, and
// such a dund was never started again.
func TestSetupAutoStartsDundDeadBeforeSubscribe(t *testing.T) {
	h := newFakeDundHost(t)
	s, hs := setupGW(t, h)
	waitSetup(t, hs, "up with no Set up", func(st DundStatus) bool { return st.Up })
	testwait.Until(t, "the first start done", 0, func() bool {
		s.setup.mu.Lock()
		defer s.setup.mu.Unlock()
		return s.setup.state == ""
	})
	// The state the race leaves: the gateway's start is still marked tried,
	// as before the follower's subscribe clears it.
	s.setup.mu.Lock()
	s.setup.tried = true
	s.setup.mu.Unlock()
	if up, _ := s.dundReach(true); !up {
		t.Fatal("dund does not answer")
	}
	s.setup.mu.Lock()
	tried := s.setup.tried
	s.setup.mu.Unlock()
	if tried {
		t.Fatal("dund was seen up, and the gateway's start is still marked tried: its next stop is not started again")
	}
	h.kill(t)
	testwait.Until(t, "dund started again", 0, func() bool { _, _, n := s.counts(); return n == 2 })
	waitSetup(t, hs, "up again", func(st DundStatus) bool { return st.Up })
}

// A dund started outside the gateway (its own start failed) is noticed by
// the socket's appearing, with no timer: here in a directory that does
// not exist when the gateway starts, so the watch waits from a parent.
func TestSetupNoticesDundStartedElsewhere(t *testing.T) {
	h := newFakeDundHost(t)
	t.Setenv(fakeDundFailEnv, "dund: cannot start here")
	sock := filepath.Join(filepath.Dir(h.sock), "a", "b", "dund.sock")
	s, hs := setupGWAt(t, sock)
	waitSetup(t, hs, "failed", func(st DundStatus) bool { return st.Problem == "failed" })
	// This test is of the watch, not of its stand-in: a box out of
	// inotify instances has the watch made at a later try (noWatchLook).
	testwait.Until(t, "the socket watched", 0, func() bool { return sockWatchErr(s) == nil })
	_, wakes, _ := s.counts()
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	realDund(t, sock)
	// The follower subscribed (GET /setup dials dund itself, so its "up"
	// alone does not say the follower noticed).
	testwait.Until(t, "the follower to subscribe to the dund started elsewhere", 0, func() bool {
		s.setup.mu.Lock()
		defer s.setup.mu.Unlock()
		return s.setup.live
	})
	waitSetup(t, hs, "up", func(st DundStatus) bool { return st.Up })
	if _, w, starts := s.counts(); w <= wakes || starts != 1 {
		t.Fatalf("socket wakes %d (were %d), starts %d: want a wake, and no start", w, wakes, starts)
	}
	if code, _, body := get(t, hs, "/model", nil); code != 200 {
		t.Fatalf("/model: %d %s", code, body)
	}
}

// sockWatchErr is why s's follower does not watch dund's socket; an error
// too when it has no watch yet.
func sockWatchErr(s *Server) error {
	s.model.mu.Lock()
	sw := s.model.sock
	s.model.mu.Unlock()
	if sw == nil {
		return errors.New("no watch made")
	}
	return sw.watchErr()
}

// No dun on the host: Set up installs the managed dun from its signed
// release, then starts dund with it.
func TestSetupInstallsDunThenStartsDund(t *testing.T) {
	h := newFakeDundHost(t)
	uh, home := t.TempDir(), t.TempDir()
	rel := newRelease(t)
	rel.publish(t, "v0.20.0", filepath.Join(t.TempDir(), "starts"), nil)
	m := rel.managed(t, filepath.Join(home, "agents"), home)
	g := newDetGW(t, Config{}, home, uh, filepath.Join(uh, "empty"), m)
	g.s.Name = "hz"
	g.s.msg.dund = h.dund
	g.s.msg.dundAt = func() string { return h.sock }
	g.s.requireDund()
	g.s.model.putDelay = setupPutDelay
	g.s.startModel()
	t.Cleanup(func() { g.s.msg.close(); followerDone(t, g.s) }) // before newDetGW's close

	st := inSetupMode(t, g.hs, "missing")
	if !strings.Contains(st.Detail, "installs it") {
		t.Fatalf("missing: %+v", st)
	}
	if code, body := post(t, g.hs, "/setup"); code != 200 {
		t.Fatalf("POST /setup: %d %s", code, body)
	}
	waitSetup(t, g.hs, "up", func(st DundStatus) bool { return st.Up })
	if _, _, ok := m.Current(); !ok {
		t.Fatal("the managed dun is not installed")
	}
	a := agentsOf(t, g.hs)
	if _, ok := agentNamed(a, ManagedDunID); !ok {
		t.Fatalf("/agents after Set up: %+v", a.Agents)
	}
	if code, _, body := get(t, g.hs, "/model", nil); code != 200 {
		t.Fatalf("/model: %d %s", code, body)
	}

	// No release to install from: no action, and how to fix it.
	s2 := NewServer(Config{}, "tok", t.Logf)
	s2.Name = "bare"
	s2.msg.dund = func() string { return "" }
	s2.requireDund()
	hs2 := httptest.NewServer(s2)
	t.Cleanup(func() { hs2.Close(); s2.Close() })
	a2 := agentsOf(t, hs2)
	if a2.Dund == nil || a2.Dund.Problem != "missing" || a2.Dund.Action != "" || !strings.Contains(a2.Dund.Detail, "install dun on bare") {
		t.Fatalf("missing, no release: %+v", a2.Dund)
	}
	if code, body := post(t, hs2, "/setup"); code != 200 {
		t.Fatalf("POST /setup: %d %s", code, body)
	}
	st2 := waitSetup(t, hs2, "failed", func(st DundStatus) bool { return st.Problem == "failed" })
	if !strings.Contains(st2.Error, "no release") {
		t.Fatalf("Set up with nothing to install: %+v", st2)
	}
}

// oldDund is a dund from before the model (Carl's beta, build 585): it
// answers Hello, takes model_subscribe for a session's command and
// refuses it, and takes an Upgrade.
type oldDund struct {
	ver      string // its build, in Hello
	ln       net.Listener
	mu       sync.Mutex
	subs     int
	upgrades chan proto.Upgrade
}

func newOldDund(t *testing.T, sock string) *oldDund {
	t.Helper()
	return newOldDundOf(t, sock, "v0.25.0-585")
}

// newOldDundOf is an old dund of build ver.
func newOldDundOf(t *testing.T, sock, ver string) *oldDund {
	t.Helper()
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	o := &oldDund{ver: ver, ln: ln, upgrades: make(chan proto.Upgrade, 4)}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go o.serve(c)
		}
	}()
	return o
}

func (o *oldDund) serve(c net.Conn) {
	defer c.Close()
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	enc := json.NewEncoder(c)
	for sc.Scan() {
		var cmd proto.Command
		if json.Unmarshal(sc.Bytes(), &cmd) != nil {
			return
		}
		var ev proto.Event
		switch p := cmd.Payload.(type) {
		case *proto.Hello:
			ev = proto.NewEvent(&proto.HelloReply{Version: o.ver, Coordinated: true, Upgradable: true})
		case *proto.Upgrade:
			o.upgrades <- *p
			ev = proto.NewEvent(&proto.Ack{})
		case *proto.ModelSubscribe:
			o.mu.Lock()
			o.subs++
			o.mu.Unlock()
			ev = proto.NewEvent(&proto.Ack{Error: cmd.Type + " needs a session"})
		default:
			ev = proto.NewEvent(&proto.Ack{Error: cmd.Type + " needs a session"})
		}
		ev.Re = cmd.CID
		_ = enc.Encode(ev)
	}
}

func (o *oldDund) subscribes() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.subs
}

// A dund too old for the gateway (its model_subscribe refused): setup mode
// with one action, Restart, and no retry loop against it; Restart asks it
// to move onto the host's dun, and the new dund on the same socket takes
// the gateway out of setup mode.
func TestSetupModeOldDund(t *testing.T) {
	h := newFakeDundHost(t)
	old := newOldDund(t, h.sock)
	s, hs := setupGW(t, h)

	var st DundStatus
	testwait.Until(t, "setup mode for the old dund", 0, func() bool {
		st = agentsOf(t, hs).Dund.orZero()
		return st.Problem == "old"
	})
	if st.Up || st.Action != "restart" || !strings.Contains(st.Say, "older than this gateway") || !strings.Contains(st.Detail, "v0.25.0-585") {
		t.Fatalf("an old dund: %+v", st)
	}
	if code, _, _ := get(t, hs, "/sessions", nil); code != http.StatusServiceUnavailable {
		t.Fatalf("/sessions with an old dund: %d", code)
	}
	// No retry loop: the follower asked once (the retry is 10 ms here).
	n := old.subscribes()
	testwait.Never(t, "the follower asking the old dund again", 300*time.Millisecond, func() bool { return old.subscribes() > n })

	// Restart: the old dund is asked to move onto the host's dun; it
	// re-execs as a new dund on the same socket.
	if code, body := post(t, hs, "/setup"); code != 200 {
		t.Fatalf("POST /setup: %d %s", code, body)
	}
	u := testwait.Recv(t, "the upgrade asked of the old dund", 0, old.upgrades)
	if u.Exe != s.agent("dun").config().Command {
		t.Fatalf("the restart onto %+v", u)
	}
	old.ln.Close()
	os.Remove(h.sock)
	realDund(t, h.sock)
	waitSetup(t, hs, "up", func(st DundStatus) bool { return st.Up })
	if code, _, body := get(t, hs, "/model", nil); code != 200 {
		t.Fatalf("/model after the restart: %d %s", code, body)
	}
}

func (d *DundStatus) orZero() DundStatus {
	if d == nil {
		return DundStatus{}
	}
	return *d
}

// A gateway that does not require dund (every other test's) has no setup
// mode: /agents has no "dund", and /setup is not found.
func TestNoSetupModeWithoutRequire(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	if a := agentsOf(t, hs); a.Dund != nil || len(a.Agents) != 1 {
		t.Fatalf("/agents: %+v %+v", a.Agents, a.Dund)
	}
	if code, _, _ := get(t, hs, "/setup", nil); code != http.StatusNotFound {
		t.Fatalf("/setup: %d", code)
	}
}

// detSetupGW is a gateway with detection on that requires dund at h: its
// agents.json dun is the test binary at version, from before --start
// when noStart; the managed dun comes from rel at v0.26.0, its starts
// logged to the file it returns.
func detSetupGW(t *testing.T, h *fakeDundHost, version string, noStart bool) (*detGW, *Managed, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	uh, home := t.TempDir(), t.TempDir()
	starts := filepath.Join(t.TempDir(), "starts")
	rel := newRelease(t)
	rel.publish(t, "v0.26.0", starts, nil)
	m := rel.managed(t, filepath.Join(home, "agents"), home)
	env := map[string]string{fakeAgentEnv: "1", fakeNameEnv: "dun", fakeVersionEnv: version}
	if noStart {
		env[fakeNoStartEnv] = "1"
	}
	yes := true
	cfg := Config{Agents: map[string]AgentConfig{"dun": {Command: exe, Args: []string{"acp"}, Dun: &yes, Env: env}}}
	g := newDetGW(t, cfg, home, uh, filepath.Join(uh, "empty"), m)
	g.s.Name = "hz"
	g.s.msg.dund = h.dund
	g.s.msg.dundAt = func() string { return h.sock }
	g.s.requireDund()
	g.s.model.putDelay = setupPutDelay
	g.s.startModel()
	t.Cleanup(func() { g.s.msg.close(); followerDone(t, g.s) }) // before newDetGW's close
	return g, m, starts
}

// The incident of 2026-12-28: a new gateway, the host's dun a release
// from before `dund wake --start`, dund not running. The gateway does not
// run a start that cannot work; setup mode names the host's dun as too
// old and Set up as the fix; Set up installs the managed dun and starts
// dund with it.
func TestSetupInstallsDunOverOneTooOld(t *testing.T) {
	h := newFakeDundHost(t)
	g, m, starts := detSetupGW(t, h, "v0.25.0", true)

	var st DundStatus
	testwait.Until(t, "setup mode for the old dun", 0, func() bool {
		st = agentsOf(t, g.hs).Dund.orZero()
		return st.Problem == "olddun"
	})
	inSetupMode(t, g.hs, "olddun")
	if want := "This host's dun (v0.25.0) is older than this gateway needs. Set up installs dun for this gateway from its signed release and starts it."; st.Detail != want || st.Error != "" {
		t.Fatalf("the old dun's words: %+v, want %q", st, want)
	}
	if _, _, n := g.s.counts(); n != 0 {
		t.Fatalf("starts of dund with a dun that cannot start it: %d, want 0", n)
	}

	if code, body := post(t, g.hs, "/setup"); code != 200 {
		t.Fatalf("POST /setup: %d %s", code, body)
	}
	waitSetup(t, g.hs, "up", func(st DundStatus) bool { return st.Up })
	if v, _, ok := m.Current(); !ok || v != "v0.26.0" {
		t.Fatalf("the managed dun: %q %v", v, ok)
	}
	b, _ := os.ReadFile(starts)
	if !strings.Contains(string(b), "dund wake --start") {
		t.Fatalf("the managed dun's runs: %q, want its dund wake --start", b)
	}
	if code, _, body := get(t, g.hs, "/model", nil); code != 200 {
		t.Fatalf("/model: %d %s", code, body)
	}
}

// A new gateway and an old dund (its model_subscribe refused) of the
// host's dun's own version: Restart onto that dun cannot help, so it is
// not offered. Set up installs the managed dun and asks the old dund to
// move onto it.
func TestSetupOldDundOfTheHostsDun(t *testing.T) {
	h := newFakeDundHost(t)
	old := newOldDundOf(t, h.sock, "v0.25.0")
	g, m, _ := detSetupGW(t, h, "v0.25.0", false)

	var st DundStatus
	testwait.Until(t, "setup mode for the old dund", 0, func() bool {
		st = agentsOf(t, g.hs).Dund.orZero()
		return st.Problem == "olddun"
	})
	if st.Action != "setup" || st.Say != "dund is older than this gateway on hz" || !strings.Contains(st.Detail, "This host's dun (v0.25.0) is older than this gateway needs. Set up installs dun") {
		t.Fatalf("an old dund of the host's dun: %+v", st)
	}

	if code, body := post(t, g.hs, "/setup"); code != 200 {
		t.Fatalf("POST /setup: %d %s", code, body)
	}
	u := testwait.Recv(t, "the upgrade asked of the old dund", 0, old.upgrades)
	if want := m.DunPath("v0.26.0"); u.Exe != want {
		t.Fatalf("the old dund moved onto %+v, want %s", u, want)
	}
	old.ln.Close()
	os.Remove(h.sock)
	realDund(t, h.sock)
	waitSetup(t, g.hs, "up", func(st DundStatus) bool { return st.Up })
	if code, _, body := get(t, g.hs, "/model", nil); code != 200 {
		t.Fatalf("/model after the move: %d %s", code, body)
	}
}

// In setup mode the person can still update the gateway and open a shell
// on the host: /updates, /updates/self and /term/ answer as they do
// outside it.
func TestSetupModeServesUpdatesAndShells(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	home := t.TempDir()
	t.Setenv("HOME", home)
	h := newFakeDundHost(t)
	t.Setenv(fakeDundFailEnv, "dund: cannot start here")
	s, hs := setupGW(t, h)
	waitSetup(t, hs, "failed", func(st DundStatus) bool { return st.Problem == "failed" })

	ran := make(chan struct{}, 2)
	rel := newRelease(t)
	rel.publish(t, "v0.26.0", "", nil)
	c := &update.Checker{ManifestURL: rel.srv.URL + "/dun-manifest.json", Keys: []update.PublicKey{rel.pub}, Home: s.Home, Fetch: &update.Fetcher{AllowHTTP: true}}
	s.EnableUpdates(&Updates{Checker: c, Platform: update.Platform(runtime.GOOS, runtime.GOARCH), Env: cleanEnv(os.Environ()),
		RunSelf: func() error { ran <- struct{}{}; return nil }})
	if code, _, body := get(t, hs, "/updates", nil); code != 200 || !strings.Contains(body, `"self"`) {
		t.Fatalf("/updates in setup mode: %d %s", code, body)
	}
	if a := agentsOf(t, hs); a.Updates == nil || a.Dund.orZero().Up {
		t.Fatalf("/agents in setup mode carries the updates' summary: %+v %+v", a.Updates, a.Dund)
	}
	if code, body := post(t, hs, "/updates/self"); code != 200 {
		t.Fatalf("POST /updates/self in setup mode: %d %s", code, body)
	}
	testwait.Recv(t, "dun-acp's own update, started from setup mode", 0, ran)
	if _, msg, code := opFields(t, hs, `mutation { dun { v1 { updateSelf { available } } } }`, nil); code != 200 {
		t.Fatalf("the mutation updateSelf in setup mode: %d %s", code, msg)
	}
	testwait.Recv(t, "dun-acp's own update, by the mutation", 0, ran)

	shellTest(t, hs, "", home)
	shellTest(t, hs, "/h/hz", home)
	if code, _, _ := get(t, hs, "/sessions", nil); code != http.StatusServiceUnavailable {
		t.Fatalf("/sessions, still in setup mode: %d", code)
	}
}
