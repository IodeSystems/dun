package acp

// _dun/tool/end: End call (Carl 2026-12-17; docs/acp.md "Ending one tool
// call"). The client ends one running tool call, not the turn: dun
// finishes that call alone with an error result the model reads ("The
// user ended this call: <reason>"), sends its tool_call_update (status
// failed, that text), and the turn goes on.
//
//	→ _dun/tool/end {sessionId, toolCallId, reason?}
//	← {ended: true}   or an error: the call is not running (ended already)
//
// Advertised in initialize's agentCapabilities._meta["dun/toolEnd"]; a
// client shows End call only when it is.

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

const methodToolEnd = "_dun/tool/end"

// toolEndCaps is initialize's agentCapabilities._meta entry.
var toolEndCaps = sdk.Meta{"dun/toolEnd": json.RawMessage(`{"method":"` + methodToolEnd + `"}`)}

// toolEndWait bounds the wait for the engine's answer.
var toolEndWait = 15 * time.Second

// toolEndCmd is the engine's tool-end control action (cmd/dun engine.go).
type toolEndCmd struct {
	Call   string `json:"call"`
	Reason string `json:"reason,omitempty"`
}

// toolEnd answers _dun/tool/end.
func (a *Agent) toolEnd(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		SessionId  sdk.SessionId `json:"sessionId"`
		ToolCallId string        `json:"toolCallId"`
		Reason     string        `json:"reason"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionId == "" || p.ToolCallId == "" {
		return nil, sdk.NewInvalidParams(map[string]any{"error": "sessionId and toolCallId are required"})
	}
	s, err := a.session(p.SessionId)
	if err != nil {
		return nil, err
	}
	ans := make(chan proto.ControlEvent, 1)
	s.mu.Lock()
	if s.toolEnds == nil {
		s.toolEnds = map[string]chan proto.ControlEvent{}
	}
	if s.toolEnds[p.ToolCallId] != nil {
		s.mu.Unlock()
		return nil, sdk.NewInvalidParams(map[string]any{"error": "that call is being ended already"})
	}
	s.toolEnds[p.ToolCallId] = ans
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.toolEnds, p.ToolCallId)
		s.mu.Unlock()
	}()
	b, _ := json.Marshal(toolEndCmd{Call: p.ToolCallId, Reason: p.Reason})
	if err := s.send("", &proto.ControlCmd{ID: "tool-end", Action: string(b)}); err != nil {
		return nil, err
	}
	t := time.NewTimer(toolEndWait)
	defer t.Stop()
	select {
	case ev := <-ans:
		if ev.Message != toolEnded {
			return nil, sdk.NewInvalidParams(map[string]any{"error": ev.Message})
		}
		return map[string]bool{"ended": true}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
		return nil, errors.New("dun did not answer the end of the call")
	}
}

// toolEnded is the engine's tool-end answer for a call it ended; any
// other message is why it did not.
const toolEnded = "ended"

// toolEndReply takes the engine's tool-end answer (Action: the call id).
func (s *session) toolEndReply(ev *proto.ControlEvent) {
	s.mu.Lock()
	ans := s.toolEnds[ev.Action]
	s.mu.Unlock()
	if ans != nil {
		select {
		case ans <- *ev:
		default:
		}
	}
}
