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
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/internal/sandbox"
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

// idleTick is how often idle processes are looked for; probeIdle is how
// long the process that answered the desks' initialize, which runs no
// session, is kept. Variables for tests.
var (
	idleTick  = time.Minute
	probeIdle = 2 * time.Minute
)

// Agent is one configured agent and the sessions on it. By default each
// session runs in a process of its own (docs/dun-acp.md "MCP, mcpx and
// rules (as built)"), started with that session's environment; with
// "process": "shared" one process serves them all. Either way a process
// is started on first use, and a session whose process stopped (idle, or
// reloaded) is brought back on its next use.
type Agent struct {
	Name string
	// cfg is the agent's config: read it with config(). A detection
	// moves its Command and Args (setEntry) while readers run, so it is
	// replaced whole, never written in place.
	cfg   atomic.Pointer[AgentConfig]
	logf  func(string, ...any)
	logs  *logStore // its sessions' logs on disk (logs.go); nil keeps none
	files *fileHub  // answers the agent's fs/* (fsagent.go)
	// turnEnd is told a session's turn ended with nothing more to run;
	// procStopped, that a session's own process is gone (stopped or died).
	turnEnd     func(sid string)
	procStopped func(sid string)
	// sys is the gateway's task host, for the built-in "dun" MCP server
	// (sysmcp.go); nil: not offered.
	sys     *taskHub
	terms   *termHub      // answers its terminal/* (term.go)
	browser *browserHub   // the browser offered to its sessions (browsermcp.go)
	store   *mcpStore     // MCP servers and rules (mcpconfig.go); nil: none
	mcpx    *mcpxHub      // the mcpx socket (mcpx.go); nil: none
	tools   *toolsDir     // dunctl for agents' PATH (procenv.go)
	reg     agentRegistry // the gateway's other agents (agents.go, pin.go); nil: none
	// setupErr refuses a session's process in setup mode (setup.go); nil
	// never does.
	setupErr func() error

	// titles keeps dun_rename's titles (names.go); loopNote is a session's
	// loop as a note, nil for none (loops.go): what a session/load's replay
	// lacks. Either may be nil.
	titles   *titleStore
	loopNote func(sid string) msg
	loopStop func(sid string) bool // a desk's Stop loop (loops.go)
	// named says a session was given its name beside its turns
	// (nameBySideCall, names.go): the host's model is put now. Nil: no one.
	named func()
	// sideKick says session sid's side bar row changed (sidebar.go); nil:
	// nothing listens. It takes no agent's lock.
	sideKick func(sid string)
	// answering are the proposals whose request a client just answered,
	// until the answer is applied (proposalperm.go). Under mu.
	answering map[string]bool
	// askKick says a question now waits on the person (push.go); nil:
	// nothing listens. It takes no agent's lock.
	askKick func()
	// sessionAct answers a desk's archive, unarchive and delete; unarchive
	// clears an archive (a session/load opens it again); markOf is a
	// session's marks as a note, nil for none (archive.go).
	sessionAct func(c peer, m msg)
	unarchive  func(sid string)
	markOf     func(sid string) msg
	// sandboxes checks sessions' isolation sandboxes against the minimum
	// (sandboxes.go); nil: no gate.
	sandboxes *sandboxGate
	// blessed says whether the person blessed this agent for starting
	// without zero data retention, when it is not dun (externalagent.go);
	// nil: no check.
	blessed func(id string) bool

	mu sync.Mutex
	// gone: no longer found on the host (agents.go): its live sessions run
	// on; nothing new starts. label and version are its detection's.
	gone           bool
	label, version string
	// proc is the process that answered the desks' initialize: with
	// "shared", the one every session runs in; else one that runs no
	// session, kept a little for a request that names none.
	proc       *process
	procs      map[*process]bool // every process running
	ready      chan struct{}     // closed when initialize answered (or failed)
	initRes    json.RawMessage
	initErr    error
	initParams json.RawMessage // the first desk's initialize, for every process
	next       int64
	out        map[string]*outReq  // client requests waiting on the agent, by gateway id
	in         map[string]*inReq   // agent requests waiting on a desk, by gateway id
	sessions   map[string]*session // by the desk's session id
	peers      map[peer]bool
	stopIdle   chan struct{}
	// The idle stop's timings, read from the variables when made (tests).
	tick, idleOverride, probeLimit time.Duration
	nudgeAfter                     time.Duration // renameNudgeAfter (names.go)
	closed                         bool
}

type outReq struct {
	from   peer
	id     json.RawMessage // the desk's id
	method string
	sid    string
	cwd    string   // session/new's and session/load's
	mcp    string   // the browser MCP secret offered in it (browsermcp.go)
	init   chan msg // the gateway's own initialize
	proc   *process // the process it went to
	// restore is the session a session/load (to the agent) or a
	// session/new (a rebuild) brings back from its log.
	restore *session
	// wake is the session a session/load or session/new brings back on a
	// process of its own after its last one stopped (wake); why is what
	// its desks are told ("" nothing, for a load).
	wake    *session
	why     string
	setup   setup             // the servers and instructions it carried
	steer   []json.RawMessage // a _session/steering's message (steer.go)
	steerID string            // and the desk's id for it
	// steerLogged: the agent said it delivered before it answered (steer.go
	// onSteering): logged then, not again on the answer.
	steerLogged bool
	modeID      string // a session/set_mode's (forms.go settingAnswered)
	// forked: a session/load that follows a desk's session/fork on the
	// fork's process (forkSession); its answer is the fork's, with its id.
	forked bool
	// loosened is the person's confirmation a session/new or a sandbox
	// change took (sandbox.go): recorded once the agent answers.
	loosened *sandbox.Confirmed
	// profile is a session/new's work-style profile (workstyle.go), the
	// session's once the agent answers.
	profile string
	// outbox is a session/new's outbox setting (outboxtoggle.go), the
	// session's once the agent answers.
	outbox bool
	// dev is a session/new's device-made id (deviceid.go): desks know the
	// session by it whatever id the agent answers with.
	dev string
	// done, when set, takes the agent's answer (or the gateway's error
	// when the process exits first) in place of the usual handling: a
	// request the gateway makes of its own for a desk's (closeempty.go).
	// a.mu is held.
	done func(msg)
}

type inReq struct {
	agentID json.RawMessage
	sid     string
	proc    *process      // the process that asked
	m       msg           // as sent to desks, with the gateway id
	sentTo  map[peer]bool // the desks that have it (forms.go ask)
	// A form's id in the session's log, and its requested schema (which
	// fields are secret), for its outcome (forms.go).
	formID string
	schema json.RawMessage
	// answer takes a desk's answer to a question the gateway asks of its
	// own (askPerson: a loop's gate), in place of an agent; it is run on
	// its own goroutine.
	answer func(msg)
	// at is when it was asked: the Asks list's order (liveasks.go).
	at time.Time
	// proposal is the kept ask a request of the gateway's own stands for
	// (proposalperm.go): its answer is the person's answer on that ask.
	proposal string
	// pver is that proposal's version the request shows: a revision asks
	// anew, and the answer names the version shown (plansvc revise.go).
	pver int
}

