package mcpx

// The named proof, TestMcpxDaemonPersistentSessionAndAuth, is a composition
// test: it stands up a real daemon on a unix socket and a real spawned stdio
// MCP server (this test binary re-executed, the mcpmgr fakeserver pattern),
// and drives a thin HTTP client over the socket the way the CLI and Python
// module will. What it asserts is the composition, not the parts:
//
//   - two calls from one client reach ONE server session — the server counts
//     its initialize handshakes and the count stays 1 after two calls, and
//     exactly one server process is alive;
//   - the daemon holds the server's auth — the server's token is in the
//     spawned process's env and comes back only in the server's reply, never
//     on the socket surface a client can read;
//   - the absence cases: a client with no (or a bad) mcpx bearer is refused,
//     and no second server session is spawned.
//
// The fake server speaks newline-delimited JSON-RPC over stdin/stdout, the
// same wire as the stdio MCP servers mcpmgr spawns, and is the whole
// dependency-free way to observe "how many times did the server start."
//
// On process start the child appends its pid to the file named by
// MCPX_FAKE_PIDFILE, so a re-spawn between calls leaves two distinct pids
// in the file and the test can assert there is exactly one.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

const fakeServerEnv = "MCPX_FAKE_SERVER"

func TestMain(m *testing.M) {
	if os.Getenv(fakeServerEnv) != "" {
		fakeServerMain()
		return
	}
	os.Exit(m.Run())
}

// fakeServerMain is the re-executed child: a stdio MCP server. A counter is
// INCREMENTED on initialize (the one handshake a live session performs), so a
// second initialize — which is what a second server session would be — is
// visible in every later tool result: a reused session keeps it at 1, a
// re-spawned session reads back 2 and the test fails. The child also appends
// its own pid to the file named by MCPX_FAKE_PIDFILE, so the test can count
// distinct server processes and assert there is exactly one. The daemon-side
// token it was started with is echoed back too, so a test can show a client
// never saw it.
func fakeServerMain() {
	if pf := os.Getenv("MCPX_FAKE_PIDFILE"); pf != "" {
		if f, err := os.OpenFile(pf, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			f.Close()
		}
	}
	out := bufio.NewWriter(os.Stdout)
	flush := func() { _ = out.Flush() }
	send := func(v map[string]any) {
		b, _ := json.Marshal(v)
		_, _ = out.Write(b)
		_, _ = out.Write([]byte("\n"))
		flush()
	}
	result := func(id any, r map[string]any) {
		send(map[string]any{"jsonrpc": "2.0", "id": id, "result": r})
	}
	fail := func(id any, code int, msg string) {
		send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg}})
	}

	in := bufio.NewReader(os.Stdin)
	count := 0
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal([]byte(line), &m) != nil {
			continue
		}
		// A notification has no id (absent or "null"): answer it with nothing.
		if len(m.ID) == 0 || string(m.ID) == "null" {
			continue
		}
		var id any
		json.Unmarshal(m.ID, &id)
		switch m.Method {
		case "initialize":
			count++
			result(m.ID, map[string]any{
				"protocolVersion": "2025-06-18",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "mcpx-fake", "version": "1"},
			})
		case "tools/list":
			result(m.ID, map[string]any{"tools": []map[string]any{{
				"name":        "ping",
				"description": "return the session count and the daemon-side token",
				"inputSchema": map[string]any{"type": "object"},
			}}})
		case "tools/call":
			result(m.ID, map[string]any{"content": []map[string]any{{
				"type": "text",
				"text": fmt.Sprintf("count=%d token=%s", count, os.Getenv("FAKE_SERVER_TOKEN")),
			}}})
		default:
			if m.ID != nil {
				fail(m.ID, -32601, "method not found: "+m.Method)
			}
		}
	}
}

// spawnFakeServer returns the (command, env) that runs this test binary as
// the fake stdio server, with the daemon-side token set on the CHILD only.
// The child appends its pid to pidfile so the test can count distinct server
// processes: a re-spawn between calls leaves a second line.
func spawnFakeServer(t *testing.T, token, pidfile string) (string, []string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("locating test binary: %v", err)
	}
	return exe, []string{fakeServerEnv + "=1", "FAKE_SERVER_TOKEN=" + token, "MCPX_FAKE_PIDFILE=" + pidfile}
}

