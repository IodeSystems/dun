package acp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// Prompts and turns (docs/acp.md, "Prompts while a turn runs"). A
// session/prompt is a dun user message; its response waits for the end of
// the turn that gave the message to the model:
//
//   - sent while idle, it starts a turn (user, not queued): that turn's end
//     answers it;
//   - sent while a turn runs, dun queues it (user, queued) and delivers it
//     into that turn's next tool result (delivered): that turn's end answers
//     it; when the turn ends first, the next turn takes it as its input
//     (delivered, no call): that turn's end answers it;
//   - taken back before the model read it (withdrawn): cancelled.
//
// So one turn's end can answer several prompts, each with the turn's stop
// reason. A prompt is matched to its user event by text, oldest first:
// dun names a message only when it takes it.

// prompt is one session/prompt waiting for its answer.
type prompt struct {
	text   string // the message sent; "" for an answer or a command
	cid    string // the command that sent it: an error ack fails it
	id     string // dun's id for the message, from its user event
	echoed bool
	// announced: the _dun/queue queued note went out for it, so a delivered
	// or withdrawn note settles a row the client has (docs/acp.md, "The queue
	// is said to the client": one note per message). A prompt said as nothing
	// is settled by no note.
	announced bool
	// delivered: its delivered went out (a steering note or a queue note).
	// The engine sends a delivered for each user entry, the turn's own
	// included (emitRecorded), so a steered message's second one is none.
	delivered bool
	// key is the gateway's name for the prompt's lines in its log
	// (_meta["dun/prompt"]), said again on the message's record seq line
	// so a tombstone finds them. "" from a client that sent none.
	key    string
	inTurn bool   // the model has it: the running turn's end answers it
	ran    bool   // inTurn, and its turn has started: an idle engine ended it (settle)
	slash  bool   // a command: its reply answers it
	cmd    string // a command's line, without its slash
	dund   bool   // one of dund's commands: dund's reply to cid answers it (dundcmd.go)
	gap    bool   // in a turn when a snapshot stood in for missed events (gapIdle)
	done   chan outcome
	// n numbers the session's prompts for the trace; at is when it was sent;
	// stuck: the trace said it is stuck (watch.go), once.
	n     int
	at    time.Time
	stuck bool
	// steer: sent as _session/steering (steer.go), whose request nothing
	// waits on: the client is told of it by _dun/steering notifications.
	// steerID is the client's id for it (params._meta["dun/steeringId"]).
	steer   bool
	steerID string
	// answers is the call of the question this prompt answered (cmd is an
	// Answer): the model has it as that call's result.
	answers string
}

type outcome struct {
	stop  sdk.StopReason
	err   error
	usage *sdk.Usage // the turn's totals, when dun said
}

func (p *prompt) resolve(o outcome) {
	select {
	case p.done <- o:
	default:
	}
}

// slashWait is how long a command with no reply is waited for: some
// change a setting and say nothing.
var slashWait = 3 * time.Second

// lateWait is how long a command's reply is still shown after slashWait
// answered its prompt. Before 2026-12-07 a reply that came after slashWait
// (/mcp info waiting on a server start; /remember or /rules summary, a
// model call) was dropped, and the editor showed nothing for a command
// that had output (i_1m99h9epd9wgnp38dak8ey).
var lateWait = 5 * time.Minute

// commandsWaiting, when set (a test), is called as a slash prompt starts
// waiting for the command list.
var commandsWaiting func()

// awaitCommands holds a slash prompt until the engine's command list has
// come, or the session ends: sent before it, the line is not known for a
// command and would go to the model as text (the gateway's session review
// prompts as soon as session/new answers). The engine sends its list as
// it starts, after Ready, and a snapshot carries it, so the list comes
// whenever the engine runs. No timer: until 2026-12-28 the wait ended at
// 10 s, and under load (an engine slow to start) the review's /file mode
// went to the model, which answered "ok" (i_1mazjf5xm6es45q50zehrz). One
// of dund's own commands does not wait: dund's list is known.
func (s *session) awaitCommands(text string) {
	if !strings.HasPrefix(text, "/") || s.cmdsIn == nil {
		return
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(text, "/"), " ")
	s.mu.Lock()
	dunds := s.dundNamed(strings.ToLower(strings.TrimSpace(name))) // dund's list came with its hello
	s.mu.Unlock()
	if dunds {
		return
	}
	select {
	case <-s.cmdsIn:
		return
	default:
	}
	if commandsWaiting != nil {
		commandsWaiting()
	}
	select {
	case <-s.cmdsIn:
	case <-s.ctx.Done():
	}
}

