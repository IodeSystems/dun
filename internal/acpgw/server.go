package acpgw

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/iodesystems/dun/internal/hosttrust"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/bugreport"
)

// TokenProtocolPrefix carries the token in the WebSocket subprotocol, as a
// browser cannot set headers on a WebSocket: "dun-acp.token.<token>". The
// server answers with that protocol, as a browser requires.
const TokenProtocolPrefix = "dun-acp.token."

// TokenCookie carries the token for the gateway that serves the desk.
const TokenCookie = "dun_acp_token"

// Server is a gateway's HTTP side: /agents and an ACP endpoint per agent.
type Server struct {
	// propMu runs one syncProposals at a time (proposalperm.go).
	propMu sync.Mutex
	Token  string
	// Origins a browser page may connect from, beside the gateway's own,
	// as "scheme://host:port".
	Origins []string
	Logf    func(string, ...any)
	// Desk is the desk's built files (index.html at its root); nil serves
	// a page saying it is not built.
	Desk fs.FS
	// Home holds desks/ (each desk's layout); "" stores none.
	Home string
	// SessionRoot is where each session's directory is, with its plan
	// file ("" plansvc.SessionRoot: $DUN_ACP_DIR, else ~/.dun/acp).
	SessionRoot string
	// Name is this gateway's host name: /agents reports it, and
	// /h/<Name>/<route> is served here (hosts.go). NewServer sets the
	// host's name; serve --name overrides it.
	Name string
	// LogDays is how long a session's log (Home/logs/) is kept untouched
	// before PruneLogs removes it; 0 keeps it. NewServer sets
	// DefaultLogDays.
	LogDays int
	// Version is this dun-acp's version, its build identity (the tag it
	// was built as), and Release whether it is a signed release's build
	// (else a development build). /agents reports both, and the desk shows
	// them (docs/relay.md "Updating"). ChannelName, read per call (an
	// update renames the build in place; nil is Version), is the name its
	// default channel is chosen by (update.ChannelName,
	// docs/notes/build-once-promote.md).
	Version     string
	Release     bool
	ChannelName func() string

	oidc *signIn // signin.go; nil: sign-in is off

	cfg Config // agents.json
	// The agents served, by name, and their names in order: agents.json's
	// and, with detection, those found on the host (agents.go). Read with
	// agent() and agentList().
	amu    sync.RWMutex
	agents map[string]*Agent
	names  []string
	// Detection (agents.go); nil det: off, agents.json's only.
	dmu     sync.Mutex
	det     *detection
	managed *Managed
	upd     *gwUpdates // updates.go; nil: off
	// The bridge watcher (bridges.go): started with detection, stopped by
	// Close, which waits for it (bridgeRuns): a look in flight probes and
	// writes agents-cache.json in the home.
	bridgeOnce, bridgeClose sync.Once
	bridgeStop              chan struct{}
	bridgeRuns              sync.WaitGroup
	// Trust (trust.go): the host's privileged steps as trust runs; nil:
	// this host runs as its person's own user, or is not linked.
	trust        *hosttrust.Service
	trustSubject string
	// sandboxes is the sandboxes' minimum and confirmations
	// (sandbox.go); nil: none (EnableSandboxes).
	sandboxes *sandboxGate
	// agentBlessed says whether the person blessed an agent other than
	// dun for starting without zero data retention (externalagent.go);
	// nil: no check (EnableAgentData).
	agentBlessed func(id string) bool
	// TrustRoot is where the machine's unit files are read from ("" is
	// /): tests point it at a fake root.
	TrustRoot string
	// UsageStatsDir is where /usage reads the stats ledger ("" is
	// $DUN_HOME/stats); tests point it at a fixture ledger.
	UsageStatsDir string

	mu        sync.Mutex
	hub       *fileHub       // the file API's (files.go)
	terms     *termHub       // agents' terminals and the person's shells (term.go, shell.go)
	browsers  *browserHub    // cobrowsing (browser.go)
	mcpStore  *mcpStore      // MCP servers and rules (mcpconfig.go)
	mcpx      *mcpxHub       // the agents' mcpx socket (mcpx.go)
	tools     *toolsDir      // dunctl for the agents' PATH (procenv.go)
	msg       *msgHub        // sessions messaging each other (msg.go)
	dund      dundSessions   // dund's sessions for the desk (dundsessions.go)
	listed    listedSessions // agents' own session lists (listed.go)
	projects  *projectHub    // project folders and their subprojects (projects.go)
	titles    *titleStore    // dun_rename's titles (names.go)
	artifacts *artifactStore // linked files bound to artifact chats (artifact.go)
	loops     *loopHub       // dun_loop's loops (loops.go)
	tasks     *taskHub       // plans and tasks for ACP agents, the built-in dun MCP server (tasks.go, sysmcp.go)
	structs   *structHub     // the structure server mounted for each session (sysstructure.go)
	side      sideHub        // the side bar's rows and loops, pushed (sidebar.go)
	pushes    hostHub        // who gets the host-wide pushes (hub.go)
	model     modelHub       // the host's model: served, followed, pushed, and the gateway's source in it (model.go)
	setup     setupHub       // setup mode: the gateway needs dund (setup.go)
	marks     *markStore     // archived sessions and reviews (archive.go)
	reviews   *reviewHub     // the session reviews in the background (reviews.go)
	// reviewConfPath is the config.json the reviews check for a setting
	// no longer read ("": dun's own; tests set their own).
	reviewConfPath string
	previews       *previewHub        // links resolved to previews (preview.go)
	forwards       *forwardHub        // ports forwarded through the desk (forward.go)
	reports        *bugreport.Handler // the desk's bug reports and error logs (debugreport.go)
	push           *pushHub           // Web Push to the person's devices (push.go)

	routes      []hostRoute        // host-scoped routes (hosts.go)
	api         http.Handler       // gat's routes under /api/ (api.go)
	hostsMu     sync.RWMutex       // remotes and remoteNames (DELETE /hosts/<name> changes them)
	remotes     map[string]*remote // the other hosts, by name (hosts.go)
	remoteNames []string
	// HostsPath is hosts.json's path: DELETE /hosts/<name> edits it. ""
	// turns that off.
	HostsPath string
}

