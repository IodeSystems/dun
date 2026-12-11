package acpgw

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// peer is a connected desk: an ACP client of the gateway. send must not
// block (a connection queues, and drops a client too slow to keep up).
type peer interface {
	send(msg)
}

// Extension notifications the gateway sends its desks, beside ACP's own.
// A turn's end is only said as the response to session/prompt, which goes to
// the connection that sent the prompt; another desk on the session, or one
// that reattached after the prompt was sent, learns of it from these.
const (
	notePromptStarted = "_dunacp/prompt_started"
	notePromptDone    = "_dunacp/prompt_done"
	noteAgentExited   = "_dunacp/agent_exited"
	// A session the gateway held no more (it restarted, or the agent
	// did) was brought back from its log: {sessionId, how: "rebuilt" or
	// "reloaded", message}. Kept in the log, so a replay shows it where
	// it happened.
	noteSessionRestored = "_dunacp/session_restored"
)

// initTimeout bounds the agent's answer to the gateway's initialize.
var initTimeout = 60 * time.Second

// Agent is one configured agent: its process (started on first use), and
// the sessions on it. One process serves every desk.
type Agent struct {
	Name    string
	cfg     AgentConfig
	logf    func(string, ...any)
	logs    *logStore   // its sessions' logs on disk (logs.go); nil keeps none
	files   *fileHub    // answers the agent's fs/* (fsagent.go)
	terms   *termHub    // answers its terminal/* (term.go)
	browser *browserHub // the browser offered to its sessions (browsermcp.go)

	mu       sync.Mutex
	proc     *process
	ready    chan struct{} // closed when initialize answered (or failed)
	initRes  json.RawMessage
	initErr  error
	next     int64
	out      map[string]*outReq  // client requests waiting on the agent, by gateway id
	in       map[string]*inReq   // agent requests waiting on a desk, by gateway id
	sessions map[string]*session // by the desk's session id
	// agentSids maps the agent's session id to the desk's for a session
	// the agent knows by another id: one rebuilt on a new agent session,
	// or a new one whose id a log on disk already had.
	agentSids map[string]string
	peers     map[peer]bool
}

type outReq struct {
	from   peer
	id     json.RawMessage // the desk's id
	method string
	sid    string
	cwd    string   // session/new's and session/load's
	mcp    string   // the browser MCP secret offered in it (browsermcp.go)
	init   chan msg // the gateway's own initialize
	// restore is the session a session/load (to the agent) or a
	// session/new (a rebuild) brings back from its log.
	restore *session
	steer   []json.RawMessage // a _session/steering's message (steer.go)
	steerID string            // and the desk's id for it
	modeID  string            // a session/set_mode's (forms.go settingAnswered)
}

type inReq struct {
	agentID json.RawMessage
	sid     string
	m       msg           // as sent to desks, with the gateway id
	sentTo  map[peer]bool // the desks that have it (forms.go ask)
	// A form's id in the session's log, and its requested schema (which
	// fields are secret), for its outcome (forms.go).
	formID string
	schema json.RawMessage
}

type session struct {
	id        string          // the desk's
	agentID   string          // the agent's, when it differs (Agent.agentSids)
	cwd       string          // its working directory: the root of its files
	info      json.RawMessage // session/new's result less sessionId: modes, models, config options
	log       []msg
	logSizes  []int
	logBytes  int
	disk      *logFile // the log's file (logs.go); nil keeps none
	peers     []peer   // attached, most recent last
	prompting bool
	restoring *restoring // being brought back from its log
	// context is the earlier conversation, for a rebuilt session's
	// agent: the next prompt carries it first, once.
	context string
	// steers are steering messages the agent took and has not delivered,
	// by the desk's id; steerTurn is the one whose delivery started the
	// running turn ("-" when it had no id), followed until its done
	// (steer.go).
	steers    map[string][]json.RawMessage
	steerTurn string
}

// restoring is a session/load in progress that brings a session back from
// its log.
type restoring struct {
	saved      *savedLog
	mcpServers json.RawMessage // the desk's, for a rebuild's session/new
	waiters    []waiter        // other desks' session/loads meanwhile
}

type waiter struct {
	c  peer
	id json.RawMessage
}

type process struct {
	cmd     *exec.Cmd
	q       *queue
	done    chan struct{} // closed once the process is gone and accounted for
	errDone chan struct{} // closed when its stderr is drained
}

