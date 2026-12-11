package acpgw

// The person's own terminals: a login shell ($SHELL -l) on a pty on the
// gateway's host, started in a session's directory (or the home), which a
// desk's terminal window attaches to over a WebSocket. A shell outlives the
// WebSocket: the gateway keeps its scrollback (bounded), so a reload, or
// another browser, reattaches to it while it runs; it ends when it exits,
// when the desk closes its window (DELETE), or with the gateway.
//
// /term/shell/ws?id=S frames, as internal/webterm's:
//
//	desk → gateway  binary 0x00 + bytes      keystrokes, written to the pty
//	                binary 0x01 + cols, rows  (big-endian uint16s) a resize
//	gateway → desk  text   {"method":"hello","params":{id, cwd, shell, cols, rows, running, exitStatus?}}
//	                binary  the scrollback, then the pty's output as it comes
//	                text   {"method":"exit","params":{exitCode?, signal?}}

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"

	"github.com/iodesystems/dun/internal/webterm"
)

const (
	shellScrollback = 512 << 10 // bytes of output kept to replay on attach
	maxShells       = 32        // live shells per gateway
	keepExited      = 32        // exited shells kept, to show how they ended
	shellQueue      = 1024      // frames a watcher may fall behind before it is dropped
)

type shell struct {
	id, cwd, path string
	cmd           *exec.Cmd
	pty           *os.File
	done          chan struct{}

	mu         sync.Mutex
	scroll     []byte
	cols, rows uint16
	exit       *exitStatus
	watchers   map[*shellConn]bool
}

// shellConn is one desk's WebSocket to a shell: text frames for hello and
// exit, binary for output.
type shellConn struct {
	ws    *websocket.Conn
	out   chan frame
	done  chan struct{}
	close sync.Once
}

type frame struct {
	typ int
	b   []byte
}

func (c *shellConn) send(typ int, b []byte) {
	select {
	case <-c.done:
	case c.out <- frame{typ, b}:
	default:
		c.shut() // too slow: it reattaches and gets the scrollback
	}
}

func (c *shellConn) shut() {
	c.close.Do(func() {
		close(c.done)
		_ = c.ws.Close()
	})
}

func (c *shellConn) write() {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case f := <-c.out:
			_ = c.ws.SetWriteDeadline(time.Now().Add(readWait))
			if err := c.ws.WriteMessage(f.typ, f.b); err != nil {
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

type shellHub struct {
	logf func(string, ...any)

	mu     sync.Mutex
	shells map[string]*shell
	exited []string // oldest first
	closed bool
}

func newShellHub(logf func(string, ...any)) *shellHub {
	return &shellHub{logf: logf, shells: map[string]*shell{}}
}

// loginShell is the user's shell: $SHELL, else /bin/sh.
func loginShell() string {
	if s := os.Getenv("SHELL"); s != "" && filepath.IsAbs(s) {
		if _, err := os.Stat(s); err == nil {
			return s
		}
	}
	return "/bin/sh"
}

var errTooMany = errors.New("too many shells are open on this gateway; close some")

// start runs a login shell in dir (already confined) on a pty.
func (h *shellHub) start(dir string, cols, rows uint16) (*shell, error) {
	h.mu.Lock()
	live := 0
	for _, s := range h.shells {
		select {
		case <-s.done:
		default:
			live++
		}
	}
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return nil, errors.New("the gateway is stopping")
	}
	if live >= maxShells {
		return nil, errTooMany
	}
	if cols == 0 || rows == 0 {
		cols, rows = 80, 24
	}
	path := loginShell()
	cmd := exec.Command(path, "-l")
	cmd.Dir = dir
	cmd.Env = append(webterm.CleanEnv(os.Environ()), "TERM=xterm-256color", "COLORTERM=truecolor", "PWD="+dir)
	f, err := pty.StartWithAttrs(cmd, &pty.Winsize{Cols: cols, Rows: rows}, shellAttr())
	if err != nil {
		return nil, err
	}
	s := &shell{id: newTermID("sh"), cwd: dir, path: path, cmd: cmd, pty: f, done: make(chan struct{}),
		cols: cols, rows: rows, watchers: map[*shellConn]bool{}}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		s.kill()
		_ = f.Close()
		go func() { _ = cmd.Wait() }()
		return nil, errors.New("the gateway is stopping")
	}
	h.shells[s.id] = s
	h.mu.Unlock()
	go h.run(s)
	return s, nil
}

