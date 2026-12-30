package acpgw

// Sessions message each other, whatever their agent (decisions.md "Sessions
// message each other, whatever their agent"; docs/dun-acp.md "Messages
// between sessions (as built)"). dun has it among dun sessions (dun_list /
// dun_msg in a session, dun_sessions / dun_send from `dun mcp`, `dun msg`
// from a shell, through dund's mailbox); the gateway gives every session it
// runs the same:
//
//   - one namespace: the gateway's sessions, every agent's, and dund's live
//     sessions, by name or id; a dun session under dun-acp is one entry;
//   - the tools dun_sessions and dun_send, in an MCP server offered beside
//     the browser's (dun-acp-msg), bound to the session by the same secret;
//   - `dun msg` from the agent's bash: msg.who and msg.send on the mcpx
//     socket, with the session's token (cmd/dun/msgcmd.go tries $DUN_CTL);
//   - delivery: an idle session gets a prompt (woken from an idle stop
//     unless no_wake, when it waits for the session's next prompt); a busy
//     one a steering message, or, for an agent without steering, a prompt
//     when its turn ends. The message is the user's, marked with its sender
//     (_meta "dunacp/from"), in the log, every desk and every replay. The
//     reply is the text of the turn that read it, waited for up to the
//     sender's timeout;
//   - dund's sessions are sent to through dund (msg_send), as a listener
//     named for the sending session, so the dun session's dun_msg reply
//     comes back to it; gateway sessions are listeners in dund too, so a
//     dun session reaches them by dun_msg.
//
// Same system only: a target "<host>/<name>" is refused here (msgRemote is
// where the system's tunnel will carry it).

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/proto"
)

const (
	// msgServerName is the messaging MCP server's name in mcpServers.
	msgServerName = "dun-acp-msg"
	// metaFrom marks a message from another session on its content block:
	// {name, id, agent, msg}; msg is the message's own id.
	metaFrom = "dunacp/from"
	// msgWaitDefault is dun_send's timeout when it names none (dun's).
	msgWaitDefault = 600 * time.Second
	msgWaitMax     = time.Hour
)

// msgFrom is who sends a message.
type msgFrom struct {
	Name  string `json:"name"`
	ID    string `json:"id,omitempty"`
	Agent string `json:"agent,omitempty"`
	Msg   string `json:"msg,omitempty"`
}

// msgEntry is one session a message can go to.
type msgEntry struct {
	Name      string `json:"name"`
	ID        string `json:"id"`
	Agent     string `json:"agent,omitempty"`
	Workspace string `json:"workspace,omitempty"`
	State     string `json:"state"` // idle, working, asleep (the gateway's); dund's own
	Task      string `json:"task,omitempty"`
	You       bool   `json:"you,omitempty"`
	// Where it is: "dun-acp" (a gateway session), "dund" (a dun session
	// dund runs), or "dun-acp+dund" (a dun session under dun-acp).
	Where string `json:"where"`
}

// msgHub is the gateway's messaging.
type msgHub struct {
	s *Server
	// dund is dund's main socket when dund runs, else "" (never started
	// from here); a test sets it.
	dund func() string
	// dundAt is where dund's socket is when it runs, whether or not it is
	// there now: the model follower watches it (sockwatch.go). "" for not
	// known: the follower watches the path dund was last found at.
	dundAt func() string
	mu     sync.Mutex
	lis    map[string]*dundListener // dund listeners for gateway sessions, by name
	stop   chan struct{}
	once   sync.Once
}

func (h *msgHub) close() { h.once.Do(func() { close(h.stop) }) }

func newMsgHub(s *Server) *msgHub {
	return &msgHub{s: s, dund: func() string { return "" }, dundAt: func() string { return "" }, lis: map[string]*dundListener{}, stop: make(chan struct{})}
}

// UseDund joins dund's sessions to the namespace (dun-acp serve): its live
// sessions are listed and reached through it, and the gateway's sessions
// become listeners there. Not in tests, which must not see the host's dund.
func (s *Server) UseDund() {
	s.msg.dund, s.msg.dundAt = dundMainSocket, dundMainPath
	s.requireDund() // with no dund, setup mode only (setup.go)
	go s.msg.loop(s.msg.stop)
	s.startModel() // model.go
}

