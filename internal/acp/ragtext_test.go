package acp

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/ragtable"
	"github.com/iodesystems/dun/proto"
)

// /rag projects replies with a table; an editor gets it in a code block.
func TestSlashText_RagProjectsIsFenced(t *testing.T) {
	out := slashText(ragtable.Text(&proto.RagProjects{MaxOpen: 4, CapsFile: "/h/mcp.json", Keep: 30,
		Rows: []proto.RagProjectRow{{Project: "dun", State: "open", Files: 10, Bytes: 1 << 20}, {Project: "aw4", State: "closed", Files: -1}}}))
	if !strings.HasPrefix(out, "```\n") || !strings.Contains(out, "project  pin  state") {
		t.Errorf("not fenced:\n%s", out)
	}
}