// cancelWait is how long a session/cancel waits for the interrupted turn's
// done before it answers the prompts itself: a cancel never hangs.
var cancelWait = 3 * time.Second

// submit sends a prompt's text: a slash command, the answer to the open
// question, or a user message. It returns the prompt to wait on.
func (s *session) submit(text string, imgs ...proto.Image) (*prompt, error) {
	return s.submitWith(text, nil, imgs...)
}

// submitWith is submit with mark applied to the prompt before it is sent,
// under the session's lock (a steering message's marks: dun's events about
// it may come before submit returns).
func (s *session) submitWith(text string, mark func(*prompt), imgs ...proto.Image) (*prompt, error) {
	if err := s.retryBad(); err != nil {
		return nil, err
	}
	s.awaitLink() // dund restarting: sent once it is back
	s.awaitCommands(text)
	// A /login that is not sent on (form.go): it may hold a key, or the
	// editor shows no forms.
	if reply := s.loginPrompt(text); reply != "" {
		return s.answered(reply), nil
	}
	// A skill's command (skills.go): the turn that uses it, or the bridge's
	// own answer.
	use, reply, skillCmd := s.skillPrompt(text)
	if reply != "" {
		return s.answered(reply), nil
	}
	if use != "" {
		text = use
	} else if s.isDundCommand(text) {
		return s.submitDund(text) // dund's own (dundcmd.go)
	}
	p := &prompt{done: make(chan outcome, 1)}
	isCmd := skillCmd || s.isCommand(text)
	s.mu.Lock()
	ask := s.ask
	if ask != nil && s.engineIdle && !s.suspended {
		// No question is open: dun's engine says it is idle. Sent as an
		// answer, the message would go to no question, and no turn would
		// answer the prompt (settle).
		ask = nil
	}
	if !isCmd {
		s.ask = nil
	}
	s.mu.Unlock()
	var cmd any
	switch {
	case isCmd:
		p.slash, p.cmd = true, strings.TrimSpace(strings.TrimPrefix(text, "/"))
		cmd = &proto.ControlCmd{ID: "slash", Action: strings.TrimPrefix(text, "/")}
	case ask != nil:
		// The question the turn waits on: this prompt is its answer, and the
		// turn that goes on with it answers the prompt.
		p.inTurn, p.ran = true, true
		p.answers = cmp.Or(ask.CallID, ask.AskID, "ask")
		cmd = &proto.Answer{Value: text, AskID: ask.AskID}
	default:
		p.text = text
		cmd = &proto.User{Content: text, Images: imgs}
		// A goal chosen in the editor is this prompt's text: the /until
		// line goes first, so the turn it starts is the run's first.
		s.mu.Lock()
		goal := s.goalPrompt(text)
		s.mu.Unlock()
		if goal != nil {
			if err := s.send("", goal); err != nil {
				return nil, err
			}
		}
	}
	p.cid = s.link0().nextCID("p")
	s.mu.Lock()
	s.pn++
	p.n, p.at = s.pn, time.Now()
	if mark != nil {
		mark(p)
	}
	behind := len(s.prompts)
	s.prompts = append(s.prompts, p)
	s.askSeq = 0 // a new prompt: its questions count from 1
	s.mu.Unlock()
	if p.slash {
		// Once p is queued: a timer that fired before found no prompt to
		// answer, and the editor waited on the command's reply.
		time.AfterFunc(slashWait, func() { s.slashTimeout(p) })
	}
	s.trace.note(s.id, fmt.Sprintf("prompt id=%d queued_behind=%d", p.n, behind))
	s.reportClient(false)
	if err := s.send(p.cid, cmd); err != nil {
		s.drop(p)
		return nil, err
	}
	return p, nil
}

// link0 is the current link, or a placeholder whose ids are still unique.
func (s *session) link0() *link {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.link == nil {
		return &link{}
	}
	return s.link
}