type session struct {
	// pin is the install it started on (pin.go); nil: none kept (a log
	// from before pins, the shared process).
	pin      *agentPin
	id       string          // the desk's
	agentID  string          // the agent's, when it differs (process.sids)
	cwd      string          // its working directory: the root of its files
	info     json.RawMessage // session/new's result less sessionId: modes, models, config options
	log      []msg
	logSizes []int
	logBytes int
	// logSeqs parallels log: each entry's sequence number, from nextSeq at
	// its append (window.go). The window's pages are addressed by them.
	logSeqs   []int64
	nextSeq   int64    // the next entry's seq; 1 for a session begun now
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

	// proc is the process the session runs in; nil while it has none
	// (stopped idle, or reloading), when its next message wakes it.
	proc *process
	// waking: a process is being started and the session loaded or
	// rebuilt in it; loading: by session/load, whose replay the log
	// already has. pending is the desks' messages meanwhile.
	waking, loading bool
	pending         []queued
	// cfgEarly is the config options of a config_option_update that came
	// while a session/new or session/load opened s and was unanswered
	// (heldConfig): the answer's options are older, so these replace them
	// (opened, forms.go).
	cfgEarly json.RawMessage
	// What it was opened with: a change to its servers or instructions
	// reloads it (reloadIfChanged); reloadAfterTurn defers one past a
	// running turn.
	inlineHash, instrHash string
	reloadAfterTurn       bool
	// follow: its next process starts from the agent's install as it is
	// now, not the file it is pinned to, and pins it there: the gateway
	// moves it to a dun that changed (bridges.go).
	follow bool
	// movedTo is the install the gateway last moved it toward
	// (bridges.go): it is not moved toward that install again.
	movedTo installed
	// moveFailed is why its move to movedTo failed, while it goes back to
	// the file it is pinned to (wakeFailed); its desks are told it.
	moveFailed string
	// instrPending: the prompt route's instructions go before the next
	// prompt (its first, and after every reload or rebuild).
	instrPending bool
	// Messages from other sessions (msg.go): held for the turn's end (an
	// agent without steering), and waiting for the next prompt (no_wake).
	held, nextPrompt []json.RawMessage
	// Its name (names.go): title is the latest the agent or dun_rename
	// gave; fresh, a session/new through this gateway; nudged, the rename
	// nudge went (or never will); nudgeArmed, it waits to.
	title                     string
	fresh, nudged, nudgeArmed bool
	// profile is its work-style profile (workstyle.go), fixed when it
	// started: "" vanilla.
	profile string
	// outbox: the outbox is on for it (outboxtoggle.go), fixed when it
	// started.
	outbox bool
	// startedBy is the session that started it ("<agent>:<session>"), kept
	// in its log's header (logHeader.SpawnedBy): set from the gateway's own
	// client that made it (msgWaiter.startedBy), or from the log.
	startedBy string
	// The side bar's (sidebar.go): side is what its messages say of it,
	// seeded once from its log window (sideSeeded); kick says its row
	// changed (nil: nothing listens).
	side       sideTrack
	sideSeeded bool
	kick       func(sid string)
	// bg is what runs in it: its tool calls under way and its jobs
	// (bgtrack.go), for the Background section (background.go).
	bg bgTrack
}

type queued struct {
	c peer
	m msg
}

// restoring is a session/load in progress that brings a session back from
// its log.
type restoring struct {
	saved      *savedLog
	mcpServers json.RawMessage // the desk's, for a rebuild's session/new
	waiters    []waiter        // other desks' session/loads meanwhile
	win        int             // the asking desk's window request, 0 for the whole log
	// after is the record seq the load asked the agent to replay after
	// (saved.w), 0 for the whole conversation; the log then starts as the
	// saved entries up to its line (recordseq.go).
	after uint64
	// unwindowed: the asking desk asked no window and is held out of
	// the replay; restored sends it the log.
	unwindowed bool
}

type waiter struct {
	c   peer
	id  json.RawMessage
	win int // its own window request, 0 for the whole log
}

type process struct {
	cmd     *exec.Cmd
	q       *queue
	done    chan struct{} // closed once the process is gone and accounted for
	errDone chan struct{} // closed when its stderr is drained

	isReady bool // initialize answered or failed: initErr says which
	initErr error
	onReady []func(error)

	// sids maps the agent's session ids to the desk's.
	sids map[string]string
	// sess is the session a process of its own runs (nil before its
	// session/new answers, and for the shared and probe processes);
	// early holds the agent's notifications before that answer.
	sess  *session
	early []msg

	token   string       // its mcpx token ("" none)
	binding *mcpxBinding // what the token names
	termEnv []string     // the session's environment for its terminals
	rmDir   string       // an instructions file's folder, removed at exit
	instr   string       // the instructions it was started with (arg, env)

	stopping bool // stopped on purpose (idle, a reload, the gateway's close)
	last     time.Time

	exe     string // the file it runs
	version string // its initialize's agentInfo.version
	// file is exe as it was at the start (rowFile: the real path and its
	// size, mtime and inode): a detection's file that is not it is a newer
	// build (bridges.go).
	file string
}

func newAgent(name string, cfg AgentConfig, logf func(string, ...any)) *Agent {
	a := &Agent{
		Name: name, logf: logf,
		out: map[string]*outReq{}, in: map[string]*inReq{}, procs: map[*process]bool{},
		sessions: map[string]*session{}, peers: map[peer]bool{}, stopIdle: make(chan struct{}),
	}
	a.cfg.Store(&cfg)
	a.tick, a.idleOverride, a.probeLimit = idleTick, idleIn, probeIdle
	a.nudgeAfter = renameNudgeAfter
	go a.idleLoop()
	return a
}

// config is a snapshot of a's config, in any lock state: one per use, so
// its Command and Args go together.
func (a *Agent) config() AgentConfig { return *a.cfg.Load() }

func (a *Agent) gid() json.RawMessage {
	a.next++
	return rawString("g" + strconv.FormatInt(a.next, 10))
}

func idKey(id json.RawMessage) string { return string(id) }

