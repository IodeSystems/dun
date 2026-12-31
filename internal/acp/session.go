package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// peer is what a session says to the editor: the ACP connection's agent
// side.
type peer interface {
	SessionUpdate(ctx context.Context, n sdk.SessionNotification) error
	RequestPermission(ctx context.Context, r sdk.RequestPermissionRequest) (sdk.RequestPermissionResponse, error)
	CreateElicitation(ctx context.Context, r sdk.CreateElicitationRequest) (sdk.CreateElicitationResponse, error)
	ReadTextFile(ctx context.Context, r sdk.ReadTextFileRequest) (sdk.ReadTextFileResponse, error)
	WriteTextFile(ctx context.Context, r sdk.WriteTextFileRequest) (sdk.WriteTextFileResponse, error)
	NotifyExtension(ctx context.Context, method string, params any) error // _dun/steering (steer.go)
}

// session is one ACP session: a dund session the bridge follows over its
// own link. dund owns the session's state; this keeps only what the
// translation needs: the prompts waiting for their turn to end, the
// question open, and the tool calls' working directory.
type session struct {
	id   string
	cwd  string
	imgN int             // images numbered so far (images.go); under mu
	ctx  context.Context // ends with the ACP connection
	peer peer
	caps caps // what the editor can take (caps.go)
	// offer is what the editor offered (offer.go); set before run, under mu.
	offer *proto.EditorOffer
	log   *slog.Logger
	dial  func() (net.Conn, error)
	// startFailSaid: a noteStartFailed with a reason went, and no start
	// since (startFailedNote).
	startFailSaid atomic.Bool

	mu       sync.Mutex
	link     *link
	prompts  []*prompt
	cancel   bool            // a session/cancel waits for the turn's end
	streamed bool            // the reply's text came as tokens
	turnN    uint64          // turns started, for the turn's messageId (agentText)
	msgBase  string          // this bridge's messageId prefix for the session (agentText)
	commands map[string]bool // dun's command names, for slash prompts
	cmdsIn   chan struct{}   // closed on the engine's first command list (awaitCommands)
	cmdsOnce sync.Once
	cmds     *proto.Commands     // dun's command list, as last sent
	skills   []proto.Skill       // the skills that are on, from the catalog (skills.go)
	dundCmds []proto.CommandSpec // dund's own commands, from its hello (dundcmd.go)
	late     []time.Time         // commands slashWait answered, owed their reply until then (turns.go)
	ask      *proto.Ask          // a question asked as text: the next prompt answers it
	// suspended: the engine stopped with a question open (done suspended):
	// the prompt it holds is not over, the next engine asks again.
	suspended bool
	lastAsk   string // the ask id handled last (ask and turn_state both carry it)
	// answered is the ask id the bridge last sent an answer to. A question
	// a restart suspended and the new engine asks again with that id is
	// answered already: dund holds the answer for the new engine, which
	// takes it (onAsk raises nothing).
	answeredAsk string
	// askSeq counts the questions asked since the person's last prompt:
	// the form says "question 2" (elicit.go askMeta).
	askSeq  int
	askCall string // that ask's call id: its result in the history closes it
	// calls are the calls the editor was told started and not ended
	// (orphans.go).
	calls    map[string]bool
	perm     string     // the ask id a permission request is open for
	open     *proto.Ask // the question the engine waits on now (askagain.go)
	permOf   *proto.Ask // the ask it was raised from: a re-raise (askagain.go) is another
	permStop context.CancelFunc
	seq      uint64 // the last event seen, to resubscribe after
	epoch    string
	snapped  bool // the first snapshot is in
	// openTiming is the bridge's part of session/new, by phase; phasesHeld
	// the engine's phases that came before the response (phases.go).
	openTiming *proto.Timing
	phasesHeld *phasesMeta
	// configHeld is dund's config_reload state that came before the
	// response (configreload.go).
	configHeld *configMeta
	// phasesMu orders the phases' sends: a held one taken for the first
	// prompt is never sent after a newer one went live (phases.go).
	phasesMu sync.Mutex
	replay   bool // session/load: stream the first snapshot's history
	// loadAfter: the session/load asked for the record's entries after a
	// seq; loadedAfter is that seq once the first snapshot gave only them,
	// and loadDropped its dropped entries (loadafter.go).
	loadAfter   loadAfter
	loadedAfter uint64
	loadDropped []proto.DroppedEntry
	// cm orders the record seqs after their entries' updates; handle's
	// only (loadafter.go).
	// rulesAns gets the engine's answer to rules-text while open waits
	// for it (holdRules, server.go).
	rulesAns chan proto.ControlEvent
	// toolEnds get the engine's answers to _dun/tool/end, by call id
	// (toolend.go).
	toolEnds map[string]chan proto.ControlEvent
	// jobKills get the engine's answers to _dun/job/kill, by its jobs
	// action ("kill N"; jobctl.go).
	jobKills map[string]chan proto.ControlEvent
	// stopAlls get the engine's answers to _dun/session/stop_all, by its
	// action ("" the session's, "agent N"; stopall.go).
	stopAlls map[string]chan proto.ControlEvent
	// discusses get the engine's answers to _dun/discuss, by its action
	// (discuss.go).
	discusses map[string]chan proto.ControlEvent
	// naming gets the engine's answer to _dun/session/name (name.go): one
	// at a time.
	naming chan proto.ControlEvent
	ready  chan struct{}
	closed bool

	// The config options (config.go): what they are made from, the list
	// the editor has (cfgSent, once cfgLive), the set_config_options under
	// way and their commands' ids, and a channel closed at each change.
	cfg     config
	cfgSent string
	cfgLive bool
	setting int
	cfgAcks map[string]chan string
	cfgWake chan struct{}

	usage usageState // usage.go
	modes modesState // the session modes (modes.go)

	plan []sdk.PlanEntry // the last plan sent: resent at each prompt's start and end
	// lastPlan is the last plan event.
	lastPlan *proto.Plan
	// jobsOwn and jobsChildren are the last jobs and agent_jobs events'
	// lists; jobsSent the _meta.dun the editor last got (jobs.go), under
	// jobsMu's order of sends.
	jobsOwn, jobsChildren []proto.JobInfo
	jobsSent              string
	jobsMu                sync.Mutex
	// waitingSaid is the waiting note (waitingNote) last said at a turn's
	// end, so the same question is not repeated at every one (sayWaiting).
	waitingSaid string

	// untilSent counts the /until lines the bridge sent whose replies are
	// not shown; untilHeld: a turn ended while its run goes on, and its
	// prompts wait for the run's end (until.go).
	untilSent int
	untilHeld bool

	// gap: a snapshot stood in for events the link missed (dund restarted,
	// or dropped the link), and the prompts in a turn may have lost their
	// turn's done. The engine's idle state ends them (gapIdle).
	gap bool

	// trace is the bridge's trace (trace.go); nil when off. pn numbers the
	// prompts for it; engineIdle: dun's last turn_state was idle (watch.go).
	trace      *tracer
	pn         int
	engineIdle bool
	// stateN counts the turn_states, turns and questions: settle acts
	// only when none came after the idle state it checks (turns.go).
	stateN uint64
	// presenceAt: the last control "presence" sent (presence).
	presenceAt time.Time
	// told is the last client_state sent to dund; reportCh asks the
	// reporter to send the current one (watch.go).
	told     string
	reportCh chan struct{}

	// build is the bridge's build, said in each reconnect's hello;
	// sawBuild gets dund's (Agent.sawBuild; nil in tests that build a
	// session alone). held are notes for the next prompt (tell); bad is a
	// dund a reconnect found the bridge cannot use, which every prompt
	// is then refused with (upgrade.go).
	build    string
	sawBuild func(string)
	held     []string
	bad      *errDund
	relink   chan *link // retryBad's link, for run
	retryMu  sync.Mutex // one retryBad at a time

	// args are the engine flags the session was created with: a restarted
	// dund that dropped it is asked to start it again with them
	// (resubscribe).
	args []string
	// upgrade is dund's pending upgrade as it last said it (nil: none);
	// upgradeSaid the notice last said in a prompt (pending.go).
	upgrade     *proto.UpgradeStatus
	upgradeSaid string
	// linkUp is closed while the session has a link, and replaced when the
	// link is lost; lost: the reconnect gave up (awaitLink).
	linkUp chan struct{}
	lost   bool
}

