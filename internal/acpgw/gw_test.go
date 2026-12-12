package acpgw

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"
)

const (
	fakeAgentEnv = "ACPGW_FAKE_AGENT"
	fakeLoadEnv  = "ACPGW_FAKE_LOAD"
	// fakeStallEnv makes the fake agent sleep this long before answering
	// initialize, holding a start open (the bound's tests).
	fakeStallEnv = "ACPGW_FAKE_STALL"
)

func TestMain(m *testing.M) {
	if v := os.Getenv(fakeAgentEnv); v != "" {
		if v == "die" {
			if s := os.Getenv(fakeStallEnv); s != "" {
				if d, err := time.ParseDuration(s); err == nil {
					time.Sleep(d) // a start stays open long enough to hold a restore
				}
			}
			os.Exit(2) // before answering initialize
		}
		fakeAgent()
		return
	}
	os.Exit(m.Run())
}

// fakeAgent is an ACP agent on stdio. Prompts: "hello" answers "hi";
// "ask" asks permission first and answers with the option picked; "exit"
// exits mid-turn; "read PATH [LINE LIMIT]" and "write PATH\nCONTENT" call
// fs/read_text_file and fs/write_text_file and answer with what they got
// ("read:CONTENT", "wrote", or "error:MESSAGE"); "locate PATH LINE" sends
// a tool call with that location; "echo TEXT" answers TEXT in pieces;
// "tools" runs a command with long output and edits a file; "term …" and
// "termkill …" use terminal/* (term_test.go); "mcp" and "browse URL" …
// use the MCP servers session/new gave it (browser_test.go). session/load is not supported, so a
// reattach that works was the gateway's; with $ACPGW_FAKE_LOAD it is
// offered, and "1" answers it after replaying one update ("replayed"),
// anything else fails it. A prompt whose first block is the gateway's
// transcript (logs_test.go) is answered "transcript:<it>" first.
func fakeAgent() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 32<<20)
	out := json.NewEncoder(os.Stdout)
	send := func(v map[string]any) { v["jsonrpc"] = "2.0"; fakeOut.Lock(); _ = out.Encode(v); fakeOut.Unlock() }
	update := func(sid, text string) {
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid,
			"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}}}})
	}
	n := 0
	mcpServers := map[string]json.RawMessage{} // by session (browser_test.go's prompts)
	var askedFor struct {
		id  json.RawMessage
		sid string
	}
	var fsFor struct {
		id  json.RawMessage
		sid string
		op  string
	}
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		_ = json.Unmarshal(in.Bytes(), &m)
		var p struct {
			SessionID string `json:"sessionId"`
			Prompt    []struct {
				Text string `json:"text"`
			} `json:"prompt"`
			ClientCapabilities json.RawMessage `json:"clientCapabilities"`
			MCPServers         json.RawMessage `json:"mcpServers"`
		}
		_ = json.Unmarshal(m.Params, &p)
		switch m.Method {
		case "initialize":
			ans := func() {
				send(map[string]any{"id": m.ID, "result": map[string]any{"protocolVersion": 1,
					"agentCapabilities": map[string]any{"loadSession": os.Getenv(fakeLoadEnv) != "", "mcpCapabilities": map[string]any{"http": true}},
					"agentInfo":         map[string]any{"name": "fake"},
					"_meta":             map[string]any{"sawClientCapabilities": p.ClientCapabilities}}})
			}
			if s := os.Getenv(fakeStallEnv); s != "" {
				if d, err := time.ParseDuration(s); err == nil {
					// answer after the stall, from a goroutine: the start stays
					// open while the loop still serves later requests.
					go func() { time.Sleep(d); ans() }()
					continue
				}
			}
			ans()
		case "session/new":
			n++
			mcpServers[fmt.Sprintf("s%d", n)] = p.MCPServers
			send(map[string]any{"id": m.ID, "result": map[string]any{"sessionId": fmt.Sprintf("s%d", n),
				"modes": map[string]any{"currentModeId": "code", "availableModes": []any{map[string]any{"id": "code", "name": "Code"}}}}})
		case "session/load":
			if os.Getenv(fakeLoadEnv) == "1" { // logs_test.go: a replay of one update
				update(p.SessionID, "replayed")
				send(map[string]any{"id": m.ID, "result": map[string]any{
					"modes": map[string]any{"currentModeId": "code", "availableModes": []any{map[string]any{"id": "code", "name": "Code"}}}}})
				break
			}
			send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "no load"}})
		case "session/prompt":
			if len(p.Prompt) > 1 && strings.HasPrefix(p.Prompt[0].Text, "[The earlier conversation") {
				update(p.SessionID, "transcript:"+p.Prompt[0].Text) // logs_test.go
				p.Prompt = p.Prompt[1:]
			}
			text := ""
			if len(p.Prompt) > 0 {
				text = p.Prompt[0].Text
			}
			switch text {
			case "ask":
				askedFor.id, askedFor.sid = m.ID, p.SessionID
				send(map[string]any{"id": 100, "method": "session/request_permission", "params": map[string]any{
					"sessionId": p.SessionID, "toolCall": map[string]any{"toolCallId": "t1"},
					"options": []any{map[string]any{"optionId": "allow", "name": "Allow", "kind": "allow_once"}}}})
			case "exit":
				os.Exit(3)
			case "commands":
				// Slash commands, as an agent publishes them (usually right after session/new).
				send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": p.SessionID,
					"update": map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []any{
						map[string]any{"name": "plan", "description": "Write a plan first", "input": map[string]any{"hint": "what to plan"}},
						map[string]any{"name": "compact", "description": "Fold the conversation"},
						map[string]any{"name": "model", "description": "Pick the model"},
					}}}})
				send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
			default:
				if f := strings.Fields(text); len(f) == 3 && f[0] == "locate" {
					line, _ := strconv.Atoi(f[2])
					send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": p.SessionID,
						"update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "loc1", "title": "Read " + f[1], "kind": "read",
							"status": "completed", "locations": []any{map[string]any{"path": f[1], "line": line}}}}})
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
					break
				}
				if text == "tools" { // a command with long output, then an edit
					out := ""
					for i := 1; i <= 30; i++ {
						out += "ok  \tpkg/" + strconv.Itoa(i) + "\t0.01s\n"
					}
					tc := func(u map[string]any) {
						send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": p.SessionID, "update": u}})
					}
					tc(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "run1", "title": "Run the tests", "kind": "execute", "status": "in_progress",
						"rawInput": map[string]any{"command": "go test ./..."}})
					tc(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "run1", "status": "completed",
						"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": out}}}})
					old := "package a\n\nfunc A() int {\n\treturn 1\n}\n"
					tc(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "ed1", "title": "Edit a.go", "kind": "edit", "status": "completed",
						"locations": []any{map[string]any{"path": "src/a.go", "line": 4}},
						"content": []any{map[string]any{"type": "diff", "path": "src/a.go", "oldText": old,
							"newText": "package a\n\n// A answers.\nfunc A() int {\n\treturn 2\n}\n"}}})
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
					break
				}
				if rest, ok := strings.CutPrefix(text, "echo "); ok {
					for r := []rune(rest); len(r) > 0; { // in pieces, as a model streams
						n := min(len(r), 40)
						update(p.SessionID, string(r[:n]))
						r = r[n:]
					}
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
					break
				}
				if op, rest, ok := strings.Cut(text, " "); ok && (op == "read" || op == "write") {
					fsFor.id, fsFor.sid, fsFor.op = m.ID, p.SessionID, op
					params := map[string]any{"sessionId": p.SessionID}
					if op == "read" {
						f := strings.Fields(rest)
						params["path"] = f[0]
						if len(f) == 3 {
							l, _ := strconv.Atoi(f[1])
							n, _ := strconv.Atoi(f[2])
							params["line"], params["limit"] = l, n
						}
					} else {
						path, content, _ := strings.Cut(rest, "\n")
						params["path"], params["content"] = path, content
					}
					send(map[string]any{"id": 200, "method": "fs/" + op + "_text_file", "params": params})
					break
				}
				if fakeTerm(send, m.ID, p.SessionID, text) { // term_test.go
					break
				}
				if reply, ok := fakeMCPPrompt(text, mcpServers[p.SessionID]); ok {
					update(p.SessionID, reply)
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
					break
				}
				update(p.SessionID, "hi")
				send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
			}
		case "":
			fakeAnswer(m.ID, in.Bytes()) // term_test.go
			if string(m.ID) == "200" {
				var e struct {
					Error *struct {
						Message string `json:"message"`
					} `json:"error"`
					Result *struct {
						Content string `json:"content"`
					} `json:"result"`
				}
				_ = json.Unmarshal(in.Bytes(), &e)
				switch {
				case e.Error != nil:
					update(fsFor.sid, "error:"+e.Error.Message)
				case fsFor.op == "read" && e.Result != nil:
					update(fsFor.sid, "read:"+e.Result.Content)
				default:
					update(fsFor.sid, "wrote")
				}
				send(map[string]any{"id": fsFor.id, "result": map[string]any{"stopReason": "end_turn"}})
			}
			if string(m.ID) == "100" {
				var r struct {
					Outcome struct {
						OptionID string `json:"optionId"`
					} `json:"outcome"`
				}
				_ = json.Unmarshal(m.Result, &r)
				update(askedFor.sid, "answer:"+r.Outcome.OptionID)
				send(map[string]any{"id": askedFor.id, "result": map[string]any{"stopReason": "end_turn"}})
			}
		}
	}
}

func newTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Env: map[string]string{fakeAgentEnv: "1"}}}}
	s := NewServer(cfg, "tok", t.Logf)
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	return s, hs
}

type desk struct {
	t  *testing.T
	ws *websocket.Conn
	id int
}

func dial(t *testing.T, hs *httptest.Server) *desk {
	t.Helper()
	u := "ws" + strings.TrimPrefix(hs.URL, "http") + "/a/fake/acp"
	ws, resp, err := websocket.DefaultDialer.Dial(u, http.Header{"Authorization": {"Bearer tok"}})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if resp.Header.Get("Acp-Connection-Id") == "" {
		t.Error("no Acp-Connection-Id")
	}
	d := &desk{t: t, ws: ws}
	t.Cleanup(func() { ws.Close() })
	return d
}

func (d *desk) request(method string, params any) int {
	d.id++
	if err := d.ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": d.id, "method": method, "params": params}); err != nil {
		d.t.Fatal(err)
	}
	return d.id
}

func (d *desk) respond(id json.RawMessage, result any) {
	if err := d.ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}); err != nil {
		d.t.Fatal(err)
	}
}

type got struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

func (d *desk) next() got {
	d.t.Helper()
	_ = d.ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	var g got
	if err := d.ws.ReadJSON(&g); err != nil {
		d.t.Fatalf("read: %v", err)
	}
	return g
}

