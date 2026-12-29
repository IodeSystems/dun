package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// A shared server (one connection in dund) is up within the servers'
// grace: the engine reads dund's mcp_share reply while Start waits for its
// servers. Until 2026-12-27 a peer_reply waited behind the peer handler,
// installed after Start: the reply was read once the grace ran out, so
// every start under dund with a shared server waited the whole grace
// (5 s) and the ready event listed the server starting.
func TestEngine_SharedServerAnswersWithinTheGrace(t *testing.T) {
	t.Parallel() // runs dun (testDun): its own process and env
	sharedStartReady(t, false)
}

// dund writes a session's first message before it answers the engine's
// mcp_share. Until 2026-12-28 the engine's input reader stopped on that
// message (nothing takes one before harness.Start returns), and the reply
// behind it was read once the grace ran out: the ready event listed the
// server starting. The message waits in the input's queue now.
func TestEngine_SharedServerAnswersBehindAFirstMessage(t *testing.T) {
	t.Parallel() // runs dun (testDun): its own process and env
	sharedStartReady(t, true)
}

// sharedStartReady starts an engine under a fake dund (the test) with one
// shared server and checks the server is running at ready. first: the fake
// dund writes a user message before anything else.
func sharedStartReady(t *testing.T, first bool) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &msg)
		if len(msg.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any = map[string]any{}
		switch msg.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{"name": "a", "inputSchema": map[string]any{"type": "object"}}}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
	}))
	defer upstream.Close()
	llm := httptest.NewServer(http.NotFoundHandler()) // no window, no turn: the start is the test
	defer llm.Close()

	home := t.TempDir()
	cfg := `{"servers":[{"id":"el","url":"` + upstream.URL + `","autostart":true}]}`
	if err := os.WriteFile(filepath.Join(home, "mcp.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(testDun(t), "--engine", "--no-suggest")
	cmd.Dir = t.TempDir()
	cmd.Env = append(noGitEnv(), "DUN_HOME="+home, "HOME="+home, "DUN_REGISTRY=off", "DUN_NO_AUTOBUILD=1",
		"DUN_MEMORY=0", "DUN_CODE_SEARCH=0", "DUN_USER_RULES=0", "DUN_NO_BROWSER=1", "POLY_LSP_NO_DAEMON=1",
		"DUN_URL="+llm.URL+"/v1", "DUN_MODEL=m", "DUN_LLM_KEY=k", "DUN_CHILD=", "DUN_DUND=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stdin.Close()
		_ = cmd.Process.Kill() // this test's own engine, by its handle
		_ = cmd.Wait()
	}()
	if first {
		if _, err := io.WriteString(stdin, `{"type":"user","content":"hi"}`+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	events := make(chan proto.Event, 256)
	go func() {
		defer close(events)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
		for sc.Scan() {
			var ev proto.Event
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				events <- ev
			}
		}
	}()
	// The test is dund: it answers the share with the upstream itself, and
	// waits for ready.
	var ready *proto.Ready
	shared := false
	for ready == nil {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatal("the engine ended before ready")
			}
			switch p := ev.Payload.(type) {
			case *proto.PeerRequest:
				if p.Op != "mcp_share" {
					continue
				}
				shared = true
				rep, _ := json.Marshal(proto.PeerReply{RID: p.RID, Share: &proto.McpShareRep{URL: upstream.URL, Bearer: "b", Key: "k"}})
				line := `{"type":"peer_reply",` + strings.TrimPrefix(string(rep), "{") + "\n"
				if _, err := io.WriteString(stdin, line); err != nil {
					t.Fatal(err)
				}
			case *proto.Ready:
				ready = p
			}
		case <-testwait.After(t):
			t.Fatal("no ready")
		}
	}
	if st := ready.Startup; st != nil { // the start's ledger, for a reader comparing runs
		for _, p := range st.Phases {
			if p.Name == "built-in servers" {
				t.Logf("startup %d ms, built-in servers %d ms", st.TotalMS, p.MS)
			}
		}
	}
	if !shared {
		t.Fatal("the engine asked dund for no shared server")
	}
	for _, s := range ready.Servers {
		if s.ID == "el" {
			if !s.Running {
				t.Fatalf("at ready the shared server is not running: %+v", s)
			}
			return
		}
	}
	t.Fatalf("no el in ready's servers %+v", ready.Servers)
}
