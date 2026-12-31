package acpgw

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/std/testwait"
)

// ---- the fake agent's terminal persona (gw_test.go's fakeAgent calls it)

var (
	fakeOut   sync.Mutex // one message at a time on the fake agent's stdout
	fakeMu    sync.Mutex
	fakeNext  = 1000
	fakeCalls = map[string]chan []byte{}
)

// fakeAnswer hands a response to the fakeCall waiting on its id.
func fakeAnswer(id json.RawMessage, line []byte) {
	fakeMu.Lock()
	ch := fakeCalls[string(id)]
	delete(fakeCalls, string(id))
	fakeMu.Unlock()
	if ch != nil {
		ch <- append([]byte(nil), line...)
	}
}

type fakeRes struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func fakeCall(send func(map[string]any), method string, params map[string]any) fakeRes {
	fakeMu.Lock()
	fakeNext++
	id := fakeNext
	ch := make(chan []byte, 1)
	fakeCalls[fmt.Sprint(id)] = ch
	fakeMu.Unlock()
	send(map[string]any{"id": id, "method": method, "params": params})
	var r fakeRes
	_ = json.Unmarshal(<-ch, &r)
	return r
}

// fakeTerm is the fake agent's terminal prompts, each answered with one
// message:
//
//	term CMD|{create params}   create, wait, read, release: "term:EXIT|TRUNCATED|OUTPUT"
//	termkill CMD               create, kill once it printed: "killed:EXIT|after release: ERROR"
//	termhold CMD               create and leave it running: "held:ID"
//
// A created terminal is shown in a tool call (toolCallId "term-ID").
func fakeTerm(send func(map[string]any), turnID json.RawMessage, sid, text string) bool {
	op, rest, _ := strings.Cut(text, " ")
	if op != "term" && op != "termkill" && op != "termhold" {
		return false
	}
	say := func(s string) {
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid,
			"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": s}}}})
		send(map[string]any{"id": turnID, "result": map[string]any{"stopReason": "end_turn"}})
	}
	go func() {
		params := map[string]any{}
		if strings.HasPrefix(rest, "{") {
			_ = json.Unmarshal([]byte(rest), &params)
		} else {
			params["command"] = rest
		}
		params["sessionId"] = sid
		r := fakeCall(send, "terminal/create", params)
		if r.Error != nil {
			say("error:" + r.Error.Message)
			return
		}
		var c struct {
			TerminalID string `json:"terminalId"`
		}
		_ = json.Unmarshal(r.Result, &c)
		tid := map[string]any{"sessionId": sid, "terminalId": c.TerminalID}
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid, "update": map[string]any{
			"sessionUpdate": "tool_call", "toolCallId": "term-" + c.TerminalID, "title": fmt.Sprint(params["command"]), "kind": "execute",
			"status": "in_progress", "rawInput": map[string]any{"command": params["command"]},
			"content": []any{map[string]any{"type": "terminal", "terminalId": c.TerminalID}}}}})
		if op == "termhold" {
			say("held:" + c.TerminalID)
			return
		}
		if op == "termkill" {
			// Its output says it runs (a trap is set before it prints).
			testwait.Within(0, func() bool {
				var o struct {
					Output string `json:"output"`
				}
				_ = json.Unmarshal(fakeCall(send, "terminal/output", tid).Result, &o)
				return o.Output != ""
			})
			if r := fakeCall(send, "terminal/kill", tid); r.Error != nil {
				say("error:" + r.Error.Message)
				return
			}
		}
		w := fakeCall(send, "terminal/wait_for_exit", tid)
		o := fakeCall(send, "terminal/output", tid)
		fakeCall(send, "terminal/release", tid)
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid, "update": map[string]any{
			"sessionUpdate": "tool_call_update", "toolCallId": "term-" + c.TerminalID, "status": "completed"}}})
		var out struct {
			Output     string          `json:"output"`
			Truncated  bool            `json:"truncated"`
			ExitStatus json.RawMessage `json:"exitStatus"`
		}
		_ = json.Unmarshal(o.Result, &out)
		if op == "termkill" {
			after := fakeCall(send, "terminal/output", tid)
			msg := "none"
			if after.Error != nil {
				msg = after.Error.Message
			}
			say("killed:" + string(w.Result) + "|after release: " + msg)
			return
		}
		if string(out.ExitStatus) != string(w.Result) {
			say(fmt.Sprintf("error:wait_for_exit said %s, output said %s", w.Result, out.ExitStatus))
			return
		}
		say(fmt.Sprintf("term:%s|%v|%s", w.Result, out.Truncated, out.Output))
	}()
	return true
}

