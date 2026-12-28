package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/dun/internal/dund"

	"github.com/iodesystems/std/testwait"
)

// The desk on a plain local origin: dun-acp serve with no relay, no
// system and no hosts.json, on 127.0.0.1 and on a LAN address. The
// gateway is started through startGateway, the builder serve itself
// uses; the only credential is its token, made on first use.

const localDeskFakeEnv = "DUN_ACP_LOCALDESK_FAKE"

func TestMain(m *testing.M) {
	if os.Getenv(localDeskFakeEnv) != "" {
		localDeskFakeAgent()
		return
	}
	if os.Getenv(fakeGatewayEnv) != "" {
		fakeGateway() // proof_test.go
		return
	}
	os.Exit(m.Run())
}

// localDeskFakeAgent is a minimal ACP agent on stdio: initialize,
// session/new and session/prompt, answering a prompt with the prompt's
// first text block echoed back as "hi: <text>".
func localDeskFakeAgent() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 32<<20)
	out := json.NewEncoder(os.Stdout)
	send := func(v map[string]any) { v["jsonrpc"] = "2.0"; _ = out.Encode(v) }
	n := 0
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(in.Bytes(), &m); err != nil {
			continue
		}
		switch m.Method {
		case "initialize":
			send(map[string]any{"id": m.ID, "result": map[string]any{
				"protocolVersion":   1,
				"agentCapabilities": map[string]any{},
				"agentInfo":         map[string]any{"name": "localfake", "version": "1"}}})
		case "session/new":
			n++
			send(map[string]any{"id": m.ID, "result": map[string]any{"sessionId": fmt.Sprintf("s%d", n)}})
		case "session/prompt":
			var p struct {
				SessionID string `json:"sessionId"`
				Prompt    []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(m.Params, &p)
			text := ""
			for _, b := range p.Prompt {
				if b.Type == "text" {
					text = b.Text
					break
				}
			}
			send(map[string]any{"method": "session/update", "params": map[string]any{
				"sessionId": p.SessionID,
				"update": map[string]any{"sessionUpdate": "agent_message_chunk",
					"content": map[string]any{"type": "text", "text": "hi: " + text}}}})
			send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
		default:
			if m.ID != nil {
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "method not found: " + m.Method}})
			}
		}
	}
}

// noEngines is a dund spawner that starts none.
type noEngines struct{}

func (noEngines) Spawn(string, []string) (dund.Engine, error) {
	return nil, fmt.Errorf("no engines here")
}

// withDund points DUN_HOME at a short temp home and, with up, serves an
// in-process dund on its socket: a gateway needs one beside it, or it is
// in setup mode (internal/acpgw setup.go).
func withDund(t *testing.T, up bool) {
	t.Helper()
	dh, err := os.MkdirTemp("", "ld") // a short path: a unix socket's is bounded
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dh) })
	t.Setenv("DUN_HOME", dh)
	if !up {
		return
	}
	svc, err := dund.New(filepath.Join(dh, "dund"), noEngines{})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", filepath.Join(dh, "dund.sock"))
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = dund.NewServer(svc, dund.UnixPeer).Serve(ln) }()
	t.Cleanup(func() { ln.Close(); svc.Close() })
}

// With no dund beside it, serve's gateway is in setup mode only: /agents
// lists no agent and says why (no dun here: the only agent is a fake, and
// detection is off, so nothing to install it from), and the agent's route
// is refused.
func TestLocalDeskWithNoDundIsSetupMode(t *testing.T) {
	withDund(t, false)
	base, token, cleanup := startLocalDesk(t, "127.0.0.1:0")
	defer cleanup()
	req, _ := http.NewRequest(http.MethodGet, base+"/agents", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var ans struct {
		Agents []json.RawMessage `json:"agents"`
		Dund   *struct {
			Up      bool   `json:"up"`
			Say     string `json:"say"`
			Problem string `json:"problem"`
			Action  string `json:"action"`
		} `json:"dund"`
	}
	decode(t, resp, &ans)
	if len(ans.Agents) != 0 || ans.Dund == nil || ans.Dund.Up || ans.Dund.Say != "dund isn't running on local" || ans.Dund.Problem != "missing" {
		t.Fatalf("/agents with no dund: %+v %+v", ans.Agents, ans.Dund)
	}
	_, r, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/a/localfake/acp", http.Header{"Authorization": {"Bearer " + token}})
	if err == nil || r == nil || r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("/a/localfake/acp with no dund: %v %v", r, err)
	}
}