func newAgent(name string, cfg AgentConfig, logf func(string, ...any)) *Agent {
	return &Agent{
		Name: name, cfg: cfg, logf: logf,
		out: map[string]*outReq{}, in: map[string]*inReq{},
		sessions: map[string]*session{}, agentSids: map[string]string{}, peers: map[peer]bool{},
	}
}

func (a *Agent) gid() json.RawMessage {
	a.next++
	return rawString("g" + strconv.FormatInt(a.next, 10))
}

func idKey(id json.RawMessage) string { return string(id) }

// initialize starts the agent if it is not running and answers a desk's
// initialize. The agent is initialized once, with the first desk's client
// capabilities, files and terminals offered (the gateway answers them);
// every desk gets the agent's answer, with loadSession on, as
// the gateway can reattach any session it holds.
func (a *Agent) initialize(ctx context.Context, c peer, params json.RawMessage) (json.RawMessage, error) {
	a.mu.Lock()
	a.peers[c] = true
	if a.ready == nil {
		a.ready = make(chan struct{})
		go a.start(a.ready, params)
	}
	ready := a.ready
	a.mu.Unlock()
	select {
	case <-ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.initErr != nil {
		return nil, a.initErr
	}
	return withLoadSession(a.initRes), nil
}

func withLoadSession(res json.RawMessage) json.RawMessage {
	var r map[string]json.RawMessage
	if json.Unmarshal(res, &r) != nil {
		return res
	}
	var caps map[string]json.RawMessage
	_ = json.Unmarshal(r["agentCapabilities"], &caps)
	if caps == nil {
		caps = map[string]json.RawMessage{}
	}
	caps["loadSession"] = json.RawMessage("true")
	r["agentCapabilities"], _ = json.Marshal(caps)
	b, _ := json.Marshal(r)
	return b
}

// gatewayInitParams is the desk's initialize with the gateway's own offer:
// files and terminals, which it answers itself (fsagent.go, term.go).
func gatewayInitParams(params json.RawMessage) json.RawMessage {
	var p map[string]json.RawMessage
	if json.Unmarshal(params, &p) != nil || p == nil {
		p = map[string]json.RawMessage{}
	}
	if _, ok := p["protocolVersion"]; !ok {
		p["protocolVersion"] = json.RawMessage("1")
	}
	var caps map[string]json.RawMessage
	_ = json.Unmarshal(p["clientCapabilities"], &caps)
	if caps == nil {
		caps = map[string]json.RawMessage{}
	}
	caps["fs"] = json.RawMessage(`{"readTextFile":true,"writeTextFile":true}`)
	caps["terminal"] = json.RawMessage("true")
	caps["elicitation"] = elicitCaps // forms.go
	p["clientCapabilities"], _ = json.Marshal(caps)
	p["clientInfo"] = json.RawMessage(`{"name":"dun-acp","title":"dun-acp gateway"}`)
	b, _ := json.Marshal(p)
	return b
}

// start runs the agent and initializes it, closing ready when that is
// settled; on failure the next initialize tries again.
func (a *Agent) start(ready chan struct{}, params json.RawMessage) {
	fail := func(err error) {
		a.mu.Lock()
		a.initErr = err
		close(ready)
		if a.ready == ready {
			a.ready = nil
		}
		a.mu.Unlock()
	}
	cmd := exec.Command(a.cfg.Command, a.cfg.Args...)
	cmd.Env = os.Environ()
	for k, v := range a.cfg.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		fail(err)
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		fail(err)
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		fail(err)
		return
	}
	if err := cmd.Start(); err != nil {
		fail(fmt.Errorf("agent %s: %w", a.Name, err))
		return
	}
	p := &process{cmd: cmd, q: newQueue(stdin), done: make(chan struct{}), errDone: make(chan struct{})}
	go func() {
		defer close(p.errDone)
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			a.logf("%s: %s", a.Name, sc.Text())
		}
	}()
	got := make(chan msg, 1)
	a.mu.Lock()
	a.proc = p
	id := a.gid()
	a.out[idKey(id)] = &outReq{method: "initialize", init: got}
	p.q.put(msg{"jsonrpc": rawString("2.0"), "id": id, "method": rawString("initialize"), "params": gatewayInitParams(params)}.bytes())
	a.mu.Unlock()
	go a.read(p, stdout)

	var res msg
	select {
	case res = <-got:
	case <-p.done:
		fail(fmt.Errorf("agent %s exited before answering initialize", a.Name))
		return
	case <-time.After(initTimeout):
		_ = cmd.Process.Kill()
		fail(fmt.Errorf("agent %s did not answer initialize in %s", a.Name, initTimeout))
		return
	}
	if e, ok := res["error"]; ok {
		_ = cmd.Process.Kill()
		fail(fmt.Errorf("agent %s refused initialize: %s", a.Name, e))
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.proc != p { // it exited as it answered
		a.initErr = fmt.Errorf("agent %s exited after answering initialize", a.Name)
		close(ready)
		return
	}
	a.initRes, a.initErr = res["result"], nil
	close(ready)
}

