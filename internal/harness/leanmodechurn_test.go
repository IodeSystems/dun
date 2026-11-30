package harness

import (
	"context"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// In lean a mode change is exposure only: at every scope, to direct, back to
// scripted and unset, no connection is stopped or started and no shell
// restarts; the server stays up. An instance change is another connection:
// one stop and one start.
func TestLeanMode_ExposureOnlyNoChurn(t *testing.T) {
	ts := fakeMCPTools(t, "ping")
	h, _ := leanHarness(t, func(c *Config) {
		c.Servers = []mcpserver.Server{{ID: "vay", URL: ts.URL}}
	})
	ctx := context.Background()
	on := true
	if _, err := h.SetServerOn(ctx, "vay", mcpserver.ScopeGlobal, &on); err != nil {
		t.Fatal(err)
	}
	if !h.mgr.ServerStarted("vay") {
		t.Fatal("vay did not start")
	}
	type counts struct{ stops, starts, shell int32 }
	now := func() counts {
		return counts{h.churn.stops.Load(), h.churn.starts.Load(), h.churn.shellRestarts.Load()}
	}
	mode := func() string {
		for _, st := range h.Servers() {
			if st.ID == "vay" {
				return st.LeanMode
			}
		}
		t.Fatal("no vay")
		return ""
	}
	before := now()
	for _, scope := range []string{mcpserver.ScopeGlobal, mcpserver.ScopeProject, mcpserver.ScopeSession} {
		for _, m := range []string{mcpserver.LeanDirect, mcpserver.LeanScripted, ""} {
			if _, err := h.SetServerLeanMode(ctx, "vay", scope, m); err != nil {
				t.Fatalf("%s %q: %v", scope, m, err)
			}
			want := m
			if want == "" {
				want = mcpserver.LeanScripted
			}
			if got := mode(); got != want {
				t.Errorf("%s %q: mode %q", scope, m, got)
			}
			if got := now(); got != before {
				t.Errorf("%s %q: churn %+v, want %+v", scope, m, got, before)
			}
			if !h.mgr.ServerStarted("vay") {
				t.Errorf("%s %q: vay is down", scope, m)
			}
		}
	}
	if _, err := h.SetServerInstance(ctx, "vay", mcpserver.ScopeGlobal, mcpserver.InstanceSession); err != nil {
		t.Fatal(err)
	}
	if got, want := now(), (counts{before.stops + 1, before.starts + 1, before.shell}); got != want {
		t.Errorf("instance change: churn %+v, want %+v", got, want)
	}
	if !h.mgr.ServerStarted("vay") {
		t.Error("vay is down after the instance change")
	}
}

// In lean a scripted server may be agent (no shell holds it), and a built-in
// may be direct (D4). A legacy session cannot set a lean mode.
func TestLeanMode_NoShellOnlyRefusals(t *testing.T) {
	ts := fakeMCPTools(t, "ping")
	h, _ := leanHarness(t, func(c *Config) {
		c.Servers = append(mcpserver.DefaultServers(c.Workspace, ""), mcpserver.Server{ID: "vay", URL: ts.URL, Via: mcpserver.ViaShell})
	})
	ctx := context.Background()
	if _, err := h.SetServerInstance(ctx, "vay", mcpserver.ScopeGlobal, mcpserver.InstanceAgent); err != nil {
		t.Errorf("agent: %v", err)
	}
	if _, err := h.SetServerLeanMode(ctx, mcpserver.ServerDocs, mcpserver.ScopeSession, mcpserver.LeanDirect); err != nil {
		t.Errorf("built-in direct: %v", err)
	}
	if _, err := h.SetServerLeanMode(ctx, "vay", mcpserver.ScopeSession, "sideways"); err == nil {
		t.Error("a bad mode was taken")
	}
	legacy := newServerHarness(t, mcpserver.Server{ID: "vay", URL: ts.URL})
	if _, err := legacy.SetServerLeanMode(ctx, "vay", mcpserver.ScopeSession, mcpserver.LeanDirect); err == nil {
		t.Error("a legacy session set a lean mode")
	}
}
