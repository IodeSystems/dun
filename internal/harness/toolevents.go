package harness

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// A tool call is two events with one id: ToolStart when dispatch begins, so
// a client shows the tool running, and ToolEnd when it returns. Clients pair
// them by CallID (the id the model gave the call, which history's tool_call
// and tool_result items carry too); they do not guess which call a result is
// for.

// ToolStart is a tool call beginning.
type ToolStart struct {
	CallID string
	Tool   string
	Args   map[string]any
	// Agent is the sub-agent an agent call acts on (args.id); 0 for a
	// spawn, whose number ToolEnd carries, and for any other tool.
	Agent int
	// Alias is the name the model sent when dun ran the call as another
	// tool (shell as bash): Tool is dun's name. "" otherwise.
	Alias string
	// TitleForUser is the call's line for the person watching, the
	// title_for_user the model sent with it (titleforuser.go); "" for none.
	TitleForUser string
	// Again: a call an earlier engine wrote and this one runs again
	// (Replay). Its write sent its event then; this start is the one the
	// clients get of it now.
	Again bool
}

// againKey marks a dispatch of a call an earlier engine wrote (Replay).
type againKey struct{}

// isAgain reads againKey.
func isAgain(ctx context.Context) bool { v, _ := ctx.Value(againKey{}).(bool); return v }

// ToolEnd is a tool call's result, as the person is shown it (the capped
// form, cappedReporter), whether it failed, and how long it ran.
type ToolEnd struct {
	CallID  string
	Tool    string
	Result  string
	IsError bool
	Elapsed time.Duration
	// Agent is the sub-agent an agent call acted on (the legacy agent tool's,
	// by its id argument); 0 for any other call.
	Agent int
	// Edits are the files the call changed (withEdits, fileedits.go).
	Edits []FileEdit
	// Ran and RanArgs are the call as its tool reported it ran: dun's own
	// tool name (exec, not bash) and the arguments it ran with. Empty for
	// a call no tool reported (cappedReporter).
	Ran     string
	RanArgs map[string]any
}

// ToolFailed reads whether a result is a failure: exec's own exit marker,
// or the ERROR a dispatcher returns for a call that did not run.
func ToolFailed(tool, result string) bool {
	r := strings.TrimSpace(result)
	if tool == "exec" {
		lines := strings.Split(r, "\n")
		if strings.HasPrefix(strings.TrimSpace(lines[len(lines)-1]), "[exit:") {
			return true
		}
	}
	return strings.HasPrefix(r, "ERROR") || strings.HasPrefix(r, "error:") || strings.HasPrefix(r, endedPrefix)
}

// toolCur holds the calls being dispatched, one frame each: what the
// reporter fills with the shown result, the sub-agent and the edits.
// Dispatch is one call at a time (agentkit's turn loop); frames stack so a
// call made from inside another keeps each call's notes in its own frame.
type toolCur struct {
	mu     sync.Mutex
	frames []*toolFrame
}

// toolFrame is one call's notes.
type toolFrame struct {
	id, tool string
	reported string
	has      bool
	ran      string         // the tool name a reporter gave (dun's own: exec), "" for none
	ranArgs  map[string]any // the arguments it gave with it
	agent    int            // the sub-agent the call started or acted on (noteAgent)
	edits    []FileEdit     // the files the call changed (noteEdits)
}

// begin opens call id's frame; end closes it, and returns its notes.
func (c *toolCur) begin(id, tool string) *toolFrame {
	f := &toolFrame{id: id, tool: tool}
	c.mu.Lock()
	c.frames = append(c.frames, f)
	c.mu.Unlock()
	return f
}

func (c *toolCur) end(f *toolFrame) toolFrame {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.frames = slices.DeleteFunc(c.frames, func(g *toolFrame) bool { return g == f })
	return *f
}

// frameLocked is the frame a note goes to: the latest whose match holds;
// else the one frame open, when only one is (no other call's to take);
// else nil, and the note is dropped. Never another call's frame: a call
// that outlives its caller must not write onto the next call's.
func (c *toolCur) frameLocked(match func(*toolFrame) bool) *toolFrame {
	for i := len(c.frames) - 1; i >= 0; i-- {
		if match(c.frames[i]) {
			return c.frames[i]
		}
	}
	if len(c.frames) == 1 {
		return c.frames[0]
	}
	return nil
}

// appendShown adds text to call id's shown result, when a reporter gave
// one: what a wrapper adds after the call (a plan notice) is in the
// tool_result event too, as the model got it.
func (c *toolCur) appendShown(id, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if f := c.frameLocked(func(f *toolFrame) bool { return f.id == id }); f != nil && f.has {
		f.reported += text
	}
}

