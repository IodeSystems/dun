// Package ctl is a dun process's control socket (docs/lean.md "Control
// socket"): one JSON line request, one JSON line reply, over a unix socket
// (0600). The commands a model runs through bash (`dunctl plan …`, `dunctl agent
// …`, `dunctl ask`) are its clients; later ones (mcp.call, mcp.list) reuse it.
//
// The envelope is generic: {id, method, token, session, params} and {id,
// result | error}. Methods are namespaced ("plan.add", "agent.run", "ask").
// A token names who calls (a harness and its role); the server keeps the
// tokens, the handlers decide what a role may do.
//
// This package imports nothing of dun's, so another binary (a standalone
// client) can import it.
package ctl

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Request is one call.
type Request struct {
	ID      int64           `json:"id"`
	Method  string          `json:"method"`
	Token   string          `json:"token"`
	Session string          `json:"session,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Reply is its answer: Result, or Error.
type Reply struct {
	ID     int64           `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// Error is a refused or failed call.
type Error struct {
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// Text is the result of a call whose answer is for a reader: what the
// command prints.
type Text struct {
	Text string `json:"text"`
}

// Roles a token may have.
const (
	RoleParent = "parent" // a session's main agent: plan and agent operations
	RoleChild  = "child"  // a sub-agent: ask and its own report
)

// Caller is who a token names.
type Caller struct {
	Session string
	Role    string
	// Ref is the server owner's handle on the caller (a harness).
	Ref any
}

// Handler answers one method for caller.
type Handler func(ctx context.Context, c Caller, params json.RawMessage) (any, error)

// MaxLine bounds a request line.
const MaxLine = 1 << 20

// Server is a listening control socket.
type Server struct {
	path string
	ln   net.Listener

	mu       sync.Mutex
	tokens   map[string]Caller
	handlers map[string]Handler
	closed   bool
}

// NewToken is a random token.
func NewToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// MaxSockPath is the longest unix socket path every platform takes.
const MaxSockPath = 104

// Listen opens the socket at the first path of paths that can be made
// (too long a path, or a failed listen, tries the next), mode 0600, its
// directory 0700.
func Listen(paths ...string) (*Server, error) {
	var errs []error
	for _, p := range paths {
		if p == "" {
			continue
		}
		if len(p) > MaxSockPath {
			errs = append(errs, fmt.Errorf("%s: %d bytes, over %d", p, len(p), MaxSockPath))
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			errs = append(errs, err)
			continue
		}
		_ = os.Remove(p) // a stale one
		ln, err := net.Listen("unix", p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if err := os.Chmod(p, 0o600); err != nil {
			ln.Close()
			errs = append(errs, err)
			continue
		}
		s := &Server{path: p, ln: ln, tokens: map[string]Caller{}, handlers: map[string]Handler{}}
		go s.accept()
		return s, nil
	}
	return nil, fmt.Errorf("control socket: %w", errors.Join(errs...))
}

// Path is the socket's path.
func (s *Server) Path() string { return s.path }

// Handle sets method's handler.
func (s *Server) Handle(method string, h Handler) {
	s.mu.Lock()
	s.handlers[method] = h
	s.mu.Unlock()
}

// Allow makes token name c.
func (s *Server) Allow(token string, c Caller) {
	s.mu.Lock()
	s.tokens[token] = c
	s.mu.Unlock()
}

// Revoke forgets token.
func (s *Server) Revoke(token string) {
	s.mu.Lock()
	delete(s.tokens, token)
	s.mu.Unlock()
}

// Close stops listening and removes the socket.
func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.mu.Unlock()
	_ = s.ln.Close()
	_ = os.Remove(s.path)
}

func (s *Server) accept() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.serve(c)
	}
}

// serve answers the one request on c.
func (s *Server) serve(c net.Conn) {
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReaderSize(c, 64<<10)
	line, err := readLine(r)
	if err != nil {
		writeReply(c, Reply{Error: &Error{Message: "bad request: " + err.Error()}})
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		writeReply(c, Reply{Error: &Error{Message: "bad request: " + err.Error()}})
		return
	}
	writeReply(c, s.Dispatch(context.Background(), req))
}

