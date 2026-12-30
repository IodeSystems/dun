package acpgw

// A session review's engine (docs/dun-acp.md "The session review"; Carl
// 2026-12-18: "we should give it access to the review target session's
// folder, and deny any other ask/access request"). The review runs in the
// background: the gateway starts a process of the reviewed session's agent
// of its own and is its only client. No desk attaches, so nothing it asks
// can reach the person, and the gateway answers every request itself:
//
//   - fs/read_text_file: the closed session's folder and the review's
//     transcript, nothing else;
//   - session/request_permission: its reject option (else cancelled);
//   - elicitation/create: declined;
//   - anything else (fs/write_text_file, terminal/*, an extension): refused.
//
// It is offered no write and no terminal, and no MCP servers: not the
// gateway's either, so no dunctl, no ask, no propose. A dun agent is also
// started at the stricter of the secure sandbox and the host's minimum,
// with no outbox and no exec (_meta.dun.exec false: it runs no command,
// nor dunctl, nor a sub-agent; its exec does not run in a box yet, so a
// read-only tree could not bound it), and told, by its own /file
// commands, that its working tree is read only and that the transcript
// may be read (its allow-list: docs/sessions.md "/file"); a question it
// would ask comes as a request_permission and is refused like any. A dun
// whose /file mode does not answer that the tree is read only (one older
// than both, 2026-12-18) is not reviewed: errNotReadOnly.
//
// The run ends with its one turn: the text the agent said in it is the
// review. Then its process is stopped and waited for.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/sandbox"
)

// errNotReadOnly: the dun did not say its tree is read only, so it is not
// reviewed (it may be older than /file mode from a client and --no-exec).
var errNotReadOnly = errors.New("this dun cannot be held read only for a review; update dun")

// reviewTimeout bounds one review's run.
var reviewTimeout = 20 * time.Minute

// reviewSandbox is the sandbox a dun agent's review starts at (or the
// host's minimum when that is stricter).
const reviewSandbox = "secure"

// reviewEnv names the review's kind in its process's environment.
const reviewEnv = "DUN_ACP_REVIEW"

// reviewEngine is one review's run: what it may read and what it was
// refused.
type reviewEngine struct {
	agent      *Agent
	kind       string
	cwd        string // the closed session's folder: readable
	transcript string // the transcript file: readable
	sandbox    string // a dun agent's sandbox ref
	logf       func(string, ...any)

	cmd *exec.Cmd
	in  io.WriteCloser
	wmu sync.Mutex

	mu      sync.Mutex
	nextID  int
	waiting map[string]chan msg
	text    strings.Builder // the agent's message in the current turn
	said    chan struct{}   // signalled when text grows (say)
	denied  []string        // what it asked for and was refused
	pid     int
}

// reviewDenial is how a refused request is answered.
const reviewDenial = "denied: a session review only reads the closed session's folder and its transcript"

func (e *reviewEngine) send(m msg) error {
	e.wmu.Lock()
	defer e.wmu.Unlock()
	_, err := e.in.Write(append(m.bytes(), '\n'))
	return err
}

