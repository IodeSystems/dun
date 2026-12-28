package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/std/testwait"
)

// An update's check, stage 1 (proof.go; docs/relay.md "Checking an
// update"): which gateway (gateway.go), and the check that observes it and
// records proved or failed in its own home, putting nothing back.

// Which gateway, in each layout dun-acp runs in.
func TestResolveGatewayLayouts(t *testing.T) {
	env := func(kv ...string) func(string) string {
		return func(k string) string {
			for i := 0; i+1 < len(kv); i += 2 {
				if kv[i] == k {
					return kv[i+1]
				}
			}
			return ""
		}
	}
	userCg := func(unit string) string {
		return "0::/user.slice/user-1000.slice/user@1000.service/app.slice/" + unit + ".service\n"
	}
	beta := t.TempDir()
	if err := writeServiceUnit(beta, "dun-acp-beta"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, home, flag string
		self             bool
		w                gwWorld
		unit, scope      string
	}{
		// A desktop's beta gateway: a user unit with DUN_ACP_HOME and the
		// service.json service install wrote.
		{"desktop beta, serve", beta, "", true, gwWorld{env(), userCg("dun-acp-beta")}, "dun-acp-beta", scopeUser},
		{"desktop beta, its update unit", beta, "", false, gwWorld{env(), userCg("dun-acp-beta-update")}, "dun-acp-beta", scopeUser},
		{"desktop beta, the systemd-run check", beta, "dun-acp-beta", false, gwWorld{env(), userCg("run-u42")}, "dun-acp-beta", scopeUser},
		// hz staging: user units written by hand, no service.json.
		{"hz-beta app, serve (no --unit)", t.TempDir(), "", true, gwWorld{env(), userCg("dun-beta-app")}, "dun-beta-app", scopeUser},
		{"hz-beta app, its update unit", t.TempDir(), "dun-beta-app", false, gwWorld{env(), userCg("dun-beta-app-update")}, "dun-beta-app", scopeUser},
		{"hz-beta host, serve --unit", t.TempDir(), "dun-beta-host", true, gwWorld{env(), userCg("dun-beta-host")}, "dun-beta-host", scopeUser},
		// app.dun (prod): a system unit, its updater another system unit.
		{"app.dun gateway", t.TempDir(), "", true, gwWorld{env(), "0::/system.slice/dun-app.service\n"}, "dun-app", scopeSystem},
		{"app.dun updater", t.TempDir(), "", false, gwWorld{env(), "0::/system.slice/dun-app-update.service\n"}, "dun-acp", scopeSystem},
		// A Mac's launchd agent.
		{"launchd", t.TempDir(), "", true, gwWorld{env("XPC_SERVICE_NAME", "com.iodesystems.dun-acp"), ""}, "dun-acp", scopeLaunchd},
		// A terminal: no unit.
		{"terminal", t.TempDir(), "", true, gwWorld{env(), "0::/user.slice/user-1000.slice/session-2.scope\n"}, "dun-acp", ""},
	} {
		g := resolveGateway(c.home, c.flag, c.self, c.w)
		if g.Home != c.home || g.Unit != c.unit || g.Scope != c.scope {
			t.Errorf("%s: %+v, want unit %s scope %q", c.name, g, c.unit, c.scope)
		}
	}
}

// checkWorld is a home with a gateway in it (running.json, the token),
// and a checker whose answers come from answer, on a fast clock.
func checkWorld(t *testing.T, exe string, answer func(route string, n int) (int, error)) *checker {
	t.Helper()
	h, e, g := checkHold, checkEvery, linkGrace
	checkHold, checkEvery, linkGrace = 300*time.Millisecond, 10*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { checkHold, checkEvery, linkGrace = h, e, g })
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "token"), []byte("tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := &liveState{dir: home, r: running{PID: 4242, Version: "v0.31.0", Started: time.Now(), File: fileID(exe), Relay: "https://relay.test", RelayUp: true}}
	l.listening("http://127.0.0.1:7477")
	c := newChecker(gateway{Home: home, Unit: "dun-acp", Exe: exe}, time.Until(testwait.Deadline(t)))
	c.alive = func(int) bool { return true }
	var mu sync.Mutex
	n := map[string]int{}
	c.ask = func(_ context.Context, url, token, route string) (int, error) {
		if token != "tok" {
			return http.StatusUnauthorized, nil
		}
		mu.Lock()
		n[route]++
		k := n[route]
		mu.Unlock()
		return answer(route, k)
	}
	return c
}

func stand(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "dun-acp")
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func lastCheck(t *testing.T, home string) update.State {
	t.Helper()
	return update.LoadState(update.StateFile(home))
}