// NewServer serves cfg's agents with token.
func NewServer(cfg Config, token string, logf func(string, ...any)) *Server {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	s := &Server{Token: token, Logf: logf, cfg: cfg, agents: map[string]*Agent{}, LogDays: DefaultLogDays, bridgeStop: make(chan struct{})}
	s.hub = newFileHub(s.personRoots, logf) // it watches what the desk may read; writes go through fsWrite
	s.terms = newTermHub(logf)
	s.browsers = newBrowserHub(s)
	home := func() string { return s.Home }
	s.mcpStore = newMCPStore(home)
	s.mcpx = newMCPXHub(s.mcpStore, home, logf)
	s.tools = &toolsDir{home: home}
	s.msg = newMsgHub(s)
	s.projects = newProjectHub(home)
	s.projects.changed = s.modelMark // a subproject's state is in the host's model (phase e)
	s.titles = &titleStore{home: home}
	s.artifacts = &artifactStore{home: home}
	s.loops = newLoopHub(s, home)
	s.tasks = newTaskHub(s)
	s.structs = newStructHub()
	s.marks = &markStore{home: home}
	s.reviews = newReviewHub(s)
	s.previews = newPreviewHub()
	s.forwards = newForwardHub()
	s.reports = s.newReports()
	s.push = newPushHub(s)
	s.setup.init()
	s.mcpx.msg = s.msg
	for _, n := range cfg.Names() {
		s.addAgentLocked(n, cfg.Agents[n])
	}
	s.Name, _ = DefaultName()
	if s.Name == "" {
		s.Name = "local"
	}
	// The host-scoped routes: served here bare and at /h/<s.Name>/…,
	// relayed to another host at /h/<host>/… (hosts.go). A new one is one
	// line here (docs/dun-acp.md "Adding a host-scoped route"). A
	// setupRoute is served in setup mode too: /agents and /setup say why
	// and fix it; /updates and /term/ are the person's way out whatever
	// dund does (setup.go).
	s.setupRoute("/agents", s.serveAgents)       // in setup mode: no agent, and why (setup.go)
	s.setupRoute("/setup", s.serveSetup)         // setup.go
	s.hostRoute("/agents/", s.serveAgentsAction) // agents.go
	s.setupRoute("/updates", s.serveUpdates)
	s.setupRoute("/updates/", s.serveUpdatesAction) // updates.go
	s.hostRoute("/setup-model", s.serveSetupModel)  // dunmodel.go
	s.hostRoute("/edit-model", s.serveEditModel)    // dunmodel.go
	s.hostRoute("/models", s.serveModelSearch)      // modelsearch.go
	s.hostRoute("/providers/bless", s.serveBless)   // bless.go
	s.hostRoute("/nudges", s.serveNudges)           // nudges.go
	s.hostRoute("/a/", s.serveACPRoute)
	s.hostRoute("/fs/", s.serveFiles)
	s.hostRoute("/artifacts/chat", s.serveArtifactChat) // artifact.go
	s.hostRoute("/sessions", s.serveSessions)           // sessions.go
	s.hostRoute("/sessions/cleanup", s.serveSessionsCleanup)
	s.hostRoute("/sessions/rename", s.serveSessionsRename) // names.go
	s.hostRoute("/plans", s.servePlans)                    // plans.go
	s.hostRoute("/model", s.serveModel)                    // model.go
	s.hostRoute("/plans/ask", s.servePlansAsk)
	s.hostRoute("/plans/answer", s.servePlansAnswer)
	s.hostRoute("/plans/withdraw", s.servePlansWithdraw)
	s.hostRoute("/plans/image", s.servePlansImage)
	s.hostRoute("/reviews", s.serveReviews) // reviewprops.go
	s.hostRoute("/reviews/discuss", s.serveReviews)
	s.liveRoutes()     // living.go
	s.yourAsksRoutes() // yourasks.go
	s.setupRoute("/term/", s.serveTerm)
	s.hostRoute("/browser/", s.serveBrowser) // browserhttp.go
	s.hostRoute("/mcp/", s.serveMCPConfig)
	s.hostRoute("/msg/mcp", s.serveMsgMCP) // msg.go   // mcphttp.go
	s.hostRoute("/sys/mcp", s.serveSysMCP) // sysmcp.go
	s.hostRoute("/sys/structure/mcp", s.serveStructMCP)
	s.hostRoute("/projects", s.serveProjects) // projects.go
	s.hostRoute("/projects/", s.serveProjects)
	s.hostRoute("/resolve", s.serveResolve)  // preview.go
	s.hostRoute("/preview/", s.servePreview) // preview.go
	s.hostRoute("/forward/", s.serveForward) // forward.go
	s.hostRoute("/shares", s.serveShares)    // shares.go
	s.hostRoute("/shares/", s.serveShares)   // shares.go
	s.hostRoute("/usage", s.serveUsage)      // usage.go
	s.hostRoute("/host", s.serveHostInfo)    // hostinfo.go
	s.hostRoute("/host/", s.serveHostInfo)
	s.hostRoute("/push/key", s.servePushKey)            // push.go
	s.hostRoute("/push/subscriptions", s.servePushSubs) // push.go
	s.hostRoute("/background", s.serveBackground)       // background.go
	s.api = s.newAPI()
	s.setupRoute("/api/", s.serveAPI) // api.go; setup mode is per op there
	return s
}

