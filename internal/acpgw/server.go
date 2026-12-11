package acpgw

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// TokenProtocolPrefix carries the token in the WebSocket subprotocol, as a
// browser cannot set headers on a WebSocket: "dun-acp.token.<token>". The
// server answers with that protocol, as a browser requires.
const TokenProtocolPrefix = "dun-acp.token."

// TokenCookie carries the token for the gateway that serves the desk.
const TokenCookie = "dun_acp_token"

// Server is a gateway's HTTP side: /agents and an ACP endpoint per agent.
type Server struct {
	Token string
	// Origins a browser page may connect from, beside the gateway's own,
	// as "scheme://host:port".
	Origins []string
	Logf    func(string, ...any)

	mu     sync.Mutex
	agents map[string]*Agent
	names  []string
}

// NewServer serves cfg's agents with token.
func NewServer(cfg Config, token string, logf func(string, ...any)) *Server {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	s := &Server{Token: token, Logf: logf, agents: map[string]*Agent{}, names: cfg.Names()}
	for _, n := range s.names {
		s.agents[n] = newAgent(n, cfg.Agents[n], logf)
	}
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
	switch {
	case r.URL.Path == "/agents":
		s.serveAgents(w, r)
	case strings.HasPrefix(r.URL.Path, "/a/") && strings.HasSuffix(r.URL.Path, "/acp"):
		s.serveACP(w, r, strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/a/"), "/acp"))
	case r.URL.Path == "/":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("dun-acp gateway. The desk is not built yet; agents: /agents, ACP: /a/<agent>/acp (WebSocket).\n"))
	default:
		http.NotFound(w, r)
	}
}

// authorized reports whether r carries the token, and the subprotocol to
// answer with when it came in one.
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
}

func (s *Server) serveAgents(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	out := struct {
		RFDRevision string      `json:"rfdRevision"`
		Agents      []AgentInfo `json:"agents"`
	}{RFDRevision: RFDRevision, Agents: []AgentInfo{}}
	for _, n := range s.names {
		a := s.agents[n]
		a.mu.Lock()
		info := AgentInfo{Name: n, Running: a.proc != nil}
		if a.initRes != nil {
			info.Init = withLoadSession(a.initRes)
		}
		a.mu.Unlock()
		out.Agents = append(out.Agents, info)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// maxMessage bounds one message from a desk (images ride in prompts).
const maxMessage = 32 << 20

func (s *Server) serveACP(w http.ResponseWriter, r *http.Request, name string) {
	a := s.agents[name]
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
	c.serve(a)
}

func newConnID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Close stops every agent.
func (s *Server) Close() {
	for _, a := range s.agents {
		a.Stop()
	}
}

// conn is one desk's WebSocket.
type conn struct {
	ws    *websocket.Conn
	logf  func(string, ...any)
	out   chan []byte
	done  chan struct{}
	close sync.Once
}

// connQueue is how many messages a desk may fall behind before it is
// dropped; it reattaches with session/load.
const connQueue = 8192

var (
	pingEvery = 30 * time.Second
	readWait  = 90 * time.Second
)

func newConn(ws *websocket.Conn, logf func(string, ...any)) *conn {
	return &conn{ws: ws, logf: logf, out: make(chan []byte, connQueue), done: make(chan struct{})}
}

func (c *conn) send(m msg) {
	select {
	case <-c.done:
	case c.out <- m.bytes():
	default:
		c.logf("dun-acp: a desk fell %d messages behind; dropping it", connQueue)
		c.shut()
	}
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
		case b := <-c.out:
			_ = c.ws.SetWriteDeadline(time.Now().Add(readWait))
			if err := c.ws.WriteMessage(websocket.TextMessage, b); err != nil {
				c.shut()
				return
			}
		case <-t.C:
			if err := c.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second)); err != nil {
				c.shut()
				return
			}
		}
	}
}

func (c *conn) serve(a *Agent) {
	defer func() {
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
			ctx, cancel := context.WithTimeout(context.Background(), initTimeout+5*time.Second)
			res, err := a.initialize(ctx, c, m["params"])
			cancel()
			if err != nil {
				c.send(errorResponse(m["id"], codeInternal, err.Error()))
				continue
			}
			initialized = true
			c.send(msg{"jsonrpc": rawString("2.0"), "id": m["id"], "result": res})
			continue
		}
		if !initialized {
			if m.isRequest() {
				c.send(errorResponse(m["id"], codeInvalidRequest, "send initialize first"))
			}
			continue
		}
		a.fromClient(c, m)
	}
}
