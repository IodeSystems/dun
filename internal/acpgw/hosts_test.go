package acpgw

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
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// remoteTok is the far gateway's token: it must never reach the browser's
// side (a response, a header, an error, a log line).
const remoteTok = "far-gateway-secret-7d3f"

// logBook collects a gateway's log lines.
type logBook struct {
	mu    sync.Mutex
	lines []string
}

func (l *logBook) logf(f string, a ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(f, a...))
}

func (l *logBook) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// gateway is a test gateway named name, with the fake agent and token.
func gateway(t *testing.T, name, token string, logs *logBook) (*Server, *httptest.Server) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logf := t.Logf
	if logs != nil {
		logf = logs.logf
	}
	cfg := Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Env: map[string]string{fakeAgentEnv: "1"}}}}
	s := NewServer(cfg, token, logf)
	s.Name = name
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	return s, hs
}

// twoHosts is the desk's gateway ("desk", token "tok") relaying "remote"
// (its own gateway, token remoteTok), plus a host that is down.
func twoHosts(t *testing.T) (desk *Server, deskHS *httptest.Server, remote *Server, remoteHS *httptest.Server, logs *logBook) {
	t.Helper()
	logs = &logBook{}
	remote, remoteHS = gateway(t, "remote", remoteTok, logs)
	desk, deskHS = gateway(t, "desk", "tok", logs)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	if err := desk.SetHosts(map[string]HostConfig{
		"remote": {URL: remoteHS.URL, Token: remoteTok},
		"down":   {URL: gone.URL, Token: "x"},
	}); err != nil {
		t.Fatal(err)
	}
	return
}

func dialAt(t *testing.T, hs *httptest.Server, path string) *desk {
	t.Helper()
	u := "ws" + strings.TrimPrefix(hs.URL, "http") + path
	ws, resp, err := websocket.DefaultDialer.Dial(u, http.Header{"Authorization": {"Bearer tok"}})
	if err != nil {
		t.Fatalf("dial %s: %v %v", path, err, resp)
	}
	if resp.Header.Get("Acp-Connection-Id") == "" {
		t.Error("no Acp-Connection-Id")
	}
	d := &desk{t: t, ws: ws}
	t.Cleanup(func() { ws.Close() })
	return d
}

func get(t *testing.T, hs *httptest.Server, path string, h http.Header) (int, http.Header, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", hs.URL+path, nil)
	for k, v := range h {
		req.Header[k] = v
	}
	switch req.Header.Get("Authorization") {
	case "": // the desk's token
		req.Header.Set("Authorization", "Bearer tok")
	case "-": // none
		req.Header.Del("Authorization")
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, r.Header, string(b)
}

func noToken(t *testing.T, what string, texts ...string) {
	t.Helper()
	for _, s := range texts {
		if strings.Contains(s, remoteTok) {
			t.Errorf("%s carries the far gateway's token: %s", what, s)
		}
	}
}

func headerText(h http.Header) string {
	var b strings.Builder
	for k, v := range h {
		fmt.Fprintf(&b, "%s: %s\n", k, strings.Join(v, ","))
	}
	return b.String()
}

// A session on the far host through the desk's gateway: prompts, and a
// reattach mid-question replayed through the relay.
func TestRelayACP(t *testing.T) {
	t.Parallel()
	_, deskHS, remote, remoteHS, logs := twoHosts(t)
	d1 := dialAt(t, deskHS, "/h/remote/a/fake/acp")
	d1.init()
	sid := d1.newSession()
	if got := turn(d1, sid, "hello"); got != "hi" {
		t.Fatalf("a prompt through the relay: %q", got)
	}
	remote.agents["fake"].mu.Lock()
	ran := remote.agents["fake"].proc != nil
	remote.agents["fake"].mu.Unlock()
	if !ran {
		t.Fatal("the far host's agent is not the one that answered")
	}
	d1.request("session/prompt", prompt(sid, "ask"))
	d1.until("the question", isMethod("session/request_permission"))
	d1.ws.Close()

	d2 := dialAt(t, deskHS, "/h/remote/a/fake/acp")
	d2.init()
	id := d2.request("session/load", map[string]any{"sessionId": sid, "cwd": "/tmp", "mcpServers": []any{}})
	g, seen := d2.until("session/load answer", isResponse(id))
	if g.Error != nil {
		t.Fatalf("session/load through the relay: %s", g.Error)
	}
	if len(seen) < 3 || chunkText(seen[0]) != "user_message_chunk:hello" || chunkText(seen[1]) != "agent_message_chunk:hi" {
		t.Fatalf("the replay: %+v", seen)
	}
	q, _ := d2.until("the question again", isMethod("session/request_permission"))
	d2.respond(q.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}})
	c, _ := d2.until("the answer", isMethod("session/update"))
	if chunkText(c) != "agent_message_chunk:answer:allow" {
		t.Fatalf("after the answer: %s", c.Params)
	}
	// The session is the far host's: a desk on it directly sees it.
	d3 := &desk{t: t}
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(remoteHS.URL, "http")+"/a/fake/acp", http.Header{"Authorization": {"Bearer " + remoteTok}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	d3.ws = ws
	d3.init()
	id = d3.request("session/load", map[string]any{"sessionId": sid, "cwd": "/tmp", "mcpServers": []any{}})
	if g, _ := d3.until("session/load answer", isResponse(id)); g.Error != nil {
		t.Fatalf("the far host does not hold the session: %s", g.Error)
	}
	noToken(t, "the log", logs.String())
}