// LoadOrCreateToken reads dir/token, writing a new random one (mode 0600)
// the first time.
func LoadOrCreateToken(dir string) (string, error) {
	p := filepath.Join(dir, "token")
	if b, err := os.ReadFile(p); err == nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			return t, nil
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	t := base64.RawURLEncoding.EncodeToString(buf)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(p, []byte(t+"\n"), 0o600); err != nil {
		return "", err
	}
	return t, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if rest, ok := strings.CutPrefix(r.URL.Path, "/h/"); ok {
		s.serveHost(w, r, rest)
		return
	}
	if h := s.route(r.URL.Path); h != nil {
		h(w, r)
		return
	}
	switch {
	case r.URL.Path == "/hosts":
		s.serveHosts(w, r)
	case strings.HasPrefix(r.URL.Path, "/hosts/"):
		s.serveHostEdit(w, r, strings.TrimPrefix(r.URL.Path, "/hosts/"))
	case r.URL.Path == "/login":
		s.serveLogin(w, r)
	case bugreport.Handles(r.URL.Path):
		s.reports.ServeHTTP(w, r) // debugreport.go
	case strings.HasPrefix(r.URL.Path, "/auth/"):
		s.serveAuth(w, r)
	case r.URL.Path == "/desks" || strings.HasPrefix(r.URL.Path, "/desks/"):
		s.serveDesks(w, r)
	case r.URL.Path == "/favorites":
		s.serveFavorites(w, r) // favorites.go
	case r.URL.Path == "/pinned":
		s.servePinned(w, r) // pinned.go
	case r.URL.Path == "/opened":
		s.serveOpened(w, r) // opened.go
	default:
		s.serveDesk(w, r)
	}
}

