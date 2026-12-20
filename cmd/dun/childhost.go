package main

import (
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/agent"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// Hosted sub-agents (docs/sessions.md "Sub-agents are sessions";
// decisions.md "A sub-agent is a hosted session"). Under dund every child
// of this session is a session of its own, <parent>.<n>, and stays a
// harness in this process: its MCP servers, tree and client are ours. Its
// events go out on our stdio tagged with its session id (emit's Session),
// so dund numbers and keeps them in that session's log; the commands dund
// sends for that id come back to it here (inputStream.childCmd). No
// second process: a child costs a harness, not an engine and its servers.

// childHost is harness.ChildHost for this engine.
type childHost struct {
	out *emitter     // the session's: one writer, so lines never interleave
	in  *inputStream // the session's: its quit ends a child's wait too
	ask bool         // the session asks the person (not --non-interactive)

	mu   sync.Mutex
	kids map[string]*hostedChild
}

// hostedChild is one child's session ends: its emitter (tagged with its
// id, its own turn_state) and the answers to its questions.
type hostedChild struct {
	em      *emitter
	answers *inputStream
}

func newChildHost(out *emitter, in *inputStream, ask bool) *childHost {
	return &childHost{out: out, in: in, ask: ask, kids: map[string]*hostedChild{}}
}

var _ harness.ChildHost = (*childHost)(nil)

// sharedOut writes a child's lines through the session's emitter's writer,
// under its lock: one line at a time on the one stdout.
type sharedOut struct{ e *emitter }

func (s sharedOut) Write(b []byte) (int, error) {
	s.e.mu.Lock()
	defer s.e.mu.Unlock()
	var w io.Writer = os.Stdout
	if s.e.w != nil {
		w = s.e.w
	}
	return w.Write(b)
}

// child is id's ends, made at its first use.
func (c *childHost) child(id string) *hostedChild {
	c.mu.Lock()
	defer c.mu.Unlock()
	if k := c.kids[id]; k != nil {
		return k
	}
	em := &emitter{w: sharedOut{c.out}, session: id}
	em.turn = newTurnTracker(em, nil)
	k := &hostedChild{em: em, answers: &inputStream{answers: make(chan proto.Answer, keptAnswers), quit: c.in.quit}}
	c.kids[id] = k
	return k
}

// Wire gives child id's Config a session's callbacks, on its emitter.
func (c *childHost) Wire(id string, cfg *harness.Config) {
	em := c.child(id).em
	cfg.OnToken = func(s string) { em.emit(&proto.Token{Text: s}) }
	cfg.OnReasoning = func(s string) { em.emit(&proto.Reasoning{Text: s}) }
	cfg.OnToolStart = func(t harness.ToolStart) {
		em.emit(&proto.ToolCall{CallID: t.CallID, Tool: t.Tool, Args: t.Args, TitleForUser: t.TitleForUser})
	}
	cfg.OnToolEnd = func(r harness.ToolEnd) {
		em.emit(&proto.ToolResult{CallID: r.CallID, Tool: r.Tool, Result: r.Result,
			IsError: r.IsError, ElapsedMS: r.Elapsed.Milliseconds(), Edits: editsProto(r.Edits)})
	}
	cfg.OnNotify = func(text string) { em.emit(&proto.Notification{Text: text}) }
	cfg.OnMetaNote = func(tag, text string) { em.emit(&proto.Notification{Kind: "meta", Tag: tag, Text: text}) }
	// Its own jobs, on its own session: the harness hook chains this
	// before forwarding the list to the parent's AgentJobs.
	cfg.OnJobs = func(js []harness.JobInfo) { em.emit(&proto.Jobs{Jobs: jobsProto(js)}) }
	cfg.OnRetry = func(n harness.RetryNote) { em.emit(retryEvent(n)) }
	if c.ask {
		// Its questions and approvals are its own session's: asked there,
		// answered there (routed by its id, inputStream.childCmd).
		cfg.Ask = engineAsk(em, c.child(id).answers)
	}
}

// TurnBegan says a turn of child id: the message it takes, then the turn.
func (c *childHost) TurnBegan(id, text string) {
	em := c.child(id).em
	if strings.TrimSpace(text) != "" {
		em.emit(&proto.UserEcho{ID: harness.NewMessageID(), Content: text})
	}
	em.emit(&proto.Turn{Kind: "user"})
}

// QueuedEcho echoes a tell queued for child id's running turn, live and
// tagged with its id: as a session's mid-turn echo, Queued and under the
// message's own id, so the continuation's TurnBegan (empty text) is not
// a second echo of it.
func (c *childHost) QueuedEcho(id, msgID, text string) {
	em := c.child(id).em
	if strings.TrimSpace(text) != "" {
		em.emit(&proto.UserEcho{ID: msgID, Content: text, Queued: true})
	}
}

// TurnEnded says how it ended, as endTurn says a session's.
func (c *childHost) TurnEnded(id string, res agent.TurnResult, err error) {
	em := c.child(id).em
	switch {
	case errors.Is(err, harness.ErrInterrupted):
		em.emit(&proto.Done{Reason: "interrupted"})
	case err != nil:
		em.emit(&proto.Error{Error: err.Error()})
	default:
		if strings.TrimSpace(res.Reply) != "" {
			em.emit(&proto.Message{Role: "assistant", Content: res.Reply})
		}
		em.emit(&proto.Done{})
	}
}

// command is dund's command for child n's session (id): a message, an
// interrupt or an answer; the rest are its parent's to take.
func (c *childHost) command(h *harness.Harness, id string, n int, typ string, msg userMsg, a proto.Answer) {
	k := c.child(id)
	switch typ {
	case "user":
		if k.answers.replyAsk(msg) {
			return // the answer to the question its turn waits on
		}
		out := h.AgentMessage(n, msg.content, dunImages(msg.images))
		if !strings.HasPrefix(out, "Told agent") && !strings.HasPrefix(out, "Queued for agent") {
			k.em.emit(&proto.Notification{Text: out})
		}
	case "interrupt":
		h.AgentInterrupt(n)
	case "answer":
		k.answers.answer(a)
	default:
		parent, _, _ := harness.ParseChildID(id)
		k.em.emit(&proto.Error{Error: "a sub-agent's session takes messages, interrupts and answers; " + typ + " is its parent session's (" + parent + ")"})
	}
}

// stopAll is Stop all from child n's own session (id): its turn, its
// commands and its calls end (harness AgentStopAll); the answer goes on
// its session, as the session's own Stop all's does.
func (c *childHost) stopAll(h *harness.Harness, id string, n int) {
	ev := stopAllCmd(h, "agent "+strconv.Itoa(n))
	ev.Action = ""
	c.child(id).em.emit(ev)
}
