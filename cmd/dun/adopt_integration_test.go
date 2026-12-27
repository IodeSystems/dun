//go:build unix

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testfixture"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// The real thing (docs/engine-adoption.md), the upgrade users do: a dund
// of a real release runs a turn that streams slowly from a fake LLM;
// mid-turn it is upgraded to this tree's build and re-execs. The engine is
// not stopped: the turn's tokens reach the client across the restart in
// order, none lost and none twice, the turn completes, and at its idle the
// engine moves to this tree's build.
//
// From each of adoptFrom: v0.21.0 takes no pidfile lock, v0.22.0 (the
// newest) is the first that does, so both an old dund without the lock and
// one that holds it across its re-exec hand over to this build.
func TestAdoptAcrossDundReexec(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dunds")
	}
	t.Parallel() // its own processes and env
	for _, from := range adoptFrom {
		t.Run(from, func(t *testing.T) {
			t.Parallel()
			adoptAcrossRestart(t, "", from)
		})
	}
}

// adoptFrom is the releases the adoption tests upgrade from (pinned in
// internal/testfixture/releases.json, fetched on demand).
var adoptFrom = []string{"v0.21.0", "v0.22.0"}

// The same through a real systemd user manager: dund runs as a transient
// service, the upgrade is the handover (the new build copied over the
// unit's binary, exit 75, systemd starts it again), and the engine, in a
// scope of its own, outlives the service's cgroup. Opt-in
// (DUN_TEST_SYSTEMD=1): it runs units in the user's own systemd manager.
func TestAdoptAcrossSystemdHandover(t *testing.T) {
	if os.Getenv("DUN_TEST_SYSTEMD") != "1" {
		t.Skip("DUN_TEST_SYSTEMD=1 runs it in the user's systemd manager")
	}
	if _, err := exec.LookPath("systemd-run"); err != nil {
		t.Skip("no systemd-run")
	}
	for _, from := range adoptFrom {
		t.Run(from, func(t *testing.T) { adoptAcrossRestart(t, "systemd", from) })
	}
}

// The handover under launchd (handover.go): dund runs as a LaunchAgent —
// its label in XPC_SERVICE_NAME, so underServiceManager and the
// handover's install-and-exit-75 path are the launchd ones — under a
// manager with launchd's relaunch semantics: the rendered agent's
// KeepAlive.SuccessfulExit=false (a clean stop stays stopped, every other
// exit — the handover's 75 among them — relaunches, service_launchd.go).
// The restart completes as under systemd: the turn's tokens cross it, none
// lost and none twice, and the engine is adopted on the new build. The real
// launchd relaunch runs on a Mac (the ops plan); this is the same flow it
// will run, with the manager replaced by its documented behaviour. Opt-in
// (DUN_TEST_LAUNCHD=1).
func TestAdoptAcrossLaunchdHandover(t *testing.T) {
	if os.Getenv("DUN_TEST_LAUNCHD") != "1" {
		t.Skip("DUN_TEST_LAUNCHD=1 runs it under a launchd-semantics manager")
	}
	for _, from := range adoptFrom {
		t.Run(from, func(t *testing.T) { adoptAcrossRestart(t, "launchd", from) })
	}
}

