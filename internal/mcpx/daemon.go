// Package mcpx is a unix-socket daemon that holds one persistent MCP session
// per configured server and keeps each server's auth (env, bearer, token_cmd,
// OAuth) on the daemon side. Clients — the CLI, the Python module — talk to the
// socket with a per-connection bearer and never see a server's token.
//
// The daemon is a thin client of agentkit's mcpmgr: one Manager, one
// StartServer per server, so "one session per server, reused across calls"
// falls out of mcpmgr's one-session-per-StartServer model rather than being
// re-implemented here. Server config comes from internal/mcpserver; the
// mapping from a resolved mcpserver.Server to an mcpmgr.MCPConfig (and the
// auth that carries with it) mirrors internal/harness/servers_runtime.go.
package mcpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/oauth"
)

// DefaultTimeout is the tool-discovery timeout for a server that sets none,
// in seconds. Matches dun's default (harness/servers_runtime.go).
const DefaultTimeout = 90

// Server is one configured MCP server, as mcpserver resolves it: the command
// (stdio) or the URL (Streamable HTTP), its env, its auth, its timeout.
//
// It is a copy of mcpserver.Server's fields the daemon needs, so the daemon
// package does not import mcpserver's full resolve machinery — a caller that
// has a resolved []mcpserver.Server hands them in via NewFromSpecs. The two
// are kept in step by NewFromSpecs, which is the only production path.
type Server struct {
	ID      string
	Command string
	Args    []string
	URL     string
	// Headers carry a remote server's static headers; Bearer adds an
	// Authorization header on top.
	Headers map[string]string
	Bearer  string
	// Env entries are "KEY=value"; a value that is only "$NAME" or "${NAME}"
	// is read from the daemon's environment at start, as mcpserver does.
	Env      []string
	TokenCmd string
	OAuth    oauth.Source // non-nil: a logged-in OAuth server; the daemon holds its tokens
	Timeout  int          // seconds; 0 uses DefaultTimeout
}

// NewFromSpecs maps resolved mcpserver.Server values to the daemon's Server
// values, carrying the auth the harness would have carried (Bearer, TokenCmd,
// OAuth, env refs). This is the seam where "reads the server config from
// internal/mcpserver" is real: the daemon does not invent server config.
func NewFromSpecs(specs []mcpserver.Server, oauthFor func(mcpserver.Server) oauth.Source) ([]Server, error) {
	out := make([]Server, 0, len(specs))
	for _, s := range specs {
		srv := Server{
			ID:       s.ID,
			Command:  s.Command,
			Args:     s.Args,
			URL:      s.URL,
			Headers:  s.Headers,
			Bearer:   s.Bearer,
			Env:      s.Env,
			TokenCmd: s.TokenCmd,
			Timeout:  s.Timeout,
		}
		if oauthFor != nil {
			srv.OAuth = oauthFor(s)
		}
		out = append(out, srv)
	}
	return out, nil
}

// Daemon holds the one Manager and the set of live client bearers.
type Daemon struct {
	mgr     *mcpmgr.Manager
	servers []Server
	version string

	mu     sync.Mutex
	tokens map[string]struct{}
}

// New builds a daemon for the given servers. It does not start them; call
// Start.
func New(servers []Server, version string) *Daemon {
	return &Daemon{
		mgr:     mcpmgr.NewManager(),
		servers: servers,
		version: version,
		tokens:  map[string]struct{}{},
	}
}

// Start starts every configured server and waits for its tools, the way the
// harness does. A server that fails to start is recorded, not fatal: the
// daemon serves the ones that are up and reports the rest via /servers.
func (d *Daemon) Start(ctx context.Context) []error {
	var errs []error
	for _, s := range d.servers {
		cfg, err := d.mcpConfig(s)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.ID, err))
			continue
		}
		if err := d.mgr.StartServer(ctx, cfg); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.ID, err))
			continue
		}
		if err := d.waitTools(ctx, s); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.ID, err))
			continue
		}
	}
	return errs
}