// This gateway's own routes: bare as before, and at /h/<its name>/.
func TestSelfRoutes(t *testing.T) {
	t.Parallel()
	_, deskHS, _, _, _ := twoHosts(t)
	for _, p := range []string{"/agents", "/h/desk/agents"} {
		c, _, b := get(t, deskHS, p, nil)
		if c != 200 || !strings.Contains(b, `"host":"desk"`) {
			t.Fatalf("%s: %d %s", p, c, b)
		}
	}
	for _, p := range []string{"/a/fake/acp", "/h/desk/a/fake/acp"} {
		d := dialAt(t, deskHS, p)
		d.init()
		if got := turn(d, d.newSession(), "hello"); got != "hi" {
			t.Fatalf("%s: %q", p, got)
		}
	}
	if c, _, _ := get(t, deskHS, "/h/desk/agents", http.Header{"Authorization": {"-"}}); c != http.StatusUnauthorized {
		t.Fatalf("/h/desk/agents without a token: %d", c)
	}
	// Only host-scoped routes are under /h/.
	for _, p := range []string{"/h/desk/desks", "/h/desk/hosts", "/h/remote/desks", "/h/remote/login", "/h/desk/a/fake/nope"} {
		if c, _, _ := get(t, deskHS, p, nil); c != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p, c)
		}
	}
}

func TestHostsList(t *testing.T) {
	t.Parallel()
	_, deskHS, _, remoteHS, logs := twoHosts(t)
	c, h, b := get(t, deskHS, "/hosts", nil)
	if c != 200 {
		t.Fatalf("/hosts: %d %s", c, b)
	}
	noToken(t, "/hosts", b, headerText(h))
	var out struct {
		Self  string       `json:"self"`
		Hosts []HostStatus `json:"hosts"`
	}
	if err := json.Unmarshal([]byte(b), &out); err != nil {
		t.Fatal(err)
	}
	if out.Self != "desk" || len(out.Hosts) != 3 {
		t.Fatalf("/hosts: %s", b)
	}
	me, down, far := out.Hosts[0], out.Hosts[1], out.Hosts[2]
	if me.Name != "desk" || !me.Self || !me.Reachable || len(me.Agents) != 1 || me.Agents[0].Name != "fake" {
		t.Errorf("this host: %+v", me)
	}
	if far.Name != "remote" || far.URL != remoteHS.URL || !far.Reachable || len(far.Agents) != 1 || far.RFDRevision != RFDRevision || far.Home == "" {
		t.Errorf("the far host: %+v", far)
	}
	if down.Name != "down" || down.Reachable || down.Error == "" || down.Agents == nil {
		t.Errorf("the host that is down: %+v", down)
	}
	if c, _, _ := get(t, deskHS, "/hosts", http.Header{"Authorization": {"-"}}); c != http.StatusUnauthorized {
		t.Errorf("/hosts without a token: %d", c)
	}
	noToken(t, "the log", logs.String())
}