// until reads until want matches, returning what it read on the way.
func (d *desk) until(what string, want func(got) bool) (got, []got) {
	d.t.Helper()
	var seen []got
	for i := 0; i < 50; i++ {
		g := d.next()
		if want(g) {
			return g, seen
		}
		seen = append(seen, g)
	}
	d.t.Fatalf("no %s in %d messages", what, len(seen))
	return got{}, nil
}

func isResponse(id int) func(got) bool {
	return func(g got) bool { return g.Method == "" && string(g.ID) == fmt.Sprint(id) }
}

func isMethod(m string) func(got) bool { return func(g got) bool { return g.Method == m } }

func (d *desk) init() json.RawMessage {
	id := d.request("initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": true, "writeTextFile": true}, "terminal": true}})
	g, _ := d.until("initialize answer", isResponse(id))
	if g.Error != nil {
		d.t.Fatalf("initialize: %s", g.Error)
	}
	return g.Result
}

func (d *desk) newSession() string { return d.newSessionIn("/tmp") }

func (d *desk) newSessionIn(cwd string) string {
	id := d.request("session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}})
	g, _ := d.until("session/new answer", isResponse(id))
	var r struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(g.Result, &r)
	if r.SessionID == "" {
		d.t.Fatalf("session/new: %s %s", g.Result, g.Error)
	}
	return r.SessionID
}

func prompt(sid, text string) map[string]any {
	return map[string]any{"sessionId": sid, "prompt": []any{map[string]any{"type": "text", "text": text}}}
}

func chunkText(g got) string {
	var p struct {
		Update struct {
			SessionUpdate string `json:"sessionUpdate"`
			Content       struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	}
	_ = json.Unmarshal(g.Params, &p)
	return p.Update.SessionUpdate + ":" + p.Update.Content.Text
}

func TestGate(t *testing.T) {
	_, hs := newTestServer(t)
	u := "ws" + strings.TrimPrefix(hs.URL, "http") + "/a/fake/acp"
	if _, resp, err := websocket.DefaultDialer.Dial(u, nil); err == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: %v %v", err, resp)
	}
	h := http.Header{"Authorization": {"Bearer tok"}, "Origin": {"http://evil.example"}}
	if _, resp, err := websocket.DefaultDialer.Dial(u, h); err == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("another origin: %v %v", err, resp)
	}
	dl := websocket.Dialer{Subprotocols: []string{TokenProtocolPrefix + "tok"}}
	ws, resp, err := dl.Dial(u, http.Header{"Origin": {hs.URL}})
	if err != nil {
		t.Fatalf("token in the subprotocol, same origin: %v", err)
	}
	ws.Close()
	if resp.Header.Get("Sec-WebSocket-Protocol") != TokenProtocolPrefix+"tok" {
		t.Errorf("subprotocol not answered: %q", resp.Header.Get("Sec-WebSocket-Protocol"))
	}
	if r, err := http.Get(hs.URL + "/agents"); err != nil || r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/agents without a token: %v %v", err, r)
	}
}

func TestInitializeFirst(t *testing.T) {
	_, hs := newTestServer(t)
	d := dial(t, hs)
	id := d.request("session/new", map[string]any{"cwd": "/"})
	if g := d.next(); string(g.ID) != fmt.Sprint(id) || g.Error == nil {
		t.Fatalf("before initialize: %+v", g)
	}
}

