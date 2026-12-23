package acp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// Steering (docs/acp.md, "Steering"): JetBrains Air sends a message typed
// while a turn runs as `_session/steering`, an extension request, not as a
// second session/prompt. dun takes it as it takes a prompt that comes
// mid-turn (turns.go): a user message dun queues and delivers into the
// turn's next tool result. Nothing waits on it: the prompt that started
// the turn is answered at the turn's end, as before.
//
// The params' shape is not published. An Air debug bundle (2026-11-24,
// keys pseudonymised) shows {sessionId, <a string>, <an array of objects of
// two strings>}: read here as an id and the message's content blocks
// ({type, text}). So the text is taken from the first array that reads as
// content blocks; else from a string at a key such as text or message;
// else from the one string there is. The response in the bundle is an
// object with one string member; its key is unknown, so the bridge answers
// {"status": "queued"}.

const (
	methodSteering = "_session/steering"
	// methodUnsteer takes back the session's queued messages the model has
	// not read (dun's control "unqueue": every one of the session's, any
	// client's), without stopping the turn. Each steering message taken
	// back is said with _dun/steering, state withdrawn.
	methodUnsteer = "_session/unsteer"
	// noteSteering tells the client what became of a steering message
	// (docs/acp.md, "Steering"): {sessionId, id?, text, state, callId?,
	// stopReason?}. An extension notification, not a user_message_chunk: a
	// client that shows its own steering message (Air) would show it twice.
	noteSteering = "_dun/steering"
	// steerIDKey is where in the request's _meta a client puts its own id
	// for the message, which the notifications carry back.
	steerIDKey = "dun/steeringId"
)

// A steering message's states, in noteSteering.
const (
	// delivered: the model has it, in the tool result of callId, or with
	// no callId as the input of the turn that starts next.
	steerDelivered = "delivered"
	// withdrawn: taken back before the model read it (session/cancel,
	// _session/unsteer, or another client's unqueue).
	steerWithdrawn = "withdrawn"
	// done: the turn that took it ended (stopReason).
	steerDone = "done"
)

// steeringCaps is initialize's agentCapabilities._meta: dun takes
// _session/steering and _session/unsteer and says _dun/steering.
var steeringCaps = sdk.Meta{"dun/steering": json.RawMessage(`{"notifications":true,"unsteer":true}`)}

// textKeys are the keys a steering message's text may be under.
var textKeys = []string{"text", "message", "content", "prompt", "steering", "input"}

var _ sdk.ExtensionMethodHandler = (*Agent)(nil)

