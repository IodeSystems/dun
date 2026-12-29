package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// inputStream reads JSON events from stdin in a goroutine and routes them:
// user/stop → users, answer → answers. Decoupling the scanner from the turn loop
// lets an ask_user (blocked mid-turn) receive an answer.
//
// quit distinguishes the two ways users closes: an explicit stop/quit event
// closes it too, plain EOF does not. runProgrammatic drains background jobs on
// EOF but not on an explicit stop.
//
// The scanner never blocks on users. A user message goes to the queue uq;
// pumpUsers hands the queue's head to users when the turn loop takes it.
// Until 2026-12-28 the scanner sent on users itself: dund writes a
// session's first message before it answers the engine's mcp_share, and
// nothing reads users until harness.Start returns, so the scanner stopped
// on the message and the share's peer_reply behind it was read only once
// the server grace ran out (5 s on every start with a shared server).
type inputStream struct {
	users   chan userMsg
	answers chan proto.Answer
	quit    chan struct{}

	// uq is the user messages read and not yet taken from users, in the
	// order read; its head is the one pumpUsers offers. Unbounded: each is a
	// line a client wrote, and a bound would block the scanner again. While
	// it is not empty a new message joins it, never the turn or a question
	// (user), so no message passes one read before it. uend: the scanner is
	// done; ustop: by a stop or quit. Guarded by mu; ukick (cap 1) wakes
	// pumpUsers.
	uq    []userMsg
	uend  bool
	ustop bool
	ukick chan struct{}

	// mid routes a user message that arrived while a turn was in flight. The turn
	// loop is not selecting on users then, so without this the scanner blocks —
	// and blocking it also stalls the `answer` events an ask_user needs. Guarded
	// because it is set after the harness exists, while the scanner already runs.
	mu  sync.Mutex
	mid func(userMsg) bool
	// srv handles a `server` event (/rag, /lsp) inline, for the same reason as
	// mid: it must work while a turn is running.
	srv func(alias, action string)
	// srvPending holds server commands that arrived before the handler was
	// installed. The scanner starts before the harness exists, so a client that
	// writes its first line immediately would otherwise have it dropped.
	srvPending [][2]string
	// ctrl handles a `control` event (/docker, /worktree) inline.
	ctrl func(id, action, ticket string)
	// ctrlPending holds control commands that arrived before the handler was
	// installed.
	ctrlPending [][3]string
	// resetCb handles a `reset` event (clear the session store).
	resetCb func()
	// resetPending records a reset that arrived before resetCb was installed.
	// It used to be dropped silently, the one handler here that did not queue
	// (i_1m6xsseth2dmdttmhaatp7, 2026-12-07). Resets are idempotent, so a flag,
	// not a queue.
	resetPending bool
	// interruptCb handles an `interrupt` event (stop the turn in flight).
	interruptCb func(reason string)
	// agentFn handles an `agent` event: the human viewing a child's transcript
	// or telling it something. Same install-after-the-harness-exists problem as
	// srv and ctrl, so it queues the same way.
	agentFn      func(proto.AgentCmd)
	agentPending []proto.AgentCmd
	// loopFn handles dund's plan firing (LoopFire): the engine dispatches
	// ready steps with no model call. Queued until installed, like the others.
	loopFn      func(proto.LoopFire)
	loopPending []proto.LoopFire
	// peerFn handles dund's peer frames (peers.go): another session's
	// message, dund's notices. Queued until installed, like the others.
	peerFn      func(typ string, line []byte)
	peerPending []peerFrame
	// replyFn takes a peer_reply (peerLink.replyLine): a reply to this
	// engine's own request (dun_list, dun_msg, mcp_share, oauth). Inline: a
	// reply is what a running call waits on. Installed with the peer link,
	// before the harness starts: a server's start inside Start waits on one
	// (a shared server's mcp_share, an OAuth token). Behind peerFn it was read only
	// after Start, so a shared server never answered within the grace and
	// every start under dund waited all of it (5 s, 2026-12-27). Queued
	// until installed, like the others.
	replyFn      func(line []byte)
	replyPending [][]byte
	// childFn takes a command dund sent for a hosted sub-agent's session
	// (its id <session>.<n>, childhost.go): a message, an interrupt, an
	// answer. Queued until installed, like the others.
	childFn      func(childFrame)
	childPending []childFrame
	// replyTo is the person's question engineAsk waits on now (its ask id;
	// "" none): a message the person sends meanwhile is its answer
	// (replyAsk), not a message queued behind it.
	replyTo string
}