// ---- tests

func TestTail(t *testing.T) {
	t.Parallel()
	tl := tail{limit: 5}
	tl.add([]byte("éé"))
	if string(tl.b) != "éé" || tl.truncated {
		t.Fatalf("within the limit: %q %v", tl.b, tl.truncated)
	}
	tl.add([]byte("é")) // 6 bytes: the newest 5 start mid-rune, so 4 are kept
	if string(tl.b) != "éé" || !tl.truncated {
		t.Fatalf("cut at a rune: %q %v", tl.b, tl.truncated)
	}
	tl = tail{limit: 3}
	tl.add([]byte("abc€d")) // € is 3 bytes: "€d" is 4, so only "d"
	if string(tl.b) != "d" {
		t.Fatalf("a 3-byte rune: %q", tl.b)
	}
	tl = tail{limit: 0}
	tl.add([]byte("x"))
	if len(tl.b) != 0 || !tl.truncated {
		t.Fatalf("limit 0: %q", tl.b)
	}
	for _, c := range []struct{ in, whole, rest string }{
		{"abc", "abc", ""},
		{"ab\xc3", "ab", "\xc3"},
		{"a\xe2\x82", "a", "\xe2\x82"},
		{"a€", "a€", ""},
		{"\xf0\x9f\x98", "", "\xf0\x9f\x98"},
	} {
		w, r := splitUTF8([]byte(c.in))
		if string(w) != c.whole || string(r) != c.rest {
			t.Errorf("splitUTF8(%q) = %q, %q", c.in, w, r)
		}
	}
}

func termServer(t *testing.T) (*Server, *httptest.Server, *desk, string, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(root)
	s, hs := newTestServer(t)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(real)
	return s, hs, d, sid, real
}

func TestTerminal(t *testing.T) {
	t.Parallel()
	_, _, d, sid, root := termServer(t)
	if got := turn(d, sid, "term echo hello; echo err >&2; pwd; exit 3"); got != `term:{"exitCode":3}|false|hello`+"\nerr\n"+root+"\n" {
		t.Fatalf("a command: %q", got)
	}
	if got := turn(d, sid, `term {"command":"pwd","cwd":"`+root+`/sub"}`); got != `term:{"exitCode":0}|false|`+root+"/sub\n" {
		t.Fatalf("a cwd under the root: %q", got)
	}
	if got := turn(d, sid, `term {"command":"printf","args":["%s","a b"]}`); got != `term:{"exitCode":0}|false|a b` {
		t.Fatalf("args, no shell: %q", got)
	}
	if got := turn(d, sid, `term {"command":"env","args":[],"env":[{"name":"DUN_T","value":"x y"}]}`); !strings.Contains(got, "\nDUN_T=x y\n") {
		t.Fatalf("env: %q", got)
	}
	// é is 2 bytes: 4 of them in a limit of 5 keep the last 2, at a rune's start.
	if got := turn(d, sid, `term {"command":"printf 'aéééé'","outputByteLimit":5}`); got != `term:{"exitCode":0}|true|éé` {
		t.Fatalf("the limit: %q", got)
	}
	for _, cwd := range []string{"/", root + "/..", "relative"} {
		got := turn(d, sid, `term {"command":"pwd","cwd":"`+cwd+`"}`)
		if !strings.HasPrefix(got, "error:") {
			t.Errorf("cwd %s was not refused: %q", cwd, got)
		}
	}
	if got := turn(d, sid, `term {"command":"pwd","cwd":"`+root+`/nope"}`); !strings.HasPrefix(got, "error:") {
		t.Errorf("a missing cwd: %q", got)
	}
	out, _ := os.MkdirTemp("", "outside")
	defer os.RemoveAll(out)
	_ = os.Symlink(out, filepath.Join(root, "link"))
	if got := turn(d, sid, `term {"command":"pwd","cwd":"`+root+`/link"}`); !strings.Contains(got, "outside") {
		t.Errorf("a symlink out of the root: %q", got)
	}
}