// dundMainSocket is dund's own socket (dundMainPath) when it is there and
// this user's; "" otherwise.
func dundMainSocket() string {
	for _, p := range dundMainPaths() {
		if ctl.CheckSocket(p) == nil {
			return p
		}
	}
	return ""
}

// dundMainPath is where dund's own socket is when it runs
// (ctl.HomeSocket, internal/dundcli's rule); "" with no home.
func dundMainPath() string {
	if p := dundMainPaths(); len(p) > 0 {
		return p[0]
	}
	return ""
}

// dundMainPaths are ctl.HomeSocketPaths for dund's socket: the second, a
// pre-v0.27 dund's in the shared temp dir, goes after v0.27.x.
func dundMainPaths() []string {
	home := os.Getenv("DUN_HOME")
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		home = filepath.Join(h, ".dun")
	}
	return ctl.HomeSocketPaths(home, "dund")
}

var nameUnsafe = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

// who is every session a message can go to, as the session (agent, sid)
// sees them ("" for none: the person).
func (h *msgHub) who(ctx context.Context, agent, sid string) []msgEntry {
	var out []msgEntry
	names := map[string]bool{}
	var dund []proto.PeerSession
	if sock := h.dund(); sock != "" {
		if l, err := dundWho(ctx, sock); err == nil {
			dund = l.Sessions
			for _, p := range dund {
				names[p.Name] = true
			}
		}
	}
	byID := map[string]int{}
	for _, a := range h.s.agentList() {
		an := a.Name
		a.mu.Lock()
		dun := a.isDun()
		ids := make([]string, 0, len(a.sessions))
		for id, s := range a.sessions {
			if s.info != nil {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		for _, id := range ids {
			s := a.sessions[id]
			e := msgEntry{ID: id, Agent: an, Workspace: s.cwd, Where: "dun-acp", You: an == agent && id == sid}
			switch {
			case s.asleep():
				e.State = "asleep"
			case s.prompting:
				e.State = "working"
			default:
				e.State = "idle"
			}
			if dun {
				aid := id
				if s.agentID != "" {
					aid = s.agentID
				}
				for _, p := range dund {
					if p.ID == aid {
						e.Name, e.Task, e.Where = p.Name, taskLine(p.Task), "dun-acp+dund"
					}
				}
			}
			if e.Name == "" {
				base := nameUnsafe.ReplaceAllString(filepath.Base(s.cwd), "-")
				if base == "" || base == "." || base == "-" {
					base = "session"
				}
				e.Name = base + "-" + an
				for i := 2; names[e.Name]; i++ {
					e.Name = fmt.Sprintf("%s-%s-%d", base, an, i)
				}
			}
			if e.Task == "" {
				e.Task = s.title // its dun_rename or its agent's (names.go)
			}
			names[e.Name] = true
			byID[e.ID] = len(out)
			out = append(out, e)
		}
		a.mu.Unlock()
	}
	for _, p := range dund {
		if i, ok := byID[p.ID]; ok && out[i].Where == "dun-acp+dund" {
			continue
		}
		out = append(out, msgEntry{Name: p.Name, ID: p.ID, Agent: "dun", Workspace: p.Workspace, State: p.State, Task: taskLine(p.Task), Where: "dund"})
	}
	return out
}

// dundSender is who a message through dund is from: a dun session (by its
// name), or "cli" (dun msg from a shell), which is no session.
func dundSender(from string) msgFrom {
	if from == "cli" {
		return msgFrom{Name: "dun msg (a shell)"}
	}
	return msgFrom{Name: from, Agent: "dun"}
}

// taskLine is a dund session's task as a line: a message's header (msg.go,
// dund's "[from …]") dropped, the first line, at most 80 characters.
func taskLine(t string) string {
	if strings.HasPrefix(t, "[Message from") || strings.HasPrefix(t, "[from ") {
		if _, rest, ok := strings.Cut(t, "\n\n"); ok {
			t = rest
		} else if _, rest, ok := strings.Cut(t, "]"); ok {
			t = rest
		} else {
			t = "" // a header dund cut short
		}
	}
	t, _, _ = strings.Cut(strings.TrimSpace(t), "\n")
	if r := []rune(t); len(r) > 80 {
		t = string(r[:79]) + "…"
	}
	return t
}

// msgRemote is the hook for "<host>/<name>": another host of the system,
// over its tunnel (not built).
func msgRemote(to string) error {
	host, _, _ := strings.Cut(to, "/")
	return fmt.Errorf("%s is on host %s: messages between hosts are not built yet (same host only)", to, host)
}

// find is the entry to names, by name or id.
func find(es []msgEntry, to string) (msgEntry, bool) {
	for _, e := range es {
		if e.Name == to {
			return e, true
		}
	}
	for _, e := range es {
		if e.ID == to {
			return e, true
		}
	}
	return msgEntry{}, false
}

// sendResult is what a send did: the reply, or what happened.
type sendResult struct {
	To     string `json:"to"`
	Detail string `json:"detail"`
	Reply  string `json:"reply,omitempty"`
}

// send sends text from the session (agent, sid) to to, and waits up to wait
// for its reply (0: send only).
func (h *msgHub) send(ctx context.Context, agent, sid, to, text string, noWake bool, wait time.Duration) (sendResult, error) {
	text = strings.TrimSpace(text)
	if to == "" || text == "" {
		return sendResult{}, errors.New("a session and a text are required")
	}
	if strings.Contains(to, "/") {
		return sendResult{}, msgRemote(to)
	}
	es := h.who(ctx, agent, sid)
	e, ok := find(es, to)
	if !ok {
		return sendResult{}, fmt.Errorf("no session %s (dun_sessions lists them)", to)
	}
	if e.You {
		return sendResult{}, errors.New("that is this session")
	}
	from := msgFrom{Name: "person", Agent: ""}
	if me, ok := findSelf(es); ok {
		from = msgFrom{Name: me.Name, ID: me.ID, Agent: me.Agent}
	}
	if e.Where == "dund" {
		return h.sendDund(ctx, from, e, text, noWake, wait)
	}
	a := h.s.agent(e.Agent)
	if a == nil {
		return sendResult{}, fmt.Errorf("no agent %s", e.Agent)
	}
	return a.deliver(ctx, e.ID, from, text, noWake, wait, e.Name)
}

func findSelf(es []msgEntry) (msgEntry, bool) {
	for _, e := range es {
		if e.You {
			return e, true
		}
	}
	return msgEntry{}, false
}

// msgBlock is a message as a content block: its header for the model, its
// text, and its sender in _meta (a desk shows "from <name>" and the text).
func msgBlock(from msgFrom, text string) json.RawMessage {
	who := from.Name
	if from.Agent != "" {
		who = fmt.Sprintf("%s (a %s session, id %s)", from.Name, from.Agent, from.ID)
	}
	head := fmt.Sprintf("[Message from %s, through dun-acp. Your reply in this turn goes back to it; dun_send reaches it later.]", who)
	b, _ := json.Marshal(map[string]any{"type": "text", "text": head + "\n\n" + text, "_meta": map[string]any{metaFrom: from}})
	return b
}

// msgOf is the message id a user_message_chunk's block carries, if any.
func msgOf(params json.RawMessage) (sid, kind, text, msgID string) {
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind    string `json:"sessionUpdate"`
			Content struct {
				Text string `json:"text"`
				Meta map[string]struct {
					Msg string `json:"msg"`
				} `json:"_meta"`
			} `json:"content"`
		} `json:"update"`
	}
	_ = json.Unmarshal(params, &p)
	return p.SessionID, p.Update.Kind, p.Update.Content.Text, p.Update.Content.Meta[metaFrom].Msg
}

