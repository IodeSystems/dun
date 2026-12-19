package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/dun/internal/acpgw"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// A config edit with the person's question open (Carl 2026-12-18, after
// "It seems like wait idle interrupts asks?": "open proposals and
// toolcalls should be reimported and the model should not continue, and
// continues when the virtual toolcall resume finishes"). The whole path as
// the desk sees it: a real dund, its engines (this tree's dun) on a fake
// model, `dun acp` behind the gateway, and a desk on the gateway's
// websocket that advertises forms as the desk does. The asker is one whose
// question still holds its turn: an ask step's owner (the main agent's own
// question makes a node and holds nothing: TestMainAskNodeOutlivesAConfigEdit).
// The main agent delegates the ask step, dund spawns its owner, and the
// owner asks (dunctl ask, which dun runs as ask_user, replayable); the
// desk opens the owner's session and has its form. With the form open, config.json
// changes: the engine restarts at once, and the new one asks the question
// again with the same id. The desk has one form throughout: no withdrawal,
// no second form. Its answer, given in the gap (as soon as the restart is
// said) or after the re-ask, is the call's result once, and the model is
// sent nothing between the edit and the answer.
func TestConfigEditCarriesTheDesksQuestion(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dund, an engine and a bridge")
	}
	t.Parallel()
	for _, when := range []string{"in the gap", "after the re-ask"} {
		t.Run(when, func(t *testing.T) {
			t.Parallel() // its own processes and env
			r := newReloadRig(t, askPrompt)
			before := r.llm.turns()
			writeTestFile(t, r.cfg, `{"retry_5xx_attempts": 3}`)
			var seen []deskMsg
			keep := func(m deskMsg) deskMsg { seen = append(seen, m); return m }
			cm := r.k.until("dund's word on the edit", func(m deskMsg) bool { return configWord(keep(m)) != nil })
			if w := configWord(cm); !w.Restarted {
				t.Fatalf("on the edit with a replayable question open: %s; want the restart at once", cm.Params)
			}
			if when == "after the re-ask" {
				// The new engine dispatches the call again: its question is
				// asked again, with the same id, on the form the desk has.
				r.k.until("the call dispatched again", func(m deskMsg) bool {
					keep(m)
					return m.Method == "session/update" && strings.Contains(string(m.Params), `"sessionUpdate":"tool_call"`) &&
						strings.Contains(string(m.Params), `"toolCallId":"call_ask"`)
				})
			}
			if n := r.llm.turns(); n != before {
				t.Fatalf("the model was sent %d request(s) between the edit and the answer", n-before)
			}
			r.k.respond(r.form.ID, map[string]any{"action": "accept", "content": map[string]any{"answer": "red"}})
			r.k.until("the owner's turn's end", func(m deskMsg) bool {
				keep(m)
				_, n := r.llm.answer()
				return n > 0 && m.Method == "session/update" && strings.Contains(string(m.Params), "decided")
			})
			for _, m := range seen {
				// Before, a second form ("Question 2") came for the question
				// asked again, withdrawn ($/cancel_request) as the first one's
				// answer went in; or the call was ended under the person.
				if m.Method == "$/cancel_request" || m.Method == "elicitation/create" || strings.Contains(string(m.Params), `"ended":"turn"`) {
					t.Fatalf("the question was asked anew or ended under the person: %s %s", m.Method, m.Params)
				}
			}
			if got, n := r.llm.answer(); n != 1 || !strings.Contains(got, "red") {
				t.Fatalf("the call's result the model got: %q, %d time(s); want the desk's answer once", got, n)
			}
			if n := r.llm.turns(); n != before+1 {
				t.Fatalf("the model was sent %d request(s) for the turn after the answer; want 1", n-before)
			}
		})
	}
}