// Not parallel: it shortens killGrace, a package var, for its SIGKILL.
func TestTerminalKillRelease(t *testing.T) {
	s, hs, d, sid, _ := termServer(t)
	got := turn(d, sid, "termkill echo up; sleep 30")
	if !strings.HasPrefix(got, `killed:{"signal":"SIGTERM"}|after release: `) || !strings.Contains(got, "no terminal") {
		t.Fatalf("kill: %q", got)
	}
	// A command that ignores SIGTERM gets SIGKILL after the grace.
	old := grace()
	killGrace.Store(int64(200 * time.Millisecond))
	defer killGrace.Store(int64(old))
	if got := turn(d, sid, "termkill trap '' TERM; echo up; sleep 30"); !strings.HasPrefix(got, `killed:{"signal":"SIGKILL"}`) {
		t.Fatalf("SIGKILL: %q", got)
	}
	// Left running, then the agent exits: its terminals are killed.
	held := strings.TrimPrefix(turn(d, sid, "termhold sleep 30"), "held:")
	s.terms.mu.Lock()
	tm := s.terms.terms[held]
	s.terms.mu.Unlock()
	if tm == nil {
		t.Fatalf("no terminal %q", held)
	}
	d.request("session/prompt", prompt(sid, "exit"))
	select {
	case <-tm.done:
	case <-testwait.After(t):
		t.Fatal("the agent exited and its terminal still runs")
	}
	// And Close kills whatever is left.
	d2 := dial(t, hs)
	d2.init()
	sid2 := d2.newSessionIn(tm.cwd)
	held = strings.TrimPrefix(turn(d2, sid2, "termhold sleep 30"), "held:")
	s.terms.mu.Lock()
	tm = s.terms.terms[held]
	s.terms.mu.Unlock()
	s.terms.close()
	select {
	case <-tm.done:
	default:
		t.Fatal("Close left a terminal running")
	}
}

// watchTerm dials /term/ws for id at path's gateway.
func watchTerm(t *testing.T, hs *httptest.Server, path string) *websocket.Conn {
	t.Helper()
	ws, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(hs.URL, "http")+path, http.Header{"Authorization": {"Bearer tok"}})
	if err != nil {
		t.Fatalf("dial %s: %v %v", path, err, resp)
	}
	t.Cleanup(func() { ws.Close() })
	return ws
}

// termText reads a terminal watcher until exit: hello's output and every
// output after it, and the exit's params.
func termText(t *testing.T, ws *websocket.Conn) (string, string) {
	t.Helper()
	var b strings.Builder
	for {
		_ = ws.SetReadDeadline(testwait.Deadline(t))
		var g got
		if err := ws.ReadJSON(&g); err != nil {
			t.Fatalf("watch: %v (so far %q)", err, b.String())
		}
		var p struct {
			Output     string          `json:"output"`
			Data       string          `json:"data"`
			ExitStatus json.RawMessage `json:"exitStatus"`
		}
		_ = json.Unmarshal(g.Params, &p)
		switch g.Method {
		case "hello":
			b.WriteString(p.Output)
			if p.ExitStatus != nil {
				return b.String(), string(p.ExitStatus)
			}
		case "output":
			b.WriteString(p.Data)
		case "exit":
			return b.String(), string(g.Params)
		}
	}
}

// terminalOf waits for the tool call showing a terminal and returns its id.
func terminalOf(d *desk) string {
	d.t.Helper()
	g, _ := d.until("a terminal's tool call", func(g got) bool { return strings.Contains(string(g.Params), `"type":"terminal"`) })
	var p struct {
		Update struct {
			Content []struct {
				TerminalID string `json:"terminalId"`
			} `json:"content"`
		} `json:"update"`
	}
	_ = json.Unmarshal(g.Params, &p)
	return p.Update.Content[0].TerminalID
}

