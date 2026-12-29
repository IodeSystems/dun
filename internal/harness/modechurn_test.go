package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// A mode change is exposure only: at every scope, to direct, back to
// scripted and unset, no connection is stopped or started and no shell
// restarts; the server stays up. An instance change is another connection:
// one stop and one start.
func TestMode_ExposureOnlyNoChurn(t *testing.T) {
	ts := fakeMCPTools(t, "ping")
	h, _ := harness(t, func(c *Config) {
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
				return st.Mode
			}
		}
		t.Fatal("no vay")
		return ""
	}
	before := now()
	for _, scope := range []string{mcpserver.ScopeGlobal, mcpserver.ScopeProject, mcpserver.ScopeSession} {
		for _, m := range []string{mcpserver.ViaDirect, mcpserver.ViaScripted, ""} {
			if _, err := h.SetServerVia(ctx, "vay", scope, m); err != nil {
				t.Fatalf("%s %q: %v", scope, m, err)
			}
			want := mcpserver.Scripted
			if m == mcpserver.ViaDirect {
				want = mcpserver.Direct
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

// A scripted server may be agent (no shell holds it), and a built-in
// may be scripted or direct (D4). Legacy keeps its refusals.
func TestMode_NoShellOnlyRefusals(t *testing.T) {
	ts := fakeMCPTools(t, "ping")
	h, _ := harness(t, func(c *Config) {
		c.Servers = append(mcpserver.DefaultServers(c.Workspace, ""), mcpserver.Server{ID: "vay", URL: ts.URL, Via: mcpserver.ViaScripted})
	})
	ctx := context.Background()
	if _, err := h.SetServerInstance(ctx, "vay", mcpserver.ScopeGlobal, mcpserver.InstanceAgent); err != nil {
		t.Errorf("agent: %v", err)
	}
	for _, via := range []string{mcpserver.ViaDirect, mcpserver.ViaScripted} {
		if _, err := h.SetServerVia(ctx, mcpserver.ServerDocs, mcpserver.ScopeSession, via); err != nil {
			t.Errorf("built-in %s: %v", via, err)
		}
	}
	if _, err := h.SetServerVia(ctx, "vay", mcpserver.ScopeSession, mcpserver.ViaScripted); err != nil {
		t.Errorf("agent scripted: %v", err)
	}
	if _, err := h.SetServerVia(ctx, "vay", mcpserver.ScopeSession, "sideways"); err == nil {
		t.Error("a bad mode was taken")
	}
}

// D3 in the setter: on at global takes every instance; on at project or
// session refuses shared with a reason, and takes session and agent.
func TestMode_InstanceSetterByOnScope(t *testing.T) {
	if testing.Short() {
		t.Skip("27 server starts one after another (about 9 s, serial): not in -short")
	}
	ts := fakeMCPTools(t, "ping")
	for _, onAt := range []string{mcpserver.ScopeGlobal, mcpserver.ScopeProject, mcpserver.ScopeSession} {
		for _, inst := range []string{mcpserver.InstanceShared, mcpserver.InstanceSession, mcpserver.InstanceAgent} {
			for _, at := range []string{mcpserver.ScopeGlobal, mcpserver.ScopeProject, mcpserver.ScopeSession} {
				h, _ := harness(t, func(c *Config) {
					c.Servers = []mcpserver.Server{{ID: "vay", URL: ts.URL}}
				})
				ctx := context.Background()
				on := true
				if _, err := h.SetServerOn(ctx, "vay", onAt, &on); err != nil {
					t.Fatal(err)
				}
				_, err := h.SetServerInstance(ctx, "vay", at, inst)
				bad := onAt != mcpserver.ScopeGlobal && inst == mcpserver.InstanceShared
				if bad != (err != nil) {
					t.Errorf("on@%s instance %s@%s: err %v", onAt, inst, at, err)
				}
				if bad && err != nil && !strings.Contains(err.Error(), "shared is for a server on at global") {
					t.Errorf("on@%s: reason %q", onAt, err)
				}
			}
		}
	}
}
