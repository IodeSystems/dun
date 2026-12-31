package acpgw

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// fakeForms is the fake agent's forms and config options; forms carry
// _meta.dun as dun's do. Prompts:
//
//   - "form": a form as dun asks a question: answer (an enum, Green its
//     default), other (the custom-answer field, with JetBrains' _meta) and
//     key (a secret, marked as dun marks one). The answer comes back as
//     "form:ACTION k=v …", a secret's value as its length only;
//   - "formall": every kind of field the desk renders (the desk's e2e),
//     with a deadline two minutes on;
//   - "formmulti": several choices, two recommended;
//   - "formwithdraw": a form the agent withdraws ($/cancel_request) after
//     $ACPGW_FAKE_WITHDRAW_MS (default 300) ms, then "withdrew";
//   - "config": publishes config options (model in two groups, effort, a
//     boolean) with config_option_update. session/set_config_option sets
//     one and answers the full list; session/set_mode answers {}.
type fakeForms struct {
	send   func(map[string]any)
	update func(sid, text string)

	mu     sync.Mutex
	next   int
	asked  map[string]fakeAsk // by the form request's id
	config map[string]any
	// goalPending: Run until goal chosen, waiting for the next prompt;
	// usageOn: "config" ran, so each prompt sends a usage_update.
	goalPending, usageOn bool
	used                 int
	seq                  int // forms asked in this prompt
	// reopened: a session/load came (load); the local group offers
	// local/new in place of local/qwen, a list the first connection's
	// menu did not have.
	reopened bool
}

type fakeAsk struct {
	prompt json.RawMessage
	sid    string
}

var fakeCustomMeta = map[string]any{"_askUserQuestionCustomAnswer": true, "jetbrains": map[string]any{"air": map[string]any{"customAnswer": true}}}

func fakeFormSchema() map[string]any {
	return map[string]any{"type": "object", "title": "dun asks", "properties": map[string]any{
		"answer": map[string]any{"type": "string", "title": "Colour", "enum": []string{"Red", "Green", "Blue"}, "default": "Green"},
		"other":  map[string]any{"type": "string", "title": "Other", "description": "Your own answer, in place of the choices", "_meta": fakeCustomMeta},
		"key":    map[string]any{"type": "string", "title": "API key", "_meta": map[string]any{"secret": true, "dun": map[string]any{"secret": true}}},
	}}
}

func fakeFormAllSchema() map[string]any {
	many := []string{}
	for i := 1; i <= 12; i++ {
		many = append(many, fmt.Sprintf("region-%02d", i))
	}
	return map[string]any{"type": "object", "title": "Deploy settings", "required": []string{"name", "region"}, "properties": map[string]any{
		"name":   map[string]any{"type": "string", "title": "Name", "description": "What to call it", "minLength": 2},
		"email":  map[string]any{"type": "string", "title": "Email", "format": "email"},
		"when":   map[string]any{"type": "string", "title": "Date", "format": "date"},
		"size":   map[string]any{"type": "string", "title": "Size", "oneOf": []any{map[string]any{"const": "s", "title": "Small"}, map[string]any{"const": "m", "title": "Medium"}, map[string]any{"const": "l", "title": "Large"}}, "default": "m"},
		"region": map[string]any{"type": "string", "title": "Region", "enum": many},
		"tags":   map[string]any{"type": "array", "title": "Tags", "items": map[string]any{"type": "string", "enum": []string{"web", "db", "cache"}}, "default": []string{"web"}},
		"count":  map[string]any{"type": "integer", "title": "Replicas", "minimum": 1, "maximum": 10, "default": 3},
		"ratio":  map[string]any{"type": "number", "title": "Ratio"},
		"public": map[string]any{"type": "boolean", "title": "Public", "default": true},
		"token":  map[string]any{"type": "string", "title": "Token", "_meta": map[string]any{"secret": true}},
		"extra":  map[string]any{"type": "object", "title": "Extra"},
	}}
}

