package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// The pass-through worktree dun makes without --worktree is the directory
// itself: the prompt must not call it an isolated worktree. A real one (its
// own branch) still says so.
func TestSystemFor_ContainmentOnlyWhenIsolated(t *testing.T) {
	tools := []mcpmgr.MCPTool{{Name: "eval", ServerID: mcpserver.ServerShell}}
	inPlace := systemFor(tools, HostExec{Dir: "/w"}, &Worktree{Path: "/w"}, "", false)
	if strings.Contains(inPlace, "worktree") || strings.Contains(inPlace, "isolated") {
		t.Errorf("in place, the prompt claims isolation: %s", inPlace)
	}
	real := systemFor(tools, HostExec{Dir: "/w"}, &Worktree{Path: "/wt", Branch: "dun/1"}, "", false)
	if !strings.Contains(real, "Containment: git worktree at /wt") {
		t.Errorf("a real worktree is not named: %s", real)
	}
}

// --non-interactive leaves out the thinking titles, which only the TUI's thought line
// uses.
func TestSystemFor_BareDropsThinkingTitles(t *testing.T) {
	tools := []mcpmgr.MCPTool{{Name: "eval", ServerID: mcpserver.ServerShell}}
	if !strings.Contains(systemFor(tools, nil, nil, "", false), "**<what") {
		t.Error("a client-facing run lost the thinking titles")
	}
	if strings.Contains(systemFor(tools, nil, nil, "", true), "**<what") {
		t.Error("--non-interactive still asks for thinking titles")
	}
}

// Every run's work line says to finish, install what is missing, and check
// the task's requirements; --non-interactive adds that the model is alone.
func TestSystemFor_FinishAlwaysAloneOnlyNonInteractive(t *testing.T) {
	tools := []mcpmgr.MCPTool{{Name: "eval", ServerID: mcpserver.ServerShell}}
	for _, alone := range []bool{false, true} {
		s := systemFor(tools, nil, nil, "", alone)
		if !strings.Contains(s, "Treat data you were given as the only copy") {
			t.Errorf("alone=%v: no copy-first line", alone)
		}
		if !strings.Contains(s, "check each requirement the task states") {
			t.Errorf("alone=%v: no finish-and-check line", alone)
		}
		if strings.Contains(s, "You are on your own") != alone {
			t.Errorf("alone=%v: on-your-own line present=%v", alone, !alone)
		}
	}
}
