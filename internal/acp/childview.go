package acp

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// One sub-agent's conversation (docs/acp.md "A sub-agent's view"): the
// engine's `agent {id, action}` command, which the TUI's agent scope uses,
// offered to a client that knows it (the desk) as extension requests:
//
//	→ _dun/agent/view  {sessionId, agent}        the child's history, then its new entries
//	→ _dun/agent/leave {sessionId, agent}        ends one view
//	→ _dun/agent/tell  {sessionId, agent, text}  a message to the child (its next input)
//	← _dun/agent {sessionId, agent, history?, prompt?, title?, updates?, told?}
//
// A view's history comes as `history: true` with the child's brief
// (`prompt`), the title_for_user line of the call that spawned it when the
// bridge saw one (`title`; noteSpawn), and its conversation as the session/update `update`s
// session/load would stream (replayItems); each later entry as `updates`
// alone; a tell's answer as `told` (the engine's words: told, queued, or
// why not). The bridge counts its views of each child, as dund counts a
// connection's: the events go to the client while one is open, and a new
// link to dund (a restart) or a new engine opens them again there.
const (
	methodAgentView  = "_dun/agent/view"
	methodAgentLeave = "_dun/agent/leave"
	methodAgentTell  = "_dun/agent/tell"
	noteAgent        = "_dun/agent"
)

// childViewCaps is initialize's agentCapabilities._meta: dun answers the
// three requests and says _dun/agent.
var childViewCaps = sdk.Meta{"dun/agentView": json.RawMessage(`{"tell":true}`)}

func isAgentMethod(m string) bool {
	return m == methodAgentView || m == methodAgentLeave || m == methodAgentTell
}

// agentRequest answers the three requests.
func (a *Agent) agentRequest(ctx context.Context, method string, params json.RawMessage) (any, error) {
	var p struct {
		SessionId sdk.SessionId `json:"sessionId"`
		Agent     int           `json:"agent"`
		Text      string        `json:"text"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionId == "" || p.Agent < 1 {
		return nil, sdk.NewInvalidParams(map[string]any{"error": "sessionId and agent (a sub-agent's number) are required"})
	}
	s, err := a.session(p.SessionId)
	if err != nil {
		return nil, err
	}
	id := strconv.Itoa(p.Agent)
	switch method {
	case methodAgentView:
		s.mu.Lock()
		if s.views == nil {
			s.views = map[int]int{}
		}
		s.views[p.Agent]++
		s.mu.Unlock()
		err = s.send("", &proto.AgentCmd{ID: id, Action: "view"})
	case methodAgentLeave:
		s.mu.Lock()
		open := s.views[p.Agent] > 0
		if s.views[p.Agent] > 1 {
			s.views[p.Agent]--
		} else {
			delete(s.views, p.Agent)
		}
		s.mu.Unlock()
		if open {
			err = s.send("", &proto.AgentCmd{ID: id, Action: "leave"})
		}
	case methodAgentTell:
		if strings.TrimSpace(p.Text) == "" {
			return nil, sdk.NewInvalidParams(map[string]any{"error": "the message has no text"})
		}
		err = s.send("", &proto.AgentCmd{ID: id, Action: "tell", Content: p.Text})
	}
	if err != nil {
		return nil, err
	}
	return map[string]string{"status": "sent"}, nil
}

// viewed reports whether the client has a view of child n open.
func (s *session) viewed(n int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.views[n] > 0
}

// reopenViews asks for each open view again: a new link (dund let the old
// one's go) or a new engine (it watches nothing) sends nothing until asked.
func (s *session) reopenViews() {
	s.mu.Lock()
	var ids []int
	for n := range s.views {
		ids = append(ids, n)
	}
	s.mu.Unlock()
	for _, n := range ids {
		_ = s.send("", &proto.AgentCmd{ID: strconv.Itoa(n), Action: "view"})
	}
}

// onAgentHistory, onAgentEntry and onAgentTold pass a viewed child's
// events on as _dun/agent.
func (s *session) onAgentHistory(p *proto.AgentHistory) {
	if s.viewed(p.Agent) {
		n := map[string]any{"agent": p.Agent, "history": true, "prompt": p.Prompt, "updates": childUpdates(p.Items, s.cwd)}
		if t := s.titleOf(p.Agent); t != "" {
			n["title"] = t
		}
		s.agentNote(n)
	}
}

func (s *session) onAgentEntry(p *proto.AgentEntry) {
	if u := childUpdates(p.Items, s.cwd); s.viewed(p.Agent) && len(u) > 0 {
		s.agentNote(map[string]any{"agent": p.Agent, "updates": u})
	}
}

func (s *session) onAgentTold(p *proto.AgentTold) {
	if s.viewed(p.Agent) {
		s.agentNote(map[string]any{"agent": p.Agent, "told": p.Message})
	}
}

// childUpdates is a child's items as session/update updates; never nil, so
// an empty history is an empty list.
func childUpdates(items []proto.HistoryItem, cwd string) []sdk.SessionUpdate {
	u := replayItems(items, cwd)
	if u == nil {
		u = []sdk.SessionUpdate{}
	}
	return u
}

func (s *session) agentNote(n map[string]any) {
	n["sessionId"] = s.id
	if err := s.peer.NotifyExtension(s.ctx, noteAgent, n); err != nil {
		s.log.Debug("acp: "+noteAgent, "session", s.id, "err", err)
	}
}

// noteSpawn keeps a spawning agent call's title_for_user (a follow-up
// names its child, a spawn does not), noteSpawned gives it to the child its
// result names: the line a view is titled by.
func (s *session) noteSpawn(tool, call string, agent int, title string) {
	if tool != "agent" || call == "" || agent != 0 || strings.TrimSpace(title) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.spawns == nil {
		s.spawns = map[string]string{}
	}
	s.spawns[call] = strings.TrimSpace(title)
}

func (s *session) noteSpawned(call string, agent int) {
	if call == "" || agent == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.spawns[call]
	if !ok {
		return
	}
	delete(s.spawns, call)
	if s.childTitle == nil {
		s.childTitle = map[int]string{}
	}
	s.childTitle[agent] = t
}

// noteSpawns is the same over a snapshot's history.
func (s *session) noteSpawns(items []proto.HistoryItem) {
	for _, it := range items {
		switch it.Kind {
		case "tool_call":
			s.noteSpawn(it.Tool, it.CallID, it.Agent, it.TitleForUser)
		case "tool_result":
			s.noteSpawned(it.CallID, it.Agent)
		}
	}
}

func (s *session) titleOf(n int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.childTitle[n]
}
