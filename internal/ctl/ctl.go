// Package ctl is a dun process's control socket (docs/sessions.md "Control
// socket"): one JSON line request, one JSON line reply, over a unix socket
// (0600). The commands a model runs through bash (`dunctl plan …`, `dunctl agent
// …`, `dunctl ask`) are its clients; the mcp.* methods (docs/mcpx-protocol.md)
// reuse it.
//
// The envelope is generic: {id, method, token, session, params, timeout_ms}
// and {v, id, result | error {message, code, data}}. Methods are namespaced
// ("plan.add", "agent.run", "ask").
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
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Request is one call.
type Request struct {
	ID      int64           `json:"id"`
	Method  string          `json:"method"`
	Token   string          `json:"token"`
	Session string          `json:"session,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	// TimeoutMS is how long the caller will wait: the handler's context ends
	// then (capped by the method's Max). 0 uses the method's default.
	TimeoutMS int64 `json:"timeout_ms,omitempty"`
}

// ProtocolVersion is the envelope's version, sent as "v" in every reply.
const ProtocolVersion = 1

// Reply is its answer: Result, or Error.
type Reply struct {
	V      int             `json:"v"`
	ID     int64           `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// Error is a refused or failed call. Code is for a program (the mcpx
// codes, docs/mcpx-protocol.md "Errors"; a client that does not know one
// treats it as internal); Message is for a reader. Data is the code's
// detail. A handler sets Code and Data by returning an *Error; plan, agent
// and bash methods leave them empty.
type Error struct {
	Message string          `json:"message"`
	Code    string          `json:"code,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// The codes the envelope itself sets (the rest are the handlers').
const (
	CodeBadRequest = "bad_request" // a line that is not a request, an unknown method
	CodeNotAllowed = "not_allowed" // the token or the session refuses the call
	CodeTimeout    = "timeout"     // the handler's deadline passed
	CodeTooLarge   = "too_large"   // the reply is over the reply limit
	CodeInternal   = "internal"    // a result that does not marshal
)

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
	RoleOwner  = "owner"  // the person, on dund's mcp socket (DUN_MCP_TOKEN)
	// RolePerson is the person on a session's socket: the token in
	// PersonTokenPath, which no exec env and no container mount carries.
	// Only it may change the session's servers (mcp.scope).
	RolePerson = "person"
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

// MaxLine bounds a request line by default (requests stay modest).
const MaxLine = 1 << 20

// MaxReplyLine bounds a reply line by default: large inline results are a
// fallback (big content goes to files), but 64 MB+ must work.
const MaxReplyLine = 128 << 20

// MethodOpts are a method's time limits. Zero values mean none.
type MethodOpts struct {
	// Default is the handler's deadline when the request names none.
	Default time.Duration
	// Max caps the deadline, whatever the request asks.
	Max time.Duration
}

// Server is a listening control socket.
type Server struct {
	path string
	ln   net.Listener
	made os.FileInfo // the socket file Listen made (Close)

	mu       sync.Mutex
	tokens   map[string]Caller
	handlers map[string]Handler
	opts     map[string]MethodOpts
	closed   bool

	// peer refuses a connection before its request is read (dund's
	// uid check); auth names a token Allow did not (a token kept in a
	// file, read on every check). Both optional.
	peer func(net.Conn) error
	auth func(token string) (Caller, bool)

	maxRequest, maxReply int

	base   context.Context // ends on Close
	cancel context.CancelFunc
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
// (too long a path, a dir not ours, a live socket there, or a failed
// listen, tries the next), mode 0600, its directory 0700.
//
// It never removes a socket it did not make: a file at the path is
// removed only when it is a socket of this uid in a dir of this uid that
// others cannot write, and a connect to it is refused (stale: its server
// is gone). A socket that answers is another live server's, left alone.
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
		if err := checkSockDir(filepath.Dir(p)); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := removeStale(p); err != nil {
			errs = append(errs, err)
			continue
		}
		ln, err := net.Listen("unix", p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		// Close removes the path only while it is this socket (Close).
		ln.(*net.UnixListener).SetUnlinkOnClose(false)
		fi, err := os.Lstat(p)
		if err == nil {
			err = os.Chmod(p, 0o600)
		}
		if err != nil {
			ln.Close()
			_ = os.Remove(p)
			errs = append(errs, err)
			continue
		}
		s := &Server{path: p, ln: ln, made: fi, tokens: map[string]Caller{}, handlers: map[string]Handler{}, opts: map[string]MethodOpts{}}
		s.base, s.cancel = context.WithCancel(context.Background())
		go s.accept()
		return s, nil
	}
	return nil, fmt.Errorf("control socket: %w", errors.Join(errs...))
}

// checkSockDir refuses a socket's dir that is a link, not this uid's, or
// writable by others (they could replace the socket). Group-writable is
// taken, as CheckSocket takes it: a umask of 002 with a user's private
// group makes ~/.dun 0775.
func checkSockDir(d string) error {
	fi, err := os.Lstat(d)
	if err != nil {
		return err
	}
	switch {
	case fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir():
		return fmt.Errorf("%s: not a directory", d)
	case !OwnedByMe(fi):
		return fmt.Errorf("%s: owned by another user", d)
	case fi.Mode().Perm()&0o002 != 0:
		return fmt.Errorf("%s: mode %04o, writable by others", d, fi.Mode().Perm())
	}
	return nil
}

// staleWait bounds removeStale's connect: a server that does not accept
// in it is treated as live (its socket is left alone).
const staleWait = time.Second

// removeStale removes p when it is a stale socket of this uid; nil when
// nothing is at p after. A live socket or another file is an error.
func removeStale(p string) error {
	fi, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 || !OwnedByMe(fi) {
		return fmt.Errorf("%s: there and not a socket of this user; left alone", p)
	}
	c, err := net.DialTimeout("unix", p, staleWait)
	if err == nil {
		c.Close()
		return fmt.Errorf("%s: a live server's socket; left alone", p)
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return fmt.Errorf("%s: not known to be stale (%v); left alone", p, err)
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Path is the socket's path.
func (s *Server) Path() string { return s.path }

// Handle sets method's handler.
func (s *Server) Handle(method string, h Handler) {
	s.mu.Lock()
	s.handlers[method] = h
	s.mu.Unlock()
}

// SetLimits bounds the request and reply lines in bytes (0: MaxLine,
// MaxReplyLine).
func (s *Server) SetLimits(maxRequest, maxReply int) {
	s.mu.Lock()
	s.maxRequest, s.maxReply = maxRequest, maxReply
	s.mu.Unlock()
}

// HandleWith sets method's handler and its time limits.
func (s *Server) HandleWith(method string, o MethodOpts, h Handler) {
	s.mu.Lock()
	s.handlers[method] = h
	s.opts[method] = o
	s.mu.Unlock()
}

// Allow makes token name c.
func (s *Server) Allow(token string, c Caller) {
	s.mu.Lock()
	s.tokens[token] = c
	s.mu.Unlock()
}

// SetPeerCheck refuses, with not_allowed, every connection check
// returns an error for (the peer's uid, from the kernel).
func (s *Server) SetPeerCheck(check func(net.Conn) error) {
	s.mu.Lock()
	s.peer = check
	s.mu.Unlock()
}

// SetAuth names the tokens Allow does not: auth is asked for any token
// not allowed, on each request (a revocation takes effect at once).
func (s *Server) SetAuth(auth func(token string) (Caller, bool)) {
	s.mu.Lock()
	s.auth = auth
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
	s.cancel()
	_ = s.ln.Close()
	// Only this server's socket: a path another server bound since is left.
	if fi, err := os.Lstat(s.path); err == nil && os.SameFile(fi, s.made) {
		_ = os.Remove(s.path)
	}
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

// serve answers the one request on c. The handler's context ends when the
// client closes c, the deadline passes, or the server closes.
func (s *Server) serve(c net.Conn) {
	defer c.Close()
	s.mu.Lock()
	maxReq, maxRep, peer := s.maxRequest, s.maxReply, s.peer
	s.mu.Unlock()
	if maxReq <= 0 {
		maxReq = MaxLine
	}
	if maxRep <= 0 {
		maxRep = MaxReplyLine
	}
	if peer != nil {
		if err := peer(c); err != nil {
			// Read (and discard) the refused peer's request line first, briefly
			// and bounded: closing with it unread made the client's write fail
			// with a broken pipe before it read the refusal, and a client that
			// reports the write error never sees why (i_1m8sxcb8f2rgn0as25ekp7,
			// 2026-12-07). The Go client also reads after a failed write; this
			// covers the JS and Python ones. Nothing read is acted on.
			_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
			_, _ = readLine(bufio.NewReaderSize(c, 4<<10), maxReq, "request")
			writeReply(c, Reply{Error: &Error{Message: "not allowed: " + err.Error(), Code: CodeNotAllowed}}, maxRep)
			return
		}
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReaderSize(c, 64<<10)
	line, err := readLine(r, maxReq, "request")
	if err != nil {
		writeReply(c, Reply{Error: &Error{Message: "bad request: " + err.Error(), Code: CodeBadRequest}}, maxRep)
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		writeReply(c, Reply{Error: &Error{Message: "bad request: " + err.Error(), Code: CodeBadRequest}}, maxRep)
		return
	}
	ctx, cancel := context.WithCancel(context.WithValue(s.base, connKey{}, c))
	defer cancel()
	go func() { // the client sends nothing more: a read error is a disconnect
		var b [512]byte
		for {
			if _, err := r.Read(b[:]); err != nil {
				if errors.Is(err, io.EOF) { // a half-close, or a close: wait for the close
					waitHangup(ctx, c)
				}
				cancel()
				return
			}
		}
	}()
	s.mu.Lock()
	o := s.opts[req.Method]
	s.mu.Unlock()
	d := o.Default
	if req.TimeoutMS > 0 {
		d = time.Duration(req.TimeoutMS) * time.Millisecond
	}
	if o.Max > 0 && (d <= 0 || d > o.Max) {
		d = o.Max
	}
	if d > 0 {
		var tc context.CancelFunc
		ctx, tc = context.WithTimeout(ctx, d)
		defer tc()
	}
	writeReply(c, s.Dispatch(ctx, req), maxRep)
}

type connKey struct{}

// PeerConn is the connection a handler's request came on (nil for a
// Dispatch with no connection).
func PeerConn(ctx context.Context) net.Conn {
	c, _ := ctx.Value(connKey{}).(net.Conn)
	return c
}

// Dispatch answers req: the token is checked, then the method's handler.
func (s *Server) Dispatch(ctx context.Context, req Request) Reply {
	rep := Reply{V: ProtocolVersion, ID: req.ID}
	s.mu.Lock()
	caller, ok := s.tokens[req.Token]
	h := s.handlers[req.Method]
	auth := s.auth
	s.mu.Unlock()
	if !ok && auth != nil && req.Token != "" {
		caller, ok = auth(req.Token)
	}
	switch {
	case req.Token == "" || !ok:
		rep.Error = &Error{Message: "not allowed: the token is not one this session gave (DUN_SESSION_TOKEN)", Code: CodeNotAllowed}
		return rep
	case req.Session != "" && req.Session != caller.Session:
		rep.Error = &Error{Message: fmt.Sprintf("not allowed: the token is not for session %s", req.Session), Code: CodeNotAllowed}
		return rep
	case h == nil:
		rep.Error = &Error{Message: fmt.Sprintf("unknown method %q", req.Method), Code: CodeBadRequest}
		return rep
	}
	res, err := h(ctx, caller, req.Params)
	if err != nil {
		var e *Error
		switch {
		case errors.As(err, &e):
			rep.Error = e
		case errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil:
			rep.Error = &Error{Message: err.Error(), Code: CodeTimeout}
		default:
			rep.Error = &Error{Message: err.Error()}
		}
		return rep
	}
	b, err := json.Marshal(res)
	if err != nil {
		rep.Error = &Error{Message: err.Error(), Code: CodeInternal}
		return rep
	}
	rep.Result = b
	return rep
}

func readLine(r *bufio.Reader, max int, what string) ([]byte, error) {
	var out []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		if len(out)+len(chunk) > max {
			return nil, fmt.Errorf("%s over %d bytes", what, max)
		}
		out = append(out, chunk...)
		if !isPrefix {
			return out, nil
		}
	}
}

func writeReply(c net.Conn, rep Reply, max int) {
	rep.V = ProtocolVersion
	b, _ := json.Marshal(rep)
	if len(b) > max {
		b, _ = json.Marshal(Reply{V: ProtocolVersion, ID: rep.ID, Error: &Error{Message: fmt.Sprintf("reply over %d bytes (%d): return less, or a file path", max, len(b)), Code: CodeTooLarge}})
	}
	_, _ = c.Write(append(b, '\n'))
}

// Call sends req to the socket at path and returns the reply.
func Call(ctx context.Context, path string, req Request) (Reply, error) {
	return CallMax(ctx, path, req, 0)
}

// CallMax is Call with a bound on the reply line (0: MaxReplyLine). The
// context's deadline also goes to the server as the handler's timeout when
// req names none.
func CallMax(ctx context.Context, path string, req Request, maxReply int) (Reply, error) {
	if maxReply <= 0 {
		maxReply = MaxReplyLine
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return Reply{}, fmt.Errorf("control socket %s: %w", path, err)
	}
	defer c.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
		if req.TimeoutMS == 0 {
			if ms := time.Until(dl).Milliseconds(); ms > 0 {
				req.TimeoutMS = ms
			}
		}
	}
	done := make(chan struct{})
	defer close(done)
	go func() { // the caller gave up: close, so the server sees a disconnect
		select {
		case <-ctx.Done():
			c.Close()
		case <-done:
		}
	}()
	b, err := json.Marshal(req)
	if err != nil {
		return Reply{}, err
	}
	// A server that refuses the peer (SetPeerCheck) replies and closes before
	// reading the request, so the write can fail with a broken pipe while the
	// refusal already sits in this end's receive buffer. Read it before
	// reporting the write error: the refusal is the answer (the
	// TestAuthAndPeerCheck flake, i_1m8sxcb8f2rgn0as25ekp7, 2026-12-07).
	_, werr := c.Write(append(b, '\n'))
	line, err := readLine(bufio.NewReaderSize(c, 64<<10), maxReply, "reply")
	if err != nil {
		if werr != nil {
			return Reply{}, werr
		}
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
			if CheckSocket(p) == nil { // found by path: this user's (CheckSocket)
				e.Sock = p
				break
			}
		}
	}
	return e
}

// PersonTokenPath is the file with session's person token (RolePerson):
// $DUN_HOME/run/<session>.person, mode 0600 (dunHome "" is ~/.dun). A
// child's session names its root's.
func PersonTokenPath(session, dunHome string) string {
	if dunHome == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dunHome = filepath.Join(home, ".dun")
		}
	}
	if i := strings.Index(session, ".sub"); i > 0 {
		session = session[:i]
	}
	if dunHome == "" || session == "" {
		return ""
	}
	return filepath.Join(dunHome, "run", session+".person")
}

// ReadPersonToken is session's person token, from PersonTokenPath. The
// file must be a regular file of this uid, not readable by others.
func ReadPersonToken(session, dunHome string) (string, error) {
	p := PersonTokenPath(session, dunHome)
	if p == "" {
		return "", errors.New("no session")
	}
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0o077 != 0 || !OwnedByMe(st) {
		return "", fmt.Errorf("%s: not a 0600 file of this user", p)
	}
	b, err := io.ReadAll(io.LimitReader(f, 256))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// WritePersonToken writes tok to session's PersonTokenPath, 0600, its dir
// 0700; it returns the path.
func WritePersonToken(session, dunHome, tok string) (string, error) {
	p := PersonTokenPath(session, dunHome)
	if p == "" {
		return "", errors.New("no session")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", err
	}
	_ = os.Remove(p) // a stale one, or a link: never written through
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(tok + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return p, err
}

// SockPaths are where session's socket is, in order: its socket dir in
// each socket root (rundir.go: $XDG_RUNTIME_DIR/dun, then <temp>/dun-<uid>),
// its pre-v0.27 dir in the temp dir (legacySessionDir; remove after
// v0.27.x), else $DUN_HOME/run (dunHome "" is ~/.dun). A child's socket is
// its root's. Every reader that finds a session's socket by id comes here
// (FromEnv).
func SockPaths(session, dunHome string) []string {
	if dunHome == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dunHome = filepath.Join(home, ".dun")
		}
	}
	base := rootID(session)
	var out []string
	for _, d := range sockRoots() {
		out = append(out, filepath.Join(d, base, SockName))
	}
	out = append(out, filepath.Join(legacySessionDir(base), SockName))
	if dunHome != "" {
		out = append(out, filepath.Join(dunHome, "run", base+".sock"))
	}
	return out
}

// SockName is a session socket's name in its session dir.
const SockName = "ctl.sock"
