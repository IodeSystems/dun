package harness

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// End call (Carl 2026-12-17, docs/sessions.md "Ending one tool call"):
// the person ends one running tool call, not the turn. That call alone is
// finished with an error result the model reads ("The user ended this
// call: <reason>"), and the turn goes on: the model gets the result and
// continues, as after any failed call.
//
// Each dispatched call has its own context (withEndable); EndCall cancels
// it with the reason as its cause. What a call is waiting on goes with
// it: a bash command's process group is killed (withExec's hook), a
// question is withdrawn (Config.Ask sees the cause: EndedReason), an MCP
// request is cancelled with its context, a sub-agent the call started is
// stopped. A call that already ended is refused, and nothing changes.

// ErrCallEnded is EndCall's cause: the person ended the call.
var ErrCallEnded = errors.New("the user ended this call")

// ErrNoCall is EndCall's answer for a call that is not running (it ended
// already, or never ran here).
var ErrNoCall = errors.New("that call is not running: it ended already")

// callEnded is a call's cancel cause: ErrCallEnded with the reason.
type callEnded struct{ reason string }

func (e callEnded) Error() string   { return EndedText(e.reason) }
func (e callEnded) Is(t error) bool { return t == ErrCallEnded }

// endedPrefix starts an ended call's result.
const endedPrefix = "The user ended this call"

// EndedText is the result the model reads for a call the person ended.
func EndedText(reason string) string {
	reason = strings.Join(strings.Fields(reason), " ")
	if reason == "" {
		return endedPrefix + "."
	}
	return endedPrefix + ": " + reason
}

// EndedReason is the reason the person ended the call ctx dispatches;
// false while it runs.
func EndedReason(ctx context.Context) (string, bool) {
	var e callEnded
	if errors.As(context.Cause(ctx), &e) {
		return e.reason, true
	}
	return "", false
}

// endableCall is one running call that may be ended.
type endableCall struct {
	name   string // the tool's (StopAll's report)
	mu     sync.Mutex
	cancel context.CancelCauseFunc
	hooks  []func()
	ended  bool
	reason string
}

// end ends it once: false when it was ended already.
func (c *endableCall) end(reason string) bool {
	c.mu.Lock()
	if c.ended {
		c.mu.Unlock()
		return false
	}
	c.ended, c.reason = true, reason
	hooks := c.hooks
	c.hooks = nil
	c.mu.Unlock()
	c.cancel(callEnded{reason})
	for _, f := range hooks {
		f()
	}
	return true
}

func (c *endableCall) endedReason() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reason, c.ended
}

// liveCalls are the calls running now, by call id.
type liveCalls struct {
	mu sync.Mutex
	m  map[string]*endableCall
}

func (l *liveCalls) add(id string, c *endableCall) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string]*endableCall{}
	}
	l.m[id] = c
}

func (l *liveCalls) remove(id string, c *endableCall) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m[id] == c {
		delete(l.m, id)
	}
}

func (l *liveCalls) get(id string) *endableCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.m[id]
}

type liveCallKey struct{}

// onCallEnd runs f when the call ctx dispatches is ended (at once when it
// was ended already). A call that cannot be ended ignores it.
func onCallEnd(ctx context.Context, f func()) {
	c, _ := ctx.Value(liveCallKey{}).(*endableCall)
	if c == nil {
		return
	}
	c.mu.Lock()
	if !c.ended {
		c.hooks = append(c.hooks, f)
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	f()
}

// EndCall ends running call id with the person's reason: its result is
// EndedText(reason), and the turn goes on. ErrNoCall for a call that is
// not running, or was ended already.
//
// A call this engine does not run but the conversation holds with no
// result (an orphan: the last engine ran it, and a restart neither asked
// it again nor healed it yet) is ended too, while no turn runs: its result
// is EndedText(reason), recorded for the model's next turn, a question
// kept for a replay is dropped, and the clients are told it ended. Before
// 2026-12-18 End call refused it ("not running"), and the desk had no way
// to end an ask_user that showed running with no question open (Carl).
func (h *Harness) EndCall(id, reason string) error {
	c := h.liveCalls.get(id)
	if c != nil && c.end(reason) {
		return nil
	}
	if c == nil && h.endOrphan(id, reason) {
		return nil
	}
	return ErrNoCall
}

// endOrphan ends orphan call id (EndCall); false when it is no orphan: it
// has a result, it is not in the conversation, or a turn runs (whose
// round may yet dispatch it).
func (h *Harness) endOrphan(id, reason string) bool {
	if h.store == nil || h.isChild() || h.gate.Active() {
		return false
	}
	entries, err := h.store.Context(context.Background(), "dun")
	if err != nil || !unanswered(entries, id) {
		return false
	}
	var call agent.Entry
	for _, e := range entries {
		if e.Kind == agent.KindToolCall && e.ToolCallID == id {
			call = e
		}
	}
	if p := h.pendingRead(); p != nil && p.CallID == id {
		h.pendingWrite(nil)
	}
	text := EndedText(reason)
	h.store.appendSilent(agent.Entry{ID: uuid.New().String(), Kind: agent.KindToolResult, ToolCallID: id,
		ToolName: call.ToolName, Content: text, CreatedAt: time.Now().UnixNano()})
	h.tellOrphanEnd(call, text)
	return true
}

// withEndable gives each call a context of its own that EndCall cancels.
// Inside withToolEvents: the ended call's result is the shown one too.
func withEndable(inner agent.ToolDispatcher, h *Harness) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if tc.ID == "" || byHand(ctx) {
			return inner(ctx, tc)
		}
		// Not cancelled when the call returns: what a call started on its
		// context lives as long as the turn's, as before End call.
		cctx, cancel := context.WithCancelCause(ctx)
		c := &endableCall{name: tc.Function.Name, cancel: cancel}
		h.liveCalls.add(tc.ID, c)
		defer h.liveCalls.remove(tc.ID, c)
		// A sub-agent this call started stops with it.
		onCallEnd(context.WithValue(cctx, liveCallKey{}, c), func() {
			if n := h.toolCur.agentOf(tc.ID); n > 0 {
				if sa := h.agentByID(n); sa != nil {
					sa.stop()
				}
			}
		})
		out, err := inner(context.WithValue(cctx, liveCallKey{}, c), tc)
		reason, ended := c.endedReason()
		if !ended {
			return out, err
		}
		text := EndedText(reason)
		_, asked := askCall(tc.Function.Arguments)
		if was := strings.TrimSpace(out.Text); was != "" && err == nil && tc.Function.Name == "exec" && !asked {
			text += "\n\nIts output until then:\n" + was
		}
		h.toolCur.setShown(tc.ID, text)
		return llm.TextResult(text), nil
	}
}

// EndedContext is ctx as a call the person ended with reason sees it:
// what a Config.Ask outside this package is tested with.
func EndedContext(ctx context.Context, reason string) context.Context {
	c, cancel := context.WithCancelCause(ctx)
	cancel(callEnded{reason})
	return c
}