// The waiter's modes.
const (
	waitPrompt = iota // its own prompt: the answer ends it
	waitSteer         // a steering message: from its delivery to the turn's end
	waitHeld          // held for the turn's end: from its prompt to that turn's end
)

// msgWaiter is a gateway-made client of one session for one message: it
// sends the prompt or the steering message, and reads the session's updates
// for the reply. Its send runs with a.mu held: it only queues.
type msgWaiter struct {
	sid, id string
	// startedBy: the session this client starts a session for
	// ("<agent>:<session>"; projectsrun.go startPromptedBy), kept on the
	// new session's log header.
	startedBy string
	mu        sync.Mutex
	q         []msg
	wake      chan struct{}
}

func (w *msgWaiter) send(m msg) {
	w.mu.Lock()
	w.q = append(w.q, m)
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *msgWaiter) next(ctx context.Context) (msg, bool) {
	for {
		w.mu.Lock()
		if len(w.q) > 0 {
			m := w.q[0]
			w.q = w.q[1:]
			w.mu.Unlock()
			return m, true
		}
		w.mu.Unlock()
		select {
		case <-w.wake:
		case <-ctx.Done():
			return msg{}, false
		}
	}
}

// gatewayPeer sends the prompts of held messages: a client no desk is, so
// their turn's end goes to every desk (and waiter) as a note.
type gatewayPeer struct{}

