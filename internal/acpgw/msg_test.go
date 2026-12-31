package acpgw

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/std/testwait"
)

// msgFromOf is the sender mark on a logged user_message_chunk, if any.
func msgFromOf(m msg) (msgFrom, string, bool) {
	var p struct {
		Update struct {
			Kind    string `json:"sessionUpdate"`
			Content struct {
				Text string             `json:"text"`
				Meta map[string]msgFrom `json:"_meta"`
			} `json:"content"`
		} `json:"update"`
	}
	if m.method() != "session/update" || json.Unmarshal(m.get("params"), &p) != nil || p.Update.Kind != "user_message_chunk" {
		return msgFrom{}, "", false
	}
	f, ok := p.Update.Content.Meta[metaFrom]
	return f, p.Update.Content.Text, ok
}

func sessionLog(s *Server, agent, sid string) []msg {
	a := s.agents[agent]
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]msg(nil), a.sessions[sid].log...)
}

// Two sessions: one lists the other and messages it; the reply comes
// back; the message is the user's in the target's log, marked with its
// sender, for its desks and its replay.
func TestMsgBetweenSessions(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	d := dial(t, hs)
	d.init()
	cwd := t.TempDir()
	s1, s2 := d.newSessionIn(cwd), d.newSessionIn(cwd)
	ctx := context.Background()
	es := s.msg.who(ctx, "fake", s1)
	if len(es) != 2 || !es[0].You || es[0].ID != s1 || es[1].ID != s2 || es[0].Name == es[1].Name || es[1].State != "idle" || es[1].Where != "dun-acp" {
		t.Fatalf("who: %+v", es)
	}
	r, err := s.msg.send(ctx, "fake", s1, es[1].Name, "reply bonjour", false, 10*time.Second)
	if err != nil || r.Reply != "bonjour" || r.To != es[1].Name {
		t.Fatalf("send: %+v %v", r, err)
	}
	// The desk on s2 saw it, marked.
	g, _ := d.until("the marked message", func(g got) bool {
		m := msg{f: fields{"method": json.RawMessage(`"` + g.Method + `"`), "params": g.Params}}
		f, _, ok := msgFromOf(m)
		return ok && f.Name == es[0].Name && f.ID == s1
	})
	if !strings.Contains(string(g.Params), "reply bonjour") {
		t.Fatalf("the desk's chunk: %s", g.Params)
	}
	var marked bool
	for _, m := range sessionLog(s, "fake", s2) {
		if f, text, ok := msgFromOf(m); ok && f.Agent == "fake" && strings.HasPrefix(text, "[Message from "+es[0].Name) {
			marked = true
		}
	}
	if !marked {
		t.Fatal("the target's log has no marked message")
	}
	// By id, and the errors.
	if r, err := s.msg.send(ctx, "fake", s2, s1, "reply back", false, 10*time.Second); err != nil || r.Reply != "back" {
		t.Fatalf("by id: %+v %v", r, err)
	}
	if _, err := s.msg.send(ctx, "fake", s1, s1, "x", false, 0); err == nil {
		t.Error("a message to itself")
	}
	if _, err := s.msg.send(ctx, "fake", s1, "office/proj", "x", false, 0); err == nil || !strings.Contains(err.Error(), "between hosts") {
		t.Errorf("another host: %v", err)
	}
	if _, err := s.msg.send(ctx, "fake", s1, "nobody", "x", false, 0); err == nil {
		t.Error("no such session")
	}
}