// authorized reports whether r carries the token or a signed-in session
// (signin.go), and the subprotocol to answer with when the token came in
// one.
func (s *Server) authorized(r *http.Request) (bool, string) {
	ok := func(t string) bool {
		return t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(s.Token)) == 1
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") && ok(strings.TrimPrefix(h, "Bearer ")) {
		return true, ""
	}
	for _, p := range websocket.Subprotocols(r) {
		if strings.HasPrefix(p, TokenProtocolPrefix) && ok(strings.TrimPrefix(p, TokenProtocolPrefix)) {
			return true, p
		}
	}
	if c, err := r.Cookie(TokenCookie); err == nil && ok(c.Value) {
		return true, ""
	}
	if _, signedIn := s.sessionOf(r); signedIn {
		return true, ""
	}
	return false, ""
}

// originOK refuses a browser page from another origin: a page on any site
// could otherwise reach a gateway on localhost (DNS rebinding included,
// since the Host must match too).
func (s *Server) originOK(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true // not a browser
	}
	u, err := url.Parse(o)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	for _, a := range s.Origins {
		if strings.EqualFold(strings.TrimRight(a, "/"), o) {
			return true
		}
	}
	return false
}

func (s *Server) gate(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !s.originOK(r) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return "", false
	}
	ok, proto := s.authorized(r)
	if !ok {
		http.Error(w, "a token is required", http.StatusUnauthorized)
		return "", false
	}
	return proto, true
}

// AgentInfo is one row of /agents.
type AgentInfo struct {
	Name    string          `json:"name"`
	Running bool            `json:"running"`
	Init    json.RawMessage `json:"initialize,omitempty"` // the agent's initialize answer, once it ran
	// With detection (agents.go): what it is and where it came from.
	Kind    string `json:"kind,omitempty"`
	Title   string `json:"title,omitempty"`   // its agentInfo's title or name
	Version string `json:"version,omitempty"` // its agentInfo's version
	Path    string `json:"path,omitempty"`
	Source  string `json:"source,omitempty"` // agents.json, PATH, managed
	Label   string `json:"label,omitempty"`  // "dun v0.19.0-27 · ~/.local/bin (source build)"
	Build   string `json:"build,omitempty"`
	Default bool   `json:"default,omitempty"` // New session's
	Error   string `json:"error,omitempty"`   // an agents.json agent that did not verify
	Setup   string `json:"setup,omitempty"`   // what it needs first ("dun needs a model: …")
	Docs    string `json:"docs,omitempty"`
	// Dun is the model status, for a dun agent (dunmodel.go): whether
	// dun on this host has a model saved, and whether the desk should
	// offer "Set up a model". Nil for other agents.
	Dun *ModelStatus `json:"dun,omitempty"`
	// Hidden: the person hid it from New session and the switcher
	// (hostinfo.go); it is still served, for its sessions.
	Hidden bool `json:"hidden,omitempty"`
	// NoZDR is an agent other than dun's mark (externalagent.go): "no
	// ZDR" (a start is asked about first) or "no ZDR · blessed" (Blessed:
	// it starts unasked). Warn is what the question says.
	NoZDR   string `json:"noZdr,omitempty"`
	Blessed bool   `json:"blessed,omitempty"`
	Warn    string `json:"warn,omitempty"`
	// Bridges: its sessions' processes that run an older build than its
	// install, being moved to it (bridges.go); nil when none does.
	Bridges *BridgeStatus `json:"bridges,omitempty"`
}

