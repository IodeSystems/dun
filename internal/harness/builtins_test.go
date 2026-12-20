package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// /mcp shows exactly one built-in group, dun:core, holding bash, read
// and write (signal_state by the ungrouped fallback), always on. The
// legacy groups are gone: no dun:* id but dun:core exists.
func TestBuiltinGroups_OnlyCore(t *testing.T) {
	h, _ := harness(t)
	ctx := context.Background()

	groups := h.BuiltinGroups()
	if len(groups) != 1 || groups[0].ID != "dun:core" {
		t.Fatalf("BuiltinGroups: %+v", groups)
	}
	if !groups[0].Running || !groups[0].Auto || groups[0].Global != "on" {
		t.Errorf("dun:core is not always on: %+v", groups[0])
	}
	if groups[0].Tools != 4 {
		t.Errorf("dun:core tools = %d, want 4 (bash, read, write, signal_state)", groups[0].Tools)
	}

	tools, err := h.builtinTools("core")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools {
		names = append(names, tool.Name)
		if !tool.Enabled || tool.Server != "dun:core" || tool.Global != "on" {
			t.Errorf("tool %+v is not an always-on dun:core tool", tool)
		}
	}
	if got := strings.Join(names, ","); got != "bash,read,write,signal_state" {
		t.Errorf("builtinTools(core) = %s, want bash,read,write,signal_state", got)
	}
	if _, err := h.builtinTools("recap"); err == nil {
		t.Error("builtinTools(recap) succeeded: a legacy group still exists")
	}
	if _, err := h.ServerTools("dun:recap"); err == nil || !strings.Contains(err.Error(), `no server "dun:recap"`) {
		t.Errorf("ServerTools(dun:recap) err = %v, want no server", err)
	}
	if _, err := h.ServerTools("dun:core"); err != nil {
		t.Errorf("ServerTools(dun:core): %v", err)
	}

	// Turning dun:core off or unsetting it, group or tool, any scope,
	// is refused as always on; turning it on is a no-op.
	off, on := false, true
	for _, scope := range []string{mcpserver.ScopeGlobal, mcpserver.ScopeProject, mcpserver.ScopeSession} {
		if _, err := h.SetServerOn(ctx, "dun:core", scope, &off); err == nil || !strings.Contains(err.Error(), "always on") {
			t.Errorf("SetServerOn(dun:core, %s, off) err = %v, want always on", scope, err)
		}
		if _, err := h.SetServerOn(ctx, "dun:core", scope, nil); err == nil || !strings.Contains(err.Error(), "always on") {
			t.Errorf("SetServerOn(dun:core, %s, unset) err = %v, want always on", scope, err)
		}
		if _, err := h.SetServerOn(ctx, "dun:core", scope, &on); err != nil {
			t.Errorf("SetServerOn(dun:core, %s, on): %v", scope, err)
		}
		if _, _, err := h.SetToolOn("dun:core", "bash", scope, &off); err == nil || !strings.Contains(err.Error(), "always on") {
			t.Errorf("SetToolOn(dun:core, bash, %s, off) err = %v, want always on", scope, err)
		}
		if _, _, err := h.SetToolOn("dun:core", "bash", scope, nil); err == nil || !strings.Contains(err.Error(), "always on") {
			t.Errorf("SetToolOn(dun:core, bash, %s, unset) err = %v, want always on", scope, err)
		}
	}

	// A legacy dun:* id falls through to the unknown-server path.
	if _, err := h.SetServerOn(ctx, "dun:recap", mcpserver.ScopeSession, &off); err == nil || !strings.Contains(err.Error(), `no server "dun:recap"`) {
		t.Errorf("SetServerOn(dun:recap) err = %v, want no server", err)
	}
	if _, _, err := h.SetToolOn("dun:recap", "recap", mcpserver.ScopeSession, &off); err == nil || !strings.Contains(err.Error(), `no server "dun:recap"`) {
		t.Errorf("SetToolOn(dun:recap) err = %v, want no server", err)
	}
	if _, err := h.SetServerVia(ctx, "dun:recap", mcpserver.ScopeSession, "direct"); err == nil || !strings.Contains(err.Error(), `no server "dun:recap"`) {
		t.Errorf("SetServerVia(dun:recap) err = %v, want no server", err)
	}
	if _, err := h.SetServerInstance(ctx, "dun:recap", mcpserver.ScopeSession, "session"); err == nil || !strings.Contains(err.Error(), `no server "dun:recap"`) {
		t.Errorf("SetServerInstance(dun:recap) err = %v, want no server", err)
	}
}