func adoptAcrossRestart(t *testing.T, viaManager, from string) {
	const words = 30
	// A handover checks the new build (serve --check) before it exits: the
	// turn must outlast that.
	wordGap := 100 * time.Millisecond
	if viaManager != "" {
		wordGap = 400 * time.Millisecond
	}
	bins := t.TempDir()
	v1, v2 := filepath.Join(bins, "v1", "dun"), filepath.Join(bins, "v2", "dun")
	// The old build is the release as published (internal/testfixture
	// fetched it), the new one this tree's: this test
	// binary, which is dun when asDunEnv is set (TestMain). Each test
	// copies them: a handover writes the new build over the unit's binary.
	// The variable is in dund's environment below: the release ignores
	// it, and what it execs or starts of this build inherits it.
	testfixture.Copy(t, testfixture.Release(t, from), v1)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	testfixture.Copy(t, self, v2)
	// The build the new one says it is, asked of testDun, not of the copy
	// just written: an exec of a file this process has just written can
	// meet ETXTBSY while a parallel test forks (golang/go#22315).
	oldBuild, newBuild := from, buildOf(t, testDun(t))
	if newBuild == oldBuild {
		t.Fatalf("this tree's dun says it is %s, the release it upgrades from", newBuild)
	}

	// The fake LLM: the turn's request streams w01..w30 slowly; anything
	// else (a suggestion, a title) is answered at once.
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		chunk := func(s string) {
			b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": s}}}})
			fmt.Fprintf(w, "data: %s\n\n", b)
			w.(http.Flusher).Flush()
		}
		if strings.Contains(string(body), "COUNT SLOWLY") && !strings.Contains(string(body), "w01") {
			// A slow model: a word every wordGap, the stream the restart
			// waits out (pacing a fake, not waiting for an event).
			tick := time.NewTicker(wordGap)
			for i := 1; i <= words; i++ {
				chunk(fmt.Sprintf("w%02d ", i))
				<-tick.C
			}
			tick.Stop()
		} else {
			chunk("ok")
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer llm.Close()

	home, err := os.MkdirTemp("", "da") // short: socket paths
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	ws := t.TempDir()
	sock := filepath.Join(home, "d.sock")
	env := []string{"DUN_HOME=" + home, "HOME=" + home, "DUN_REGISTRY=off",
		"DUN_NO_AUTOBUILD=1", "DUN_NO_SELFUPDATE=1", "DUN_MEMORY=0", "DUN_CODE_SEARCH=0", "DUN_USER_RULES=0",
		"DUN_NO_BROWSER=1", "POLY_LSP_NO_DAEMON=1", "DUN_URL=" + llm.URL + "/v1", "DUN_MODEL=m", "DUN_LLM_KEY=k",
		"DUN_CHILD=", "DUN_DUND=", asDunEnv + "=1"}
	logPath := filepath.Join(home, "dund.log")
	logf, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logf.Close()
	argv := []string{v1, "dund", "--home", home, "--socket", sock, "serve"}
	var stopDund func()
	var stopCh chan struct{}
	if viaManager == "systemd" {
		// The unit as `dund service install` writes it, in what matters
		// here: restart on 75, output to a file.
		unit := fmt.Sprintf("dun-adopt-test-%d-%s", os.Getpid(), strings.ReplaceAll(from, ".", "-"))
		run := []string{"--user", "--unit=" + unit, "--collect", "-p", "Restart=on-failure", "-p", "RestartSec=1",
			"-p", "SuccessExitStatus=75", "-p", "RestartForceExitStatus=75",
			"-p", "StandardOutput=append:" + logPath, "-p", "StandardError=append:" + logPath}
		for _, e := range env {
			run = append(run, "--setenv="+e)
		}
		// The user manager's bus, which TestMain's XDG_RUNTIME_DIR hides.
		mgr := func(name string, args ...string) *exec.Cmd {
			c := exec.Command(name, args...)
			c.Env = append(os.Environ(), fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", os.Getuid()))
			return c
		}
		if out, err := mgr("systemd-run", append(append(run, "--"), argv...)...).CombinedOutput(); err != nil {
			t.Fatalf("systemd-run: %v\n%s", err, out)
		}
		stopDund = func() {
			_ = mgr("systemctl", "--user", "stop", unit).Run()
			_ = mgr("systemctl", "--user", "reset-failed", unit).Run()
		}
	} else if viaManager == "launchd" {
		// The manager, as the rendered agent says it is (service_launchd.go):
		// the dund's label in XPC_SERVICE_NAME, KeepAlive.SuccessfulExit=false
		// — a clean stop stays stopped, every other exit (the handover's 75
		// among them) relaunches — and the agent's PATH the engines need.
		stopCh = make(chan struct{})
		var mu sync.Mutex
		proc := func() *exec.Cmd {
			c := exec.Command(argv[0], argv[1:]...)
			c.Env = append(os.Environ(), append(env, "XDG_RUNTIME_DIR="+home,
				"INVOCATION_ID=", "XPC_SERVICE_NAME=com.iodesystems.dund", "PATH=/opt/homebrew/bin:/usr/bin:/bin")...)
			c.Stdout, c.Stderr = logf, logf
			return c
		}
		var running *exec.Cmd
		mu.Lock()
		running = proc()
		if err := running.Start(); err != nil {
			t.Fatal(err)
		}
		mu.Unlock()
		go func() {
			for {
				_ = running.Wait()
				select {
				case <-stopCh:
					return
				default:
				}
				// A non-successful exit relaunches (SuccessfulExit=false),
				// after ThrottleInterval (3 in the agent): the manager's
				// own delay, played as it is; a stop ends it early.
				select {
				case <-stopCh:
					return
				case <-time.After(3 * time.Second): // testlint:timer the service manager's ThrottleInterval, played as it is
				}
				mu.Lock()
				running = proc()
				if err := running.Start(); err != nil {
					t.Errorf("relaunch: %v", err)
					mu.Unlock()
					return
				}
				mu.Unlock()
			}
		}()
		stopDund = func() {
			// launchctl kill SIGTERM: dund exits 0, and the agent stays stopped.
			close(stopCh)
			mu.Lock()
			p := running
			mu.Unlock()
			if p != nil && p.Process != nil {
				_ = p.Process.Signal(syscall.SIGTERM)
				// The manager's goroutine owns p.Wait() and stops relaunching
				// once stopCh is closed; give it a bounded moment to end, the
				// leftover engines are killed by pid in the deferred cleanup.
				<-time.After(500 * time.Millisecond) // testlint:timer a bounded moment for the fake manager to end; the cleanup kills by pid
			}
		}
	} else {
		// No manager: dund runs directly, no handover, no scopes.
		dund := exec.Command(argv[0], argv[1:]...)
		dund.Env = append(os.Environ(), append(env, "XDG_RUNTIME_DIR="+home, "INVOCATION_ID=", "XPC_SERVICE_NAME=")...)
		dund.Stdout, dund.Stderr = logf, logf
		if err := dund.Start(); err != nil {
			t.Fatal(err)
		}
		stopDund = func() {
			// SIGTERM: a stop, which ends the engines.
			_ = dund.Process.Signal(syscall.SIGTERM)
			exited := make(chan struct{})
			go func() { _ = dund.Wait(); close(exited) }()
			select {
			case <-exited:
			case <-time.After(30 * time.Second): // testlint:timer a stop grace before a kill in cleanup, not a failure
				_ = dund.Process.Kill()
			}
		}
	}
	engines := filepath.Join(home, "dund", "engines")
	defer func() {
		stopDund()
		// Then any engine left, by pid.
		for _, info := range engineInfos(engines) {
			_ = syscall.Kill(info.Pid, syscall.SIGKILL)
		}
		logs, _ := filepath.Glob(filepath.Join(engines, "*.log"))
		logs = append([]string{logPath}, logs...)
		if t.Failed() {
			for _, l := range logs {
				b, _ := os.ReadFile(l)
				t.Logf("%s:\n%s", l, b)
			}
		}
	}()

	c := dialAdoptDund(t, sock)
	c.send("c1", "", &proto.Create{Workspace: ws, Args: []string{"--no-tools"}})
	ack := c.until("create", func(ev proto.Event) bool { return ev.Type == "ack" && ev.Re == "c1" })
	if p := ack.Payload.(*proto.Ack); p.Error != "" {
		t.Fatalf("create: %s", p.Error)
	}
	id := ack.Session
	c.send("c2", id, &proto.Subscribe{})
	c.until("subscribe", func(ev proto.Event) bool { return ev.Type == "ack" && ev.Re == "c2" })
	if infos := engineInfos(engines); len(infos) != 1 || infos[0].Version != oldBuild || infos[0].Session != id {
		t.Fatalf("engines: %+v", infos)
	}
	enginePid := engineInfos(engines)[0].Pid
	if viaManager == "systemd" {
		// In a scope of its own, not in the service's cgroup.
		cg, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", enginePid))
		if !strings.Contains(string(cg), ".scope") || strings.Contains(string(cg), "dun-adopt-test-") {
			t.Fatalf("engine cgroup: %s", cg)
		}
	}
	c.send("c3", id, &proto.User{Content: "COUNT SLOWLY to thirty"})

	// Mid-turn: the upgrade, at once (an adoptable engine is waited for by
	// nothing).
	var got []string
	upgraded := false
	for !upgraded {
		ev := c.next("a token")
		if tk, ok := ev.Payload.(*proto.Token); ok {
			got = append(got, tk.Text)
			if len(got) == 8 {
				c.send("c4", "", &proto.Upgrade{Exe: v2, Version: newBuild})
				upgraded = true
			}
		}
	}
	// The old dund's last events, to its socket's end.
	for {
		ev, ok := c.read()
		if !ok {
			break
		}
		if ack, isAck := ev.Payload.(*proto.Ack); isAck && ev.Re == "c4" && ack.Error != "" {
			t.Fatalf("upgrade: %s", ack.Error)
		}
		if tk, isTok := ev.Payload.(*proto.Token); isTok {
			got = append(got, tk.Text)
		}
	}
	if len(got) >= words {
		t.Fatalf("the turn ended before the restart (%d tokens): slow the fake LLM", len(got))
	}
	old := len(got)

	// The new dund (the same pid after an exec, a new one after a
	// handover), the engine still running.
	c2 := dialAdoptDund(t, sock)
	c2.send("h", "", &proto.Hello{Version: "test"})
	hello := c2.until("hello", func(ev proto.Event) bool { return ev.Re == "h" })
	if hr, ok := hello.Payload.(*proto.HelloReply); !ok || hr.Version != newBuild {
		t.Fatalf("hello after the restart: %+v", hello.Payload)
	}
	if syscall.Kill(enginePid, 0) != nil {
		t.Fatal("the engine died with the restart")
	}
	// This client followed the old dund's log: it follows on in the new one
	// after its first event (seq 1, the adoption's "started"). From the
	// start (After 0) the log holds no history, so dund sends a snapshot
	// instead (TestAdoptedSessionFromTheStartGetsTheConversation).
	c2.send("s", id, &proto.Subscribe{After: 1})
	var message string
	done := false
	for !done {
		ev := c2.next("the turn's end")
		switch p := ev.Payload.(type) {
		case *proto.Snapshot:
			t.Fatalf("a snapshot for a client caught up: %d events", len(p.State))
		case *proto.Token:
			got = append(got, p.Text)
		case *proto.Message:
			message = p.Content
		case *proto.Done:
			done = true
		case *proto.History:
			if p.Reason == proto.HistoryReattach {
				t.Fatal("the ring overflowed")
			}
		}
	}
	var want []string
	for i := 1; i <= words; i++ {
		want = append(want, fmt.Sprintf("w%02d ", i))
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("tokens across the restart (%d before it):\n got %q\nwant %q", old, got, want)
	}
	if strings.TrimSpace(message) != strings.TrimSpace(strings.Join(want, "")) {
		t.Fatalf("message = %q", message)
	}
	if old == 0 {
		t.Fatal("no token before the restart")
	}

	// Idle now: the v1 engine moves to v2.
	var infos []proto.EngineInfo
	if !testwait.Eventually(t, func() bool {
		infos = engineInfos(engines)
		return len(infos) == 1 && infos[0].Version == newBuild && infos[0].Session == id && infos[0].Pid != enginePid
	}) {
		t.Fatalf("the adopted engine did not move to %s: %+v", newBuild, infos)
	}
	if syscall.Kill(enginePid, 0) == nil {
		t.Fatal("the old engine still runs")
	}
	b, _ := os.ReadFile(logPath)
	want = []string{"restarting into " + v2, "adopted engine"}
	if viaManager != "" {
		want[0] = "exiting 75 for the service manager"
	}
	for _, w := range want {
		if !strings.Contains(string(b), w) {
			t.Errorf("dund's log does not say %q", w)
		}
	}
}

// buildOf is the build the dun at exe says it is (dun --version's first
// line, "dun <build>").
func buildOf(t *testing.T, exe string) string {
	t.Helper()
	cmd := exec.Command(exe, "--version")
	cmd.Env = append(os.Environ(), "DUN_NO_SELFUPDATE=1", "DUN_NO_AUTOBUILD=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s --version: %v", exe, err)
	}
	first, _, _ := strings.Cut(string(out), "\n")
	b, ok := strings.CutPrefix(strings.TrimSpace(first), "dun ")
	if !ok || b == "" {
		t.Fatalf("%s --version: %q", exe, out)
	}
	return b
}

func engineInfos(dir string) []proto.EngineInfo {
	paths, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	var out []proto.EngineInfo
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var info proto.EngineInfo
		if json.Unmarshal(b, &info) == nil {
			out = append(out, info)
		}
	}
	return out
}

