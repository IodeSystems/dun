package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/iodesystems/dun/internal/acpgw"
	"github.com/iodesystems/dun/internal/testfixture"
	"github.com/iodesystems/std/testwait"
)

// The record seq end to end (docs/dun-acp.md "The incremental load"): a
// prompt through this build's bridge, dund and engine reaches the editor
// with each entry's record seq, rising; through the release's
// dund (and so its engine) the same prompt ends as it did, with none.
// After a dund restart, session/load's replay carries the same seqs
// (they are the record's, not dund's log's), but the received line's: the
// replay's message line carries its entry's.
func TestRecordSeq_EndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("runs two dunds")
	}
	t.Parallel()
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer llm.Close()
	newExe := testDun(t)

	t.Run("this dund", func(t *testing.T) {
		home, err := os.MkdirTemp("", "dx") // short: socket paths
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(home) })
		d := startCrossDundIn(t, home, newExe, llm.URL, "--dun", newExe) // its engines this build too
		a := startACP(t, d, newExe)
		cwd := t.TempDir()
		sid := a.newSession(cwd)
		if stop := a.prompt(sid, "hello"); stop != sdk.StopReasonEndTurn {
			t.Fatalf("stop %q", stop)
		}
		live := a.seqs(3) // the person's message received, its entry, and the reply
		for i := 1; i < len(live); i++ {
			if live[i] <= live[i-1] {
				t.Fatalf("record seqs %v do not rise", live)
			}
		}
		a.close()
		d.stop()

		d = startCrossDundIn(t, home, newExe, llm.URL, "--dun", newExe) // the restart
		a = startACP(t, d, newExe)
		a.load(sid, cwd) // the replay comes before the answer
		// The replay's user line is the received message at its mark, with
		// the mark's seq, as live; its entry's line (live, its delivered)
		// is left out.
		if got, want := a.seqs(0), []uint64{live[0], live[2]}; !slices.Equal(got, want) {
			t.Fatalf("after a dund restart the replay's record seqs are %v; want %v (live %v: received, entry, reply)", got, want, live)
		}
	})
	t.Run("the release's dund", func(t *testing.T) {
		old := testfixture.Release(t, crossRelease)
		d := startCrossDund(t, old, llm.URL, "--dun", old) // its engines the release too
		a := startACP(t, d, newExe)
		stop := a.prompt(a.newSession(t.TempDir()), "hello")
		if seqs := a.seqs(0); stop != sdk.StopReasonEndTurn || len(seqs) != 0 {
			t.Fatalf("stop %q, record seqs %v: want end_turn and none", stop, seqs)
		}
	})
}

// seqEditor is an editor that keeps the record seqs it is sent.
type seqEditor struct {
	crossEditor
	mu   sync.Mutex
	seqs []uint64
}

// SessionUpdate keeps the seq any update carries in its _meta: the
// entry's own update, or a session_info_update of its own.
func (e *seqEditor) SessionUpdate(_ context.Context, n sdk.SessionNotification) error {
	b, _ := json.Marshal(n.Update)
	var u struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	var seq uint64
	if json.Unmarshal(b, &u) == nil && u.Meta["dun/recordSeq"] != nil && json.Unmarshal(u.Meta["dun/recordSeq"], &seq) == nil && seq > 0 {
		e.mu.Lock()
		e.seqs = append(e.seqs, seq)
		e.mu.Unlock()
	}
	return nil
}

// acpRun is `exe acp` against a dund, with an editor that keeps the
// record seqs it is sent.
type acpRun struct {
	t     *testing.T
	ctx   context.Context
	cc    *sdk.ClientSideConnection
	ed    *seqEditor
	close func() // stdin closed, the process waited for (killed past a grace); once
}

