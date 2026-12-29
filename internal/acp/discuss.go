package acp

// _dun/discuss: Discuss one item (Carl 2026-12-18; docs/asks.md "One
// discussion per item"). A proposal or a kept ask of the session's own
// plan is discussed by a sub-agent of the session, one per item, keyed by
// its step (harness discuss.go). The desk asks for it when the person
// opens the item (start false: the one there is, or none) and when they
// press Discuss or write to it (start true: the one there is, else a new
// one). It opens the sub-agent's own session, "<session>.<agent>".
//
//	→ _dun/discuss {sessionId, step, ask?, start?, say?}   say: the person's first message
//	→ _dun/discuss {sessionId, step: "item:<path or url>", item?, start?}   a file or link a message named (harness discussitem.go)
//	→ _dun/discuss {sessionId, yours, start?, say?}   one of the person's asks (harness discussyours.go)
//	→ _dun/discuss {sessionId, review, item?, start?}   a session review (harness discussreview.go), from the gateway
//	→ _dun/discuss {sessionId, review, end: true}       the person decided it: its discussion is dismissed
//	← {agent?, started?, said?}   or an error: the engine's words
//
// say (2026-12-28): a discussion this call starts runs it as its first
// message, no kickoff turn, and said is true; the client sends it nowhere
// else. No said (an existing discussion, an engine older than say): the
// client sends it to the child's session itself.
//
// Advertised in initialize's agentCapabilities._meta["dun/discuss"].

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

const methodDiscuss = "_dun/discuss"

// discussCaps is initialize's agentCapabilities._meta entry.
var discussCaps = sdk.Meta{"dun/discuss": json.RawMessage(`{"method":"` + methodDiscuss + `"}`)}

// discussWait bounds the wait for the engine's answer (a spawn's start).
var discussWait = time.Minute

// discuss answers _dun/discuss.
func (a *Agent) discuss(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		SessionId sdk.SessionId `json:"sessionId"`
		Step      string        `json:"step"`
		Yours     string        `json:"yours"`
		Review    string        `json:"review"`
		Item      string        `json:"item"`
		End       bool          `json:"end"`
		Ask       string        `json:"ask"`
		Start     bool          `json:"start"`
		Say       string        `json:"say"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionId == "" || strings.TrimSpace(p.Step) == "" && strings.TrimSpace(p.Yours) == "" && strings.TrimSpace(p.Review) == "" {
		return nil, sdk.NewInvalidParams(map[string]any{"error": "sessionId and a step (or yours: one of the person's asks; review: a session review) are required"})
	}
	s, err := a.session(p.SessionId)
	if err != nil {
		return nil, err
	}
	q := map[string]any{"step": strings.TrimSpace(p.Step), "ask": p.Ask, "start": p.Start}
	say := strings.TrimSpace(p.Say)
	if say != "" {
		q["say"] = say
	}
	if strings.HasPrefix(strings.TrimSpace(p.Step), "item:") { // a file or link: its account (harness discussitem.go)
		q["item"] = p.Item
	}
	if y := strings.TrimSpace(p.Yours); y != "" {
		q = map[string]any{"yours": y, "start": p.Start}
		if say != "" {
			q["say"] = say
		}
	}
	if r := strings.TrimSpace(p.Review); r != "" {
		q = map[string]any{"review": r, "item": p.Item, "start": p.Start, "end": p.End}
	}
	b, _ := json.Marshal(q)
	action := string(b)
	ans := make(chan proto.ControlEvent, 1)
	s.mu.Lock()
	if s.discusses == nil {
		s.discusses = map[string]chan proto.ControlEvent{}
	}
	if s.discusses[action] != nil {
		s.mu.Unlock()
		return nil, sdk.NewInvalidParams(map[string]any{"error": "it is being asked already"})
	}
	s.discusses[action] = ans
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.discusses, action)
		s.mu.Unlock()
	}()
	if err := s.send("", &proto.ControlCmd{ID: "discuss", Action: action}); err != nil {
		return nil, err
	}
	t := time.NewTimer(discussWait)
	defer t.Stop()
	select {
	case ev := <-ans:
		var out struct {
			Agent   int    `json:"agent,omitempty"`   // an engine before 6e: its sub-agent n, session <id>.<n>
			Session string `json:"session,omitempty"` // 6e: the discussion's own session
			Started bool   `json:"started,omitempty"`
			Said    bool   `json:"said,omitempty"`
			Error   string `json:"error,omitempty"`
		}
		if err := json.Unmarshal([]byte(ev.Message), &out); err != nil {
			return nil, errors.New("dun's answer to discuss: " + ev.Message)
		}
		if out.Error != "" {
			return nil, errors.New(out.Error)
		}
		ans := map[string]any{"agent": out.Agent, "started": out.Started}
		if out.Session != "" {
			ans["session"] = out.Session
		}
		if out.Said {
			ans["said"] = true
		}
		return ans, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
		return nil, errors.New("dun did not answer discuss")
	}
}

// discussReply takes the engine's discuss answer (Action: the one asked).
func (s *session) discussReply(ev *proto.ControlEvent) {
	s.mu.Lock()
	ans := s.discusses[ev.Action]
	s.mu.Unlock()
	if ans != nil {
		select {
		case ans <- *ev:
		default:
		}
	}
}
