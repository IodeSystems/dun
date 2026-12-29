package harness

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/project"
)

// A user turns one tool off with "disable" on its server in dun.json:
// {"servers":[{"id":"raglit","disable":["get_document"]}]} hides get_document
// from the model and leaves the server's other tools.
func TestFilterTools_ConfigDisablesOneTool(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, project.LocalServersFile), []byte(`{"servers":[{"id":"raglit","disable":["get_document"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	specs, err := mcpserver.LoadServers(dir, "/ws", "/rag")
	if err != nil {
		t.Fatal(err)
	}
	tools := []mcpmgr.MCPTool{
		{Name: "get_document", ServerID: mcpserver.ServerDocs},
		{Name: "search", ServerID: mcpserver.ServerDocs},
		{Name: "doc_outline", ServerID: mcpserver.ServerStructure},
	}
	got := filterTools(tools, specs)
	for _, g := range got {
		if g.Name == "get_document" {
			t.Fatalf("get_document still offered: %v", got)
		}
	}
	if len(got) != 2 {
		t.Fatalf("got %d tools, want 2: %v", len(got), got)
	}
}
