package acpgw

// The agent's questions (session/request_permission, elicitation/create
// forms) on every desk of the session, and session config options kept
// current (docs/dun-acp.md "Forms and session settings").

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"sort"
	"strings"
)

const (
	methodElicit        = "elicitation/create"
	methodCancelRequest = "$/cancel_request"
	// A form the agent asked, in the session's log: {sessionId, formId,
	// message, requestedSchema, toolCallId?}. The live question is the
	// request itself; this is what a replay shows.
	noteForm = "_dunacp/form"
	// Its outcome: {sessionId, formId, action (accept, decline, cancel,
	// withdrawn, error, or the desk's own), content?, secret?}. A secret
	// field's value is never in it: its name is in secret when one was
	// given.
	noteFormDone = "_dunacp/form_done"
)

// maxLoggedValue bounds a form answer's text in the log.
const maxLoggedValue = 2000

// elicitCaps is the gateway's offer of forms to the agent: the desks show
// them (desk/src/forms).
var elicitCaps = json.RawMessage(`{"form":{}}`)

// ask sends an agent's request to every desk on its session (any desk,
// for one with no session) that has not had it, or holds it until one
// attaches. The first answer wins; the others are withdrawn (settle).
func (a *Agent) ask(r *inReq) {
	if r.sentTo == nil {
		r.sentTo = map[peer]bool{}
		if a.sideKick != nil && r.sid != "" {
			a.sideKick(r.sid) // waiting on the person (sidebar.go)
		}
		if a.askKick != nil && r.sid != "" && r.proposal == "" { // a proposal's kept ask pushed already
			a.askKick() // a push, if a device wants them (push.go)
		}
	}
	var to []peer
	if s := a.sessions[r.sid]; s != nil {
		for _, p := range s.peers {
			if a.peers[p] {
				to = append(to, p)
			}
		}
	} else if r.sid == "" {
		for c := range a.peers {
			to = append(to, c)
		}
	}
	for _, p := range to {
		if !r.sentTo[p] {
			r.sentTo[p] = true
			p.send(r.m)
		}
	}
}

// live reports whether a desk other than except that has r can still
// answer it.
func (a *Agent) live(r *inReq, except peer) bool {
	for p := range r.sentTo {
		if p != except && a.peers[p] {
			return true
		}
	}
	return false
}

// fromDesk takes a desk's answer to an agent's request. The first answer
// goes to the agent and the request is withdrawn from the other desks. An
// error (a desk that cannot show it) waits for another desk while one
// still has it. A live ask's (a session's permission or form,
// liveasks.go) waits even when none does: it stays in the Asks, answered
// there or by the next desk that loads the session (reattach). Sent to
// the agent, the error ended nothing: dun parks a failed form as text, and
// the turn waited on a question no desk held (Carl 2026-12-17: ask_user
// shown running, Waiting on you 0).
func (a *Agent) fromDesk(c peer, m msg) {
	r := a.in[idKey(m.get("id"))]
	if r == nil {
		return // answered already, by another desk, or withdrawn
	}
	if _, failed := m.lookup("error"); failed && (a.live(r, c) || r.isLiveAsk()) {
		delete(r.sentTo, c)
		return
	}
	delete(a.in, idKey(m.get("id")))
	a.settle(r, c, m)
	if r.proposal != "" { // proposalperm.go: not asked again while its answer goes in
		if a.answering == nil {
			a.answering = map[string]bool{}
		}
		a.answering[r.proposal] = true
	}
	if r.answer != nil {
		go r.answer(m) // the gateway's own question (loopgate.go)
		return
	}
	_ = a.send(r.proc, m.withID(r.agentID))
}

