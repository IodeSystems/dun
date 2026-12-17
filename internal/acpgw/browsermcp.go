package acpgw

// The browser as an MCP server for agents. In session/new and session/load
// the gateway adds one server to the agent's mcpServers, bound to that
// session by a secret of its own: Streamable HTTP at this gateway's
// /browser/mcp, the secret as a bearer token, when the agent's
// mcpCapabilities.http says it takes HTTP; else a stdio server, the shim
// `dun-acp mcp-shim`, which carries each line to the same endpoint (every
// ACP agent takes stdio). Its tools (browsertools.go) act on the session's
// window, made on first use. The endpoint answers POST with JSON only (no
// SSE stream), which Streamable HTTP allows. Written here rather than with
// a library: initialize, ping, tools/list and tools/call are all of it, as
// in cmd/dun/mcpserve.go.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// mcpServerName is the server's name in mcpServers.
const mcpServerName = "dun-acp-browser"

// Environment of the stdio shim.
const (
	envMCPURL    = "DUN_ACP_MCP_URL"
	envMCPSecret = "DUN_ACP_MCP_SECRET"
)

// mcpBinding is one session's MCP secret.
type mcpBinding struct {
	agent   string
	sid     string // "" until session/new answers
	profile string // the session's work-style profile (workstyle.go)
	// outbox: the session's outbox is on (outboxtoggle.go); cwd its
	// folder, for the servers the gated proxy serves (outboxproxy.go).
	outbox bool
	cwd    string
}

func newSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// offerBrowser adds the browser's MCP server to a session/new or
// session/load on its way to the agent, and returns the request and the
// secret it holds ("" when no browser is offered: a gateway that does not
// know its own URL). a.mu is held.
//
// The server's URL is this gateway's own, which an agent on this host
// reaches. An agent whose command runs it elsewhere (ssh) cannot; and when
// a session's workspace host differs from its agent's (docs/dun-acp.md
// "Many hosts as built"), its browser belongs on the workspace host: this
// is where the offer would name that host's gateway (through this one's
// relay, /h/<host>/browser/mcp) instead of this one.
func (a *Agent) offerBrowser(m msg, sid string) (msg, string) {
	h := a.browser
	if h == nil {
		return m, ""
	}
	h.mu.Lock()
	self, exe := h.selfURL, h.shimExe
	h.mu.Unlock()
	if self == "" {
		return m, ""
	}
	var params map[string]json.RawMessage
	if json.Unmarshal(m["params"], &params) != nil || params == nil {
		return m, ""
	}
	var servers []json.RawMessage
	_ = json.Unmarshal(params["mcpServers"], &servers)
	for _, s := range servers {
		var x struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(s, &x) == nil && x.Name == mcpServerName {
			return m, "" // the desk's own, or one already added
		}
	}
	secret := newSecret()
	endpoint := self + "/browser/mcp"
	var server any
	if mcpHTTP(a.initRes) {
		server = map[string]any{"type": "http", "name": mcpServerName, "url": endpoint,
			"headers": []any{map[string]string{"name": "Authorization", "value": "Bearer " + secret}}}
	} else {
		if exe == "" {
			exe, _ = os.Executable()
		}
		if exe == "" {
			return m, ""
		}
		server = map[string]any{"name": mcpServerName, "command": exe, "args": []string{"mcp-shim"},
			"env": []any{map[string]string{"name": envMCPURL, "value": endpoint}, map[string]string{"name": envMCPSecret, "value": secret}}}
	}
	b, _ := json.Marshal(server)
	params["mcpServers"], _ = json.Marshal(append(servers, b))
	out := make(msg, len(m))
	for k, v := range m {
		out[k] = v
	}
	out["params"], _ = json.Marshal(params)
	h.mu.Lock()
	h.mcp[secret] = &mcpBinding{agent: a.Name, sid: sid, profile: a.profileFor(sid, m), outbox: a.outboxFor(sid, m), cwd: a.sessionCwd(sid, m)}
	h.mu.Unlock()
	out = a.offerGated(out, secret, sid, a.setupFor(sid, a.sessionCwd(sid, m)).inlineIDs) // outboxproxy.go
	return a.offerSys(a.offerMsg(out, secret), secret, sid), secret                       // msg.go, sysmcp.go
}

