package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// The bridge against a real dund (service and server over a unix socket)
// whose engines are in-process stubs: dund's coordinated upgrade end to
// end, as an editor sees it.

// stubSpawner starts stub engines. An engine in a busy workspace starts
// in a turn that only an interrupt ends (it holds a pending upgrade);
// started again (--resume) it is idle.
type stubSpawner struct {
	mu   sync.Mutex
	n    int
	busy map[string]bool
}

func (s *stubSpawner) Spawn(ws string, args []string) (dund.Engine, error) {
	s.mu.Lock()
	s.n++
	id := fmt.Sprintf("20261209-1200%02d", s.n)
	i := slices.Index(args, "--resume")
	if i >= 0 {
		id = args[i+1]
	}
	busy := s.busy[ws] && i < 0
	s.mu.Unlock()
	e := &stubEngine{done: make(chan struct{})}
	e.inR, e.inW = io.Pipe()
	e.outR, e.outW = io.Pipe()
	go e.run(id, busy)
	return e, nil
}

type stubEngine struct {
	inR  *io.PipeReader
	inW  *io.PipeWriter
	outR *io.PipeReader
	outW *io.PipeWriter
	done chan struct{}
	once sync.Once
}

func (e *stubEngine) run(id string, busy bool) {
	defer e.Kill()
	enc := json.NewEncoder(e.outW)
	emit := func(ps ...any) {
		for _, p := range ps {
			_ = enc.Encode(proto.NewEvent(p))
		}
	}
	idle := &proto.TurnState{Phase: proto.PhaseIdle, Queued: []proto.QueuedMsg{}}
	emit(&proto.Session{ID: id}, &proto.Ready{Tools: []string{"exec"}},
		&proto.Settings{Model: "m1", Provider: "p", URL: "http://p/v1"},
		&proto.Commands{Items: []proto.CommandSpec{{Name: "effort", State: "2.5",
			Choices: []proto.CommandChoice{{Value: "1.5"}, {Value: "2.5"}}}}})
	if busy {
		emit(&proto.Turn{Kind: "user"}, &proto.TurnState{Phase: proto.PhaseWorking, Queued: []proto.QueuedMsg{}})
	} else {
		emit(idle)
	}
	n := 0
	sc := bufio.NewScanner(e.inR)
	for sc.Scan() {
		var c proto.Command
		if json.Unmarshal(sc.Bytes(), &c) != nil {
			continue
		}
		switch p := c.Payload.(type) {
		case *proto.User:
			n++
			if p.Content == "commit" { // recordseq_test.go: the message's entry is committed at record seq 41+n
				emit(&proto.UserEcho{ID: fmt.Sprintf("m%d", n), Content: p.Content})
				ev := proto.NewEvent(&proto.Committed{Kind: "user", ID: fmt.Sprintf("m%d", n)})
				ev.RecordSeq = uint64(41 + n)
				_ = enc.Encode(ev)
			}
			emit(&proto.UserEcho{ID: fmt.Sprintf("m%d", n), Content: p.Content}, &proto.Turn{Kind: "user"},
				&proto.TurnState{Phase: proto.PhaseWorking, Queued: []proto.QueuedMsg{}},
				&proto.Message{Role: "assistant", Content: "re: " + p.Content}, &proto.Done{}, idle)
		case *proto.Interrupt:
			if busy {
				busy = false
				emit(&proto.Done{Reason: "interrupted"}, idle)
			}
		case *proto.ControlCmd:
			if p.ID == "models" {
				emit(&proto.Models{Providers: []proto.ModelProvider{{Name: "p", URL: "http://p/v1", IDs: []string{"m1", "m2"}}}})
			}
		case *proto.Stop:
			emit(&proto.Exit{Reason: "stopped"})
			return
		}
	}
}

func (e *stubEngine) Stdin() io.Writer  { return e.inW }
func (e *stubEngine) Stdout() io.Reader { return e.outR }
func (e *stubEngine) Wait() error       { <-e.done; return nil }
func (e *stubEngine) Kill() {
	e.once.Do(func() { _ = e.outW.Close(); _ = e.inR.Close(); close(e.done) })
}

