package main

import (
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
