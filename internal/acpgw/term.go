package acpgw

// ACP's terminal/* for agents: the gateway offers terminals and runs the
// commands on its own host, in the session's working directory or under
// it. A terminal's output is kept for the agent within its outputByteLimit
// (the oldest dropped, on a UTF-8 boundary), and for desks, which watch it
// live at /term/ws?id=: the tool call that embeds the terminal shows it.
// A released terminal, or one whose agent exited, is killed; Server.Close
// kills the rest. Design: docs/dun-acp.md "Terminals as built".
//
// The WebSocket /term/ws?id=<terminalId> carries JSON-RPC notifications,
// gateway → desk only:
//
//	hello  {id, command, args, cwd, sessionId, agent, output, truncated, exitStatus?, released}
//	output {data}
//	exit   {exitCode?, signal?}

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
	"golang.org/x/sys/unix"

	"github.com/iodesystems/dun/internal/webterm"
)

// Output bounds. An agent's own limit wins when it sets one, up to
// maxTermOutput; desks see up to termDisplay of the newest output, which
// is what a reload replays.
const (
	defaultTermOutput = 1 << 20
	maxTermOutput     = 16 << 20
	termDisplay       = 1 << 20
	maxAgentTerms     = 64 // live terminals per agent
	keepReleased      = 64 // released terminals kept for desks to show
)

// killGrace is how long a killed command has after SIGTERM before SIGKILL.
// An atomic, as a test shortens it while terminals run.
var killGrace atomic.Int64

func init() { killGrace.Store(int64(2 * time.Second)) }

func grace() time.Duration { return time.Duration(killGrace.Load()) }

// exitStatus is ACP's TerminalExitStatus.
type exitStatus struct {
	ExitCode *int    `json:"exitCode,omitempty"`
	Signal   *string `json:"signal,omitempty"`
}

// tail is output kept within a byte limit: appending past it drops the
// oldest bytes, at a UTF-8 boundary, so what is kept is valid text.
type tail struct {
	limit     int
	b         []byte
	truncated bool
}

func (t *tail) add(p []byte) {
	t.b = append(t.b, p...)
	if len(t.b) <= t.limit {
		return
	}
	start := len(t.b) - t.limit
	for start < len(t.b) && !utf8.RuneStart(t.b[start]) {
		start++
	}
	t.b = append(t.b[:0:0], t.b[start:]...)
	t.truncated = true
}

// splitUTF8 is p less an incomplete rune at its end, and that rest: a read
// may stop mid-rune, and the rest belongs with the next read.
func splitUTF8(p []byte) (whole, rest []byte) {
	for i := 1; i <= 3 && i <= len(p); i++ {
		c := p[len(p)-i]
		if !utf8.RuneStart(c) {
			continue
		}
		if !utf8.FullRune(p[len(p)-i:]) {
			return p[:len(p)-i], p[len(p)-i:]
		}
		break
	}
	return p, nil
}

// agentTerm is one terminal an agent created.
type agentTerm struct {
	id, agent, sid string
	command        string
	args           []string
	cwd            string

	cmd  *exec.Cmd
	done chan struct{} // closed when the command exited and its output is read

	mu       sync.Mutex
	out      tail // the agent's
	disp     tail // the desks'
	exit     *exitStatus
	released bool
	watchers map[*conn]bool
}

// termHub holds the agents' terminals, by id: the live ones and the most
// recently released, which desks still show.
type termHub struct {
	logf func(string, ...any)

	mu       sync.Mutex
	terms    map[string]*agentTerm
	released []string // oldest first
	closed   bool

	shells *shellHub // the person's own (shell.go)
}

func newTermHub(logf func(string, ...any)) *termHub {
	return &termHub{logf: logf, terms: map[string]*agentTerm{}, shells: newShellHub(logf)}
}

func newTermID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

// termShell is the shell an agent's command line runs in when it comes
// with no args: agents send whole command lines, written for bash.
func termShell() string {
	if p, err := exec.LookPath("bash"); err == nil {
		return p
	}
	return "/bin/sh"
}