// HandleExtensionMethod answers the extension requests dun knows:
// _session/steering and _session/unsteer, _dun/session/delete
// (deleteempty.go), a sub-agent's view (childview.go), _dun/tool/end
// (toolend.go), _dun/job/kill and _dun/job/output (jobctl.go),
// _dun/session/stop_all (stopall.go), _dun/discuss (discuss.go) and
// _dun/session/name (name.go).
func (a *Agent) HandleExtensionMethod(ctx context.Context, method string, params json.RawMessage) (any, error) {
	if method == methodDeleteEmpty {
		return a.deleteEmpty(ctx, params)
	}
	if isAgentMethod(method) {
		return a.agentRequest(ctx, method, params)
	}
	if method == methodToolEnd {
		return a.toolEnd(ctx, params) // toolend.go
	}
	if method == methodAskAgain {
		return a.askAgain(params) // askagain.go
	}
	if method == methodStopAll {
		return a.stopAll(ctx, params) // stopall.go
	}
	if method == methodDiscuss {
		return a.discuss(ctx, params) // discuss.go
	}
	if method == methodName {
		return a.name(ctx, params) // name.go
	}
	if method == methodJobKill {
		return a.jobKill(ctx, params) // jobctl.go
	}
	if method == methodJobOutput {
		return a.jobOutput(ctx, params) // jobctl.go
	}
	if method != methodSteering && method != methodUnsteer {
		return nil, sdk.NewMethodNotFound(method)
	}
	var p struct {
		SessionId sdk.SessionId  `json:"sessionId"`
		Meta      map[string]any `json:"_meta"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionId == "" {
		return nil, sdk.NewInvalidParams(map[string]any{"error": "sessionId is required"})
	}
	s, err := a.session(p.SessionId)
	if err != nil {
		return nil, err
	}
	if method == methodUnsteer {
		if err := s.send("", &proto.ControlCmd{ID: "unqueue"}); err != nil {
			return nil, err
		}
		return map[string]string{"status": "sent"}, nil
	}
	text := steeringText(params)
	if text == "" {
		return nil, sdk.NewInvalidParams(map[string]any{"error": "the steering message has no text"})
	}
	id, _ := p.Meta[steerIDKey].(string)
	pr, err := s.submitWith(text, func(pr *prompt) { pr.steer, pr.steerID = true, id })
	if err != nil {
		return nil, err
	}
	if pr.steer { // a user message, not the bridge's own answer
		if pr.answers != "" {
			// The answer to the open question: the model has it now.
			s.steering(&prompt{text: text, steerID: pr.steerID}, steerDelivered, pr.answers, "")
		}
		go s.steeringDone(pr)
	}
	return map[string]string{"status": "queued"}, nil
}

// steeringDone says the end of the turn that took a steering message.
func (s *session) steeringDone(p *prompt) {
	select {
	case o := <-p.done:
		if o.stop != sdk.StopReasonCancelled || p.inTurn {
			s.steering(p, steerDone, "", string(o.stop))
		}
	case <-s.ctx.Done():
	}
}

// steering sends noteSteering for p.
func (s *session) steering(p *prompt, state, callID, stop string) {
	n := map[string]any{"sessionId": s.id, "text": p.text, "state": state}
	if p.steerID != "" {
		n["id"] = p.steerID
	}
	if callID != "" {
		n["callId"] = callID
	}
	if stop != "" {
		n["stopReason"] = stop
	}
	if err := s.peer.NotifyExtension(s.ctx, noteSteering, n); err != nil {
		s.log.Debug("acp: "+noteSteering, "session", s.id, "err", err)
	}
}

// steeringText finds the message's text in the params (see above); "" when
// there is none.
func steeringText(params json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(params, &m) != nil {
		return ""
	}
	delete(m, "sessionId")
	if t := blocksIn(m); t != "" {
		return t
	}
	if t := keyedIn(m); t != "" {
		return t
	}
	var all []string
	strs(m, &all)
	if len(all) == 1 {
		return strings.TrimSpace(all[0])
	}
	return ""
}

func sortedKeys(m map[string]any) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return ks
}

// blocksIn is the text of the first array, at any depth, that reads as
// content blocks.
func blocksIn(v any) string {
	switch x := v.(type) {
	case map[string]any:
		for _, k := range sortedKeys(x) {
			if t := blocksIn(x[k]); t != "" {
				return t
			}
		}
	case []any:
		if b, err := json.Marshal(x); err == nil {
			var blocks []sdk.ContentBlock
			if json.Unmarshal(b, &blocks) == nil {
				if t := promptText(blocks); t != "" {
					return t
				}
			}
		}
		for _, e := range x {
			if t := blocksIn(e); t != "" {
				return t
			}
		}
	}
	return ""
}

// keyedIn is the first non-empty string, at any depth, under one of
// textKeys.
func keyedIn(v any) string {
	switch x := v.(type) {
	case map[string]any:
		for _, k := range sortedKeys(x) {
			if s, ok := x[k].(string); ok && slices.Contains(textKeys, strings.ToLower(k)) && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		for _, k := range sortedKeys(x) {
			if t := keyedIn(x[k]); t != "" {
				return t
			}
		}
	case []any:
		for _, e := range x {
			if t := keyedIn(e); t != "" {
				return t
			}
		}
	}
	return ""
}

// strs collects the non-empty strings at any depth.
func strs(v any, out *[]string) {
	switch x := v.(type) {
	case string:
		if strings.TrimSpace(x) != "" {
			*out = append(*out, x)
		}
	case map[string]any:
		for _, k := range sortedKeys(x) {
			strs(x[k], out)
		}
	case []any:
		for _, e := range x {
			strs(e, out)
		}
	}
}