func TestPrompt(t *testing.T) {
	_, hs := newTestServer(t)
	d := dial(t, hs)
	res := string(d.init())
	if !strings.Contains(res, `"loadSession":true`) {
		t.Errorf("loadSession not offered: %s", res)
	}
	if !strings.Contains(res, `"terminal":true`) || !strings.Contains(res, `"readTextFile":true`) || !strings.Contains(res, `"writeTextFile":true`) {
		t.Errorf("the agent was not offered files and terminals: %s", res)
	}
	sid := d.newSession()
	id := d.request("session/prompt", prompt(sid, "hello"))
	g, seen := d.until("prompt answer", isResponse(id))
	if !strings.Contains(string(g.Result), "end_turn") {
		t.Fatalf("prompt: %s %s", g.Result, g.Error)
	}
	if len(seen) != 1 || chunkText(seen[0]) != "agent_message_chunk:hi" {
		t.Fatalf("updates: %+v", seen)
	}
}

// A desk that goes away mid-question; another reattaches with session/load
// (which the fake agent cannot do), gets the conversation and the question,
// and answers it.
func TestReattach(t *testing.T) {
	_, hs := newTestServer(t)
	d1 := dial(t, hs)
	d1.init()
	sid := d1.newSession()
	d1.request("session/prompt", prompt(sid, "ask"))
	d1.until("the question", isMethod("session/request_permission"))
	d1.ws.Close()

	d2 := dial(t, hs)
	d2.init()
	id := d2.request("session/load", map[string]any{"sessionId": sid, "cwd": "/tmp", "mcpServers": []any{}})
	g, seen := d2.until("session/load answer", isResponse(id))
	if g.Error != nil || !strings.Contains(string(g.Result), `"currentModeId":"code"`) {
		t.Fatalf("session/load: %s %s", g.Result, g.Error)
	}
	if len(seen) != 2 || chunkText(seen[0]) != "user_message_chunk:ask" || seen[1].Method != notePromptStarted {
		t.Fatalf("replay: %+v", seen)
	}
	q, _ := d2.until("the question again", isMethod("session/request_permission"))
	d2.respond(q.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}})
	c, _ := d2.until("the answer", isMethod("session/update"))
	if chunkText(c) != "agent_message_chunk:answer:allow" {
		t.Fatalf("after the answer: %s", c.Params)
	}
	done, _ := d2.until("the turn's end", isMethod(notePromptDone))
	if !strings.Contains(string(done.Params), "end_turn") {
		t.Fatalf("prompt_done: %s", done.Params)
	}
}

// TestApprovalOnAnotherDeviceCompletesOverTheOpaqueFlow is the composition
// test the spec "Approve on another device" names: given a pending approval
// on one desk, a second device answers it and the approval completes — the
// turn resumes where it stopped, on the desk that asked. The absence case:
// while nobody has answered, the approval stays pending (nothing completes),
// and a device outside the session is not offered it and cannot complete it.
// The flow driven is the gateway's cross-desk answering; the spec's "OPAQUE
// flow" wording was re-pointed by the PM (no OPAQUE design exists on main):
// the gateway re-offers a pending question to another desk when the one it
// was sent to is gone, which is the shape TestReattach and TestRelayACP drive.
func TestApprovalOnAnotherDeviceCompletesOverTheOpaqueFlow(t *testing.T) {
	_, hs := newTestServer(t)
	d1 := dial(t, hs)
	d1.init()
	sid := d1.newSession()
	d1.request("session/prompt", prompt(sid, "ask"))
	d1.until("the pending approval", isMethod("session/request_permission"))
	d1.ws.Close() // the desk it was sent to is gone; another device must finish it

	// A second device attaches to the session and is shown the pending approval.
	d2 := dial(t, hs)
	d2.init()
	id := d2.request("session/load", map[string]any{"sessionId": sid, "cwd": "/tmp", "mcpServers": []any{}})
	if g, _ := d2.until("session/load answer", isResponse(id)); g.Error != nil {
		t.Fatalf("session/load: %s %s", g.Result, g.Error)
	}
	q, _ := d2.until("the pending approval again", isMethod("session/request_permission"))

	// A device outside the session: not offered the question, cannot answer it.
	d3 := dial(t, hs)
	d3.init()
	noMore(t, d3, "the question")

	// Unanswered, the approval stays pending: nothing further arrives. A
	// fresh dial loads the session and watches; no completion reaches it. The
	// window runs on this dial because it is never read again: a gorilla read
	// deadline poisons a connection for every later read.
	d4 := dial(t, hs)
	d4.init()
	loadID := d4.request("session/load", map[string]any{"sessionId": sid, "cwd": "/tmp", "mcpServers": []any{}})
	if g, _ := d4.until("session/load answer", isResponse(loadID)); g.Error != nil {
		t.Fatalf("session/load: %s %s", g.Result, g.Error)
	}
	noMore(t, d4, "completion")

	// Another device approves; the turn completes where it stopped.
	d2.respond(q.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}})
	c, _ := d2.until("the answer", isMethod("session/update"))
	if chunkText(c) != "agent_message_chunk:answer:allow" {
		t.Fatalf("after the answer: %s", c.Params)
	}
	done, _ := d2.until("the turn's end", isMethod(notePromptDone))
	if !strings.Contains(string(done.Params), "end_turn") {
		t.Fatalf("prompt_done: %s", done.Params)
	}
}

