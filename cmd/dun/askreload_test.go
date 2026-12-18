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

// Carl 2026-12-18: "It seems like wait idle interrupts asks?" A config
// edit restarted an engine whose turn waited on the person's question;
// through the gateway the question the desk showed went away under them.
// The whole path as the desk sees it: a real dund, its engine (this
// tree's dun) on a fake model that asks (dunctl ask, which dun runs as
// ask_user, replayable), `dun acp` behind the
// gateway, and a desk on the gateway's websocket that advertises forms as
// the desk does. With the question open, config.json changes: the session
// is told it waits, its engine is not restarted, and the form stays open.
// The desk answers; the answer is ask_user's result in the model's next
// request, the turn ends, and only then does the engine restart.
func TestConfigEditWaitsForTheDesksAnswer(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dund, an engine and a bridge")
	}
	t.Parallel() // its own processes and env

	llm := newAskLLM(t)
	// Its engines are this tree's dun too (the script, not the test
	// binary, is named dun: dund would look on PATH).
	d := startCrossDund(t, testDun(t), llm.srv.URL, "--dun", testDun(t))
	cfg := filepath.Join(d.home, "config.json")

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

	// The edit, with the question open.
	writeTestFile(t, cfg, `{"retry_5xx_attempts": 3}`)
	cm := k.until("dund's word on the edit", func(m deskMsg) bool { return configWord(m) != nil })
	if w := configWord(cm); !w.Waiting || !w.Asking || w.Restarted {
		t.Fatalf("on the edit with a question open: %s; want it to wait", cm.Params)
	}

	// The answer, on the form the desk was shown.
	k.respond(form.ID, map[string]any{"action": "accept", "content": map[string]any{"answer": "red"}})
	var seen []deskMsg
	done := k.until("the turn's end", func(m deskMsg) bool {
		seen = append(seen, m)
		return m.Method == "" && string(m.ID) == fmt.Sprint(turn)
	})
	if done.Error != nil {
		t.Fatalf("the turn failed: %s", done.Error)
	}
	if got := llm.answer(); !strings.Contains(got, "red") {
		t.Fatalf("ask_user's result the model got: %q; want the desk's answer", got)
	}
	for _, m := range seen {
		// Before 2026-12-18 the engine restarted under the question: the
		// new one asked it again (a second form, "Question 2"), withdrawn
		// ($/cancel_request) as the first one's answer went in.
		if m.Method == "$/cancel_request" || m.Method == "elicitation/create" || strings.Contains(string(m.Params), `"ended":"turn"`) {
			t.Fatalf("the question was asked again or ended under the person: %s %s", m.Method, m.Params)
		}
	}
	// Answered and idle: now it restarts on the edit.
	k.until("the restart after the answer", func(m deskMsg) bool { w := configWord(m); return w != nil && w.Restarted })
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
		switch {
		case asked && result != "":
			l.mu.Lock()
			l.got = result
			l.mu.Unlock()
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

func (l *askLLM) answer() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.got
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