// read routes the agent's messages until its stdout closes.
func (a *Agent) read(p *process, r io.Reader) {
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if m, perr := parseMsg(line); perr == nil {
				a.fromAgent(m)
			} else if len(line) > 1 {
				a.logf("%s: not JSON-RPC on stdout: %.200s", a.Name, line)
			}
		}
		if err != nil {
			break
		}
	}
	<-p.errDone // Wait closes the pipe; its reader must finish first
	_ = p.cmd.Wait()
	p.q.close()
	a.exited(p)
	close(p.done)
}

// exited fails what waited on the process and forgets its sessions; the
// next initialize starts it again.
func (a *Agent) exited(p *process) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.proc != p {
		return
	}
	a.logf("%s: exited (%v)", a.Name, p.cmd.ProcessState)
	if a.initRes != nil { // initialized: the next initialize starts it again
		a.ready = nil
	}
	a.proc, a.initRes = nil, nil
	for k, o := range a.out {
		if o.from != nil {
			o.from.send(errorResponse(o.id, codeInternal, "the agent exited"))
		}
		delete(a.out, k)
	}
	for _, s := range a.sessions {
		s.disk.close() // the file stays: a session/load rebuilds the session
		for _, c := range s.peers {
			c.send(notification(noteAgentExited, map[string]string{"sessionId": s.id}))
		}
		if s.restoring != nil {
			for _, w := range s.restoring.waiters {
				w.c.send(errorResponse(w.id, codeInternal, "the agent exited"))
			}
		}
	}
	a.sessions = map[string]*session{}
	a.agentSids = map[string]string{}
	if a.terms != nil {
		a.terms.agentExited(a.Name) // its sessions' terminals go with them
	}
	a.in = map[string]*inReq{}
}

func (a *Agent) toAgent(m msg) error {
	if a.proc == nil {
		return errors.New("the agent is not running")
	}
	a.proc.q.put(m.bytes())
	return nil
}

func (a *Agent) sessionLocked(sid string) *session {
	s := a.sessions[sid]
	if s == nil {
		s = &session{id: sid}
		a.sessions[sid] = s
	}
	return s
}

func (s *session) attach(c peer) bool {
	for i, p := range s.peers {
		if p == c {
			s.peers = append(append(s.peers[:i:i], s.peers[i+1:]...), c)
			return false
		}
	}
	s.peers = append(s.peers, c)
	return true
}

// record keeps m in the session's log, in memory and on disk.
func (s *session) record(m msg) {
	b := m.bytes()
	s.remember(m, len(b))
	s.persist(b)
}

// remember keeps m, n bytes, in the window in memory.
func (s *session) remember(m msg, n int) {
	s.log = append(s.log, m)
	s.logSizes = append(s.logSizes, n)
	s.logBytes += n
	for len(s.log) > maxLogEntries || (s.logBytes > maxLogBytes && len(s.log) > 1) {
		s.logBytes -= s.logSizes[0]
		s.log, s.logSizes = s.log[1:], s.logSizes[1:]
	}
}

func (s *session) broadcast(m msg, except peer) {
	for _, c := range s.peers {
		if c != except {
			c.send(m)
		}
	}
}