// waitTools blocks until the server's tools are discovered or the timeout.
func (d *Daemon) waitTools(ctx context.Context, s Server) error {
	timeout := time.Duration(s.Timeout) * time.Second
	if s.Timeout <= 0 {
		timeout = DefaultTimeout * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		if d.mgr.ServerReady(s.ID) {
			return nil
		}
		select {
		case <-ctx.Done():
			if err := d.mgr.ServerReadyErr(s.ID); err != nil {
				return err
			}
			return fmt.Errorf("timed out waiting for %s's tools", s.ID)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// Close tears down every server.
func (d *Daemon) Close() { d.mgr.Close() }

// mcpConfig maps one Server to an mcpmgr.MCPConfig, carrying its auth. This is
// the heart of "daemon-held auth": the env, bearer, token command and OAuth
// source all land here, on the daemon, and none of them is ever sent to a
// client.
func (d *Daemon) mcpConfig(s Server) (mcpmgr.MCPConfig, error) {
	cfg := mcpmgr.MCPConfig{
		ID:      s.ID,
		Name:    s.ID,
		Command: s.Command,
		Args:    s.Args,
		Env:     resolveEnvRefs(s.Env),
		URL:     s.URL,
		Headers: s.Headers,
	}
	if s.Timeout > 0 {
		cfg.Timeout = s.Timeout
	}
	if s.Bearer != "" {
		h := map[string]string{}
		for k, v := range s.Headers {
			h[k] = v
		}
		h["Authorization"] = "Bearer " + s.Bearer
		cfg.Headers = h
	}
	if s.TokenCmd != "" {
		cfg.Authorization, cfg.OnUnauthorized = tokenCmd(s.TokenCmd)
	}
	if s.OAuth != nil {
		cfg.Authorization = s.OAuth.Authorization
		cfg.OnUnauthorized = s.OAuth.OnUnauthorized
	}
	return cfg, nil
}

// tokenCmd runs the command to get a bearer token, on connect and again after
// a 401, mirroring the harness. stdout is the token.
func tokenCmd(cmd string) (func(context.Context) (string, error), func(context.Context, string) error) {
	var (
		mu    sync.Mutex
		token string
	)
	run := func(ctx context.Context) (string, error) {
		c := exec.CommandContext(ctx, "sh", "-c", cmd)
		out, err := c.Output()
		if err != nil {
			return "", fmt.Errorf("token command: %w", err)
		}
		return strings.TrimSpace(string(out)), nil
	}
	return func(ctx context.Context) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			if token == "" {
				t, err := run(ctx)
				if err != nil {
					return "", err
				}
				token = t
			}
			return "Bearer " + token, nil
		}, func(ctx context.Context, _ string) error {
			fresh, err := run(ctx)
			if err != nil {
				return err
			}
			mu.Lock()
			token = fresh
			mu.Unlock()
			return nil
		}
}

// resolveEnvRefs reads each "KEY=$NAME"/"KEY=${NAME}" from the daemon's
// environment, as mcpserver.envRefs does. Only a value that is wholly one
// reference is substituted; "a$b" stays as written.
var envRef = regexp.MustCompile(`^\$(?:\{([A-Za-z_][A-Za-z0-9_]*)\}|([A-Za-z_][A-Za-z0-9_]*)$)`)

func resolveEnvRefs(env []string) []string {
	if env == nil {
		return nil
	}
	out := make([]string, len(env))
	for i, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if m := envRef.FindStringSubmatch(v); ok && m != nil {
			v = os.Getenv(m[1] + m[2])
		}
		out[i] = k + "=" + v
		if !ok {
			out[i] = kv
		}
	}
	return out
}

// mint issues a fresh random client bearer.
func (d *Daemon) mint() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	tok := hex.EncodeToString(b)
	d.mu.Lock()
	d.tokens[tok] = struct{}{}
	d.mu.Unlock()
	return tok
}

func (d *Daemon) valid(tok string) bool {
	d.mu.Lock()
	_, ok := d.tokens[tok]
	d.mu.Unlock()
	return ok
}