func newSession(ctx context.Context, id, cwd string, p peer, log *slog.Logger, dial func() (net.Conn, error), replay bool) *session {
	return &session{id: id, cwd: cwd, ctx: ctx, peer: p, log: log, dial: dial,
		replay: replay, ready: make(chan struct{}), commands: map[string]bool{}, cmdsIn: make(chan struct{}), reportCh: make(chan struct{}, 1),
		cfgAcks: map[string]chan string{}, cfgWake: make(chan struct{}), relink: make(chan *link), linkUp: closedChan()}
}

func closedChan() chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}

// update sends one session/update; a failed write is logged, as the
// connection's end is noticed elsewhere.
func (s *session) update(u sdk.SessionUpdate) {
	if err := s.peer.SessionUpdate(s.ctx, sdk.SessionNotification{SessionId: sdk.SessionId(s.id), Update: u}); err != nil {
		s.log.Debug("acp: session/update", "session", s.id, "err", err)
	}
}

// sendPlan sends dun's plan to the editor and keeps its entries.
func (s *session) sendPlan(p *proto.Plan) {
	s.mu.Lock()
	s.lastPlan = p
	e := planEntries(p)
	s.plan = e
	s.mu.Unlock()
	s.update(planUpdate(s.caps, s.id, e))
}