// answerByChat is the By of an answer replyAsk made from a message: the
// person replied in the chat. Made here only: dund sets an answer's By
// from its sender, so no client sends it.
const answerByChat = "chat"

// asking marks question id as the one a message answers, until done.
func (s *inputStream) asking(id string) (done func()) {
	s.mu.Lock()
	s.replyTo = id
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		if s.replyTo == id {
			s.replyTo = ""
		}
		s.mu.Unlock()
	}
}

// replyAsk answers the question the turn waits on with msg, the person's
// words (Carl 2026-12-18: "When viewing Waiting on you, and you respond in
// the agent chat, the Waiting on you takes a while to update"). Before,
// the message was queued for the turn's next tool result, which the open
// question held back: the turn and the item waited until the question
// timed out. The first message answers it; the next goes the usual way.
// Not a message with images (an answer is words) nor a command.
func (s *inputStream) replyAsk(msg userMsg) bool {
	text := strings.TrimSpace(msg.content)
	if text == "" || len(msg.images) > 0 || strings.HasPrefix(text, "/") {
		return false
	}
	s.mu.Lock()
	id := s.replyTo
	s.replyTo = ""
	s.mu.Unlock()
	if id == "" {
		return false
	}
	s.answer(proto.Answer{Value: text, AskID: id, By: answerByChat})
	return true
}

// childFrame is one command for sub-agent n's session id.
type childFrame struct {
	id     string
	n      int
	typ    string
	msg    userMsg
	ans    proto.Answer
	ctl    string // a control's target: stop-all (childhost.go)
	action string // a control's action: plan view (childhost.go)
	peer   proto.PeerMsg
}

// childCmd runs the installed child handler, queueing until one exists.
func (s *inputStream) childCmd(f childFrame) {
	s.mu.Lock()
	fn := s.childFn
	if fn == nil {
		s.childPending = append(s.childPending, f)
	}
	s.mu.Unlock()
	if fn != nil {
		fn(f)
	}
}

// setChildFn installs the handler and drains whatever arrived first.
func (s *inputStream) setChildFn(fn func(childFrame)) {
	s.mu.Lock()
	s.childFn = fn
	pending := s.childPending
	s.childPending = nil
	s.mu.Unlock()
	for _, f := range pending {
		fn(f)
	}
}

type peerFrame struct {
	typ  string
	line []byte
}

// peerCmd runs the installed peer handler, queueing until one exists. A
// peer_reply goes to replyFn.
func (s *inputStream) peerCmd(typ string, line []byte) {
	if typ == "peer_reply" {
		s.peerReply(line)
		return
	}
	s.mu.Lock()
	fn := s.peerFn
	if fn == nil {
		s.peerPending = append(s.peerPending, peerFrame{typ, line})
	}
	s.mu.Unlock()
	if fn != nil {
		fn(typ, line)
	}
}

// setPeerFn installs the handler and drains whatever arrived first.
func (s *inputStream) setPeerFn(fn func(typ string, line []byte)) {
	s.mu.Lock()
	s.peerFn = fn
	pending := s.peerPending
	s.peerPending = nil
	s.mu.Unlock()
	for _, p := range pending {
		fn(p.typ, p.line)
	}
}

// peerReply runs replyFn, queueing until it is installed.
func (s *inputStream) peerReply(line []byte) {
	s.mu.Lock()
	fn := s.replyFn
	if fn == nil {
		s.replyPending = append(s.replyPending, line)
	}
	s.mu.Unlock()
	if fn != nil {
		fn(line)
	}
}

// setReplyFn installs the peer_reply handler and drains what arrived first.
func (s *inputStream) setReplyFn(fn func(line []byte)) {
	s.mu.Lock()
	s.replyFn = fn
	pending := s.replyPending
	s.replyPending = nil
	s.mu.Unlock()
	for _, l := range pending {
		fn(l)
	}
}

// setMidTurn installs the mid-turn router (see inputStream.mid).
func (s *inputStream) setMidTurn(f func(userMsg) bool) {
	s.mu.Lock()
	s.mid = f
	s.mu.Unlock()
}