// noMore asserts nothing more arrives from the desk within a short window.
// The window corrupts the desk's connection — gorilla keeps a failed read's
// error and every later read returns it — so it must only run on a desk that
// is never read again after this.
func noMore(t *testing.T, d *desk, what string) {
	t.Helper()
	_ = d.ws.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	defer d.ws.SetReadDeadline(time.Time{})
	var g got
	if err := d.ws.ReadJSON(&g); err == nil {
		t.Fatalf("%s: %s arrived while the approval was pending: %+v", what, g.Method, g)
	}
}

// Two desks on one session: the other sees the prompt, the updates and the
// turn's end; the one that prompted gets the response.
func TestTwoDesks(t *testing.T) {
	_, hs := newTestServer(t)
	d1, d2 := dial(t, hs), dial(t, hs)
	d1.init()
	d2.init()
	sid := d1.newSession()
	lid := d2.request("session/load", map[string]any{"sessionId": sid, "cwd": "/tmp", "mcpServers": []any{}})
	d2.until("session/load answer", isResponse(lid))
	id := d1.request("session/prompt", prompt(sid, "hello"))
	d1.until("prompt answer", isResponse(id))
	_, seen := d2.until("the turn's end", isMethod(notePromptDone))
	var texts []string
	for _, g := range seen {
		texts = append(texts, g.Method+" "+chunkText(g))
	}
	want := "session/update user_message_chunk:hello|" + notePromptStarted + " :|session/update agent_message_chunk:hi"
	if strings.Join(texts, "|") != want {
		t.Fatalf("the other desk saw\n%s\nwant\n%s", strings.Join(texts, "|"), want)
	}
}

func TestAgentExit(t *testing.T) {
	s, hs := newTestServer(t)
	d := dial(t, hs)
	d.init()
	sid := d.newSession()
	id := d.request("session/prompt", prompt(sid, "exit"))
	g, _ := d.until("prompt answer", isResponse(id))
	if g.Error == nil {
		t.Fatalf("a prompt the agent died on: %s", g.Result)
	}
	d.until("agent_exited", isMethod(noteAgentExited))
	// The next initialize starts it again.
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.agents["fake"].mu.Lock()
		gone := s.agents["fake"].proc == nil
		s.agents["fake"].mu.Unlock()
		if gone || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	d2 := dial(t, hs)
	d2.init()
	d2.newSession()
}

func TestAgentsList(t *testing.T) {
	_, hs := newTestServer(t)
	req, _ := http.NewRequest("GET", hs.URL+"/agents", nil)
	req.Header.Set("Authorization", "Bearer tok")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var out struct {
		RFDRevision string      `json:"rfdRevision"`
		Agents      []AgentInfo `json:"agents"`
	}
	if err := json.NewDecoder(r.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.RFDRevision != RFDRevision || len(out.Agents) != 1 || out.Agents[0].Name != "fake" || out.Agents[0].Running {
		t.Fatalf("/agents: %+v", out)
	}
}

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/agents.json"
	if c, err := LoadConfig(p); err != nil || len(c.Agents) != 0 {
		t.Fatalf("missing file: %v %v", c, err)
	}
	_ = os.WriteFile(p, []byte(`{"agent_servers":{"dun":{"command":"dun","args":["acp"]},"bad name":{"command":"x"}}}`), 0o600)
	if _, err := LoadConfig(p); err == nil || !strings.Contains(err.Error(), "bad name") {
		t.Fatalf("a bad name: %v", err)
	}
	_ = os.WriteFile(p, []byte(`{"agent_servers":{"dun":{"command":"dun","args":["acp"]}}}`), 0o600)
	c, err := LoadConfig(p)
	if err != nil || c.Agents["dun"].Args[0] != "acp" {
		t.Fatalf("%v %v", c, err)
	}
	tok, err := LoadOrCreateToken(dir)
	if err != nil || len(tok) < 40 {
		t.Fatalf("token: %q %v", tok, err)
	}
	if again, _ := LoadOrCreateToken(dir); again != tok {
		t.Fatal("the token changed")
	}
	if fi, _ := os.Stat(dir + "/token"); fi.Mode().Perm() != 0o600 {
		t.Fatalf("token mode %v", fi.Mode())
	}
}

