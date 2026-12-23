package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/mcpmgr"
)

// A bridged tool's definition carries its cheat sheet after the server's
// own description; a tool without one is untouched.
func TestMcpToolDefs_Enriches(t *testing.T) {
	parallel(t)
	defs := mcpToolDefs([]mcpmgr.MCPTool{
		{Name: "node_query", Description: "Query nodes."},
		{Name: "search", Description: "Search docs."},
	})
	byName := map[string]string{}
	for _, d := range defs {
		byName[d.Function.Name] = d.Function.Description
	}
	if q := byName["node_query"]; !strings.HasPrefix(q, "Query nodes.") || !strings.HasSuffix(q, toolDocs["node_query"]) {
		t.Fatalf("node_query: %q", q)
	}
	if byName["search"] != "Search docs." {
		t.Fatalf("non-enriched tool changed: %q", byName["search"])
	}
}

// The node_query cheat sheet exists to pre-empt two specific habits that
// dominate real failures — a bare file path, and a grep pattern quoted twice.
// If a future edit drops them, the docs stop earning their tokens.
func TestToolDocs_NodeQueryPreemptsTheCommonMistakes(t *testing.T) {
	parallel(t)
	doc := toolDocs["node_query"]
	if doc == "" {
		t.Fatal("node_query has no cheat sheet")
	}
	for _, want := range []string{
		"BARE PATH IS NOT A SELECTOR", // 25 of 39 recorded failures
		"path=cmd/dun/tui.go",         // the corrected form: copyable, and unquoted
		"ONE quoted arg",              // 8 of 39
		"~= is the regex op",          // [name^=[A-Z]] in the corpus
		"fixed set",                   // invented types
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("cheat sheet no longer mentions %q", want)
		}
	}
	// It rides in EVERY request, so it has to stay small.
	if len(doc) > 1200 {
		t.Errorf("cheat sheet is %d bytes — it is charged on every turn", len(doc))
	}
}

// And it must actually reach the model, appended to the server's description.
func TestToolDocs_ReachTheToolDefinition(t *testing.T) {
	parallel(t)
	defs := mcpToolDefs([]mcpmgr.MCPTool{{Name: "node_query", Description: "query nodes"}})
	if len(defs) != 1 {
		t.Fatal("expected one def")
	}
	if !strings.Contains(defs[0].Function.Description, "BARE PATH IS NOT A SELECTOR") {
		t.Error("the cheat sheet is not attached to the tool definition")
	}
}