// termRequest takes an agent's terminal/* request, answering it off the
// lock; it reports false for any other request. a.mu is held.
//
// Like fsRequest (fsagent.go), this is the one place an agent's
// terminal/* is answered, and today always on this gateway's host, since
// a session's workspace host is its agent's. When a session can move to
// an agent on another host while its workspace stays put, the session
// names its workspace host and this hands terminal/* to that host
// instead, so the commands keep running where the files are (a route on
// that gateway taking the same calls, reached through hosts.go's relay).
// docs/dun-acp.md "Terminals as built".
func (a *Agent) termRequest(proc *process, m msg) bool {
	method := m.method()
	if !strings.HasPrefix(method, "terminal/") {
		return false
	}
	p, id, sid := proc, m.get("id"), m.sessionID()
	cwd := ""
	if s := a.sessions[sid]; s != nil {
		cwd = s.cwd
	}
	answer := func(res msg) {
		if p != nil {
			p.q.put(res.bytes())
		}
	}
	h := a.terms
	if h == nil {
		answer(errorResponse(id, -32601, method+": this gateway offers no terminals"))
		return true
	}
	var tp struct {
		TerminalID string `json:"terminalId"`
	}
	_ = json.Unmarshal(m.get("params"), &tp)
	go func() {
		switch method {
		case "terminal/create":
			if cwd == "" {
				answer(errorResponse(id, codeInvalidParams, method+": the gateway does not know session "+sid+"'s working directory"))
				return
			}
			answer(h.create(id, a.Name, sid, cwd, m.get("params"), proc.termEnv))
		case "terminal/output", "terminal/wait_for_exit", "terminal/kill", "terminal/release":
			t := h.agentTerm(a.Name, sid, tp.TerminalID)
			if t == nil {
				answer(errorResponse(id, codeNotFound, method+": no terminal "+tp.TerminalID+" in session "+sid))
				return
			}
			switch method {
			case "terminal/output":
				answer(response(id, t.output()))
			case "terminal/wait_for_exit":
				<-t.done
				t.mu.Lock()
				e := t.exit
				t.mu.Unlock()
				answer(response(id, e))
			case "terminal/kill":
				t.kill()
				answer(response(id, map[string]any{}))
			case "terminal/release":
				h.release(t)
				answer(response(id, map[string]any{}))
			}
		default:
			answer(errorResponse(id, -32601, method+": not a terminal method this gateway knows"))
		}
	}()
	return true
}