func (gatewayPeer) send(msg) {}

var theGatewayPeer peer = gatewayPeer{}

// deliver gives session sid a message from another session, and waits up
// to wait for the reply. name is the session's in the namespace.
func (a *Agent) deliver(ctx context.Context, sid string, from msgFrom, text string, noWake bool, wait time.Duration, name string) (sendResult, error) {
	res := sendResult{To: name}
	w := &msgWaiter{sid: sid, id: "msg-" + newConnID(), wake: make(chan struct{}, 1)}
	from.Msg = w.id
	block := msgBlock(from, text)
	a.mu.Lock()
	s := a.sessions[sid]
	if s == nil || s.info == nil {
		a.mu.Unlock()
		return res, fmt.Errorf("no session %s", name)
	}
	idle := !s.prompting && s.steerTurn == ""
	mode := waitPrompt
	switch {
	case noWake && idle:
		s.nextPrompt = append(s.nextPrompt, block)
		a.mu.Unlock()
		res.Detail = "queued: it reads it with its next prompt (not woken)"
		return res, nil
	case idle:
		res.Detail = "sent as a prompt"
		if s.asleep() {
			res.Detail = "sent as a prompt; its agent was asleep and is woken"
		}
		a.peers[w] = true
		a.fromClientLocked(w, request(1, "session/prompt", map[string]any{"sessionId": sid, "prompt": []json.RawMessage{block}}))
	default:
		mode = waitSteer
		res.Detail = "sent during its turn"
		a.peers[w] = true
		a.fromClientLocked(w, request(1, methodSteering, map[string]any{"sessionId": sid, "prompt": []json.RawMessage{block}, "_meta": map[string]any{steerIDKey: w.id}}))
	}
	notes := a.steerNotes()
	a.mu.Unlock()

	done := make(chan sendResult, 1)
	fail := make(chan error, 1)
	go func() {
		defer a.detach(w)
		ctx, cancel := context.WithTimeout(context.Background(), max(wait, time.Second)+5*time.Minute)
		defer cancel()
		var reply strings.Builder
		started := mode == waitPrompt
		for {
			m, ok := w.next(ctx)
			if !ok {
				return
			}
			switch {
			case m.isResponse() && string(m.get("id")) == "1":
				_, failed := m.lookup("error")
				switch {
				case mode == waitPrompt && failed:
					fail <- fmt.Errorf("%s refused it: %s", name, m.get("error"))
					return
				case mode == waitPrompt:
					r := res
					r.Reply = strings.TrimSpace(reply.String())
					done <- r
					return
				case failed && errorCode(m) == codeMethodNotFound:
					// No steering: held for the turn's end, then a prompt.
					mode = waitHeld
					a.mu.Lock()
					if s := a.sessions[sid]; s != nil {
						s.held = append(s.held, block)
						if !s.prompting {
							a.flushHeld(s)
						}
					}
					a.mu.Unlock()
				case failed:
					fail <- fmt.Errorf("%s refused it: %s", name, m.get("error"))
					return
				case !notes:
					started = true // logged on the answer (steer.go)
				}
			case m.method() == "session/update":
				msid, kind, text, id := msgOf(m.get("params"))
				if msid != sid {
					continue
				}
				if kind == "user_message_chunk" && id == w.id {
					started = true
				}
				if started && kind == "agent_message_chunk" {
					reply.WriteString(text)
				}
			case m.method() == notePromptDone && started && mode != waitPrompt:
				if m.sessionID() != sid {
					continue
				}
				r := res
				r.Reply = strings.TrimSpace(reply.String())
				done <- r
				return
			}
		}
	}()
	if wait <= 0 {
		select {
		case err := <-fail:
			return res, err
		case <-time.After(50 * time.Millisecond):
			return res, nil
		}
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case r := <-done:
		if r.Reply == "" {
			r.Detail += "; its turn ended with no text"
		}
		return r, nil
	case err := <-fail:
		return res, err
	case <-t.C:
		res.Detail += fmt.Sprintf("; no reply within %s (it may still answer in its session)", wait)
		return res, nil
	case <-ctx.Done():
		return res, ctx.Err()
	}
}

