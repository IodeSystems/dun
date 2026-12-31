package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// fakeDund answers create and subscribe as dund does, hands every other
// command to the test, and sends the events the test emits to every
// subscriber.
type fakeDund struct {
	t       *testing.T
	mu      sync.Mutex
	subs    []net.Conn
	seq     uint64
	cmds    chan proto.Command
	creates chan proto.Create
	items   []proto.HistoryItem // the snapshot's history
	// openCalls: a subscribe with record_after gets a snapshot that says
	// it back, with these as its open calls (dund's HistoryAfter).
	openCalls []string
	state     []any         // the snapshot's state events
	missing   bool          // subscribe answers "no such session" until a create
	models    *proto.Models // control "models" answers with it (none: an empty list)
	epoch     string        // the log's epoch, on every event (restart sets a new one)
	// subscribes gets each subscribe the bridge sends, when set.
	subscribes chan proto.Subscribe
	// editor gets the bridge's control "editor" commands (offer.go): not
	// in cmds, so the tests that do not look for them do not see them.
	editor chan proto.ControlCmd
	// presence counts the bridge's control "presence" commands
	// (session.presence), apart from cmds as editor's.
	presence chan struct{}
	// clients gets the bridge's client_state commands (watch.go), apart
	// from cmds as editor's.
	clients chan proto.ClientState
	// build is the build hello names ("test", the rig bridge's, when
	// unset); protoV the v of its reply frame (proto.Version when 0);
	// preHello: hello is answered as a dund from before it (an error).
	// hellos gets each hello, when set.
	build    string
	protoV   int
	preHello bool
	hellos   chan proto.Hello
	// rulesHold, when set, holds the answer to rules-text until it is
	// closed.
	rulesHold chan struct{}
	// modelsHold, when set, holds the answer to "models" until it is
	// closed (a cold engine answers late).
	modelsHold chan struct{}
	// dundCmds are dund's own commands, in its hello reply (none: a dund
	// older than them).
	dundCmds []proto.CommandSpec
	// upgrade is the pending upgrade the hello reply names; down: dial
	// fails (dund between its stop and its restart).
	upgrade *proto.UpgradeStatus
	down    bool
	// refused gets each dial refused while down.
	refused chan struct{}
	// createErr, when set, is dund's refusal of every create.
	createErr string
}

// reply answers a command the bridge sent (from next) with payload, on
// every link, as dund answers on the link that asked.
func (f *fakeDund) reply(cmd proto.Command, p any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ev := proto.NewEvent(p)
	ev.Re, ev.Session = cmd.CID, "s1"
	for _, c := range f.subs {
		f.write(c, ev)
	}
}

// hello answers a hello as dund does (internal/dund/server.go).
func (f *fakeDund) hello(c net.Conn, cmd proto.Command, h *proto.Hello) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hellos != nil {
		f.hellos <- *h
	}
	if f.preHello {
		nack := proto.NewEvent(&proto.Ack{Error: "hello needs a session"})
		nack.Re = cmd.CID
		f.write(c, nack)
		return
	}
	b := f.build
	if b == "" {
		b = "test"
	}
	ev := proto.NewEvent(&proto.HelloReply{Version: b, Coordinated: true, Commands: f.dundCmds, Upgrade: f.upgrade})
	ev.Re = cmd.CID
	if f.protoV != 0 {
		ev.V = f.protoV
	}
	f.write(c, ev)
}