func TestRelayErrors(t *testing.T) {
	t.Parallel()
	desk, deskHS, _, remoteHS, logs := twoHosts(t)
	if c, _, b := get(t, deskHS, "/h/nobody/agents", nil); c != http.StatusNotFound {
		t.Errorf("an unknown host: %d %s", c, b)
	}
	c, h, b := get(t, deskHS, "/h/down/agents", nil)
	if c != http.StatusBadGateway || !strings.Contains(b, "unreachable") {
		t.Errorf("a host that is down: %d %s", c, b)
	}
	noToken(t, "a 502", b, headerText(h))
	u := "ws" + strings.TrimPrefix(deskHS.URL, "http") + "/h/down/a/fake/acp"
	if _, resp, err := websocket.DefaultDialer.Dial(u, http.Header{"Authorization": {"Bearer tok"}}); err == nil || resp.StatusCode != http.StatusBadGateway {
		t.Errorf("a WebSocket to a host that is down: %v %v", err, resp)
	}

	// Gated at the edge: the desk's token, and its Origin.
	if c, _, _ := get(t, deskHS, "/h/remote/agents", http.Header{"Authorization": {"-"}}); c != http.StatusUnauthorized {
		t.Errorf("relayed without a token: %d", c)
	}
	if c, _, _ := get(t, deskHS, "/h/remote/agents", http.Header{"Authorization": {"Bearer " + remoteTok}}); c != http.StatusUnauthorized {
		t.Errorf("relayed with the far host's token, not this one's: %d", c)
	}
	if c, _, _ := get(t, deskHS, "/h/remote/agents", http.Header{"Origin": {"http://evil.example"}}); c != http.StatusForbidden {
		t.Errorf("relayed from another origin: %d", c)
	}
	if c, _, b := get(t, deskHS, "/h/remote/agents", http.Header{"Origin": {deskHS.URL}}); c != 200 || !strings.Contains(b, `"host":"remote"`) {
		t.Errorf("relayed from the desk's own origin: %d %s", c, b)
	}

	// One hop: the far gateway refuses a relayed /h/…, so a hosts.json
	// pointing through another gateway (or back) cannot loop.
	if c, _, b := get(t, remoteHS, "/h/other/agents", http.Header{"Authorization": {"Bearer " + remoteTok}, RelayHeader: {"desk"}}); c != http.StatusForbidden || !strings.Contains(b, "one hop") {
		t.Errorf("a second hop: %d %s", c, b)
	}
	if err := desk.SetHosts(map[string]HostConfig{"loop": {URL: remoteHS.URL + "/h/remote", Token: remoteTok}}); err != nil {
		t.Fatal(err)
	}
	if c, _, b := get(t, deskHS, "/h/loop/agents", nil); c != http.StatusForbidden {
		t.Errorf("a host reached through another's /h/: %d %s", c, b)
	}
	if c, _, _ := get(t, deskHS, "/h/remote/h/x/agents", nil); c != http.StatusNotFound {
		t.Errorf("/h/ inside /h/: %d", c)
	}
	// A wrong token for the far host: its gateway refuses, and /hosts says so.
	_ = desk.SetHosts(map[string]HostConfig{"remote": {URL: remoteHS.URL, Token: "wrong"}})
	if c, _, _ := get(t, deskHS, "/h/remote/agents", nil); c != http.StatusUnauthorized {
		t.Errorf("a wrong token for the far host: %d", c)
	}
	_, _, b = get(t, deskHS, "/hosts", nil)
	if !strings.Contains(b, "refused the token") {
		t.Errorf("/hosts with a wrong token: %s", b)
	}
	if desk.SetHosts(map[string]HostConfig{"desk": {URL: remoteHS.URL, Token: "x"}}) == nil {
		t.Error("a host named as this gateway is")
	}
	noToken(t, "the log", logs.String())
}