// initialize starts the agent if it is not running and answers a desk's
// initialize. The agent is initialized once, with the first desk's client
// capabilities, files and terminals offered (the gateway answers them);
// every desk gets the agent's answer, with loadSession on, as
// the gateway can reattach any session it holds. Later processes (one per
// session) are initialized with the same.
func (a *Agent) initialize(ctx context.Context, c peer, params json.RawMessage) (json.RawMessage, error) {
	a.mu.Lock()
	a.peers[c] = true
	if a.gone && a.initRes == nil {
		// Nothing to start: the desk is answered so it can reach its
		// sessions, and each is told its install is gone (pin.go).
		a.mu.Unlock()
		b, _ := json.Marshal(map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true},
			"agentInfo": map[string]any{"name": a.Name}, "_meta": map[string]any{"dunacp/gone": true}})
		return b, nil
	}
	if a.initParams == nil {
		a.initParams = params
	}
	if a.ready == nil {
		ready := make(chan struct{})
		a.ready = ready
		a.initErr = nil
		p, err := a.spawn("", "", false)
		if err != nil {
			a.initErr = err
			close(ready)
			a.ready = nil
		} else {
			a.proc = p
			a.onReadyLocked(p, func(err error) {
				if err != nil {
					a.initErr = err
					if a.ready == ready {
						a.ready = nil
					}
				}
				close(ready)
			})
		}
		if err != nil {
			a.mu.Unlock()
			return nil, err
		}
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
	if a.initRes == nil {
		if a.initErr != nil {
			return nil, a.initErr
		}
		return nil, fmt.Errorf("agent %s did not start", a.Name)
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

// ClientVersion is the version the gateway gives as its clientInfo's
// (dun-acp's own; cmd/dun-acp sets it).
var ClientVersion = "dev"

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
	// With a version: ACP requires one, and an agent may drop a clientInfo
	// without (dun's SDK does, and then dund lists its client unnamed).
	p["clientInfo"], _ = json.Marshal(map[string]string{"name": "dun-acp", "title": "dun-acp gateway", "version": ClientVersion})
	b, _ := json.Marshal(p)
	return b
}

// spawn starts a process and sends it initialize; its answer is awaited
// in the background (onReadyLocked). For a session's own process (own),
// cwd is its folder and sid its id ("" for a new one): the process gets
// that session's environment. a.mu is held.
func (a *Agent) spawn(cwd, sid string, own bool) (*process, error) {
	return a.spawnExe(cwd, sid, own, "")
}

// spawnExe is spawn running exe ("" the agent's command): a pinned
// session's own file (pin.go).
func (a *Agent) spawnExe(cwd, sid string, own bool, exe string) (*process, error) {
	if a.closed {
		return nil, errors.New("the gateway is stopping")
	}
	if a.gone && exe == "" {
		return nil, a.pinErr("gone", agentPin{ID: a.Name}, "")
	}
	if a.setupErr != nil {
		if err := a.setupErr(); err != nil {
			return nil, err // setup mode starts no session (setup.go)
		}
	}
	p := &process{done: make(chan struct{}), errDone: make(chan struct{}), sids: map[string]string{}, last: time.Now()}
	cfg := a.config()
	args := cfg.Args
	env := cleanEnv(os.Environ())
	for k, v := range cfg.Env {
		env = append(env, k+"="+v)
	}
	if own {
		st := a.setupFor(sid, cwd)
		if a.mcpx != nil && !a.isDun() {
			p.token, _, p.binding = a.mcpx.grant(a.Name, cwd)
		}
		sock := ""
		if p.token != "" {
			sock = a.mcpx.listen()
		}
		args, env, p.rmDir = a.procCmd(cfg, p.token, sock, st.instr)
		p.termEnv = a.sessionEnv(p.token, sock)
		p.instr = st.instr
	}
	command := cfg.Command
	if exe != "" {
		command = exe
	}
	cmd := exec.Command(command, args...)
	cmd.Env = env
	p.exe = cmd.Path
	p.file = rowFile(cmd.Path)
	if own && cwd != "" {
		if fi, err := os.Stat(cwd); err == nil && fi.IsDir() {
			cmd.Dir = cwd
		}
	}
	p.cmd = cmd
	cleanup := func() {
		if a.mcpx != nil {
			a.mcpx.revoke(p.token)
		}
		if p.rmDir != "" {
			_ = os.RemoveAll(p.rmDir)
		}
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cleanup()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cleanup()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cleanup()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cleanup()
		return nil, fmt.Errorf("agent %s: %w", a.Name, err)
	}
	p.q = newQueue(stdin)
	a.procs[p] = true
	go func() {
		defer close(p.errDone)
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			a.logf("%s: %s", a.Name, sc.Text())
		}
	}()
	got := make(chan msg, 1)
	id := a.gid()
	a.out[idKey(id)] = &outReq{method: "initialize", init: got, proc: p}
	p.q.put(msg{f: fields{"jsonrpc": rawString("2.0"), "id": id, "method": rawString("initialize"), "params": gatewayInitParams(a.initParams)}}.bytes())
	go a.read(p, stdout)
	go func() {
		var res msg
		var err error
		select {
		case res = <-got:
			if e, ok := res.lookup("error"); ok {
				err = &startErr{plain: causeRefused, msg: fmt.Sprintf("agent %s refused initialize: %s", a.Name, e)}
			}
		case <-p.done:
			err = &startErr{plain: causeExited, msg: fmt.Sprintf("agent %s exited before answering initialize", a.Name)}
		case <-time.After(initTimeout):
			err = &startErr{plain: causeSilent, msg: fmt.Sprintf("agent %s did not answer initialize in %s", a.Name, initTimeout)}
		}
		if err != nil {
			_ = cmd.Process.Kill()
		} else if a.reg != nil {
			// Before p is ready: no look compares p with a detection
			// that has not taken p's version (bridges.go ranVersion).
			a.reg.ranVersion(a.Name, p.file, agentVersion(res.get("result")))
		}
		a.mu.Lock()
		if err == nil && a.initRes == nil {
			a.initRes = res.get("result")
		}
		if err == nil {
			p.version = agentVersion(res.get("result"))
		}
		a.procReady(p, err)
		a.mu.Unlock()
	}()
	return p, nil
}

// agentVersion is an initialize answer's agentInfo.version.
func agentVersion(res json.RawMessage) string {
	var r struct {
		Info struct {
			Version string `json:"version"`
		} `json:"agentInfo"`
	}
	_ = json.Unmarshal(res, &r)
	return r.Info.Version
}

// procReady settles p's initialize and runs what waited on it. a.mu is
// held.
func (a *Agent) procReady(p *process, err error) {
	if p.isReady {
		return
	}
	p.isReady, p.initErr = true, err
	fs := p.onReady
	p.onReady = nil
	for _, f := range fs {
		f(err)
	}
}

// onReadyLocked runs f (under a.mu) once p's initialize is settled: at
// once when it is.
func (a *Agent) onReadyLocked(p *process, f func(error)) {
	if p.isReady {
		f(p.initErr)
		return
	}
	p.onReady = append(p.onReady, f)
}

// procFor is the process a session (in cwd) runs in: a new one of its
// own, or the shared one (started when none runs). a.mu is held.
func (a *Agent) procFor(sid, cwd string) (*process, error) {
	return a.procForExe(sid, cwd, "")
}

// procForExe is procFor running exe for a session of its own (pin.go).
func (a *Agent) procForExe(sid, cwd, exe string) (*process, error) {
	if !a.shared() {
		return a.spawnExe(cwd, sid, true, exe)
	}
	if a.proc != nil && !a.proc.stopping {
		return a.proc, nil
	}
	p, err := a.spawn("", "", false)
	if err == nil {
		a.proc = p
	}
	return p, err
}