// wait blocks until the prompt is answered or the ACP connection ends.
func (s *session) wait(ctx context.Context, p *prompt) (sdk.PromptResponse, error) {
	select {
	case o := <-p.done:
		if o.err != nil {
			return sdk.PromptResponse{}, o.err
		}
		return sdk.PromptResponse{StopReason: o.stop, Usage: o.usage}, nil
	case <-s.ctx.Done():
		return sdk.PromptResponse{StopReason: sdk.StopReasonCancelled}, nil
	}
}

func (s *session) drop(p *prompt) {
	s.mu.Lock()
	for i, q := range s.prompts {
		if q == p {
			s.prompts = append(s.prompts[:i], s.prompts[i+1:]...)
			break
		}
	}
	s.mu.Unlock()
	s.trace.note(s.id, fmt.Sprintf("prompt dropped id=%d", p.n))
	s.reportClient(false)
}

// finish answers the prompts keep does not keep, and keeps the rest.
// Callers hold no lock.
func (s *session) finish(o outcome, take func(*prompt) bool) {
	s.mu.Lock()
	var done []*prompt
	kept := s.prompts[:0]
	for _, p := range s.prompts {
		if take(p) {
			done = append(done, p)
		} else {
			kept = append(kept, p)
		}
	}
	s.prompts = kept
	s.mu.Unlock()
	for _, p := range done {
		s.trace.note(s.id, resolvedLine(p, o))
		p.resolve(o)
	}
	if len(done) > 0 {
		s.reportClient(false)
	}
}

// resolvedLine is the trace's line for a prompt answered: its number, stop
// reason and error. Never its text.
func resolvedLine(p *prompt, o outcome) string {
	stop := string(o.stop)
	if stop == "" {
		stop = "-"
	}
	e := "-"
	if o.err != nil {
		e = fmt.Sprintf("%q", o.err.Error())
	}
	return fmt.Sprintf("prompt resolved id=%d stop=%s err=%s age=%s", p.n, stop, e, time.Since(p.at).Round(time.Millisecond))
}

// promptParts is the prompt's text and images, its images numbered after
// the session's earlier ones.
func (s *session) promptParts(blocks []sdk.ContentBlock) (string, []proto.Image) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return promptParts(blocks, s.cwd, &s.imgN)
}

// onImageRefused: dun did not send a message because of its images (no
// vision and no describer, or an unreadable file). The reason is shown as
// the agent's text, and the prompt that sent the message ends with it: no
// turn runs for it, so nothing else would answer it.
func (s *session) onImageRefused(r *proto.ImageRefused) {
	s.text(r.Message)
	s.mu.Lock()
	var mine *prompt
	for _, p := range s.prompts {
		if !p.echoed && !p.slash && p.text != "" && strings.TrimSpace(p.text) == strings.TrimSpace(r.Content) {
			mine = p
			break
		}
	}
	s.mu.Unlock()
	if mine != nil {
		s.finish(outcome{stop: sdk.StopReasonEndTurn}, func(p *prompt) bool { return p == mine })
	}
}

// The queue a message waits in is said to the client (docs/acp.md,
// "Prompts while a turn runs"): a message queued while a turn runs renders
// in the conversation where it was sent, above the composer, in the order
// it was queued, and sending it moves no row. So the bridge says the
// queue: one _dun/queue note per message — queued, with dun's id and its
// text, in the order dun queued them — then its delivery (callId of the
// result that took it) or its withdrawal, so a client draws the row where
// the message rendered and settles it without drawing another. An
// extension notification and not a user_message_chunk, as _dun/steering
// is (steer.go): a client that shows its own message would show it twice,
// and unknown notifications are ignored.
const noteQueue = "_dun/queue"

// The states of a queued message in noteQueue: queued (dun took it into
// the running turn), delivered (the model has it), withdrawn (taken back
// before the model read it: control unqueue).
const (
	queueQueued    = "queued"
	queueDelivered = "delivered"
	queueWithdrawn = "withdrawn"
)

// queueNote sends one noteQueue for p.
func (s *session) queueNote(p *prompt, state, callID string) {
	n := map[string]any{"sessionId": s.id, "id": p.id, "text": p.text, "state": state}
	if callID != "" {
		n["callId"] = callID
	}
	if err := s.peer.NotifyExtension(s.ctx, noteQueue, n); err != nil {
		s.log.Debug("acp: "+noteQueue, "session", s.id, "err", err)
	}
}

