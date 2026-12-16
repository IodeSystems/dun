package hostshare

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/dundpeer"
)

// A command's or an image's MCP server, offered: the owner runs it here,
// one process per MCP session a caller opens (its initialize), and speaks
// Streamable HTTP for it on the stream, answering each request with JSON.
// The process has the owner's env (its tokens); the caller sees only what
// the server answers.
//
// Not carried: messages the server sends outside a request's answer
// (notifications are dropped; a request from the server, sampling or
// elicitation, is answered "not supported"), and the GET stream (405).

// stdioIdle is how long a session with no calls lives.
const stdioIdle = 30 * time.Minute

type stdioHub struct {
	h *Host

	mu   sync.Mutex
	sess map[string]*stdioSess // by session id
}

type stdioSess struct {
	id, subject, caller string
	cmd                 *exec.Cmd
	in                  io.WriteCloser
	wmu                 sync.Mutex

	mu      sync.Mutex
	waiting map[string]chan json.RawMessage // by the request's id, as JSON
	last    time.Time
	done    chan struct{}
	err     error
	once    sync.Once
}

func newStdioHub(h *Host) *stdioHub { return &stdioHub{h: h, sess: map[string]*stdioSess{}} }

func (hb *stdioHub) closeAll() { hb.closeWhere("", func(string) bool { return true }) }

// closeWhere ends subject's sessions ("" every subject's) whose caller
// drop says.
func (hb *stdioHub) closeWhere(subject string, drop func(caller string) bool) {
	hb.mu.Lock()
	var ss []*stdioSess
	for id, s := range hb.sess {
		if (subject == "" || s.subject == subject) && drop(s.caller) {
			ss = append(ss, s)
			delete(hb.sess, id)
		}
	}
	hb.mu.Unlock()
	for _, s := range ss {
		s.stop(errors.New("the session ended"))
	}
}

func (hb *stdioHub) get(id, subject, caller string) *stdioSess {
	hb.mu.Lock()
	defer hb.mu.Unlock()
	s := hb.sess[id]
	if s == nil || s.subject != subject || s.caller != caller {
		return nil
	}
	select {
	case <-s.done:
		delete(hb.sess, id)
		return nil
	default:
	}
	return s
}

// reap ends sessions idle past stdioIdle.
func (hb *stdioHub) reap(now time.Time) {
	hb.mu.Lock()
	var ss []*stdioSess
	for id, s := range hb.sess {
		s.mu.Lock()
		idle := now.Sub(s.last) > stdioIdle
		s.mu.Unlock()
		if idle {
			ss = append(ss, s)
			delete(hb.sess, id)
		}
	}
	hb.mu.Unlock()
	for _, s := range ss {
		s.stop(errors.New("idle"))
	}
}

// argv is how def runs: its command, or podman for an image.
func (hb *stdioHub) argv(def MCPDef) (string, []string, []string) {
	env := make([]string, 0, len(def.Env))
	for _, kv := range def.Env {
		k, v, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(strings.TrimSpace(v), "$") {
			v = os.ExpandEnv(v)
		}
		env = append(env, k+"="+v)
	}
	if def.Image == "" {
		return def.Command, def.Args, env
	}
	args := []string{"run", "-i", "--rm"}
	for _, kv := range env {
		args = append(args, "-e", kv)
	}
	args = append(args, def.Image)
	return hb.h.podman, append(args, def.Args...), nil
}

func (hb *stdioHub) start(subject, caller string, def MCPDef) (*stdioSess, error) {
	name, args, env := hb.argv(def)
	if name == "" {
		return nil, errors.New("the server has no command")
	}
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var idb [16]byte
	_, _ = rand.Read(idb[:])
	s := &stdioSess{id: hex.EncodeToString(idb[:]), subject: subject, caller: caller, cmd: cmd, in: in,
		waiting: map[string]chan json.RawMessage{}, last: time.Now(), done: make(chan struct{})}
	go func() {
		s.read(out) // Wait only once the reads are done (os/exec)
		_ = cmd.Wait()
	}()
	hb.reap(time.Now())
	hb.mu.Lock()
	hb.sess[s.id] = s
	hb.mu.Unlock()
	return s, nil
}