// conns remembers a listener's connections, to end them as dund's exit does.
type conns struct {
	net.Listener
	mu sync.Mutex
	cs []net.Conn
}

func (l *conns) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.mu.Lock()
		l.cs = append(l.cs, c)
		l.mu.Unlock()
	}
	return c, err
}

func (l *conns) closeAll() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.cs {
		_ = c.Close()
	}
}

// realDund is one dund process's life on dir, served on sock.
type realDund struct {
	svc *dund.Service
	ln  *conns
}

func startRealDund(t *testing.T, dir, sock, build string, sp dund.Spawner) *realDund {
	t.Helper()
	svc, err := dund.New(dir, sp)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	d := &realDund{svc: svc, ln: &conns{Listener: ln}}
	srv := dund.NewServer(svc, func(net.Conn) (string, error) { return "alice", nil })
	srv.SetBuild(build, "/x/dun", nil)
	go func() { _ = srv.Serve(d.ln) }()
	t.Cleanup(d.stop)
	return d
}

// stop is dund's exit: no listener, no engines, every client cut off.
func (d *realDund) stop() {
	_ = d.ln.Close()
	d.svc.Close()
	d.ln.closeAll()
}

// realRig is a bridge (build "test") between a fake editor and the dund
// on sock.
func realRig(t *testing.T, sock string) *rig {
	t.Helper()
	r := &rig{t: t, ed: &fakeEditor{}, cwd: t.TempDir(), dialFailed: make(chan struct{}, 64)}
	agentIn, editorOut := io.Pipe()
	editorIn, agentOut := io.Pipe()
	done := make(chan struct{})
	r.served = done
	dial := func() (net.Conn, error) {
		c, err := net.Dial("unix", sock)
		if err != nil {
			select {
			case r.dialFailed <- struct{}{}:
			default:
			}
		}
		return c, err
	}
	go func() {
		defer close(done)
		_ = Serve(agentIn, agentOut, dial, slog.New(slog.NewTextHandler(io.Discard, nil)), "test", Options{})
	}()
	r.cc = sdk.NewClientSideConnection(r.ed, editorOut, editorIn)
	r.cc.SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() {
		editorOut.Close()
		agentOut.Close()
		<-done
	})
	if _, err := r.cc.Initialize(context.Background(), sdk.InitializeRequest{ProtocolVersion: sdk.ProtocolVersionNumber}); err != nil {
		t.Fatal(err)
	}
	return r
}

func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "dunacp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func hasOption(opts []sdk.SessionConfigOption, id string) bool {
	return slices.ContainsFunc(opts, func(o sdk.SessionConfigOption) bool { return o.Select != nil && string(o.Select.Id) == id })
}

// waitTextual waits up to d for the agent's text to hold sub.
func waitPromptFor(t *testing.T, ch chan promptResult, d time.Duration) promptResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-testwait.After(t):
		t.Fatal("the prompt was not answered")
	}
	return promptResult{}
}

