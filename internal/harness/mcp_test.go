package harness

import (
	"testing"

	"github.com/iodesystems/agentkit/mcpmgr"
)

// A bridged tool's definition is the server's own description, as it said
// it.
func TestMcpToolDefs_KeepsTheServersDescription(t *testing.T) {
	parallel(t)
	defs := mcpToolDefs([]mcpmgr.MCPTool{
		{Name: "query", Description: "Query nodes."},
		{Name: "search", Description: "Search docs."},
	})
	byName := map[string]string{}
	for _, d := range defs {
		byName[d.Function.Name] = d.Function.Description
	}
	if byName["query"] != "Query nodes." || byName["search"] != "Search docs." {
		t.Fatalf("descriptions changed: %q", byName)
	}
}