const codeMethodNotFound = -32601

func errorCode(m msg) int {
	var e struct {
		Code int `json:"code"`
	}
	_ = json.Unmarshal(m.get("error"), &e)
	return e.Code
}

// request is a JSON-RPC request the gateway makes.
func request(id int, method string, params any) msg {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	var m msg
	_ = json.Unmarshal(b, &m)
	return m
}

// flushHeld sends the messages held for s's turn's end as one prompt.
// a.mu is held.
func (a *Agent) flushHeld(s *session) {
	if len(s.held) == 0 || s.prompting || s.steerTurn != "" || s.reloadAfterTurn {
		return
	}
	blocks := s.held
	s.held = nil
	a.fromClientLocked(theGatewayPeer, request(1, "session/prompt", map[string]any{"sessionId": s.id, "prompt": blocks}))
}

// withHeld puts the messages that wait for s's next prompt (no_wake) before
// that prompt's blocks. a.mu is held.
func withHeld(s *session, m msg) msg {
	if len(s.nextPrompt) == 0 {
		return m
	}
	var p map[string]json.RawMessage
	if json.Unmarshal(m.get("params"), &p) != nil || p == nil {
		return m
	}
	var blocks []json.RawMessage
	_ = json.Unmarshal(p["prompt"], &blocks)
	p["prompt"], _ = json.Marshal(append(append([]json.RawMessage(nil), s.nextPrompt...), blocks...))
	s.nextPrompt = nil
	out := m.withID(m.get("id"))
	out.f["params"], _ = json.Marshal(p)
	return out
}

// withNotices puts the notices that wait for s's next prompt (its plan's,
// taskHub.Tell) before that prompt's blocks, as one block. a.mu is held.
func (a *Agent) withNotices(s *session, m msg) msg {
	if a.sys == nil {
		return m
	}
	text := a.sys.noticesFor(a.Name, s.id)
	if text == "" {
		return m
	}
	var p map[string]json.RawMessage
	if json.Unmarshal(m.get("params"), &p) != nil || p == nil {
		return m
	}
	var blocks []json.RawMessage
	_ = json.Unmarshal(p["prompt"], &blocks)
	p["prompt"], _ = json.Marshal(append([]json.RawMessage{textBlock(text)}, blocks...))
	out := m.withID(m.get("id"))
	out.f["params"], _ = json.Marshal(p)
	return out
}

// ---- dund

// dundAsk sends one command on a new connection to dund's socket and
// returns the event that answers it.
func dundAsk(ctx context.Context, sock string, payload any) (proto.Event, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", sock)
	if err != nil {
		return proto.Event{}, err
	}
	defer c.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	} else {
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	}
	cmd := proto.NewCommand("dun-acp", payload)
	if err := json.NewEncoder(c).Encode(cmd); err != nil {
		return proto.Event{}, err
	}
	dec := json.NewDecoder(bufio.NewReader(c))
	for {
		var ev proto.Event
		if err := dec.Decode(&ev); err != nil {
			return ev, err
		}
		if ev.Re != cmd.CID {
			continue
		}
		if a, ok := ev.Payload.(*proto.Ack); ok && a.Error != "" {
			return ev, errors.New(a.Error)
		}
		return ev, nil
	}
}