// Dispatch answers req: the token is checked, then the method's handler.
func (s *Server) Dispatch(ctx context.Context, req Request) Reply {
	rep := Reply{ID: req.ID}
	s.mu.Lock()
	caller, ok := s.tokens[req.Token]
	h := s.handlers[req.Method]
	s.mu.Unlock()
	switch {
	case req.Token == "" || !ok:
		rep.Error = &Error{Message: "not allowed: the token is not one this session gave (DUN_SESSION_TOKEN)"}
		return rep
	case req.Session != "" && req.Session != caller.Session:
		rep.Error = &Error{Message: fmt.Sprintf("not allowed: the token is not for session %s", req.Session)}
		return rep
	case h == nil:
		rep.Error = &Error{Message: fmt.Sprintf("unknown method %q", req.Method)}
		return rep
	}
	res, err := h(ctx, caller, req.Params)
	if err != nil {
		rep.Error = &Error{Message: err.Error()}
		return rep
	}
	b, err := json.Marshal(res)
	if err != nil {
		rep.Error = &Error{Message: err.Error()}
		return rep
	}
	rep.Result = b
	return rep
}

func readLine(r *bufio.Reader) ([]byte, error) {
	var out []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		out = append(out, chunk...)
		if len(out) > MaxLine {
			return nil, fmt.Errorf("request over %d bytes", MaxLine)
		}
		if !isPrefix {
			return out, nil
		}
	}
}

func writeReply(c net.Conn, rep Reply) {
	b, _ := json.Marshal(rep)
	_, _ = c.Write(append(b, '\n'))
}

// Call sends req to the socket at path and returns the reply.
func Call(ctx context.Context, path string, req Request) (Reply, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return Reply{}, fmt.Errorf("control socket %s: %w", path, err)
	}
	defer c.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	}
	b, err := json.Marshal(req)
	if err != nil {
		return Reply{}, err
	}
	if _, err := c.Write(append(b, '\n')); err != nil {
		return Reply{}, err
	}
	line, err := readLine(bufio.NewReaderSize(c, 64<<10))
	if err != nil {
		return Reply{}, fmt.Errorf("control socket %s: no reply: %w", path, err)
	}
	var rep Reply
	if err := json.Unmarshal(line, &rep); err != nil {
		return Reply{}, err
	}
	return rep, nil
}

// Env is what a client reads from its environment.
type Env struct {
	Session, Sock, Token string
}

// FromEnv resolves the session (flag > DUN_SESSION > DUN_SESSION_ID), the
// socket (DUN_CTL, else the session's default paths) and the token
// (DUN_SESSION_TOKEN). getenv is os.Getenv in use.
func FromEnv(flagSession string, getenv func(string) string) Env {
	e := Env{Session: flagSession, Sock: getenv("DUN_CTL"), Token: getenv("DUN_SESSION_TOKEN")}
	if e.Session == "" {
		e.Session = getenv("DUN_SESSION")
	}
	if e.Session == "" {
		e.Session = getenv("DUN_SESSION_ID")
	}
	if e.Sock == "" && e.Session != "" {
		for _, p := range SockPaths(e.Session, getenv("DUN_HOME")) {
			if st, err := os.Stat(p); err == nil && st.Mode()&os.ModeSocket != 0 {
				e.Sock = p
				break
			}
		}
	}
	return e
}

// SockPaths are where session's socket is, in order: in its isolation tmp,
// else $DUN_HOME/run (dunHome "" is ~/.dun).
func SockPaths(session, dunHome string) []string {
	if dunHome == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dunHome = filepath.Join(home, ".dun")
		}
	}
	base := session
	if i := strings.Index(base, ".sub"); i > 0 {
		base = base[:i] // a child's socket is its root's
	}
	out := []string{filepath.Join(os.TempDir(), "dun-"+base, "ctl.sock")}
	if dunHome != "" {
		out = append(out, filepath.Join(dunHome, "run", base+".sock"))
	}
	return out
}