// agentsAnswer is /agents' answer.
type agentsAnswer struct {
	RFDRevision string      `json:"rfdRevision"`
	Host        string      `json:"host"` // this host's name
	Home        string      `json:"home"` // a default working directory for new sessions
	Agents      []AgentInfo `json:"agents"`
	Version     string      `json:"version,omitempty"` // this dun-acp's
	Release     bool        `json:"release,omitempty"` // a signed release's build
	OS          string      `json:"os,omitempty"`      // runtime.GOOS: the desk's restart line when it is down
	DetectAnswer
}

func (s *Server) serveAgents(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.agentsAnswer(r.Context()))
}

func (s *Server) agentsAnswer(ctx context.Context) agentsAnswer {
	home, _ := os.UserHomeDir()
	out := agentsAnswer{RFDRevision: RFDRevision, Host: s.Name, Home: home, Agents: []AgentInfo{}, Version: s.Version, Release: s.Release, OS: runtime.GOOS}
	// Setup mode (setup.go): no agent is offered, only why and Set up.
	if out.Dund = s.setupStatus(ctx); out.Dund != nil && !out.Dund.Up {
		out.Updates = s.updatesSummary(ctx) // an update is a way out of it
		return out
	}
	// The install's state is read before the agents: an install serves its
	// agent (a detection) before it says it is done, so "done" then lists
	// the agent. Read after, a "done" could come with a list taken before
	// the agent was served (TestManagedDun failed so, 3 runs in 30).
	inst := s.installStatus()
	hidden := HiddenAgents(s.Home)
	for _, a := range s.agentList() {
		if a.isGone() {
			continue // kept for its sessions; not offered
		}
		a.mu.Lock()
		info := AgentInfo{Name: a.Name, Running: len(a.procs) > 0}
		if a.initRes != nil {
			info.Init = withLoadSession(a.initRes)
		}
		if info.NoZDR, info.Blessed = a.noZDROf(); info.NoZDR != "" { // externalagent.go
			info.Warn = agentZDRWarn(a.titleOf())
		}
		cfg := a.cfg // setEntry writes it under a.mu (an install's detection)
		a.mu.Unlock()
		info.Dun = dunModelStatus(cfg)
		info.Hidden = hidden[a.Name]
		out.Agents = append(out.Agents, info)
	}
	s.fillDetection(ctx, &out, inst)
	out.Updates = s.updatesSummary(ctx)
	return out
}

// maxMessage bounds one message from a desk (images ride in prompts).
const maxMessage = 32 << 20

// serveACPRoute serves /a/<name>/acp.
func (s *Server) serveACPRoute(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/a/"), "/acp")
	if !ok || strings.Contains(name, "/") {
		http.NotFound(w, r)
		return
	}
	s.serveACP(w, r, name)
}