// What the far gateway is sent: its token, not the browser's cookies,
// token or Origin; and what the browser gets back: no cookie of its.
func TestRelayHeaders(t *testing.T) {
	t.Parallel()
	var seen http.Header
	var seenURL string
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, seenURL = r.Header.Clone(), r.URL.String()
		http.SetCookie(w, &http.Cookie{Name: "far", Value: "x"})
		w.Header().Set("X-Far", "yes")
		_, _ = w.Write([]byte("ok"))
	}))
	defer echo.Close()
	desk, deskHS := gateway(t, "desk", "tok", nil)
	if err := desk.SetHosts(map[string]HostConfig{"far": {URL: echo.URL + "/base/", Token: remoteTok}}); err != nil {
		t.Fatal(err)
	}
	c, h, b := get(t, deskHS, "/h/far/fs/list?path=%2Ftmp", http.Header{"Cookie": {TokenCookie + "=tok; other=1"}, "Authorization": {"-"}, "Origin": {deskHS.URL}, "Referer": {deskHS.URL + "/x"}})
	if c != 200 || b != "ok" || h.Get("X-Far") != "yes" {
		t.Fatalf("relayed: %d %s %v", c, b, h)
	}
	if h.Get("Set-Cookie") != "" {
		t.Errorf("the far gateway's cookie reached the browser: %v", h)
	}
	if seenURL != "/base/fs/list?path=%2Ftmp" {
		t.Errorf("the far URL: %s", seenURL)
	}
	if seen.Get("Authorization") != "Bearer "+remoteTok || seen.Get(RelayHeader) != "desk" {
		t.Errorf("the far gateway's token or the relay mark: %v", seen)
	}
	for _, k := range []string{"Cookie", "Origin", "Referer", "X-Forwarded-For", "Forwarded"} {
		if seen.Get(k) != "" {
			t.Errorf("%s was relayed: %v", k, seen.Get(k))
		}
	}
}

// A WebSocket whose token rides in the subprotocol, as a browser's must:
// the edge answers that subprotocol, the far gateway is sent none of it.
func TestRelaySubprotocol(t *testing.T) {
	t.Parallel()
	_, deskHS, _, _, _ := twoHosts(t)
	dl := websocket.Dialer{Subprotocols: []string{TokenProtocolPrefix + "tok"}}
	ws, resp, err := dl.Dial("ws"+strings.TrimPrefix(deskHS.URL, "http")+"/h/remote/a/fake/acp", http.Header{"Origin": {deskHS.URL}})
	if err != nil {
		t.Fatalf("dial: %v %v", err, resp)
	}
	defer ws.Close()
	if p := resp.Header.Get("Sec-WebSocket-Protocol"); p != TokenProtocolPrefix+"tok" {
		t.Errorf("the subprotocol answered: %q", p)
	}
	noToken(t, "the upgrade's headers", headerText(resp.Header))
	d := &desk{t: t, ws: ws}
	d.init()
	if got := turn(d, d.newSession(), "echo through the relay"); got != "through the relay" {
		t.Fatalf("echo: %q", got)
	}
}

// The file API and /fs/ws through the relay: the far host's files, and
// the far agent's fs/read_text_file answered by a desk's unsaved buffer
// held on this side.
func TestRelayFiles(t *testing.T) {
	t.Parallel()
	root, outside := tree(t)
	_, deskHS, _, _, _ := twoHosts(t)
	d := dialAt(t, deskHS, "/h/remote/a/fake/acp")
	d.init()
	sid := d.newSessionIn(root)

	if c, out := call(t, deskHS, "GET", "/h/remote/fs/roots", nil); c != 200 || fmt.Sprint(out["roots"]) != "["+root+"]" {
		t.Fatalf("the far roots: %d %v", c, out)
	}
	if c, out := call(t, deskHS, "GET", "/fs/roots", nil); c != 200 || fmt.Sprint(out["roots"]) != "[]" {
		t.Fatalf("this host's roots: %d %v", c, out)
	}
	a := filepath.Join(root, "a.txt")
	c, out := call(t, deskHS, "GET", "/h/remote/fs/file"+q(a), nil)
	if c != 200 || out["content"] != "one\ntwo\nthree\n" {
		t.Fatalf("read through the relay: %d %v", c, out)
	}
	v1 := out["version"].(string)
	if c, _ := call(t, deskHS, "GET", "/h/remote/fs/file"+q(filepath.Join(outside, "secret.txt")), nil); c != 200 {
		t.Fatalf("outside the far roots (the person's desk reads what the far user can): %d", c)
	}
	if c, out := call(t, deskHS, "PUT", "/h/remote/fs/file"+q(a), map[string]string{"content": "ONE\n", "version": v1}); c != 200 {
		t.Fatalf("write through the relay: %d %v", c, out)
	}
	if c, out := call(t, deskHS, "PUT", "/h/remote/fs/file"+q(a), map[string]string{"content": "x\n", "version": v1}); c != http.StatusConflict || out["content"] != "ONE\n" {
		t.Fatalf("a stale write through the relay: %d %v", c, out)
	}
	if c, out := call(t, deskHS, "GET", "/h/remote/fs/list"+q(root), nil); c != 200 || !strings.Contains(fmt.Sprint(out["entries"]), "name:sub") {
		t.Fatalf("list: %d %v", c, out)
	}

	f := dialFilesAt(t, deskHS, "/h/remote/fs/ws")
	f.mu.Lock()
	f.buf[a] = "unsaved through the relay\n"
	f.mu.Unlock()
	f.note("open", map[string]string{"path": a, "version": version([]byte("ONE\n"))})
	f.note("dirty", map[string]any{"path": a, "dirty": true})
	waitFor(t, func() bool { return turn(d, sid, "read "+a) == "read:unsaved through the relay\n" }, "the far agent reads the buffer held on this side")
	if got := turn(d, sid, "write "+a+"\nby the agent\n"); got != "wrote" {
		t.Fatalf("write: %q", got)
	}
	if p := f.changed("the agent's write"); p.By != "agent" || p.Content != "by the agent\n" || p.Path != a {
		t.Fatalf("changed through the relay: %+v", p)
	}
}

