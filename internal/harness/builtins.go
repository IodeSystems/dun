package harness

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/iodesystems/agentkit/llm"
)

// dun's own tools in /mcp: exactly one group, dun:core, holding bash,
// read and write (signal_state falls into it by the ungrouped-tool
// fallback in groupOfTool). It is always on: without it a session
// cannot run a command or read or write files, so there is no switch
// and no builtins.json — a switch attempt is refused (mcpscope.go).
// The row is display only: rebuild() appends bash, read and write
// unconditionally, so the listing never changed the model's tool set.
//
// The builtinDefs snapshot in tools.go (HandTools) is the source of
// the row; it is unaffected by this display.

const (
	// BuiltinPrefix starts a built-in group's row id in /mcp: "dun:core".
	BuiltinPrefix = "dun:"
	builtinCore   = "core"
)

type builtinGroup struct {
	name, desc string
	tools      []string // names; a trailing _ (file_, plan_) is a prefix
}

var builtinGroups = []builtinGroup{
	{builtinCore, "dun's core: run a command, read and write files, and the session's own state — always on",
		[]string{"bash", "read", "write"}},
}

// groupOfTool is the group a built-in tool is in; core when none names it.
func groupOfTool(name string) string {
	for _, g := range builtinGroups {
		for _, t := range g.tools {
			if name == t || strings.HasSuffix(t, "_") && strings.HasPrefix(name, t) {
				return g.name
			}
		}
	}
	return builtinCore
}

func builtinGroupNamed(name string) (builtinGroup, bool) {
	for _, g := range builtinGroups {
		if g.name == name {
			return g, true
		}
	}
	return builtinGroup{}, false
}

// BuiltinGroups is a row per group for /mcp's table: on, where decided, the
// tools on and what their definitions cost. Only dun:core remains, always on.
func (h *Harness) BuiltinGroups() []ServerState {
	h.builtinMu.Lock()
	defs := slices.Clone(h.builtinDefs)
	h.builtinMu.Unlock()
	var out []ServerState
	for _, g := range builtinGroups {
		var n, cost int
		for _, d := range defs {
			if groupOfTool(d.Function.Name) != g.name {
				continue
			}
			n++
			cost += h.defTokens(d)
		}
		if n == 0 {
			continue // none of its tools in this session
		}
		out = append(out, ServerState{ID: BuiltinPrefix + g.name, Running: true, Auto: true, Tools: n, Cost: cost,
			Description: g.desc, Proto: "dun", Global: "on"})
	}
	return out
}

func (h *Harness) defTokens(d llm.ToolDef) int {
	b, err := json.Marshal(d)
	if err != nil {
		return 0
	}
	return h.meter.Estimate(string(b))
}

// builtinTools is ServerTools for a built-in group.
func (h *Harness) builtinTools(group string) ([]ToolInfo, error) {
	if _, ok := builtinGroupNamed(group); !ok {
		return nil, fmt.Errorf("no built-in group %q", group)
	}
	h.builtinMu.Lock()
	defs := slices.Clone(h.builtinDefs)
	h.builtinMu.Unlock()
	var out []ToolInfo
	for _, d := range defs {
		if groupOfTool(d.Function.Name) != group {
			continue
		}
		schema, _ := json.MarshalIndent(d.Function.Parameters, "", "  ")
		out = append(out, ToolInfo{Server: BuiltinPrefix + group, Name: d.Function.Name, Description: d.Function.Description,
			Schema: string(schema), Tokens: h.defTokens(d), Enabled: true, Global: "on"})
	}
	return out, nil
}

// builtinID splits "dun:core" into "core"; ok false for a server id.
func builtinID(id string) (string, bool) {
	return strings.CutPrefix(id, BuiltinPrefix)
}