func (s *Server) serveACP(w http.ResponseWriter, r *http.Request, name string) {
	a := s.agent(name)
	if a == nil {
		http.NotFound(w, r)
		return
	}
	proto, ok := s.gate(w, r)
	if !ok {
		return
	}
	if !websocket.IsWebSocketUpgrade(r) {
		w.Header().Set("Allow", "GET")
		http.Error(w, "this gateway offers the WebSocket transport only (GET with Upgrade: websocket)", http.StatusMethodNotAllowed)
		return
	}
	connID := newConnID()
	up := websocket.Upgrader{
		CheckOrigin: func(*http.Request) bool { return true }, // checked in gate
	}
	if proto != "" {
		up.Subprotocols = []string{proto}
	}
	ws, err := up.Upgrade(w, r, http.Header{"Acp-Connection-Id": {connID}})
	if err != nil {
		return
	}
	ws.SetReadLimit(maxMessage)
	c := newConn(ws, s.Logf)
	go c.write()
	c.serve(a, &s.pushes)
}

func newConnID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Close stops every agent.
func (s *Server) Close() {
	s.bridgeClose.Do(func() { close(s.bridgeStop) })
	s.bridgeRuns.Wait() // its look in flight, its ctx ended by the stop
	s.tasks.hold()      // no task owner starts past the agents' stops
	s.reviews.close()
	for _, a := range s.agentList() {
		a.Stop()
	}
	s.hub.close()
	s.terms.close()
	s.browsers.closeAll()
	s.mcpx.close()
	s.msg.close()
	s.model.mu.Lock()
	modelDone := s.model.done
	s.model.mu.Unlock()
	if modelDone != nil {
		<-modelDone // the follower and the logs' watch, ended by msg's stop
	}
	s.loops.close()
	s.tasks.close()
	s.push.close()
}

// conn is one desk's WebSocket.
type conn struct {
	ws    *websocket.Conn
	logf  func(string, ...any)
	done  chan struct{}
	close sync.Once

	mu     sync.Mutex
	q      [][]byte // written in order by write
	qBytes int
	wake   chan struct{} // one pending signal: q has something
}

// connQueueBytes is how far a desk may fall behind, in bytes, before it is
// dropped; it reattaches with session/load. It is bytes, not messages: a
// session/load replays the whole log at once, and a long session's log is
// many more messages than a count would allow (a desk on the relay fell
// behind on every replay, was dropped, reloaded and replayed again,
// forever). A desk that stops reading is cut by the write deadline
// (readWait); this only bounds the memory one desk can hold.
var connQueueBytes = 256 << 20

var (
	pingEvery = 30 * time.Second
	readWait  = 90 * time.Second
)

func newConn(ws *websocket.Conn, logf func(string, ...any)) *conn {
	return &conn{ws: ws, logf: logf, done: make(chan struct{}), wake: make(chan struct{}, 1)}
}

func (c *conn) send(m msg) {
	b := m.bytes()
	c.mu.Lock()
	select {
	case <-c.done:
		c.mu.Unlock()
		return
	default:
	}
	if c.qBytes+len(b) > connQueueBytes {
		n := c.qBytes
		c.mu.Unlock()
		c.logf("dun-acp: a desk fell %d KiB behind; dropping it", n>>10)
		c.shut()
		return
	}
	c.q = append(c.q, b)
	c.qBytes += len(b)
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// take empties the queue: what write sends next, in order.
func (c *conn) take() [][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	q := c.q
	c.q, c.qBytes = nil, 0
	return q
}

func (c *conn) shut() {
	c.close.Do(func() {
		close(c.done)
		_ = c.ws.Close()
	})
}

func (c *conn) write() {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-c.wake:
			for _, b := range c.take() {
				_ = c.ws.SetWriteDeadline(time.Now().Add(readWait))
				if err := c.ws.WriteMessage(websocket.TextMessage, b); err != nil {
					c.shut()
					return
				}
				select { // a long replay still pings, so the desk's pongs keep the read deadline
				case <-t.C:
					if !c.ping() {
						return
					}
				default:
				}
			}
		case <-t.C:
			if !c.ping() {
				return
			}
		}
	}
}

func (c *conn) ping() bool {
	if err := c.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second)); err != nil {
		c.shut()
		return false
	}
	return true
}