// One slow /sessions (no answer within askTimeout) is "not yet", not a
// reset: on a loaded box the check still passes.
func TestCheckToleratesOneSlowAnswer(t *testing.T) {
	c := checkWorld(t, stand(t, "v0.31.0"), func(route string, n int) (int, error) {
		if route == "/sessions" && n == 3 {
			return 0, context.DeadlineExceeded
		}
		return 200, nil
	})
	if err := c.run(testwait.Ctx(t)); err != nil {
		t.Fatal(err)
	}
	st := lastCheck(t, c.g.Home)
	if st.Check == nil || st.Check.State != update.CheckProved || st.Proved == nil || st.Proved.Version != "v0.31.0" || !st.Proved.Link ||
		!slices.Equal(st.Proved.Routes, checkRoutes) || st.Proved.File != fileID(c.g.Exe) {
		t.Fatalf("check %+v proved %+v", st.Check, st.Proved)
	}
}

// The incident's build: in setup mode, /sessions answers 503. Against a
// proved build that served /sessions, the check fails and names it; it
// puts nothing back.
func TestCheckSetupModeBuildFails(t *testing.T) {
	exe := stand(t, "v0.31.0")
	c := checkWorld(t, exe, func(route string, n int) (int, error) {
		if route == "/sessions" {
			return http.StatusServiceUnavailable, nil
		}
		return 200, nil
	})
	c.within = 2 * time.Second // the bound is what is under test
	if err := update.EditState(c.g.Home, func(s *update.State) {
		s.Proved = &update.Proved{File: "old", Version: "v0.30.0", Routes: checkRoutes, Link: true}
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.run(testwait.Ctx(t)); err != nil {
		t.Fatal(err)
	}
	st := lastCheck(t, c.g.Home)
	if st.Check == nil || st.Check.State != update.CheckFailed || !strings.Contains(st.Check.Reason, "does not serve /sessions (503)") || st.Check.Version != "v0.31.0" {
		t.Fatalf("check %+v", st.Check)
	}
	if st.Proved.Version != "v0.30.0" || content(t, exe) != "v0.31.0" {
		t.Fatalf("proved %+v, exe %q: the check changed something", st.Proved, content(t, exe))
	}
	if log := content(t, filepath.Join(c.g.Home, "update.log")); !strings.Contains(log, "failed its check") || !strings.Contains(log, "nothing was put back") {
		t.Fatalf("update.log: %s", log)
	}
}

// With no proved build (the first hop), the floor is what a desk needs in
// setup mode too: /agents and /setup. A setup-mode build passes it.
func TestCheckFirstHopFloor(t *testing.T) {
	c := checkWorld(t, stand(t, "v0.31.0"), func(route string, n int) (int, error) {
		if route == "/sessions" {
			return http.StatusServiceUnavailable, nil
		}
		return 200, nil
	})
	if err := c.run(testwait.Ctx(t)); err != nil {
		t.Fatal(err)
	}
	if st := lastCheck(t, c.g.Home); st.Check.State != update.CheckProved || !slices.Equal(st.Proved.Routes, floorRoutes) {
		t.Fatalf("check %+v proved %+v", st.Check, st.Proved)
	}
}

// A 401 resets the hold every time: no proof.
func TestCheckRefusedTokenFails(t *testing.T) {
	c := checkWorld(t, stand(t, "v0.31.0"), func(route string, n int) (int, error) {
		if route == "/agents" && n%2 == 0 {
			return http.StatusUnauthorized, nil
		}
		return 200, nil
	})
	c.within = 2 * time.Second // the bound is what is under test
	_ = c.run(testwait.Ctx(t))
	if st := lastCheck(t, c.g.Home); st.Check.State != update.CheckFailed || !strings.Contains(st.Check.Reason, "/agents (401)") {
		t.Fatalf("check %+v", st.Check)
	}
}

// app.dun's updater: its home has no gateway in it (the gateway is
// another user's, in /var/lib/dun-app/state). It says so and records
// nothing.
func TestCheckCantCheckHere(t *testing.T) {
	home := t.TempDir()
	g := resolveGateway(home, "", false, gwWorld{getenv: func(string) string { return "" }, cgroup: "0::/system.slice/dun-app-update.service\n"})
	if err := newChecker(g, time.Minute).run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := lastCheck(t, home); st.Check != nil || st.Proved != nil {
		t.Fatalf("recorded %+v %+v", st.Check, st.Proved)
	}
	if log := content(t, filepath.Join(home, "update.log")); !strings.Contains(log, "can't check here: no gateway writes running.json in "+home) {
		t.Fatalf("update.log: %s", log)
	}
}

// One ~/.local/bin/dun-acp, two homes (a desktop's gateway and its beta):
// each gateway's start checks it in its own home, passed explicitly, and
// a check records in its own home only.
func TestSharedBinaryTwoHomes(t *testing.T) {
	exe := stand(t, "v0.31.0")
	a := checkWorld(t, exe, func(string, int) (int, error) { return 200, nil })
	b := t.TempDir()
	f := newFake(t, "linux")
	for _, home := range []string{a.g.Home, b} {
		startCheck(gateway{Home: home, Unit: map[string]string{a.g.Home: "dun-acp", b: "dun-acp-beta"}[home], Scope: scopeUser, Exe: exe}, f.restarter)
	}
	want := [][]string{
		{"systemd-run", "--user", "--collect", "--quiet", "-E", "DUN_ACP_HOME=" + a.g.Home, "--", exe, "update", "--prove", "--home", a.g.Home, "--unit", "dun-acp"},
		{"systemd-run", "--user", "--collect", "--quiet", "-E", "DUN_ACP_HOME=" + b, "--", exe, "update", "--prove", "--home", b, "--unit", "dun-acp-beta"},
	}
	if !slices.EqualFunc(f.ran, want, slices.Equal) {
		t.Fatalf("started %v", f.ran)
	}
	if err := a.run(testwait.Ctx(t)); err != nil {
		t.Fatal(err)
	}
	if st := lastCheck(t, a.g.Home); st.Proved == nil {
		t.Fatal("not proved in its own home")
	}
	if _, err := os.Stat(update.StateFile(b)); err == nil {
		t.Fatal("the other home was written")
	}
	// Proved here: this gateway's next start starts no check.
	f.ran = nil
	startCheck(a.g, f.restarter)
	if len(f.ran) != 0 {
		t.Fatalf("a proved build's start started %v", f.ran)
	}
}

// fakeGatewayEnv makes the test binary a gateway of the build named.
const fakeGatewayEnv = "DUN_ACP_TEST_FAKE_GATEWAY"

// fakeGateway is a gateway as its build's text says, "<how> <version>":
// ok serves every route on the relay; setup answers /sessions 503 (setup
// mode). It writes running.json with the real writer.
func fakeGateway() {
	how, v, _ := strings.Cut(os.Getenv(fakeGatewayEnv), " ")
	home := os.Getenv("DUN_ACP_HOME")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(1)
	}
	tok, _ := os.ReadFile(filepath.Join(home, "token"))
	go func() {
		_ = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+strings.TrimSpace(string(tok)) {
				http.Error(w, "no", http.StatusUnauthorized)
				return
			}
			if how == "setup" && r.URL.Path == "/sessions" {
				http.Error(w, "dund isn't usable: setup mode", http.StatusServiceUnavailable)
				return
			}
			if r.URL.Path == "/sessions" && r.URL.RawQuery != "dund=0&agents=0" {
				http.Error(w, "the check asked a /sessions that spawns", http.StatusTeapot)
				return
			}
			_, _ = w.Write([]byte("{}"))
		}))
	}()
	version = v
	live := newLive(home)
	live.r.File = fileID(os.Getenv("DUN_ACP_TEST_EXE"))
	live.linkTo("https://relay.test")
	live.listening(selfURL(ln.Addr()))
	live.linkUp(true)
	select {}
}