// A busy session gets it during its turn: steered where the agent takes
// it; held for the turn's end, then a prompt, where it does not.
func TestMsgToBusySession(t *testing.T) {
	t.Parallel()
	// The steering turn ends only once it took the message: a "slow 2"
	// turn ended before it at load 84 (2026-12-31). The other's message
	// waits for its turn's end either way.
	for _, tc := range []struct {
		name, env, turn string
	}{{"steering", "", "slow steered"}, {"no steering", fakeNoSteerEnv, "slow 2"}} {
		t.Run(tc.name, func(t *testing.T) {
			s, hs := mcpServer(t, func(c *AgentConfig) {
				if tc.env != "" {
					c.Env[tc.env] = "1"
				}
			})
			d := dial(t, hs)
			d.init()
			cwd := t.TempDir()
			s1, s2 := d.newSessionIn(cwd), d.newSessionIn(cwd)
			busy := d.request("session/prompt", prompt(s2, tc.turn))
			d.until("s2's turn ticking", func(g got) bool { return strings.HasPrefix(chunkText(g), "agent_message_chunk:tick") })
			r, err := s.msg.send(context.Background(), "fake", s1, s2, "reply held", false, 15*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if tc.env == "" && (!strings.Contains(r.Reply, "steered:") || r.Detail != "sent during its turn") {
				t.Fatalf("steered: %+v", r)
			}
			if tc.env != "" && r.Reply != "held" {
				t.Fatalf("held: %+v", r)
			}
			d.until("the busy prompt's answer", isResponse(busy))
		})
	}
}

// no_wake: an idle session reads it with its next prompt, not before.
func TestMsgNoWake(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	d := dial(t, hs)
	d.init()
	cwd := t.TempDir()
	s1, s2 := d.newSessionIn(cwd), d.newSessionIn(cwd)
	r, err := s.msg.send(context.Background(), "fake", s1, s2, "for later", true, time.Second)
	if err != nil || !strings.Contains(r.Detail, "next prompt") {
		t.Fatalf("no_wake: %+v %v", r, err)
	}
	for _, m := range sessionLog(s, "fake", s2) {
		if _, _, ok := msgFromOf(m); ok {
			t.Fatal("delivered before its next prompt")
		}
	}
	d.promptAll(s2, "hello")
	var at, hello int
	for i, m := range sessionLog(s, "fake", s2) {
		if _, text, ok := msgFromOf(m); ok && strings.HasSuffix(text, "for later") {
			at = i + 1
		}
		if strings.Contains(string(m.get("params")), `"text":"hello"`) {
			hello = i + 1
		}
	}
	if at == 0 || hello == 0 || at > hello {
		t.Fatalf("the message (%d) before the prompt (%d)", at, hello)
	}
}

// The tools: offered in session/new beside the browser's, answering with
// the session's secret; and msg.who / msg.send on the mcpx socket with
// the session's token (what `dun msg` calls).
func TestMsgToolsAndSocket(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	s.SetSelfURL(hs.URL)
	d := dial(t, hs)
	d.init()
	cwd := t.TempDir()
	s1, s2 := d.newSessionIn(cwd), d.newSessionIn(cwd)
	var params struct {
		MCPServers []struct {
			Name    string `json:"name"`
			URL     string `json:"url"`
			Headers []struct{ Name, Value string }
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(reply(d.promptAll(s1, "opened"))), &params); err != nil {
		t.Fatal(err)
	}
	var url, auth string
	for _, m := range params.MCPServers {
		if m.Name == msgServerName {
			url = m.URL
			if len(m.Headers) == 1 {
				auth = m.Headers[0].Value
			}
		}
	}
	if !strings.HasSuffix(url, "/msg/mcp") || !strings.HasPrefix(auth, "Bearer ") {
		t.Fatalf("not offered: %+v", params.MCPServers)
	}
	call := func(auth, method string, p any) (int, string) {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": p})
		req, _ := http.NewRequest("POST", url, strings.NewReader(string(b)))
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out json.RawMessage
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, string(out)
	}
	if code, _ := call("Bearer tok", "tools/list", nil); code != http.StatusUnauthorized {
		t.Fatalf("the gateway's token opened it: %d", code)
	}
	if _, out := call(auth, "tools/list", nil); !strings.Contains(out, "dun_sessions") || !strings.Contains(out, "dun_send") {
		t.Fatalf("tools: %s", out)
	}
	_, out := call(auth, "tools/call", map[string]any{"name": "dun_sessions", "arguments": map[string]any{}})
	if !strings.Contains(out, "(you)") || !strings.Contains(out, s2) {
		t.Fatalf("dun_sessions: %s", out)
	}
	_, out = call(auth, "tools/call", map[string]any{"name": "dun_send", "arguments": map[string]any{"session": s2, "text": "reply over mcp", "timeout_s": 10}})
	if !strings.Contains(out, "replied") || !strings.Contains(out, "over mcp") {
		t.Fatalf("dun_send: %s", out)
	}

	a := s.agents["fake"]
	a.mu.Lock()
	tok2 := a.sessions[s2].proc.token
	a.mu.Unlock()
	sock := s.mcpx.listen()
	ctlCall := func(tok, method string, p any) ctl.Reply {
		raw, _ := json.Marshal(p)
		rep, err := ctl.Call(context.Background(), sock, ctl.Request{ID: 1, Method: method, Token: tok, Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	if rep := ctlCall("wrong", "msg.who", nil); rep.Error == nil || rep.Error.Code != ctl.CodeNotAllowed {
		t.Fatalf("a wrong token: %+v", rep)
	}
	rep := ctlCall(tok2, "msg.who", nil)
	if rep.Error != nil || !strings.Contains(string(rep.Result), `"you":true`) {
		t.Fatalf("msg.who: %s %+v", rep.Result, rep.Error)
	}
	rep = ctlCall(tok2, "msg.send", map[string]any{"to": s1, "text": "reply from bash"})
	if rep.Error != nil || !strings.Contains(string(rep.Result), "sent as a prompt") {
		t.Fatalf("msg.send: %s %+v", rep.Result, rep.Error)
	}
	// The message arrives as s2's.
	if !testwait.Eventually(t, func() bool {
		var from msgFrom
		for _, m := range sessionLog(s, "fake", s1) {
			if f, text, ok := msgFromOf(m); ok && strings.HasSuffix(text, "reply from bash") {
				from = f
			}
		}
		return from.ID == s2
	}) {
		t.Fatal("no message from s2 in s1's log")
	}
}
