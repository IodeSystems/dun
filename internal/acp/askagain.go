package acp

// _dun/ask/again: Ask again (Carl 2026-12-18). The desk shows a call that
// asks the person (ask_user) running with no question it can answer: its
// form was lost on the way (a desk that dropped it, a question parked as
// text, a gateway that restarted while the engine kept waiting). When dun's
// engine still waits on that call's question, the bridge raises it again,
// as a new form (or permission request) with the same ask id: the answer
// is the one the engine waits for. A form still out for it is withdrawn
// first, so one is open, not two.
//
//	→ _dun/ask/again {sessionId, toolCallId}
//	← {asked: true}   or an error: no question of that call is open
//
// Advertised in initialize's agentCapabilities._meta["dun/askAgain"].

import (
	"encoding/json"

	sdk "github.com/coder/acp-go-sdk"
)

const methodAskAgain = "_dun/ask/again"

// askAgainCaps is initialize's agentCapabilities._meta entry.
var askAgainCaps = sdk.Meta{"dun/askAgain": json.RawMessage(`{"method":"` + methodAskAgain + `"}`)}

// noAskOpen is Ask again's refusal: the engine waits on no question of
// that call (it ended, or the engine is not asking it now).
const noAskOpen = "dun is not asking this call's question now: End call ends it"

// askAgain answers _dun/ask/again.
func (a *Agent) askAgain(params json.RawMessage) (any, error) {
	var p struct {
		SessionId  sdk.SessionId `json:"sessionId"`
		ToolCallId string        `json:"toolCallId"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionId == "" || p.ToolCallId == "" {
		return nil, sdk.NewInvalidParams(map[string]any{"error": "sessionId and toolCallId are required"})
	}
	s, err := a.session(p.SessionId)
	if err != nil {
		return nil, err
	}
	if !s.askAgain(p.ToolCallId) {
		return nil, sdk.NewInvalidParams(map[string]any{"error": noAskOpen})
	}
	return map[string]bool{"asked": true}, nil
}

// askAgain raises again the question call's engine waits on; false when
// none is open for it.
func (s *session) askAgain(call string) bool {
	s.mu.Lock()
	a := s.open
	if a == nil || a.CallID != call || s.suspended {
		s.mu.Unlock()
		return false
	}
	stop := s.permStop
	s.perm, s.permOf, s.permStop = "", nil, nil
	s.ask, s.lastAsk = nil, ""
	s.mu.Unlock()
	if stop != nil {
		stop() // the form still out, withdrawn
	}
	again := *a // another ask: the old form's end does not clear this one's
	s.onAsk(&again)
	return true
}