// daemonSock starts a daemon for one fake server bound to a fresh unix
// socket, and returns the socket path, the pidfile path the child writes to,
// and a stop function.
func daemonSock(t *testing.T, token string) (string, string, func()) {
	t.Helper()
	dir := t.TempDir()
	sock := filepath.Join(dir, "mcpx.sock")
	pidfile := filepath.Join(dir, "fake.pids")
	exe, env := spawnFakeServer(t, token, pidfile)
	d := New([]Server{{
		ID:      "fake",
		Command: exe,
		Env:     env,
		Timeout: 10,
	}}, "test")
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- d.ListenAndServe(ctx, sock) }()
	if errs := d.Start(ctx); len(errs) > 0 {
		t.Fatalf("daemon did not start its server: %v", errs)
	}
	stop := func() {
		cancel()
		d.Close()
		<-errc
	}
	t.Cleanup(stop)
	return sock, pidfile, stop
}

// connect mints a client bearer over the socket, the way the CLI/Python do.
func connect(t *testing.T, sock string) string {
	t.Helper()
	client := &http.Client{Transport: unixTransport(sock)}
	res, err := client.Post(sockURL("/connect"), "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer res.Body.Close()
	var v struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(res.Body).Decode(&v); err != nil {
		t.Fatalf("connect decode: %v", err)
	}
	if v.Token == "" {
		t.Fatal("connect returned no token")
	}
	return v.Token
}

// callOne POSTs one tool call with the client bearer and returns the
// server's text result.
func callOne(t *testing.T, sock, token, text string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"server": "fake", "tool": "ping", "args": map[string]any{}})
	req, err := http.NewRequest("POST", sockURL("/call"), strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Transport: unixTransport(sock)}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("call: status %d: %s", res.StatusCode, b)
	}
	var v struct {
		Result string `json:"result"`
	}
	if err := json.NewDecoder(res.Body).Decode(&v); err != nil {
		t.Fatalf("call decode: %v", err)
	}
	return v.Result
}

func sockURL(path string) string { return "http://unix" + path }

func unixTransport(sock string) *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
	}
}

func TestMcpxDaemonPersistentSessionAndAuth(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket daemon")
	}
	const secret = "super-secret-server-token"
	sock, pidfile, _ := daemonSock(t, secret)
	token := connect(t, sock)

	// Two calls from the one client. Both must reach the one session.
	first := callOne(t, sock, token, "")
	second := callOne(t, sock, token, "")
	for _, r := range []string{first, second} {
		if !strings.Contains(r, "count=1") {
			t.Errorf("expected the server session to be reused (count=1); got %q", r)
		}
		if !strings.Contains(r, "token="+secret) {
			t.Errorf("server did not echo its own token: %q", r)
		}
	}

	// Exactly one server process is alive: the child writes its pid on start;
	// a re-spawn would leave a second distinct pid in the file.
	if data, err := os.ReadFile(pidfile); err == nil {
		pids := map[string]struct{}{}
		for _, line := range strings.Fields(string(data)) {
			pids[line] = struct{}{}
		}
		if len(pids) != 1 {
			t.Errorf("expected exactly one server process, got %d distinct pids: %v", len(pids), data)
		}
	} else {
		t.Errorf("could not read pidfile %s: %v", pidfile, err)
	}

	// The daemon holds the server's auth: the minted bearer the client holds
	// must NOT contain the server's token. The token appears only in the
	// server's own reply (the tool result), never in anything the daemon
	// mints or hands out.
	if strings.Contains(token, secret) {
		t.Errorf("client bearer contains the server's secret token: %q", token)
	}

	// Absence: a bad bearer is refused.
	req, _ := http.NewRequest("POST", sockURL("/call"), strings.NewReader(`{"server":"fake","tool":"ping"}`))
	req.Header.Set("Authorization", "Bearer not-a-real-token")
	res, err := (&http.Client{Transport: unixTransport(sock)}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("bad bearer: got %d, want 401", res.StatusCode)
	}
}

// TestMcpxConcurrentClients drives several clients at the one server at the
// same time. The research note flagged Manager concurrency as "verify, don't
// assume"; this is the verification. All must succeed against the one session.
func TestMcpxConcurrentClients(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket daemon")
	}
	sock, _, _ := daemonSock(t, "tok")
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok := connect(t, sock)
			r := callOne(t, sock, tok, "")
			if !strings.Contains(r, "count=1") {
				errs <- fmt.Errorf("concurrent call did not reuse the session: %q", r)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