// setServerCmd installs the server-command handler (see inputStream.srv) and
// replays anything that arrived before it existed.
func (s *inputStream) setServerCmd(f func(alias, action string)) {
	s.mu.Lock()
	s.srv = f
	queued := s.srvPending
	s.srvPending = nil
	s.mu.Unlock()
	for _, c := range queued {
		f(c[0], c[1])
	}
}

// setCtrlCmd installs the control-command handler (see inputStream.ctrl) and
// replays anything that arrived before it existed.
func (s *inputStream) setCtrlCmd(f func(id, action, ticket string)) {
	s.mu.Lock()
	s.ctrl = f
	queued := s.ctrlPending
	s.ctrlPending = nil
	s.mu.Unlock()
	for _, c := range queued {
		f(c[0], c[1], c[2])
	}
}

// setInterrupt installs the interrupt handler.
func (s *inputStream) setInterrupt(f func(reason string)) {
	s.mu.Lock()
	s.interruptCb = f
	s.mu.Unlock()
}

// setResetCb installs the session-reset handler and runs a reset that
// arrived before it existed.
func (s *inputStream) setResetCb(f func()) {
	s.mu.Lock()
	s.resetCb = f
	pending := s.resetPending
	s.resetPending = false
	s.mu.Unlock()
	if pending {
		f()
	}
}

// agentCmd runs the installed agent handler, queueing until one exists.
func (s *inputStream) agentCmd(a proto.AgentCmd) {
	s.mu.Lock()
	fn := s.agentFn
	if fn == nil {
		s.agentPending = append(s.agentPending, a)
	}
	s.mu.Unlock()
	if fn != nil {
		fn(a)
	}
}

// setAgentFn installs the handler and drains whatever arrived first.
func (s *inputStream) setAgentFn(fn func(proto.AgentCmd)) {
	s.mu.Lock()
	s.agentFn = fn
	pending := s.agentPending
	s.agentPending = nil
	s.mu.Unlock()
	for _, p := range pending {
		fn(p)
	}
}

// loopFireCmd runs the installed plan-firing handler, queueing until one exists.
func (s *inputStream) loopFireCmd(lf proto.LoopFire) {
	s.mu.Lock()
	fn := s.loopFn
	if fn == nil {
		s.loopPending = append(s.loopPending, lf)
	}
	s.mu.Unlock()
	if fn != nil {
		fn(lf)
	}
}

// setLoopFn installs the plan-firing handler and drains whatever arrived first.
func (s *inputStream) setLoopFn(fn func(proto.LoopFire)) {
	s.mu.Lock()
	s.loopFn = fn
	pending := s.loopPending
	s.loopPending = nil
	s.mu.Unlock()
	for _, p := range pending {
		fn(p)
	}
}

// serverCmd runs the installed handler, queueing until one exists.
func (s *inputStream) serverCmd(alias, action string) {
	s.mu.Lock()
	f := s.srv
	if f == nil {
		s.srvPending = append(s.srvPending, [2]string{alias, action})
	}
	s.mu.Unlock()
	if f != nil {
		f(alias, action)
	}
}

// ctrlCmd runs the installed control handler, queueing until one exists.
// ticket is dund's on the person's /plan spawn (proto.ControlCmd.Ticket).
func (s *inputStream) ctrlCmd(id, action, ticket string) {
	s.mu.Lock()
	f := s.ctrl
	if f == nil {
		s.ctrlPending = append(s.ctrlPending, [3]string{id, action, ticket})
	}
	s.mu.Unlock()
	if f != nil {
		f(id, action, ticket)
	}
}

// midTurn offers text to the router, reporting whether it took it.
func (s *inputStream) midTurn(msg userMsg) bool {
	s.mu.Lock()
	f := s.mid
	s.mu.Unlock()
	return f != nil && f(msg)
}

// userMsg is one user message off the input: its text and attached images.
type userMsg struct {
	content string
	images  []proto.Image
}

// stopped reports whether users closed because of an explicit stop/quit event
// rather than EOF. Safe to call only after users is closed: pumpUsers closes
// quit first, so the happens-before is via that close.
func (s *inputStream) stopped() bool {
	select {
	case <-s.quit:
		return true
	default:
		return false
	}
}