type adoptConn struct {
	t  *testing.T
	c  net.Conn
	sc *bufio.Scanner
}

// dialAdoptDund connects to a dund's socket, waiting for it to listen.
func dialAdoptDund(t *testing.T, sock string) *adoptConn {
	t.Helper()
	var c net.Conn
	var err error
	if !testwait.Eventually(t, func() bool {
		c, err = net.Dial("unix", sock)
		return err == nil
	}) {
		t.Fatalf("dund did not listen on %s: %v", sock, err)
	}
	t.Cleanup(func() { c.Close() })
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	return &adoptConn{t: t, c: c, sc: sc}
}

func (d *adoptConn) send(cid, session string, payload any) {
	d.t.Helper()
	cmd := proto.NewCommand(cid, payload)
	cmd.Session = session
	b, _ := json.Marshal(cmd)
	if _, err := d.c.Write(append(b, '\n')); err != nil {
		d.t.Fatal(err)
	}
}

// read is the next event, false at the socket's end.
func (d *adoptConn) read() (proto.Event, bool) {
	_ = d.c.SetReadDeadline(testwait.Deadline(d.t))
	for d.sc.Scan() {
		var ev proto.Event
		if json.Unmarshal(d.sc.Bytes(), &ev) == nil {
			return ev, true
		}
	}
	return proto.Event{}, false
}

func (d *adoptConn) next(what string) proto.Event {
	d.t.Helper()
	ev, ok := d.read()
	if !ok {
		d.t.Fatalf("waiting for %s: dund's socket ended (%v)", what, d.sc.Err())
	}
	return ev
}

func (d *adoptConn) until(what string, match func(proto.Event) bool) proto.Event {
	d.t.Helper()
	for {
		if ev := d.next(what); match(ev) {
			return ev
		}
	}
}