func TestAgentDiesAtStart(t *testing.T) {
	exe, _ := os.Executable()
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Env: map[string]string{fakeAgentEnv: "die"}}}}, "tok", t.Logf)
	hs := httptest.NewServer(s)
	defer func() { hs.Close(); s.Close() }()
	for i := 0; i < 2; i++ { // and again: a failed start is tried afresh
		d := dial(t, hs)
		id := d.request("initialize", map[string]any{"protocolVersion": 1})
		g, _ := d.until("initialize answer", isResponse(id))
		if g.Error == nil || !strings.Contains(string(g.Error), "exited") {
			t.Fatalf("try %d: %s %s", i, g.Result, g.Error)
		}
	}
}

// TestRealAgent runs a real agent behind the gateway: initialize and
// session/new, no prompt. Off unless $ACPGW_REAL_AGENT names its command,
// e.g. ACPGW_REAL_AGENT="dun acp". dun acp starts a dund that outlives the
// test, under $DUN_HOME: set it to a scratch home and stop that dund after.
func TestRealAgent(t *testing.T) {
	line := os.Getenv("ACPGW_REAL_AGENT")
	if line == "" {
		t.Skip("set ACPGW_REAL_AGENT to an agent command line, e.g. \"dun acp\"")
	}
	f := strings.Fields(line)
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: f[0], Args: f[1:]}}}, "tok", t.Logf)
	hs := httptest.NewServer(s)
	defer func() { hs.Close(); s.Close() }()
	d := dial(t, hs)
	res := d.init()
	t.Logf("initialize: %.600s", res)
	cwd := t.TempDir()
	id := d.request("session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}})
	g, seen := d.until("session/new answer", isResponse(id))
	if g.Error != nil {
		t.Fatalf("session/new: %s", g.Error)
	}
	t.Logf("session/new: %.400s (%d notifications before it)", g.Result, len(seen))
}

func TestLoginDesksAndFiles(t *testing.T) {
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	s.Desk = fstest.MapFS{"index.html": {Data: []byte("<desk>")}, "assets/a.js": {Data: []byte("js")}}
	get := func(path string, cookie *http.Cookie) (int, string) {
		req, _ := http.NewRequest("GET", hs.URL+path, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	if c, b := get("/some/route", nil); c != 200 || b != "<desk>" {
		t.Fatalf("a desk route: %d %q", c, b)
	}
	if c, b := get("/assets/a.js", nil); c != 200 || b != "js" {
		t.Fatalf("an asset: %d %q", c, b)
	}
	if r, _ := http.Post(hs.URL+"/login", "text/plain", strings.NewReader("nope")); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a wrong token: %d", r.StatusCode)
	}
	r, err := http.Post(hs.URL+"/login", "application/x-www-form-urlencoded", strings.NewReader("token=tok"))
	if err != nil || r.StatusCode != http.StatusNoContent || len(r.Cookies()) != 1 || !r.Cookies()[0].HttpOnly {
		t.Fatalf("login: %v %+v", err, r)
	}
	ck := r.Cookies()[0]
	if c, _ := get("/desks", nil); c != http.StatusUnauthorized {
		t.Fatalf("/desks without the cookie: %d", c)
	}
	req, _ := http.NewRequest("PUT", hs.URL+"/desks/Main", strings.NewReader(`{"tree":1}`))
	req.AddCookie(ck)
	if r, err := http.DefaultClient.Do(req); err != nil || r.StatusCode != http.StatusNoContent {
		t.Fatalf("put: %v %+v", err, r)
	}
	if c, b := get("/desks/Main", ck); c != 200 || b != `{"tree":1}` {
		t.Fatalf("get: %d %q", c, b)
	}
	if c, b := get("/desks", ck); c != 200 || strings.TrimSpace(b) != `["Main"]` {
		t.Fatalf("list: %d %q", c, b)
	}
	if c, _ := get("/desks/..%2Fx", ck); c != http.StatusBadRequest {
		t.Fatalf("a bad name: %d", c)
	}
}

// ---- the bound on starting engine processes (agent.go startBound) ----

// capPeer is a desk's peer that only collects what the gateway sends it.
type capPeer struct {
	mu   sync.Mutex
	sent []got
}

func (p *capPeer) send(m msg) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b, _ := json.Marshal(m)
	var g got
	_ = json.Unmarshal(b, &g)
	p.sent = append(p.sent, g)
}

// notes lists the session ids of the restore notes it got, in order.
func (p *capPeer) notes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var sids []string
	for _, g := range p.sent {
		if g.Method == noteSessionRestored {
			sids = append(sids, sidOf(g))
		}
	}
	return sids
}

