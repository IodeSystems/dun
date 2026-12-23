package acp

// _dun/session/delete: deleting a session nothing was asked in (Carl
// 2026-12-11, "When we close AN EMPTY session, it should go away";
// docs/dun-acp.md "Closing an empty session"). The desk's gateway asks it
// when the last view of an empty session closes. dund decides
// (proto.DeleteEmpty), under the lock every message to the engine takes,
// so a prompt from another client either lands first and the session is
// kept, or is refused; the bridge only refuses early when a prompt of its
// own is in flight.
//
//	→ _dun/session/delete {sessionId, ifEmpty: true}
//	← {deleted: true, removed: ["<id>.jsonl", ...]}   or an error: why it is kept

import (
	"context"
	"encoding/json"
	"fmt"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

const methodDeleteEmpty = "_dun/session/delete"

// agentMeta is initialize's agentCapabilities._meta: steering (steer.go),
// a sub-agent's view (childview.go), End call (toolend.go), a job's
// output and Kill (jobctl.go), Stop all (stopall.go), the name
// (name.go), the queue's
// notes (turns.go), and
// _dun/session/delete for an empty session.
func agentMeta() sdk.Meta {
	m := sdk.Meta{}
	for k, v := range steeringCaps {
		m[k] = v
	}
	for k, v := range childViewCaps { // childview.go
		m[k] = v
	}
	for k, v := range toolEndCaps { // toolend.go
		m[k] = v
	}
	for k, v := range askAgainCaps { // askagain.go
		m[k] = v
	}
	for k, v := range jobCaps { // jobctl.go
		m[k] = v
	}
	for k, v := range stopAllCaps { // stopall.go
		m[k] = v
	}
	for k, v := range discussCaps { // discuss.go
		m[k] = v
	}
	for k, v := range nameCaps { // name.go
		m[k] = v
	}
	m["dun/deleteEmpty"] = json.RawMessage(`{"method":"` + methodDeleteEmpty + `"}`)
	m["dun/queue"] = json.RawMessage(`{"notifications":true}`)
	m[stopTurnKey] = json.RawMessage(`true`) // session/cancel's _meta (turns.go stopTurn)
	return m
}

// deleteEmpty answers _dun/session/delete.
func (a *Agent) deleteEmpty(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		SessionId sdk.SessionId `json:"sessionId"`
		IfEmpty   bool          `json:"ifEmpty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionId == "" {
		return nil, sdk.NewInvalidParams(map[string]any{"error": "sessionId is required"})
	}
	if !p.IfEmpty {
		return nil, sdk.NewInvalidParams(map[string]any{"error": "only an empty session is deleted: ifEmpty must be true"})
	}
	s, err := a.session(p.SessionId)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	busy := len(s.prompts) > 0
	s.mu.Unlock()
	if busy {
		return nil, kept("a prompt is running")
	}
	// A link of its own: the session's is being read.
	c, err := a.dial()
	if err != nil {
		return nil, fmt.Errorf("dund: %w", err)
	}
	l := newLink(c)
	defer l.close()
	if _, err := l.hello(a.version); err != nil {
		return nil, fmt.Errorf("dund: %w", err)
	}
	ev, err := l.call(s.id, &proto.DeleteEmpty{})
	if err != nil {
		return nil, kept(err.Error())
	}
	var removed []string
	if d, ok := ev.Payload.(*proto.DeletedEmpty); ok {
		removed = d.Removed
	}
	a.log.Info("acp: deleted empty session", "session", s.id, "cwd", s.cwd, "removed", removed)
	// dund has forgotten it: end the bridge's part as session/close does.
	_, _ = a.CloseSession(ctx, sdk.CloseSessionRequest{SessionId: p.SessionId})
	if removed == nil {
		removed = []string{}
	}
	return map[string]any{"deleted": true, "removed": removed}, nil
}

// kept is _dun/session/delete's refusal: the session stays, and why.
func kept(why string) error {
	return sdk.NewRequestError(codeKept, "the session is kept: "+why, map[string]any{"error": why})
}

// codeKept is the refusal's JSON-RPC code (an application error).
const codeKept = -32011