// set changes the fake's fields under its lock.
func (f *fakeDund) set(fn func(f *fakeDund)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

// broadcast sends a frame with no session to every subscriber, as dund's
// upgrade status.
func (f *fakeDund) broadcast(p any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ev := proto.NewEvent(p)
	for _, c := range f.subs {
		f.write(c, ev)
	}
}

// The tests that do not set the config's events wait for them briefly.
func init() {
	configWait, settleWait, presencePing = 50*time.Millisecond, 150*time.Millisecond, 300*time.Millisecond
	// Not the dun config of the machine the tests run on.
	provisionalConfig = func() (*proto.Settings, []proto.ModelProvider) { return nil, nil }
	// What the bridge observed is told to the rig of the session's
	// workspace; a timer from an earlier test finds no rig.
	observed = func(s *session, what string) {
		o, ok := observers.Load(s.cwd)
		if !ok {
			return
		}
		ch := o.(*rigObserved).settled
		switch what {
		case "permission":
			ch = o.(*rigObserved).permission
		case "models-wait":
			ch = o.(*rigObserved).modelsWait
		}
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	presenceNow = func() time.Time { return time.Now().Add(time.Duration(presenceSkew.Load())) }
}

// observers is each rig's rigObserved, by its workspace.
var observers sync.Map

// rigObserved gets the bridge's observed steps (session.go), one channel
// each.
type rigObserved struct{ settled, permission, modelsWait chan struct{} }

// presenceSkew moves presence's clock on (passPresencePing).
var presenceSkew atomic.Int64

// passPresencePing moves presence's clock on by presencePing: the next
// presence is due.
func passPresencePing() { presenceSkew.Add(int64(presencePing)) }

func newFakeDund(t *testing.T) *fakeDund {
	return &fakeDund{t: t, cmds: make(chan proto.Command, 64), creates: make(chan proto.Create, 8), editor: make(chan proto.ControlCmd, 64), presence: make(chan struct{}, 64), clients: make(chan proto.ClientState, 64), refused: make(chan struct{}, 64)}
}

func (f *fakeDund) dial() (net.Conn, error) {
	f.mu.Lock()
	down := f.down
	f.mu.Unlock()
	if down {
		select {
		case f.refused <- struct{}{}:
		default:
		}
		return nil, errors.New("connection refused")
	}
	c, s := net.Pipe()
	go f.serve(s)
	return c, nil
}

func (f *fakeDund) write(c net.Conn, ev proto.Event) {
	b, err := json.Marshal(ev)
	if err != nil {
		f.t.Errorf("marshal %s: %v", ev.Type, err)
		return
	}
	_, _ = c.Write(append(b, '\n'))
}

func (f *fakeDund) serve(c net.Conn) {
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		var cmd proto.Command
		if err := json.Unmarshal(sc.Bytes(), &cmd); err != nil {
			f.t.Errorf("command: %v", err)
			continue
		}
		ack := proto.NewEvent(&proto.Ack{})
		ack.Re, ack.Session = cmd.CID, "s1"
		switch p := cmd.Payload.(type) {
		case *proto.Hello:
			f.hello(c, cmd, p)
		case *proto.Create:
			f.creates <- *p
			f.mu.Lock()
			if f.createErr != "" { // dund's refusal (a taken id)
				nack := proto.NewEvent(&proto.Ack{Error: f.createErr})
				nack.Re = cmd.CID
				f.write(c, nack)
				f.mu.Unlock()
				continue
			}
			f.missing = false
			f.write(c, ack)
			f.mu.Unlock()
		case *proto.Subscribe:
			f.mu.Lock()
			if f.missing {
				nack := proto.NewEvent(&proto.Ack{Error: "no such session"})
				nack.Re = cmd.CID
				f.write(c, nack)
				f.mu.Unlock()
				continue
			}
			if f.subscribes != nil {
				f.subscribes <- *p
			}
			f.write(c, ack)
			sn := &proto.Snapshot{After: f.seq, Items: f.items}
			if p.RecordAfter > 0 {
				sn.RecordAfter, sn.OpenCalls = p.RecordAfter, f.openCalls
			}
			for _, st := range f.state {
				sn.State = append(sn.State, proto.NewEvent(st))
			}
			ev := proto.NewEvent(sn)
			ev.Session, ev.Epoch = "s1", f.epoch
			f.write(c, ev)
			f.subs = append(f.subs, c)
			f.mu.Unlock()
		case *proto.ClientState:
			select {
			case f.clients <- *p:
			default:
			}
		case *proto.ControlCmd:
			if p.ID == "editor" {
				select {
				case f.editor <- *p:
				default:
				}
				continue
			}
			if p.ID == "presence" {
				select {
				case f.presence <- struct{}{}:
				default:
				}
				continue
			}
			if p.ID == "rules-text" {
				// The engine holds the text and answers; held, the answer
				// waits for the test to release it.
				f.cmds <- cmd
				hold := f.rulesHold
				go func() {
					if hold != nil {
						<-hold
					}
					f.emit(&proto.ControlEvent{ID: "rules-text", Message: "rules: session instructions held"})
				}()
				continue
			}
			if p.ID != "models" {
				f.cmds <- cmd
				continue
			}
			m := f.models
			if m == nil {
				m = &proto.Models{}
			}
			f.mu.Lock()
			hold := f.modelsHold
			f.mu.Unlock()
			go func() {
				if hold != nil {
					<-hold
				}
				f.emit(m)
			}()
		default:
			f.cmds <- cmd
		}
	}
}

// emit sends events to the subscribers, numbered.
func (f *fakeDund) emit(payloads ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range payloads {
		f.seq++
		ev := proto.NewEvent(p)
		ev.Session, ev.Seq, ev.Epoch = "s1", f.seq, f.epoch
		for _, c := range f.subs {
			f.write(c, ev)
		}
	}
}

// emitEvents is emit of whole events: their record seqs stay.
func (f *fakeDund) emitEvents(evs ...proto.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, ev := range evs {
		f.seq++
		ev.Session, ev.Seq, ev.Epoch = "s1", f.seq, f.epoch
		for _, c := range f.subs {
			f.write(c, ev)
		}
	}
}

// emitUnnumbered sends an event to the subscribers with no seq: the
// bridge's place in the log (the next subscribe's after) stays.
func (f *fakeDund) emitUnnumbered(p any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ev := proto.NewEvent(p)
	ev.Session, ev.Epoch = "s1", f.epoch
	for _, c := range f.subs {
		f.write(c, ev)
	}
}

// restart is dund restarting: every link drops, and the next subscribe
// gets a snapshot of a new log (epoch, seqs from 1) with this history and
// state.
func (f *fakeDund) restart(epoch string, items []proto.HistoryItem, state ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.epoch, f.seq, f.items, f.state = epoch, 0, items, state
	for _, c := range f.subs {
		_ = c.Close()
	}
	f.subs = nil
}

// next is the next command the bridge sent, of any type but detach.
func (f *fakeDund) next() proto.Command {
	f.t.Helper()
	for {
		select {
		case c := <-f.cmds:
			if c.Type == "detach" {
				continue
			}
			return c
		case <-testwait.After(f.t):
			f.t.Fatal("no command from the bridge")
		}
	}
}

// fakeEditor is the ACP client: it keeps the session updates and answers
// permission requests with perm.
type fakeEditor struct {
	mu      sync.Mutex
	updates []sdk.SessionUpdate
	ext     []string // extension notifications: "method params"
	perm    func(sdk.RequestPermissionRequest) sdk.RequestPermissionResponse
	asked   chan sdk.RequestPermissionRequest
	// elicit answers elicitation/create; with none, a request blocks until
	// withdrawn when elicited is set, and is method-not-found when not.
	elicit    func(sdk.CreateElicitationRequest) sdk.CreateElicitationResponse
	elicited  chan sdk.CreateElicitationRequest
	withdrawn chan struct{} // closed when a blocked request is withdrawn
	// readFile and writeFile answer fs/*; nil: method not found.
	readFile  func(sdk.ReadTextFileRequest) (sdk.ReadTextFileResponse, error)
	writeFile func(sdk.WriteTextFileRequest) error
}

// HandleExtensionMethod keeps the agent's extension notifications
// (_dun/steering) when the editor is the rig's client.
func (e *fakeEditor) HandleExtensionMethod(ctx context.Context, method string, params json.RawMessage) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ext = append(e.ext, method+" "+string(params))
	return nil, nil
}