func TestTerminalWatch(t *testing.T) {
	t.Parallel()
	_, hs, d, sid, _ := termServer(t)
	id := d.request("session/prompt", prompt(sid, "term echo one; sleep 0.4; echo two"))
	tid := terminalOf(d)
	ws := watchTerm(t, hs, "/term/ws?id="+tid)
	if out, exit := termText(t, ws); out != "one\ntwo\n" || exit != `{"exitCode":0}` {
		t.Fatalf("live: %q %s", out, exit)
	}
	d.until("the turn's end", isResponse(id))
	// Released, it is still shown, whole, with how it ended.
	ws2 := watchTerm(t, hs, "/term/ws?id="+tid)
	if out, exit := termText(t, ws2); out != "one\ntwo\n" || exit != `{"exitCode":0}` {
		t.Fatalf("after release: %q %s", out, exit)
	}
	if c, _ := call(t, hs, "GET", "/term/ws?id=nope", nil); c != http.StatusMethodNotAllowed && c != http.StatusNotFound {
		t.Fatalf("not a WebSocket: %d", c)
	}
	h := http.Header{"Authorization": {"Bearer tok"}, "Origin": {"http://evil.example"}}
	if _, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(hs.URL, "http")+"/term/ws?id="+tid, h); err == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("another origin: %v", err)
	}
	if _, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(hs.URL, "http")+"/term/ws?id="+tid, nil); err == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: %v", err)
	}
}

// ---- shells

type shellWS struct {
	t   *testing.T
	ws  *websocket.Conn
	out bytes.Buffer
}

