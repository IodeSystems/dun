package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

// A tool call the person makes by hand (/mcpx, docs/mcpx.md): dun's own
// tools through the model's dispatch chain, so the result is the text the
// model would read (caps, the plan check's note, a file-access question
// included), and an MCP server's tools through the session's mcpx server,
// as `dun mcp call` from the session's bash reaches them.
//
// The call is not the model's: it is not in the conversation, not sent to
// the model, and no tool event shows it in the transcript (the caller
// shows the result). The wrappers that keep the model's state leave it
// out (byHand): the lifted queue (a notice waiting for the model stays
// for the model), the loop guard, the effort step-up's and skill
// extraction's counts, the ledger and the touched-file set.

type byHandKey struct{}

// byHand reports whether ctx is a call the person made by hand.
func byHand(ctx context.Context) bool { return ctx.Value(byHandKey{}) != nil }

var byHandSeq atomic.Int64

// HandTools are dun's own tools (bash, read, write, signal_state), as the
// model is offered them.
func (h *Harness) HandTools() []llm.ToolDef {
	h.builtinMu.Lock()
	defer h.builtinMu.Unlock()
	return slices.Clone(h.builtinDefs)
}

// CallByHand runs dun's tool with args (a JSON object) as the model's call
// would run. failed is the transcript's error mark for that result.
func (h *Harness) CallByHand(ctx context.Context, tool string, args json.RawMessage) (out llm.ToolResult, failed bool, err error) {
	d := h.handDispatch.Load()
	if d == nil {
		return out, false, errors.New("no tools yet: the session is starting")
	}
	if !slices.ContainsFunc(h.HandTools(), func(t llm.ToolDef) bool { return t.Function.Name == tool }) {
		return out, false, fmt.Errorf("dun has no tool %q", tool)
	}
	tc := llm.ToolCall{ID: fmt.Sprintf("byhand-%d", byHandSeq.Add(1)), Type: "function"}
	tc.Function.Name, tc.Function.Arguments = tool, string(args)
	out, err = (*d)(context.WithValue(ctx, byHandKey{}, true), tc)
	return out, err != nil || ToolFailed(dunToolName(tool), out.Text), err
}

// dunToolName is dun's name as dun runs the tool (bash as exec).
func dunToolName(tool string) string {
	if n, ok := toolNames[tool]; ok {
		return n
	}
	return tool
}

// MCPX runs one mcpx method (protocol.Method*) on the session's mcpx
// server: params marshaled, the result decoded into out. An error's text
// has every server's secrets taken out, as the session socket's does.
func (h *Harness) MCPX(ctx context.Context, method string, params, out any) error {
	m, ok := h.mcpxServe().Methods()[method]
	if !ok {
		return fmt.Errorf("no mcpx method %q", method)
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	res, err := m.Fn(ctx, raw)
	if err != nil {
		var pe *protocol.Error
		if errors.As(err, &pe) {
			return &protocol.Error{Code: pe.Code, Message: mcpxRedactAll(h, pe.Message), Data: pe.Data}
		}
		return errors.New(mcpxRedactAll(h, err.Error()))
	}
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}
