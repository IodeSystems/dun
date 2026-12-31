// Package acp is dun as an Agent Client Protocol agent (docs/acp.md): an
// editor (Zed, JetBrains, Neovim) starts `dun acp` and speaks ACP's JSON-RPC
// on its stdio; the bridge is a client of dund over its unix socket, as the
// TUI is. dund owns the sessions; the bridge translates, and keeps only
// what a translation needs.
package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// Agent answers one editor. Its sessions are dund sessions.
type Agent struct {
	dial    func() (net.Conn, error)
	log     *slog.Logger
	trace   *tracer // DUN_ACP_TRACE=1 (trace.go); nil when off
	version string
	// args are the engine flags a session/new creates with.
	args []string

	ctx     context.Context
	peer    peer
	started chan struct{} // closed once peer is set

	mu          sync.Mutex
	sessions    map[string]*session
	initialized bool
	caps        caps // the editor's, from initialize
	// offer is the editor's offer as initialize gave it (offer.go).
	offer proto.EditorOffer

	// dund's build (upgrade.go): dundBuild as the bridge first met it,
	// newBuild one it moved to since that is not this bridge's ("" none).
	// inflight counts the editor's prompts being answered.
	dundBuild, newBuild string
	inflight            int
	exitOnUpgrade       bool
	exit                chan struct{} // closed: Serve returns (maybeExit)
	exitOnce            sync.Once
}

// Options are Serve's switches.
type Options struct {
	// ExitOnUpgrade: when dund moves to a build that is not this one, exit
	// once no prompt runs, for the editor to start the new build
	// (upgrade.go, docs/acp.md "dund's build").
	ExitOnUpgrade bool
}

// sessionFileExists says whether dun has a session file for id in the
// workspace cwd; a variable so tests need no dun home.
var sessionFileExists = func(cwd, id string) bool {
	_, err := os.Stat(harness.SessionFile(cwd, id))
	return err == nil
}

// notFound is ACP's resource-not-found (-32002) for a session id.
func notFound(id string) error {
	return sdk.NewRequestError(-32002, "Resource not found", map[string]any{"error": "no such session", "sessionId": id})
}

// codeSessionTaken refuses a session/new whose device-made id is taken
// (the gateway's codeSessionTaken, internal/acpgw/deviceid.go; the desk's
// CODE_SESSION_TAKEN): the client loads that session instead.
const codeSessionTaken = -32053

func taken(id string) error {
	return sdk.NewRequestError(codeSessionTaken, proto.ErrSessionTaken, map[string]any{"error": proto.ErrSessionTaken, "sessionId": id})
}

// deviceSessionID is a session/new's _meta.dun.id: the session's id made
// on the device (proto/sessionid.go), "" for none. One not of that shape
// is refused.
func deviceSessionID(m sdk.Meta) (string, error) {
	raw, ok := m["dun"]
	if !ok {
		return "", nil
	}
	var v struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &v)
	if v.ID == "" {
		return "", nil
	}
	if !proto.ValidDeviceSessionID(v.ID) {
		return "", sdk.NewInvalidParams(map[string]any{"error": "_meta.dun.id is not a device-made session id", "sessionId": v.ID})
	}
	return v.ID, nil
}

// ready fails a request that came before initialize (-32600).
func (a *Agent) ready() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.initialized {
		return sdk.NewInvalidRequest(map[string]any{"error": "initialize first"})
	}
	return nil
}

// The ACP methods the bridge implements; the build breaks when the SDK
// changes one.
var (
	_ sdk.Agent       = (*Agent)(nil)
	_ sdk.AgentLoader = (*Agent)(nil)
)

// engineArgs are the flags of an ACP session's engine. No --worktree: the
// editor shows the files on disk, so dun edits them in place (dun's
// default). No suggestions: no ACP client shows them, and each is a side
// call.
var engineArgs = []string{"--no-suggest"}