func startACP(t *testing.T, d *crossDund, exe string) *acpRun {
	t.Helper()
	cmd := exec.Command(exe, "acp")
	cmd.Dir = t.TempDir()
	cmd.Env = d.env
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	var stderr strings.Builder
	cmd.Stderr = &syncWriter{w: &stderr}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	var once sync.Once
	a := &acpRun{t: t, ctx: ctx, ed: &seqEditor{}}
	a.close = func() {
		once.Do(func() {
			stdin.Close()
			select {
			case <-exited:
			case <-time.After(10 * time.Second): // testlint:timer a stop grace before a kill, not a failure
				_ = cmd.Process.Kill()
				<-exited
			}
			cancel()
			if t.Failed() {
				t.Logf("%s acp stderr:\n%s", exe, stderr.String())
			}
		})
	}
	t.Cleanup(a.close)
	a.cc = sdk.NewClientSideConnection(a.ed, stdin, stdout)
	a.cc.SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := a.cc.Initialize(ctx, sdk.InitializeRequest{ProtocolVersion: sdk.ProtocolVersionNumber}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	return a
}

func (a *acpRun) newSession(cwd string) sdk.SessionId {
	a.t.Helper()
	ns, err := a.cc.NewSession(a.ctx, sdk.NewSessionRequest{Cwd: cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		a.t.Fatalf("session/new: %v", err)
	}
	return ns.SessionId
}

func (a *acpRun) prompt(sid sdk.SessionId, text string) sdk.StopReason {
	a.t.Helper()
	res, err := a.cc.Prompt(a.ctx, sdk.PromptRequest{SessionId: sid, Prompt: []sdk.ContentBlock{sdk.TextBlock(text)}})
	if err != nil {
		a.t.Fatalf("session/prompt: %v", err)
	}
	return res.StopReason
}

func (a *acpRun) load(sid sdk.SessionId, cwd string) {
	a.t.Helper()
	if _, err := a.cc.LoadSession(a.ctx, sdk.LoadSessionRequest{SessionId: sid, Cwd: cwd, McpServers: []sdk.McpServer{}}); err != nil {
		a.t.Fatalf("session/load: %v", err)
	}
}

// seqs are the record seqs the editor was sent, once it has want of them
// (0: as they are now).
func (a *acpRun) seqs(want int) []uint64 {
	a.t.Helper()
	if want > 0 { // the editor may read the updates after the answer
		testwait.Eventually(a.t, func() bool { a.ed.mu.Lock(); defer a.ed.mu.Unlock(); return len(a.ed.seqs) >= want })
	}
	a.ed.mu.Lock()
	defer a.ed.mu.Unlock()
	return append([]uint64(nil), a.ed.seqs...)
}

// The incremental load across versions (docs/dun-acp.md "The incremental
// load"): this gateway, its agent `dun acp`, dund and the engines. With
// this build throughout, a reload keeps the gateway's log up to its
// newest record seq byte for byte and appends after it. With the
// release's bridge, dund and engines (no record seqs), and with this
// bridge on the release's dund after a rollback (it ignores the ask),
// the load takes today's path. Each way the turn is in the log once.
func TestRecordSeq_IncrementalLoadMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dunds, bridges and gateways")
	}
	t.Parallel()
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(llm.Close) // the subtests run after this returns
	newExe := testDun(t)
	for _, c := range []struct {
		name              string
		first, then       string // dund (and its engines) before and after the reload
		adopt             bool   // the reload's dund adopts the first's engine (dund killed, its engine runs on)
		bridge            string
		firstBridge       string // the first gateway's, when not bridge's
		gateway           string // "old": the release's dun-acp; "": this build's, in this process
		seqs, incremental bool
	}{
		{name: "this build", first: newExe, then: newExe, bridge: newExe, seqs: true, incremental: true},
		{name: "the release's bridge and dund", first: "old", then: "old", bridge: "old"},
		{name: "this bridge on a rolled back dund", first: newExe, then: "old", bridge: newExe, seqs: true},
		{name: "this dund with the release's engine", first: "old", then: newExe, adopt: true, firstBridge: "old", bridge: newExe},
		{name: "the release's bridge with this engine", first: newExe, then: newExe, bridge: "old"},
		{name: "the release's gateway on this build", first: newExe, then: newExe, bridge: newExe, gateway: "old", seqs: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			exe := func(e string) string {
				if e == "old" {
					return testfixture.Release(t, crossRelease)
				}
				return e
			}
			home, err := os.MkdirTemp("", "dx") // short: socket paths
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(home) })
			d := startCrossDundIn(t, home, exe(c.first), llm.URL, "--dun", exe(c.first))
			gateway := func(home, bridge string) *gatewayRun {
				if c.gateway == "old" {
					return startReleaseGateway(t, d, testfixture.ReleaseGateway(t, crossRelease), exe(bridge), home)
				}
				return startGateway(t, d, exe(bridge), home)
			}
			first := c.firstBridge
			if first == "" {
				first = c.bridge
			}
			g := gateway(t.TempDir(), first)
			cwd := t.TempDir()
			sid := g.newSession(cwd)
			g.prompt(sid, "hello")
			before := g.logLines(sid, c.seqs) // a seq line, when it is to come, has come
			g.close()
			if got := strings.Contains(strings.Join(before, "\n"), "dun/recordSeq"); got != c.seqs {
				t.Fatalf("record seqs in the log: %v, want %v:\n%s", got, c.seqs, strings.Join(before, "\n"))
			}
			if c.adopt {
				// The release's engine runs on; this dund adopts it, and
				// moves it to this build at its next idle (adopt.go, stale).
				if len(engineInfos(d.engines())) == 0 {
					t.Fatal("no engine on the link to adopt")
				}
				d.kill()
				d = startCrossDundIn(t, home, exe(c.then), llm.URL, "--dun", exe(c.then))
			} else if c.then != c.first {
				d.stop()
				d = startCrossDundIn(t, home, exe(c.then), llm.URL, "--dun", exe(c.then))
			}
			g = gateway(g.home, c.bridge)
			g.load(sid, cwd)
			after := g.logLines(sid, false)
			g.close()
			joined := strings.Join(after, "\n")
			if n := strings.Count(joined, `"text":"ok"`); n != 1 {
				t.Fatalf("the reply %d times in the log after the reload:\n%s", n, joined)
			}
			if n := strings.Count(joined, `"text":"hello"`); n != 1 {
				t.Fatalf("the message %d times in the log after the reload:\n%s", n, joined)
			}
			w := -1
			for i, l := range before {
				if strings.Contains(l, "dun/recordSeq") {
					w = i
				}
			}
			kept := w >= 0 && len(after) > w && slices.Equal(after[:w+1], before[:w+1])
			if kept != c.incremental {
				t.Fatalf("the log up to W kept as it was: %v, want %v\nbefore:\n%s\nafter:\n%s", kept, c.incremental, strings.Join(before, "\n"), joined)
			}
		})
	}
}

