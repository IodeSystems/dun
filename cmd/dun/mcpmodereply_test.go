package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// /mcp mode that changes nothing is told apart from one that does, and the
// reply says why the value is what it is.
func TestViaUnchanged(t *testing.T) {
	def := harness.ServerState{ID: "vay", Via: mcpserver.ViaDirect, ViaFrom: mcpserver.ScopeGlobal}
	if !viaUnchanged(def, def, false) {
		t.Error("same state is a no-op")
	}
	if viaUnchanged(def, def, true) {
		t.Error("a shell restart is a change")
	}
	scripted := def
	scripted.Via, scripted.ViaGlobal = mcpserver.ViaShell, mcpserver.ViaShell
	if viaUnchanged(def, scripted, false) {
		t.Error("standalone to scripted is a change")
	}
	if got := modeReply("vay", mcpserver.ScopeGlobal, "", def, false, nil); !strings.Contains(got, "standalone (default)") {
		t.Errorf("%q", got)
	}
}

// A lean session answers a mode change and stores nothing.
func TestRunViaCmd_Lean(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ctx := context.Background()
	h, err := harness.Start(ctx, harness.Config{Workspace: t.TempDir(), Lean: true,
		Servers:     []mcpserver.Server{{ID: "vay", URL: "https://127.0.0.1:1/mcp"}},
		SessionFile: filepath.Join(t.TempDir(), "s.jsonl")})
	if err != nil {
		t.Skipf("no lean harness here: %v", err)
	}
	t.Cleanup(h.Close)
	if got := runViaCmd(ctx, h, []string{"vay", "scripted", "--global"}); !strings.HasPrefix(got, "vay: already scripted") || !strings.Contains(got, "mcpx") {
		t.Errorf("scripted: %q", got)
	}
	if got := runViaCmd(ctx, h, []string{"vay", "standalone", "--global"}); !strings.Contains(got, "nothing to switch") {
		t.Errorf("standalone: %q", got)
	}
	if f, _ := mcpserver.ReadConfig(mcpserver.UserServersFile()); f != nil && len(f.Servers) > 0 {
		t.Errorf("lean stored a mode: %+v", f.Servers)
	}
}