func dundWho(ctx context.Context, sock string) (*proto.MsgWhoList, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ev, err := dundAsk(ctx, sock, &proto.MsgWho{})
	if err != nil {
		return nil, err
	}
	l, ok := ev.Payload.(*proto.MsgWhoList)
	if !ok {
		return nil, fmt.Errorf("dund answered %s", ev.Type)
	}
	return l, nil
}

// sendDund sends to a session dund runs, as the listener named for the
// sender (so its dun_msg reply comes back), and waits for that reply.
func (h *msgHub) sendDund(ctx context.Context, from msgFrom, e msgEntry, text string, noWake bool, wait time.Duration) (sendResult, error) {
	res := sendResult{To: e.Name}
	sock := h.dund()
	if sock == "" {
		return res, errors.New("dund is not running")
	}
	l := h.listener(sock, from)
	var replies chan string
	token := ""
	if l != nil {
		token = l.tokenWait(2 * time.Second)
		if wait > 0 {
			replies = l.expect(e.Name)
			defer l.unexpect(e.Name, replies)
		}
	}
	text = fmt.Sprintf("[from %s, a %s session under dun-acp; dunctl msg %s reaches it]\n\n%s", from.Name, from.Agent, from.Name, text)
	ev, err := dundAsk(ctx, sock, &proto.MsgSend{Token: token, To: e.ID, Text: text, NoWake: noWake})
	if err != nil {
		return res, err
	}
	if s, ok := ev.Payload.(*proto.MsgSent); ok {
		res.Detail = s.Detail
	}
	if replies == nil {
		return res, nil
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case r := <-replies:
		res.Reply = r
	case <-t.C:
		res.Detail += fmt.Sprintf("; no reply within %s (a dun session replies with dunctl msg)", wait)
	case <-ctx.Done():
		return res, ctx.Err()
	}
	return res, nil
}

// dundListener holds a name in dund for a gateway session: what dund
// delivers to it goes to the session as a message, or to a sender waiting
// for that reply.
type dundListener struct {
	name  string
	agent string
	sid   string
	h     *msgHub
	conn  net.Conn
	mu    sync.Mutex
	token string
	ready chan struct{}
	waits map[string][]chan string // replies awaited, by the sender's name
}