// serve reads the desk's messages until it goes. At initialize it
// registers with hub for the pushes the initialize asked for (sidebar.go
// sideTopics), before a.initialize adds it to the agent's peers, so it gets
// them from the same moment as before the hub; it unregisters as it is
// detached.
func (c *conn) serve(a *Agent, hub *hostHub) {
	defer func() {
		hub.unregister(c)
		a.detach(c)
		c.shut()
	}()
	_ = c.ws.SetReadDeadline(time.Now().Add(readWait))
	c.ws.SetPongHandler(func(string) error { return c.ws.SetReadDeadline(time.Now().Add(readWait)) })
	initialized := false
	for {
		typ, b, err := c.ws.ReadMessage()
		if err != nil {
			var ce *websocket.CloseError
			if !errors.As(err, &ce) {
				c.logf("dun-acp: desk read: %v", err)
			}
			return
		}
		_ = c.ws.SetReadDeadline(time.Now().Add(readWait))
		if typ != websocket.TextMessage {
			continue
		}
		m, err := parseMsg(b)
		if err != nil {
			c.send(errorResponse(json.RawMessage("null"), -32700, "parse error"))
			continue
		}
		if m.method() == "initialize" && m.isRequest() {
			hub.register(c, sideTopics(m.get("params")))
			ctx, cancel := context.WithTimeout(context.Background(), initTimeout+5*time.Second)
			res, err := a.initialize(ctx, c, m.get("params"))
			cancel()
			if err != nil {
				c.send(errorResponse(m.get("id"), codeInternal, err.Error()))
				continue
			}
			initialized = true
			c.send(msg{f: fields{"jsonrpc": rawString("2.0"), "id": m.get("id"), "result": res}})
			continue
		}
		if !initialized {
			if m.isRequest() {
				c.send(errorResponse(m.get("id"), codeInvalidRequest, "send initialize first"))
			}
			continue
		}
		a.fromClient(c, m)
	}
}

// serveLogin trades the token for a cookie: POST /login with the token as
// the form value "token" or the body. The desk's page asks for it; the
// cookie is HttpOnly, so the page's script never holds the token after.
func (s *Server) serveLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST the token", http.StatusMethodNotAllowed)
		return
	}
	if !s.originOK(r) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	t := strings.TrimSpace(string(b))
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		if v, err := url.ParseQuery(string(b)); err == nil {
			t = strings.TrimSpace(v.Get("token"))
		}
	}
	if t == "" || subtle.ConstantTimeCompare([]byte(t), []byte(s.Token)) != 1 {
		http.Error(w, "that is not this gateway's token (dun-acp token prints it)", http.StatusUnauthorized)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: TokenCookie, Value: s.Token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: viaHTTPS(r), MaxAge: 400 * 24 * 3600})
	w.WriteHeader(http.StatusNoContent)
}