// fromClient handles one message from a desk that has initialized.
func (a *Agent) fromClient(c peer, m msg) {
	if m.isRequest() && m.method() == "session/load" && a.restore(c, m) {
		return // brought back from its log (restore.go)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case m.isResponse():
		a.fromDesk(c, m) // forms.go
		return
	case m.isNotification():
		if sid := m.sessionID(); sid != "" {
			s := a.sessionLocked(sid)
			s.attach(c)
			m = s.toAgentSid(m)
		}
		_ = a.toAgent(m)
		return
	case !m.isRequest():
		return
	}
	method, sid := m.method(), m.sessionID()
	if method == "session/load" {
		if s := a.sessions[sid]; s != nil && s.info != nil {
			a.reattach(c, s, m["id"])
			return
		}
	}
	if method == "session/close" {
		a.closeSession(c, m, sid)
		return
	}
	if sid != "" {
		s := a.sessionLocked(sid)
		s.attach(c)
		if method == "session/prompt" {
			a.notePrompt(c, s, m)
			m = a.withContext(s, m)
		}
		m = s.toAgentSid(m)
	}
	var mcp string
	if method == "session/new" || method == "session/load" {
		m, mcp = a.offerBrowser(m, sid)
	}
	id := a.gid()
	o := &outReq{from: c, id: m["id"], method: method, sid: sid, cwd: paramCwd(m), mcp: mcp}
	if method == methodSteering && sid != "" {
		o.steer, o.steerID = steeringBlocks(m["params"]), steeringID(m["params"])
	}
	if method == "session/set_mode" {
		o.modeID = modeOf(m)
	}
	a.out[idKey(id)] = o
	if err := a.toAgent(m.withID(id)); err != nil {
		delete(a.out, idKey(id))
		c.send(errorResponse(m["id"], codeInternal, err.Error()))
	}
}

// notePrompt records a prompt in the session's log as the user's message,
// as session/load would replay it, and tells the session's other desks.
func (a *Agent) notePrompt(c peer, s *session, m msg) {
	var p struct {
		Prompt []json.RawMessage `json:"prompt"`
	}
	_ = json.Unmarshal(m["params"], &p)
	for _, block := range p.Prompt {
		u := notification("session/update", map[string]any{
			"sessionId": s.id,
			"update":    map[string]any{"sessionUpdate": "user_message_chunk", "content": block},
		})
		s.record(u)
		s.broadcast(u, c)
	}
	s.prompting = true
	s.broadcast(notification(notePromptStarted, map[string]string{"sessionId": s.id}), c)
}

// reattach answers session/load for a session the gateway holds: the desk
// gets the log, then the answer, then any question still waiting on a desk.
func (a *Agent) reattach(c peer, s *session, id json.RawMessage) {
	s.attach(c)
	for _, m := range s.log {
		c.send(m)
	}
	if s.prompting {
		c.send(notification(notePromptStarted, map[string]string{"sessionId": s.id}))
	}
	c.send(msg{"jsonrpc": rawString("2.0"), "id": id, "result": s.info})
	// Every question still open, even one this desk had: a desk that loads
	// a session again has started it over (the desk keeps one it shows).
	for _, r := range a.in {
		if r.sid == s.id {
			if r.sentTo == nil {
				r.sentTo = map[peer]bool{}
			}
			r.sentTo[c] = true
			c.send(r.m)
		}
	}
}

// fromAgent routes one message from the agent.
func (a *Agent) fromAgent(m msg) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.agentSids) > 0 {
		if d, ok := a.agentSids[m.sessionID()]; ok {
			m = m.withSessionID(d) // desks know it by their id
		}
	}
	switch {
	case m.isResponse():
		o := a.out[idKey(m["id"])]
		if o == nil {
			return
		}
		delete(a.out, idKey(m["id"]))
		if o.init != nil {
			o.init <- m
			return
		}
		a.answered(o, m)
	case m.isNotification():
		if m.method() == methodCancelRequest && a.agentCancels(m) {
			return // forms.go: withdrawn from the desks
		}
		sid := m.sessionID()
		if sid == "" {
			for c := range a.peers {
				c.send(m)
			}
			return
		}
		s := a.sessionLocked(sid)
		if m.method() == noteSteering {
			a.onSteering(s, m) // steer.go
			return
		}
		if m.method() == "session/update" {
			s.configUpdated(m) // forms.go
		}
		s.record(m)
		s.broadcast(m, nil)
	case m.isRequest():
		if a.fsRequest(m) || a.termRequest(m) {
			return
		}
		id := a.gid()
		r := &inReq{agentID: m["id"], sid: m.sessionID(), m: m.withID(id)}
		a.in[idKey(id)] = r
		a.noteAsked(r) // forms.go: a form, in the session's log
		a.ask(r)
	}
}

