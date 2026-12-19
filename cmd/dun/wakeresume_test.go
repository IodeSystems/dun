//go:build unix

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/acpgw"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/testwait"
)

// Carl (2026-12-18): "Upon upgrade of dun-acp/dun, interrupted sessions
// need a poke to resume". An old install's gateway restart stopped dund
// with it (one cgroup); nothing started dund again until a desk opened a
// session. Here, the same in-process: a turn runs on a dund the gateway's
// bridge started; the gateway goes (its bridges with it) and the turn runs
// on; dund is then stopped as a restart of its cgroup stops it (SIGTERM,
// mid-turn); a new gateway starts, no desk attached, and its start
// (WakeDund) starts dund, whose recorded `[automatic]` continue reaches the
// model once. A second stop mid-continue leaves a quiet note, no second
// continue (resume_quiet).
func TestGatewayStartResumesACutTurnWithNoDesk(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dund and engines")
	}
	llm := newSlowLLM(t)
	home, err := os.MkdirTemp("", "dw") // short: socket paths
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	env := map[string]string{}
	for _, kv := range append(noGitEnv(), "DUN_HOME="+home, "HOME="+home, "XDG_RUNTIME_DIR="+home,
		"DUN_REGISTRY=off", "DUN_NO_AUTOBUILD=1", "DUN_NO_SELFUPDATE=1", "DUN_MEMORY=0", "DUN_CODE_SEARCH=0",
		"DUN_USER_RULES=0", "DUN_NO_BROWSER=1", "POLY_LSP_NO_DAEMON=1", "DUN_URL="+llm.srv.URL+"/v1", "DUN_MODEL=m",
		"DUN_LLM_KEY=k", "DUN_CHILD=", "DUN_DUND=", "INVOCATION_ID=", "XPC_SERVICE_NAME=") {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	// Whatever dund this test's bridges and wakes started, by the pid it
	// wrote (never one of another home), and its engines.
	t.Cleanup(func() {
		stopDundOf(t, home)
		for _, info := range engineInfos(filepath.Join(home, "dund", "engines")) {
			_ = syscall.Kill(info.Pid, syscall.SIGKILL)
		}
		if t.Failed() {
			b, _ := os.ReadFile(filepath.Join(home, "dund.log"))
			t.Logf("dund.log:\n%s", b)
		}
	})
	yes := true
	gateway := func() (*acpgw.Server, *httptest.Server) {
		gw := acpgw.NewServer(acpgw.Config{Agents: map[string]acpgw.AgentConfig{
			"dun": {Command: testDun(t), Args: []string{"acp"}, Dun: &yes, Env: env}}}, "tok", t.Logf)
		gw.Home = t.TempDir()
		return gw, httptest.NewServer(gw)
	}

	// Nothing recorded yet, no dund: a gateway's start starts none.
	gw0, hs0 := gateway()
	if line := gw0.WakeDund(context.Background()); !strings.Contains(line, "nothing waits") {
		t.Fatalf("a wake with nothing recorded: %q", line)
	}
	hs0.Close()
	gw0.Close()
	if _, up := dundcli.Running(home); up {
		t.Fatal("a wake with nothing recorded started dund")
	}

	gw, hs := gateway()
	k := dialDesk(t, hs)
	k.call("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{
		"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false}})
	cwd := t.TempDir()
	var ns struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(k.call("session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}}), &ns)
	if ns.SessionID == "" {
		t.Fatal("session/new: no id")
	}
	k.request("session/prompt", map[string]any{"sessionId": ns.SessionID,
		"prompt": []any{map[string]any{"type": "text", "text": slowPrompt}}})
	work := llm.next(t, "the turn's request")
	if work.auto {
		t.Fatalf("the first turn's request is the continue: %+v", work)
	}
	pid := dundPid(t, home)

	// The gateway goes, its bridges with it: the turn runs on.
	k.ws.Close()
	hs.Close()
	gw.Close()
	if work.cut() {
		t.Fatal("the gateway's stop cut the turn")
	}
	if p, up := dundcli.Running(home); !up || p != pid {
		t.Fatalf("the gateway's stop ended dund (pid %d, now %d up %v)", pid, p, up)
	}

	// dund stopped as its cgroup's restart stops it: the turn is cut.
	stopDund(t, home, pid)
	testwait.Until(t, "the stop to cut the turn's request", time.Minute, work.cut)

	// A new gateway, no desk: its start starts dund, which continues the
	// cut turn once.
	gw2, hs2 := gateway()
	t.Cleanup(func() { hs2.Close(); gw2.Close() })
	if line := gw2.WakeDund(context.Background()); !strings.Contains(line, "started dund: 1 session(s)") {
		t.Fatalf("the gateway's wake: %q", line)
	}
	cont := llm.next(t, "the continue's request")
	if !cont.auto {
		t.Fatalf("the request after the wake is not the [automatic] continue: %q", cont.last)
	}

	// Cut again, mid-continue: the next start leaves a quiet note and
	// wakes nothing.
	stopDund(t, home, dundPid(t, home))
	testwait.Until(t, "the second stop to cut the continue", time.Minute, cont.cut)
	if line := gw2.WakeDund(context.Background()); !strings.Contains(line, "started dund: 1 session(s)") {
		t.Fatalf("the second wake: %q", line)
	}
	testwait.Until(t, "the quiet note to clear the session's resume", time.Minute, func() bool {
		r, ok := registryRecord(home, ns.SessionID)
		return ok && r.Resume == "" && !r.ResumeQuiet
	})
	// The engine has the note when the record clears; a turn of its own
	// would be the model's next request. A third wake finds dund up.
	if line := gw2.WakeDund(context.Background()); !strings.Contains(line, "dund is running") {
		t.Fatalf("a wake with dund up: %q", line)
	}
	if n, autos := llm.counts(); n != 2 || autos != 1 {
		t.Fatalf("the model's turn requests: %d, continues %d; want 2 and 1 (one continue per cut turn)", n, autos)
	}
}

const slowPrompt = "WORK SLOWLY"

// slowLLM answers a turn's request (one that offers tools) with a word,
// then holds the stream open until the client goes: a turn that runs until
// something cuts it. Anything else (a title) is answered at once.
type slowLLM struct {
	srv  *httptest.Server
	mu   sync.Mutex
	reqs []*slowReq
	got  chan *slowReq
}

type slowReq struct {
	auto bool   // the last user message is dund's [automatic] continue
	last string // that message
	done chan struct{}
}

// cut: the client of this request went (its engine was stopped).
func (r *slowReq) cut() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

func newSlowLLM(t *testing.T) *slowLLM {
	l := &slowLLM{got: make(chan *slowReq, 16)}
	l.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
			Tools []json.RawMessage `json:"tools"`
		}
		_ = json.Unmarshal(body, &req)
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "data: %s\n\n", b)
			w.(http.Flusher).Flush()
		}
		last := ""
		if n := len(req.Messages); n > 0 && req.Messages[n-1].Role == "user" {
			if json.Unmarshal(req.Messages[n-1].Content, &last) != nil {
				last = string(req.Messages[n-1].Content)
			}
		}
		if len(req.Tools) == 0 || !strings.Contains(string(body), slowPrompt) {
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "ok"}, "finish_reason": "stop"}}})
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		sr := &slowReq{auto: strings.HasPrefix(last, "[automatic]"), last: last, done: make(chan struct{})}
		l.mu.Lock()
		l.reqs = append(l.reqs, sr)
		l.mu.Unlock()
		send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "working "}}}})
		l.got <- sr
		<-r.Context().Done() // until the engine goes
		close(sr.done)
	}))
	t.Cleanup(l.srv.Close)
	return l
}