func (s *stdioSess) stop(err error) {
	s.once.Do(func() {
		s.mu.Lock()
		s.err = err
		s.mu.Unlock()
		close(s.done)
		_ = s.in.Close()
		if s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
	})
}

type rpcMsg struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
}

func (s *stdioSess) read(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 32<<20)
	for sc.Scan() {
		line := append([]byte(nil), sc.Bytes()...)
		var m rpcMsg
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		switch {
		case m.Method != "" && len(m.ID) > 0: // a request from the server: not carried
			rep, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32601, "message": "not supported across hosts"}})
			_ = s.write(rep)
		case m.Method != "": // a notification: dropped
		default:
			s.mu.Lock()
			ch := s.waiting[string(m.ID)]
			delete(s.waiting, string(m.ID))
			s.mu.Unlock()
			if ch != nil {
				ch <- line
			}
		}
	}
	s.stop(errors.New("the server's output ended"))
}

func (s *stdioSess) write(b []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err := s.in.Write(append(append([]byte(nil), b...), '\n'))
	return err
}

// call writes msg and, for a request, waits for its answer.
func (s *stdioSess) call(ctx context.Context, msg []byte, id json.RawMessage) (json.RawMessage, error) {
	var ch chan json.RawMessage
	s.mu.Lock()
	s.last = time.Now()
	if len(id) > 0 {
		ch = make(chan json.RawMessage, 1)
		s.waiting[string(id)] = ch
	}
	s.mu.Unlock()
	if err := s.write(msg); err != nil {
		return nil, err
	}
	if ch == nil {
		return nil, nil
	}
	select {
	case r := <-ch:
		return r, nil
	case <-s.done:
		s.mu.Lock()
		err := s.err
		s.mu.Unlock()
		return nil, err
	case <-ctx.Done():
		s.mu.Lock()
		delete(s.waiting, string(id))
		s.mu.Unlock()
		return nil, ctx.Err()
	}
}

// serve is one HTTP exchange with a stdio session.
func (hb *stdioHub) serve(ctx context.Context, st *dundpeer.Stream, subject, caller string, def MCPDef, hd callHead) error {
	body, err := readBody(st, maxRequest)
	if err != nil {
		return err
	}
	sid := hd.Header["Mcp-Session-Id"]
	switch hd.Method {
	case http.MethodDelete:
		if s := hb.get(sid, subject, caller); s != nil {
			hb.mu.Lock()
			delete(hb.sess, sid)
			hb.mu.Unlock()
			s.stop(errors.New("closed by the caller"))
		}
		return answer(st, http.StatusOK, "", nil)
	case http.MethodPost:
	default:
		return refuse(st, http.StatusMethodNotAllowed, "method", "only POST and DELETE: no server stream across hosts")
	}
	var m rpcMsg
	if err := json.Unmarshal(body, &m); err != nil {
		return refuse(st, http.StatusBadRequest, "parse", "one JSON-RPC message per POST: "+err.Error())
	}
	var s *stdioSess
	if m.Method == "initialize" && sid == "" {
		if s, err = hb.start(subject, caller, def); err != nil {
			return refuse(st, http.StatusBadGateway, "server_start", fmt.Sprintf("%s could not start the server: %v", hb.h.peers.Name(), err))
		}
		sid = s.id
	} else if s = hb.get(sid, subject, caller); s == nil {
		return refuse(st, http.StatusNotFound, "no_session", "no such MCP session (it ended): initialize again")
	}
	var id json.RawMessage
	if m.Method != "" {
		id = m.ID
	}
	rep, err := s.call(ctx, body, id)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return refuse(st, http.StatusBadGateway, "server_failed", fmt.Sprintf("the server on %s: %v", hb.h.peers.Name(), err))
	}
	if rep == nil {
		return answer(st, http.StatusAccepted, sid, nil)
	}
	return answer(st, http.StatusOK, sid, rep)
}

func answer(st *dundpeer.Stream, status int, sid string, body []byte) error {
	hdr := map[string]string{}
	if body != nil {
		hdr["Content-Type"] = "application/json"
	}
	if sid != "" {
		hdr["Mcp-Session-Id"] = sid
	}
	if err := writeJSONTagged(st, tagHead, respHead{Status: status, Header: hdr}); err != nil {
		return err
	}
	if body == nil {
		return nil
	}
	return writeTagged(st, tagBody, body)
}