// keptAnswers is how many answers the input keeps for a question not yet
// waiting (answer).
const keptAnswers = 8

// answer hands a to the question waiting, or keeps it for the next one to
// wait (an answer can come between the ask event and the wait, and a
// question a restart cut is asked again with the same id). It never blocks
// the reader: before 2026-12-08 the channel was unbuffered, and an answer
// no question took (one to a question already closed, or sent with none
// open) stopped the reader for good: the person's next message, an
// interrupt, every later line was never read, the engine idle and its
// clients waiting (an editor's queue held behind an unanswered prompt).
// Full, the oldest kept goes: a question takes only its own id's answer
// (awaitAnswer), so the old ones are the stale ones.
func (s *inputStream) answer(a proto.Answer) {
	for {
		select {
		case s.answers <- a:
			return
		default:
		}
		select {
		case <-s.answers:
		default:
		}
	}
}

// user routes a user message off the input: the answer to the question
// the turn waits on, into the running turn, or onto uq for the turn loop.
// Behind a queued message it joins uq, so order holds.
func (s *inputStream) user(msg userMsg) {
	s.mu.Lock()
	behind := len(s.uq) > 0
	s.mu.Unlock()
	if !behind {
		if s.replyAsk(msg) {
			return // the answer to the question the turn waits on
		}
		if s.midTurn(msg) {
			return // buffered into the running turn, or held for the next
		}
	}
	s.mu.Lock()
	s.uq = append(s.uq, msg) // only the scanner appends: behind is still true
	s.mu.Unlock()
	s.kick()
}

// endUsers records that the scanner is done (stop: by a stop or quit).
func (s *inputStream) endUsers(stop bool) {
	s.mu.Lock()
	s.uend, s.ustop = true, stop
	s.mu.Unlock()
	s.kick()
}

func (s *inputStream) kick() {
	select {
	case s.ukick <- struct{}{}:
	default:
	}
}

// pumpUsers hands uq to users in order, one when the turn loop takes it.
// The head leaves uq only once taken, so user sees it queued meanwhile.
// When the scanner is done and uq is empty it closes quit (on a stop) and
// then users, so stopped() is visible to the reader. As before the queue,
// a stop takes effect after the messages read before it.
func (s *inputStream) pumpUsers() {
	for {
		s.mu.Lock()
		if len(s.uq) == 0 {
			end, stop := s.uend, s.ustop
			s.mu.Unlock()
			if end {
				if stop {
					close(s.quit)
				}
				close(s.users)
				return
			}
			<-s.ukick
			continue
		}
		m := s.uq[0]
		s.mu.Unlock()
		s.users <- m
		s.mu.Lock()
		s.uq[0] = userMsg{}
		s.uq = s.uq[1:]
		s.mu.Unlock()
	}
}

func newInputStream() *inputStream { return newInputStreamFrom(os.Stdin) }