// onEcho: dun took a message. The oldest prompt of that text not yet
// matched is its sender; a message from another client is shown as the
// user's. One dun queued for the running turn is said once, queued.
func (s *session) onEcho(u *proto.UserEcho) {
	s.mu.Lock()
	var mine *prompt
	for _, p := range s.prompts {
		if !p.echoed && !p.slash && p.text != "" && strings.TrimSpace(p.text) == strings.TrimSpace(u.Content) {
			mine = p
			break
		}
	}
	say := false
	if mine != nil {
		mine.echoed, mine.id = true, u.ID
		if !u.Queued {
			mine.inTurn = true
		}
		// A steered message is said by _dun/steering alone: one
		// announcement for it, not two. An echo with no id (an engine
		// older than ids) names nothing: delivered and withdrawn match on
		// it, so a row said now would never settle.
		say = u.Queued && !mine.steer && u.ID != ""
		mine.announced = say
	}
	// A steered message dund did not queue started a turn as its input
	// (its engine was idle: the turn the client saw had just ended). dund
	// says no delivered of it, so the bridge does.
	started := mine != nil && mine.steer && !u.Queued && !mine.delivered
	if started {
		mine.delivered = true
	}
	s.mu.Unlock()
	if say {
		s.queueNote(mine, queueQueued, "")
	}
	if started {
		s.steering(mine, steerDelivered, "", "")
	}
	if mine == nil {
		// Named by dun's id on it and on its record seq line (onDelivered),
		// so a tombstone finds it.
		up := sdk.UpdateUserMessageText(u.Content)
		if u.ID != "" {
			up.UserMessageChunk.Meta = sdk.Meta{messageKey: jsonString(u.ID)}
		}
		s.update(up)
	}
}

// onDelivered: dun gave queued messages to the model. Into a running
// turn's tool result (a call), that turn's end answers them; with no call,
// the turn that takes them as input (its turn event) does.
func (s *session) onDelivered(d *proto.Delivered) {
	s.mu.Lock()
	var steered, plain []*prompt
	for _, p := range s.prompts {
		if p.id != "" && slices.Contains(d.IDs, p.id) && !p.delivered {
			p.inTurn, p.delivered = true, true
			if d.CallID != "" {
				p.ran = true
			}
			if p.steer {
				steered = append(steered, p)
			} else {
				plain = append(plain, p)
			}
		}
	}
	s.mu.Unlock()
	for _, p := range steered {
		s.steering(p, steerDelivered, d.CallID, "")
	}
	for _, p := range plain {
		if p.announced {
			s.queueNote(p, queueDelivered, d.CallID)
		}
	}
}

func (s *session) onWithdrawn(ids []string) {
	s.mu.Lock()
	var steered, plain []*prompt
	for _, p := range s.prompts {
		if p.id != "" && slices.Contains(ids, p.id) {
			if p.steer {
				steered = append(steered, p)
			} else {
				plain = append(plain, p)
			}
		}
	}
	s.mu.Unlock()
	for _, p := range steered {
		s.steering(p, steerWithdrawn, "", "")
	}
	for _, p := range plain {
		if p.announced {
			s.queueNote(p, queueWithdrawn, "")
		}
	}
	s.finish(outcome{stop: sdk.StopReasonCancelled}, func(p *prompt) bool { return p.id != "" && slices.Contains(ids, p.id) })
}

// onTurn: a turn started. A command that started it is answered by its end;
// so are the prompts a gap held (gapIdle): the events are followed again.
func (s *session) onTurn() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.streamed, s.gap = false, false
	s.turnN++  // its text is a message of its own (agentText)
	s.stateN++ // not idle: a settle check from before is off
	for _, p := range s.prompts {
		p.gap = false
		if p.slash {
			p.slash, p.inTurn = false, true
		}
		if p.inTurn {
			p.ran = true
		}
	}
}

// settleWait is how long dun's engine stays idle, with no turn_state
// since, before settle answers the prompts no turn will: the events that
// end a turn (done, error) come just before or after the idle state, and
// they say the stop reason.
var settleWait = 2 * time.Second