// Handler is the daemon's HTTP surface. /health is open; everything else
// requires a bearer minted via /connect.
func (d *Daemon) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", d.handleHealth)
	mux.HandleFunc("POST /connect", d.handleConnect)
	mux.HandleFunc("GET /servers", d.guard(d.handleServers))
	mux.HandleFunc("GET /tools", d.guard(d.handleTools))
	mux.HandleFunc("POST /call", d.guard(d.handleCall))
	return mux
}

func (d *Daemon) guard(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok, ok := bearer(r)
		if !ok || !d.valid(tok) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("unauthorized: no valid mcpx bearer"))
			return
		}
		h(w, r)
	}
}

func bearer(r *http.Request) (string, bool) {
	a := r.Header.Get("Authorization")
	if len(a) > len("Bearer ") && strings.EqualFold(a[:7], "Bearer ") {
		return strings.TrimSpace(a[7:]), true
	}
	return "", false
}

func (d *Daemon) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": d.version})
}

func (d *Daemon) handleConnect(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"token": d.mint()})
}

type serverStatus struct {
	ID    string `json:"id"`
	Ready bool   `json:"ready"`
	Error string `json:"error,omitempty"`
	Tools int    `json:"tools"`
}

func (d *Daemon) handleServers(w http.ResponseWriter, _ *http.Request) {
	var out []serverStatus
	for _, s := range d.servers {
		st := serverStatus{ID: s.ID, Ready: d.mgr.ServerReady(s.ID)}
		if err := d.mgr.ServerReadyErr(s.ID); err != nil {
			st.Error = err.Error()
		}
		for _, t := range d.mgr.GetTools() {
			if t.ServerID == s.ID {
				st.Tools++
			}
		}
		out = append(out, st)
	}
	writeJSON(w, http.StatusOK, map[string]any{"servers": out})
}

type tool struct {
	ServerID    string         `json:"server"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema,omitempty"`
}

func (d *Daemon) handleTools(w http.ResponseWriter, _ *http.Request) {
	var out []tool
	for _, t := range d.mgr.GetTools() {
		out = append(out, tool{ServerID: t.ServerID, Name: t.Name, Description: t.Description, InputSchema: t.InputSchema})
	}
	writeJSON(w, http.StatusOK, map[string]any{"tools": out})
}

type callReq struct {
	Server string         `json:"server"`
	Tool   string         `json:"tool"`
	Args   map[string]any `json:"args"`
}

// callRes is the raw tools/call result. Content is kept verbatim (it may carry
// block types the library does not model), and StructuredContent as raw JSON,
// so a result the client cannot classify is still a result it can read.
type callRes struct {
	Content           []map[string]any `json:"content"`
	IsError           bool             `json:"is_error"`
	StructuredContent json.RawMessage  `json:"structured_content,omitempty"`
}

func (d *Daemon) handleCall(w http.ResponseWriter, r *http.Request) {
	var req callReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad request: " + err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	text, err := d.mgr.CallTool(ctx, req.Server, req.Tool, req.Args)
	if err != nil {
		status := http.StatusBadGateway
		msg := err.Error()
		if errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusGatewayTimeout
			msg = "tool call timed out"
		}
		writeJSON(w, status, map[string]any{"error": msg})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": text})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ListenAndServe binds the daemon's socket path and serves until the context
// is done. It removes a stale socket file first. A cmd (cmd/mcpx) is a thin
// wrapper over this plus its state file and --stop/--restart.
func (d *Daemon) ListenAndServe(ctx context.Context, socketPath string) error {
	if err := os.MkdirAll(dirOf(socketPath), 0o700); err != nil {
		return err
	}
	_ = os.Remove(socketPath) // stale socket from a previous run
	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: d.Handler()}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
		_ = ln.Close()
		_ = os.Remove(socketPath)
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func dirOf(p string) string {
	if i := strings.LastIndexByte(p, '/'); i > 0 {
		return p[:i]
	}
	return "."
}