func (l *dundListener) tokenWait(d time.Duration) string {
	select {
	case <-l.ready:
	case <-time.After(d):
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.token
}

func (l *dundListener) expect(from string) chan string {
	ch := make(chan string, 1)
	l.mu.Lock()
	l.waits[from] = append(l.waits[from], ch)
	l.mu.Unlock()
	return ch
}

func (l *dundListener) unexpect(from string, ch chan string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ws := l.waits[from]
	for i, c := range ws {
		if c == ch {
			l.waits[from] = append(ws[:i:i], ws[i+1:]...)
			break
		}
	}
}

// listener is the dund listener for the gateway session from, made on
// first use; nil when dund refuses the name.
func (h *msgHub) listener(sock string, from msgFrom) *dundListener {
	if from.ID == "" || from.Agent == "" {
		return nil
	}
	h.mu.Lock()
	if l := h.lis[from.Name]; l != nil {
		h.mu.Unlock()
		return l
	}
	c, err := net.Dial("unix", sock)
	if err != nil {
		h.mu.Unlock()
		return nil
	}
	l := &dundListener{name: from.Name, agent: from.Agent, sid: from.ID, h: h, conn: c, ready: make(chan struct{}), waits: map[string][]chan string{}}
	h.lis[from.Name] = l
	h.mu.Unlock()
	go l.run()
	return l
}

func (l *dundListener) run() {
	defer func() {
		l.conn.Close()
		l.h.mu.Lock()
		if l.h.lis[l.name] == l {
			delete(l.h.lis, l.name)
		}
		l.h.mu.Unlock()
	}()
	enc := json.NewEncoder(l.conn)
	if enc.Encode(proto.NewCommand("listen", &proto.MsgListen{Name: l.name, Ack: true})) != nil {
		return
	}
	dec := json.NewDecoder(bufio.NewReader(l.conn))
	for {
		var ev proto.Event
		if err := dec.Decode(&ev); err != nil {
			return
		}
		switch p := ev.Payload.(type) {
		case *proto.Ack:
			if p.Error != "" {
				l.h.s.Logf("dun-acp: dund refused %s as a listener: %s", l.name, p.Error)
				return
			}
		case *proto.MsgToken:
			l.mu.Lock()
			l.token = p.Token
			l.mu.Unlock()
			close(l.ready)
		case *proto.MsgIn:
			l.mu.Lock()
			var ch chan string
			if ws := l.waits[p.From]; len(ws) > 0 {
				ch, l.waits[p.From] = ws[0], ws[1:]
			}
			l.mu.Unlock()
			if ch != nil {
				ch <- p.Text
			} else if a := l.h.s.agent(l.agent); a != nil {
				go func(from, text string) {
					_, err := a.deliver(context.Background(), l.sid, dundSender(from), text, false, 0, l.name)
					if err != nil {
						l.h.s.Logf("dun-acp: a message from %s to %s: %v", from, l.name, err)
					}
				}(p.From, p.Text)
			}
			if p.Seq > 0 {
				_ = enc.Encode(proto.NewCommand("", &proto.MsgAck{Name: l.name, Seq: p.Seq}))
			}
		}
	}
}

// listen makes a dund listener for every gateway session not already a
// dund session, so dun sessions see them in dun_list and reach them with
// dun_msg; and drops those of sessions that are gone.
func (h *msgHub) listen(ctx context.Context) {
	sock := h.dund()
	if sock == "" {
		return
	}
	live := map[string]bool{}
	for _, e := range h.who(ctx, "", "") {
		if e.Where != "dun-acp" {
			continue
		}
		live[e.Name] = true
		h.listener(sock, msgFrom{Name: e.Name, ID: e.ID, Agent: e.Agent})
	}
	h.mu.Lock()
	for n, l := range h.lis {
		if !live[n] {
			l.conn.Close()
		}
	}
	h.mu.Unlock()
}

func (h *msgHub) loop(stop <-chan struct{}) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			h.mu.Lock()
			for _, l := range h.lis {
				l.conn.Close()
			}
			h.mu.Unlock()
			return
		case <-t.C:
			h.listen(context.Background())
			if sock := h.dund(); sock != "" {
				h.s.learnLiveOrigins(context.Background(), sock) // dundsessions.go
			}
			h.s.pushSide(context.Background()) // dund's schedule, when it changed (sidebar.go)
		}
	}
}

// ---- the tools

const msgInstructions = "Sessions on this host, any agent's (dun, Claude, Codex, …): dun_sessions lists them; dun_send messages one and waits for its reply (timeout_s 0: send only). A message reaches the other session's model as the person's, marked with your session's name."