// onIdle: a turn_state. An idle one with no question open starts a settle
// check; any later turn_state calls it off.
func (s *session) onIdle(ts *proto.TurnState) {
	s.mu.Lock()
	s.stateN++
	n := s.stateN
	s.mu.Unlock()
	if ts.Phase != proto.PhaseIdle || ts.Ask != nil || ts.Mount != nil || ts.NetWait != nil {
		return
	}
	queued := make([]string, 0, len(ts.Queued))
	for _, q := range ts.Queued {
		queued = append(queued, q.ID)
	}
	time.AfterFunc(settleWait, func() {
		s.settle(n, queued)
		observed(s, "settled")
	})
}

// settle: dun's engine idle, no question open, and no turn_state since
// (n). Every prompt is answered exactly once, so one that no turn will
// answer is answered now (docs/acp.md, "Prompts while a turn runs"):
//
//   - one whose turn started (ran) and whose done never came: an engine
//     that stopped or crashed mid-turn sends none (dund says idle for it);
//   - one dun queued that is in no queue now, neither delivered nor
//     withdrawn: the queue went with its engine.
//
// A question left open as text, from a turn that is over, is closed: the
// next prompt is a message, not an answer that no question takes. Not
// while a question a restart suspended waits for the next engine, nor
// while a stop condition's run goes on (until.go). Before 2026-12-08 only
// a gap (a lost link) ended such prompts: the editor waited on them with
// dun idle, and one that sends its queued messages one at a time held them
// behind the unanswered one.
func (s *session) settle(n uint64, queued []string) {
	s.mu.Lock()
	if n != s.stateN || s.suspended || (s.untilHeld && s.untilRunning()) {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.endOrphans() // no turn runs: a call still running is over (orphans.go)
	s.mu.Lock()
	if n != s.stateN {
		s.mu.Unlock()
		return
	}
	s.ask = nil
	left := func(p *prompt) bool {
		return (p.inTurn && p.ran) || (p.echoed && !p.inTurn && !slices.Contains(queued, p.id))
	}
	if !slices.ContainsFunc(s.prompts, left) {
		s.mu.Unlock()
		return
	}
	stop := sdk.StopReasonEndTurn
	if s.cancel {
		stop = sdk.StopReasonCancelled
	}
	s.mu.Unlock()
	s.trace.note(s.id, "settle: dun idle; answering the prompts no turn will")
	s.endPrompts(outcome{stop: stop}, left)
}

// onDone: the turn ended. Interrupted, or ended after a session/cancel,
// is cancelled; held (an automatic turn that did not start) ends nothing.
func (s *session) onDone(d *proto.Done) {
	if d.Reason == "held" {
		return
	}
	// The engine stopped with a question open (a kill, a restart, a model
	// switch): the turn is not over. The prompt stays held, a form stays
	// open, and the next engine asks the question again (ask.go); the turn
	// that goes on with its answer ends the prompt.
	if d.Reason == "suspended" {
		s.mu.Lock()
		s.suspended = true
		s.mu.Unlock()
		return
	}
	s.endOrphans() // the turn's calls ended before its done: one that did not is over
	stop := sdk.StopReasonEndTurn
	s.mu.Lock()
	if d.Reason == "interrupted" || s.cancel {
		stop = sdk.StopReasonCancelled
	}
	// A stop condition's run goes on (until.go): its prompts are answered
	// when it stops.
	if hold := stop == sdk.StopReasonEndTurn && s.untilRunning(); hold {
		s.untilHeld, s.streamed, s.ask = true, false, nil
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.endTurn(stop, nil)
}

// onError: the turn failed; its prompts get the error.
func (s *session) onError(e *proto.Error) {
	s.endTurn("", errors.New("dun: "+e.Error))
}

// endTurn answers the prompts the turn held and closes its question.
// A turn that ends with nodes blocked on the person ends on their
// questions, and one that leaves others open says which (sayWaiting).
//
// The stop reason stays end_turn even then: ACP's other reasons each
// mean something false here (max_tokens, max_turn_requests: a limit was
// hit; refusal: the editor drops the prompt from the history; cancelled:
// only for session/cancel), and ACP has no "waiting on the user". The
// turn did end; what waits is said as its last text and in the plan
// entries (text and _meta), not in the stop reason.
func (s *session) endTurn(stop sdk.StopReason, err error) {
	if err == nil && stop == sdk.StopReasonEndTurn {
		s.sayWaiting()
	}
	s.endPrompts(outcome{stop: stop, err: err}, func(p *prompt) bool { return p.inTurn })
}

// sayWaiting says the plan's nodes blocked on the person, as the turn's
// last text, when they changed since last said. A turn may end with them
// open by design (the idle check leaves them out: they wait on the
// person), but the editor showed "done" and a pending entry, the question
// unseen (i_1m92ax8046wc7yxanm0hjs, 2026-12-07). Said once per change, so
// a person who answers later is not told at every turn's end. The nodes
// left open that do not wait on the person are said after them
// (turnEndNote), under the same once-per-change rule.
func (s *session) sayWaiting() {
	s.mu.Lock()
	note := turnEndNote(s.lastPlan)
	say := note != "" && note != s.waitingSaid
	s.waitingSaid = note
	s.mu.Unlock()
	if say {
		s.update(s.agentText("\n\n"+note, true))
	}
}

// endPrompts ends the turn for the prompts take takes: the turn's state is
// reset, its question closed, and they get o with the turn's usage.
func (s *session) endPrompts(o outcome, take func(*prompt) bool) {
	s.mu.Lock()
	s.cancel, s.streamed, s.ask, s.untilHeld, s.suspended, s.gap = false, false, nil, false, false, false
	s.open = nil
	stopPerm := s.permStop
	s.mu.Unlock()
	if stopPerm != nil {
		stopPerm()
	}
	s.resendPlan()
	o.usage = s.takeTurnUsage()
	s.finish(o, take)
}

// failAll answers every prompt with err: the session is gone.
func (s *session) failAll(err error) {
	s.finish(outcome{err: err}, func(*prompt) bool { return true })
}

// failCID fails the prompt sent by command cid; false when none was.
func (s *session) failCID(cid string, err error) bool {
	found := false
	s.finish(outcome{err: err}, func(p *prompt) bool {
		if p.cid == cid {
			found = true
			return true
		}
		return false
	})
	return found
}

// slashReply shows a command's answer and answers its prompt. With no
// command prompt waiting, the answer is still shown when one of this
// bridge's commands had its prompt ended by slashWait and is owed a reply
// (slashTimeout): a slow command's output comes after its prompt ended,
// and is not lost. A reply to another client's command, with none owed,
// is not shown.
func (s *session) slashReply(msg string) {
	p := s.slashWaiting()
	if p == nil {
		if strings.TrimSpace(msg) != "" && s.takeLate() {
			s.text(slashText(msg))
		}
		return
	}
	if strings.TrimSpace(msg) != "" {
		s.text(slashText(msg))
	}
	s.slashDone(p)
}

// slashWaiting is the oldest command prompt still waiting for its reply.
func (s *session) slashWaiting() *prompt {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, q := range s.prompts {
		if q.slash {
			return q
		}
	}
	return nil
}

// slashView answers the waiting command prompt with text when match takes
// its line. Some commands answer with a view's data (the plan, /mcp tools,
// suggestions), which the TUI draws as a screen; the editor has no screen
// for it, so the text is the answer, or it shows nothing for the command
// (i_1m99h9epd9wgnp38dak8ey, 2026-12-07).
func (s *session) slashView(match func(cmd string) bool, text func() string) {
	if p := s.slashWaiting(); p != nil && match(strings.ToLower(p.cmd)) {
		s.slashReply(text())
	}
}

// slashDone answers a command prompt that is still one (no turn took it);
// false when it was not.
func (s *session) slashDone(p *prompt) bool {
	answered := false
	s.finish(outcome{stop: sdk.StopReasonEndTurn}, func(q *prompt) bool {
		if q == p && q.slash {
			answered = true
			return true
		}
		return false
	})
	return answered
}

// slashTimeout: slashWait passed with no reply. The prompt is answered (a
// command that says nothing must not hold the editor), and the command's
// reply is owed a showing for lateWait (slashReply).
func (s *session) slashTimeout(p *prompt) {
	// Owed before the prompt is answered: a reply that comes the moment
	// the editor has its answer finds the debt (it was dropped under load).
	until := time.Now().Add(lateWait)
	s.mu.Lock()
	s.late = append(s.late, until)
	s.mu.Unlock()
	if s.slashDone(p) {
		return
	}
	s.mu.Lock()
	if i := slices.Index(s.late, until); i >= 0 {
		s.late = slices.Delete(s.late, i, i+1)
	}
	s.mu.Unlock()
}

// takeLate uses up the oldest owed reply not expired; false when none is.
func (s *session) takeLate() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for len(s.late) > 0 {
		until := s.late[0]
		s.late = s.late[1:]
		if now.Before(until) {
			return true
		}
	}
	return false
}

// stop is session/cancel: queued messages of the turn are taken back, the
// turn is interrupted, and every prompt is answered cancelled — at once
// for those dun has not taken, at the turn's end for the rest. That end
// is not waited for past cancelWait, nor when the engine says no turn runs
// (cancelIdle), nor when the interrupt cannot be sent: a cancel never
// hangs, whatever the bridge missed.
func (s *session) stop() {
	s.mu.Lock()
	s.cancel = true
	queued := false
	var held []*prompt
	for _, p := range s.prompts {
		switch {
		case p.inTurn:
			held = append(held, p)
		case p.echoed:
			queued = true
			held = append(held, p)
		}
	}
	s.mu.Unlock()
	s.finish(outcome{stop: sdk.StopReasonCancelled}, func(p *prompt) bool { return !p.echoed && !p.inTurn })
	if queued {
		_ = s.send("", &proto.ControlCmd{ID: "unqueue"})
	}
	if len(held) == 0 {
		s.mu.Lock()
		s.cancel = false // no turn of ours to end
		idle := s.engineIdle
		s.mu.Unlock()
		if idle {
			s.endOrphans() // a Stop on a call left running: no turn runs, so it is over (orphans.go)
		}
		return
	}
	if err := s.send("", &proto.Interrupt{}); err != nil {
		s.cancelHeld(held)
		return
	}
	time.AfterFunc(cancelWait, func() { s.cancelHeld(held) })
}

// stopTurnKey in session/cancel's _meta: the person's Stop (the desk's),
// which ends the engine's turn whoever started it (docs/acp.md
// "session/cancel"). Advertised as agentCapabilities._meta["dun/stopTurn"].
const stopTurnKey = "dun/stopTurn"

// stopTurnAsked reports whether a cancel's _meta asks to stop the turn.
func stopTurnAsked(m sdk.Meta) bool {
	var b bool
	return json.Unmarshal(m[stopTurnKey], &b) == nil && b
}

// stopTurn is stop for the person's Stop: a turn this bridge holds no
// prompt in (one that began before the desk opened the session, a
// continuation, a woken process's) is interrupted too. Before 2026-12-17
// such a cancel sent nothing, and a running call (Carl's dunctl ask) ran
// on under the desk's Stop.
func (s *session) stopTurn() {
	s.mu.Lock()
	own := slices.ContainsFunc(s.prompts, func(p *prompt) bool { return p.inTurn || p.echoed })
	idle := s.engineIdle
	s.mu.Unlock()
	if own || idle {
		s.stop()
		return
	}
	_ = s.send("", &proto.Interrupt{})
}

// cancelHeld answers cancelled those of held a session/cancel left waiting
// and still waiting.
func (s *session) cancelHeld(held []*prompt) {
	s.mu.Lock()
	left := slices.ContainsFunc(s.prompts, func(p *prompt) bool { return slices.Contains(held, p) })
	s.mu.Unlock()
	if left {
		s.endPrompts(outcome{stop: sdk.StopReasonCancelled}, func(p *prompt) bool { return slices.Contains(held, p) })
	}
}

// cancelIdle: the engine's reply to an interrupt when no turn runs. With a
// session/cancel waiting, its prompts are answered cancelled now (no done
// will come) and the reply is not shown.
func (s *session) cancelIdle() bool {
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if !cancel {
		return false
	}
	s.endPrompts(outcome{stop: sdk.StopReasonCancelled}, func(p *prompt) bool { return p.inTurn || p.echoed })
	return true
}

// questionOnly: the session's prompts all wait on a question the engine
// holds (it is open, and each prompt's turn has the model's message), so
// the engine is idle and a restart suspends the question.
func (s *session) questionOnly() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.perm == "" && s.ask == nil {
		return false
	}
	for _, p := range s.prompts {
		if !p.inTurn || p.slash {
			return false
		}
	}
	return true
}