var deskName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{0,63}$`)

// maxDesk bounds one desk's stored layout.
const maxDesk = 1 << 20

// serveDesks stores desks' layouts, which the gateway does not read:
// GET /desks lists them, GET and PUT /desks/<name> read and write one,
// DELETE removes it.
func (s *Server) serveDesks(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if s.Home == "" {
		http.Error(w, "this gateway stores no desks", http.StatusNotFound)
		return
	}
	dir := filepath.Join(s.Home, "desks")
	name := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/desks"), "/")
	if name == "" {
		if r.Method != http.MethodGet {
			http.Error(w, "GET /desks", http.StatusMethodNotAllowed)
			return
		}
		names := []string{}
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			if n, ok := strings.CutSuffix(e.Name(), ".json"); ok && deskName.MatchString(n) {
				names = append(names, n)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(names)
		return
	}
	if !deskName.MatchString(name) {
		http.Error(w, "a desk's name: letters, digits, space, '.', '_' and '-', up to 64", http.StatusBadRequest)
		return
	}
	p := filepath.Join(dir, name+".json")
	switch r.Method {
	case http.MethodGet:
		b, err := os.ReadFile(p)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	case http.MethodPut:
		b, err := io.ReadAll(io.LimitReader(r.Body, maxDesk+1))
		if err != nil || len(b) > maxDesk || !json.Valid(b) {
			http.Error(w, "a desk is JSON, up to 1 MiB", http.StatusBadRequest)
			return
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		tmp := p + ".tmp"
		if err := os.WriteFile(tmp, b, 0o600); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := os.Rename(tmp, p); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodDelete:
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		http.Error(w, "GET, PUT or DELETE", http.StatusMethodNotAllowed)
	}
}

// serveDesk serves the desk's files, which hold nothing secret: index.html
// for any path that is not a file, so the desk's own routes load it.
func (s *Server) serveDesk(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		// A route this gateway does not serve: 404, not 405 "GET", so a desk
		// newer than this gateway reads it as an absent route and uses an
		// older one (desk/src/gql/client.ts).
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if s.Desk == nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("dun-acp gateway. The desk is not built in (make desk; or serve --desk DIR). Agents: /agents; ACP: /a/<agent>/acp over WebSocket.\n"))
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/")
	if p == "" {
		p = "index.html"
	}
	// Never a Related Origin Requests list (/.well-known/webauthn), which
	// would let another origin use this desk's rpId, whatever --desk holds
	// (docs/desk-integrity.md); and no other well-known name falls back to
	// the desk's page.
	if c := path.Clean("/" + p); c == "/.well-known" || strings.HasPrefix(c, "/.well-known/") {
		if fi, err := fs.Stat(s.Desk, p); c == "/.well-known/webauthn" || err != nil || fi.IsDir() {
			http.NotFound(w, r)
			return
		}
	}
	if fi, err := fs.Stat(s.Desk, p); err != nil || fi.IsDir() {
		p = "index.html"
	}
	b, err := fs.ReadFile(s.Desk, p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if p == "index.html" {
		w.Header().Set("Cache-Control", "no-cache")
	} else if p == "manifest.webmanifest" {
		// The installed app's manifest (docs/dun-acp.md "The desk as an
		// app"): its own type, which Go's table lacks, and revalidated, so
		// a release's new icons or name reach an installed app.
		w.Header().Set("Content-Type", "application/manifest+json")
		w.Header().Set("Cache-Control", "no-cache")
	} else if p == "sw.js" {
		// The push-only service worker (desk/public/sw.js; docs/dun-acp.md
		// "Notifications"): revalidated, so a release's new worker reaches
		// every device at its next check.
		w.Header().Set("Cache-Control", "no-cache")
	} else if strings.HasPrefix(p, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable") // hashed names
	}
	http.ServeContent(w, r, p, time.Time{}, bytes.NewReader(b))
}

// viaHTTPS reports whether the browser reached the gateway over HTTPS: its
// own TLS, or a proxy in front that says so (X-Forwarded-Proto, which hz's
// HAProxy sets, or RFC 7239's Forwarded: proto=). It only decides whether
// cookies are marked Secure, so no proxy has to be trusted for it: a client
// that fakes the header gets Secure cookies its plain-HTTP browser will not
// send back, which breaks only its own sign-in.
func viaHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if p, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ","); strings.EqualFold(strings.TrimSpace(p), "https") {
		return true
	}
	first, _, _ := strings.Cut(r.Header.Get("Forwarded"), ",")
	for _, kv := range strings.Split(first, ";") {
		k, v, _ := strings.Cut(strings.TrimSpace(kv), "=")
		if strings.EqualFold(k, "proto") && strings.EqualFold(strings.Trim(v, `"`), "https") {
			return true
		}
	}
	return false
}

// DeskHandler serves only the desk's files, as a gateway does at /: the
// hostless mode's app (cmd/dun-acp serve --hostless), which has no
// gateway of its own.
func DeskHandler(desk fs.FS) http.Handler {
	s := &Server{Desk: desk}
	return http.HandlerFunc(s.serveDesk)
}