// run copies the pty's output to the scrollback and the watchers until
// the shell exits.
func (h *shellHub) run(s *shell) {
	read := make(chan struct{})
	go func() {
		defer close(read)
		buf := make([]byte, 32<<10)
		for {
			n, err := s.pty.Read(buf)
			if n > 0 {
				s.output(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	err := s.cmd.Wait()
	select {
	case <-read:
	case <-time.After(200 * time.Millisecond):
	}
	_ = s.pty.Close() // a pty's reader may not wake on close: it is not waited for
	e := exitOf(s.cmd.ProcessState, err)
	b, _ := json.Marshal(notification("exit", e))
	s.mu.Lock()
	s.exit = e
	for c := range s.watchers {
		c.send(websocket.TextMessage, b)
	}
	s.mu.Unlock()
	close(s.done)
	killGroup(s.cmd, syscall.SIGKILL) // what it left behind on the pty
	h.mu.Lock()
	h.exited = append(h.exited, s.id)
	if len(h.exited) > keepExited {
		delete(h.shells, h.exited[0])
		h.exited = h.exited[1:]
	}
	h.mu.Unlock()
}

func (s *shell) output(p []byte) {
	b := append([]byte(nil), p...)
	s.mu.Lock()
	s.scroll = append(s.scroll, b...)
	if over := len(s.scroll) - shellScrollback; over > 0 {
		// Cut at a line's start where one is near, so the replay does not
		// begin mid-escape.
		cut := over
		if i := indexByteFrom(s.scroll, '\n', over); i >= 0 && i-over < 4096 {
			cut = i + 1
		}
		s.scroll = append(s.scroll[:0:0], s.scroll[cut:]...)
	}
	for c := range s.watchers {
		c.send(websocket.BinaryMessage, b)
	}
	s.mu.Unlock()
}

func indexByteFrom(b []byte, c byte, from int) int {
	for i := from; i < len(b); i++ {
		if b[i] == c {
			return i
		}
	}
	return -1
}

// kill hangs up the shell: SIGHUP to its process group, as closing a
// terminal does, then SIGKILL if it is still there after killGrace.
func (s *shell) kill() {
	killGroup(s.cmd, syscall.SIGHUP)
	select {
	case <-s.done:
	case <-time.After(grace()):
		killGroup(s.cmd, syscall.SIGKILL)
	}
}

func (h *shellHub) get(id string) *shell {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.shells[id]
}

// remove kills the shell and forgets it.
func (h *shellHub) remove(s *shell) {
	s.kill()
	h.mu.Lock()
	delete(h.shells, s.id)
	for i, id := range h.exited {
		if id == s.id {
			h.exited = append(h.exited[:i:i], h.exited[i+1:]...)
			break
		}
	}
	h.mu.Unlock()
}

func (h *shellHub) close() {
	h.mu.Lock()
	h.closed = true
	all := make([]*shell, 0, len(h.shells))
	for _, s := range h.shells {
		all = append(all, s)
	}
	h.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.kill()
			select {
			case <-s.done:
			case <-time.After(grace()):
			}
		}()
	}
	wg.Wait()
}

func (s *shell) info() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	res := map[string]any{"id": s.id, "cwd": s.cwd, "shell": s.path, "cols": s.cols, "rows": s.rows, "running": s.exit == nil}
	if s.exit != nil {
		res["exitStatus"] = s.exit
	}
	return res
}

// shellAttr makes the shell a session leader with the pty as its
// controlling terminal, as pty.Start does.
func shellAttr() *syscall.SysProcAttr {
	a := &syscall.SysProcAttr{Setsid: true, Setctty: true}
	dieWithParent(a)
	return a
}

// shellAPI is POST, GET and DELETE /term/shell. A shell starts in a
// session's directory or under it, or in the gateway user's home.
func (s *Server) shellAPI(w http.ResponseWriter, r *http.Request) {
	h := s.terms.shells
	switch r.Method {
	case http.MethodPost:
		var body struct {
			Cwd  string `json:"cwd"`
			Cols uint16 `json:"cols"`
			Rows uint16 `json:"rows"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil || body.Cwd == "" {
			http.Error(w, `a shell is {"cwd": "/abs/dir", "cols"?, "rows"?}`, http.StatusBadRequest)
			return
		}
		roots := s.roots()
		if home, err := os.UserHomeDir(); err == nil {
			roots = append(roots, home)
		}
		dir, err := confineDir(body.Cwd, roots)
		if err != nil {
			fileError(w, err)
			return
		}
		sh, err := h.start(dir, body.Cols, body.Rows)
		if err != nil {
			code := http.StatusInternalServerError
			if errors.Is(err, errTooMany) {
				code = http.StatusTooManyRequests
			}
			http.Error(w, err.Error(), code)
			return
		}
		writeJSON(w, http.StatusOK, sh.info())
	case http.MethodGet, http.MethodDelete:
		sh := h.get(r.URL.Query().Get("id"))
		if sh == nil {
			http.Error(w, "no such shell (it exited long ago, or the gateway restarted)", http.StatusNotFound)
			return
		}
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, sh.info())
			return
		}
		h.remove(sh)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, "GET, POST or DELETE", http.StatusMethodNotAllowed)
	}
}

// serve attaches a desk's WebSocket to a shell: the scrollback, then live.
func (h *shellHub) serve(w http.ResponseWriter, r *http.Request, proto string) {
	if !websocket.IsWebSocketUpgrade(r) {
		http.Error(w, "GET with Upgrade: websocket", http.StatusMethodNotAllowed)
		return
	}
	s := h.get(r.URL.Query().Get("id"))
	if s == nil {
		http.Error(w, "no such shell (it exited long ago, or the gateway restarted)", http.StatusNotFound)
		return
	}
	ws, err := upgrade(w, r, proto)
	if err != nil {
		return
	}
	ws.SetReadLimit(1 << 20)
	c := &shellConn{ws: ws, out: make(chan frame, shellQueue), done: make(chan struct{})}
	go c.write()
	hello, _ := json.Marshal(notification("hello", s.info()))
	s.mu.Lock()
	c.send(websocket.TextMessage, hello)
	if len(s.scroll) > 0 {
		c.send(websocket.BinaryMessage, append([]byte(nil), s.scroll...))
	}
	if s.exit != nil {
		b, _ := json.Marshal(notification("exit", s.exit))
		c.send(websocket.TextMessage, b)
	}
	s.watchers[c] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.watchers, c)
		s.mu.Unlock()
		c.shut()
	}()
	_ = ws.SetReadDeadline(time.Now().Add(readWait))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(readWait)) })
	for {
		typ, b, err := ws.ReadMessage()
		if err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(readWait))
		if typ != websocket.BinaryMessage || len(b) == 0 {
			continue
		}
		select {
		case <-s.done:
			continue // exited: keys go nowhere
		default:
		}
		switch b[0] {
		case 0:
			if _, err := s.pty.Write(b[1:]); err != nil {
				continue
			}
		case 1:
			if len(b) >= 5 {
				cols := uint16(b[1])<<8 | uint16(b[2])
				rows := uint16(b[3])<<8 | uint16(b[4])
				if cols > 0 && rows > 0 {
					_ = pty.Setsize(s.pty, &pty.Winsize{Cols: cols, Rows: rows})
					s.mu.Lock()
					s.cols, s.rows = cols, rows
					s.mu.Unlock()
				}
			}
		}
	}
}