// Serve runs the agent on the editor's stdio until the editor closes it.
// dial reaches dund (tui.DialDund starts it when nothing listens).
func Serve(in io.Reader, out io.Writer, dial func() (net.Conn, error), log *slog.Logger, version string, o Options) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr := openTrace(os.Stderr)
	in, out = wrapTrace(tr, in, out)
	a := &Agent{trace: tr, dial: dial, log: log, version: version, args: engineArgs, sessions: map[string]*session{},
		ctx: ctx, started: make(chan struct{}), exitOnUpgrade: o.ExitOnUpgrade, exit: make(chan struct{})}
	// The SDK's reader waits for the constructor to return. acp-go-sdk
	// v0.20.0 starts its receive goroutine before it stores the
	// connection's conn, and a request read in that window races that store
	// (registerPrompt; docs/notes/acp-sdk-v0.20.0-registerprompt-race.md).
	// Holding the first Read until NewAgentSideConnection has returned
	// orders the store before every handler (i_1m8advcqs11f5jz1tf71pa,
	// 2026-12-07). Drop the gate once the SDK publishes conn first.
	gate := make(chan struct{})
	conn := sdk.NewAgentSideConnection(a, out, gatedReader{in, gate})
	close(gate)
	conn.SetLogger(log)
	a.peer = conn
	close(a.started)
	select {
	case <-conn.Done():
	case <-a.exit:
	}
	cancel()
	a.closeAll()
	return nil
}

func (a *Agent) closeAll() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, s := range a.sessions {
		s.close()
		delete(a.sessions, id)
	}
}

// dun has no per-editor sign-in. One agent auth method exists because
// editors (JetBrains Air) wait for one and the ACP registry requires one;
// authenticate checks nothing, and sessions do not need it.
const authMethodID = "dun"

var authDescription = "Uses the providers configured in dun. Run the dun TUI and /login to change them."

func (a *Agent) Initialize(ctx context.Context, p sdk.InitializeRequest) (sdk.InitializeResponse, error) {
	a.mu.Lock()
	a.initialized = true
	a.caps = readCaps(p.ClientCapabilities)
	a.offer = clientOffer(p.ClientInfo, p.ClientCapabilities)
	a.mu.Unlock()
	return sdk.InitializeResponse{
		ProtocolVersion: sdk.ProtocolVersionNumber,
		AgentInfo:       &sdk.Implementation{Name: "dun", Version: a.version},
		AgentCapabilities: sdk.AgentCapabilities{
			LoadSession: true,
			// Http only: dun connects stdio and Streamable HTTP servers the
			// editor offers, never sse (internal/harness/editorSupported), so
			// sse stays unadvertised.
			// SystemPrompt: the session's instructions (mode append) become
			// rules at session scope, held by the engine and rendered into
			// every request's system prompt (systemPromptText, open).
			SessionCapabilities: sdk.SessionCapabilities{
				Close:        &sdk.SessionCloseCapabilities{},
				SystemPrompt: &sdk.SessionSystemPromptCapabilities{},
			},
			PromptCapabilities: sdk.PromptCapabilities{EmbeddedContext: true, Image: true},
			McpCapabilities:    sdk.McpCapabilities{Http: true},
			Meta:               agentMeta(), // steer.go, deleteempty.go
		},
		AuthMethods: []sdk.AuthMethod{{Agent: &sdk.AuthMethodAgent{
			Id:          authMethodID,
			Name:        "dun",
			Description: &authDescription,
		}}},
	}, nil
}

func (a *Agent) NewSession(ctx context.Context, p sdk.NewSessionRequest) (sdk.NewSessionResponse, error) {
	a.enter()
	defer a.leave()
	if err := a.ready(); err != nil {
		return sdk.NewSessionResponse{}, err
	}
	extra, err := sandboxArgs(p.Meta) // sandbox.go: _meta.dun.sandbox and .profile
	if err != nil {
		return sdk.NewSessionResponse{}, err
	}
	sysText, err := systemPromptText(p.SystemPrompt)
	if err != nil {
		return sdk.NewSessionResponse{}, err
	}
	want, err := deviceSessionID(p.Meta)
	if err != nil {
		return sdk.NewSessionResponse{}, err
	}
	s, err := a.open(ctx, p.Cwd, "", want, p.McpServers, sysText, loadAfter{}, extra...)
	if err != nil {
		return sdk.NewSessionResponse{}, err
	}
	return sdk.NewSessionResponse{SessionId: sdk.SessionId(s.id), ConfigOptions: s.liveConfig(), Modes: s.modeList()}, nil
}

