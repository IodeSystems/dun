package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/ctlmain"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/project"
)

// TestMain keeps every test off the real $DUN_HOME and ~/.claude: LoadServers reads the
// user server list from it, and a server someone added with /mcp add must
// not change what a test sees. It keeps them off the user's shared tool
// daemons too (isolateTools).
func TestMain(m *testing.M) {
	// Run by the name dunctl (binDir's link to this binary, on bash's
	// PATH): this test binary is dunctl, as dun is (internal/ctlmain), so
	// the CLI-through-bash tests need no dun built for them.
	if ctlmain.IsCmdName(os.Args[0]) {
		os.Exit(ctlmain.Main(os.Args[1:]))
	}
	if persona := os.Getenv(fakeBinEnv); persona != "" {
		fakeBinMain(persona) // a fake server or CLI (fakebin_test.go), not a test run
		return
	}
	// A temp dir of this process alone: the isolation tmp and the control
	// socket are <TMPDIR>/dun-<session id>/, and test session ids repeat
	// ("s"), so concurrent runs in other worktrees would take over each
	// other's sockets. /tmp when TMPDIR would push the socket path past the
	// 104-byte unix limit.
	base := os.TempDir()
	if len(base) > 40 {
		base = "/tmp"
	}
	home, err := os.MkdirTemp(base, "dun-th-")
	if err != nil {
		panic(err)
	}
	os.Setenv("TMPDIR", home)
	os.Setenv("DUN_HOME", home)
	// A loaded runner settles a cancelled child in more than the 5 s a wedge
	// guard allows; past it the child writes into a removed TempDir. Here a
	// slow close is only slow (subagent.go agentCloseGrace).
	agentCloseGrace = 2 * time.Minute
	// HOME too: a parallel test cannot t.Setenv one of its own, and the
	// shells and servers it starts must not reach the user's
	// (i_1m7rcydjs33e96z8aghtwq, 2026-12-07). Not TMPDIR itself: every
	// t.TempDir would be under ~ and shown as ~/….
	userHome := filepath.Join(home, "home")
	_ = os.Mkdir(userHome, 0o700)
	os.Setenv("HOME", userHome)
	userHomeDir = func() (string, error) { return home, nil } // and ~/.claude/skills
	isolateTools(home)
	// A worktree's removal drops its search index with `raglit drop-index`
	// (prune.go), and a raglit that finds no daemon starts one, detached
	// (its own session, parented to init when the command exits). The
	// prune tests reached the pinned raglit on PATH that way; a daemon
	// still starting when the run ended had not written daemon.json yet,
	// so stopTestRaglit missed it, and it outlived the run (2026-12-18: one
	// held the gate lock of the box's test runs for an hour). No test
	// needs the drop itself: none runs.
	dropIndex = func(string, string) {}
	code := m.Run()
	stopTestRaglit(home)
	os.RemoveAll(home)
	os.Exit(code)
}

// fakeMCP is a Streamable HTTP MCP server with one tool named like raglit's.
func fakeMCP(t *testing.T, token string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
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
		var result any
		switch msg.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{"name": "search", "description": "corp search"}}}
		case "tools/call":
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "corp result"}}}
		}
		w.Header().Set("Content-Type", "application/json")
		out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
		fmt.Fprint(w, string(out))
	}))
}

// /mcp remove takes the server's entries in this project's state and this
// session's sidecar with it, and leaves other servers and other projects.
func TestRemoveServer_ClearsProjectAndSessionEntries(t *testing.T) {
	testHome(t)
	ts := fakeMCP(t, "tok")
	defer ts.Close()
	repo, other := pruneRepo(t), pruneRepo(t)
	h := newNoteHarness(t)
	h.mgr, h.lastErr, h.lastStart = mcpmgr.NewManager(), map[string]string{}, map[string]time.Duration{}
	defer h.mgr.Close()
	h.Session = &agent.Session{}
	h.cfg.Servers = []mcpserver.Server{}
	h.cfg.Workspace = repo
	h.cfg.SessionFile = testSessionFile(t, t.TempDir())
	ctx := context.Background()

	if _, err := h.AddServer(ctx, mcpserver.Spec{ID: "corp", URL: ts.URL, Bearer: "tok"}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{repo, other} {
		if _, err := mcpserver.UpdateLocalServer(d, "corp", func(s *mcpserver.Spec) { s.Tools = map[string]bool{"search": false} }); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := setAutostart(repo, "keep", true); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SetServerOn(ctx, "corp", mcpserver.ScopeSession, boolp(true)); err != nil {
		t.Fatal(err)
	}
	cleared, err := h.RemoveServer("corp")
	if err != nil || len(cleared) != 2 {
		t.Fatalf("cleared %v %v", cleared, err)
	}
	f, _ := mcpserver.ReadConfig(filepath.Join(project.Resolve(repo).StateDir, project.LocalServersFile))
	if f == nil || len(f.Servers) != 1 || f.Servers[0].ID != "keep" {
		t.Errorf("this project's file: %+v", f)
	}
	f, _ = mcpserver.ReadConfig(filepath.Join(project.Resolve(other).StateDir, project.LocalServersFile))
	if f == nil || len(f.Servers) != 1 || f.Servers[0].ID != "corp" {
		t.Errorf("another project's file must stay: %+v", f)
	}
	if sw := mcpserver.LoadSessionServers(h.cfg.SessionFile); len(sw) != 0 {
		t.Errorf("session entries: %+v", sw)
	}
}

// isolateTools points the tools a test may start at dir instead of the user's
// shared daemons: a real poly-lsp-mcp (1be97d0 on) proxies to the per-user
// daemon under ~/.poly-lsp and $XDG_RUNTIME_DIR unless told not to, and
// raglit's config root is ~/.raglit. Without this, a test that reached a real
// binary would use — and could upgrade or restart — the user's own.
func isolateTools(dir string) {
	os.Setenv("POLY_LSP_NO_DAEMON", "1")
	os.Setenv("DUN_REGISTRY", "off")
	os.Setenv("POLY_LSP_HOME", dir+"/poly-lsp") // the daemon's own dir, once poly-lsp reads it
	os.Setenv("XDG_RUNTIME_DIR", dir)
	os.Setenv("RAGLIT_ROOT", dir+"/rag")
	// raglit's daemon: one on a port of this run's, never the shared
	// 127.0.0.1:7420. With only RAGLIT_ROOT, a raglit the tests started
	// used the person's daemon, or with none running started one on 7420
	// under the tests' root, which outlived them (2026-12-04 to 2026-12-10:
	// aw4's search was dead behind it, aw4 i_1m9h8vms0fh34qw3914dqf).
	if l, err := net.Listen("tcp", "127.0.0.1:0"); err == nil {
		os.Setenv("RAGLIT_DAEMON", "http://"+l.Addr().String())
		l.Close()
	}
}

// stopTestRaglit stops the raglit daemon the tests started under dir, by
// the pid in its state file; one that is not this run's is left alone.
func stopTestRaglit(dir string) {
	b, err := os.ReadFile(filepath.Join(dir, "rag", "daemon.json"))
	if err != nil {
		return
	}
	var st struct {
		PID  int    `json:"pid"`
		Root string `json:"root"`
	}
	if json.Unmarshal(b, &st) != nil || st.PID <= 1 || st.Root != filepath.Join(dir, "rag") {
		return
	}
	if p, err := os.FindProcess(st.PID); err == nil {
		_ = p.Signal(syscall.SIGTERM)
	}
}