// next is the next turn request, within a minute.
func (l *slowLLM) next(t *testing.T, what string) *slowReq {
	t.Helper()
	select {
	case r := <-l.got:
		return r
	case <-time.After(time.Minute):
		t.Fatalf("no %s", what)
		return nil
	}
}

func (l *slowLLM) counts() (n, autos int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range l.reqs {
		if r.auto {
			autos++
		}
	}
	return len(l.reqs), autos
}

// dundPid is the live dund of home, by its pidfile.
func dundPid(t *testing.T, home string) int {
	t.Helper()
	var pid int
	testwait.Until(t, "dund's pidfile", 30*time.Second, func() bool {
		p, up := dundcli.Running(home)
		pid = p
		return up
	})
	return pid
}

// stopDund stops home's dund (pid) as a stop of its cgroup does, SIGTERM,
// and waits for it to go.
func stopDund(t *testing.T, home string, pid int) {
	t.Helper()
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "dund to stop", time.Minute, func() bool {
		_, up := dundcli.Running(home)
		return !up
	})
}

// stopDundOf stops home's dund, if one runs, by the pid it wrote.
func stopDundOf(t *testing.T, home string) {
	b, err := os.ReadFile(filepath.Join(home, "dund.pid"))
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 || syscall.Kill(pid, 0) != nil {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	if !testwait.Within(30*time.Second, func() bool { _, up := dundcli.Running(home); return !up }) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// registryRecord is session id's record in home's dund registry.
func registryRecord(home, id string) (struct {
	Resume      string `json:"resume"`
	ResumeQuiet bool   `json:"resume_quiet"`
}, bool) {
	var recs []struct {
		ID          string `json:"id"`
		Resume      string `json:"resume"`
		ResumeQuiet bool   `json:"resume_quiet"`
	}
	var r struct {
		Resume      string `json:"resume"`
		ResumeQuiet bool   `json:"resume_quiet"`
	}
	b, err := os.ReadFile(filepath.Join(home, "dund", "sessions.json"))
	if err != nil || json.Unmarshal(b, &recs) != nil {
		return r, false
	}
	for _, x := range recs {
		if x.ID == id {
			r.Resume, r.ResumeQuiet = x.Resume, x.ResumeQuiet
			return r, true
		}
	}
	return r, false
}

// The cgroup half, through a real systemd user manager: a "gateway" that
// is a transient service whose process starts dund as `dun acp` does (it
// dials dund, none listens: tui.startDund), then a restart of that service
// as `dun-acp update --restart systemd` does it (KillMode=control-group,
// the default). dund is in a scope of its own, not the service's cgroup,
// and the restart leaves it running: its turns run on. Opt-in
// (DUN_TEST_SYSTEMD=1): it runs units in the user's own systemd manager.
func TestGatewayRestartLeavesDund(t *testing.T) {
	if os.Getenv("DUN_TEST_SYSTEMD") != "1" {
		t.Skip("DUN_TEST_SYSTEMD=1 runs it in the user's systemd manager")
	}
	if _, err := exec.LookPath("systemd-run"); err != nil {
		t.Skip("no systemd-run")
	}
	home, err := os.MkdirTemp("", "dg") // short: socket paths
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Cleanup(func() { stopDundOf(t, home) })
	// The user manager's bus, which TestMain's XDG_RUNTIME_DIR hides.
	mgr := func(args ...string) *exec.Cmd {
		c := exec.Command(args[0], args[1:]...)
		c.Env = append(os.Environ(), fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", os.Getuid()))
		return c
	}
	unit := fmt.Sprintf("dun-gw-test-%d", os.Getpid())
	run := []string{"systemd-run", "--user", "--unit=" + unit, "--collect", "-p", "Restart=no",
		"-p", "StandardOutput=append:" + filepath.Join(home, "gw.log"), "-p", "StandardError=append:" + filepath.Join(home, "gw.log")}
	for _, e := range []string{"DUN_HOME=" + home, "HOME=" + home, "DUN_REGISTRY=off", "DUN_NO_AUTOBUILD=1",
		"DUN_NO_SELFUPDATE=1", "DUN_MEMORY=0", "DUN_CODE_SEARCH=0", "DUN_USER_RULES=0", "DUN_NO_BROWSER=1",
		"POLY_LSP_NO_DAEMON=1", "DUN_URL=http://127.0.0.1:9/v1", "DUN_MODEL=m", "DUN_LLM_KEY=k"} {
		run = append(run, "--setenv="+e)
	}
	// The service's process: a client that starts dund, then stays, as
	// the gateway does.
	run = append(run, "--", "/bin/sh", "-c", `"$0" msg --who; exec sleep 3600`, testDun(t))
	if out, err := mgr(run...).CombinedOutput(); err != nil {
		t.Fatalf("systemd-run: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		_ = mgr("systemctl", "--user", "stop", unit).Run()
		_ = mgr("systemctl", "--user", "reset-failed", unit).Run()
		if t.Failed() {
			b, _ := os.ReadFile(filepath.Join(home, "gw.log"))
			d, _ := os.ReadFile(filepath.Join(home, "dund.log"))
			t.Logf("gw.log:\n%s\ndund.log:\n%s", b, d)
		}
	})
	mainPid := func() string {
		out, _ := mgr("systemctl", "--user", "show", "-p", "MainPID", "--value", unit).Output()
		return strings.TrimSpace(string(out))
	}
	pid := dundPid(t, home)
	cg, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cg), "/"+unit+".service") {
		t.Errorf("dund is in the gateway's cgroup: %s", cg)
	}
	was := mainPid()
	if out, err := mgr("systemctl", "--user", "restart", unit+".service").CombinedOutput(); err != nil {
		t.Fatalf("restart: %v\n%s", err, out)
	}
	testwait.Until(t, "the service to run again", 30*time.Second, func() bool {
		p := mainPid()
		return p != "" && p != "0" && p != was
	})
	if p, up := dundcli.Running(home); !up || p != pid {
		t.Fatalf("the gateway's restart ended dund (pid %d; now %d, up %v)", pid, p, up)
	}
}