// NotifyExtension is the same when the editor stands in for the peer.
func (e *fakeEditor) NotifyExtension(ctx context.Context, method string, params any) error {
	b, _ := json.Marshal(params)
	_, err := e.HandleExtensionMethod(ctx, method, b)
	return err
}

// takeExt returns the extension notifications so far and forgets them.
func (e *fakeEditor) takeExt() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.ext
	e.ext = nil
	return x
}

func (e *fakeEditor) SessionUpdate(ctx context.Context, n sdk.SessionNotification) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.updates = append(e.updates, n.Update)
	return nil
}

func (e *fakeEditor) RequestPermission(ctx context.Context, r sdk.RequestPermissionRequest) (sdk.RequestPermissionResponse, error) {
	if e.asked != nil {
		e.asked <- r
	}
	if e.perm == nil {
		<-ctx.Done()
		return sdk.RequestPermissionResponse{}, ctx.Err()
	}
	return e.perm(r), nil
}

// waitSaid waits until the agent's text so far holds sub, and returns it.
func (e *fakeEditor) waitSaid(t *testing.T, sub string) string {
	t.Helper()
	var said string
	if !testwait.Eventually(t, func() bool {
		for _, u := range e.take() {
			if u.AgentMessageChunk != nil && u.AgentMessageChunk.Content.Text != nil {
				said += u.AgentMessageChunk.Content.Text.Text
			}
		}
		return strings.Contains(said, sub)
	}) {
		t.Fatalf("the agent did not say %q: %q", sub, said)
	}
	return said
}