func dialShell(t *testing.T, hs *httptest.Server, path string) (*shellWS, map[string]any) {
	t.Helper()
	ws := watchTerm(t, hs, path)
	_ = ws.SetReadDeadline(testwait.Deadline(t))
	typ, b, err := ws.ReadMessage()
	var hello struct {
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	if err != nil || typ != websocket.TextMessage || json.Unmarshal(b, &hello) != nil || hello.Method != "hello" {
		t.Fatalf("hello: %v %d %s", err, typ, b)
	}
	return &shellWS{t: t, ws: ws}, hello.Params
}

func (s *shellWS) keys(k string) {
	if err := s.ws.WriteMessage(websocket.BinaryMessage, append([]byte{0}, k...)); err != nil {
		s.t.Fatal(err)
	}
}

func (s *shellWS) resize(cols, rows int) {
	_ = s.ws.WriteMessage(websocket.BinaryMessage, []byte{1, byte(cols >> 8), byte(cols), byte(rows >> 8), byte(rows)})
}

// until reads until the output holds want, or an exit when want is "".
func (s *shellWS) until(want string) string {
	s.t.Helper()
	for !strings.Contains(s.out.String(), want) || want == "" {
		_ = s.ws.SetReadDeadline(testwait.Deadline(s.t))
		typ, b, err := s.ws.ReadMessage()
		if err != nil {
			s.t.Fatalf("waiting on %q: %v; got %q", want, err, s.out.String())
		}
		if typ == websocket.BinaryMessage {
			s.out.Write(b)
		} else if want == "" && strings.Contains(string(b), `"exit"`) {
			return string(b)
		}
	}
	return ""
}

func shellTest(t *testing.T, hs *httptest.Server, prefix, cwd string) {
	t.Helper()
	c, res := call(t, hs, "POST", prefix+"/term/shell", map[string]any{"cwd": cwd, "cols": 80, "rows": 24})
	if c != 200 || res["running"] != true || res["shell"] != "/bin/sh" {
		t.Fatalf("start: %d %v", c, res)
	}
	id := res["id"].(string)
	sh, hello := dialShell(t, hs, prefix+"/term/shell/ws?id="+id)
	if hello["id"] != id || hello["running"] != true {
		t.Fatalf("hello: %v", hello)
	}
	sh.keys("echo h''i; pwd\n")
	sh.until("hi\r\n" + cwd + "\r\n")
	sh.resize(100, 30)
	sh.keys("stty size\n")
	sh.until("30 100\r\n")
	sh.keys("echo mark-$((6*7))\n")
	sh.until("mark-42\r\n")
	sh.ws.Close()

	// Reattached: the scrollback, and it still runs.
	if c, res := call(t, hs, "GET", prefix+"/term/shell?id="+id, nil); c != 200 || res["running"] != true || res["cols"] != 100.0 {
		t.Fatalf("info: %d %v", c, res)
	}
	sh2, _ := dialShell(t, hs, prefix+"/term/shell/ws?id="+id)
	sh2.until("mark-42\r\n")
	sh2.keys("exit 4\n")
	if e := sh2.until(""); !strings.Contains(e, `"exitCode":4`) {
		t.Fatalf("exit: %s", e)
	}
	if c, res := call(t, hs, "GET", prefix+"/term/shell?id="+id, nil); c != 200 || res["running"] != false {
		t.Fatalf("exited: %d %v", c, res)
	}
	if c, _ := call(t, hs, "DELETE", prefix+"/term/shell?id="+id, nil); c != http.StatusNoContent {
		t.Fatalf("delete: %d", c)
	}
	if c, _ := call(t, hs, "GET", prefix+"/term/shell?id="+id, nil); c != http.StatusNotFound {
		t.Fatalf("deleted: %d", c)
	}
}

func TestShell(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, hs, _, _, root := termServer(t)
	shellTest(t, hs, "", root)
	shellTest(t, hs, "/h/"+s.Name, root+"/sub")

	realHome, _ := filepath.EvalSymlinks(home)
	if c, res := call(t, hs, "POST", "/term/shell", map[string]any{"cwd": realHome}); c != 200 {
		t.Fatalf("the home: %d %v", c, res)
	} else {
		call(t, hs, "DELETE", "/term/shell?id="+res["id"].(string), nil)
	}
	for _, cwd := range []string{"/", root + "/nope", filepath.Dir(root)} {
		if c, _ := call(t, hs, "POST", "/term/shell", map[string]any{"cwd": cwd}); c == 200 {
			t.Errorf("a shell in %s", cwd)
		}
	}
	req, _ := http.NewRequest("POST", hs.URL+"/term/shell", strings.NewReader(`{"cwd":"`+root+`"}`))
	req.Header.Set("Authorization", "Bearer tok")
	req.Header.Set("Origin", "http://evil.example")
	if r, err := http.DefaultClient.Do(req); err != nil || r.StatusCode != http.StatusForbidden {
		t.Fatalf("another origin: %v %v", err, r)
	}
	if r, err := http.Post(hs.URL+"/term/shell", "application/json", strings.NewReader(`{"cwd":"`+root+`"}`)); err != nil || r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: %v %v", err, r)
	}

	// Deleting a running shell hangs it up; Close ends the rest.
	_, res := call(t, hs, "POST", "/term/shell", map[string]any{"cwd": root})
	sh := s.terms.shells.get(res["id"].(string))
	call(t, hs, "DELETE", "/term/shell?id="+sh.id, nil)
	select {
	case <-sh.done:
	case <-testwait.After(t):
		t.Fatal("a deleted shell still runs")
	}
	_, res = call(t, hs, "POST", "/term/shell", map[string]any{"cwd": root})
	sh = s.terms.shells.get(res["id"].(string))
	s.terms.close()
	select {
	case <-sh.done:
	case <-testwait.After(t):
		t.Fatal("Close left a shell running")
	}
}

// A terminal on another host, through the desk's gateway: the far agent's
// terminal watched, and a shell on the far host.
func TestRelayTerminal(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	_, deskHS, _, _, logs := twoHosts(t)
	root, _ := filepath.EvalSymlinks(t.TempDir())
	d := dialAt(t, deskHS, "/h/remote/a/fake/acp")
	d.init()
	sid := d.newSessionIn(root)
	id := d.request("session/prompt", prompt(sid, "term echo far; sleep 0.3; echo away"))
	tid := terminalOf(d)
	ws := watchTerm(t, deskHS, "/h/remote/term/ws?id="+tid)
	if out, exit := termText(t, ws); out != "far\naway\n" || exit != `{"exitCode":0}` {
		t.Fatalf("a far terminal: %q %s", out, exit)
	}
	d.until("the turn's end", isResponse(id))
	if c, _ := call(t, deskHS, "GET", "/term/shell?id=x", nil); c != http.StatusNotFound {
		t.Fatalf("the near host has no such shell: %d", c)
	}
	shellTest(t, deskHS, "/h/remote", root)
	noToken(t, "the log", logs.String())
}