func dialFilesAt(t *testing.T, hs *httptest.Server, path string) *fsDesk {
	t.Helper()
	u := "ws" + strings.TrimPrefix(hs.URL, "http") + path
	ws, _, err := websocket.DefaultDialer.Dial(u, http.Header{"Authorization": {"Bearer tok"}})
	if err != nil {
		t.Fatalf("dial %s: %v", path, err)
	}
	return serveFsDesk(t, ws)
}

func TestLoadHosts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "hosts.json")
	if h, err := LoadHosts(p); err != nil || len(h) != 0 {
		t.Fatalf("no file: %v %v", h, err)
	}
	_ = os.WriteFile(filepath.Join(dir, "box.token"), []byte("boxtok\n"), 0o600)
	write := func(s string) { _ = os.WriteFile(p, []byte(s), 0o600) }
	write(`{"hosts":{"box":{"url":"http://10.0.0.5:7477/","token_file":"box.token"},"inline":{"url":"https://b.example","token":"t"}}}`)
	h, err := LoadHosts(p)
	if err != nil || h["box"].Token != "boxtok" || h["inline"].Token != "t" {
		t.Fatalf("%v %v", h, err)
	}
	for bad, want := range map[string]string{
		`{"hosts":{"bad name":{"url":"http://x","token":"t"}}}`:           "bad name",
		`{"hosts":{"b":{"url":"http://u:p@x","token":"t"}}}`:              "no user",
		`{"hosts":{"b":{"url":"http://x?token=t","token":"t"}}}`:          "no user, query",
		`{"hosts":{"b":{"url":"ftp://x","token":"t"}}}`:                   "http://",
		`{"hosts":{"b":{"url":"http://x"}}}`:                              "no token",
		`{"hosts":{"b":{"url":"http://x","token_file":"missing.token"}}}`: "token_file",
	} {
		write(bad)
		if _, err := LoadHosts(p); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", bad, err, want)
		}
	}
}

// A probe's answer is kept briefly: /hosts does not ask every host each
// time a desk asks.
func TestHostsProbeCache(t *testing.T) {
	var n int
	var mu sync.Mutex
	far := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n++
		mu.Unlock()
		_, _ = w.Write([]byte(`{"rfdRevision":"x","agents":[]}`))
	}))
	defer far.Close()
	desk, deskHS := gateway(t, "desk", "tok", nil)
	_ = desk.SetHosts(map[string]HostConfig{"far": {URL: far.URL, Token: "t"}})
	var clock atomic.Int64 // how far the probe cache's clock is moved on
	old := probeNow
	probeNow = func() time.Time { return time.Now().Add(time.Duration(clock.Load())) }
	t.Cleanup(func() { probeNow = old })
	get(t, deskHS, "/hosts", nil)
	get(t, deskHS, "/hosts", nil)
	mu.Lock()
	if n != 1 {
		t.Errorf("probed %d times within probeFresh", n)
	}
	mu.Unlock()
	clock.Add(int64(probeFresh))
	get(t, deskHS, "/hosts", nil)
	mu.Lock()
	defer mu.Unlock()
	if n != 2 {
		t.Errorf("not probed again after probeFresh: %d", n)
	}
}
