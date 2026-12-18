package acp

// Calls left running (Carl 2026-12-18: an ask_user "Asking approval to
// merge proto#2283" shown running, its window saying no question was
// open). The editor is told a call starts (tool_call) and ends
// (tool_call_update completed or failed); a call whose end never comes
// stays running in it for good. That happens when the engine that ran it
// stopped (a restart, a kill, an upgrade) and the next one neither asked
// it again nor healed it yet (the heal tells its end: harness
// tellOrphanEnd), and when the bridge itself is new (a woken process, the
// gateway's restart) and the log it is loaded from holds such a call.
//
// The bridge keeps the calls it told started and not ended (session
// calls, and a snapshot's history: a tool_call with no tool_result). When
// the turn is over — a done that is not suspended, or dun's engine idle
// with no question open (settle), or a Stop with no turn to end — each
// is ended for the editor: failed, its text orphanText, its
// _meta.dun.ended "turn". The engine's conversation still holds it with
// no result: its next turn heals it, and End call ends it before then
// (harness endOrphan). A question asked again (a replay) starts the call
// again, as the engine dispatches it again.

import (
	"encoding/json"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// orphanText is an ended-for-the-editor call's text.
const orphanText = "Not running: its turn ended before the call returned (the engine stopped or restarted). The agent reads it as failed at its next turn."

// orphanMeta is its _meta: the desk says which state it is in.
var orphanMeta = sdk.Meta{"dun": json.RawMessage(`{"ended":"turn"}`)}

// callStarted notes call id told started.
func (s *session) callStarted(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.calls == nil {
		s.calls = map[string]bool{}
	}
	s.calls[id] = true
}

// callEnded notes call id told ended.
func (s *session) callEnded(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.calls, id)
}

// noteHistoryCalls takes a snapshot's history: its calls with no result
// are running as far as the editor knows.
func (s *session) noteHistoryCalls(items []proto.HistoryItem) {
	open := map[string]bool{}
	for _, it := range items {
		switch {
		case it.CallID == "":
		case it.Kind == "tool_call":
			open[it.CallID] = true
		case it.Kind == "tool_result":
			delete(open, it.CallID)
		}
	}
	for id := range open {
		s.callStarted(id)
	}
}

// endOrphans ends for the editor each call still running, unless a
// question the engine's stop suspended waits for the next engine (it asks
// it again, in the same call).
func (s *session) endOrphans() {
	s.mu.Lock()
	if s.suspended || len(s.calls) == 0 {
		s.mu.Unlock()
		return
	}
	ids := make([]string, 0, len(s.calls))
	for id := range s.calls {
		ids = append(ids, id)
	}
	s.calls = nil
	s.mu.Unlock()
	for _, id := range ids {
		s.update(orphanEnd(id))
	}
}

// orphanEnd is the tool_call_update that ends call id for the editor.
func orphanEnd(id string) sdk.SessionUpdate {
	return sdk.UpdateToolCall(sdk.ToolCallId(id),
		sdk.WithUpdateStatus(sdk.ToolCallStatusFailed),
		sdk.WithUpdateContent([]sdk.ToolCallContent{sdk.ToolContent(sdk.TextBlock(orphanText))}),
		func(tu *sdk.SessionToolCallUpdate) { tu.Meta = sdk.PatchSet(orphanMeta) })
}