func msgTools() []map[string]any {
	return []map[string]any{
		{"name": "dun_sessions", "description": "List the sessions on this host you can message, any agent's: name, agent, state, workspace. Yours is marked.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
		{"name": "dun_send", "description": "Send a message to a session (its name or id from dun_sessions) and wait for its reply. An idle session gets it as a prompt; a busy one during its turn.",
			"inputSchema": map[string]any{"type": "object", "required": []string{"session", "text"}, "properties": map[string]any{
				"session":   map[string]any{"type": "string", "description": "the session's name or id (dun_sessions lists them)"},
				"text":      map[string]any{"type": "string"},
				"timeout_s": map[string]any{"type": "integer", "description": "how long to wait for the reply, in seconds (default 600; 0 sends only)"},
				"no_wake":   map[string]any{"type": "boolean", "description": "do not start a turn for an idle session: it reads the message with its next prompt"},
			}}},
	}
}

func whoText(es []msgEntry) string {
	if len(es) == 0 {
		return "no sessions"
	}
	var b strings.Builder
	for _, e := range es {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s", e.Name, e.Agent, e.State, e.Workspace)
		if e.Task != "" {
			fmt.Fprintf(&b, "\ttask: %s", e.Task)
		}
		if e.You {
			b.WriteString("\t(you)")
		}
		fmt.Fprintf(&b, "\tid %s\n", e.ID)
	}
	return b.String()
}

func sentText(r sendResult) string {
	if r.Reply != "" {
		return fmt.Sprintf("%s replied:\n\n%s", r.To, r.Reply)
	}
	return fmt.Sprintf("sent to %s (%s)", r.To, r.Detail)
}

// msgArgs are dun_send's and msg.send's.
type msgArgs struct {
	Session  string `json:"session"`
	To       string `json:"to"`
	Text     string `json:"text"`
	TimeoutS *int   `json:"timeout_s"`
	NoWake   bool   `json:"no_wake"`
}

func (p msgArgs) wait(dflt time.Duration) time.Duration {
	if p.TimeoutS == nil {
		return dflt
	}
	return min(time.Duration(max(0, *p.TimeoutS))*time.Second, msgWaitMax)
}

func (h *msgHub) callTool(ctx context.Context, b mcpBinding, name string, raw json.RawMessage) any {
	switch name {
	case "dun_sessions":
		return toolText(whoText(h.who(ctx, b.agent, b.sid)))
	case "dun_send":
		var p msgArgs
		if err := json.Unmarshal(raw, &p); err != nil {
			return toolErr("arguments: " + err.Error())
		}
		if p.Session == "" {
			p.Session = p.To
		}
		r, err := h.send(ctx, b.agent, b.sid, p.Session, p.Text, p.NoWake, p.wait(msgWaitDefault))
		if err != nil {
			return toolErr(err.Error())
		}
		return toolText(sentText(r))
	}
	if r, ok := h.s.projectTool(ctx, b, name, raw); ok { // projectsrun.go
		return r
	}
	if r, ok := h.s.loopTool(ctx, b, name, raw); ok { // loops.go, names.go
		return r
	}
	return toolErr("no tool " + name)
}

func (h *msgHub) mcpAnswer(ctx context.Context, b mcpBinding, method string, raw json.RawMessage) (any, *mcpError) {
	switch method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(raw, &p)
		v := mcpProtocols[0]
		for _, x := range mcpProtocols {
			if x == p.ProtocolVersion {
				v = x
			}
		}
		return map[string]any{"protocolVersion": v, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": msgServerName, "title": "dun-acp messages", "version": "1"}, "instructions": msgInstructions + projectsInstructions + loopsInstructions}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": append(append(msgTools(), projectTools()...), loopTools()...)}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &mcpError{-32602, "params: " + err.Error()}
		}
		return h.callTool(ctx, b, p.Name, p.Arguments), nil
	}
	return nil, &mcpError{-32601, "method not found: " + method}
}

// serveMsgMCP is POST /msg/mcp, the messaging MCP server: as
// /browser/mcp, with the same per-session secret.
func (s *Server) serveMsgMCP(w http.ResponseWriter, r *http.Request) {
	s.serveMCPWith(w, r, s.msg.mcpAnswer)
}

// offerMsg adds the messaging MCP server to a session/new or session/load
// beside the browser's, with the same secret (bound by bindMCP). a.mu is
// held.
func (a *Agent) offerMsg(m msg, secret string) msg {
	return a.offerServer(m, secret, msgServerName, "/msg/mcp") // sysmcp.go
}

// ---- msg.who and msg.send on the mcpx socket (`dun msg` in a session)

func (h *msgHub) ctlMethods() map[string]func(ctx context.Context, agent, sid string, params json.RawMessage) (any, error) {
	return map[string]func(ctx context.Context, agent, sid string, params json.RawMessage) (any, error){
		"msg.who": func(ctx context.Context, agent, sid string, _ json.RawMessage) (any, error) {
			es := h.who(ctx, agent, sid)
			return map[string]any{"sessions": es, "listeners": []string{}}, nil
		},
		"msg.send": func(ctx context.Context, agent, sid string, params json.RawMessage) (any, error) {
			var p msgArgs
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, &ctl.Error{Message: "params: " + err.Error(), Code: ctl.CodeBadRequest}
			}
			if p.To == "" {
				p.To = p.Session
			}
			return h.send(ctx, agent, sid, p.To, p.Text, p.NoWake, p.wait(0))
		},
	}
}