// resendPlan sends the last plan again, when there is one: an editor that
// clears its plan per turn (JetBrains Air) shows it again. The editor
// replaces its plan at each update, so a resend changes nothing else.
func (s *session) resendPlan() {
	s.mu.Lock()
	e := s.plan
	s.mu.Unlock()
	if len(e) > 0 {
		s.update(planUpdate(s.caps, s.id, e))
	}
}

func (s *session) text(t string) { s.update(s.agentText(t, false)) }

// agentText is t as an agent_message_chunk of the turn's message: each
// turn's text is a message of its own (messageId, "a change in messageId
// indicates a new message has started"), so two turns with no prompt
// between them, such as two that dund's notices woke, are not read as one
// message run together ("…release.Noted: …", Carl's first desk round,
// 2026-12-19). note: the turn's end's account of what waits
// (sayWaiting), a message of its own, marked turnNoteMeta.
func (s *session) agentText(t string, note bool) sdk.SessionUpdate {
	s.mu.Lock()
	if s.msgBase == "" {
		s.msgBase = s.id + "." + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	id := sdk.MessageId(s.msgBase + "." + strconv.FormatUint(s.turnN, 10))
	if note {
		id += ".end"
	}
	s.mu.Unlock()
	u := sdk.UpdateAgentMessageText(t)
	u.AgentMessageChunk.MessageId = &id
	if note && u.AgentMessageChunk.Content.Text != nil {
		u.AgentMessageChunk.Content.Text.Meta = sdk.Meta{turnNoteMeta: json.RawMessage("true")}
	}
	return u
}

// turnNoteMeta marks the text block of a turn's end's account of what
// waits on the person and what is left open (turnEndNote): an editor with
// its own view of those (the desk: its asks' lines, Waiting on you, the
// plan) leaves it out; any other shows it as text.
const turnNoteMeta = "dun/turnNote"

// noteReset tells a client that knows it (dun-acp's desk) that /clear
// started a new conversation: it folds what came before.
const noteReset = "_dun/reset"

// resetText is what any editor shows at a /clear: ACP has no way to clear
// an editor's transcript, so the boundary is said in the conversation.
const resetText = "\n\n---\n\n*Conversation cleared (/clear): the agent starts fresh from here. What is above stays on screen, but the model no longer sees it.*\n\n"

// onReset is a /clear done: the conversation the model sees starts over.
// conversation is the id the clear started (proto.ResetEvent); a desk
// that names the conversation it shows takes it from here.
func (s *session) onReset(conversation string) {
	s.mu.Lock()
	s.streamed = false
	s.mu.Unlock()
	s.text(resetText)
	params := map[string]string{"sessionId": s.id}
	if conversation != "" {
		params["conversation"] = conversation
	}
	if err := s.peer.NotifyExtension(s.ctx, noteReset, params); err != nil {
		s.log.Debug("acp: "+noteReset, "session", s.id, "err", err)
	}
}

// presencePing is the least time between two presence controls, as the
// TUI's (internal/tui/presence.go).
var presencePing = 10 * time.Second

// presenceNow is presence's clock: time.Now but in tests, which move it on
// past presencePing instead of waiting it out.
var presenceNow = time.Now

// observed is told of a step nothing outside the bridge sees: "settled", a
// settle check ran (turns.go); "permission", a permission request's reply
// was read (ask.go); "models-wait", a model pick waits for the engine's
// model list (config.go). A no-op but in tests, which wait on it instead of
// sleeping.
var observed = func(s *session, what string) {}

// presence tells the engine the person is here (control "presence"): a
// pending settle starts its delay again (harness/settle.go). ACP sends no
// keystrokes, so anything the editor sends for the session counts: a
// prompt, a cancel, a permission or form answer, a config change, a load.
func (s *session) presence() {
	s.mu.Lock()
	now := presenceNow()
	if now.Sub(s.presenceAt) < presencePing {
		s.mu.Unlock()
		return
	}
	s.presenceAt = now
	s.mu.Unlock()
	_ = s.send("", &proto.ControlCmd{ID: "presence"})
}

// send writes a command to the session's engine through dund.
func (s *session) send(cid string, payload any) error {
	s.mu.Lock()
	l := s.link
	if a, ok := payload.(*proto.Answer); ok && a.AskID != "" {
		s.answeredAsk = a.AskID // ask.go: the same question asked again is not raised again
	}
	s.mu.Unlock()
	if l == nil {
		return errors.New("not connected to dund")
	}
	return l.send(s.id, cid, payload)
}

// run follows the session until the ACP connection ends: each event
// translated, and after a lost link (dund restarted) a new one, subscribed
// after the last event seen. A dund the bridge cannot use (upgrade.go)
// fails the prompts with why, and the run waits: the next prompt tries
// dund again (retryBad), and a link it makes is followed from here.
func (s *session) run(l *link) {
	for {
		err := l.read(s.handle)
		l.close()
		s.mu.Lock()
		closed := s.closed
		s.link = nil
		s.linkUp = make(chan struct{})
		s.mu.Unlock()
		if closed || s.ctx.Err() != nil {
			return
		}
		s.log.Info("acp: lost dund, reconnecting", "session", s.id, "err", err)
		var bad *errDund
		if l, bad = s.reconnect(); l != nil {
			continue
		}
		if bad == nil {
			s.mu.Lock()
			s.lost = true
			close(s.linkUp) // a prompt waiting for the link fails now
			s.mu.Unlock()
			s.failAll(errors.New("lost the connection to dund: " + err.Error()))
			return
		}
		s.log.Warn("acp: dund refused", "session", s.id, "err", bad)
		s.mu.Lock()
		s.bad = bad
		s.mu.Unlock()
		s.failAll(bad.reqErr())
		select {
		case <-s.ctx.Done():
			return
		case l = <-s.relink:
		}
	}
}

// reconnectFor is how long a lost link is retried before the waiting
// prompts fail: a dund upgrade restarts within seconds.
const reconnectFor = 2 * time.Minute

// reconnect retries connect until it links or the time is up. A dund the
// hello shows the bridge cannot use ends the retries: the *errDund says
// why.
func (s *session) reconnect() (*link, *errDund) {
	deadline := time.Now().Add(reconnectFor)
	for wait := 200 * time.Millisecond; time.Now().Before(deadline); wait = min(wait*2, 5*time.Second) {
		select {
		case <-s.ctx.Done():
			return nil, nil
		case <-time.After(wait):
		}
		s.mu.Lock()
		closed := s.closed // session/close, or dund deleted it (deleteempty.go)
		s.mu.Unlock()
		if closed {
			return nil, nil
		}
		l, bad := s.connect()
		if l != nil || bad != nil {
			return l, bad
		}
	}
	return nil, nil
}

// connect is one try at a new link: dialed, hello said and checked, and
// subscribed after the last event seen. nil, nil: try again.
func (s *session) connect() (*link, *errDund) {
	c, err := s.dial()
	if err != nil {
		return nil, nil
	}
	l := newLink(c)
	b, err := l.hello(s.build)
	if err != nil {
		l.close()
		var bad *errDund
		if errors.As(err, &bad) {
			return nil, bad
		}
		return nil, nil
	}
	if s.sawBuild != nil {
		s.sawBuild(b)
	}
	s.setDundCmds(l.dundCmds) // a new dund may list others (dundcmd.go)
	s.mu.Lock()
	after, epoch := s.seq, s.epoch
	s.mu.Unlock()
	if err := s.resubscribe(l, after, epoch); err != nil {
		s.log.Info("acp: resubscribe", "session", s.id, "err", err)
		l.close()
		return nil, nil
	}
	s.mu.Lock()
	s.link = l
	select {
	case <-s.linkUp:
	default:
		close(s.linkUp)
	}
	s.mu.Unlock()
	s.relinkUpgrade(l.upgrade, b) // a restarted dund has none pending
	s.reportClient(true)          // a new connection: dund knows nothing of this one
	return l, nil
}

// awaitLink: a prompt that comes while dund restarts (the link is lost and
// the bridge redials) waits for the new link instead of failing, and the
// editor is told why it waits.
func (s *session) awaitLink() {
	s.mu.Lock()
	l, up, done := s.link, s.linkUp, s.bad != nil || s.closed || s.lost
	said := s.upgrade != nil // the prompt's upgrade note said it (sayUpgrade)
	s.mu.Unlock()
	if l != nil || done {
		return
	}
	if !said {
		s.text("[dun] dund is restarting; this prompt is sent once the bridge has reconnected.\n\n")
	}
	select {
	case <-up:
	case <-time.After(reconnectFor):
	case <-s.ctx.Done():
	}
}

// resubscribe subscribes the new link after the last event seen. A dund
// that restarted does not keep a session nothing was asked in yet (an
// editor's session/new with no prompt so far): it answers "no such
// session", and the bridge starts it again under its id (Create with
// Resume: the engine starts the conversation under that id), so the
// editor's session goes on. Before 2026-12-09 the bridge retried the
// subscribe for two minutes, silently, and every prompt failed.
func (s *session) resubscribe(l *link, after uint64, epoch string) error {
	_, err := l.call(s.id, &proto.Subscribe{After: after, Epoch: epoch})
	if err == nil || !strings.Contains(err.Error(), "no such session") || s.cwd == "" {
		return err
	}
	s.log.Info("acp: dund does not have the session; starting it again", "session", s.id)
	if _, err := l.call("", &proto.Create{Workspace: s.cwd, Args: s.args, Resume: s.id}); err != nil {
		return err
	}
	_, err = l.call(s.id, &proto.Subscribe{After: after, Epoch: epoch})
	return err
}

// retryBad: with a dund the bridge could not use, one more try (the person
// may have restarted it, as the refusal said); a link it makes goes to run.
// It returns the refusal that still stands, nil when there is none.
func (s *session) retryBad() error {
	s.retryMu.Lock()
	defer s.retryMu.Unlock()
	s.mu.Lock()
	bad := s.bad
	s.mu.Unlock()
	if bad == nil {
		return nil
	}
	l, again := s.connect()
	switch {
	case l != nil:
		s.mu.Lock()
		s.bad = nil
		s.mu.Unlock()
		s.relink <- l
		return nil
	case again != nil:
		s.mu.Lock()
		s.bad = again
		s.mu.Unlock()
		return again.reqErr()
	}
	return bad.reqErr()
}

// close ends the session's link; dund keeps the session.
func (s *session) close() {
	s.mu.Lock()
	s.closed = true
	l := s.link
	s.mu.Unlock()
	s.reportClient(false) // the reporter sees closed and ends
	if l != nil {
		_ = l.send(s.id, "", &proto.Detach{})
		l.close()
	}
}

// handle translates one event from dund.
func (s *session) handle(ev proto.Event) {
	if ev.Session != "" && ev.Session != s.id {
		return
	}
	s.mu.Lock()
	if ev.Seq > 0 {
		s.seq, s.epoch = ev.Seq, ev.Epoch
	}
	s.mu.Unlock()
	switch p := ev.Payload.(type) {
	case *proto.Ack:
		s.onAck(ev.Re, p)
	case *proto.Snapshot:
		s.onSnapshot(ev, p)
	case *proto.Phases:
		s.onPhases(p)
	case *proto.ConfigReload:
		s.onConfigReload(p, false) // configreload.go
	case *proto.Token:
		s.mu.Lock()
		s.streamed = true
		s.mu.Unlock()
		s.text(p.Text)
	case *proto.Reasoning:
		s.update(sdk.UpdateAgentThoughtText(p.Text))
	case *proto.Message:
		s.mu.Lock()
		streamed := s.streamed
		s.streamed = false
		s.mu.Unlock()
		// A reply that came whole, not as tokens, is sent whole, with its
		// record seq; a streamed one's seq goes alone (docs/acp.md "Updates").
		if p.Role == "assistant" && !streamed && strings.TrimSpace(p.Content) != "" {
			s.update(withRecordSeq(s.agentText(p.Content, false), ev.RecordSeq))
		} else {
			s.recordSeq(ev.RecordSeq)
		}
	case *proto.ToolCall:
		if p.CallID != "" {
			s.callStarted(p.CallID)
			s.update(withRecordSeq(startCall(p, s.cwd), ev.RecordSeq))
		} else {
			s.recordSeq(ev.RecordSeq)
		}
	case *proto.ToolStarted:
		s.update(startedCall(p))
	case *proto.ToolResult:
		if p.CallID != "" {
			s.callEnded(p.CallID)
			s.update(withRecordSeq(endCall(p), ev.RecordSeq))
		} else {
			s.recordSeq(ev.RecordSeq)
		}
	case *proto.Plan:
		s.sendPlan(p)
		// A plan with no message answers only the bare /plan, the view.
		// Before 2026-12-07 it answered any waiting command, so /plan
		// summary ended on the plan event sent while summarizing, and the
		// summary that followed was not shown (i_1m99h9epd9wgnp38dak8ey).
		if p.Message != "" {
			s.slashReply(p.Message)
		} else {
			s.slashView(func(c string) bool { return c == "plan" }, func() string { return planText(p) })
		}
	case *proto.McpTools:
		s.slashView(func(c string) bool { return strings.HasPrefix(c, "mcp tools") || strings.HasPrefix(c, "mcp toggle") },
			func() string { return mcpToolsText(p) })
	case *proto.Suggestions:
		s.slashView(func(c string) bool { return c == "suggest" }, func() string { return suggestionsText(p) })
	case *proto.Jobs:
		s.onJobs(p.Jobs, nil)
	case *proto.AgentJobs:
		s.onJobs(nil, p.Jobs)
	case *proto.Commands:
		s.onCommands(p)
	case *proto.Catalog:
		s.onCatalog(p)
	case *proto.Settings:
		s.onConfig(func(c *config) { c.settings = p })
	case *proto.Models:
		s.onConfig(func(c *config) { c.providers, c.models = p.Providers, true })
	case *proto.Ask:
		s.onAsk(p)
	case *proto.Answered:
		s.onAnswered(p)
	case *proto.TurnState:
		s.noteTurnState(p)
		if p.Phase == proto.PhaseWaitingAnswer && p.Ask != nil {
			s.onAsk(p.Ask)
		}
		s.gapIdle(p)
		s.onIdle(p)
	case *proto.UserEcho:
		s.onEcho(p)
		if p.ID != "" { // a received message's seq (its record line) names its lines as a delivered's does
			s.deliveredSeq(&proto.Delivered{Entry: p.ID}, ev.RecordSeq)
		}
	case *proto.Delivered:
		s.onDelivered(p)
		s.deliveredSeq(p, ev.RecordSeq) // the message's line is the gateway's own, or the echo's
	case *proto.Withdrawn:
		s.onWithdrawn(p.IDs)
	case *proto.Request:
		s.onRound(p)
	case *proto.Usage:
		s.onUsage(p)
	case *proto.Spend:
		s.onSpend(p)
	case *proto.Turn:
		s.onTurn()
	case *proto.Done:
		s.onDone(p)
	case *proto.Error:
		s.onError(p)
	case *proto.Retry:
		// A wait on the provider shows as a thought: the editor has no
		// banner, and a silent wait of minutes looks like a hang.
		if p.Text != "" {
			s.update(sdk.UpdateAgentThoughtText(p.Text + "\n"))
		}
		s.noteCut(p)
	case *proto.EditorFs:
		go s.onEditorFs(ev, p)
	case *proto.ResetEvent:
		s.onReset(p.Conversation)
	case *proto.Notification:
		// A media line ("describing image 1 with …") shows as a thought:
		// the vision fallback is a wait of up to minutes before the turn.
		if p.Kind == "media" && p.Text != "" {
			s.update(sdk.UpdateAgentThoughtText(p.Text + "\n"))
		}
		// A skill worn or taken off (harness/skillwear.go): a line, as
		// the machinery's are.
		if p.Kind == "skill" && p.Text != "" {
			s.update(sdk.UpdateAgentThoughtText("[dun] " + p.Text + "\n"))
		}
		// A discussion's brief, in its system prompt: shown folded at the
		// top of its chat (convert.go briefUpdate).
		if p.Kind == proto.NoticeBrief && p.Text != "" {
			s.update(briefUpdate(p.Text))
		}
	case *proto.ProposalEdited:
		s.onProposalEdit(&p.Edit)
	case *proto.ImageRefused:
		s.onImageRefused(p)
	case *proto.Until:
		s.onUntil(p)
	case *proto.DundReply:
		s.onDundReply(ev.Re, p)
	case *proto.ControlEvent:
		if p.ID == "until" && s.ownUntilReply() {
			break
		}
		if p.ID == "interrupt" && s.cancelIdle() {
			break
		}
		if p.ID == "tool-end" { // End call's answer (toolend.go)
			s.toolEndReply(p)
			break
		}
		if p.ID == "jobs" && s.jobKillReply(p) { // Kill's answer (jobctl.go)
			break
		}
		if p.ID == "stop-all" { // Stop all's answer (stopall.go)
			s.stopAllReply(p)
			break
		}
		if p.ID == "discuss" { // Discuss's answer (discuss.go)
			s.discussReply(p)
			break
		}
		if p.ID == "name" { // the name's answer (name.go)
			s.nameReply(p)
			break
		}
		if p.ID == "rules-text" { // the session's instructions, held (server.go holdRules)
			s.rulesReply(p)
			break
		}
		if p.ID == "mode" { // set_mode's answer (modes.go); the mode is in the settings
			s.modeReply(p)
			break
		}
		s.slashReply(p.Message)
	case *proto.ServerEvent:
		if !p.Background {
			s.slashReply(p.Message)
		}
	case *proto.UpgradeStatus:
		// dund restarts into p.Version: the bridge may be stale
		// (upgrade.go). The reconnect's hello confirms it.
		if p.State == "restarting" && s.sawBuild != nil {
			s.sawBuild(p.Version)
		}
		s.onUpgrade(p) // said in the editor (pending.go)
	case *proto.EngineState:
		if p.State == "started" {
			go s.sendOffer()             // a new engine has none
			s.startFailedNote("", false) // started since: the line goes
		}
		if p.State == "start_failed" {
			// No prompt fails: dund saved the message, and it waits for the
			// next start (docs/dun-acp.md "A failed start"). The client says
			// why under it.
			s.startFailedNote(p.Reason, p.Person)
		}
		if p.State == "stopped" || p.State == "restarting" || p.State == "gave_up" {
			s.clearJobs() // the engine is gone, its jobs with it (jobs.go)
		}
		if p.State == "gave_up" {
			s.failAll(errors.New("dun's engine for this session keeps crashing: " + p.Reason))
		}
	}
}

// noteStartFailed says to the client that the session's engine did not
// start, and why (reason; "" once one started since), and whether what
// waits first is the person's message (person): it is saved and waits
// (docs/dun-acp.md "A failed start"). An extension notification: a client
// that does not know it shows the turn waiting. A snapshot's state
// carries the last engine state, so a reload says it again, and a start
// in a gap clears it.
const noteStartFailed = "_dun/start_failed"

// startFailedNote sends noteStartFailed; an empty reason only after one
// was said.
func (s *session) startFailedNote(reason string, person bool) {
	if reason == "" && !s.startFailSaid.Swap(false) {
		return
	}
	if reason != "" {
		s.startFailSaid.Store(true)
	}
	if err := s.peer.NotifyExtension(s.ctx, noteStartFailed, map[string]any{"sessionId": s.id, "reason": reason, "person": person}); err != nil {
		s.log.Debug("acp: "+noteStartFailed, "session", s.id, "err", err)
	}
}

// onAck: an error on a command this session sent fails its prompt; dund
// dropping a slow subscriber is answered by subscribing again after the
// last event seen.
func (s *session) onAck(re string, a *proto.Ack) {
	if a.Error == "" {
		return
	}
	if re != "" && s.cfgAck(re, a.Error) {
		return
	}
	if strings.HasPrefix(a.Error, "dropped:") {
		s.mu.Lock()
		after, epoch := s.seq, s.epoch
		s.mu.Unlock()
		_ = s.send("", &proto.Subscribe{After: after, Epoch: epoch})
		return
	}
	msg := explainDundErr(a.Error) // upgrade.go
	if re != "" && s.failCID(re, errors.New(msg)) {
		return
	}
	s.log.Warn("acp: dund", "session", s.id, "error", msg)
}

// onSnapshot: the first one is the session as it is when the bridge
// subscribes (it asks for one); session/load streams its history. A later
// one stands in for events the link missed (a gap): its state is applied,
// and an engine it shows idle ends the prompts held (gapIdle). A snapshot
// of another epoch is a new log (dund restarted): its seqs start again, so
// seq and epoch are taken from it whatever the seq.
func (s *session) onSnapshot(ev proto.Event, sn *proto.Snapshot) {
	s.mu.Lock()
	first := !s.snapped
	s.snapped = true
	newLog := ev.Epoch != s.epoch
	if newLog || sn.After > s.seq {
		s.seq, s.epoch = sn.After, ev.Epoch
	}
	replay := first && s.replay
	after := first && s.loadAfter.Seq > 0 && sn.RecordAfter == s.loadAfter.Seq
	if after {
		s.loadedAfter, s.loadDropped = sn.RecordAfter, sn.Dropped // the items are only the record's after it
	}
	s.mu.Unlock()
	s.noteHistoryCalls(sn.Items) // orphans.go
	if after {
		for _, id := range sn.OpenCalls { // started at or below W: not in the items
			s.callStarted(id)
		}
	}
	if replay {
		for _, u := range replayItems(sn.Items, s.cwd) {
			s.update(u)
		}
	}
	var turn *proto.TurnState
	var engine *proto.EngineState
	until := false
	// The jobs are the snapshot's: a list it has no event for is empty.
	ownJobs, childJobs := []proto.JobInfo{}, []proto.JobInfo{}
	for _, st := range sn.State {
		switch p := st.Payload.(type) {
		case *proto.Jobs:
			ownJobs = p.Jobs
		case *proto.AgentJobs:
			childJobs = p.Jobs
		case *proto.Commands:
			s.onCommands(p)
		case *proto.Catalog:
			s.onCatalog(p)
		case *proto.Settings:
			s.onConfig(func(c *config) { c.settings = p })
		case *proto.Usage:
			s.loadUsage(p, replay)
		case *proto.Plan:
			s.sendPlan(p)
		case *proto.Until:
			until = true
			s.onConfig(func(c *config) { c.until = p })
		case *proto.EngineState:
			engine = p
		case *proto.Phases:
			s.onPhases(p) // the start as far as it got (phases.go)
		case *proto.ConfigReload:
			s.onConfigReload(p, true) // configreload.go
		case *proto.TurnState:
			turn = p
			s.noteTurnState(p)
			if p.Phase == proto.PhaseWaitingAnswer && p.Ask != nil {
				s.onAsk(p.Ask)
			}
		}
	}
	if ownJobs == nil {
		ownJobs = []proto.JobInfo{}
	}
	if childJobs == nil {
		childJobs = []proto.JobInfo{}
	}
	s.onJobs(ownJobs, childJobs) // jobs.go
	// The last engine state says a failed start again (a reload, a
	// reconnect), or clears one said before a start made in the gap.
	switch {
	case engine != nil && engine.State == "start_failed":
		s.startFailedNote(engine.Reason, engine.Person)
	case engine != nil && engine.State == "started":
		s.startFailedNote("", false)
	}
	if first {
		close(s.ready)
		if turn != nil {
			s.onIdle(turn) // idle with no question: its settle ends the calls left running (orphans.go)
		}
		return
	}
	go s.sendOffer() // the engine may be a new one, which has none
	s.afterGap(sn, turn, engine, newLog, until)
}

// afterGap: a later snapshot. The prompts in a turn are marked as held by
// the gap, and the engine's state says whether that turn is over. An
// engine a new dund adopted (docs/engine-adoption.md) may be in a turn the
// new log has no turn_state for yet: its next turn_state or done says.
// Any other engine with none is idle: an engine says turn_state when a
// turn starts, and one that starts is idle (a new dund's log, an engine
// started since).
func (s *session) afterGap(sn *proto.Snapshot, turn *proto.TurnState, engine *proto.EngineState, newLog, until bool) {
	adopted := engine != nil && engine.State == "started" && engine.Reason == "adopted"
	if newLog && !until && !adopted {
		// A new engine and no until event: the run that held prompts
		// (untilHeld) ended with the old one.
		s.onConfig(func(c *config) {
			if c.until != nil && c.until.Running {
				u := *c.until
				u.Running = false
				c.until = &u
			}
		})
	}
	s.mu.Lock()
	// A question the restart suspended whose call has its result in the
	// history was answered while the bridge was away: no engine asks it
	// again.
	if s.suspended && s.askCall != "" && resultIn(sn.Items, s.askCall) {
		s.suspended = false
		if s.ask != nil && s.ask.AskID == s.lastAsk {
			s.ask = nil // nothing asks it again: the next prompt is a message
		}
	}
	for _, p := range s.prompts {
		if p.inTurn {
			p.gap, s.gap = true, true
		}
	}
	s.mu.Unlock()
	if turn == nil && !adopted {
		turn = &proto.TurnState{Phase: proto.PhaseIdle}
	}
	if turn != nil {
		s.gapIdle(turn)
		s.onIdle(turn)
	}
}

// resultIn reports whether the history holds call's result.
func resultIn(items []proto.HistoryItem, call string) bool {
	for _, it := range items {
		if it.Kind == "tool_result" && it.CallID == call {
			return true
		}
	}
	return false
}

// gapIdle: after a gap, the engine idle with nothing queued and no
// question open ends the prompts the gap held (end_turn), from the
// snapshot or from a turn_state that comes later. Not while a question the
// restart suspended waits for the next engine to ask it again, nor while a
// stop condition's run goes on (its until event answers them). A turn
// started since the gap ends them with its done instead (onTurn).
func (s *session) gapIdle(ts *proto.TurnState) {
	if ts.Phase != proto.PhaseIdle || len(ts.Queued) > 0 || ts.Ask != nil || ts.Mount != nil {
		return
	}
	s.mu.Lock()
	ok := s.gap && !s.suspended && !(s.untilHeld && s.untilRunning())
	s.mu.Unlock()
	if ok {
		s.endPrompts(outcome{stop: sdk.StopReasonEndTurn}, func(p *prompt) bool { return p.gap })
	}
}

func (s *session) onCommands(c *proto.Commands) {
	s.mu.Lock()
	s.commands = map[string]bool{}
	for _, it := range c.Items {
		s.commands[it.Name] = true
	}
	s.cmds = c
	s.mu.Unlock()
	s.cmdsOnce.Do(func() { close(s.cmdsIn) })
	s.onConfig(func(cfg *config) { cfg.effort = effortSpec(c) })
	s.sendCommands() // with the skills' (skills.go)
}

// isCommand reports whether a prompt is one of dun's slash commands.
func (s *session) isCommand(text string) bool {
	if !strings.HasPrefix(text, "/") {
		return false
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(text, "/"), " ")
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.commands[strings.ToLower(strings.TrimSpace(name))]
}

// noteCut: a turn-scope retry after reply text was already streamed. The
// editor holds that text and it cannot be unsent, so a visible line says it
// is discarded; the thought alone is easy to miss. Request-scope retries
// come before any text and keep the thought line only. The streamed flag is
// cleared so a second retry with no new text does not repeat the notice.
func (s *session) noteCut(p *proto.Retry) {
	if p.Scope != "turn" || p.Kind != "interrupted" {
		return
	}
	s.mu.Lock()
	cut := s.streamed
	s.streamed = false
	s.mu.Unlock()
	if !cut {
		return
	}
	s.text(fmt.Sprintf("\n\n[connection lost; retrying the reply (attempt %d) \u2014 the text above is discarded]\n\n", p.Attempt+1))
}