// settle withdraws r from the desks that have it but did not answer, with
// $/cancel_request (ACP's, the gateway being the requester), and logs a
// form's outcome. answer is nil when the agent withdrew it.
func (a *Agent) settle(r *inReq, by peer, answer msg) {
	if a.sideKick != nil && r.sid != "" {
		a.sideKick(r.sid) // no longer waiting on it (sidebar.go)
	}
	cancel := notification(methodCancelRequest, map[string]json.RawMessage{"requestId": r.m.get("id")})
	for p := range r.sentTo {
		if p != by && a.peers[p] {
			p.send(cancel)
		}
	}
	if r.formID == "" {
		return
	}
	s := a.sessions[r.sid]
	if s == nil {
		return
	}
	done := formOutcome(r, answer)
	done["sessionId"] = s.id
	n := notification(noteFormDone, done)
	s.record(n)
	s.broadcast(n, nil)
}

// agentCancels takes the agent's $/cancel_request for one of its requests
// a desk has not answered (a question answered elsewhere, or a turn that
// ended): the desks' copies are withdrawn. It reports whether it was one.
func (a *Agent) agentCancels(p *process, m msg) bool {
	var rp struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(m.get("params"), &rp) != nil || len(rp.RequestID) == 0 {
		return false
	}
	for k, r := range a.in {
		if r.proc == p && sameID(r.agentID, rp.RequestID) {
			delete(a.in, k)
			a.settle(r, nil, msg{})
			return true
		}
	}
	return false
}

// sameID compares two JSON-RPC ids as JSON values (1 and 1.0 differ as
// text only).
func sameID(x, y json.RawMessage) bool {
	var a, b any
	if json.Unmarshal(x, &a) != nil || json.Unmarshal(y, &b) != nil {
		return string(x) == string(y)
	}
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	return string(ab) == string(bb)
}

// noteAsked logs a form the agent asks on a session and tells its desks,
// before the request itself goes out.
func (a *Agent) noteAsked(r *inReq) {
	if r.m.method() != methodElicit || r.sid == "" {
		return
	}
	var p struct {
		Message    string          `json:"message"`
		Mode       string          `json:"mode"`
		Schema     json.RawMessage `json:"requestedSchema"`
		ToolCallID string          `json:"toolCallId"`
	}
	_ = json.Unmarshal(r.m.get("params"), &p)
	r.schema = p.Schema
	r.formID = newFormID()
	note := map[string]any{"sessionId": r.sid, "formId": r.formID, "message": p.Message}
	if p.Mode != "" {
		note["mode"] = p.Mode
	}
	if len(p.Schema) > 0 {
		note["requestedSchema"] = p.Schema
	}
	if p.ToolCallID != "" {
		note["toolCallId"] = p.ToolCallID
	}
	s := a.sessionLocked(r.sid)
	n := notification(noteForm, note)
	s.record(n)
	s.broadcast(n, nil)
}

func newFormID() string {
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	return "f" + base64.RawURLEncoding.EncodeToString(b)
}

// formOutcome is what the log keeps of a form's answer: the action, and
// for an accept the values of the fields the form asked, a secret field's
// named in secret (when given) and never its value.
func formOutcome(r *inReq, answer msg) map[string]any {
	out := map[string]any{"formId": r.formID}
	if answer.isNil() {
		out["action"] = "withdrawn"
		return out
	}
	if e, failed := answer.lookup("error"); failed {
		var er struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(e, &er)
		out["action"], out["error"] = "error", clip(er.Message)
		return out
	}
	var res struct {
		Action  string                     `json:"action"`
		Content map[string]json.RawMessage `json:"content"`
	}
	_ = json.Unmarshal(answer.get("result"), &res)
	out["action"] = res.Action
	if res.Action != "accept" {
		return out
	}
	props, secret := schemaFields(r.schema)
	content := map[string]any{}
	var given []string
	for k, v := range res.Content {
		if !props[k] {
			continue // not a field the form asked: not logged
		}
		if secret[k] {
			if !emptyValue(v) {
				given = append(given, k)
			}
			continue
		}
		content[k] = loggedValue(v)
	}
	out["content"] = content
	sort.Strings(given)
	if len(given) > 0 {
		out["secret"] = given
	}
	return out
}