// newInputStreamFrom is newInputStream over an arbitrary reader, so a test can
// drive the event parsing and the EOF-vs-stop distinction without a real stdin.
func newInputStreamFrom(r io.Reader) *inputStream {
	s := &inputStream{users: make(chan userMsg), answers: make(chan proto.Answer, keptAnswers), quit: make(chan struct{}),
		ukick: make(chan struct{}, 1)}
	go s.pumpUsers()
	go func() {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var ev struct {
				Type    string `json:"type"`
				Content string `json:"content"`
				Value   string `json:"value"`
				AskID   string `json:"ask_id"`
				By      string `json:"by"`
				Skip    bool   `json:"skip"`   // answer: the person skipped
				ID      string `json:"id"`     // server/control: which target
				Action  string `json:"action"` // server/control: action to take
				Ticket  string `json:"ticket"` // control plan spawn: dund's person ticket
				Reason  string `json:"reason"` // interrupt: what stopped the turn ("" = the user)
				// user: attached images (images.go)
				Images []proto.Image `json:"images"`
				// Session is set only on a command for a hosted sub-agent's
				// session (dund's session.write): <this session>.<n>.
				Session string `json:"session"`
				// peer: another agent's message to the sub-agent (dund deliver).
				From     string `json:"from"`
				FromName string `json:"from_name"`
				Text     string `json:"text"`
			}
			if json.Unmarshal([]byte(line), &ev) != nil {
				continue
			}
			if _, n, ok := proto.ParseChildSession(ev.Session); ok {
				// Inline: an answer may be what the child's turn waits on.
				switch ev.Type {
				case "stop", "quit":
					// Never the session's own stop: a child's session is
					// ended by its parent (dunctl agent stop) or interrupted.
					ev.Type = "interrupt"
				}
				s.childCmd(childFrame{id: ev.Session, n: n, typ: ev.Type,
					msg: userMsg{content: ev.Content, images: ev.Images},
					ans: proto.Answer{Value: ev.Value, AskID: ev.AskID, By: ev.By, Skip: ev.Skip}, ctl: ev.ID, action: ev.Action,
					peer: proto.PeerMsg{From: ev.From, FromName: ev.FromName, Text: ev.Text}})
				continue
			}
			switch ev.Type {
			case "server":
				// Handled inline (see inputStream.srv): a turn may be running,
				// and this loop is also the only reader of `answer` events.
				s.serverCmd(ev.ID, ev.Action)
			case "control":
				// Handled inline (see inputStream.ctrl): docker/worktree toggles.
				s.ctrlCmd(ev.ID, ev.Action, ev.Ticket)
			case "agent":
				// The human looking at, or steering, a sub-agent. Inline for the
				// same reason as the others: a turn may be running, and this
				// loop is the only reader of `answer` events.
				s.agentCmd(proto.AgentCmd{ID: ev.ID, Action: ev.Action, Content: ev.Content, Images: ev.Images})
			case "loopfire":
				// dund's plan firing: dispatch ready steps with no model call.
				// The handler detaches (engine.go): a start may be slow, and
				// this loop is the only reader of answer and interrupt.
				var lf proto.LoopFire
				if json.Unmarshal([]byte(line), &lf) == nil {
					s.loopFireCmd(lf)
				}
			case "user":
				s.user(userMsg{content: ev.Content, images: ev.Images}) // never blocks (inputStream.uq)
			case "answer":
				s.answer(proto.Answer{Value: ev.Value, AskID: ev.AskID, By: ev.By, Skip: ev.Skip})
			case "peer", "peer_reply", "servers", "service_notice", "upgrade_hold", "mcp_notify":
				// Never an answer: a peer message cannot close an open
				// ask_user, whatever it says.
				s.peerCmd(ev.Type, []byte(line))
			case "interrupt":
				// Inline: the turn it stops is what blocks the loop.
				s.mu.Lock()
				cb := s.interruptCb
				s.mu.Unlock()
				if cb != nil {
					cb(ev.Reason)
				}
			case "reset":
				s.mu.Lock()
				cb := s.resetCb
				if cb == nil {
					s.resetPending = true
				}
				s.mu.Unlock()
				if cb != nil {
					cb()
				}
			case "stop", "quit":
				s.endUsers(true) // pumpUsers closes quit, then users
				return
			}
		}
		s.endUsers(false) // EOF: runProgrammatic drains background jobs before exiting
	}()
	return s
}

// awaitAnswerOrStop is awaitAnswer that returns harness.ErrSuspended when
// the engine is told to stop (quit) first.
func awaitAnswerOrStop(ctx context.Context, answers <-chan proto.Answer, quit <-chan struct{}, id string) (proto.Answer, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		select {
		case <-quit:
			cancel(harness.ErrSuspended)
		case <-ctx.Done():
		}
	}()
	a, err := awaitAnswer(ctx, answers, id)
	if err != nil && errors.Is(context.Cause(ctx), harness.ErrSuspended) {
		return a, harness.ErrSuspended
	}
	return a, err
}

// awaitAnswer takes the answer to question id: one naming another question
// (a late answer to one already closed) is dropped, not taken by this one.
// An answer naming none (an older client) is this one's.
func awaitAnswer(ctx context.Context, answers <-chan proto.Answer, id string) (proto.Answer, error) {
	for {
		select {
		case a, ok := <-answers:
			if !ok {
				return proto.Answer{}, fmt.Errorf("input closed")
			}
			if a.AskID != "" && a.AskID != id {
				continue
			}
			return a, nil
		case <-ctx.Done():
			return proto.Answer{}, ctx.Err()
		}
	}
}