// LoadSession attaches to a dun session (a dund id, as session/new gave)
// and streams its conversation before it answers.
func (a *Agent) LoadSession(ctx context.Context, p sdk.LoadSessionRequest) (sdk.LoadSessionResponse, error) {
	a.enter()
	defer a.leave()
	if err := a.ready(); err != nil {
		return sdk.LoadSessionResponse{}, err
	}
	if p.SessionId == "" {
		return sdk.LoadSessionResponse{}, sdk.NewInvalidParams(map[string]any{"error": "sessionId is required"})
	}
	sysText, err := systemPromptText(p.SystemPrompt)
	if err != nil {
		return sdk.LoadSessionResponse{}, err
	}
	s, err := a.open(ctx, p.Cwd, string(p.SessionId), "", p.McpServers, sysText, loadAfterOf(p.Meta))
	if err != nil {
		return sdk.LoadSessionResponse{}, err
	}
	s.presence() // the person opened it
	s.mu.Lock()
	meta := loadAfterMeta(s.loadedAfter, s.loadDropped) // loadafter.go
	s.mu.Unlock()
	return sdk.LoadSessionResponse{ConfigOptions: s.liveConfig(), Modes: s.modeList(), Meta: meta}, nil
}

// waitsForEngine: session id's open waits, bounded, for its engine to hold
// its instructions and send its config (holdRules, awaitConfig). A
// sub-agent's session ("<parent>.<n>") does not: its parent's engine
// hosts it and takes no controls (cmd/dun childhost.go), so it would only
// run out the bounds.
func waitsForEngine(id string) bool {
	_, _, child := proto.ParseChildSession(id)
	return !child
}

// readyWait bounds the wait for a session's first snapshot.
const readyWait = time.Minute

// rulesWait bounds the wait for the engine to hold a session's
// instructions (holdRules): past it the session opens anyway, the text
// still on its way.
var rulesWait = 10 * time.Second

// onRulesWait, when set (tests), is called as holdRules starts waiting
// for the engine's answer.
var onRulesWait func()

// holdRules sends the session's instructions to the engine (control
// rules-text) and waits, bounded, for its answer: the text is held at
// session scope before open returns, so the editor's first prompt runs
// with it. An error answer or a timeout is logged, and the session opens.
func (s *session) holdRules(ctx context.Context, text string) {
	ans := make(chan proto.ControlEvent, 1)
	s.mu.Lock()
	s.rulesAns = ans
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.rulesAns = nil
		s.mu.Unlock()
	}()
	if err := s.send("", &proto.ControlCmd{ID: "rules-text", Action: text}); err != nil {
		s.log.Warn("acp: rules-text not sent", "session", s.id, "err", err)
		return
	}
	if onRulesWait != nil {
		onRulesWait()
	}
	select {
	case ev := <-ans:
		if ev.Action == "error" {
			s.log.Warn("acp: the engine did not hold the session's instructions", "session", s.id, "reply", ev.Message)
		}
	case <-time.After(rulesWait):
		s.log.Warn("acp: no answer to rules-text; the session opens without waiting", "session", s.id)
	case <-ctx.Done():
	}
}

// rulesReply takes the engine's answer to rules-text: to holdRules when
// it waits, else to the log. Never a slash command's reply.
func (s *session) rulesReply(ev *proto.ControlEvent) {
	s.mu.Lock()
	ans := s.rulesAns
	s.mu.Unlock()
	if ans != nil {
		select {
		case ans <- *ev:
		default:
		}
		return
	}
	if ev.Action == "error" {
		s.log.Warn("acp: the engine did not hold the session's instructions", "session", s.id, "reply", ev.Message)
	}
}

