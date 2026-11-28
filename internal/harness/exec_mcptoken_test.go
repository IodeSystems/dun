package harness

import (
	"context"
	"io"
	"strings"
	"testing"
)

// A model's command does not inherit the person's dund mcp token
// (docs/mcpx-protocol.md "Roles").
func TestExec_NoMCPToken(t *testing.T) {
	t.Setenv("DUN_MCP_TOKEN", "dun_n_secret")
	r := HostExec{Dir: t.TempDir()}.Run(context.Background(), `echo "[$DUN_MCP_TOKEN]"`, io.Discard)
	if strings.TrimSpace(r.Output) != "[]" {
		t.Errorf("host exec: %q", r.Output)
	}
	sh := &HostShell{Dir: t.TempDir()}
	defer sh.Close()
	r = sh.Run(context.Background(), `echo "[$DUN_MCP_TOKEN]"`, io.Discard)
	if strings.TrimSpace(r.Output) != "[]" {
		t.Errorf("host shell: %q", r.Output)
	}
}