// startFake runs the test binary as the gateway of the build at exe, in
// home, until the test ends.
func startFake(t *testing.T, home, exe string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(self)
	c.Env = append(os.Environ(), fakeGatewayEnv+"="+content(t, exe), "DUN_ACP_HOME="+home, "DUN_ACP_TEST_EXE="+exe)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = c.Wait(); close(done) }()
	t.Cleanup(func() { _ = c.Process.Kill(); <-done })
}

// End to end: a gateway process in setup mode, asked over loopback with
// the home's token, against a proved build that served /sessions: failed,
// with its routes; then a working one: proved.
func TestCheckAGatewayProcess(t *testing.T) {
	h, e := checkHold, checkEvery
	checkHold, checkEvery = 300*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { checkHold, checkEvery = h, e })
	for _, c := range []struct{ build, state, reason string }{
		{"setup v0.31.0", update.CheckFailed, "dun-acp v0.31.0 does not serve /sessions (503)"},
		{"ok v0.31.0", update.CheckProved, ""},
	} {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, "token"), []byte("tok\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = update.EditState(home, func(s *update.State) {
			s.Proved = &update.Proved{File: "old", Version: "v0.30.0", Routes: checkRoutes, Link: true}
		})
		exe := stand(t, c.build)
		startFake(t, home, exe)
		ck := newChecker(gateway{Home: home, Unit: "dun-acp", Exe: exe}, time.Until(testwait.Deadline(t)))
		if c.state == update.CheckFailed {
			// The bound is what is under test: a working gateway passes
			// within the hold; a failing one only ends at it.
			ck.within = 3 * time.Second
		}
		testwait.Until(t, "the fake gateway's running.json", 0, func() bool { _, err := readRunning(home); return err == nil })
		if err := ck.run(testwait.Ctx(t)); err != nil {
			t.Fatal(err)
		}
		st := lastCheck(t, home)
		if st.Check == nil || st.Check.State != c.state || !strings.Contains(st.Check.Reason, c.reason) {
			t.Fatalf("%s: check %+v", c.build, st.Check)
		}
	}
}

// The floor never drops the proved
// build's routes.
func TestCheckFloor(t *testing.T) {
	c := &checker{}
	f, link := c.floor(update.State{Proved: &update.Proved{Routes: []string{"/agents", "/sessions"}, Link: true}})
	if !slices.Equal(f, []string{"/agents", "/setup", "/sessions"}) || !link {
		t.Fatalf("%v %v", f, link)
	}
	if f, link := c.floor(update.State{}); !slices.Equal(f, floorRoutes) || link {
		t.Fatalf("%v %v", f, link)
	}
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