// schemaFields is a requested schema's field names, and the secret ones.
func schemaFields(schema json.RawMessage) (props, secret map[string]bool) {
	props, secret = map[string]bool{}, map[string]bool{}
	var s struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	_ = json.Unmarshal(schema, &s)
	for k, v := range s.Properties {
		props[k] = true
		if isSecretField(v) {
			secret[k] = true
		}
	}
	return props, secret
}

// isSecretField reports whether a form field is a secret: marked in _meta
// as dun marks a key ({"secret": true} or {"dun": {"secret": true}}), or
// JSON Schema's writeOnly, or a password format. The desk masks the same
// (desk/src/forms/form.ts isSecret).
func isSecretField(prop json.RawMessage) bool {
	var f struct {
		WriteOnly bool   `json:"writeOnly"`
		Format    string `json:"format"`
		Meta      struct {
			Secret bool `json:"secret"`
			Dun    struct {
				Secret bool `json:"secret"`
			} `json:"dun"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(prop, &f)
	return f.WriteOnly || f.Format == "password" || f.Meta.Secret || f.Meta.Dun.Secret
}

func emptyValue(v json.RawMessage) bool {
	s := strings.TrimSpace(string(v))
	return s == "" || s == "null" || s == `""` || s == "[]"
}

// loggedValue is a field's value as logged: text clipped.
func loggedValue(v json.RawMessage) any {
	var x any
	if json.Unmarshal(v, &x) != nil {
		return nil
	}
	switch t := x.(type) {
	case string:
		return clip(t)
	case []any:
		for i, e := range t {
			if s, ok := e.(string); ok {
				t[i] = clip(s)
			}
		}
		return t
	}
	return x
}

func clip(s string) string {
	if len(s) <= maxLoggedValue {
		return s
	}
	return strings.ToValidUTF8(s[:maxLoggedValue], "") + "…"
}

// ---- session config options and modes

// configUpdated keeps a session's config options current from the agent's
// config_option_update, so a desk that reattaches is answered with them.
func (s *session) configUpdated(m msg) {
	var p struct {
		Update struct {
			Kind          string          `json:"sessionUpdate"`
			ConfigOptions json.RawMessage `json:"configOptions"`
			ModeID        json.RawMessage `json:"currentModeId"`
		} `json:"update"`
	}
	if json.Unmarshal(m.get("params"), &p) != nil {
		return
	}
	switch p.Update.Kind {
	case "config_option_update":
		if len(p.Update.ConfigOptions) > 0 {
			s.setInfo("configOptions", p.Update.ConfigOptions)
		}
	case "current_mode_update":
		if len(p.Update.ModeID) > 0 {
			s.setMode(p.Update.ModeID)
		}
	}
}

var kindConfigOptionUpdate = []byte(`"config_option_update"`)

// heldConfig keeps a config_option_update's options in cfgEarly, and
// reports it, while a session/new or session/load opens s and is
// unanswered: the answer's options are older (a bridge's session/load
// answers with the options as they were when it made the answer, and an
// update can reach the gateway first). opened applies them. It runs
// before a wake's drop of the replay (agentNote): the update before the
// answer is held there too (TestReopenConfigOptions). An update whose
// bytes do not have the kind's name is not decoded: a replay is
// thousands of them.
func (s *session) heldConfig(m msg) bool {
	if m.method() != "session/update" || !(s.waking || s.restoring != nil || s.info == nil) {
		return false
	}
	if m.raw != nil && !bytes.Contains(m.raw, kindConfigOptionUpdate) {
		return false // an encoder writes the kind as is: none escapes its letters
	}
	var p struct {
		Update struct {
			Kind          string          `json:"sessionUpdate"`
			ConfigOptions json.RawMessage `json:"configOptions"`
		} `json:"update"`
	}
	if json.Unmarshal(m.get("params"), &p) != nil || p.Update.Kind != "config_option_update" || len(p.Update.ConfigOptions) == 0 {
		return false
	}
	s.cfgEarly = p.Update.ConfigOptions
	return true
}

// opened sets s's info from the agent's answer to a session/new or
// session/load that opens s: on a reopen (a bridge restart, a move to a
// new build, a wake; s has info) each key the answer has replaces s's, so
// an answer without configOptions leaves the ones s has. Config options
// that came before the answer (heldConfig) replace the answer's. It
// returns the config options when a reopen changed them, nil otherwise:
// the desks' menus are then out of date.
func (s *session) opened(res json.RawMessage) json.RawMessage {
	before := s.configOptions()
	had := s.info != nil
	if !had {
		s.info = infoOf(res)
	} else {
		var ans map[string]json.RawMessage
		_ = json.Unmarshal(infoOf(res), &ans)
		for k, v := range ans {
			s.setInfo(k, v)
		}
	}
	if early := s.cfgEarly; early != nil {
		s.cfgEarly = nil
		s.setInfo("configOptions", early)
	}
	now := s.configOptions()
	if !had || now == nil || bytes.Equal(before, now) {
		return nil
	}
	return now
}

// configOptions is the session's config options as its info has them,
// nil for none.
func (s *session) configOptions() json.RawMessage {
	var info struct {
		ConfigOptions json.RawMessage `json:"configOptions"`
	}
	_ = json.Unmarshal(s.info, &info)
	if string(info.ConfigOptions) == "null" {
		return nil
	}
	return info.ConfigOptions
}

// configChanged tells a session's desks, and its log, its config options
// now: a desk's set (settingAnswered) or a reopen (opened). One
// config_option_update; the session's info has them.
func (a *Agent) configChanged(s *session, opts json.RawMessage) {
	n := notification("session/update", map[string]any{"sessionId": s.id,
		"update": map[string]any{"sessionUpdate": "config_option_update", "configOptions": opts}})
	s.configUpdated(n)
	s.record(n)
	s.broadcast(n, nil)
}

// setInfo sets one key of the session's info (session/new's result).
func (s *session) setInfo(key string, v json.RawMessage) {
	var info map[string]json.RawMessage
	_ = json.Unmarshal(s.info, &info)
	if info == nil {
		return // not answered yet: its answer brings them
	}
	info[key] = v
	s.info, _ = json.Marshal(info)
}

func (s *session) setMode(id json.RawMessage) {
	var info map[string]json.RawMessage
	_ = json.Unmarshal(s.info, &info)
	var modes map[string]json.RawMessage
	if info == nil || json.Unmarshal(info["modes"], &modes) != nil || modes == nil {
		return
	}
	modes["currentModeId"] = id
	b, _ := json.Marshal(modes)
	s.setInfo("modes", b)
}

// settingAnswered tells a session's desks, and its log, what a desk's
// session/set_config_option or session/set_mode changed: the agent
// answers the desk that asked and sends no update for it (ACP; dun's
// docs/acp.md "Config options"), so the others would not know.
func (a *Agent) settingAnswered(o *outReq, m msg) {
	if _, failed := m.lookup("error"); failed {
		return
	}
	s := a.sessions[o.sid]
	if s == nil {
		return
	}
	switch o.method {
	case "session/set_config_option":
		var res struct {
			ConfigOptions json.RawMessage `json:"configOptions"`
		}
		_ = json.Unmarshal(m.get("result"), &res)
		if len(res.ConfigOptions) > 0 && string(res.ConfigOptions) != "null" {
			a.configChanged(s, res.ConfigOptions)
		}
		return
	case "session/set_mode":
		if o.modeID == "" {
			return
		}
	default:
		return
	}
	u := map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": o.modeID}
	n := notification("session/update", map[string]any{"sessionId": s.id, "update": u})
	s.configUpdated(n)
	s.record(n)
	s.broadcast(n, nil)
}

// modeOf is a session/set_mode's modeId.
func modeOf(m msg) string {
	var p struct {
		ModeID string `json:"modeId"`
	}
	_ = json.Unmarshal(m.get("params"), &p)
	return p.ModeID
}