// ask sends a form with _meta.dun as dun sends it (internal/acp/elicit.go
// askMeta): the question's number in the prompt, and the meta's extras.
func (f *fakeForms) ask(promptID json.RawMessage, sid, message string, schema map[string]any, extra map[string]any) int {
	f.mu.Lock()
	if f.asked == nil {
		f.asked = map[string]fakeAsk{}
	}
	f.next++
	f.seq++
	id := 300 + f.next
	f.asked[fmt.Sprint(id)] = fakeAsk{promptID, sid}
	meta := map[string]any{"agent": "dun", "question": message, "seq": f.seq}
	for k, v := range extra {
		meta[k] = v
	}
	f.mu.Unlock()
	f.send(map[string]any{"id": id, "method": "elicitation/create", "params": map[string]any{
		"sessionId": sid, "toolCallId": "t-form", "mode": "form", "message": message, "requestedSchema": schema,
		"_meta": map[string]any{"dun": meta}}})
	return id
}

func (f *fakeForms) prompt(id json.RawMessage, sid, text string) bool {
	f.promptStarted(sid)
	f.mu.Lock()
	f.seq = 0 // a prompt's questions count from 1
	f.mu.Unlock()
	switch text {
	case "form":
		f.ask(id, sid, "Which colour?", fakeFormSchema(), map[string]any{"recommended": []string{"Green"}})
	case "formall":
		f.ask(id, sid, "Deploy where?", fakeFormAllSchema(), map[string]any{
			"deadline": time.Now().Add(2 * time.Minute).UTC().Format(time.RFC3339), "onTimeout": "the question closes and dun decides without your answer"})
	case "formmulti":
		f.ask(id, sid, "Multi-recommend test", map[string]any{"type": "object", "title": "dun asks", "properties": map[string]any{
			"answer": map[string]any{"type": "array", "title": "Choose one or more (recommended: Green, Blue)", "items": map[string]any{"type": "string", "enum": []string{"Red", "Green", "Blue"}}, "default": []string{"Green", "Blue"}},
			"other":  map[string]any{"type": "string", "title": "Other", "description": "Your own answer, in place of the choices", "_meta": fakeCustomMeta},
		}}, map[string]any{"recommended": []string{"Green", "Blue"}})
	case "formwithdraw":
		rid := f.ask(id, sid, "Withdrawn soon?", fakeFormSchema(), nil)
		ms := 300
		if v := os.Getenv("ACPGW_FAKE_WITHDRAW_MS"); v != "" {
			fmt.Sscan(v, &ms)
		}
		time.AfterFunc(time.Duration(ms)*time.Millisecond, func() {
			f.mu.Lock()
			_, open := f.asked[fmt.Sprint(rid)]
			delete(f.asked, fmt.Sprint(rid))
			f.mu.Unlock()
			if !open {
				return
			}
			f.send(map[string]any{"method": "$/cancel_request", "params": map[string]any{"requestId": rid}})
			f.update(sid, "withdrew")
			f.send(map[string]any{"id": id, "result": map[string]any{"stopReason": "end_turn"}})
		})
	case "config":
		f.mu.Lock()
		f.usageOn = true
		f.mu.Unlock()
		f.publish(sid)
		f.update(sid, "configured")
		f.usage(sid)
		f.send(map[string]any{"id": id, "result": map[string]any{"stopReason": "end_turn"}})
	default:
		return false
	}
	return true
}

// publish sends the options as a config_option_update.
func (f *fakeForms) publish(sid string) {
	f.send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid,
		"update": map[string]any{"sessionUpdate": "config_option_update", "configOptions": f.options()}}})
}

// promptStarted: every prompt. A pending goal takes the prompt's text (as
// dun's does), and once "config" ran, each prompt uses more context.
func (f *fakeForms) promptStarted(sid string) {
	f.mu.Lock()
	pending, on := f.goalPending, f.usageOn
	f.goalPending = false
	f.mu.Unlock()
	if pending {
		f.publish(sid)
	}
	if on {
		f.usage(sid)
	}
}