// read routes the agent's messages until its stdout closes.
func (a *Agent) read(p *process, r io.Reader) {
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if m, perr := parseMsg(line); perr == nil {
				a.fromAgent(p, m)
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

// exited fails what waited on the process. A process stopped on purpose
// leaves its sessions asleep, to be woken on their next use; one that
// died ends them (the desks are told; a session/load brings one back from
// its log).
func (a *Agent) exited(p *process) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.procs[p] {
		return
	}
	delete(a.procs, p)
	if a.mcpx != nil {
		a.mcpx.revoke(p.token)
	}
	if p.rmDir != "" {
		_ = os.RemoveAll(p.rmDir)
	}
	if !p.stopping {
		a.logf("%s: exited (%v)", a.Name, p.cmd.ProcessState)
	}
	if p.sess != nil && a.procStopped != nil {
		go a.procStopped(p.sess.id) // a task owner's slot goes back (tasks.go)
	}
	a.procReady(p, &startErr{plain: causeExited, msg: fmt.Sprintf("agent %s exited before answering initialize", a.Name)})
	if a.proc == p {
		a.proc = nil
		if a.shared() && !p.stopping && a.initRes != nil { // as before: the next initialize starts it again
			a.ready, a.initRes = nil, nil
		}
	}
	for k, o := range a.out {
		if o.proc != p {
			continue
		}
		delete(a.out, k)
		switch {
		case o.done != nil:
			o.done(errorResponse(o.id, codeInternal, "the agent exited"))
		case o.wake != nil:
			a.wakeFailed(o.wake, &startErr{plain: causeExited, msg: "the agent exited"})
		case o.from != nil:
			o.from.send(errorResponse(o.id, codeInternal, "the agent exited"))
		}
	}
	for k, r := range a.in {
		if r.proc == p {
			delete(a.in, k)
			a.settle(r, nil, msg{})
		}
	}
	for _, s := range a.sessions {
		if s.proc != p {
			continue
		}
		s.proc = nil
		if a.terms != nil {
			a.terms.sessionEnded(a.Name, s.id) // its terminals' ids were that process's
		}
		if p.stopping {
			continue // asleep: its next use wakes it
		}
		s.disk.close() // the file stays: a session/load rebuilds the session
		for _, c := range s.peers {
			c.send(notification(noteAgentExited, map[string]string{"sessionId": s.id}))
		}
		if s.restoring != nil {
			for _, w := range s.restoring.waiters {
				w.c.send(errorResponse(w.id, codeInternal, "the agent exited"))
			}
		}
		a.failPending(s, "the agent exited")
		delete(a.sessions, s.id)
	}
}

// send writes m to p; an error when p is gone.
func (a *Agent) send(p *process, m msg) error {
	if p == nil || !a.procs[p] {
		return errors.New("the agent is not running")
	}
	p.last = time.Now()
	p.q.put(m.bytes())
	return nil
}

func (a *Agent) sessionLocked(sid string) *session {
	s := a.sessions[sid]
	if s == nil {
		s = &session{id: sid, kick: a.sideKick}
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

// record keeps m in the session's log, in memory and on disk, encoded
// once.
func (s *session) record(m msg) {
	m = m.encoded()
	s.remember(m)
	s.persist(m.bytes())
	s.bg.apply(m, time.Now())
	if s.side.apply(m) {
		s.sideChanged()
	}
}

// sideChanged says the session's side bar row changed (sidebar.go).
func (s *session) sideChanged() {
	if s.kick != nil {
		s.kick(s.id)
	}
}

// remember keeps m, encoded, in the window in memory, tagged with its seq.
func (s *session) remember(m msg) {
	m = m.encoded()
	n := len(m.raw)
	s.log = append(s.log, m)
	s.logSizes = append(s.logSizes, n)
	if s.nextSeq == 0 {
		s.nextSeq = 1 // seqs are 1-based: 0 means "the newest window", below
	}
	s.logSeqs = append(s.logSeqs, s.nextSeq)
	s.nextSeq++
	s.logBytes += n
	for len(s.log) > maxLogEntries || (s.logBytes > maxLogBytes && len(s.log) > 1) {
		s.logBytes -= s.logSizes[0]
		s.log, s.logSizes, s.logSeqs = s.log[1:], s.logSizes[1:], s.logSeqs[1:]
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
	if m.isRequest() && m.method() == "session/load" && a.unarchive != nil {
		a.unarchive(m.sessionID()) // opening an archived session brings it back (archive.go)
	}
	if m.isRequest() && m.method() == "session/load" && a.restore(c, m) {
		return // brought back from its log (restore.go)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.fromClientLocked(c, m)
}

// sessionOf is the session a desk's message names, made as a stub for the
// shared process (whose agent may know it); nil when there is none.
func (a *Agent) sessionOf(sid string) *session {
	if s := a.sessions[sid]; s != nil {
		return s
	}
	if !a.shared() || a.proc == nil {
		return nil
	}
	s := a.sessionLocked(sid)
	s.proc = a.proc
	return s
}

// asleep reports whether s has no process to take a message now.
func (s *session) asleep() bool {
	return s.waking || (s.proc == nil && s.info != nil && s.restoring == nil)
}

func (a *Agent) fromClientLocked(c peer, m msg) {
	switch {
	case m.isResponse():
		a.fromDesk(c, m) // forms.go
		return
	case m.isNotification():
		sid := m.sessionID()
		if sid == "" {
			_ = a.send(a.proc, m)
			return
		}
		s := a.sessionOf(sid)
		if s == nil {
			return
		}
		s.attach(c)
		if s.asleep() {
			// A plain cancel: nothing of this process runs to cancel. The
			// person's Stop (_meta["dun/stopTurn"]) is for dun's engine,
			// which runs on while the process sleeps (an idle stop, a task
			// owner's yield): woken, its new process ends the turn (Carl
			// 2026-12-17: a dunctl ask ran on under Stop).
			if m.method() != "session/cancel" || stopTurnAsked(m) {
				s.pending = append(s.pending, queued{c, m})
				a.wake(s, "")
			}
			return
		}
		_ = a.send(s.proc, s.toAgentSid(m))
		return
	case !m.isRequest():
		return
	}
	method, sid := m.method(), m.sessionID()
	if method == "session/new" && !a.checkDeviceSid(c, m) { // deviceid.go
		return
	}
	if method == "session/load" {
		if s := a.sessions[sid]; s != nil && s.info != nil {
			if accept, _ := loadOverride(m); accept && s.proc == nil {
				s.pin = nil // its next process pins it as the install is now
			}
			a.reattach(c, s, m)
			return
		}
	}
	if method == "session/close" {
		a.closeSession(c, m, sid)
		return
	}
	if method == methodCloseEmpty { // closeempty.go
		a.closeEmpty(c, m, sid)
		return
	}
	if method == methodLeaveSession {
		a.leaveSession(c, m, sid)
		return
	}
	if method == methodSessionWindow {
		a.sessionWindow(c, m) // window.go: a page of the session's log
		return
	}
	if (method == methodArchive || method == methodUnarchive || method == methodDelete || method == methodRestartEngine || method == methodStopEngine ||
		method == methodDownstream || method == methodStopAllGw) && a.sessionAct != nil {
		a.sessionAct(c, m) // archive.go; on its own goroutine
		return
	}
	if method == methodLoopStop && a.loopStop != nil { // loops.go
		id := m.get("id")
		go func() { c.send(response(id, map[string]bool{"stopped": a.loopStop(sid)})) }() // it takes a.mu
		return
	}
	if method == "session/fork" && sid != "" && a.sessions[sid] == nil && !a.shared() {
		a.forkSession(c, m) // listed.go: a session another client may have open
		return
	}
	var p *process
	var loosened *sandbox.Confirmed
	if sid != "" {
		s := a.sessionOf(sid)
		if s == nil && method == "session/load" {
			a.loadSession(c, m) // one the agent itself may know
			return
		}
		if s == nil {
			c.send(errorResponse(m.get("id"), codeInvalidParams, "no session "+sid+" on "+a.Name+" (session/load brings back one with a log)"))
			return
		}
		s.attach(c)
		if s.asleep() {
			s.pending = append(s.pending, queued{c, m})
			a.wake(s, "")
			return
		}
		if method == "session/set_config_option" {
			var ok bool
			if m, loosened, ok = a.gateSandbox(c, m, s); !ok { // sandbox.go
				return
			}
		}
		if method == "session/prompt" {
			m = withHeld(s, m)                                  // msg.go
			m = a.withNotices(s, m)                             // tasks.go: the plan's notices that waited for this prompt
			key := strconv.FormatInt(time.Now().UnixNano(), 36) // names the prompt's lines (recordseq.go promptKey)
			m = withPromptKey(m, key)
			a.notePrompt(c, s, m, key)
			m = a.withContext(s, m)
			m = a.withInstructions(s, m)
		}
		m = s.toAgentSid(m)
		p = s.proc
	} else if method == "session/new" && !a.shared() {
		if !a.gateAgentData(c, m) { // externalagent.go
			return
		}
		m, conf, ok := a.gateSandbox(c, m, nil) // sandbox.go
		if ok && a.gateProfile(c, m) {
			a.newSession(c, m, conf)
		}
		return
	} else {
		if method == "session/new" {
			if !a.gateAgentData(c, m) { // externalagent.go
				return
			}
			var ok bool
			if m, loosened, ok = a.gateSandbox(c, m, nil); !ok || !a.gateProfile(c, m) {
				return
			}
		}
		if a.proc == nil {
			var err error
			if a.proc, err = a.spawn("", "", false); err != nil {
				c.send(errResponse(m.get("id"), err))
				return
			}
		}
		p = a.proc
	}
	var mcp string
	var st setup
	if method == "session/new" || method == "session/load" {
		cwd := paramCwd(m)
		if s := a.sessions[sid]; s != nil && s.cwd != "" {
			cwd = s.cwd
		}
		if sid == "" {
			m = a.withOutboxMeta(m, a.outboxFor("", m)) // outboxtoggle.go
		}
		st = a.setupFor(sid, cwd)
		if sid == "" {
			st = a.withProfile(st, a.profileFor("", m)) // workstyle.go
		}
		m = a.offerSetup(m, st)
		m, mcp = a.offerBrowser(m, sid)
	}
	id := a.gid()
	o := &outReq{from: c, id: m.get("id"), method: method, sid: sid, cwd: paramCwd(m), mcp: mcp, proc: p, setup: st, loosened: loosened}
	if method == "session/new" {
		o.profile = a.profileFor("", m)
		o.outbox = a.outboxFor("", m)
		o.dev = deviceSidOf(m)
	}
	if method == methodSteering && sid != "" {
		o.steer, o.steerID = steeringBlocks(m.get("params")), steeringID(m.get("params"))
	}
	if method == "session/set_mode" {
		o.modeID = modeOf(m)
	}
	if p == nil {
		c.send(errorResponse(m.get("id"), codeInternal, "the agent is not running"))
		return
	}
	send := func() {
		a.out[idKey(id)] = o
		if err := a.send(p, m.withID(id)); err != nil {
			delete(a.out, idKey(id))
			c.send(errorResponse(m.get("id"), codeInternal, err.Error()))
		}
	}
	if p.isReady {
		send()
		return
	}
	a.onReadyLocked(p, func(err error) {
		if err != nil {
			c.send(errorResponse(m.get("id"), codeInternal, err.Error()))
			return
		}
		send()
	})
}

// newSession starts a process of its own for a desk's session/new, with
// the session's environment, and asks it for the session.
func (a *Agent) newSession(c peer, m msg, loosened *sandbox.Confirmed) {
	cwd := paramCwd(m)
	p, err := a.spawn(cwd, "", true)
	if err != nil {
		c.send(errResponse(m.get("id"), err))
		return
	}
	a.onReadyLocked(p, func(err error) {
		if err != nil {
			c.send(errorResponse(m.get("id"), codeInternal, err.Error()))
			return
		}
		prof := a.profileFor("", m) // workstyle.go
		ob := a.outboxFor("", m)    // outboxtoggle.go
		st := a.withProfile(a.setupFor("", cwd), prof)
		nm := a.offerSetup(a.withOutboxMeta(m, ob), st)
		nm, mcp := a.offerBrowser(nm, "")
		id := a.gid()
		a.out[idKey(id)] = &outReq{from: c, id: m.get("id"), method: "session/new", cwd: cwd, mcp: mcp, proc: p, setup: st, loosened: loosened, profile: prof, outbox: ob, dev: deviceSidOf(m)}
		if err := a.send(p, nm.withID(id)); err != nil {
			delete(a.out, idKey(id))
			c.send(errorResponse(m.get("id"), codeInternal, err.Error()))
		}
	})
}

// loadSession starts a process of its own for a desk's session/load of a
// session the gateway holds no log of (the agent may know it: dun's are
// dund's), and asks it to load it there.
func (a *Agent) loadSession(c peer, m msg) {
	sid, cwd := m.sessionID(), paramCwd(m)
	p, err := a.spawn(cwd, sid, true)
	if err != nil {
		c.send(errResponse(m.get("id"), err))
		return
	}
	p.sids[sid] = sid
	a.onReadyLocked(p, func(err error) {
		if err != nil {
			c.send(errorResponse(m.get("id"), codeInternal, err.Error()))
			return
		}
		st := a.setupFor(sid, cwd)
		lm := a.offerSetup(m, st)
		lm, mcp := a.offerBrowser(lm, sid)
		id := a.gid()
		a.out[idKey(id)] = &outReq{from: c, id: m.get("id"), method: "session/load", sid: sid, cwd: cwd, mcp: mcp, proc: p, setup: st}
		if err := a.send(p, lm.withID(id)); err != nil {
			delete(a.out, idKey(id))
			c.send(errorResponse(m.get("id"), codeInternal, err.Error()))
		}
	})
}

// forkSession starts a process of its own for a desk's session/fork of a
// session the gateway does not hold (an agent's listed session, which
// another client may have open), asks it for the fork, and then to load the
// fork, so the desk gets the conversation so far (session/fork replays
// nothing). The desk is answered with the load's result and the fork's id.
func (a *Agent) forkSession(c peer, m msg) {
	cwd := paramCwd(m)
	p, err := a.spawn(cwd, "", true)
	if err != nil {
		c.send(errResponse(m.get("id"), err))
		return
	}
	a.onReadyLocked(p, func(err error) {
		if err != nil {
			c.send(errorResponse(m.get("id"), codeInternal, err.Error()))
			return
		}
		st := a.setupFor("", cwd)
		fm := a.offerSetup(m, st)
		fm, mcp := a.offerBrowser(fm, "")
		id := a.gid()
		a.out[idKey(id)] = &outReq{from: c, id: m.get("id"), method: "session/fork", cwd: cwd, mcp: mcp, proc: p, setup: st}
		if err := a.send(p, fm.withID(id)); err != nil {
			delete(a.out, idKey(id))
			c.send(errorResponse(m.get("id"), codeInternal, err.Error()))
		}
	})
}

// forked takes the agent's answer to a desk's session/fork: the fork is
// loaded on the same process (forkSession), or the desk told it failed.
func (a *Agent) forked(o *outReq, m msg) {
	sid := ""
	if _, failed := m.lookup("error"); !failed {
		sid = m.sessionID()
	}
	if sid == "" {
		if o.proc != nil && o.proc != a.proc && o.proc.sess == nil {
			a.stopProc(o.proc)
		}
		if o.from != nil && a.peers[o.from] {
			o.from.send(m.withID(o.id))
		}
		return
	}
	o.proc.sids[sid] = sid
	lm := msg{f: fields{"jsonrpc": rawString("2.0"), "method": rawString("session/load")}}
	lm.f["params"], _ = json.Marshal(map[string]any{"sessionId": sid, "cwd": o.cwd, "mcpServers": []any{}})
	id := a.gid()
	a.out[idKey(id)] = &outReq{from: o.from, id: o.id, method: "session/load", sid: sid, cwd: o.cwd, proc: o.proc, setup: o.setup, forked: true}
	if err := a.send(o.proc, lm.withID(id)); err != nil {
		delete(a.out, idKey(id))
		if o.from != nil && a.peers[o.from] {
			o.from.send(errorResponse(o.id, codeInternal, err.Error()))
		}
	}
}

// withResultSessionID is m with result.sessionId set to sid.
func withResultSessionID(m msg, sid string) msg {
	var r map[string]json.RawMessage
	if json.Unmarshal(m.get("result"), &r) != nil || r == nil {
		r = map[string]json.RawMessage{}
	}
	r["sessionId"], _ = json.Marshal(sid)
	out := m.withID(m.get("id"))
	out.f["result"], _ = json.Marshal(r)
	return out
}

// notePrompt records a prompt in the session's log as the user's message,
// as session/load would replay it, and tells the session's other desks.
// Each chunk carries the prompt's key (promptKey), by which a tombstone
// finds it.
func (a *Agent) notePrompt(c peer, s *session, m msg, key string) {
	var p struct {
		Prompt []json.RawMessage `json:"prompt"`
	}
	_ = json.Unmarshal(m.get("params"), &p)
	for _, block := range p.Prompt {
		u := notification("session/update", map[string]any{
			"sessionId": s.id,
			"update":    map[string]any{"sessionUpdate": "user_message_chunk", "content": block, "_meta": map[string]string{promptKey: key}},
		})
		s.record(u)
		s.broadcast(u, c)
	}
	s.prompting = true
	s.broadcast(notification(notePromptStarted, map[string]string{"sessionId": s.id}), c)
	s.sideChanged()
}

// withInstructions puts the session's instructions before a prompt's
// blocks when its agent's route is the prompt, on its first prompt and
// the first after a reload or rebuild. The log has the person's prompt
// as sent (notePrompt), so no desk shows them.
func (a *Agent) withInstructions(s *session, m msg) msg {
	if !s.instrPending {
		return m
	}
	s.instrPending = false
	if a.route().Route != "prompt" {
		return m
	}
	text := a.setupFor(s.id, s.cwd).instr
	if text == "" {
		return m
	}
	var p map[string]json.RawMessage
	if json.Unmarshal(m.get("params"), &p) != nil || p == nil {
		return m
	}
	var blocks []json.RawMessage
	_ = json.Unmarshal(p["prompt"], &blocks)
	if slashPrompt(blocks) {
		s.instrPending = true // the instructions wait for the first real prompt: a slash command is control, not conversation (procenv.go)
		return m
	}
	p["prompt"], _ = json.Marshal(append([]json.RawMessage{instrBlock(text)}, blocks...))
	out := m.withID(m.get("id"))
	out.f["params"], _ = json.Marshal(p)
	return out
}

// reattach answers session/load for a session the gateway holds: the desk
// gets the log, then the answer, then any question still waiting on a desk.
// A load whose _meta asks for a window ({"_dun/window": n}, window.go) gets
// the newest window's snapshot and entries instead of the whole replay, so a
// long session loads in one window and pages the rest.
func (a *Agent) reattach(c peer, s *session, m msg) {
	id := m.get("id")
	s.attach(c)
	if w := windowMeta(m); w > 0 {
		a.sendWindow(c, s, w)
		c.send(msg{f: fields{"jsonrpc": rawString("2.0"), "id": id, "result": s.info}})
	} else {
		for _, e := range s.log {
			c.send(e)
		}
		if s.prompting {
			c.send(notification(notePromptStarted, map[string]string{"sessionId": s.id}))
		}
		c.send(msg{f: fields{"jsonrpc": rawString("2.0"), "id": id, "result": s.info}})
	}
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

// fromAgent routes one message from the agent's process p.
func (a *Agent) fromAgent(p *process, m msg) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p.last = time.Now()
	if sid := m.sessionID(); sid != "" {
		if d, ok := p.sids[sid]; ok {
			if d != sid {
				m = m.withSessionID(d) // desks know it by their id
			}
		} else if p.sess != nil && !m.isResponse() { // a response's is a new id, for answered to map
			m = m.withSessionID(p.sess.id) // a process of its own runs one session
		} else if p != a.proc && m.isNotification() {
			p.early = append(p.early, m) // before its session/new answered
			return
		}
	}
	switch {
	case m.isResponse():
		o := a.out[idKey(m.get("id"))]
		if o == nil {
			return
		}
		delete(a.out, idKey(m.get("id")))
		if o.init != nil {
			o.init <- m
			return
		}
		if o.done != nil {
			o.done(m)
			return
		}
		a.answered(o, m)
	case m.isNotification():
		a.agentNote(p, m)
	case m.isRequest():
		if a.fsRequest(p, m) || a.termRequest(p, m) || a.selfAllowed(p, m) {
			return
		}
		id := a.gid()
		if m.method() == methodPermission {
			m = stripProposalMeta(m) // only the gateway's request is a proposal's (proposalperm.go)
		}
		r := &inReq{agentID: m.get("id"), sid: m.sessionID(), proc: p, m: m.withID(id), at: time.Now()}
		a.in[idKey(id)] = r
		a.noteAsked(r) // forms.go: a form, in the session's log
		a.ask(r)
	}
}

// agentNote routes one notification of p's, its session id the desk's.
func (a *Agent) agentNote(p *process, m msg) {
	if m.method() == methodCancelRequest && a.agentCancels(p, m) {
		return // forms.go: withdrawn from the desks
	}
	sid := m.sessionID()
	if sid == "" {
		for c := range a.peers {
			c.send(m)
		}
		return
	}
	s := a.sessions[sid]
	if s == nil {
		if p != a.proc {
			if p.sess == nil {
				// A session/load's replay of a session the gateway held no
				// log of (a dund session: dun streams it before it
				// answers): adopt delivers it once the answer makes the
				// session.
				p.early = append(p.early, m)
			}
			return
		}
		s = a.sessionLocked(sid) // the shared process's, before its session/new answered
		s.proc = p
	}
	if s.heldConfig(m) {
		return // forms.go: the open's answer applies it
	}
	if s.loading && m.method() == "session/update" && !orphanEnd(m) {
		return // a wake's session/load replays what the log has
	}
	if m.method() == noteSteering {
		a.onSteering(s, m) // steer.go
		return
	}
	if m.method() == noteProposalEdit {
		s.broadcast(m, nil) // a proposal's edit: live only, never logged
		return
	}
	if m.method() == "session/update" {
		s.configUpdated(m)    // forms.go
		m = a.noteTitle(s, m) // names.go
	}
	m = m.encoded() // a hook's copy: once, for the log and every desk
	s.record(m)
	s.broadcast(m, nil)
}

// replayExtras records and sends what a session/load's replay lacks: the
// gateway's own title of the session, its loop and its marks. a.mu is held.
func (a *Agent) replayExtras(s *session) {
	ms := a.gatewayTitle(s.id) // names.go
	if a.loopNote != nil {
		if n := a.loopNote(s.id); !n.isNil() {
			ms = append(ms, n)
		}
	}
	if a.markOf != nil {
		if n := a.markOf(s.id); !n.isNil() {
			ms = append(ms, n) // archive.go: a review's mark
		}
	}
	for _, m := range ms {
		if t, ok := titleOfUpdate(m); ok {
			s.title = t
		}
		s.record(m)
		s.broadcast(m, nil)
	}
}

// answered sends the agent's response to the desk that asked, and keeps
// what the session's later desks need.
func (a *Agent) answered(o *outReq, m msg) {
	_, failed := m.lookup("error")
	if o.restore != nil {
		a.restored(o, m) // restore.go
		return
	}
	if o.wake != nil {
		a.woke(o, m)
		return
	}
	if o.method == "session/new" && !failed {
		if as := m.sessionID(); as != "" {
			if d := a.deviceSid(o.proc, as, o.dev); d != as {
				m = m.withSessionID(d)
			}
		}
	}
	if (o.method == "session/new" || o.method == "session/load") && failed && o.proc != nil && o.proc != a.proc && o.proc.sess == nil {
		a.stopProc(o.proc) // its own process, for a session that did not start
	}
	if o.mcp != "" {
		a.browser.bindMCP(o.mcp, a.Name, o.sid, m.sessionID(), failed)
	}
	if o.method == "session/fork" {
		a.forked(o, m)
		return
	}
	a.settingAnswered(o, m) // forms.go
	if o.loosened != nil && a.sandboxes != nil && !failed {
		sid := o.sid
		if sid == "" {
			sid = m.sessionID()
		}
		a.sandboxes.record(*o.loosened, sid) // sandbox.go
	}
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
		s.opened(m.get("result")) // forms.go
		if o.cwd != "" {
			s.cwd = o.cwd
		}
		if o.proc != nil {
			s.proc = o.proc
		}
		s.inlineHash, s.instrHash = o.setup.inlineHash, hashOf(o.setup.instr)
		if o.method == "session/new" {
			s.instrPending = true
			s.fresh = true // names.go: its first turn's end may nudge it
			s.profile = o.profile
			s.outbox = o.outbox
			if w, ok := o.from.(*msgWaiter); ok && w.startedBy != "" {
				s.startedBy = w.startedBy // projectsrun.go startPromptedBy
			}
		}
		if s.pin == nil {
			s.pin = a.pinOf(o.proc) // pin.go
		}
		if a.peers[o.from] {
			s.attach(o.from)
		}
		// A question the agent raised while the session attached (its open
		// ask, on the subscribe's turn_state) came before the gateway held
		// the session: it reached no desk (ask). Now it goes to the desk
		// that attached; one it has is not sent again.
		for _, r := range a.in {
			if r.sid == sid {
				a.ask(r)
			}
		}
		a.startLog(s) // logs.go; a session/load's replay is its log from here
		a.adopt(o.proc, s)
		if o.method == "session/load" {
			a.replayExtras(s)
		}
	case "session/prompt":
		if s := a.sessions[o.sid]; s != nil {
			s.prompting = false
			var res struct {
				StopReason string `json:"stopReason"`
			}
			_ = json.Unmarshal(m.get("result"), &res)
			done := map[string]any{"sessionId": o.sid, "stopReason": res.StopReason}
			if failed {
				done["error"] = m.get("error")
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
	if o.forked {
		m = withResultSessionID(m, o.sid) // the fork's answer: its id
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
			s.sideChanged()
		}
		if s := a.sessions[o.sid]; s != nil && !s.prompting && s.reloadAfterTurn {
			s.reloadAfterTurn = false
			a.reload(s)
		}
		if s := a.sessions[o.sid]; s != nil {
			a.flushHeld(s) // msg.go
			if !s.prompting && a.turnEnd != nil {
				go a.turnEnd(o.sid) // a teardown's turn ended (projectsrun.go)
			}
		}
	}
}

// adopt makes s the session of p, a process of its own: its token names
// s from now on, and what it sent before the answer is s's.
func (a *Agent) adopt(p *process, s *session) {
	if p == nil || p == a.proc && a.shared() {
		return
	}
	if p.sess == nil && p != a.proc {
		p.sess = s
	}
	if a.mcpx != nil && p.token != "" {
		a.mcpx.bind(p.token, p.binding, s.id, s.cwd)
	}
	early := p.early
	p.early = nil
	for _, m := range early {
		a.agentNote(p, m.withSessionID(s.id))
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
		kept := s.pending[:0]
		for _, q := range s.pending {
			if q.c != c {
				kept = append(kept, q)
			}
		}
		s.pending = kept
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

// stopProc stops p on purpose: its sessions sleep, and their next use
// starts another. a.mu is held.
func (a *Agent) stopProc(p *process) {
	if p == nil || p.stopping {
		return
	}
	p.stopping = true
	for _, s := range a.sessions {
		if s.proc == p {
			s.proc = nil
		}
	}
	if a.proc == p {
		a.proc = nil
	}
	p.q.close()
	go func() {
		select {
		case <-p.done:
		case <-time.After(3 * time.Second):
			_ = p.cmd.Process.Kill()
		}
	}()
}

// Stop ends the agent's processes.
func (a *Agent) Stop() {
	a.mu.Lock()
	if !a.closed {
		a.closed = true
		close(a.stopIdle)
	}
	var ps []*process
	for p := range a.procs {
		p.stopping = true
		ps = append(ps, p)
	}
	a.mu.Unlock()
	for _, p := range ps {
		p.q.close()
	}
	for _, p := range ps {
		select {
		case <-p.done:
		case <-time.After(3 * time.Second):
			_ = p.cmd.Process.Kill()
			<-p.done
		}
	}
}

// running is how many processes the agent runs.
func (a *Agent) running() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.procs)
}

// idleAfter is how long a session's process may sit idle; 0 never.
func (a *Agent) idleAfter() time.Duration {
	switch m := a.config().IdleMinutes; {
	case m < 0:
		return 0
	case m == 0:
		return DefaultIdleMinutes * time.Minute
	default:
		return time.Duration(m) * time.Minute
	}
}

// idleIn overrides idleAfter in tests.
var idleIn time.Duration

func (a *Agent) idleLoop() {
	t := time.NewTicker(a.tick)
	defer t.Stop()
	for {
		select {
		case <-a.stopIdle:
			return
		case <-t.C:
			a.stopIdleProcs()
		}
	}
}

// stopIdleProcs stops every process with nothing going on for long
// enough: no turn, no request either way, no desk message waiting.
func (a *Agent) stopIdleProcs() {
	a.mu.Lock()
	defer a.mu.Unlock()
	idle := a.idleAfter()
	if a.idleOverride > 0 {
		idle = a.idleOverride
	}
	if idle == 0 {
		return
	}
	busy := map[*process]bool{}
	for _, o := range a.out {
		busy[o.proc] = true
	}
	for _, r := range a.in {
		busy[r.proc] = true
	}
	for _, s := range a.sessions {
		if s.prompting || s.waking || len(s.pending) > 0 || s.restoring != nil {
			busy[s.proc] = true
		}
	}
	for p := range a.procs {
		if busy[p] || p.stopping || !p.isReady {
			continue
		}
		limit := idle
		if p == a.proc && !a.shared() {
			limit = min(idle, a.probeLimit)
		}
		if time.Since(p.last) >= limit {
			a.stopProc(p)
		}
	}
}

// wake brings s back on a process (its own, or the shared one) after its
// last one stopped: session/load when the agent loads sessions, whose
// replay is dropped (the log has it), else a rebuild from the log. why is
// what its desks are told ("" for an idle wake by load: nothing). a.mu is
// held.
func (a *Agent) wake(s *session, why string) {
	if s.waking {
		return
	}
	s.waking = true
	exe, err := "", error(nil) // following: the agent's command (bridges.go)
	if !s.follow {
		exe, err = a.pinExe(s.pin) // pin.go: the file it started on
	}
	if err != nil {
		a.wakeFailed(s, err)
		return
	}
	p, err := a.procForExe(s.id, s.cwd, exe)
	if err != nil {
		a.wakeFailed(s, err)
		return
	}
	s.proc = nil
	a.onReadyLocked(p, func(err error) {
		if err != nil {
			a.wakeFailed(s, err)
			return
		}
		if a.sessions[s.id] != s {
			if p != a.proc {
				a.stopProc(p)
			}
			return
		}
		if err := a.pinCheck(s.pin, p); err != nil && !s.follow {
			if p != a.proc {
				a.stopProc(p)
			}
			a.wakeFailed(s, err)
			return
		}
		if agentLoads(a.initRes) {
			a.wakeLoad(p, s, why)
		} else {
			a.wakeRebuild(p, s, why)
		}
	})
}

func (a *Agent) wakeLoad(p *process, s *session, why string) {
	as := s.agentID
	if as == "" {
		as = s.id
	}
	p.sids[as] = s.id
	if p != a.proc {
		p.sess = s
	}
	s.loading = true
	lm := msg{f: fields{"jsonrpc": rawString("2.0"), "method": rawString("session/load")}}
	lm.f["params"], _ = json.Marshal(map[string]any{"sessionId": as, "cwd": s.cwd, "mcpServers": []any{}})
	st := a.setupFor(s.id, s.cwd)
	lm = a.offerSetup(lm, st)
	lm, mcp := a.offerBrowser(lm, s.id)
	id := a.gid()
	a.out[idKey(id)] = &outReq{method: "session/load", sid: s.id, cwd: s.cwd, mcp: mcp, proc: p, wake: s, why: why, setup: st}
	if err := a.send(p, lm.withID(id)); err != nil {
		delete(a.out, idKey(id))
		a.wakeFailed(s, err)
	}
}

func (a *Agent) wakeRebuild(p *process, s *session, why string) {
	s.loading = false
	if p != a.proc {
		p.sess = s
	}
	nm := msg{f: fields{"jsonrpc": rawString("2.0"), "method": rawString("session/new")}}
	nm.f["params"], _ = json.Marshal(map[string]any{"cwd": s.cwd, "mcpServers": []any{}})
	st := a.setupFor(s.id, s.cwd)
	nm = a.offerSetup(nm, st)
	nm, mcp := a.offerBrowser(nm, s.id)
	id := a.gid()
	a.out[idKey(id)] = &outReq{method: "session/new", sid: s.id, cwd: s.cwd, mcp: mcp, proc: p, wake: s, why: why, setup: st}
	if err := a.send(p, nm.withID(id)); err != nil {
		delete(a.out, idKey(id))
		a.wakeFailed(s, err)
	}
}

// What a woken session's desks are told.
const (
	msgWokeRebuilt = "Rebuilt from the gateway's log: the agent's process had stopped while idle, and a new one was given the earlier conversation."
	msgReloadedFor = "The session's servers or instructions changed: "
	// whyFollow is a wake that moves the session to its agent's new build
	// (bridges.go); msgFollowed what its desks are told.
	whyFollow   = "follow"
	msgFollowed = "dun was updated: the session moved to "
	// whyMoveFailed is the wake on the pinned file after a move failed.
	whyMoveFailed = "move failed"
)

// movedBack is a session's note after its move to version failed (why)
// and it went on on p, the build it ran.
func movedBack(version, why string, p *process) string {
	return fmt.Sprintf("dun was updated to %s, but the session could not start on it (%s): it went back to %s.", verOr(version), why, followedTo(p))
}

// woke takes the agent's answer to a wake's session/load or session/new.
func (a *Agent) woke(o *outReq, m msg) {
	s, p := o.wake, o.proc
	_, failed := m.lookup("error")
	if o.mcp != "" {
		a.browser.bindMCP(o.mcp, a.Name, s.id, s.id, failed)
	}
	if a.sessions[s.id] != s {
		if p != a.proc {
			a.stopProc(p)
		}
		return
	}
	if failed {
		if o.method == "session/load" {
			a.logf("dun-acp: %s: session/load %s failed (%s); rebuilding it from the log", a.Name, s.id, m.get("error"))
			a.wakeRebuild(p, s, o.why)
			return
		}
		if p != a.proc {
			a.stopProc(p)
		}
		a.wakeFailed(s, &startErr{plain: causeRefused, msg: fmt.Sprintf("the agent did not start the session again: %s", m.get("error"))})
		return
	}
	note := ""
	if o.method == "session/new" {
		as := m.sessionID()
		if s.agentID != "" {
			delete(p.sids, s.agentID)
		}
		s.agentID = ""
		if as != "" && as != s.id {
			s.agentID = as
		}
		if as != "" {
			p.sids[as] = s.id
		}
		s.context = transcript(s.log)
		note = msgWokeRebuilt
		if o.why == whyFollow {
			note = msgFollowed + followedTo(p) + ", and was given the earlier conversation."
		} else if o.why == whyMoveFailed {
			note = movedBack(s.movedTo.version, s.moveFailed, p)
		} else if o.why != "" {
			note = msgReloadedFor + "the agent was restarted and given the earlier conversation."
		}
	} else if o.why == whyFollow {
		note = msgFollowed + followedTo(p) + "."
	} else if o.why == whyMoveFailed {
		note = movedBack(s.movedTo.version, s.moveFailed, p)
	} else if o.why != "" {
		note = msgReloadedFor + "the agent reloaded the session with them."
	}
	// The new bridge's config options replace the session's, and its desks
	// get them: the menu a desk shows is the list the session takes.
	cfg := s.opened(m.get("result")) // forms.go
	s.proc, s.waking, s.loading = p, false, false
	s.moveFailed = ""
	s.inlineHash, s.instrHash = o.setup.inlineHash, hashOf(o.setup.instr)
	s.instrPending = true
	a.adopt(p, s)
	repin := s.pin == nil && a.pinOf(p) != nil
	if s.follow {
		// Moved to the install as it is now: pinned there (bridges.go).
		s.follow = false
		if now := a.pinOf(p); now != nil && (s.pin == nil || *s.pin != *now) {
			repin = true
		}
	}
	if repin {
		s.pin = a.pinOf(p) // accepted as the install is now (pin.go)
	}
	if o.method == "session/new" || repin {
		a.startLog(s) // the header has the agent's new id, and the pin
	}
	if note != "" {
		how := "reloaded"
		if o.method == "session/new" {
			how = "rebuilt"
		}
		n := notification(noteSessionRestored, map[string]string{"sessionId": s.id, "how": how, "message": note})
		s.record(n)
		s.broadcast(n, nil)
	}
	if cfg != nil {
		a.configChanged(s, cfg) // forms.go; before a pick that waited for the wake
	}
	pending := s.pending
	s.pending = nil
	for _, q := range pending {
		if a.peers[q.c] {
			a.fromClientLocked(q.c, q.m)
		}
	}
}

// wakeFailed answers what waited on a wake with err. A move to the
// agent's new build that failed (its process exited, refused the session,
// or did not answer initialize) goes back once to the file the session is
// pinned to, what waited on it kept for that wake (bridges.go "A move
// that fails goes back"). a.mu is held.
func (a *Agent) wakeFailed(s *session, err error) {
	s.waking, s.loading = false, false
	s.cfgEarly = nil
	if s.follow && !a.closed && a.sessions[s.id] == s {
		s.follow = false // once: the pin's wake that fails is answered below
		s.moveFailed = moveCause(err)
		a.logf("dun-acp: %s: session %s could not start on %s (%v); it goes back to the build it ran", a.Name, s.id, verOr(s.movedTo.version), err)
		a.wake(s, whyMoveFailed)
		return
	}
	if s.moveFailed != "" {
		err = afterFailedMove(s, err) // bridges.go: the move's failure first
		s.moveFailed = ""
	}
	a.logf("dun-acp: %s: session %s could not be brought back: %v", a.Name, s.id, err)
	a.failPendingErr(s, err)
}

func (a *Agent) failPending(s *session, why string) {
	a.failPendingErr(s, errors.New(why))
}

// failPendingErr answers what waited on s with err (a pinError with its
// data).
func (a *Agent) failPendingErr(s *session, err error) {
	pending := s.pending
	s.pending = nil
	for _, q := range pending {
		if q.m.isRequest() && a.peers[q.c] {
			q.c.send(errResponse(q.m.get("id"), err))
		}
	}
}

// reload starts s again with its current servers and instructions: in a
// new process of its own (the old one stopped), or on the shared one.
// a.mu is held.
func (a *Agent) reload(s *session) {
	a.reloadWhy(s, "reload")
}

// reloadWhy is reload, its desks told why (wake): "reload", or whyFollow
// for a move to the agent's new build (bridges.go), which s.follow says
// too, so a reload deferred past a turn keeps it.
func (a *Agent) reloadWhy(s *session, why string) {
	if s.waking || s.info == nil || s.restoring != nil {
		return
	}
	if s.prompting {
		s.reloadAfterTurn = true
		return
	}
	if p := s.proc; p != nil && p != a.proc {
		a.stopProc(p)
	}
	s.proc = nil
	if s.follow {
		why = whyFollow
	}
	a.wake(s, why)
}

// reloadIfChanged reloads every live session whose inline servers or
// instructions changed (the prompt route only marks its next prompt).
func (a *Agent) reloadIfChanged() {
	a.mu.Lock()
	defer a.mu.Unlock()
	route := a.route().Route
	for _, s := range a.sessions {
		if s.info == nil || s.restoring != nil {
			continue
		}
		st := a.setupFor(s.id, s.cwd)
		instr := hashOf(st.instr)
		if st.inlineHash == s.inlineHash && instr == s.instrHash {
			continue
		}
		if st.inlineHash == s.inlineHash && (route == "prompt" || route == "none") {
			s.instrHash = instr
			s.instrPending = true
			continue
		}
		if s.proc == nil && !s.waking {
			continue // asleep: it wakes with them
		}
		a.reload(s)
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

// stopTurnAsked reports whether a session/cancel carries the person's
// Stop: _meta["dun/stopTurn"] true (dun's ACP bridge, turns.go stopTurn).
func stopTurnAsked(m msg) bool {
	var p struct {
		Meta struct {
			StopTurn bool `json:"dun/stopTurn"`
		} `json:"_meta"`
	}
	return json.Unmarshal(m.get("params"), &p) == nil && p.Meta.StopTurn
}