// answered sends the agent's response to the desk that asked, and keeps
// what the session's later desks need.
func (a *Agent) answered(o *outReq, m msg) {
	_, failed := m["error"]
	if o.restore != nil {
		a.restored(o, m) // restore.go
		return
	}
	if o.method == "session/new" && !failed {
		if as := m.sessionID(); as != "" {
			if d := a.deskSid(as); d != as {
				m = m.withSessionID(d)
			}
		}
	}
	if o.mcp != "" {
		a.browser.bindMCP(o.mcp, a.Name, o.sid, m.sessionID(), failed)
	}
	a.settingAnswered(o, m) // forms.go
	switch o.method {
	case methodSteering:
		if !failed {
			a.steerTaken(o) // steer.go
		}
	case "session/new", "session/load":
		if failed {
			break
		}
		sid := o.sid
		if sid == "" {
			sid = m.sessionID()
		}
		if sid == "" {
			break
		}
		s := a.sessionLocked(sid)
		s.info = infoOf(m["result"])
		if o.cwd != "" {
			s.cwd = o.cwd
		}
		if a.peers[o.from] {
			s.attach(o.from)
		}
		a.startLog(s) // logs.go; a session/load's replay is its log from here
	case "session/prompt":
		if s := a.sessions[o.sid]; s != nil {
			s.prompting = false
			var res struct {
				StopReason string `json:"stopReason"`
			}
			_ = json.Unmarshal(m["result"], &res)
			done := map[string]any{"sessionId": o.sid, "stopReason": res.StopReason}
			if failed {
				done["error"] = m["error"]
			}
			except := o.from
			if !a.peers[o.from] {
				except = nil
			}
			// Logged too: a replay needs the turn's end to keep two prompts
			// with no answer between them apart.
			n := notification(notePromptDone, done)
			s.record(n)
			s.broadcast(n, except)
		}
	}
	if o.from != nil && a.peers[o.from] {
		o.from.send(m.withID(o.id))
	}
	if o.method == "session/prompt" {
		// A steering message the turn ended before is the next turn's
		// input: that turn runs on with no prompt (steer.go).
		if s := a.sessions[o.sid]; s != nil && s.steerTurn != "" && !s.prompting {
			s.prompting = true
			s.broadcast(notification(notePromptStarted, map[string]string{"sessionId": s.id}), nil)
		}
	}
}

// detach forgets a desk that went away. Its sessions keep running; a
// question it had not answered goes to another desk on the session, or
// waits for one.
func (a *Agent) detach(c peer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.peers[c] {
		return
	}
	delete(a.peers, c)
	for _, s := range a.sessions {
		for i, p := range s.peers {
			if p == c {
				s.peers = append(s.peers[:i:i], s.peers[i+1:]...)
				break
			}
		}
	}
	for _, r := range a.in {
		if r.sentTo[c] {
			delete(r.sentTo, c)
			if !a.live(r, nil) {
				a.ask(r)
			}
		}
	}
}

// Stop ends the agent's process.
func (a *Agent) Stop() {
	a.mu.Lock()
	p := a.proc
	a.mu.Unlock()
	if p == nil {
		return
	}
	p.q.close()
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

// queue writes lines to the agent's stdin in order, without blocking the
// sender: the agent may be busy writing to us.
type queue struct {
	mu     sync.Mutex
	lines  [][]byte
	wake   chan struct{}
	closed bool
	w      io.WriteCloser
}

func newQueue(w io.WriteCloser) *queue {
	q := &queue{wake: make(chan struct{}, 1), w: w}
	go q.run()
	return q
}

func (q *queue) put(b []byte) {
	q.mu.Lock()
	if !q.closed {
		q.lines = append(q.lines, append(b, '\n'))
	}
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *queue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *queue) run() {
	for range q.wake {
		q.mu.Lock()
		lines, closed := q.lines, q.closed
		q.lines = nil
		q.mu.Unlock()
		for _, l := range lines {
			if _, err := q.w.Write(l); err != nil {
				break
			}
		}
		if closed {
			_ = q.w.Close()
			return
		}
	}
}