// usage sends a usage_update as dun does: the context and an estimated
// cost (_meta.estimate), growing with each call.
func (f *fakeForms) usage(sid string) {
	f.mu.Lock()
	f.used += 41000
	used := f.used
	f.mu.Unlock()
	f.send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid,
		"update": map[string]any{"sessionUpdate": "usage_update", "used": used, "size": 200000,
			"cost": map[string]any{"amount": float64(used) * 0.000003, "currency": "USD", "_meta": map[string]any{"estimate": true}}}}})
}

// options are dun-shaped (docs/acp.md "Config options"): the model in a
// group per provider, Thinking's named points with descriptions, Run
// until (goal pending until the next prompt) and the turn cap, and an
// option of the fake's own (a boolean).
func (f *fakeForms) options() []any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.config == nil {
		f.config = map[string]any{"model": "anthropic/sonnet", "effort": "2.5", "mode": "off", "turn_cap": "off", "fast": false, "sandbox": "secure"}
	}
	opt := func(v, n string) map[string]any { return map[string]any{"value": v, "name": n} }
	desc := func(v, n, d string) map[string]any { return map[string]any{"value": v, "name": n, "description": d} }
	mode := map[string]any{"id": "mode", "name": "Run until", "category": "mode", "type": "select", "currentValue": f.config["mode"],
		"description": "When dun stops starting turns itself (dun's /until).",
		"options": []any{desc("off", "off", "one turn per prompt"), desc("goal", "goal", "until the goal (the next prompt) is met"),
			desc("plan", "plan", "until the plan is drained"), desc("goal+plan", "goal+plan", "until either")}}
	local := opt("local/qwen", "qwen3")
	if f.reopened {
		local = opt("local/new", "new")
	}
	if f.goalPending {
		mode["_meta"] = map[string]any{"dun": map[string]any{"goalPending": true}}
	}
	return []any{
		map[string]any{"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": f.config["model"], "options": []any{
			map[string]any{"group": "anthropic", "name": "anthropic", "options": []any{opt("anthropic/opus", "claude-opus"), opt("anthropic/sonnet", "claude-sonnet")}},
			map[string]any{"group": "local", "name": "local", "options": []any{local, opt("local/slow", "slow (3s switch)"), opt("local/broken", "broken (refused)")}},
		}},
		map[string]any{"id": "effort", "name": "Thinking", "category": "thought_level", "type": "select", "currentValue": f.config["effort"], "options": []any{
			desc("default", "default", "nothing sent: the model's own"), desc("1.0", "lowest (1.0)", "thinking off"),
			desc("2.5", "medium (2.5)", "medium tier: a moderate budget on this model"), desc("3.9", "highest (3.9)", "the most this model thinks")}},
		mode,
		map[string]any{"id": "turn_cap", "name": "Turn cap", "category": "_turn_cap", "type": "select", "currentValue": f.config["turn_cap"],
			"description": "At most this many turns per prompt.",
			"options":     []any{opt("off", "off"), opt("5", "5"), opt("10", "10"), opt("20", "20"), opt("50", "50")}},
		map[string]any{"id": "fast", "name": "Fast", "type": "boolean", "currentValue": f.config["fast"]},
		map[string]any{"id": "sandbox", "name": "Sandbox", "category": "_sandbox", "type": "select", "currentValue": f.config["sandbox"],
			"options": []any{opt("none", "none"), opt("open", "open"), opt("loose", "loose"), opt("balanced", "balanced"), opt("secure", "secure"), opt("paranoid", "paranoid")}},
	}
}

