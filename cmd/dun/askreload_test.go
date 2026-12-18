package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/dun/internal/acpgw"
)

// A config edit with the person's question open (Carl 2026-12-18, after
// "It seems like wait idle interrupts asks?": "open proposals and
// toolcalls should be reimported and the model should not continue, and
// continues when the virtual toolcall resume finishes"). The whole path as
// the desk sees it: a real dund, its engine (this tree's dun) on a fake
// model that asks (dunctl ask, which dun runs as ask_user, replayable),
// `dun acp` behind the gateway, and a desk on the gateway's websocket that
// advertises forms as the desk does. With the form open, config.json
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
			r := newReloadRig(t)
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
			done := r.k.until("the turn's end", func(m deskMsg) bool {
				keep(m)
				return m.Method == "" && string(m.ID) == fmt.Sprint(r.turn)
			})
			if done.Error != nil {
				t.Fatalf("the turn failed: %s", done.Error)
			}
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

// reloadRig is the end-to-end rig: dund, the gateway, a desk, and a turn
// whose question's form the desk has open.
type reloadRig struct {
	llm  *askLLM
	cfg  string // dund's config.json
	k    *deskConn
	turn int     // the prompt's request id
	form deskMsg // the question's form
}

func newReloadRig(t *testing.T) *reloadRig {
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
	res := k.call("session/new", map[string]any{"cwd": t.TempDir(), "mcpServers": []any{}})
	var ns struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(res, &ns)
	if ns.SessionID == "" {
		t.Fatalf("session/new: %s", res)
	}
	turn := k.request("session/prompt", map[string]any{"sessionId": ns.SessionID,
		"prompt": []any{map[string]any{"type": "text", "text": askPrompt}}})
	form := k.until("the question's form", func(m deskMsg) bool { return m.Method == "elicitation/create" })
	return &reloadRig{llm: llm, cfg: filepath.Join(d.home, "config.json"), k: k, turn: turn, form: form}
}

// askPrompt is the message the fake model answers with an ask_user call.
const askPrompt = "ASK ME A COLOR"

// askLLM is a model that answers askPrompt's turn with a question (a bash
// call of dunctl ask), and its result with a short reply; anything else (a title, a
// suggestion) with "ok". It keeps the result it was sent.
type askLLM struct {
	srv *httptest.Server
	mu  sync.Mutex
	got string
	// n is the turn's requests (those with askPrompt), results those that
	// carried the call's result.
	n, results int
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
		result, asked := "", false
		for _, m := range req.Messages {
			if m.Role == "user" && strings.Contains(string(m.Content), askPrompt) {
				asked = true
			}
			if m.Role == "tool" && m.ToolCallID == "call_ask" {
				result = string(m.Content)
			}
		}
		l.mu.Lock()
		if asked {
			l.n++
		}
		if asked && result != "" {
			l.got = result
			l.results++
		}
		l.mu.Unlock()
		switch {
		case asked && result != "":
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "thanks"}, "finish_reason": "stop"}}})
		case asked:
			// The model's tools here are bash, read and write: its question
			// is dunctl ask, which dun runs in process, replayable as ask_user.
			args, _ := json.Marshal(map[string]any{"command": `dunctl ask "Which color?" --option red --pros p --cons c --risks none --option blue --pros p --cons c --risks none --recommend red --tldr t --why w --link https://example.invalid/colors`})
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": "call_ask", "type": "function",
				"function": map[string]any{"name": "bash", "arguments": string(args)}}}}}}})
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "tool_calls"}}})
		default:
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "ok"}, "finish_reason": "stop"}}})
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(l.srv.Close)
	return l
}

// answer is the call's result the model was sent, and in how many of its
// requests (each request carries the conversation: one turn after the
// answer is one).
func (l *askLLM) answer() (string, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.got, l.results
}

// turns is how many requests of the turn the model was sent.
func (l *askLLM) turns() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.n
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