func (p *capPeer) len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.sent)
}

func loadMsg(id int, sid, cwd string) msg {
	m := msg{"jsonrpc": rawString("2.0"), "id": rawString(fmt.Sprint(id)), "method": rawString("session/load")}
	m["params"], _ = json.Marshal(map[string]any{"sessionId": sid, "cwd": cwd, "mcpServers": []any{}})
	return m
}

func sessionNewMsg(id int, cwd string) msg {
	m := msg{"jsonrpc": rawString("2.0"), "id": rawString(fmt.Sprint(id)), "method": rawString("session/new")}
	m["params"], _ = json.Marshal(map[string]any{"cwd": cwd, "mcpServers": []any{}})
	return m
}

// loggedHome starts a gateway, makes and prompts the given sessions so
// their logs are on disk, and stops it — the state a restart finds.
func loggedHome(t *testing.T, cwd string, n int) (string, []string) {
	t.Helper()
	home := t.TempDir()
	g := newHomeServer(t, home, nil)
	d := dial(t, g.hs)
	d.init()
	var sids []string
	for i := 0; i < n; i++ {
		sid := d.newSessionIn(cwd)
		d.promptAll(sid, "hello")
		sids = append(sids, sid)
	}
	g.stop()
	return home, sids
}

// startingServer starts a gateway over home with the fake agent's
// initialize stalled, and a desk whose initialize holds a start open.
func startingServer(t *testing.T, home, stall string) (*homeServer, *Agent, *desk, int) {
	t.Helper()
	g := newHomeServer(t, home, map[string]string{fakeStallEnv: stall})
	a := g.s.agents["fake"]
	d := dial(t, g.hs)
	initID := d.request("initialize", map[string]any{"protocolVersion": 1})
	waitFor(t, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.proc != nil && a.initRes == nil
	}, "the agent to be starting")
	return g, a, d, initID
}

// A session/load arriving while the agent's starting processes are at the
// bound is held: no engine process is started for it, and it waits, in
// arrival order, for one to settle.
func TestRestoreQueuesWhenStartingProcessesAtBound(t *testing.T) {
	cwd := t.TempDir()
	home, sids := loggedHome(t, cwd, 2)
	old := startBound
	startBound = 1
	t.Cleanup(func() { startBound = old })

	g, a, d, initID := startingServer(t, home, "2s")
	defer g.stop()
	proc := func() *process {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.proc
	}
	p0 := proc()

	p := &capPeer{}
	a.fromClient(p, loadMsg(1, sids[0], cwd))

	a.mu.Lock()
	held := len(a.startQ)
	a.mu.Unlock()
	if held != 1 {
		t.Fatalf("the restore: %d held, want 1", held)
	}
	if p.len() != 0 {
		t.Fatalf("the held desk got %d messages, want none", p.len())
	}
	if proc() != p0 {
		t.Fatal("a second process started for the held restore")
	}

	// A second one queues behind the first, in arrival order.
	a.fromClient(p, loadMsg(2, sids[1], cwd))
	a.mu.Lock()
	held, head := len(a.startQ), string(a.startQ[0].m["params"])
	a.mu.Unlock()
	if held != 2 || !strings.Contains(head, sids[0]) {
		t.Fatalf("the queue: %d held, head %s, want 2 with %s first", held, head, sids[0])
	}

	// The start settles: both restores run, in arrival order.
	if r, _ := d.until("initialize answer", isResponse(initID)); r.Error != nil {
		t.Fatalf("initialize: %s", r.Error)
	}
	waitFor(t, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return len(a.startQ) == 0
	}, "the held restores to run")
	waitFor(t, func() bool { return len(p.notes()) == 2 }, "the restore notes")
	if n := p.notes(); n[0] != sids[0] {
		t.Fatalf("the first note: %s, want %s", n[0], sids[0])
	}
}