// The main chat never blocks itself (docs/asks.md, Carl 2026-12-18), the
// whole path as the desk sees it: a real dund, its engine (this tree's
// dun) on a fake model that asks (dunctl ask), `dun acp` behind the
// gateway, and a desk on the gateway's websocket that advertises forms.
// The model's question makes its node and the call returns at once: no
// form in the chat, and the turn ends. A config edit then finds the
// session idle and restarts its engine: the node is dund's, so it
// outlives the restart. The person answers it through dund (the desk's
// /plans/answer is this op): the node closes, and the main agent is woken
// once with the answer. (A question that does hold its turn, an ask step's
// owner's, is carried across the edit: TestConfigEditCarriesTheDesksQuestion.)
func TestMainAskNodeOutlivesAConfigEdit(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dund, an engine and a bridge")
	}
	t.Parallel() // its own processes and env

	r := newReloadRig(t, "")
	llm, k, home, cfg := r.llm, r.k, r.home, r.cfg
	turn := k.request("session/prompt", map[string]any{"sessionId": r.sid,
		"prompt": []any{map[string]any{"type": "text", "text": nodePrompt}}})
	done := k.until("the turn's end", func(m deskMsg) bool {
		if m.Method == "elicitation/create" {
			t.Fatalf("the question was asked in the chat: %s", m.Params)
		}
		return m.Method == "" && string(m.ID) == fmt.Sprint(turn)
	})
	if done.Error != nil {
		t.Fatalf("the turn failed: %s", done.Error)
	}
	if got, _ := llm.answer(); !strings.HasPrefix(strings.TrimPrefix(got, `"`), "Added as step 1 ") {
		t.Fatalf("the call's result the model got: %q; want its node's id", got)
	}
	ask := func() *proto.StepAsk {
		l := dundPlans(t, home)
		for i := range l.Asks {
			if l.Asks[i].Question == "Which color?" {
				return &l.Asks[i]
			}
		}
		return nil
	}
	a := ask()
	if a == nil || a.Step != "1" || !a.Node || a.Brief == nil || a.Brief.TLDR != "t" {
		t.Fatalf("the node dund keeps: %+v", a)
	}

	// The edit: idle, so the engine restarts at once; the node stays.
	writeTestFile(t, cfg, `{"retry_5xx_attempts": 3}`)
	k.until("the restart on the edit", func(m deskMsg) bool { w := configWord(m); return w != nil && w.Restarted })
	if b := ask(); b == nil || b.ID != a.ID {
		t.Fatalf("the node after the restart: %+v", b)
	}

	// The person's answer: a choice, through dund's one answer path.
	if sent := dundAnswer(t, home, proto.PlanAnswer{ID: a.ID, Choice: "red"}); sent != `step 1: you chose "red"` {
		t.Fatalf("the answer: %q", sent)
	}
	if !testwait.Within(time.Minute, func() bool { return len(llm.woken()) > 0 }) {
		t.Fatal("the main agent was not woken by the answer")
	}
	w := llm.woken()
	if len(w) != 1 || !strings.Contains(w[0], `you chose "red"`) || !strings.Contains(w[0], "your question, is done with the answer") {
		t.Fatalf("the wake: %q", w)
	}
	if b := ask(); b != nil {
		t.Fatalf("still open after the answer: %+v", b)
	}
}

// dundPlans is the dund at home's plans and open asks, as a client lists them.
func dundPlans(t *testing.T, home string) proto.PlanListing {
	t.Helper()
	var out proto.PlanListing
	dundOne(t, home, &proto.PlanList{}, func(p any) bool {
		l, ok := p.(*proto.PlanListing)
		if ok {
			out = *l
		}
		return ok
	})
	return out
}

// dundAnswer is the person's answer a through the dund at home: what it sent.
func dundAnswer(t *testing.T, home string, a proto.PlanAnswer) string {
	t.Helper()
	sent := ""
	dundOne(t, home, &a, func(p any) bool {
		r, ok := p.(*proto.PlanAnswered)
		if ok {
			sent = r.Sent
		}
		return ok
	})
	return sent
}