// dropFirst removes the first update for which match holds, if any, and
// says whether there was one; the others stay.
func (e *fakeEditor) dropFirst(match func(sdk.SessionUpdate) bool) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, u := range e.updates {
		if match(u) {
			e.updates = append(e.updates[:i:i], e.updates[i+1:]...)
			return true
		}
	}
	return false
}

// take returns the updates so far and forgets them.
func (e *fakeEditor) take() []sdk.SessionUpdate {
	e.mu.Lock()
	defer e.mu.Unlock()
	u := e.updates
	e.updates = nil
	return u
}

func (e *fakeEditor) CompleteElicitation(context.Context, sdk.CompleteElicitationNotification) error {
	return nil
}
func (e *fakeEditor) CreateElicitation(ctx context.Context, r sdk.CreateElicitationRequest) (sdk.CreateElicitationResponse, error) {
	if e.elicited != nil {
		e.elicited <- r
	}
	switch {
	case e.elicit != nil:
		return e.elicit(r), nil
	case e.elicited != nil:
		<-ctx.Done()
		if e.withdrawn != nil {
			close(e.withdrawn)
		}
		return sdk.CreateElicitationResponse{}, ctx.Err()
	}
	return sdk.CreateElicitationResponse{}, sdk.NewMethodNotFound("elicitation/create")
}
func (e *fakeEditor) ReadTextFile(_ context.Context, r sdk.ReadTextFileRequest) (sdk.ReadTextFileResponse, error) {
	if e.readFile != nil {
		return e.readFile(r)
	}
	return sdk.ReadTextFileResponse{}, sdk.NewMethodNotFound("fs/read_text_file")
}
func (e *fakeEditor) WriteTextFile(_ context.Context, r sdk.WriteTextFileRequest) (sdk.WriteTextFileResponse, error) {
	if e.writeFile != nil {
		return sdk.WriteTextFileResponse{}, e.writeFile(r)
	}
	return sdk.WriteTextFileResponse{}, sdk.NewMethodNotFound("fs/write_text_file")
}
func (e *fakeEditor) CreateTerminal(context.Context, sdk.CreateTerminalRequest) (sdk.CreateTerminalResponse, error) {
	return sdk.CreateTerminalResponse{}, sdk.NewMethodNotFound("terminal/create")
}
func (e *fakeEditor) KillTerminal(context.Context, sdk.KillTerminalRequest) (sdk.KillTerminalResponse, error) {
	return sdk.KillTerminalResponse{}, sdk.NewMethodNotFound("terminal/kill")
}
func (e *fakeEditor) TerminalOutput(context.Context, sdk.TerminalOutputRequest) (sdk.TerminalOutputResponse, error) {
	return sdk.TerminalOutputResponse{}, sdk.NewMethodNotFound("terminal/output")
}
func (e *fakeEditor) ReleaseTerminal(context.Context, sdk.ReleaseTerminalRequest) (sdk.ReleaseTerminalResponse, error) {
	return sdk.ReleaseTerminalResponse{}, sdk.NewMethodNotFound("terminal/release")
}
func (e *fakeEditor) WaitForTerminalExit(context.Context, sdk.WaitForTerminalExitRequest) (sdk.WaitForTerminalExitResponse, error) {
	return sdk.WaitForTerminalExitResponse{}, sdk.NewMethodNotFound("terminal/wait_for_exit")
}

// rig is a bridge between a fake editor and a fake dund, initialized.
type rig struct {
	t   *testing.T
	d   *fakeDund
	ed  *fakeEditor
	cc  *sdk.ClientSideConnection
	cwd string
	// opts are Serve's (newRigOpts); served is closed when Serve returns.
	opts   Options
	served chan struct{}
	// obs gets the steps the bridge observed in the rig's sessions.
	obs *rigObserved
	// dialFailed gets each failed dial of realRig's bridge.
	dialFailed chan struct{}
}

