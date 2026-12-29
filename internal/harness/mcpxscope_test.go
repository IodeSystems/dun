package harness

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

// A server added at session scope is this session's alone; at project
// scope, this workspace's; removing it at that scope takes it away.
func TestAddServerAt_SessionAndProject(t *testing.T) {
	testHome(t)
	ts := fakeMCP(t, "tok")
	defer ts.Close()
	h := newNoteHarness(t)
	h.mgr, h.lastErr, h.lastStart = mcpmgr.NewManager(), map[string]string{}, map[string]time.Duration{}
	defer h.mgr.Close()
	h.Session = &agent.Session{}
	h.cfg.Servers = []mcpserver.Server{}
	h.cfg.Workspace = pruneRepo(t)
	ctx := context.Background()

	if _, err := h.AddServerAt(ctx, mcpserver.Spec{ID: "mine", URL: ts.URL, Bearer: "tok"}, mcpserver.ScopeSession); err != nil {
		t.Fatal(err)
	}
	if !h.mgr.ServerStarted("mine") {
		t.Fatal("a session server did not start")
	}
	if f, _ := mcpserver.ReadConfig(mcpserver.UserServersFile()); f != nil && len(f.Servers) > 0 {
		t.Errorf("a session add wrote the user list: %+v", f.Servers)
	}
	// Another session of the same workspace does not have it.
	all, _ := mcpserver.Resolve(h.cfg.Workspace, h.cfg.Workspace, "", nil, nil, nil)
	for _, s := range all {
		if s.ID == "mine" {
			t.Error("the session's server is in the files")
		}
	}
	if _, err := h.RemoveServerAt(ctx, "mine", mcpserver.ScopeSession); err != nil {
		t.Fatal(err)
	}
	if h.mgr.ServerStarted("mine") {
		t.Error("removed, still running")
	}

	path, err := h.AddServerAt(ctx, mcpserver.Spec{ID: "proj", URL: ts.URL, Bearer: "tok"}, mcpserver.ScopeProject)
	if err != nil || path == mcpserver.UserServersFile() || !h.mgr.ServerStarted("proj") {
		t.Fatalf("project add: %q %v", path, err)
	}
	if _, err := h.RemoveServerAt(ctx, "proj", mcpserver.ScopeProject); err != nil {
		t.Fatal(err)
	}
	if h.mgr.ServerStarted("proj") {
		t.Error("project server removed, still running")
	}
}

func TestMCPScope(t *testing.T) {
	parallel(t)
	testHome(t)
	ts := fakeMCP(t, "tok")
	defer ts.Close()
	h := newNoteHarness(t)
	h.mgr, h.lastErr, h.lastStart = mcpmgr.NewManager(), map[string]string{}, map[string]time.Duration{}
	defer h.mgr.Close()
	h.Session = &agent.Session{}
	h.cfg.Servers = []mcpserver.Server{}
	ctx := context.Background()
	spec, _ := json.Marshal(mcpserver.Spec{URL: ts.URL, Bearer: "tok"})
	code := func(err error) string {
		var pe *protocol.Error
		if errors.As(err, &pe) {
			return pe.Code
		}
		return ""
	}
	if _, err := h.MCPScope(ctx, true, protocol.ScopeParams{Op: "add", Server: "s", Spec: spec}); code(err) != protocol.CodeNotAllowed {
		t.Errorf("child: %v", err)
	}
	// A grant that names other servers (--mcp-servers): not added, not on.
	h.cfg.MCPServers = []string{"docs"}
	if _, err := h.MCPScope(ctx, false, protocol.ScopeParams{Op: "add", Server: "s", Spec: spec}); code(err) != protocol.CodeNotAllowed || h.mgr.ServerStarted("s") {
		t.Errorf("not granted: %v", err)
	}
	if got := withoutDirServers([]mcpserver.Server{{ID: "docs"}, {ID: "s"}}, h.cfg); len(got) != 1 || got[0].ID != "docs" {
		t.Errorf("the grant's servers: %+v", got)
	}
	h.cfg.MCPServers = nil
	r, err := h.MCPScope(ctx, false, protocol.ScopeParams{Op: "add", Server: "s", Spec: spec})
	if err != nil || !h.mgr.ServerStarted("s") {
		t.Fatalf("add: %+v %v", r, err)
	}
	if _, err := h.MCPScope(ctx, false, protocol.ScopeParams{Op: "disable", Server: "s"}); err != nil || h.mgr.ServerStarted("s") {
		t.Errorf("disable: %v", err)
	}
	if _, err := h.MCPScope(ctx, false, protocol.ScopeParams{Op: "enable", Server: "nope"}); code(err) != protocol.CodeUnknownServer {
		t.Errorf("unknown: %v", err)
	}
	if _, err := h.MCPScope(ctx, false, protocol.ScopeParams{Op: "frob", Server: "s"}); code(err) != protocol.CodeBadRequest {
		t.Errorf("bad op: %v", err)
	}
	if _, err := h.MCPScope(ctx, false, protocol.ScopeParams{Op: "remove", Server: "s"}); err != nil {
		t.Errorf("remove: %v", err)
	}
}
