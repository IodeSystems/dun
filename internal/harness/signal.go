package harness

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/proto"
)

// signal.go — the built-in interactivity tool (proto.ToolSignalState): the
// model declares the state its turn ends in, done or waiting_on_other,
// instead of dun inferring idleness from a bare finish_reason stop. The
// harness records what the session signaled (signalState, reset each turn
// by turnBegin); the call's event carries the state too, and the turn's
// idle decision keys on it (proto/turnstate.go: a turn that ends with
// waiting_on_other signaled does not go idle).

// signalState is the state the session signaled this turn; "" until the
// model calls the tool.
type signalState struct {
	mu    sync.Mutex
	state string
}

func (s *signalState) set(state string) {
	s.mu.Lock()
	s.state = state
	s.mu.Unlock()
}

func (s *signalState) get() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// reset clears the signal: a new turn begins with nothing signaled.
func (s *signalState) reset() { s.set("") }

// Signaled is the state the session signaled this turn through the
// interactivity tool: proto.SignalDone or proto.SignalWaitingOther; the
// empty string when the model has not called the tool this turn. It has no
// reader in dun yet on purpose: the meta hint an unsigned stop draws (the
// nudge registry's cue for a turn that ended without the model calling the
// tool) keys on it — a hint is owed exactly when Signaled() is empty at the
// turn's end. The idle decision does not read it; that keys on the
// TurnState.Signaled the emitted event carries (proto/turnstate.go).
func (h *Harness) Signaled() string { return h.signal.get() }

// signalArgs is the tool's arguments: the state, and what it waits on.
type signalArgs struct {
	State string `json:"state"`
	Note  string `json:"note"`
}

// signalDef is the interactivity tool's definition.
func signalDef() llm.ToolDef {
	var td llm.ToolDef
	td.Type = "function"
	td.Function.Name = proto.ToolSignalState
	td.Function.Description = "Signal the state your turn ends in. Call it before you stop: " +
		proto.SignalDone + " — the work is finished and nothing is pending; " +
		proto.SignalWaitingOther + " — you wait on something else (a person, a job, another session); " +
		"name it in note. Without the call the turn's end is read as a bare stop."
	td.Function.Parameters = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"state": map[string]any{"type": "string", "enum": []string{proto.SignalDone, proto.SignalWaitingOther}, "description": "The state the turn ends in."},
			"note":  map[string]any{"type": "string", "description": "What you wait on (with " + proto.SignalWaitingOther + ")."},
		},
		"required": []string{"state"},
	}
	return td
}

// withSignal runs the interactivity tool: it records the state the model
// signaled on the session and answers with what was recorded. Any other
// call passes through untouched.
func withSignal(inner agent.ToolDispatcher, h *Harness) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if tc.Function.Name != proto.ToolSignalState {
			return inner(ctx, tc)
		}
		var a signalArgs
		if err := json.Unmarshal([]byte(tc.Function.Arguments), &a); err != nil {
			return llm.TextResult("ERROR: " + proto.ToolSignalState + ": arguments are not JSON: " + err.Error()), nil
		}
		switch a.State {
		case proto.SignalDone, proto.SignalWaitingOther:
		default:
			return llm.TextResult("ERROR: " + proto.ToolSignalState + ": state must be " +
				proto.SignalDone + " or " + proto.SignalWaitingOther), nil
		}
		h.signal.set(a.State)
		msg := "Recorded: the session signals " + a.State
		if a.Note != "" {
			msg += " — " + a.Note
		}
		return llm.TextResult(msg + "."), nil
	}
}
