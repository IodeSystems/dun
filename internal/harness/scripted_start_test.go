package harness

import (
	"slices"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// A server configured scripted (via "shell", the default mode) at
// global with autostart on starts at Start and is reachable through mcpx:
// dun's resolve leaves Via "" and puts the mode in Mode, and its
// docs index as a direct server's do.
func TestScripted_GlobalViaShellStartsAtStart(t *testing.T) {
	ts := fakeMCPTools(t, "echo")
	h, _ := harness(t, func(c *Config) {
		on := true
		if _, err := mcpserver.UpsertUserServer("corp", func(s *mcpserver.Spec) {
			s.URL, s.Via, s.Autostart = ts.URL, mcpserver.ViaScripted, &on
		}); err != nil {
			t.Fatal(err)
		}
		c.Servers = []mcpserver.Server{}
	})
	s, err := h.knownServer("corp")
	if err != nil {
		t.Fatal(err)
	}
	if s.Via != "" || s.Mode != mcpserver.Scripted || !s.Autostart {
		t.Fatalf("resolved: via %q mode %q autostart %v", s.Via, s.Mode, s.Autostart)
	}
	h.WaitServers(t.Context())
	if !h.mgr.ServerStarted("corp") {
		t.Fatal("a scripted server was not started")
	}
	if !slices.Contains(modelTools(h), "corp__echo") || slices.Contains(listedTools(h), "corp__echo") {
		t.Errorf("mcpx %v, tool list %v: want it through mcpx only", modelTools(h), listedTools(h))
	}
	// Its docs index like any server's: dun is connected to it.
	if out, err := h.SyncMCPDocs(t.Context(), "corp"); err != nil || out != NoResources {
		t.Errorf("docs: %q %v", out, err)
	}
}
