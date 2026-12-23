package acp

// _dun/session/name: the session's name for the task at hand (docs/decisions.md
// "Sessions name themselves"). The gateway asks once a new session's first
// turn ended; the engine answers with one side call (cmd/dun engine.go
// nameCmd, harness name.go), not a turn: the session's turn state and its
// queue are untouched, and the person's next message neither waits behind
// it nor is steered into it. The gateway gives the title to the session as
// dun_rename does.
//
//	→ _dun/session/name {sessionId}
//	← {title}   or an error: the engine's words
//
// Advertised in initialize's agentCapabilities._meta["dun/name"].

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

const methodName = "_dun/session/name"

// nameCaps is initialize's agentCapabilities._meta entry.
var nameCaps = sdk.Meta{"dun/name": json.RawMessage(`{"method":"` + methodName + `"}`)}

// nameWait bounds the wait for the engine's answer: one model call.
var nameWait = time.Minute

// name answers _dun/session/name.
func (a *Agent) name(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		SessionId sdk.SessionId `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionId == "" {
		return nil, sdk.NewInvalidParams(map[string]any{"error": "sessionId is required"})
	}
	s, err := a.session(p.SessionId)
	if err != nil {
		return nil, err
	}
	ans := make(chan proto.ControlEvent, 1)
	s.mu.Lock()
	if s.naming != nil {
		s.mu.Unlock()
		return nil, sdk.NewInvalidParams(map[string]any{"error": "it is being named already"})
	}
	s.naming = ans
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.naming = nil
		s.mu.Unlock()
	}()
	if err := s.send("", &proto.ControlCmd{ID: "name"}); err != nil {
		return nil, err
	}
	t := time.NewTimer(nameWait)
	defer t.Stop()
	select {
	case ev := <-ans:
		var out struct {
			Title string `json:"title"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(ev.Message), &out); err != nil {
			return nil, errors.New("dun's answer to name: " + ev.Message)
		}
		if out.Error != "" || out.Title == "" {
			return nil, errors.New("dun named nothing: " + out.Error)
		}
		return map[string]string{"title": out.Title}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
		return nil, errors.New("dun did not answer name")
	}
}

// nameReply takes the engine's name answer.
func (s *session) nameReply(ev *proto.ControlEvent) {
	s.mu.Lock()
	ans := s.naming
	s.mu.Unlock()
	if ans != nil {
		select {
		case ans <- *ev:
		default:
		}
	}
}