func newRig(t *testing.T) *rig {
	t.Helper()
	return newRigCaps(t, sdk.ClientCapabilities{})
}

// newRigCaps is a rig whose editor advertises caps at initialize.
// If a -race flake ever names acp-go-sdk's registerPrompt vs
// NewAgentSideConnection, it is the SDK publishing conn after its receive
// goroutines start — docs/notes/acp-sdk-v0.20.0-registerprompt-race.md has the
// verdict and the upstream report; the rig's immediate Initialize below only
// makes the window likely, it does not cause it. Serve's gatedReader closes
// that window (2026-12-07): a flake that names it now means the gate broke.
func newRigCaps(t *testing.T, caps sdk.ClientCapabilities) *rig {
	t.Helper()
	return newRigOpts(t, caps, Options{})
}

// newRigOpts is a rig whose bridge is served with opts.
func newRigOpts(t *testing.T, caps sdk.ClientCapabilities, opts Options) *rig {
	t.Helper()
	r := &rig{t: t, d: newFakeDund(t), ed: &fakeEditor{}, cwd: t.TempDir(), opts: opts,
		obs: &rigObserved{settled: make(chan struct{}, 64), permission: make(chan struct{}, 64), modelsWait: make(chan struct{}, 64)}}
	observers.Store(r.cwd, r.obs)
	t.Cleanup(func() { observers.Delete(r.cwd) })
	agentIn, editorOut := io.Pipe()
	editorIn, agentOut := io.Pipe()
	done := make(chan struct{})
	r.served = done
	go func() {
		defer close(done)
		_ = Serve(agentIn, agentOut, r.d.dial, slog.New(slog.NewTextHandler(io.Discard, nil)), "test", r.opts)
	}()
	r.cc = sdk.NewClientSideConnection(r.ed, editorOut, editorIn)
	r.cc.SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() {
		editorOut.Close()
		agentOut.Close()
		<-done
	})
	if _, err := r.cc.Initialize(context.Background(), sdk.InitializeRequest{ProtocolVersion: sdk.ProtocolVersionNumber, ClientCapabilities: caps}); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) newSession() sdk.SessionId {
	r.t.Helper()
	res, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		r.t.Fatal(err)
	}
	return res.SessionId
}

// prompt sends a prompt in the background; its answer comes on the channel.
func (r *rig) prompt(sid sdk.SessionId, text string) chan promptResult {
	ch := make(chan promptResult, 1)
	go func() {
		res, err := r.cc.Prompt(context.Background(), sdk.PromptRequest{SessionId: sid, Prompt: []sdk.ContentBlock{sdk.TextBlock(text)}})
		ch <- promptResult{res.StopReason, err}
	}()
	return ch
}

// waitSettled waits for the next settle check of the rig's sessions.
func (r *rig) waitSettled() {
	r.t.Helper()
	testwait.Recv(r.t, "a settle check", 0, r.obs.settled)
}

// waitPermissionRead waits until the bridge has read the editor's reply
// to a permission request.
func (r *rig) waitPermissionRead() {
	r.t.Helper()
	testwait.Recv(r.t, "the permission reply read", 0, r.obs.permission)
}

// barrier emits a plan and waits for the editor to get it, dropping its
// update and keeping the others: the bridge handles dund's events in order
// and the editor gets its updates in order, so every event emitted before
// it has been handled and its updates are with the editor.
func (r *rig) barrier() {
	r.t.Helper()
	r.d.emitUnnumbered(&proto.Plan{Rows: []proto.PlanNode{{ID: "barrier", Title: "barrier", Status: "todo"}}})
	testwait.Until(r.t, "the barrier plan", 0, func() bool {
		return r.ed.dropFirst(func(u sdk.SessionUpdate) bool { return u.Plan != nil || u.PlanUpdate != nil })
	})
}

type promptResult struct {
	stop sdk.StopReason
	err  error
}

func waitPrompt(t *testing.T, ch chan promptResult) promptResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-testwait.After(t):
		t.Fatal("the prompt was not answered")
	}
	return promptResult{}
}

// pending fails when the prompt is answered within a short wait.
func pending(t *testing.T, ch chan promptResult, what string) {
	t.Helper()
	select {
	case r := <-ch:
		t.Fatalf("%s: answered early: %+v", what, r)
	case <-time.After(100 * time.Millisecond): // testlint:timer a window: nothing happens within it
	}
}