// create starts a command for an agent's terminal/create.
func (h *termHub) create(id json.RawMessage, agent, sid, root string, params json.RawMessage, sessEnv []string) msg {
	var p struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
		Env     []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"env"`
		Cwd             *string `json:"cwd"`
		OutputByteLimit *int64  `json:"outputByteLimit"`
	}
	if err := json.Unmarshal(params, &p); err != nil || strings.TrimSpace(p.Command) == "" {
		return errorResponse(id, codeInvalidParams, "terminal/create: {sessionId, command, args?, env?, cwd?, outputByteLimit?}")
	}
	dir := root
	if p.Cwd != nil && *p.Cwd != "" {
		dir = *p.Cwd
	}
	real, err := confine(dir, []string{root})
	if err != nil {
		return fsErr(id, err)
	}
	if fi, err := os.Stat(real); err != nil || !fi.IsDir() {
		return errorResponse(id, codeInvalidParams, "terminal/create: "+dir+" is not a directory")
	}
	limit := defaultTermOutput
	if p.OutputByteLimit != nil && *p.OutputByteLimit >= 0 {
		limit = int(min(*p.OutputByteLimit, maxTermOutput))
	}

	h.mu.Lock()
	n := 0
	for _, t := range h.terms {
		if t.agent == agent && !t.released {
			n++
		}
	}
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return errorResponse(id, codeInternal, "terminal/create: the gateway is stopping")
	}
	if n >= maxAgentTerms {
		return errorResponse(id, codeInternal, fmt.Sprintf("terminal/create: %d terminals are open; release some", n))
	}

	var cmd *exec.Cmd
	if len(p.Args) == 0 {
		cmd = exec.Command(termShell(), "-c", p.Command)
	} else {
		cmd = exec.Command(p.Command, p.Args...)
	}
	cmd.Dir = real
	cmd.Env = append(cleanEnv(webterm.CleanEnv(os.Environ())), sessEnv...) // the session's mcpx socket and dunctl (procenv.go)
	for _, e := range p.Env {
		if e.Name != "" && !strings.Contains(e.Name, "=") {
			cmd.Env = append(cmd.Env, e.Name+"="+e.Value)
		}
	}
	cmd.SysProcAttr = groupAttr()
	null, err := os.Open(os.DevNull)
	if err != nil {
		return errorResponse(id, codeInternal, err.Error())
	}
	defer null.Close()
	pr, pw, err := os.Pipe()
	if err != nil {
		return errorResponse(id, codeInternal, err.Error())
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = null, pw, pw
	if err := cmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		return errorResponse(id, codeInternal, "terminal/create: "+err.Error())
	}
	_ = pw.Close()
	t := &agentTerm{
		id: newTermID("t"), agent: agent, sid: sid, command: p.Command, args: p.Args, cwd: real,
		cmd: cmd, done: make(chan struct{}),
		out: tail{limit: limit}, disp: tail{limit: termDisplay}, watchers: map[*conn]bool{},
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		killGroup(cmd, syscall.SIGKILL)
		_ = pr.Close()
		go func() { _ = cmd.Wait() }()
		return errorResponse(id, codeInternal, "terminal/create: the gateway is stopping")
	}
	h.terms[t.id] = t
	h.mu.Unlock()
	go t.run(pr)
	return response(id, map[string]string{"terminalId": t.id})
}

// run reads the command's output until it exits, then records how.
func (t *agentTerm) run(r *os.File) {
	read := make(chan struct{})
	go func() {
		defer close(read)
		buf := make([]byte, 32<<10)
		var rest []byte
		for {
			n, err := r.Read(buf)
			if n > 0 {
				whole, more := splitUTF8(append(rest, buf[:n]...))
				rest = append([]byte(nil), more...)
				t.write(whole)
			}
			if err != nil {
				if len(rest) > 0 {
					t.write(rest)
				}
				return
			}
		}
	}()
	err := t.cmd.Wait()
	// A child left in the background may hold the pipe open: the output
	// that was there as the command exited is read, then the pipe closed.
	select {
	case <-read:
	case <-time.After(200 * time.Millisecond):
		_ = r.SetReadDeadline(time.Now())
		<-read
	}
	_ = r.Close()
	e := exitOf(t.cmd.ProcessState, err)
	t.mu.Lock()
	t.exit = e
	ws := t.watcherList()
	t.mu.Unlock()
	for _, c := range ws {
		c.send(notification("exit", e))
	}
	close(t.done)
}

func (t *agentTerm) write(p []byte) {
	if len(p) == 0 {
		return
	}
	t.mu.Lock()
	t.out.add(p)
	t.disp.add(p)
	ws := t.watcherList()
	t.mu.Unlock()
	if len(ws) > 0 {
		n := notification("output", map[string]string{"data": string(p)})
		for _, c := range ws {
			c.send(n)
		}
	}
}

func (t *agentTerm) watcherList() []*conn {
	out := make([]*conn, 0, len(t.watchers))
	for c := range t.watchers {
		out = append(out, c)
	}
	return out
}

// output is terminal/output's answer.
func (t *agentTerm) output() map[string]any {
	t.mu.Lock()
	defer t.mu.Unlock()
	res := map[string]any{"output": string(t.out.b), "truncated": t.out.truncated}
	if t.exit != nil {
		res["exitStatus"] = t.exit
	}
	return res
}

// kill ends the command and anything it started (its process group):
// SIGTERM, then SIGKILL after killGrace. The terminal stays, for its
// output and exit status.
func (t *agentTerm) kill() {
	select {
	case <-t.done:
		killGroup(t.cmd, syscall.SIGKILL) // what it left in the background
		return
	default:
	}
	killGroup(t.cmd, syscall.SIGTERM)
	select {
	case <-t.done:
	case <-time.After(grace()):
		killGroup(t.cmd, syscall.SIGKILL)
		<-t.done
	}
	killGroup(t.cmd, syscall.SIGKILL)
}

// agentTerm is agent's live terminal id in session sid, or nil.
func (h *termHub) agentTerm(agent, sid, id string) *agentTerm {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.terms[id]
	if t == nil || t.released || t.agent != agent || t.sid != sid {
		return nil
	}
	return t
}

// release kills t and keeps it, for desks only, among the last
// keepReleased.
func (h *termHub) release(t *agentTerm) {
	h.mu.Lock()
	if t.released {
		h.mu.Unlock()
		return
	}
	t.released = true
	h.released = append(h.released, t.id)
	var drop []string
	if len(h.released) > keepReleased {
		drop = h.released[:len(h.released)-keepReleased]
		h.released = append([]string(nil), h.released[len(h.released)-keepReleased:]...)
	}
	for _, id := range drop {
		delete(h.terms, id)
	}
	h.mu.Unlock()
	t.kill()
}

// agentExited releases every terminal of agent: its sessions are gone.
func (h *termHub) agentExited(agent string) {
	h.mu.Lock()
	var mine []*agentTerm
	for _, t := range h.terms {
		if t.agent == agent && !t.released {
			mine = append(mine, t)
		}
	}
	h.mu.Unlock()
	for _, t := range mine {
		go h.release(t)
	}
}

// sessionEnded releases the terminals of one session of agent: the
// process that made them is gone.
func (h *termHub) sessionEnded(agent, sid string) {
	h.mu.Lock()
	var mine []*agentTerm
	for _, t := range h.terms {
		if t.agent == agent && t.sid == sid && !t.released {
			mine = append(mine, t)
		}
	}
	h.mu.Unlock()
	for _, t := range mine {
		go h.release(t)
	}
}

// close kills every terminal and shell: nothing outlives the gateway.
func (h *termHub) close() {
	h.mu.Lock()
	h.closed = true
	all := make([]*agentTerm, 0, len(h.terms))
	for _, t := range h.terms {
		all = append(all, t)
	}
	h.mu.Unlock()
	var wg sync.WaitGroup
	for _, t := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.release(t)
		}()
	}
	h.shells.close()
	wg.Wait()
}

// serveTerm is the terminal routes:
//
//	GET    /term/ws?id=T        WebSocket: an agent's terminal, live (above)
//	POST   /term/shell          {cwd, cols?, rows?} → {id, cwd, shell}: a shell (shell.go)
//	GET    /term/shell?id=S     {id, cwd, shell, running, exitStatus?}
//	DELETE /term/shell?id=S     kill it
//	GET    /term/shell/ws?id=S  WebSocket: the shell's terminal (shell.go)
func (s *Server) serveTerm(w http.ResponseWriter, r *http.Request) {
	proto, ok := s.gate(w, r)
	if !ok {
		return
	}
	switch r.URL.Path {
	case "/term/ws":
		s.terms.watch(w, r, proto)
	case "/term/shell":
		s.shellAPI(w, r)
	case "/term/shell/ws":
		s.terms.shells.serve(w, r, proto)
	default:
		http.NotFound(w, r)
	}
}

// watch streams a terminal to a desk.
func (h *termHub) watch(w http.ResponseWriter, r *http.Request, proto string) {
	if !websocket.IsWebSocketUpgrade(r) {
		http.Error(w, "GET with Upgrade: websocket", http.StatusMethodNotAllowed)
		return
	}
	id := r.URL.Query().Get("id")
	h.mu.Lock()
	t := h.terms[id]
	h.mu.Unlock()
	if t == nil {
		http.Error(w, "no terminal "+id+" (released long ago, or the gateway restarted)", http.StatusNotFound)
		return
	}
	ws, err := upgrade(w, r, proto)
	if err != nil {
		return
	}
	c := newConn(ws, h.logf)
	go c.write()
	t.mu.Lock()
	hello := map[string]any{"id": t.id, "command": t.command, "args": t.args, "cwd": t.cwd, "sessionId": t.sid,
		"agent": t.agent, "output": string(t.disp.b), "truncated": t.disp.truncated, "released": t.released}
	if t.exit != nil {
		hello["exitStatus"] = t.exit
	}
	c.send(notification("hello", hello))
	t.watchers[c] = true
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.watchers, c)
		t.mu.Unlock()
		c.shut()
	}()
	drain(ws)
}

// upgrade answers a gated WebSocket request, with the token subprotocol
// when the token came in one.
func upgrade(w http.ResponseWriter, r *http.Request, proto string) (*websocket.Conn, error) {
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }} // checked in gate
	if proto != "" {
		up.Subprotocols = []string{proto}
	}
	return up.Upgrade(w, r, nil)
}

// drain reads a watcher's WebSocket, which says nothing, until it closes,
// answering pings and keeping the read deadline with pongs.
func drain(ws *websocket.Conn) {
	_ = ws.SetReadDeadline(time.Now().Add(readWait))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(readWait)) })
	for {
		if _, _, err := ws.ReadMessage(); err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(readWait))
	}
}

// exitOf is how a process ended.
func exitOf(ps *os.ProcessState, err error) *exitStatus {
	if ps == nil {
		msg := "unknown"
		if err != nil {
			msg = err.Error()
		}
		return &exitStatus{Signal: &msg}
	}
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		name := unix.SignalName(ws.Signal())
		if name == "" {
			name = ws.Signal().String()
		}
		return &exitStatus{Signal: &name}
	}
	code := ps.ExitCode()
	return &exitStatus{ExitCode: &code}
}

// groupAttr starts a command as the leader of its own process group, so
// killing the group ends what it started too.
func groupAttr() *syscall.SysProcAttr {
	a := &syscall.SysProcAttr{Setpgid: true}
	dieWithParent(a)
	return a
}

// killGroup signals cmd's process group.
func killGroup(cmd *exec.Cmd, sig syscall.Signal) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, sig)
	}
}

// confineDir is dir resolved, if it is a directory inside one of roots: a
// shell's working directory.
func confineDir(dir string, roots []string) (string, error) {
	real, err := confine(filepath.Clean(dir), roots)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s: not a directory", dir)
	}
	return real, nil
}