// load answers session/load as a reopened dun bridge does
// ($ACPGW_FAKE_LOAD config…), with a new model list (reopened). "config":
// the answer has the full list (the engine listed its models first);
// "config-late": the answer has the provisional list (the current model
// only) and a config_option_update the full list after it;
// "config-early": that update before the answer.
func (f *fakeForms) load(id json.RawMessage, sid, how string) {
	f.mu.Lock()
	f.reopened = true
	f.mu.Unlock()
	full := f.options()
	f.mu.Lock()
	cur := f.config["model"].(string)
	f.mu.Unlock()
	provisional := []any{map[string]any{"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": cur,
		"options": []any{map[string]any{"value": cur, "name": cur}}}}
	modes := map[string]any{"currentModeId": "code", "availableModes": []any{map[string]any{"id": "code", "name": "Code"}}}
	answer := func(opts []any) {
		f.send(map[string]any{"id": id, "result": map[string]any{"configOptions": opts, "modes": modes}})
	}
	update := func() {
		f.send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid,
			"update": map[string]any{"sessionUpdate": "config_option_update", "configOptions": full}}})
	}
	switch how {
	case "config-late":
		answer(provisional)
		update()
	case "config-early":
		update()
		answer(provisional)
	default:
		answer(full)
	}
}

// set answers session/set_config_option as dun does: -32602 for an
// unknown option or a value not in its list, -32603 for a switch that
// fails (local/broken); local/slow takes 3s. session/set_mode is {}.
func (f *fakeForms) set(id json.RawMessage, method string, params json.RawMessage) {
	if method == "session/set_mode" {
		f.send(map[string]any{"id": id, "result": map[string]any{}})
		return
	}
	var p struct {
		ConfigID string          `json:"configId"`
		Value    json.RawMessage `json:"value"`
	}
	_ = json.Unmarshal(params, &p)
	var v any
	_ = json.Unmarshal(p.Value, &v)
	valid := false
	for _, o := range f.options() {
		o := o.(map[string]any)
		if o["id"] != p.ConfigID {
			continue
		}
		if o["type"] == "boolean" {
			_, valid = v.(bool)
			break
		}
		for _, c := range o["options"].([]any) {
			c := c.(map[string]any)
			if subs, ok := c["options"].([]any); ok {
				for _, g := range subs {
					valid = valid || g.(map[string]any)["value"] == v
				}
			} else {
				valid = valid || c["value"] == v
			}
		}
	}
	fail := func(code int, msg string) {
		f.send(map[string]any{"id": id, "error": map[string]any{"code": code, "message": msg}})
	}
	switch {
	case !valid:
		fail(-32602, fmt.Sprintf("%s: %v is not one of its values", p.ConfigID, v))
		return
	case v == "local/broken":
		fail(-32603, "the engine did not report the switch to local/broken in time")
		return
	}
	finish := func() {
		f.mu.Lock()
		f.config[p.ConfigID] = v
		if p.ConfigID == "mode" {
			f.goalPending = v == "goal" || v == "goal+plan"
		}
		f.mu.Unlock()
		f.send(map[string]any{"id": id, "result": map[string]any{"configOptions": f.options()}})
	}
	if v == "local/slow" {
		time.AfterFunc(3*time.Second, finish)
		return
	}
	finish()
}