// systemPromptText is the text of the session's ACP systemPrompt (mode
// append, text content): the session's instructions, held at session scope
// by the engine and rendered into every request. "" when the client sent
// none; an unsupported mode or a non-text block is a protocol error, as the
// SDK requires (the agent must answer an unsupported mode with an error).
func systemPromptText(sp *sdk.SystemPrompt) (string, error) {
	if sp == nil {
		return "", nil
	}
	if sp.Mode != sdk.SystemPromptModeAppend {
		return "", sdk.NewInvalidParams(map[string]any{"error": "systemPrompt mode " + string(sp.Mode) + " is not supported: only append"})
	}
	var parts []string
	for _, b := range sp.Content {
		if b.Text == nil {
			return "", sdk.NewInvalidParams(map[string]any{"error": "systemPrompt content must be text blocks"})
		}
		parts = append(parts, b.Text.Text)
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n")), nil
}

// open creates (resume "") or attaches to a dund session in cwd and follows
// it; it returns once the session's state is in (and, for a load, its
// history streamed). sysText, when non-empty, is the session's ACP
// systemPrompt text, installed as session-scope rules once the session is
// established. extra are engine flags for a new session's create (its
// --sandbox, --profile).
func (a *Agent) open(ctx context.Context, cwd, resume, want string, mcpServers []sdk.McpServer, sysText string, after loadAfter, extra ...string) (*session, error) {
	if !filepath.IsAbs(cwd) {
		return nil, sdk.NewInvalidParams(map[string]any{"error": "cwd must be an absolute path", "cwd": cwd})
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return nil, sdk.NewInvalidParams(map[string]any{"error": "cwd is not a directory", "cwd": cwd})
	}
	<-a.started
	// The bridge's part of the start, timed (phases.go).
	clk := newOpenClock(time.Now())
	clk.Begin("dund (connect, or start it)")
	c, err := a.dial()
	if err != nil {
		return nil, fmt.Errorf("dund: %w", err)
	}
	clk.Begin("dund hello")
	l := newLink(c)
	b, err := l.hello(a.version)
	if err != nil {
		l.close()
		var bad *errDund
		if errors.As(err, &bad) {
			a.log.Warn("acp: dund refused", "err", bad)
			return nil, bad.reqErr()
		}
		var mute *errNoAnswer
		if errors.As(err, &mute) {
			a.log.Warn("acp: dund does not answer", "err", mute)
			return nil, mute.reqErr()
		}
		return nil, fmt.Errorf("dund: %w", err)
	}
	a.sawBuild(b)
	id := resume
	if id == "" {
		clk.Begin("create (the engine names its session)")
		ev, err := l.call("", &proto.Create{Workspace: cwd, Args: append(slices.Clone(a.args), extra...), ID: want})
		if err != nil {
			l.close()
			if want != "" && strings.Contains(err.Error(), proto.ErrSessionTaken) {
				return nil, taken(want)
			}
			return nil, fmt.Errorf("start a dun session in %s: %w", cwd, err)
		}
		id = ev.Session
	}
	// Past the end: dund answers with a snapshot, the session as it is.
	clk.Begin("subscribe")
	sub := &proto.Subscribe{After: math.MaxUint64, RecordAfter: after.Seq, RecordMax: after.Max}
	if _, err := l.call(id, sub); err != nil {
		if resume == "" || !strings.Contains(err.Error(), "no such session") {
			l.close()
			return nil, err
		}
		// A conversation dund does not have (stopped, or from before it):
		// adopt it from the workspace's session file; with none, there is
		// no such session (the engine would start a new one under the id).
		if !sessionFileExists(cwd, id) {
			l.close()
			return nil, notFound(id)
		}
		if _, err := l.call("", &proto.Create{Workspace: cwd, Args: a.args, Resume: id}); err != nil {
			l.close()
			return nil, fmt.Errorf("load dun session %s in %s: %w", id, cwd, err)
		}
		if _, err := l.call(id, sub); err != nil {
			l.close()
			return nil, err
		}
	}
	s := newSession(a.ctx, id, cwd, a.peer, a.log, a.dial, resume != "")
	s.loadAfter = after
	s.modes.guess = guessProfile(cwd, resume, extra) // modes.go
	s.link = l
	s.dundCmds = l.dundCmds // offered with the engine's, at the first snapshot's
	s.trace = a.trace
	s.build, s.sawBuild = a.version, a.sawBuild
	s.upgrade = l.upgrade // said at the first prompt (pending.go)
	s.args = a.args
	// The model option before the engine's (config.go): the saved
	// providers on a new or a loaded session (a pick on one is taken
	// before its list comes), the provisional model on a new one only (a
	// loaded session's model is the engine's to say).
	prov, saved := provisionalConfig()
	s.cfg.saved = saved
	if resume == "" {
		s.cfg.provisional = prov
	}
	a.mu.Lock()
	s.caps = a.caps
	o := sessionOffer(a.offer, cwd, mcpServers)
	s.offer = &o
	if old := a.sessions[id]; old != nil {
		old.close()
	}
	a.sessions[id] = s
	newBuild := a.newBuild
	a.mu.Unlock()
	if newBuild != "" {
		s.tell(a.upgradeNote(newBuild))
	}
	clk.Begin("first snapshot")
	go s.run(l)
	select {
	case <-s.ready:
		// dund's commands, when no engine list came to carry them yet.
		s.mu.Lock()
		alone := s.cmds == nil && len(s.dundCmds) > 0
		s.mu.Unlock()
		if alone {
			s.sendCommands()
		}
		// What the editor offered, for the engine to decide on (offer.go).
		a.log.Info("acp: editor offer", append([]any{"session", id}, offerLog(o)...)...)
		s.sendOffer()
		go s.reporter()
		s.reportClient(true)
		go s.watch()
		// The model list, for the model option: the engine asks each saved
		// provider (control "models", as the web app's picker).
		_ = s.send("", &proto.ControlCmd{ID: "models"})
		// The session's instructions (an ACP systemPrompt) are installed as
		// session-scope rules: the engine holds the text in the session's
		// sidecar (harness.SetRuleText), rendered into every request's system
		// prompt. Never a prefix on the first prompt: the rules ride every
		// request, not the one that opened.
		//
		// The engine's answer is waited for, bounded, before the session
		// is the editor's: its first prompt follows the response at once,
		// and the engine takes the text on a goroutine of its own, so
		// without the wait the first turn could run without it.
		//
		// A sub-agent's session ("<parent>.<n>", hosted by its parent's
		// engine) waits for neither: its engine takes messages, interrupts
		// and answers alone (cmd/dun childhost.go), so it answers rules-text
		// and models with an error, and the wait ran out its bound before
		// the window showed a thing (desk-subagents' first round: a running
		// helper opened empty). Its rules are its parent's and its brief.
		if waitsForEngine(id) {
			if sysText != "" {
				clk.Begin("instructions")
				s.holdRules(ctx, sysText)
				clk.End()
			}
			clk.Begin("config")
			s.awaitConfig(ctx)
			clk.End()
		}
		s.mu.Lock()
		s.openTiming = clk.Timing()
		s.mu.Unlock()
		a.log.Info("acp: session open", "session", id, "timing", s.openTiming.Summary())
		return s, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(readyWait):
		return nil, errors.New("dund sent no snapshot of session " + id)
	}
}

func (a *Agent) session(id sdk.SessionId) (*session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[string(id)]
	if s == nil {
		return nil, notFound(string(id))
	}
	return s, nil
}

// Prompt sends the prompt as a dun message and answers when the turn that
// read it ends (turns.go). Its ctx is not used: the SDK cancels it when a
// newer prompt of the session arrives, and dun queues that one instead.
// session/cancel (Cancel) is what stops a turn.
func (a *Agent) Prompt(_ context.Context, p sdk.PromptRequest) (sdk.PromptResponse, error) {
	a.enter()
	defer a.leave()
	s, err := a.session(p.SessionId)
	if err != nil {
		return sdk.PromptResponse{}, err
	}
	text, imgs := s.promptParts(p.Prompt)
	if text == "" {
		return sdk.PromptResponse{}, sdk.NewInvalidParams(map[string]any{"error": "the prompt has no text"})
	}
	s.presence()   // a slash command goes as a control, which cancels nothing
	s.heldPhases() // the start's phases that came before session/new's response (phases.go)
	s.heldConfig() // and dund's config_reload state (configreload.go)
	s.sendJobs()   // the jobs list, when it changed before the response (jobs.go)
	s.resendPlan()
	s.sayHeld()
	s.sayUpgrade() // dund's pending upgrade, and that this prompt runs (pending.go)
	if a.trace != nil {
		s.mu.Lock()
		running := len(s.prompts) > 0
		s.mu.Unlock()
		if running {
			a.trace.note(string(p.SessionId), "session/prompt turn_running=true action=queued")
		} else {
			a.trace.note(string(p.SessionId), "session/prompt turn_running=false action=started")
		}
	}
	key := promptKeyOf(p.Meta) // the gateway's name for the prompt's lines (loadafter.go)
	pr, err := s.submitWith(text, func(pr *prompt) { pr.key = key }, imgs...)
	if err != nil {
		return sdk.PromptResponse{}, err
	}
	return s.wait(a.ctx, pr)
}

func (a *Agent) Cancel(ctx context.Context, p sdk.CancelNotification) error {
	s, err := a.session(p.SessionId)
	if err != nil {
		return err
	}
	if a.trace != nil {
		s.mu.Lock()
		running := len(s.prompts) > 0
		s.mu.Unlock()
		if running {
			a.trace.note(string(p.SessionId), "session/cancel turn_running=true action=cancelled-running")
		} else {
			a.trace.note(string(p.SessionId), "session/cancel turn_running=false action=nothing")
		}
	}
	s.presence()
	if stopTurnAsked(p.Meta) {
		s.stopTurn()
		return nil
	}
	s.stop()
	return nil
}

// CloseSession cancels the session's work as session/cancel does (its
// prompts end "cancelled"), then ends the bridge's link; dund keeps the
// session.
func (a *Agent) CloseSession(ctx context.Context, p sdk.CloseSessionRequest) (sdk.CloseSessionResponse, error) {
	a.mu.Lock()
	s := a.sessions[string(p.SessionId)]
	delete(a.sessions, string(p.SessionId))
	a.mu.Unlock()
	if s != nil {
		s.stop()
		s.finish(outcome{stop: sdk.StopReasonCancelled}, func(*prompt) bool { return true })
		s.close()
	}
	return sdk.CloseSessionResponse{}, nil
}

// Authenticate accepts the one method, "dun", with no check: model access
// is dun's and dund's own configuration.
func (a *Agent) Authenticate(ctx context.Context, p sdk.AuthenticateRequest) (sdk.AuthenticateResponse, error) {
	if p.MethodId != authMethodID {
		return sdk.AuthenticateResponse{}, sdk.NewInvalidParams(map[string]any{"error": "unknown auth method", "methodId": string(p.MethodId)})
	}
	return sdk.AuthenticateResponse{}, nil
}

// Not offered (docs/acp.md, "Not supported").

func (a *Agent) Logout(ctx context.Context, p sdk.LogoutRequest) (sdk.LogoutResponse, error) {
	return sdk.LogoutResponse{}, sdk.NewMethodNotFound(sdk.AgentMethodLogout)
}

func (a *Agent) DeleteSession(ctx context.Context, p sdk.DeleteSessionRequest) (sdk.DeleteSessionResponse, error) {
	return sdk.DeleteSessionResponse{}, sdk.NewMethodNotFound(sdk.AgentMethodSessionDelete)
}

func (a *Agent) ListSessions(ctx context.Context, p sdk.ListSessionsRequest) (sdk.ListSessionsResponse, error) {
	return sdk.ListSessionsResponse{}, sdk.NewMethodNotFound(sdk.AgentMethodSessionList)
}

func (a *Agent) ResumeSession(ctx context.Context, p sdk.ResumeSessionRequest) (sdk.ResumeSessionResponse, error) {
	return sdk.ResumeSessionResponse{}, sdk.NewMethodNotFound(sdk.AgentMethodSessionResume)
}

// SetSessionConfigOption sets the model or the thinking level (config.go)
// and answers with every option as the engine then reports it.
func (a *Agent) SetSessionConfigOption(ctx context.Context, p sdk.SetSessionConfigOptionRequest) (sdk.SetSessionConfigOptionResponse, error) {
	if p.ValueId == nil {
		return sdk.SetSessionConfigOptionResponse{}, sdk.NewInvalidParams(map[string]any{"error": "dun's options are selects: value is a value id"})
	}
	s, err := a.session(p.ValueId.SessionId)
	if err != nil {
		return sdk.SetSessionConfigOptionResponse{}, err
	}
	s.presence()
	opts, err := s.setConfig(ctx, string(p.ValueId.ConfigId), string(p.ValueId.Value), withoutZDR(p.ValueId.Meta))
	if err != nil {
		return sdk.SetSessionConfigOptionResponse{}, err
	}
	return sdk.SetSessionConfigOptionResponse{ConfigOptions: opts}, nil
}

func (a *Agent) SetSessionMode(ctx context.Context, p sdk.SetSessionModeRequest) (sdk.SetSessionModeResponse, error) {
	a.enter()
	defer a.leave()
	s, err := a.session(p.SessionId)
	if err != nil {
		return sdk.SetSessionModeResponse{}, err
	}
	return sdk.SetSessionModeResponse{}, s.setMode(ctx, string(p.ModeId)) // modes.go
}

func (a *Agent) UnstableAuthStatus(ctx context.Context, p sdk.UnstableAuthStatusRequest) (sdk.UnstableAuthStatusResponse, error) {
	return sdk.UnstableAuthStatusResponse{}, sdk.NewMethodNotFound(sdk.AgentMethodAuthStatus)
}

// gatedReader is r, its reads held until gate closes (Serve).
type gatedReader struct {
	r    io.Reader
	gate <-chan struct{}
}

func (g gatedReader) Read(p []byte) (int, error) {
	<-g.gate
	return g.r.Read(p)
}