// gatewayRun is a gateway in this process with `bridge acp` as its dun
// agent against d, and a desk on it.
type gatewayRun struct {
	t    *testing.T
	home string // the gateway's
	stop func()
	k    *deskConn
	once sync.Once
}

func startGateway(t *testing.T, d *crossDund, bridge, home string) *gatewayRun {
	t.Helper()
	env := map[string]string{}
	for _, kv := range d.env {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	yes := true
	gw := acpgw.NewServer(acpgw.Config{Agents: map[string]acpgw.AgentConfig{
		"dun": {Command: bridge, Args: []string{"acp"}, Dun: &yes, Env: env}}}, "tok", t.Logf)
	gw.Home = home
	hs := httptest.NewServer(gw)
	g := &gatewayRun{t: t, home: home, stop: func() { hs.Close(); gw.Close() }}
	t.Cleanup(g.close)
	g.k = dialDesk(t, hs)
	g.initialize()
	return g
}

// startReleaseGateway is startGateway with a release's gateway, the
// process gwBin, in place of this build's.
func startReleaseGateway(t *testing.T, d *crossDund, gwBin, bridge, home string) *gatewayRun {
	t.Helper()
	env := map[string]string{}
	for _, kv := range d.env {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	agents, _ := json.Marshal(map[string]any{"agent_servers": map[string]any{
		"dun": map[string]any{"command": bridge, "args": []string{"acp"}, "dun": true, "env": env}}})
	if err := os.WriteFile(filepath.Join(home, "agents.json"), agents, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "token"), []byte("tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(gwBin, "serve", "--addr", "127.0.0.1:0", "--detect=false", "--relay", "off", "--webrtc=false")
	cmd.Env = append(noGitEnv(), "DUN_ACP_HOME="+home, "HOME="+home, "XDG_RUNTIME_DIR="+home, "DUN_HOME="+env["DUN_HOME"])
	out, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	addr := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			t.Log("release gateway:", sc.Text())
			if _, rest, ok := strings.Cut(sc.Text(), " at http://"); ok {
				select {
				case addr <- "http://" + strings.Fields(rest)[0]:
				default:
				}
			}
		}
		_ = cmd.Wait()
		close(exited)
	}()
	g := &gatewayRun{t: t, home: home, stop: func() {
		_ = cmd.Process.Signal(syscall.SIGTERM) // this test's own process, by its handle
		<-exited
	}}
	t.Cleanup(g.close)
	base := testwait.Recv(t, "the release gateway's address", 0, addr)
	g.k = dialDeskURL(t, strings.TrimSuffix(base, ","))
	g.initialize()
	return g
}

func (g *gatewayRun) initialize() {
	g.k.call("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{
		"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false}})
}

func (g *gatewayRun) close() { g.once.Do(g.stop) }

func (g *gatewayRun) newSession(cwd string) string {
	g.t.Helper()
	var ns struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(g.k.call("session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}}), &ns)
	if ns.SessionID == "" {
		g.t.Fatal("session/new gave no id")
	}
	return ns.SessionID
}

func (g *gatewayRun) prompt(sid, text string) {
	g.t.Helper()
	g.k.call("session/prompt", map[string]any{"sessionId": sid, "prompt": []any{map[string]any{"type": "text", "text": text}}})
}

func (g *gatewayRun) load(sid, cwd string) {
	g.t.Helper()
	g.k.call("session/load", map[string]any{"sessionId": sid, "cwd": cwd, "mcpServers": []any{}})
}

// logLines are the gateway's log of sid, once it has a record seq line
// when seq.
func (g *gatewayRun) logLines(sid string, seq bool) []string {
	g.t.Helper()
	var lines []string
	read := func() bool {
		files, _ := filepath.Glob(filepath.Join(g.home, "logs", "dun", "*.jsonl"))
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err == nil && strings.Contains(string(b), `"sessionId":"`+sid+`"`) {
				lines = strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
				return !seq || strings.Contains(string(b), "dun/recordSeq")
			}
		}
		return false
	}
	if !testwait.Eventually(g.t, read) {
		g.t.Fatalf("no log of %s in %s (seq line %v): %q", sid, g.home, seq, lines)
	}
	return lines
}

// A gateway that stops mid-turn and loads the session again after the
// turn ends: the reply it saw a part of is in its log once, whole, after
// the message, and the message once (the review of I2c: the snapshot's
// two reads could send an entry twice, or lose one).
func TestRecordSeq_GatewayRestartMidTurn(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dund, a bridge and gateways")
	}
	t.Parallel()
	release := make(chan struct{})
	var gated sync.Once
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		mine := false
		if strings.Contains(string(body), "more please") {
			gated.Do(func() { mine = true })
		}
		if !mine {
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"part\"}}]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\" rest\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(llm.Close)
	exe := testDun(t)
	home, err := os.MkdirTemp("", "dx") // short: socket paths
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	d := startCrossDundIn(t, home, exe, llm.URL, "--dun", exe)
	g := startGateway(t, d, exe, t.TempDir())
	cwd := t.TempDir()
	sid := g.newSession(cwd)
	g.prompt(sid, "hello")
	g.logLines(sid, true)
	g.k.request("session/prompt", map[string]any{"sessionId": sid, "prompt": []any{map[string]any{"type": "text", "text": "more please"}}})
	g.k.until("the reply's first part", func(m deskMsg) bool { return strings.Contains(string(m.Params), `"text":"part"`) })
	g.close() // mid-turn
	close(release)
	g = startGateway(t, d, exe, g.home)
	g.load(sid, cwd)
	var joined string
	// The turn ends after the load or before it: the log has the whole
	// reply once either way, when it has settled.
	if !testwait.Eventually(t, func() bool {
		joined = strings.Join(g.logLines(sid, false), "\n")
		return strings.Contains(joined, `"text":"part rest"`) || strings.Contains(joined, `"text":" rest"`)
	}) {
		t.Fatalf("the reply never ended in the log:\n%s", joined)
	}
	if n := strings.Count(joined, `"text":"more please"`); n != 1 {
		t.Fatalf("the message %d times in the log:\n%s", n, joined)
	}
	reply := ""
	after := false
	for _, l := range strings.Split(joined, "\n") {
		if strings.Contains(l, `"text":"more please"`) {
			after = true
			continue
		}
		if !after || !strings.Contains(l, `"agent_message_chunk"`) {
			continue
		}
		var m struct {
			Params struct {
				Update struct {
					Content struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"update"`
			} `json:"params"`
		}
		if json.Unmarshal([]byte(l), &m) == nil {
			reply += m.Params.Update.Content.Text
		}
	}
	if reply != "part rest" {
		t.Fatalf("the reply after the message is %q, want %q once:\n%s", reply, "part rest", joined)
	}
}