// A dund upgrade pending on another session's turn (Carl 2026-12-09: "acp
// not starting?" after make install). session/new answers at once with the
// model and thinking options; a prompt says the upgrade before anything
// else (the build, the other session's turn, /upgrade now) and is answered
// at once, as dund holds no person's message. /upgrade now restarts dund:
// a prompt sent while it is down waits for the redial, runs on the new
// dund, and ends end_turn. The stub engines write no transcript, so the
// new dund does not keep the bridge's session (nothing asked in it, as it
// sees it), the case of a session/new with no prompt yet: the bridge
// starts it again under its id (resubscribe).
func TestRealDundPendingUpgrade(t *testing.T) {
	t.Setenv("DUN_HOME", shortDir(t))
	base := shortDir(t)
	dir, sock, busyWS := filepath.Join(base, "dund"), filepath.Join(base, "d.sock"), t.TempDir()
	sp := &stubSpawner{busy: map[string]bool{busyWS: true}}
	d1 := startRealDund(t, dir, sock, "v1", sp)
	other, err := d1.svc.Create("alice", busyWS, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	// The other session's turn is dund's once its reader has read the
	// stub's Turn: asked before then, the upgrade finds nothing to wait
	// for and restarts at once (under load).
	if !testwait.Eventually(t, func() bool { return len(d1.svc.Waiting()) == 1 }) {
		t.Fatalf("the other session's turn: %+v", d1.svc.Waiting())
	}
	if err := d1.svc.RequestUpgrade("/x/dun", "v2"); err != nil {
		t.Fatal(err)
	}
	if !testwait.Eventually(t, func() bool {
		st := d1.svc.UpgradeStatus()
		return st != nil && len(st.Waiting) == 1
	}) {
		t.Fatalf("upgrade: %+v", d1.svc.UpgradeStatus())
	}
	if w := d1.svc.UpgradeStatus().Waiting[0]; w.Session != other || w.What != "turn" {
		t.Fatalf("waits for %+v", d1.svc.UpgradeStatus().Waiting)
	}

	r := realRig(t, sock)
	start := time.Now()
	res, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 20*time.Second { // waiting on the other turn would hang: well under that, and a busy box is slow
		t.Errorf("session/new took %s", took)
	}
	if !hasOption(res.ConfigOptions, optModel) || !hasOption(res.ConfigOptions, optEffort) {
		t.Errorf("options: %+v", res.ConfigOptions)
	}
	sid := res.SessionId

	ch := r.prompt(sid, "hello")
	got := r.ed.waitSaid(t, "re: hello")
	i, j := strings.Index(got, "dund is restarting into build v2"), strings.Index(got, "re: hello")
	if i < 0 || i > j || !strings.Contains(got, "a turn in session "+other) || !strings.Contains(got, "/upgrade now") {
		t.Errorf("said %q", got)
	}
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn || res.err != nil {
		t.Fatalf("prompt: %+v", res)
	}

	// /upgrade now: the other session's turn is cut and recorded, dund
	// stops; the bridge is told it restarts.
	if err := d1.svc.UpgradeNow(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-d1.svc.UpgradeReady():
	case <-testwait.After(t):
		t.Fatal("dund never restarted")
	}
	d1.stop()
	_ = os.Remove(sock)
	// A redial refused: the bridge saw the link drop.
	testwait.Recv(t, "a refused redial", 0, r.dialFailed)
	ch = r.prompt(sid, "after")
	testwait.Recv(t, "a redial refused while the prompt waits", 0, r.dialFailed)
	pending(t, ch, "dund down")
	if s := said(r.ed); !strings.Contains(s, "restarting into build v2 now") {
		t.Errorf("while down, said %q", s)
	}

	startRealDund(t, dir, sock, "v2", sp)
	if res := waitPromptFor(t, ch, 20*time.Second); res.stop != sdk.StopReasonEndTurn || res.err != nil {
		t.Fatalf("prompt after the restart: %+v", res)
	}
	if s := said(r.ed); !strings.Contains(s, "re: after") {
		t.Errorf("after the restart, said %q", s)
	}
}

// After make install with one idle ACP session and nothing running, the
// upgrade waits for nothing: dund restarts at once, and the bridge's
// session has nothing to say about it.
func TestRealDundIdleUpgradeWaitsForNothing(t *testing.T) {
	t.Setenv("DUN_HOME", shortDir(t))
	base := shortDir(t)
	dir, sock := filepath.Join(base, "dund"), filepath.Join(base, "d.sock")
	d1 := startRealDund(t, dir, sock, "v1", &stubSpawner{})
	r := realRig(t, sock)
	r.newSession()
	if err := d1.svc.RequestUpgrade("/x/dun", "v2"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-d1.svc.UpgradeReady():
	case <-testwait.After(t):
		t.Fatalf("an idle dund's upgrade waits: %+v", d1.svc.UpgradeStatus())
	}
}