// answer takes a desk's answer to a form.
func (f *fakeForms) answer(id json.RawMessage, line []byte) {
	f.mu.Lock()
	a, ok := f.asked[string(id)]
	delete(f.asked, string(id))
	f.mu.Unlock()
	if !ok {
		return
	}
	var r struct {
		Result struct {
			Action  string         `json:"action"`
			Content map[string]any `json:"content"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(line, &r)
	text := "form:" + r.Result.Action
	if r.Error != nil {
		text = "form:error " + r.Error.Message
	}
	var keys []string
	for k := range r.Result.Content {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := r.Result.Content[k]
		if k == "key" || k == "token" {
			s, _ := v.(string)
			text += fmt.Sprintf(" %s=<%d chars>", k, len(s))
			continue
		}
		b, _ := json.Marshal(v)
		text += " " + k + "=" + string(b)
	}
	f.update(a.sid, text)
	f.send(map[string]any{"id": a.prompt, "result": map[string]any{"stopReason": "end_turn"}})
}

func isFormFor(id json.RawMessage) func(got) bool {
	return func(g got) bool {
		if g.Method != methodCancelRequest {
			return false
		}
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		_ = json.Unmarshal(g.Params, &p)
		return string(p.RequestID) == string(id)
	}
}

type formDone struct {
	FormID  string         `json:"formId"`
	Action  string         `json:"action"`
	Content map[string]any `json:"content"`
	Secret  []string       `json:"secret"`
}

func doneOf(t *testing.T, g got) formDone {
	t.Helper()
	var d formDone
	if err := json.Unmarshal(g.Params, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func accept(content map[string]any) map[string]any {
	return map[string]any{"action": "accept", "content": content}
}

func TestFormCapabilityOffered(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	d := dial(t, hs)
	res := string(d.init())
	if !strings.Contains(res, `"elicitation":{"form":{}}`) {
		t.Fatalf("forms not offered to the agent: %s", res)
	}
}

// Two desks on a session both get the form; the first answer wins, the
// other's is withdrawn, its late answer dropped; the log has the form and
// its outcome, never the secret; a later desk's replay shows both and
// opens no form.
func TestFormTwoDesksFirstWins(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	h := newHomeServer(t, home, nil)
	d1, d2 := dial(t, h.hs), dial(t, h.hs)
	d1.init()
	d2.init()
	sid := d1.newSession()
	if g, _ := d2.load(sid, "/tmp"); g.Error != nil {
		t.Fatalf("load: %s", g.Error)
	}
	pid := d1.request("session/prompt", prompt(sid, "form"))
	n1, _ := d1.until("the form's note", isMethod(noteForm))
	q1, _ := d1.until("the form", isMethod(methodElicit))
	d2.until("the form's note", isMethod(noteForm))
	q2, _ := d2.until("the form", isMethod(methodElicit))
	if string(q1.ID) != string(q2.ID) {
		t.Fatalf("two ids for one form: %s %s", q1.ID, q2.ID)
	}
	if !strings.Contains(string(q1.Params), `"_askUserQuestionCustomAnswer":true`) || !strings.Contains(string(n1.Params), `"Which colour?"`) {
		t.Fatalf("form: %s\nnote: %s", q1.Params, n1.Params)
	}
	d2.respond(q2.ID, accept(map[string]any{"answer": "Red", "other": "", "key": "sekrit-123"}))
	if _, seen := d1.until("the withdrawal", isFormFor(q1.ID)); len(seen) != 0 {
		t.Fatalf("before the withdrawal: %+v", seen)
	}
	d1.respond(q1.ID, accept(map[string]any{"answer": "Blue"})) // too late: dropped
	for _, d := range []*desk{d1, d2} {
		done := doneOf(t, firstOf(d, noteFormDone))
		if done.Action != "accept" || done.Content["answer"] != "Red" || len(done.Secret) != 1 || done.Secret[0] != "key" {
			t.Fatalf("form_done: %+v", done)
		}
		if _, ok := done.Content["key"]; ok {
			t.Fatalf("the secret in form_done: %+v", done)
		}
	}
	c, _ := d1.until("the agent's answer", isMethod("session/update"))
	if got := chunkText(c); got != `agent_message_chunk:form:accept answer="Red" key=<10 chars> other=""` {
		t.Fatalf("the agent got: %s", got)
	}
	d1.until("prompt answer", isResponse(pid))
	if seen := d1.promptAll(sid, "hello"); len(seen) != 1 || chunkText(seen[0]) != "agent_message_chunk:hi" {
		t.Fatalf("after the late answer: %+v", seen)
	}

	// The log, on disk: the form and its outcome, never the secret.
	b, err := os.ReadFile(filepath.Join(home, "logs", "fake", logFileName(sid)))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "sekrit") {
		t.Fatalf("the secret is in the log:\n%s", b)
	}
	if !strings.Contains(string(b), noteForm) || !strings.Contains(string(b), noteFormDone) {
		t.Fatalf("the form is not in the log:\n%s", b)
	}

	// A third desk's replay: the form and its outcome, and no open form.
	d3 := dial(t, h.hs)
	d3.init()
	g, seen := d3.load(sid, "/tmp")
	if g.Error != nil {
		t.Fatal(g.Error)
	}
	var methods []string
	for _, x := range seen {
		methods = append(methods, x.Method)
	}
	if !strings.Contains(strings.Join(methods, " "), noteForm+" "+noteFormDone) {
		t.Fatalf("replay: %v", methods)
	}
	if seen := d3.promptAll(sid, "hello"); len(seen) != 1 || seen[0].Method == methodElicit {
		t.Fatalf("after the replay: %+v", seen)
	}
}

// firstOf reads d until a message of method m, which it returns.
func firstOf(d *desk, m string) got {
	d.t.Helper()
	g, _ := d.until(m, isMethod(m))
	return g
}

// A desk that reloads mid-form gets it again, after the replay; it
// answers decline.
func TestFormReopened(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	d1 := dial(t, hs)
	d1.init()
	sid := d1.newSession()
	d1.request("session/prompt", prompt(sid, "form"))
	q1, _ := d1.until("the form", isMethod(methodElicit))
	d1.ws.Close()

	d2 := dial(t, hs)
	d2.init()
	g, seen := d2.load(sid, "/tmp")
	if g.Error != nil {
		t.Fatal(g.Error)
	}
	if len(seen) != 3 || seen[1].Method != noteForm || seen[2].Method != notePromptStarted {
		t.Fatalf("replay: %+v", seen)
	}
	q, _ := d2.until("the form again", isMethod(methodElicit))
	if string(q.ID) != string(q1.ID) {
		t.Fatalf("another id: %s %s", q.ID, q1.ID)
	}
	d2.respond(q.ID, map[string]any{"action": "decline"})
	if done := doneOf(t, firstOf(d2, noteFormDone)); done.Action != "decline" {
		t.Fatalf("form_done: %+v", done)
	}
	c, _ := d2.until("the agent's answer", isMethod("session/update"))
	if chunkText(c) != "agent_message_chunk:form:decline" {
		t.Fatalf("the agent got: %s", chunkText(c))
	}
}

// The agent withdraws a form: every desk's copy is withdrawn and the log
// says so.
func TestFormWithdrawnByAgent(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	d1, d2 := dial(t, hs), dial(t, hs)
	d1.init()
	d2.init()
	sid := d1.newSession()
	d2.load(sid, "/tmp")
	d1.request("session/prompt", prompt(sid, "formwithdraw"))
	q, _ := d1.until("the form", isMethod(methodElicit))
	d2.until("the form", isMethod(methodElicit))
	for _, d := range []*desk{d1, d2} {
		d.until("the withdrawal", isFormFor(q.ID))
		if done := doneOf(t, firstOf(d, noteFormDone)); done.Action != "withdrawn" {
			t.Fatalf("form_done: %+v", done)
		}
	}
	d1.respond(q.ID, accept(map[string]any{"answer": "Red"})) // dropped
	c, _ := d1.until("withdrew", isMethod("session/update"))
	if chunkText(c) != "agent_message_chunk:withdrew" {
		t.Fatalf("got %s", chunkText(c))
	}
}

// A desk that cannot show a form (an error) leaves it to another. The
// last desk's error does not reach the agent (Carl 2026-12-17: an
// ask_user shown running, nothing in Waiting on you): dun parks a failed
// form as text, and the turn waited on a question no desk held. The form
// stays a live ask, in /plans, answered there or by a desk that loads the
// session.
func TestFormErrorWaitsForAnotherDesk(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	d1, d2 := dial(t, hs), dial(t, hs)
	d1.init()
	d2.init()
	sid := d1.newSession()
	d2.load(sid, "/tmp")
	d1.request("session/prompt", prompt(sid, "form"))
	q1, _ := d1.until("the form", isMethod(methodElicit))
	q2, _ := d2.until("the form", isMethod(methodElicit))
	refuse := func(d *desk, id json.RawMessage) {
		if err := d.ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32601, "message": "no forms here"}}); err != nil {
			t.Fatal(err)
		}
	}
	refuse(d1, q1.ID)
	d2.respond(q2.ID, accept(map[string]any{"answer": "Blue"}))
	c, _ := d2.until("the agent's answer", isMethod("session/update"))
	if chunkText(c) != `agent_message_chunk:form:accept answer="Blue"` {
		t.Fatalf("the agent got: %s", chunkText(c))
	}
	d1.until("prompt answer", func(g got) bool { return g.Method == "" })

	d1.request("session/prompt", prompt(sid, "form"))
	q1, _ = d1.until("the form", isMethod(methodElicit))
	q2, _ = d2.until("the form", isMethod(methodElicit))
	refuse(d1, q1.ID)
	refuse(d2, q2.ID)
	var asks []askRow
	testwait.Until(t, "the refused form listed as a live ask", 0, func() bool {
		_, out := call(t, hs, "GET", "/plans", nil)
		b, _ := json.Marshal(out)
		var got struct {
			Asks []askRow `json:"asks"`
		}
		_ = json.Unmarshal(b, &got)
		asks = got.Asks
		return len(asks) == 1
	})
	if !isLive(asks[0].ID) || asks[0].SessionID != sid || asks[0].Kind != proto.AskClarify {
		t.Fatalf("the live ask: %+v", asks)
	}
	d3 := dial(t, hs)
	d3.init()
	d3.load(sid, "/tmp")
	q3, _ := d3.until("the form, again, on a desk that loads the session", isMethod(methodElicit))
	if string(q3.ID) != string(q1.ID) {
		t.Fatalf("another request: %s, was %s", q3.ID, q1.ID)
	}
	if c, out := call(t, hs, "POST", "/plans/answer", map[string]any{"id": asks[0].ID, "result": accept(map[string]any{"answer": "Red"})}); c != 200 {
		t.Fatalf("answer: %d %v", c, out)
	}
	c, _ = d3.until("the agent's answer", isMethod("session/update"))
	if chunkText(c) != `agent_message_chunk:form:accept answer="Red"` {
		t.Fatalf("the agent got: %s", chunkText(c))
	}
}

// Config options: an update keeps the session's info current for a desk
// that attaches later; a set by one desk reaches the other, and the log.
func TestConfigOptions(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	d1, d2 := dial(t, hs), dial(t, hs)
	d1.init()
	d2.init()
	sid := d1.newSession()
	d1.promptAll(sid, "config")
	g, _ := d2.load(sid, "/tmp")
	if !strings.Contains(string(g.Result), `"currentValue":"anthropic/sonnet"`) {
		t.Fatalf("load's info: %s", g.Result)
	}
	id := d1.request("session/set_config_option", map[string]any{"sessionId": sid, "configId": "model", "value": "local/qwen"})
	r, _ := d1.until("set answer", isResponse(id))
	if !strings.Contains(string(r.Result), `"currentValue":"local/qwen"`) {
		t.Fatalf("set: %s %s", r.Result, r.Error)
	}
	u, _ := d2.until("the change", isMethod("session/update"))
	if !strings.Contains(string(u.Params), `"config_option_update"`) || !strings.Contains(string(u.Params), `"currentValue":"local/qwen"`) {
		t.Fatalf("d2 got: %s", u.Params)
	}
	id = d1.request("session/set_mode", map[string]any{"sessionId": sid, "modeId": "code"})
	d1.until("set_mode answer", isResponse(id))
	u, _ = d2.until("the mode", isMethod("session/update"))
	if !strings.Contains(string(u.Params), `"currentModeId":"code"`) {
		t.Fatalf("d2 got: %s", u.Params)
	}
	// A third desk: the info has the new value.
	d3 := dial(t, hs)
	d3.init()
	g, _ = d3.load(sid, "/tmp")
	if !strings.Contains(string(g.Result), `"currentValue":"local/qwen"`) {
		t.Fatalf("load's info: %s", g.Result)
	}
	// A refused set changes nothing.
	id = d1.request("session/set_config_option", map[string]any{"sessionId": sid, "configId": "nope", "value": "x"})
	if r, _ := d1.until("set answer", isResponse(id)); r.Error == nil {
		t.Fatalf("set nope: %s", r.Result)
	}
	for _, c := range []struct {
		id, value string
		code      string
	}{{"effort", "9.9", "-32602"}, {"model", "local/broken", "-32603"}} {
		id = d1.request("session/set_config_option", map[string]any{"sessionId": sid, "configId": c.id, "value": c.value})
		if r, _ := d1.until("set answer", isResponse(id)); !strings.Contains(string(r.Error), c.code) {
			t.Fatalf("set %s %s: %s %s", c.id, c.value, r.Result, r.Error)
		}
	}
	// Run until goal: pending until the next prompt, which takes it.
	id = d1.request("session/set_config_option", map[string]any{"sessionId": sid, "configId": "mode", "value": "goal"})
	if r, _ := d1.until("set answer", isResponse(id)); !strings.Contains(string(r.Result), `"goalPending":true`) {
		t.Fatalf("set goal: %s %s", r.Result, r.Error)
	}
	seen := d1.promptAll(sid, "hello")
	var kinds []string
	for _, g := range seen {
		var p struct {
			Update struct {
				Kind string `json:"sessionUpdate"`
			} `json:"update"`
		}
		_ = json.Unmarshal(g.Params, &p)
		kinds = append(kinds, g.Method+":"+p.Update.Kind)
		if p.Update.Kind == "config_option_update" && strings.Contains(string(g.Params), "goalPending") {
			t.Fatalf("still pending: %s", g.Params)
		}
	}
	if !strings.Contains(strings.Join(kinds, " "), "session/update:config_option_update session/update:usage_update") {
		t.Fatalf("the prompt's updates: %v", kinds)
	}
	// The usage is in the log: a later desk's replay has the last one.
	d4 := dial(t, hs)
	d4.init()
	_, replay := d4.load(sid, "/tmp")
	last := ""
	for _, g := range replay {
		if strings.Contains(string(g.Params), `"usage_update"`) {
			last = string(g.Params)
		}
	}
	if !strings.Contains(last, `"used":82000`) || !strings.Contains(last, `"estimate":true`) {
		t.Fatalf("replayed usage: %s", last)
	}
}

// A model switch that takes a while: the answer comes when it is done.
func TestConfigSlowSwitch(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	d := dial(t, hs)
	d.init()
	sid := d.newSession()
	d.promptAll(sid, "config")
	start := time.Now()
	id := d.request("session/set_config_option", map[string]any{"sessionId": sid, "configId": "model", "value": "local/slow"})
	r, _ := d.until("set answer", isResponse(id))
	if !strings.Contains(string(r.Result), `"currentValue":"local/slow"`) || time.Since(start) < 2*time.Second {
		t.Fatalf("slow switch after %s: %s %s", time.Since(start), r.Result, r.Error)
	}
}

func TestFormOutcomeRedacts(t *testing.T) {
	t.Parallel()
	schema, _ := json.Marshal(map[string]any{"properties": map[string]any{
		"a":  map[string]any{"type": "string"},
		"k":  map[string]any{"type": "string", "_meta": map[string]any{"secret": true}},
		"k2": map[string]any{"type": "string", "_meta": map[string]any{"dun": map[string]any{"secret": true}}},
		"k3": map[string]any{"type": "string", "writeOnly": true},
		"k4": map[string]any{"type": "string", "format": "password"},
	}})
	r := &inReq{formID: "f1", schema: schema}
	res, _ := json.Marshal(accept(map[string]any{"a": "x", "k": "s1", "k2": "s2", "k3": "", "k4": "s4", "stray": "s5"}))
	out := formOutcome(r, msg{f: fields{"result": res}})
	b, _ := json.Marshal(out)
	for _, s := range []string{"s1", "s2", "s4", "s5"} {
		if strings.Contains(string(b), `"`+s+`"`) {
			t.Fatalf("%s logged: %s", s, b)
		}
	}
	if sec, _ := out["secret"].([]string); strings.Join(sec, ",") != "k,k2,k4" {
		t.Fatalf("secret: %v", sec)
	}
	if out["content"].(map[string]any)["a"] != "x" {
		t.Fatalf("content: %v", out)
	}
}
