package schema

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

func toolsFixture(t *testing.T) protocol.ToolsResult {
	t.Helper()
	b, err := os.ReadFile("../testdata/calls/05-tools.json")
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Reply protocol.Reply `json:"reply"`
	}
	var r protocol.ToolsResult
	if err := json.Unmarshal(b, &c); err != nil || json.Unmarshal(c.Reply.Result, &r) != nil || len(r.Tools) == 0 {
		t.Fatalf("fixture: %v", err)
	}
	return r
}

// An mcp.tools result and the same tools as an MCP tools/list give Docs
// with the protocol's hashes.
func TestDocHashesAreTheProtocols(t *testing.T) {
	r := toolsFixture(t)
	docs, err := FromTools(r)
	if err != nil {
		t.Fatal(err)
	}
	if ToolsHash(docs) != r.ToolsHash {
		t.Errorf("tools hash %s, want %s", ToolsHash(docs), r.ToolsHash)
	}
	var list []map[string]any
	for i, tl := range r.Tools {
		if docs[i].Hash != tl.Hash {
			t.Errorf("%s: %s, want %s", tl.Name, docs[i].Hash, tl.Hash)
		}
		m := map[string]any{"name": tl.Name, "description": tl.Description, "inputSchema": tl.InputSchema}
		if len(tl.OutputSchema) > 0 {
			m["outputSchema"] = tl.OutputSchema
		}
		list = append(list, m)
	}
	raw, _ := json.Marshal(map[string]any{"tools": list})
	mcp, err := ParseToolsList(raw)
	if err != nil {
		t.Fatal(err)
	}
	if ToolsHash(mcp) != r.ToolsHash || mcp[0].Hash != r.Tools[0].Hash {
		t.Errorf("tools/list: %s, want %s", ToolsHash(mcp), r.ToolsHash)
	}
}

func TestFromToolsRefusesAWrongHash(t *testing.T) {
	r := toolsFixture(t)
	r.Tools[0].Hash = strings.Repeat("0", 64)
	if _, err := FromTools(r); err == nil || !strings.Contains(err.Error(), "hash") {
		t.Errorf("tool hash: %v", err)
	}
	r = toolsFixture(t)
	r.ToolsHash = strings.Repeat("0", 64)
	if _, err := FromTools(r); err == nil || !strings.Contains(err.Error(), "tools_hash") {
		t.Errorf("tools hash: %v", err)
	}
}
