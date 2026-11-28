package harness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// Lean off (the default): the tool list, the system prompt, the servers
// (mcpshell's args with them) and exec's environment are as they were
// before lean mode. The prompt and the tool names are pinned for a fixed
// config, with the workspace's path taken out.
func TestLean_OffUnchanged(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	h, err := Start(context.Background(), Config{Workspace: ws, SessionFile: filepath.Join(t.TempDir(), "s.jsonl"),
		Client: &scriptRunner{}, Exec: &HostShell{Dir: ws}, NonInteractive: true, Servers: []mcpserver.Server{}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	names := strings.Join(h.ToolNames(), ",")
	if names != "agent,exec,file_edit,file_read,file_write,jobs,plan_add,plan_close,plan_show,plan_update,recap" {
		t.Errorf("tool names: %s", names)
	}
	sys := strings.ReplaceAll(h.Session.System, ws, "<ws>")
	sum := sha256.Sum256([]byte(sys))
	if got := hex.EncodeToString(sum[:]); got != leanOffSystemSum {
		t.Errorf("the default system prompt changed: %d bytes, sha256 %s\n%s", len(sys), got, sys)
	}
	if h.lean.srv != nil || h.lean.token != "" {
		t.Error("a control socket without lean")
	}
	// As on host-functions: DUN_HARNESS and DUN_SESSION_ID, nothing more.
	if env := h.cfg.Exec.(*HostShell).Env; len(env) != 2 || env[0] != "DUN_HARNESS="+filepath.Join(os.TempDir(), "dun-s", "harness.json") || env[1] != "DUN_SESSION_ID=s" {
		t.Errorf("exec env: %v", env)
	}
	servers := mcpserver.DefaultServers(ws, "")
	if got := withoutDirServers(servers, Config{Workspace: ws}); !slices.EqualFunc(got, servers, func(a, b mcpserver.Server) bool {
		return a.ID == b.ID && slices.Equal(a.Args, b.Args)
	}) {
		t.Error("lean off changed the servers")
	}
	// Lean on: every server but the shell; a scripted one is connected
	// directly (leanServers).
	scripted := append(slices.Clone(servers), mcpserver.Server{ID: "gh", Command: "gh-mcp", Via: mcpserver.ViaShell})
	got := withoutDirServers(scripted, Config{Workspace: ws, Lean: true})
	if len(got) != len(scripted)-1 || slices.ContainsFunc(got, func(s mcpserver.Server) bool { return s.ID == mcpserver.ServerShell || s.Via != "" }) {
		t.Errorf("lean on: servers %v", got)
	}
}

// leanOffSystemSum is the default prompt of TestLean_OffUnchanged's config,
// measured on host-functions (9c48957) before lean mode.
const leanOffSystemSum = "2e4f4abdac537f2111f9c698e0021f57ad8bd80ffa3ec7cb0fe0a2ebed662d32"
