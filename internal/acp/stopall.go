package acp

// _dun/session/stop_all: Stop all (Carl 2026-12-17: "Stop should have two
// layers"; docs/dun-acp.md "Stop all"). The client's Stop is
// session/cancel with _meta["dun/stopTurn"] (turns.go): the turn ends, a
// running command is handed off as a background job, the sub-agents go
// on. Stop all ends the turn and everything downstream of it: the
// sub-agents (children first), the commands (their process groups), the
// calls still running.
//
//	→ _dun/session/stop_all {sessionId, agent?}
//	← {turn, agents: [...], jobs: [...], calls: [...], failed?: [...]}
//
// agent N is the session's sub-agent N alone (a sub-agent's row whose own
// session the client does not hold). The bridge stops the turn as Stop
// does (stopTurn: its prompts end cancelled), then sends the engine
// stop-all (cmd/dun engine.go: harness StopAll), and answers with what it
// ended. Advertised in initialize's agentCapabilities._meta["dun/stopAll"].

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

const methodStopAll = "_dun/session/stop_all"

// stopAllCaps is initialize's agentCapabilities._meta entry.
var stopAllCaps = sdk.Meta{"dun/stopAll": json.RawMessage(`{"method":"` + methodStopAll + `"}`)}

// stopAllWait bounds the wait for the engine's answer: it waits for each
// command's kill (SIGKILL after a grace), all at once.
var stopAllWait = 2 * jobKillWait

// stopAllAnswer is the engine's result (harness.StopAllResult), as the
// client reads it.
type stopAllAnswer struct {
	Turn   bool     `json:"turn"`
	Agents []string `json:"agents"`
	Jobs   []string `json:"jobs"`
	Calls  []string `json:"calls"`
	Failed []string `json:"failed,omitempty"`
}

// stopAll answers _dun/session/stop_all.
func (a *Agent) stopAll(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		SessionId sdk.SessionId `json:"sessionId"`
		Agent     int           `json:"agent"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionId == "" || p.Agent < 0 {
		return nil, sdk.NewInvalidParams(map[string]any{"error": "sessionId is required"})
	}
	s, err := a.session(p.SessionId)
	if err != nil {
		return nil, err
	}
	action := ""
	if p.Agent > 0 {
		action = "agent " + strconv.Itoa(p.Agent)
	}
	ans := make(chan proto.ControlEvent, 1)
	s.mu.Lock()
	if s.stopAlls == nil {
		s.stopAlls = map[string]chan proto.ControlEvent{}
	}
	if s.stopAlls[action] != nil {
		s.mu.Unlock()
		return nil, sdk.NewInvalidParams(map[string]any{"error": "it is being stopped already"})
	}
	s.stopAlls[action] = ans
	own := p.Agent == 0 && slices.ContainsFunc(s.prompts, func(p *prompt) bool { return p.inTurn || p.echoed })
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.stopAlls, action)
		s.mu.Unlock()
	}()
	if p.Agent == 0 {
		s.stopTurn() // as Stop: its prompts end cancelled
	}
	if err := s.send("", &proto.ControlCmd{ID: "stop-all", Action: action}); err != nil {
		return nil, err
	}
	t := time.NewTimer(stopAllWait)
	defer t.Stop()
	select {
	case ev := <-ans:
		var out stopAllAnswer
		if err := json.Unmarshal([]byte(ev.Message), &out); err != nil {
			return nil, errors.New("dun's answer to stop all: " + ev.Message)
		}
		out.Turn = out.Turn || own
		for _, l := range []*[]string{&out.Agents, &out.Jobs, &out.Calls} {
			if *l == nil {
				*l = []string{}
			}
		}
		return out, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
		return nil, errors.New("dun did not answer stop all")
	}
}

// stopAllReply takes the engine's stop-all answer (Action: the one asked).
func (s *session) stopAllReply(ev *proto.ControlEvent) {
	s.mu.Lock()
	ans := s.stopAlls[ev.Action]
	s.mu.Unlock()
	if ans != nil {
		select {
		case ans <- *ev:
		default:
		}
	}
}