// setShown makes text call id's shown result: an ended call's
// (toolend.go), whatever a reporter gave.
func (c *toolCur) setShown(id, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if f := c.frameLocked(func(f *toolFrame) bool { return f.id == id }); f != nil {
		f.reported, f.has = text, true
	}
}

// noteShown appends text to the result the model reads and to call id's
// shown result together, so what the model saw rides into the
// tool_result event and the record (dun.jsonl) keeps it. When no
// reporter gave a result, appendShown is a no-op and withToolEvents'
// resultShown fallback already carries the appended text: no double-append.
func (h *Harness) noteShown(id string, out *llm.ToolResult, text string) {
	out.Text += text
	h.toolCur.appendShown(id, text)
}

// report records the shown result of a call of tool, and the arguments
// the tool ran with: the reporter knows the tool, not the call.
func (c *toolCur) report(tool string, args map[string]any, result string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if f := c.frameLocked(func(f *toolFrame) bool { return f.tool == tool }); f != nil {
		f.reported, f.has = result, true
		f.ran, f.ranArgs = tool, args
	}
}

// noteEdits records the files call id changed, for its tool_result event.
func (c *toolCur) noteEdits(id string, e []FileEdit) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if f := c.frameLocked(func(f *toolFrame) bool { return f.id == id }); f != nil {
		f.edits = e
	}
}

// hearsResults: a client hears this session's tool results, by OnToolEnd
// or by the result's write (OnRecorded). The notes for them (edits, the
// capped text) are made only then.
func (h *Harness) hearsResults() bool {
	return h.cfg.OnToolEnd != nil || h.cfg.OnRecorded != nil
}

// withToolEvents is outside every other wrapper: every dispatched call
// starts and ends, even one a gate refused without reporting it.
func withToolEvents(inner agent.ToolDispatcher, h *Harness) agent.ToolDispatcher {
	start, end := h.cfg.OnToolStart, h.cfg.OnToolEnd
	keep := h.cfg.OnRecorded != nil // the result's write takes the notes (recorded.go)
	if start == nil && end == nil && !keep {
		return inner
	}
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if byHand(ctx) { // not in the transcript (byhand.go)
			return inner(ctx, tc)
		}
		var args map[string]any
		_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
		// The client's name (dun's write as file_write or file_edit); the
		// frame keeps the dispatched one, which the reporters name.
		name, alias := tc.Function.Name, ""
		if v, ok := h.alias.LoadAndDelete(tc.ID); ok { // withNames ran it as another tool
			alias = v.(string)
		}
		if name == toolWrite {
			name = clientToolName(name, args, h.planPath())
		}
		if a, ok := h.askClient(name, tc.Function.Arguments); ok {
			name, args = "ask_user", a // the ask panel is its row (askctl.go)
		}
		if start != nil {
			start(ToolStart{CallID: tc.ID, Tool: name, Args: args, Agent: agentArgID(name, args), Alias: alias,
				TitleForUser: callShow(ctx), Again: isAgain(ctx)})
		}
		fr := h.toolCur.begin(tc.ID, tc.Function.Name)
		t0 := time.Now()
		out, err := inner(ctx, tc)
		notes := h.toolCur.end(fr)
		shown, ok, agentNum, edits := notes.reported, notes.has, notes.agent, notes.edits
		if !ok {
			shown = resultShown(out)
		}
		failed := err != nil
		if err != nil && shown == "" {
			shown = "ERROR: " + err.Error()
		}
		// A question the engine's stop suspended has not ended: the next
		// engine asks it again (replay.go).
		if (end != nil || keep) && !h.store.isSuspended(tc.ID) {
			te := ToolEnd{CallID: tc.ID, Tool: name, Result: shown,
				IsError: failed || ToolFailed(name, shown), Elapsed: time.Since(t0), Agent: agentNum,
				Edits: edits, Ran: notes.ran, RanArgs: notes.ranArgs}
			if keep {
				h.noteEnd(te)
			}
			if end != nil {
				end(te)
			}
		}
		return out, err
	}
}

// agentArgID is the sub-agent an agent call names (its id argument), or 0:
// a spawn names none, and no other tool is an agent call.
func agentArgID(tool string, args map[string]any) int {
	if tool != "agent" {
		return 0
	}
	if f, ok := args["id"].(float64); ok && f > 0 && f == float64(int(f)) {
		return int(f)
	}
	return 0
}