// dundOne sends cmd to the dund at home as a client and reads its events
// until done takes one; an Ack with an error fails the test.
func dundOne(t *testing.T, home string, cmd any, done func(any) bool) {
	t.Helper()
	c, err := net.DialTimeout("unix", dundcli.Socket(home), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := json.NewEncoder(c).Encode(proto.NewCommand("q", cmd)); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
	dec := json.NewDecoder(c)
	for {
		var ev proto.Event
		if err := dec.Decode(&ev); err != nil {
			t.Fatalf("dund: %v", err)
		}
		if ev.Re != "q" {
			continue
		}
		if a, ok := ev.Payload.(*proto.Ack); ok && a.Error != "" {
			t.Fatalf("dund refused it: %s", a.Error)
		}
		if done(ev.Payload) {
			return
		}
	}
}

// reloadRig is the end-to-end rig: dund, the gateway, a desk, and an ask
// step's owner whose question's form the desk has open.
type reloadRig struct {
	llm  *askLLM
	home string // dund's home
	cfg  string // dund's config.json
	k    *deskConn
	sid  string  // the main session
	turn int     // the main session's prompt's request id
	form deskMsg // the owner's question's form
}

// newReloadRig starts dund and the gateway and dials a desk. With prompt
// (askPrompt), the main session is sent it: its model delegates an ask
// step, dund spawns its owner, which asks; the desk opens the owner's
// session and has its form. Without, it stops there.
func newReloadRig(t *testing.T, prompt string) *reloadRig {
	t.Helper()
	llm := newAskLLM(t)
	// Its engines are this tree's dun too (the script, not the test
	// binary, is named dun: dund would look on PATH).
	d := startCrossDund(t, testDun(t), llm.srv.URL, "--dun", testDun(t))
	env := map[string]string{}
	for _, kv := range d.env {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	yes := true
	gw := acpgw.NewServer(acpgw.Config{Agents: map[string]acpgw.AgentConfig{
		"dun": {Command: testDun(t), Args: []string{"acp"}, Dun: &yes, Env: env}}}, "tok", t.Logf)
	gw.Home = t.TempDir()
	hs := httptest.NewServer(gw)
	t.Cleanup(func() { hs.Close(); gw.Close() })

	k := dialDesk(t, hs)
	k.call("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{
		"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false,
		"elicitation": map[string]any{"form": map[string]any{}}}})
	cwd := t.TempDir()
	res := k.call("session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}})
	var ns struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(res, &ns)
	if ns.SessionID == "" {
		t.Fatalf("session/new: %s", res)
	}
	r := &reloadRig{llm: llm, home: d.home, cfg: filepath.Join(d.home, "config.json"), k: k, sid: ns.SessionID}
	if prompt == "" {
		return r
	}
	r.turn = k.request("session/prompt", map[string]any{"sessionId": ns.SessionID,
		"prompt": []any{map[string]any{"type": "text", "text": prompt}}})
	k.until("the main turn's end", func(m deskMsg) bool { return m.Method == "" && string(m.ID) == fmt.Sprint(r.turn) })
	// The owner dund spawned for the ask step: the plan it spawned.
	owner := ""
	if !testwait.Within(time.Minute, func() bool {
		for _, p := range dundPlans(t, d.home).Plans {
			if p.SpawnedBy == ns.SessionID {
				owner = p.Session
			}
		}
		return owner != "" && llm.turns() > 0
	}) {
		t.Fatalf("no owner asked for the ask step: %+v", dundPlans(t, d.home))
	}
	// The desk opens the owner's chat. Its question was raised as the
	// session attached, before the gateway held the session, so the first
	// load does not bring the form; the gateway's reattach of a session it
	// holds does ("every question still open"), as a desk's reopen.
	k.call("session/load", map[string]any{"sessionId": owner, "cwd": cwd, "mcpServers": []any{}})
	k.request("session/load", map[string]any{"sessionId": owner, "cwd": cwd, "mcpServers": []any{}})
	r.form = k.until("the owner's question's form", func(m deskMsg) bool { return m.Method == "elicitation/create" })
	return r
}

// askPrompt is the main session's message for an ask step: its model
// delegates the step (delegate: spawn), whose owner asks. nodePrompt is
// the one for the main agent's own question (a node).
const (
	askPrompt  = "ASK ME A COLOR"
	nodePrompt = "QUEUE A COLOR QUESTION"
)

// askStepPlan is the plan the main session's model writes for askPrompt:
// one ask step, handed to an owner.
var askStepPlan = "# Plan: colors\n\n" + strings.NewReplacer("<next id>", "1", "<the decision, in a line>", "Pick a color",
	"<what the person must decide>", "Which color?").Replace(plansvc.AskStepForm) + "\n"

// askCmd is the question, as dunctl ask.
const askCmd = `dunctl ask "Which color?" --option red --pros p --cons c --risks none --option blue --pros p --cons c --risks none --recommend red --tldr t --why w --link https://example.invalid/colors`

// askLLM is the sessions' model. An ask step's owner (its prompt says "You
// own an ask") asks (a bash call of dunctl ask, call_ask) and replies to
// its result. The main session, sent askPrompt, writes askStepPlan
// (call_plan); sent nodePrompt, asks (call_ask), its question a node.
// Anything else (a title, a suggestion, a wake) is answered "ok".
type askLLM struct {
	srv *httptest.Server
	mu  sync.Mutex
	got string
	// n is the asker's requests (an owner's, or for nodePrompt the main
	// session's), results those that carried the call's result.
	n, results int
	wakes      []string // the [plan ask] messages that woke a session, each once
}

func newAskLLM(t *testing.T) *askLLM {
	l := &askLLM{}
	l.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role       string          `json:"role"`
				Content    json.RawMessage `json:"content"`
				ToolCallID string          `json:"tool_call_id"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "data: %s\n\n", b)
			w.(http.Flusher).Flush()
		}
		call := func(id, command string) {
			args, _ := json.Marshal(map[string]any{"command": command})
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": id, "type": "function",
				"function": map[string]any{"name": "bash", "arguments": string(args)}}}}}}})
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "tool_calls"}}})
		}
		reply := func(text string) {
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": text}, "finish_reason": "stop"}}})
		}
		results := map[string]string{}
		owner, delegate, node := false, false, false
		for _, m := range req.Messages {
			c := string(m.Content)
			owner = owner || m.Role == "system" && strings.Contains(c, "You own an ask")
			delegate = delegate || m.Role == "user" && strings.Contains(c, askPrompt)
			node = node || m.Role == "user" && strings.Contains(c, nodePrompt)
			if m.Role == "tool" {
				results[m.ToolCallID] = c
			}
		}
		l.mu.Lock()
		if n := len(req.Messages); n > 0 && req.Messages[n-1].Role == "user" && strings.Contains(string(req.Messages[n-1].Content), "[plan ask]") {
			var c string
			if json.Unmarshal(req.Messages[n-1].Content, &c) != nil {
				c = string(req.Messages[n-1].Content)
			}
			if !slices.Contains(l.wakes, c) {
				l.wakes = append(l.wakes, c)
			}
		}
		asker := owner || node && !delegate
		result, answered := results["call_ask"]
		if asker {
			l.n++
			if answered {
				l.got = result
				l.results++
			}
		}
		l.mu.Unlock()
		switch {
		case asker && answered && owner:
			reply("decided")
		case asker && answered:
			reply("thanks")
		case asker:
			call("call_ask", askCmd)
		case delegate && results["call_plan"] != "":
			reply("delegated")
		case delegate:
			call("call_plan", "cat > \"$DUN_PLAN\" <<'PLAN'\n"+askStepPlan+"PLAN")
		default:
			reply("ok")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(l.srv.Close)
	return l
}

// answer is the call's result the asker was sent, and in how many of its
// requests (each request carries the conversation: one turn after the
// answer is one).
func (l *askLLM) answer() (string, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.got, l.results
}

// turns is how many requests the asker was sent.
func (l *askLLM) turns() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.n
}

// woken are the [plan ask] messages that woke a session.
func (l *askLLM) woken() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.wakes)
}

func writeTestFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// configWord is a session_info_update's dund config word, or nil.
func configWord(m deskMsg) *struct {
	Waiting   bool   `json:"waiting"`
	Asking    bool   `json:"asking"`
	Restarted bool   `json:"restarted"`
	Error     string `json:"error"`
} {
	if m.Method != "session/update" {
		return nil
	}
	var p struct {
		Update struct {
			Kind string                     `json:"sessionUpdate"`
			Meta map[string]json.RawMessage `json:"_meta"`
		} `json:"update"`
	}
	if json.Unmarshal(m.Params, &p) != nil || p.Update.Kind != "session_info_update" || p.Update.Meta["dun/config"] == nil {
		return nil
	}
	w := &struct {
		Waiting   bool   `json:"waiting"`
		Asking    bool   `json:"asking"`
		Restarted bool   `json:"restarted"`
		Error     string `json:"error"`
	}{}
	_ = json.Unmarshal(p.Update.Meta["dun/config"], w)
	return w
}

// deskConn is a desk on the gateway's websocket: JSON-RPC both ways.
type deskConn struct {
	t  *testing.T
	ws *websocket.Conn
	id int
}

type deskMsg struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

func dialDesk(t *testing.T, hs *httptest.Server) *deskConn {
	t.Helper()
	u := "ws" + strings.TrimPrefix(hs.URL, "http") + "/a/dun/acp"
	ws, _, err := websocket.DefaultDialer.Dial(u, http.Header{"Authorization": {"Bearer tok"}})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { ws.Close() })
	return &deskConn{t: t, ws: ws}
}

func (k *deskConn) request(method string, params any) int {
	k.t.Helper()
	k.id++
	if err := k.ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": k.id, "method": method, "params": params}); err != nil {
		k.t.Fatal(err)
	}
	return k.id
}

func (k *deskConn) respond(id json.RawMessage, result any) {
	k.t.Helper()
	if err := k.ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}); err != nil {
		k.t.Fatal(err)
	}
}

// call sends a request and waits for its answer, which must not fail.
func (k *deskConn) call(method string, params any) json.RawMessage {
	k.t.Helper()
	id := k.request(method, params)
	m := k.until(method+"'s answer", func(m deskMsg) bool { return m.Method == "" && string(m.ID) == fmt.Sprint(id) })
	if m.Error != nil {
		k.t.Fatalf("%s: %s", method, m.Error)
	}
	return m.Result
}

// until reads until want takes a message, within a minute (an engine's
// start is in it).
func (k *deskConn) until(what string, want func(deskMsg) bool) deskMsg {
	k.t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		_ = k.ws.SetReadDeadline(deadline)
		var m deskMsg
		if err := k.ws.ReadJSON(&m); err != nil {
			k.t.Fatalf("waiting for %s: %v", what, err)
		}
		if want(m) {
			return m
		}
	}
}