// mcpHTTP reports whether an initialize answer says the agent takes MCP
// servers over HTTP.
func mcpHTTP(initRes json.RawMessage) bool {
	var r struct {
		Caps struct {
			MCP struct {
				HTTP bool `json:"http"`
			} `json:"mcpCapabilities"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(initRes, &r)
	return r.Caps.MCP.HTTP
}

// bindMCP binds an offered secret to the session the agent answered with,
// or forgets it when the agent refused.
func (h *browserHub) bindMCP(secret, agent, sid, answered string, failed bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.mcp[secret]
	if b == nil {
		return
	}
	if sid == "" {
		sid = answered
	}
	if failed || sid == "" {
		delete(h.mcp, secret)
		return
	}
	b.agent, b.sid = agent, sid
}

func (h *browserHub) binding(secret string) (mcpBinding, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, b := range h.mcp {
		if subtle.ConstantTimeCompare([]byte(k), []byte(secret)) == 1 {
			return *b, true
		}
	}
	return mcpBinding{}, false
}

// noteBrowser is the notification that tells a session's desks about its
// browser window: on the agent's first use ("opened") and when it asks the
// person something ("ask"); a desk not showing the window opens it beside
// the session. Also when the session is given a window ("given") or loses
// it ("lost", browserowner.go), for the desks' record of who owns what.
const noteBrowser = "_dunacp/browser"

// announce tells w's session's desks about it.
func (h *browserHub) announce(w *bwin, reason string) {
	w.mu.Lock()
	agent, sid := w.agent, w.sid
	w.mu.Unlock()
	h.announceTo(agent, sid, w.ID, reason)
}

// announceTo tells agent's session sid's desks about window id: "opened",
// "ask", "given" (it owns the window now) or "lost" (it no longer does).
func (h *browserHub) announceTo(agent, sid, id, reason string) {
	if agent == "" || h.s == nil {
		return
	}
	a := h.s.agent(agent)
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.sessions[sid]; s != nil {
		s.broadcast(notification(noteBrowser, map[string]string{"sessionId": sid, "browserId": id, "reason": reason}), nil)
	}
}

// mcpProtocols are the MCP revisions the endpoint answers in; an unknown
// one gets the first.
var mcpProtocols = []string{"2025-06-18", "2025-03-26", "2024-11-05", "2025-11-25"}

type mcpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// serveMCP is POST /browser/mcp: one JSON-RPC message, answered as JSON.
// The secret is the bearer token; the gateway's own token does not open it,
// and nothing else does.
func (s *Server) serveMCP(w http.ResponseWriter, r *http.Request) {
	s.serveMCPWith(w, r, s.browsers.mcpAnswer)
}

// serveMCPWith serves one JSON-RPC message of a session's MCP server
// (the browser's, msg.go's), answered by answer.
func (s *Server) serveMCPWith(w http.ResponseWriter, r *http.Request, answer func(context.Context, mcpBinding, string, json.RawMessage) (any, *mcpError)) {
	if !s.originOK(r) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	secret, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	b, ok := s.browsers.binding(secret)
	if secret == "" || !ok {
		http.Error(w, "this is a session's MCP server: its secret is required", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST a JSON-RPC message (this server offers no SSE stream)", http.StatusMethodNotAllowed)
		return
	}
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&m); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"jsonrpc": "2.0", "id": nil, "error": mcpError{-32700, "parse error: " + err.Error()}})
		return
	}
	if len(m.ID) == 0 || m.Method == "" { // a notification, or an answer to nothing asked
		w.WriteHeader(http.StatusAccepted)
		return
	}
	result, rpcErr := answer(r.Context(), b, m.Method, m.Params)
	out := map[string]any{"jsonrpc": "2.0", "id": m.ID}
	if rpcErr != nil {
		out["error"] = rpcErr
	} else {
		out["result"] = result
	}
	if m.Method == "initialize" && rpcErr == nil {
		w.Header().Set("Mcp-Session-Id", newConnID())
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *browserHub) mcpAnswer(ctx context.Context, b mcpBinding, method string, raw json.RawMessage) (any, *mcpError) {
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
		return map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": mcpServerName, "title": "dun-acp browser", "version": "1"},
			"instructions":    browserInstructions,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": browserTools()}, nil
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

// RunMCPShim is `dun-acp mcp-shim`: an MCP server on stdio that carries
// each message to the browser's HTTP endpoint ($DUN_ACP_MCP_URL, with
// $DUN_ACP_MCP_SECRET), for an agent that takes only stdio servers.
// Requests run at once, each on its own (a tool may wait on the person),
// their answers written whole, one per line.
func RunMCPShim(in io.Reader, out io.Writer, endpoint, secret string) error {
	if endpoint == "" || secret == "" {
		return fmt.Errorf("mcp-shim: %s and %s are required (the gateway sets them)", envMCPURL, envMCPSecret)
	}
	var (
		wmu     sync.Mutex
		smu     sync.Mutex
		session string
		wg      sync.WaitGroup
	)
	client := &http.Client{Timeout: askTimeout + time.Minute}
	writeLine := func(b []byte) {
		wmu.Lock()
		defer wmu.Unlock()
		_, _ = out.Write(append(bytes.TrimSpace(b), '\n'))
	}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		line := append([]byte(nil), bytes.TrimSpace(sc.Bytes())...)
		if len(line) == 0 {
			continue
		}
		var m struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.Unmarshal(line, &m)
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(line))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("Authorization", "Bearer "+secret)
			smu.Lock()
			if session != "" {
				req.Header.Set("Mcp-Session-Id", session)
			}
			smu.Unlock()
			resp, err := client.Do(req)
			if err == nil {
				defer resp.Body.Close()
				if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
					smu.Lock()
					session = sid
					smu.Unlock()
				}
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
				switch {
				case resp.StatusCode == http.StatusAccepted || len(m.ID) == 0:
					return
				case json.Valid(b) && len(bytes.TrimSpace(b)) > 0:
					writeLine(b)
					return
				default:
					err = fmt.Errorf("the gateway answered %s: %s", resp.Status, strings.TrimSpace(string(b)))
				}
			}
			if len(m.ID) == 0 {
				return
			}
			e, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": mcpError{-32603, err.Error()}})
			writeLine(e)
		}()
	}
	wg.Wait()
	if err := sc.Err(); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// MCPShimFromEnv runs the shim with the environment the gateway gave it.
func MCPShimFromEnv() error {
	return RunMCPShim(os.Stdin, os.Stdout, os.Getenv(envMCPURL), os.Getenv(envMCPSecret))
}