// When one of the agent's starting processes settles initialize —
// successfully or with an error — the next queued request is admitted, in
// arrival order.
func TestSettledStartAdmitsNextQueuedInOrder(t *testing.T) {
	cwd := t.TempDir()
	home, sids := loggedHome(t, cwd, 2)
	old := startBound
	startBound = 1
	t.Cleanup(func() { startBound = old })

	g, a, d, initID := startingServer(t, home, "2s")
	defer g.stop()
	p := &capPeer{}
	a.fromClient(p, loadMsg(1, sids[0], cwd))
	a.fromClient(p, loadMsg(2, sids[1], cwd))

	// The start settles successfully: the queue admits both, in order.
	if r, _ := d.until("initialize answer", isResponse(initID)); r.Error != nil {
		t.Fatalf("initialize: %s", r.Error)
	}
	waitFor(t, func() bool { return len(p.notes()) == 2 }, "the restore notes")
	if n := p.notes(); n[0] != sids[0] || n[1] != sids[1] {
		t.Fatalf("the notes: %q, want %q", n, sids)
	}
	a.mu.Lock()
	q := len(a.startQ)
	a.mu.Unlock()
	if q != 0 {
		t.Fatalf("%d still held, want none", q)
	}

	// And a start that settles with an error admits the next too: the
	// held restore is answered, not swallowed.
	g2 := newHomeServer(t, home, map[string]string{fakeAgentEnv: "die", fakeStallEnv: "1s"})
	a2 := g2.s.agents["fake"]
	defer g2.stop()
	d2 := dial(t, g2.hs)
	initID2 := d2.request("initialize", map[string]any{"protocolVersion": 1})
	waitFor(t, func() bool {
		a2.mu.Lock()
		defer a2.mu.Unlock()
		return a2.proc != nil && a2.initRes == nil
	}, "the agent to be starting")
	p2 := &capPeer{}
	a2.fromClient(p2, loadMsg(1, sids[0], cwd))
	if r, _ := d2.until("initialize answer", isResponse(initID2)); r.Error == nil {
		t.Fatal("initialize should fail when the agent dies")
	}
	waitFor(t, func() bool { return p2.len() > 0 }, "the held restore to be answered")
	if g := p2.sent[0]; g.Method != "" || g.Error == nil {
		t.Fatalf("the held restore's answer: %+v, want an error", g)
	}
}

// session/new is never held behind the bound: it starts no engine, so it
// goes to the agent — even with the bound already taken by a starting
// process.
func TestSessionNewBypassesTheBound(t *testing.T) {
	cwd := t.TempDir()
	home := t.TempDir()
	old := startBound
	startBound = 1
	t.Cleanup(func() { startBound = old })

	g, a, _, _ := startingServer(t, home, "2s")
	defer g.stop()

	p := &capPeer{}
	a.mu.Lock()
	a.peers[p] = true // answered() sends a desk its answer only to a known peer
	a.mu.Unlock()
	a.fromClient(p, sessionNewMsg(1, cwd))
	waitFor(t, func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, x := range p.sent {
			if x.Method == "" {
				return true
			}
		}
		return false
	}, "the session/new answer")
	p.mu.Lock()
	defer p.mu.Unlock()
	var sid string
	for _, x := range p.sent {
		if x.Method == "" {
			var r struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(x.Result, &r)
			sid = r.SessionID
		}
	}
	if sid == "" {
		t.Fatalf("session/new answered with no sessionId: %+v", p.sent)
	}
	// And it did not wait: the start is still open and the queue is empty.
	a.mu.Lock()
	starting := a.startingLocked()
	q := len(a.startQ)
	a.mu.Unlock()
	if starting != 1 || q != 0 {
		t.Fatalf("starting %d, queue %d: want the start still open and nothing held", starting, q)
	}
}

// Two desks and a script's session/loads exceed the bound for one agent:
// at most that many processes are started, and every further request is
// queued — per agent, so other agents are unaffected.
func TestBoundIsPerAgentAcrossClients(t *testing.T) {
	cwd := t.TempDir()
	home, sids := loggedHome(t, cwd, 2)
	old := startBound
	startBound = 1
	t.Cleanup(func() { startBound = old })

	g, a, d, initID := startingServer(t, home, "2s")
	defer g.stop()
	proc := func() *process {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.proc
	}
	p0 := proc()

	// Two desks' requests, for sessions the gateway does not hold.
	p1, p2 := &capPeer{}, &capPeer{}
	a.fromClient(p1, loadMsg(1, sids[0], cwd))
	a.fromClient(p2, loadMsg(2, sids[1], cwd))

	a.mu.Lock()
	q, starting := len(a.startQ), a.startingLocked()
	a.mu.Unlock()
	if starting > startBound {
		t.Fatalf("starting processes: %d, want at most %d", starting, startBound)
	}
	if q != 2 {
		t.Fatalf("the queue: %d held, want 2", q)
	}
	if p1.len()+p2.len() != 0 {
		t.Fatalf("the desks got %d and %d messages, want none", p1.len(), p2.len())
	}
	if proc() != p0 {
		t.Fatal("more than one process started past the bound")
	}

	// The start settles: both are admitted, each to its own desk.
	if r, _ := d.until("initialize answer", isResponse(initID)); r.Error != nil {
		t.Fatalf("initialize: %s", r.Error)
	}
	waitFor(t, func() bool { return len(p1.notes()) == 1 && len(p2.notes()) == 1 }, "both desks' notes")
	if p1.notes()[0] != sids[0] || p2.notes()[0] != sids[1] {
		t.Fatalf("the notes: %q and %q, want %q and %q", p1.notes(), p2.notes(), sids[0], sids[1])
	}
}
