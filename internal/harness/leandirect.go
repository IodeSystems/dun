package harness

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// A lean server in direct mode (Server.LeanMode, read from its via switch):
// its tools are also in the model's tool list, named as in the default
// profile (modelToolName: a built-in's bare, any other "<id>__<tool>"),
// and bash still reaches it through mcpx. A scripted server's are not.
// With no server direct the tool list is bash, read and write, byte for
// byte as before. A mode change costs no connection (the server stays
// up): the list changes at the next rebuild, which waits for a turn to
// end (applyTools), and the model is told once (leanDirectDelta).

// leanDirectTools is the tools of the servers on and direct, the ones
// switched off left out, in model-name order (a stable list keeps the
// prompt's prefix).
func (h *Harness) leanDirectTools() []mcpmgr.MCPTool {
	h.srvMu.Lock()
	specs := slices.Clone(h.specs)
	h.srvMu.Unlock()
	direct := map[string]bool{}
	for _, s := range specs {
		if s.Autostart && s.LeanMode == mcpserver.LeanDirect && s.ID != mcpserver.ServerShell {
			direct[s.ID] = true
		}
	}
	if len(direct) == 0 {
		return nil
	}
	var out []mcpmgr.MCPTool
	for _, t := range filterTools(h.mcpTools(), specs) {
		if direct[t.ServerID] {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return modelToolName(out[i]) < modelToolName(out[j]) })
	return out
}

// leanMCPDispatch is the innermost dispatcher of a lean session: the
// direct servers' tools, routed to their servers; any other name is not a
// tool.
func (h *Harness) leanMCPDispatch(tools []mcpmgr.MCPTool, report func(string, map[string]any, string)) agent.ToolDispatcher {
	none := func(_ context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		return llm.TextResult(leanNoTool(tc.Function.Name, nil)), nil
	}
	if len(tools) == 0 {
		return none
	}
	var caller toolCaller = h.mgr
	if h.ownMgr != nil {
		caller = childCaller{h}
	}
	return mcpDispatcher(dunVarsCaller{caller, h}, tools, report, h.regain)
}

// leanNoTool is the reply to a call of a name that is not a tool here.
func leanNoTool(name string, direct map[string]bool) string {
	if len(direct) == 0 {
		return fmt.Sprintf("ERROR: no tool %q: the tools are bash, read and write", name)
	}
	return fmt.Sprintf("ERROR: no tool %q: the tools are bash, read, write and the MCP tools in your list", name)
}

// leanToolNameSet is the model names of tools.
func leanToolNameSet(tools []mcpmgr.MCPTool) map[string]bool {
	if len(tools) == 0 {
		return nil
	}
	out := make(map[string]bool, len(tools))
	for _, t := range tools {
		out[modelToolName(t)] = true
	}
	return out
}

// leanDirectDelta is the notice for what changed in the direct servers'
// tools since the last rebuild: per server, what changed (a mode change
// is named) and the tools that joined or left the list; "" when nothing
// did, and on the first build (the prompt and the list say it all).
func (h *Harness) leanDirectDelta(tools []mcpmgr.MCPTool) string {
	now := toolsByServer(tools)
	h.srvMu.Lock()
	modes := map[string]string{}
	for _, s := range h.specs {
		modes[s.ID] = s.LeanMode
	}
	h.srvMu.Unlock()
	h.lean.mu.Lock()
	prev, first := h.lean.directTools, !h.lean.directInit
	h.lean.directTools, h.lean.directInit = now, true
	h.lean.mu.Unlock()
	if first {
		return ""
	}
	var lines []string
	for _, id := range serverOrder(prev, now) {
		added, removed := missing(now[id], prev[id]), missing(prev[id], now[id])
		switch {
		case len(added) == 0 && len(removed) == 0:
			continue
		case len(prev[id]) == 0 && modes[id] == mcpserver.LeanDirect:
			lines = append(lines, fmt.Sprintf("%s is direct: its tools joined your list: %s", id, strings.Join(added, ", ")))
		case len(now[id]) == 0 && modes[id] == mcpserver.LeanScripted:
			lines = append(lines, fmt.Sprintf("%s is scripted: its tools left your list (`dunctl mcp %s` still reaches them): %s",
				id, id, strings.Join(removed, ", ")))
		case len(now[id]) == 0:
			lines = append(lines, fmt.Sprintf("%s is off: its tools left your list: %s", id, strings.Join(removed, ", ")))
		default:
			if len(added) > 0 {
				lines = append(lines, fmt.Sprintf("%s gained: %s", id, strings.Join(added, ", ")))
			}
			if len(removed) > 0 {
				lines = append(lines, fmt.Sprintf("%s lost: %s", id, strings.Join(removed, ", ")))
			}
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "Your tools changed: " + strings.Join(lines, "; ") + "."
}