func TestDeskIsUsableOnAPlainLocalOrigin(t *testing.T) {
	withDund(t, true)
	t.Run("loopback", func(t *testing.T) {
		base, token, cleanup := startLocalDesk(t, "127.0.0.1:0")
		defer cleanup()
		checkLocalDesk(t, base, token)
	})
	t.Run("lan", func(t *testing.T) {
		ip, ok := lanIPv4()
		if !ok {
			t.Skip("no non-loopback IPv4 address on this machine")
		}
		base, token, cleanup := startLocalDesk(t, net.JoinHostPort(ip.String(), "0"))
		defer cleanup()
		if host, _, err := net.SplitHostPort(strings.TrimPrefix(base, "http://")); err != nil || host != ip.String() {
			t.Fatalf("LAN case bound on %s, want %s", base, ip)
		}
		checkLocalDesk(t, base, token)
	})
}

// startLocalDesk writes a home with only agents.json (one fake agent)
// and a minimal desk, then starts the gateway the way serve does with
// no relay, no system and no hosts.json: detect off, no OIDC, no relay
// URL. It returns the base URL, the gateway's token and a cleanup.
func startLocalDesk(t *testing.T, addr string) (string, string, func()) {
	t.Helper()
	home := t.TempDir()
	desk := t.TempDir()
	if err := os.WriteFile(filepath.Join(desk, "index.html"),
		[]byte("<!doctype html><title>local desk</title><body>local desk</body>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{"agent_servers": map[string]any{"localfake": map[string]any{
		"command": exe, "env": map[string]string{localDeskFakeEnv: "1"}}}}
	b, _ := json.Marshal(cfg)
	if err := os.WriteFile(filepath.Join(home, "agents.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv, ln, s, sysHost, err := startGateway(ctx, home, gatewayOpts{
		addr: addr, desk: desk, name: "local", detect: false, relayURL: "",
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	// startGateway returns with ln bound (net.Listen), so a connection
	// made now is accepted once Serve runs: no wait for readiness.
	base := "http://" + ln.Addr().String()
	resp, err := http.Get(base + "/")
	if err != nil {
		cancel()
		t.Fatalf("gateway at %s: GET /: %v", base, err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("gateway at %s: GET / = %d", base, resp.StatusCode)
	}
	tb, err := os.ReadFile(filepath.Join(home, "token"))
	if err != nil || strings.TrimSpace(string(tb)) == "" {
		cancel()
		t.Fatalf("gateway made no token: %v", err)
	}
	cleanup := func() {
		cancel()
		sctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second) // testlint:timer a shutdown grace in cleanup, not a failure
		_ = srv.Shutdown(sctx)
		ccancel()
		s.Close()
	}
	if sysHost.Joined() || sysHost.Relay() != "" || sysHost.Label() != "" {
		cleanup()
		t.Fatalf("no-system start joined a system: joined=%v relay=%q label=%q", sysHost.Joined(), sysHost.Relay(), sysHost.Label())
	}
	for _, f := range []string{"hosts.json", "system.json"} {
		if _, err := os.Stat(filepath.Join(home, f)); err == nil {
			cleanup()
			t.Fatalf("no-system start created %s", f)
		}
	}
	return base, strings.TrimSpace(string(tb)), cleanup
}

func checkLocalDesk(t *testing.T, base, token string) {
	t.Helper()
	client := &http.Client{Timeout: 10 * time.Second}
	// The desk's page needs no credential.
	resp, err := client.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "local desk") {
		t.Fatalf("GET /: %d %q", resp.StatusCode, body)
	}
	// /agents asks only for the gateway's token.
	for _, tc := range []struct {
		name string
		auth string
		want int
	}{
		{"no token", "", http.StatusUnauthorized},
		{"wrong token", "Bearer wrong", http.StatusUnauthorized},
		{"token", "Bearer " + token, http.StatusOK},
	} {
		req, _ := http.NewRequest(http.MethodGet, base+"/agents", nil)
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Fatalf("/agents %s: %d, want %d", tc.name, resp.StatusCode, tc.want)
		}
	}
	req, _ := http.NewRequest(http.MethodGet, base+"/agents", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var ans struct {
		Host   string `json:"host"`
		Agents []struct {
			Name string `json:"name"`
		} `json:"agents"`
	}
	decode(t, resp, &ans)
	if ans.Host != "local" {
		t.Fatalf("/agents host %q", ans.Host)
	}
	found := false
	for _, a := range ans.Agents {
		found = found || a.Name == "localfake"
	}
	if len(ans.Agents) < 1 || !found {
		t.Fatalf("/agents agents %v: localfake missing", ans.Agents)
	}
	// /hosts lists only this host: no other hosts were configured.
	req, _ = http.NewRequest(http.MethodGet, base+"/hosts", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var hosts struct {
		Hosts []struct {
			Name string `json:"name"`
			Self bool   `json:"self"`
		} `json:"hosts"`
	}
	decode(t, resp, &hosts)
	if len(hosts.Hosts) != 1 || !hosts.Hosts[0].Self || hosts.Hosts[0].Name != "local" {
		t.Fatalf("/hosts %v: want only self", hosts.Hosts)
	}
	// The token is traded for a cookie at /login, and the cookie then
	// authorizes: no sign-in, no relay, no other credential.
	jar, _ := cookiejar.New(nil)
	loginClient := &http.Client{Timeout: 10 * time.Second, Jar: jar}
	resp, err = loginClient.Post(base+"/login", "text/plain", strings.NewReader("wrong"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("login with wrong token: %d", resp.StatusCode)
	}
	resp, err = loginClient.Post(base+"/login", "text/plain", strings.NewReader(token))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("login: %d", resp.StatusCode)
	}
	resp, err = loginClient.Get(base + "/agents")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/agents with login cookie: %d", resp.StatusCode)
	}
	// A session against this host's agent answers over ACP.
	wsURL := "ws" + strings.TrimPrefix(base, "http") + "/a/localfake/acp"
	ws, resp, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Authorization": {"Bearer " + token}})
	if err != nil {
		t.Fatalf("dial ACP without a token path: %v (status %v)", err, resp)
	}
	defer ws.Close()
	id := 0
	send := func(method string, params any) int {
		id++
		if err := ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	type rpcMsg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	next := func() rpcMsg {
		t.Helper()
		var got rpcMsg // fresh: a reused struct keeps the last message's Error
		_ = ws.SetReadDeadline(testwait.Deadline(t))
		if err := ws.ReadJSON(&got); err != nil {
			t.Fatalf("read: %v", err)
		}
		return got
	}
	waitResponse := func(wantID int, what string) rpcMsg {
		t.Helper()
		for i := 0; i < 50; i++ {
			g := next()
			if g.Method == "" && string(g.ID) == fmt.Sprint(wantID) {
				if g.Error != nil {
					t.Fatalf("%s error: %s", what, g.Error)
				}
				return g
			}
		}
		t.Fatalf("no %s response", what)
		return rpcMsg{}
	}
	waitResponseRaw := func(wantID int, what string) rpcMsg {
		t.Helper()
		for i := 0; i < 50; i++ {
			g := next()
			if g.Method == "" && string(g.ID) == fmt.Sprint(wantID) {
				return g
			}
		}
		t.Fatalf("no %s response", what)
		return rpcMsg{}
	}
	waitResponse(send("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}}), "initialize")
	// An agent other than dun starts only after the person's yes: the
	// first session/new is refused asking for zdr_confirmation, and the
	// retry carrying _meta.dun.withoutZdr goes (externalagent.go).
	g := waitResponseRaw(send("session/new", map[string]any{"cwd": t.TempDir(), "mcpServers": []any{}}), "session/new")
	if g.Error == nil || !strings.Contains(string(g.Error), `"need":"zdr_confirmation"`) {
		t.Fatalf("unconfirmed session/new: %s", g.Error)
	}
	g = waitResponseRaw(send("session/new", map[string]any{"cwd": t.TempDir(), "mcpServers": []any{},
		"_meta": map[string]any{"dun": map[string]any{"withoutZdr": true}}}), "session/new")
	if g.Error != nil {
		t.Fatalf("confirmed session/new: %s", g.Error)
	}
	var nr struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(g.Result, &nr); err != nil || nr.SessionID == "" {
		t.Fatalf("session/new: %s", g.Result)
	}
	pid := send("session/prompt", map[string]any{"sessionId": nr.SessionID,
		"prompt": []any{map[string]any{"type": "text", "text": "hello local"}}})
	replied := false
	for i := 0; i < 50; i++ {
		g := next()
		if g.Method == "session/update" && strings.Contains(string(g.Params), "hi: hello local") {
			replied = true
			continue
		}
		if g.Method == "" && string(g.ID) == fmt.Sprint(pid) {
			if g.Error != nil {
				t.Fatalf("session/prompt error: %s", g.Error)
			}
			break
		}
	}
	if !replied {
		t.Fatalf("prompt got no reply chunk")
	}
}

func decode(t *testing.T, resp *http.Response, v any) {
	t.Helper()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d: %s", resp.StatusCode, b)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

func lanIPv4() (net.IP, bool) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, false
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ip, _, err := net.ParseCIDR(a.String())
			if err != nil {
				continue
			}
			if ip.To4() != nil && !ip.IsLoopback() && !ip.IsUnspecified() {
				return ip.To4(), true
			}
		}
	}
	return nil, false
}