// call sends a request and waits for its answer.
func (e *reviewEngine) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	e.mu.Lock()
	e.nextID++
	id := e.nextID
	ch := make(chan msg, 1)
	e.waiting[fmt.Sprint(id)] = ch
	e.mu.Unlock()
	if err := e.send(request(id, method, params)); err != nil {
		return nil, err
	}
	select {
	case m := <-ch:
		if er, ok := m.lookup("error"); ok && string(er) != "null" {
			return nil, fmt.Errorf("%s: %s", method, er)
		}
		return m.get("result"), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// run starts the engine, gives it prompts (each a list of blocks) one turn
// at a time, and is the text of the last turn. started is told the
// process's id once it runs.
func (e *reviewEngine) run(ctx context.Context, prompts [][]json.RawMessage, started func(pid int)) (string, error) {
	e.waiting = map[string]chan msg{}
	e.said = make(chan struct{}, 1)
	a := e.agent
	a.mu.Lock()
	command, args := a.cfg.Command, append([]string(nil), a.cfg.Args...)
	env := cleanEnv(os.Environ())
	for k, v := range a.cfg.Env {
		env = append(env, k+"="+v)
	}
	a.mu.Unlock()
	env = append(env, reviewEnv+"="+e.kind)
	cmd := exec.Command(command, args...)
	cmd.Env, cmd.Dir = env, e.cwd
	in, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("agent %s: %w", a.Name, err)
	}
	e.cmd, e.in, e.pid = cmd, in, cmd.Process.Pid
	if started != nil {
		started(e.pid)
	}
	done := make(chan struct{})
	var readers sync.WaitGroup
	readers.Add(2)
	go func() {
		defer readers.Done()
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			e.logf("%s review: %s", a.Name, sc.Text())
		}
	}()
	go func() {
		defer readers.Done()
		defer close(done)
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		for sc.Scan() {
			m, err := parseMsg(bytes.Clone(sc.Bytes())) // the message keeps its bytes; the scanner reuses its buffer
			if err != nil {
				continue
			}
			e.onMessage(m)
		}
	}()
	defer func() {
		_ = in.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
		_ = cmd.Process.Kill()
		readers.Wait()
		_ = cmd.Wait()
	}()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-done: // it exited: nothing more will be answered
			cancel()
		case <-ctx.Done():
		}
	}()

	ictx, icancel := context.WithTimeout(ctx, initTimeout)
	res, err := e.call(ictx, "initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": map[string]any{"fs": map[string]bool{"readTextFile": true, "writeTextFile": false}, "terminal": false}})
	icancel()
	if err != nil {
		return "", fmt.Errorf("initialize: %w", err)
	}
	dun := isDunInit(a, res)
	params := map[string]any{"cwd": e.cwd, "mcpServers": []any{}}
	if dun {
		params["_meta"] = map[string]any{"dun": map[string]any{"sandbox": e.sandbox, "outbox": false, "exec": false}}
	}
	res, err = e.call(ctx, "session/new", params)
	if err != nil {
		return "", err
	}
	var nr struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(res, &nr) != nil || nr.SessionID == "" {
		return "", errors.New("session/new: no session id")
	}
	if dun { // dun's own allow-list: the tree read only, the transcript readable
		if err := holdReadOnly(ctx, e.transcript, func(ctx context.Context, line string) (string, error) {
			return e.say(ctx, nr.SessionID, line)
		}); err != nil {
			return "", err
		}
	}
	for _, p := range prompts {
		e.mu.Lock()
		e.text.Reset()
		e.mu.Unlock()
		if _, err := e.call(ctx, "session/prompt", map[string]any{"sessionId": nr.SessionID, "prompt": p}); err != nil {
			return "", err
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return strings.TrimSpace(e.text.String()), nil
}

// holdReadOnly sends a dun reviewer its own /file lines before the
// review's prompt: its tree read only (/file mode . read, at session
// scope), then the transcript readable (/file add <transcript>
// --no-index). say sends one line and is that command's own reply. The
// first reply must say "is read only", else errNotReadOnly: a dun older
// than /file mode from a client is not reviewed.
func holdReadOnly(ctx context.Context, transcript string, say func(context.Context, string) (string, error)) error {
	pre := []string{"/file mode . read"}
	if transcript != "" {
		pre = append(pre, "/file add "+transcript+" --no-index")
	}
	for i, t := range pre {
		said, err := say(ctx, t)
		if err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
		if i == 0 && !strings.Contains(said, "is read only") {
			return fmt.Errorf("%w: %s answered %q", errNotReadOnly, t, oneLine(said, 200))
		}
	}
	return nil
}

// say sends line, one of dun's commands, as a prompt of session sid and is
// the command's reply: the text that came with the prompt's answer, else
// the first text after it. The bridge answers a command's prompt by its
// reply, or after slashWait with none yet (internal/acp turns.go); a reply
// that comes later is still sent, after the answer, and is waited for here.
func (e *reviewEngine) say(ctx context.Context, sid, line string) (string, error) {
	e.mu.Lock()
	e.text.Reset()
	e.mu.Unlock()
	if _, err := e.call(ctx, "session/prompt", map[string]any{"sessionId": sid, "prompt": []json.RawMessage{textBlock(line)}}); err != nil {
		return "", err
	}
	for {
		e.mu.Lock()
		said := e.text.String()
		e.mu.Unlock()
		if said != "" {
			return said, nil
		}
		select {
		case <-e.said:
		case <-ctx.Done():
			return "", fmt.Errorf("no reply: %w", ctx.Err())
		}
	}
}

// isDunInit reports whether the agent is dun, by its config or its
// initialize answer.
func isDunInit(a *Agent, res json.RawMessage) bool {
	if a.cfg.Dun != nil {
		return *a.cfg.Dun
	}
	var r struct {
		Info struct {
			Name string `json:"name"`
		} `json:"agentInfo"`
	}
	_ = json.Unmarshal(res, &r)
	return r.Info.Name == "dun"
}

// onMessage takes one message from the agent.
func (e *reviewEngine) onMessage(m msg) {
	switch {
	case m.isResponse():
		e.mu.Lock()
		ch := e.waiting[string(m.get("id"))]
		delete(e.waiting, string(m.get("id")))
		e.mu.Unlock()
		if ch != nil {
			ch <- m
		}
	case m.isRequest():
		_ = e.send(e.answer(m))
	case m.method() == "session/update":
		var p struct {
			Update struct {
				Kind    string `json:"sessionUpdate"`
				Content struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"update"`
		}
		if json.Unmarshal(m.get("params"), &p) == nil && p.Update.Kind == "agent_message_chunk" && p.Update.Content.Type == "text" {
			e.mu.Lock()
			e.text.WriteString(p.Update.Content.Text)
			e.mu.Unlock()
			select {
			case e.said <- struct{}{}:
			default:
			}
		}
	}
}

// answer is the gateway's answer to the agent's request m: a read in
// bounds, else a refusal.
func (e *reviewEngine) answer(m msg) msg {
	id, method := m.get("id"), m.method()
	deny := func(what string) msg {
		e.mu.Lock()
		e.denied = append(e.denied, what)
		e.mu.Unlock()
		e.logf("dun-acp: %s review: denied %s", e.kind, what)
		return errorResponse(id, codeInvalidRequest, reviewDenial)
	}
	switch method {
	case "fs/read_text_file":
		var p struct {
			Path  string `json:"path"`
			Line  int    `json:"line"`
			Limit int    `json:"limit"`
		}
		_ = json.Unmarshal(m.get("params"), &p)
		if !e.mayRead(p.Path) {
			return deny("read " + p.Path)
		}
		b, err := readHead(p.Path, 16<<20)
		if err != nil {
			return errorResponse(id, codeNotFound, err.Error())
		}
		return response(id, map[string]string{"content": lineRange(string(b), p.Line, p.Limit)})
	case "session/request_permission":
		var p struct {
			ToolCall struct {
				Title string `json:"title"`
			} `json:"toolCall"`
			Options []struct {
				OptionID string `json:"optionId"`
				Kind     string `json:"kind"`
			} `json:"options"`
		}
		_ = json.Unmarshal(m.get("params"), &p)
		e.mu.Lock()
		e.denied = append(e.denied, "permission "+oneLine(p.ToolCall.Title, 120))
		e.mu.Unlock()
		e.logf("dun-acp: %s review: refused permission %q", e.kind, oneLine(p.ToolCall.Title, 120))
		for _, o := range p.Options {
			if o.Kind == "reject_once" || o.Kind == "reject_always" {
				return response(id, map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": o.OptionID}})
			}
		}
		return response(id, map[string]any{"outcome": map[string]string{"outcome": "cancelled"}})
	case "elicitation/create":
		e.mu.Lock()
		e.denied = append(e.denied, "form")
		e.mu.Unlock()
		return response(id, map[string]string{"action": "decline"})
	}
	return deny(method)
}

// mayRead reports whether the review may read p: in the folder, or the
// transcript itself.
func (e *reviewEngine) mayRead(p string) bool {
	if p == "" || !filepath.IsAbs(p) {
		return false
	}
	real := func(x string) string {
		x = filepath.Clean(x)
		if r, err := filepath.EvalSymlinks(x); err == nil {
			return r
		}
		return x
	}
	rp := real(p)
	if e.transcript != "" && rp == real(e.transcript) {
		return true
	}
	root := real(e.cwd)
	return e.cwd != "" && (rp == root || strings.HasPrefix(rp, root+string(filepath.Separator)))
}

// lineRange is text from line (1-based, 0 the start) for limit lines (0 all).
func lineRange(text string, line, limit int) string {
	if line <= 1 && limit <= 0 {
		return text
	}
	ls := strings.SplitAfter(text, "\n")
	if line > 1 {
		if line-1 >= len(ls) {
			return ""
		}
		ls = ls[line-1:]
	}
	if limit > 0 && limit < len(ls) {
		ls = ls[:limit]
	}
	return strings.Join(ls, "")
}

// reviewSandboxRef is the sandbox a dun review starts at: secure, or the
// host's minimum when that is stricter.
func (s *Server) reviewSandboxRef() string {
	st, err := sandbox.Lookup(reviewSandbox)
	if err != nil {
		return reviewSandbox
	}
	if s.sandboxes != nil {
		st = sandbox.Stricter(st, s.sandboxes.minimum().Effective())
	}
	if r := sandbox.Ref(st); r != "" {
		return r
	}
	return reviewSandbox
}
